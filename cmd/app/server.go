package main

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/openmedia/openmedia/internal/downloader"
	"github.com/openmedia/openmedia/internal/history"
	"github.com/openmedia/openmedia/internal/queue"
	"github.com/openmedia/openmedia/internal/rights"
)

// app 汇总各依赖，作为 HTTP handler 的接收者。
type app struct {
	version           string
	runner            *downloader.Runner
	manager           *queue.Manager
	store             *history.Store
	settings          *settingsStore
	guard             *rights.Guard
	webDir            string
	dataDir           string
	logPath           string
	importRootDefault string
	startedAt         time.Time
	shutdown          func()
}

// importRootDir 返回当前生效的批量导入根目录。
func (a *app) importRootDir() string {
	if root := strings.TrimSpace(a.settings.Snapshot().ImportRoot); root != "" {
		return root
	}
	return a.importRootDefault
}

// allowedRoots 返回允许读写媒体文件的根目录集合（普通下载目录 + 批量导入根目录）。
func (a *app) allowedRoots() []string {
	roots := make([]string, 0, 2)
	for _, candidate := range []string{a.settings.Snapshot().OutputDir, a.importRootDir()} {
		candidate = strings.TrimSpace(candidate)
		if candidate == "" {
			continue
		}
		if abs, err := filepath.Abs(candidate); err == nil {
			roots = append(roots, abs)
		}
	}
	return roots
}

// rootFor 找出包含该文件的允许根目录，用于删除与封面生成的路径校验。
func (a *app) rootFor(path string) (string, bool) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", false
	}
	for _, root := range a.allowedRoots() {
		if withinRoot(root, abs) {
			return root, true
		}
	}
	return "", false
}

// routes 注册全部本地 API 与静态资源。
// 所有 /api 路由都经过 rights.Guard 的令牌与来源校验。
func (a *app) routes() http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("GET /api/health", a.handleHealth)
	mux.HandleFunc("GET /api/session", a.handleSession)
	mux.HandleFunc("POST /api/attest", a.handleAttest)
	mux.HandleFunc("POST /api/preview", a.handlePreview)
	mux.HandleFunc("POST /api/download", a.handleDownload)
	mux.HandleFunc("POST /api/import", a.handleImport)
	mux.HandleFunc("GET /api/tasks", a.handleTasks)
	mux.HandleFunc("GET /api/tasks/{id}", a.handleTask)
	mux.HandleFunc("POST /api/tasks/{id}/cancel", a.handleCancel)
	mux.HandleFunc("POST /api/tasks/{id}/retry", a.handleRetry)
	mux.HandleFunc("POST /api/tasks/{id}/reveal", a.handleReveal)
	mux.HandleFunc("GET /api/history", a.handleHistory)
	mux.HandleFunc("GET /api/history/{id}/cover", a.handleCover)
	mux.HandleFunc("DELETE /api/history/{id}", a.handleDeleteHistory)
	mux.HandleFunc("POST /api/export", a.handleExport)
	mux.HandleFunc("GET /api/logs", a.handleLogs)
	mux.HandleFunc("GET /api/settings", a.handleGetSettings)
	mux.HandleFunc("PUT /api/settings", a.handlePutSettings)
	mux.HandleFunc("POST /api/shutdown", a.handleShutdown)

	fileServer := http.FileServerFS(os.DirFS(a.webDir))
	mux.Handle("GET /app.js", fileServer)
	mux.Handle("GET /style.css", fileServer)
	mux.HandleFunc("GET /", a.handleIndex)

	return mux
}

// handleIndex 输出本地页面，并把本次启动的访问令牌注入页面。
// 令牌只存在于内存与本机页面中，不写入磁盘。
func (a *app) handleIndex(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	raw, err := os.ReadFile(filepath.Join(a.webDir, "index.html"))
	if err != nil {
		http.Error(w, "界面文件缺失：请确认 -web 参数指向包含 index.html 的目录", http.StatusInternalServerError)
		return
	}
	page := strings.ReplaceAll(string(raw), "__OPENMEDIA_TOKEN__", a.guard.Token())

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	// 不加载任何远程资源，避免界面层产生外部请求与隐私泄露。
	w.Header().Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data:; connect-src 'self'; style-src 'self'; script-src 'self'; base-uri 'none'; form-action 'self'")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	_, _ = io.WriteString(w, page)
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	if payload != nil {
		_ = json.NewEncoder(w).Encode(payload)
	}
}

func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"error": rights.Redact(message)})
}

func decodeJSON(r *http.Request, target any) error {
	// 限制请求体大小，避免异常输入占用内存。
	return decodeJSONLimit(r, target, 1<<20)
}

// decodeJSONLimit 与 decodeJSON 相同，但允许指定请求体上限。
// 解析失败时先读完剩余请求体再返回错误：客户端还在上传时直接断开连接，
// 浏览器只会报 “Failed to fetch”，拿不到具体原因。
func decodeJSONLimit(r *http.Request, target any, limit int64) error {
	defer r.Body.Close()
	decoder := json.NewDecoder(io.LimitReader(r.Body, limit))
	if err := decoder.Decode(target); err != nil {
		drainBody(r)
		return err
	}
	return nil
}

// drainBody 读完并丢弃剩余请求体（有上限），让客户端能正常收到错误响应。
func drainBody(r *http.Request) {
	if r == nil || r.Body == nil {
		return
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(r.Body, maxDrainBytes))
}
