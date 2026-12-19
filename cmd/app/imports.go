package main

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/openmedia/openmedia/internal/downloader"
	"github.com/openmedia/openmedia/internal/importer"
	"github.com/openmedia/openmedia/internal/queue"
	"github.com/openmedia/openmedia/internal/rights"
)

const (
	// maxImportMultipartMemory 之后的内容会落到临时文件，避免大文件占用内存。
	maxImportMultipartMemory = 16 << 20
	// maxImportJSONBytes 限制直接粘贴文本的体积（GB 级请使用文件上传）。
	maxImportJSONBytes = 64 << 20
	// maxDrainBytes 是提前报错时继续读完请求体的上限，避免客户端上传被中断。
	maxDrainBytes = 256 << 20
	// importPreviewLimit 控制预览响应中返回的条目数量。
	importPreviewLimit = 200
)

type importOptions struct {
	Quality   string `json:"quality"`
	Subtitles bool   `json:"subtitles"`
	Thumbnail bool   `json:"thumbnail"`
	DryRun    bool   `json:"dry_run"`
}

type importError struct {
	Line   int    `json:"line"`
	URL    string `json:"url"`
	Reason string `json:"reason"`
}

type importResponse struct {
	RootName     string           `json:"root_name"`
	RootPath     string           `json:"root_path"`
	DryRun       bool             `json:"dry_run"`
	TotalLines   int              `json:"total_lines"`
	TotalEntries int              `json:"total_entries"`
	Folders      int              `json:"folders"`
	Accepted     []queue.Task     `json:"accepted"`
	Duplicates   []queue.Task     `json:"duplicates"`
	Rejected     []importError    `json:"rejected"`
	Errors       []importError    `json:"errors"`
	Warnings     []string         `json:"warnings"`
	Preview      []importer.Entry `json:"preview,omitempty"`
	Message      string           `json:"message"`
}

// handleImport 接收清单文件或粘贴文本，解析后立即创建批量下载任务。
// 支持 multipart/form-data（流式写入临时文件）与 JSON（直接粘贴）两种方式。
func (a *app) handleImport(w http.ResponseWriter, r *http.Request) {
	settings := a.settings.Snapshot()
	if !settings.Attestation.Accepted() {
		// 先读完请求体再回 403：直接断开会让浏览器只显示 “Failed to fetch”。
		drainBody(r)
		writeError(w, http.StatusForbidden, "请先确认授权声明："+rights.Terms)
		return
	}

	options := importOptions{}
	var (
		filename string
		reader   io.Reader
		cleanup  func()
	)

	if strings.HasPrefix(strings.ToLower(r.Header.Get("Content-Type")), "multipart/form-data") {
		if err := r.ParseMultipartForm(maxImportMultipartMemory); err != nil {
			writeError(w, http.StatusBadRequest, "上传内容无法解析："+err.Error())
			return
		}
		cleanup = func() {
			if r.MultipartForm != nil {
				_ = r.MultipartForm.RemoveAll()
			}
		}
		file, header, err := r.FormFile("file")
		if err != nil {
			writeError(w, http.StatusBadRequest, "未找到上传的清单文件")
			return
		}
		defer file.Close()
		filename = header.Filename
		reader = file
		options.Quality = r.FormValue("quality")
		options.Subtitles = r.FormValue("subtitles") == "1" || r.FormValue("subtitles") == "true"
		options.Thumbnail = r.FormValue("thumbnail") == "1" || r.FormValue("thumbnail") == "true"
		options.DryRun = r.FormValue("dry_run") == "1" || r.FormValue("dry_run") == "true"
	} else {
		var body struct {
			Filename  string `json:"filename"`
			Content   string `json:"content"`
			Quality   string `json:"quality"`
			Subtitles bool   `json:"subtitles"`
			Thumbnail bool   `json:"thumbnail"`
			DryRun    bool   `json:"dry_run"`
		}
		if r.ContentLength > maxImportJSONBytes {
			// 超限时也要读完请求体，否则浏览器在上传中途被断开，只会显示 “Failed to fetch”。
			drainBody(r)
			writeError(w, http.StatusRequestEntityTooLarge, "粘贴内容超过 64 MB，请改用文件上传")
			return
		}
		if err := decodeJSONLimit(r, &body, maxImportJSONBytes); err != nil {
			writeError(w, http.StatusBadRequest, "请求格式无效："+err.Error())
			return
		}
		filename = body.Filename
		options.Quality = body.Quality
		options.Subtitles = body.Subtitles
		options.Thumbnail = body.Thumbnail
		options.DryRun = body.DryRun
		reader = strings.NewReader(body.Content)
	}
	if cleanup != nil {
		defer cleanup()
	}

	if strings.TrimSpace(filename) == "" {
		filename = "OpenMedia-import-" + time.Now().Format("20060102-150405")
	}
	parsed, err := importer.Parse(reader, filename)
	if err != nil {
		writeError(w, http.StatusUnprocessableEntity, err.Error())
		return
	}

	rootName := uniqueRootName(a.importRootDir(), parsed.RootName)
	rootPath := filepath.Join(a.importRootDir(), rootName)
	response := importResponse{
		RootName:     rootName,
		RootPath:     rootPath,
		DryRun:       options.DryRun,
		TotalLines:   parsed.TotalLines,
		TotalEntries: len(parsed.Entries),
		Folders:      parsed.FolderCount(),
		Accepted:     make([]queue.Task, 0, len(parsed.Entries)),
		Duplicates:   make([]queue.Task, 0, 8),
		Rejected:     make([]importError, 0, 8),
		Errors:       make([]importError, 0, 8),
		Warnings:     parsed.Warnings,
	}

	if options.DryRun {
		preview := parsed.Entries
		if len(preview) > importPreviewLimit {
			preview = preview[:importPreviewLimit]
		}
		response.Preview = preview
		response.Message = fmt.Sprintf("解析完成：%d 条链接，%d 个目录（未创建下载任务）",
			len(parsed.Entries), parsed.FolderCount())
		writeJSON(w, http.StatusOK, response)
		return
	}

	if err := os.MkdirAll(rootPath, 0o755); err != nil {
		writeError(w, http.StatusInternalServerError, "无法创建导入目录："+err.Error())
		return
	}
	// 输出根目录取导入根目录，RelDir 中已包含以清单文件名命名的第一级目录。
	importRootAbs, err := filepath.Abs(a.importRootDir())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "导入根目录无效："+err.Error())
		return
	}

	quality := normalizeQuality(options.Quality, settings.Quality)
	for _, entry := range parsed.Entries {
		target, err := downloader.ValidateURL(entry.URL)
		if err != nil {
			response.Rejected = append(response.Rejected, importError{
				Line: entry.Line, URL: entry.URL, Reason: err.Error(),
			})
			continue
		}

		relDir := filepath.Join(append([]string{rootName}, entry.Folders...)...)
		task, duplicate, err := a.manager.Submit(r.Context(), queue.Request{
			URL:        target,
			Quality:    quality,
			Subtitles:  options.Subtitles,
			Thumbnail:  options.Thumbnail,
			OutputRoot: importRootAbs,
			RelDir:     relDir,
		})
		if err != nil {
			response.Errors = append(response.Errors, importError{
				Line: entry.Line, URL: entry.URL, Reason: err.Error(),
			})
			continue
		}
		if duplicate {
			response.Duplicates = append(response.Duplicates, task)
			continue
		}
		response.Accepted = append(response.Accepted, task)
	}

	if len(response.Accepted) == 0 && len(response.Duplicates) == 0 {
		writeJSON(w, http.StatusUnprocessableEntity, response)
		return
	}
	response.Message = fmt.Sprintf("已提交 %d 条，重复 %d 条，拒绝 %d 条；失败任务会自动跳过并继续后续下载",
		len(response.Accepted), len(response.Duplicates), len(response.Rejected)+len(response.Errors))
	writeJSON(w, http.StatusOK, response)
}

// uniqueRootName 保证导入根目录可以创建：目标位置已被同名文件占用时追加序号，
// 否则 MkdirAll 会失败（Windows 上表现为「找不到路径」，很难看出是重名导致）。
// 已存在同名目录时沿用，便于重复导入同一个清单。
func uniqueRootName(rootDir, name string) string {
	if name == "" {
		name = "OpenMedia-import"
	}
	candidate := name
	for i := 2; i <= 99; i++ {
		info, err := os.Stat(filepath.Join(rootDir, candidate))
		if err != nil || info.IsDir() {
			return candidate
		}
		candidate = fmt.Sprintf("%s-%d", name, i)
	}
	return fmt.Sprintf("%s-%s", name, time.Now().Format("20060102-150405"))
}
