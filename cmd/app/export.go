package main

import (
	"archive/zip"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/openmedia/openmedia/internal/diagnostics"
	"github.com/openmedia/openmedia/internal/queue"
	"github.com/openmedia/openmedia/internal/rights"
)

// withinRoot 判断 path 是否位于 root 目录内，用于阻止导出或打开任意路径。
func withinRoot(root, path string) bool {
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return false
	}
	if rel == "." {
		return true
	}
	return !filepath.IsAbs(rel) && rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator))
}

type exportRequest struct {
	IDs []string `json:"ids"`
}

type exportResponse struct {
	Archive   string `json:"archive"`
	FileCount int    `json:"file_count"`
	Bytes     int64  `json:"bytes"`
	Skipped   int    `json:"skipped"`
	Notice    string `json:"notice"`
}

// handleExport 把选中的已完成任务打包为 ZIP，保存在主输出目录的 exports 子目录。
func (a *app) handleExport(w http.ResponseWriter, r *http.Request) {
	var body exportRequest
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "请求格式无效")
		return
	}
	if len(body.IDs) == 0 {
		writeError(w, http.StatusBadRequest, "请选择要导出的历史记录")
		return
	}
	if len(body.IDs) > 100 {
		writeError(w, http.StatusBadRequest, "单次最多导出 100 条记录")
		return
	}

	outputRoot, err := filepath.Abs(a.settings.Snapshot().OutputDir)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "输出目录无效："+err.Error())
		return
	}

	entries := make([]archiveEntry, 0, len(body.IDs)*2)
	skipped := 0
	for _, id := range body.IDs {
		task, found, err := a.store.Get(r.Context(), id)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		if !found || task.Status != queue.StatusCompleted || task.OutputPath == "" {
			skipped++
			continue
		}

		abs, err := filepath.Abs(task.OutputPath)
		if err != nil {
			skipped++
			continue
		}
		// 普通下载与批量导入可能位于不同根目录，按实际归属计算 ZIP 内相对路径。
		root, ok := a.rootFor(abs)
		if !ok {
			skipped++
			continue
		}
		if _, err := os.Stat(abs); err != nil {
			skipped++
			continue
		}
		rel, err := filepath.Rel(root, abs)
		if err != nil {
			skipped++
			continue
		}
		entries = append(entries, archiveEntry{Path: abs, Name: filepath.ToSlash(rel)})

		sidecar := strings.TrimSuffix(abs, filepath.Ext(abs)) + rights.SidecarSuffix
		if _, err := os.Stat(sidecar); err == nil {
			if sideRel, relErr := filepath.Rel(root, sidecar); relErr == nil {
				entries = append(entries, archiveEntry{Path: sidecar, Name: filepath.ToSlash(sideRel)})
			}
		}
	}

	if len(entries) == 0 {
		writeError(w, http.StatusBadRequest, "没有可导出的已完成文件（文件可能已被移动或删除）")
		return
	}

	exportDir := filepath.Join(outputRoot, "exports")
	if err := os.MkdirAll(exportDir, 0o755); err != nil {
		writeError(w, http.StatusInternalServerError, "无法创建导出目录："+err.Error())
		return
	}
	archive := filepath.Join(exportDir, "OpenMedia-export-"+time.Now().Format("20060102-150405")+".zip")
	if err := writeArchive(archive, entries); err != nil {
		writeError(w, http.StatusInternalServerError, "打包失败："+err.Error())
		return
	}

	info, err := os.Stat(archive)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, exportResponse{
		Archive:   archive,
		FileCount: len(entries),
		Bytes:     info.Size(),
		Skipped:   skipped,
		Notice:    "ZIP 内包含媒体文件与对应的 .rights.json 元数据；导出不会删除原文件",
	})
}

// archiveEntry 是 ZIP 内的一个条目，Name 为归档内相对路径。
type archiveEntry struct {
	Path string
	Name string
}

// writeArchive 按给定条目名称写入 ZIP。
func writeArchive(target string, entries []archiveEntry) (err error) {
	handle, err := os.Create(target)
	if err != nil {
		return err
	}
	writer := zip.NewWriter(handle)

	defer func() {
		closeErr := writer.Close()
		fileErr := handle.Close()
		if err == nil {
			err = closeErr
		}
		if err == nil {
			err = fileErr
		}
	}()

	for _, item := range entries {
		info, statErr := os.Stat(item.Path)
		if statErr != nil {
			continue
		}

		header, hdrErr := zip.FileInfoHeader(info)
		if hdrErr != nil {
			continue
		}
		header.Name = item.Name
		header.Method = zip.Deflate

		entry, createErr := writer.CreateHeader(header)
		if createErr != nil {
			return createErr
		}
		source, openErr := os.Open(item.Path)
		if openErr != nil {
			continue
		}
		_, copyErr := io.Copy(entry, source)
		source.Close()
		if copyErr != nil {
			return copyErr
		}
	}
	return nil
}

type revealRequest struct {
	Target string `json:"target"`
}

// handleReveal 在系统文件管理器中定位已下载文件或所在目录。
func (a *app) handleReveal(w http.ResponseWriter, r *http.Request) {
	var body revealRequest
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "请求格式无效")
		return
	}
	if body.Target == "" {
		body.Target = "file"
	}
	if body.Target != "file" && body.Target != "folder" {
		writeError(w, http.StatusBadRequest, "target 只能是 file 或 folder")
		return
	}

	id := r.PathValue("id")
	task, found, err := a.store.Get(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if !found {
		if live, ok := a.manager.Get(id); ok {
			task, found = live, true
		}
	}
	if !found {
		writeError(w, http.StatusNotFound, "任务不存在")
		return
	}
	if task.OutputPath == "" {
		writeError(w, http.StatusConflict, "该任务还没有输出文件")
		return
	}

	target, err := filepath.Abs(task.OutputPath)
	if err != nil {
		writeError(w, http.StatusForbidden, "输出路径无效")
		return
	}
	if _, ok := a.rootFor(target); !ok {
		writeError(w, http.StatusForbidden, "拒绝访问输出目录以外的路径")
		return
	}
	if _, err := os.Stat(target); err != nil {
		writeError(w, http.StatusNotFound, "文件不存在，可能已被移动或删除")
		return
	}

	if runtime.GOOS != "windows" {
		writeError(w, http.StatusNotImplemented, "当前系统暂不支持自动打开文件位置")
		return
	}
	if body.Target == "folder" {
		_ = exec.Command("explorer", filepath.Dir(target)).Start()
	} else {
		_ = exec.Command("explorer", "/select,"+target).Start()
	}
	writeJSON(w, http.StatusOK, map[string]any{"opened": true, "path": target, "target": body.Target})
}

// handleLogs 返回脱敏后的日志尾部，便于在界面中排查问题。
func (a *app) handleLogs(w http.ResponseWriter, r *http.Request) {
	lines := 200
	if raw := r.URL.Query().Get("lines"); raw != "" {
		if parsed, err := strconv.Atoi(raw); err == nil && parsed > 0 {
			lines = parsed
		}
	}
	tail, err := diagnostics.ReadTail(a.logPath, lines)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "读取日志失败："+err.Error())
		return
	}
	for i := range tail {
		tail[i] = rights.Redact(tail[i])
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"path":  a.logPath,
		"lines": tail,
		"count": len(tail),
	})
}
