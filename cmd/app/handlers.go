package main

import (
	"context"
	"errors"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/openmedia/openmedia/internal/diagnostics"
	"github.com/openmedia/openmedia/internal/downloader"
	"github.com/openmedia/openmedia/internal/queue"
	"github.com/openmedia/openmedia/internal/rights"
)

const maxURLsPerSubmit = 20

type healthPayload struct {
	Version        string                   `json:"version"`
	Ready          bool                     `json:"ready"`
	Tools          []diagnostics.ToolStatus `json:"tools"`
	Notes          []string                 `json:"notes"`
	Concurrency    int                      `json:"concurrency"`
	OutputDir      string                   `json:"output_dir"`
	DataDir        string                   `json:"data_dir"`
	LogPath        string                   `json:"log_path"`
	Attested       bool                     `json:"attested"`
	BoundaryNotice string                   `json:"boundary_notice"`
	Uptime         string                   `json:"uptime"`
}

func (a *app) handleHealth(w http.ResponseWriter, r *http.Request) {
	cfg := a.runner.Options()
	settings := a.settings.Snapshot()

	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	report := diagnostics.Check(ctx, cfg.YtDlpPath, cfg.FFmpegPath)

	writeJSON(w, http.StatusOK, healthPayload{
		Version:        a.version,
		Ready:          report.Ready,
		Tools:          report.Tools,
		Notes:          report.Notes,
		Concurrency:    a.manager.Concurrency(),
		OutputDir:      settings.OutputDir,
		DataDir:        a.dataDir,
		LogPath:        a.logPath,
		Attested:       settings.Attestation.Accepted(),
		BoundaryNotice: boundaryNotice,
		Uptime:         time.Since(a.startedAt).Truncate(time.Second).String(),
	})
}

type sessionPayload struct {
	Token          string `json:"token"`
	TermsVersion   string `json:"terms_version"`
	Terms          string `json:"terms"`
	Attested       bool   `json:"attested"`
	BoundaryNotice string `json:"boundary_notice"`
	Version        string `json:"version"`
}

func (a *app) handleSession(w http.ResponseWriter, r *http.Request) {
	settings := a.settings.Snapshot()
	writeJSON(w, http.StatusOK, sessionPayload{
		Token:          a.guard.Token(),
		TermsVersion:   rights.TermsVersion,
		Terms:          rights.Terms,
		Attested:       settings.Attestation.Accepted(),
		BoundaryNotice: boundaryNotice,
		Version:        a.version,
	})
}

func (a *app) handleAttest(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Acknowledged bool `json:"acknowledged"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "请求格式无效")
		return
	}
	if !body.Acknowledged {
		writeError(w, http.StatusBadRequest, "需要确认授权声明后才能提交下载")
		return
	}

	settings, err := a.settings.AcceptAttestation()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "保存授权声明失败："+err.Error())
		return
	}
	a.runner.SetAttestation(settings.Attestation)

	writeJSON(w, http.StatusOK, map[string]any{
		"attested":      true,
		"accepted_at":   settings.Attestation.AcceptedAt,
		"terms_version": rights.TermsVersion,
	})
}

type formatView struct {
	FormatID string  `json:"format_id"`
	Ext      string  `json:"ext"`
	Height   int     `json:"height"`
	FPS      float64 `json:"fps"`
	VCodec   string  `json:"vcodec"`
	ACodec   string  `json:"acodec"`
	Filesize int64   `json:"filesize"`
}

type previewPayload struct {
	URL            string       `json:"url"`
	CanonicalURL   string       `json:"canonical_url"`
	Extractor      string       `json:"extractor"`
	MediaID        string       `json:"media_id"`
	Title          string       `json:"title"`
	Uploader       string       `json:"uploader"`
	Duration       int          `json:"duration"`
	IsLive         bool         `json:"is_live"`
	Resolutions    []int        `json:"resolutions"`
	Formats        []formatView `json:"formats"`
	RightsNotice   string       `json:"rights_notice"`
	BoundaryNotice string       `json:"boundary_notice"`
}

func (a *app) handlePreview(w http.ResponseWriter, r *http.Request) {
	var body struct {
		URL string `json:"url"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "请求格式无效")
		return
	}

	info, err := a.runner.Preview(r.Context(), body.URL)
	if err != nil {
		writeError(w, http.StatusUnprocessableEntity, err.Error())
		return
	}

	formats := make([]formatView, 0, len(info.Formats))
	for _, format := range info.Formats {
		// 过滤纯音频流；分辨率未知的直链（如 generic 提取器）仍保留展示。
		if format.VCodec == "none" {
			continue
		}
		formats = append(formats, formatView{
			FormatID: format.FormatID,
			Ext:      format.Ext,
			Height:   format.Height,
			FPS:      format.FPS,
			VCodec:   format.VCodec,
			ACodec:   format.ACodec,
			Filesize: format.Filesize,
		})
	}
	sort.Slice(formats, func(i, j int) bool {
		if formats[i].Height == formats[j].Height {
			return formats[i].FPS > formats[j].FPS
		}
		return formats[i].Height > formats[j].Height
	})
	if len(formats) > 12 {
		formats = formats[:12]
	}

	canonical := info.WebpageURL
	if canonical == "" {
		canonical = body.URL
	}
	writeJSON(w, http.StatusOK, previewPayload{
		URL:            body.URL,
		CanonicalURL:   canonical,
		Extractor:      info.ExtractorName(),
		MediaID:        info.ID,
		Title:          info.Title,
		Uploader:       info.Creator(),
		Duration:       int(info.Duration + 0.5),
		IsLive:         info.IsLive,
		Resolutions:    info.Resolutions(),
		Formats:        formats,
		RightsNotice:   rights.Terms,
		BoundaryNotice: boundaryNotice,
	})
}

type downloadRequest struct {
	URL       string   `json:"url"`
	URLs      []string `json:"urls"`
	Quality   string   `json:"quality"`
	Subtitles bool     `json:"subtitles"`
	Thumbnail bool     `json:"thumbnail"`
	Force     bool     `json:"force"`
}

type rejectedURL struct {
	URL    string `json:"url"`
	Reason string `json:"reason"`
}

type downloadResponse struct {
	Accepted   []queue.Task  `json:"accepted"`
	Duplicates []queue.Task  `json:"duplicates"`
	Rejected   []rejectedURL `json:"rejected"`
	Message    string        `json:"message"`
}

func (a *app) handleDownload(w http.ResponseWriter, r *http.Request) {
	var body downloadRequest
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "请求格式无效")
		return
	}

	settings := a.settings.Snapshot()
	if !settings.Attestation.Accepted() {
		writeError(w, http.StatusForbidden, "请先确认授权声明："+rights.Terms)
		return
	}

	var rawURLs []string
	if strings.TrimSpace(body.URL) != "" {
		rawURLs = append(rawURLs, body.URL)
	}
	for _, item := range body.URLs {
		rawURLs = append(rawURLs, strings.Fields(item)...)
	}

	response := downloadResponse{
		Accepted:   make([]queue.Task, 0, len(rawURLs)),
		Duplicates: make([]queue.Task, 0, 4),
		Rejected:   make([]rejectedURL, 0, 4),
	}

	if len(rawURLs) == 0 {
		writeError(w, http.StatusBadRequest, "请至少提供一个链接")
		return
	}
	if len(rawURLs) > maxURLsPerSubmit {
		writeError(w, http.StatusBadRequest, "单次提交最多 "+strconv.Itoa(maxURLsPerSubmit)+" 个链接")
		return
	}

	quality := normalizeQuality(body.Quality, settings.Quality)
	for _, raw := range rawURLs {
		target, err := downloader.ValidateURL(raw)
		if err != nil {
			response.Rejected = append(response.Rejected, rejectedURL{URL: raw, Reason: err.Error()})
			continue
		}
		task, duplicate, err := a.manager.Submit(r.Context(), queue.Request{
			URL:       target,
			Quality:   quality,
			Subtitles: body.Subtitles,
			Thumbnail: body.Thumbnail,
			Force:     body.Force,
		})
		if err != nil {
			response.Rejected = append(response.Rejected, rejectedURL{URL: raw, Reason: err.Error()})
			continue
		}
		if duplicate {
			response.Duplicates = append(response.Duplicates, task)
			continue
		}
		response.Accepted = append(response.Accepted, task)
	}

	if len(response.Accepted) == 0 && len(response.Duplicates) == 0 {
		writeError(w, http.StatusBadRequest, "没有可提交的链接，请检查输入")
		return
	}
	response.Message = "已加入队列；平台要求登录、地区限制或接口变更都可能导致单个链接失败"
	writeJSON(w, http.StatusOK, response)
}

func (a *app) handleTasks(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"tasks":       a.manager.List(),
		"concurrency": a.manager.Concurrency(),
	})
}

func (a *app) handleTask(w http.ResponseWriter, r *http.Request) {
	task, ok := a.manager.Get(r.PathValue("id"))
	if !ok {
		writeError(w, http.StatusNotFound, "任务不存在")
		return
	}
	writeJSON(w, http.StatusOK, task)
}

func (a *app) handleCancel(w http.ResponseWriter, r *http.Request) {
	task, err := a.manager.Cancel(r.PathValue("id"))
	if err != nil {
		writeQueueError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, task)
}

func (a *app) handleRetry(w http.ResponseWriter, r *http.Request) {
	task, err := a.manager.Retry(r.Context(), r.PathValue("id"))
	if err != nil {
		writeQueueError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, task)
}

func writeQueueError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, queue.ErrTaskNotFound):
		writeError(w, http.StatusNotFound, err.Error())
	case errors.Is(err, queue.ErrTaskFinished):
		writeError(w, http.StatusConflict, err.Error())
	default:
		writeError(w, http.StatusInternalServerError, err.Error())
	}
}

func (a *app) handleHistory(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query().Get("q")
	limit := 100
	if raw := r.URL.Query().Get("limit"); raw != "" {
		if parsed, err := strconv.Atoi(raw); err == nil && parsed > 0 {
			limit = parsed
		}
	}

	tasks, err := a.store.List(r.Context(), query, limit)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"tasks": tasks,
		"count": len(tasks),
		"note":  "删除历史记录不会删除已下载的媒体文件",
	})
}

func (a *app) handleDeleteHistory(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	query := r.URL.Query()
	purge := query.Get("purge") == "1"
	deleteMedia := query.Get("media") == "1"

	task, found, err := a.store.Get(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if !found {
		writeError(w, http.StatusNotFound, "历史记录不存在")
		return
	}

	var removed []string
	var warnings []string
	if purge {
		removed, warnings = a.purgeAssociatedFiles(task, deleteMedia)
	}

	if err := a.store.Delete(r.Context(), id); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"deleted":       id,
		"purged":        purge,
		"media_deleted": deleteMedia,
		"files_removed": removed,
		"warnings":      warnings,
		"files_kept":    !purge,
	})
}

func (a *app) handleGetSettings(w http.ResponseWriter, r *http.Request) {
	settings := a.settings.Snapshot()
	writeJSON(w, http.StatusOK, map[string]any{
		"settings":      settings,
		"attested":      settings.Attestation.Accepted(),
		"terms":         rights.Terms,
		"terms_version": rights.TermsVersion,
	})
}

func (a *app) handlePutSettings(w http.ResponseWriter, r *http.Request) {
	var body Settings
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "请求格式无效")
		return
	}
	// Cookie 文件由用户本地提供，保存前先确认路径可用，避免下载时才报错。
	if path := strings.TrimSpace(body.CookiesFile); path != "" {
		if info, err := os.Stat(path); err != nil || info.IsDir() {
			writeError(w, http.StatusBadRequest, "Cookie 文件不存在："+path)
			return
		}
	}

	saved, err := a.settings.Save(body)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "保存设置失败："+err.Error())
		return
	}
	a.runner.Update(downloader.Options{
		YtDlpPath:              saved.YtDlpPath,
		FFmpegPath:             saved.FFmpegPath,
		OutputDir:              saved.OutputDir,
		FilenameTemplate:       saved.FilenameTemplate,
		SubtitleLangs:          saved.SubtitleLanguages,
		CompatibilityTranscode: saved.CompatibilityTranscode,
		CookiesFile:            saved.CookiesFile,
		CookiesBrowser:         saved.CookiesBrowser,
	})
	a.manager.SetConcurrency(saved.MaxConcurrency)

	writeJSON(w, http.StatusOK, map[string]any{
		"settings": saved,
		"attested": saved.Attestation.Accepted(),
	})
}

func normalizeQuality(requested, fallback string) string {
	switch requested {
	case "best", "1080", "720", "audio":
		return requested
	}
	switch fallback {
	case "best", "1080", "720", "audio":
		return fallback
	}
	return "best"
}
