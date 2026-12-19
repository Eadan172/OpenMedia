package main

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/openmedia/openmedia/internal/media"
	"github.com/openmedia/openmedia/internal/queue"
	"github.com/openmedia/openmedia/internal/rights"
)

// derivedExtensions 是历史记录可能产生的派生物扩展名，用于彻底删除时精确匹配，
// 避免误删同目录下无关文件。
var derivedExtensions = map[string]bool{
	".json": true, ".jpg": true, ".jpeg": true, ".png": true, ".webp": true,
	".vtt": true, ".srt": true, ".ass": true,
	".part": true, ".ytdl": true, ".tmp": true,
}

// handleCover 返回历史记录对应的封面图。图片由 FFmpeg 抽取首帧生成并缓存。
func (a *app) handleCover(w http.ResponseWriter, r *http.Request) {
	task, found, err := a.store.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if !found {
		writeError(w, http.StatusNotFound, "历史记录不存在")
		return
	}

	coverPath, ok := a.ensureCover(r.Context(), task)
	if !ok {
		writeError(w, http.StatusNotFound, "没有可用的封面图")
		return
	}

	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("Cache-Control", "private, max-age=3600")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	http.ServeFile(w, r, coverPath)
}

// ensureCover 优先复用已保存的封面；否则从视频首帧生成并写回数据库。
func (a *app) ensureCover(ctx context.Context, task queue.Task) (string, bool) {
	if task.CoverPath != "" {
		if info, err := os.Stat(task.CoverPath); err == nil && !info.IsDir() {
			return task.CoverPath, true
		}
	}
	if task.OutputPath == "" || !isVideoPath(task.OutputPath) {
		return "", false
	}
	if info, err := os.Stat(task.OutputPath); err != nil || info.IsDir() {
		return "", false
	}

	abs, err := filepath.Abs(task.OutputPath)
	if err != nil {
		return "", false
	}
	if _, ok := a.rootFor(abs); !ok {
		return "", false
	}

	coverPath := strings.TrimSuffix(abs, filepath.Ext(abs)) + ".cover.jpg"
	if info, err := os.Stat(coverPath); err != nil || info.IsDir() {
		tool := media.New(a.runner.Options().FFmpegPath)
		if err := tool.ExtractCover(ctx, abs, coverPath, 480); err != nil {
			return "", false
		}
	}

	task.CoverPath = coverPath
	_ = a.store.Save(ctx, task)
	return coverPath, true
}

// purgeAssociatedFiles 删除一条记录关联的本地文件：
// 媒体文件（可选）、封面、缩略图、字幕、版权元数据与临时分段。
func (a *app) purgeAssociatedFiles(task queue.Task, deleteMedia bool) ([]string, []string) {
	deleted := make([]string, 0, 8)
	warnings := make([]string, 0, 2)

	if task.OutputPath == "" {
		return deleted, warnings
	}

	abs, err := filepath.Abs(task.OutputPath)
	if err != nil {
		return deleted, append(warnings, "文件路径无效，已跳过文件删除")
	}
	if _, ok := a.rootFor(abs); !ok {
		return deleted, append(warnings, "文件路径不在允许的输出目录内，已跳过文件删除")
	}

	dir := filepath.Dir(abs)
	mediaName := filepath.Base(abs)
	baseName := strings.TrimSuffix(mediaName, filepath.Ext(mediaName))

	entries, err := os.ReadDir(dir)
	if err != nil {
		return deleted, append(warnings, "无法读取输出目录："+err.Error())
	}

	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		ext := strings.ToLower(filepath.Ext(name))

		match := false
		switch {
		case name == mediaName:
			match = deleteMedia
		case name == baseName+rights.SidecarSuffix:
			match = true
		case strings.HasPrefix(name, baseName+".") && derivedExtensions[ext]:
			match = true
		}
		if !match {
			continue
		}

		target := filepath.Join(dir, name)
		if err := os.Remove(target); err != nil {
			warnings = append(warnings, "删除失败："+name)
			continue
		}
		deleted = append(deleted, target)
	}
	return deleted, warnings
}

func isVideoPath(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".mp4", ".mkv", ".webm", ".flv", ".mov", ".ts", ".m4v", ".avi":
		return true
	}
	return false
}
