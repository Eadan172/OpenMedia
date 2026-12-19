// Package media 封装 FFmpeg 调用，负责合并后的封装检查、
// 按需转码、封面转 JPEG 与音频分离等操作。
//
// MVP 默认不转码：yt-dlp 的 --merge-output-format mp4 只决定容器，
// 不保证编码是 H.264，因此需要兼容性时由用户显式触发转码。
package media

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/openmedia/openmedia/internal/proc"
)

// Tool 是 FFmpeg 可执行文件的封装。
type Tool struct {
	Path string
}

// New 创建工具实例，path 为空时使用 PATH 中的 ffmpeg。
func New(path string) *Tool {
	if path == "" {
		path = "ffmpeg"
	}
	return &Tool{Path: path}
}

// Version 返回 FFmpeg 版本行，用于依赖自检。
func (t *Tool) Version(ctx context.Context) (string, error) {
	runCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	out, err := proc.Command(runCtx, t.Path, "-version").Output()
	if err != nil {
		return "", fmt.Errorf("调用 FFmpeg 失败：%w", err)
	}
	line := strings.TrimSpace(string(out))
	if idx := strings.IndexAny(line, "\r\n"); idx >= 0 {
		line = line[:idx]
	}
	return line, nil
}

// Remux 在不重新编码的前提下把输入封装为目标容器。
// 适用于容器不兼容但编码兼容的情况，速度最快且无损。
func (t *Tool) Remux(ctx context.Context, input, output string) error {
	return t.exec(ctx, []string{
		"-hide_banner", "-loglevel", "error", "-y",
		"-i", input,
		"-c", "copy",
		output,
	})
}

// TranscodeH264 把输入转为 H.264/AAC 的 MP4，用于播放器兼容性要求较高的场景。
// 该操作会重新编码，画质与耗时成本由用户承担，因此不进入默认流程。
func (t *Tool) TranscodeH264(ctx context.Context, input, output string, crf int) error {
	if crf <= 0 || crf > 51 {
		crf = 23
	}
	return t.exec(ctx, []string{
		"-hide_banner", "-loglevel", "error", "-y",
		"-i", input,
		"-c:v", "libx264", "-preset", "medium", "-crf", fmt.Sprintf("%d", crf),
		"-c:a", "aac", "-b:a", "192k",
		"-movflags", "+faststart",
		output,
	})
}

// ExtractCover 抽取视频首帧作为封面（JPG），按宽度等比缩放。
// 优先取第 1 秒，极短视频回退到第 0 帧；宽度小于等于 0 时使用 480。
func (t *Tool) ExtractCover(ctx context.Context, input, output string, width int) error {
	if width <= 0 {
		width = 480
	}
	scale := fmt.Sprintf("scale=%d:-2", width)

	err := t.exec(ctx, []string{
		"-hide_banner", "-loglevel", "error", "-y",
		"-ss", "1", "-i", input,
		"-frames:v", "1",
		"-vf", scale,
		"-q:v", "3",
		output,
	})
	if err == nil {
		return nil
	}
	// 视频短于 1 秒时第 1 秒取不到帧，回退到首帧。
	return t.exec(ctx, []string{
		"-hide_banner", "-loglevel", "error", "-y",
		"-ss", "0", "-i", input,
		"-frames:v", "1",
		"-vf", scale,
		"-q:v", "3",
		output,
	})
}

// ThumbnailToJPEG 把封面转换为 JPEG。不要只改扩展名，否则文件可能无法打开。
func (t *Tool) ThumbnailToJPEG(ctx context.Context, input, output string) error {
	if output == "" {
		output = strings.TrimSuffix(input, filepath.Ext(input)) + ".jpg"
	}
	return t.exec(ctx, []string{
		"-hide_banner", "-loglevel", "error", "-y",
		"-i", input,
		"-frames:v", "1",
		"-q:v", "2",
		output,
	})
}

// ExtractAudio 分离音频轨道，格式如 mp3、m4a。
func (t *Tool) ExtractAudio(ctx context.Context, input, output string) error {
	return t.exec(ctx, []string{
		"-hide_banner", "-loglevel", "error", "-y",
		"-i", input,
		"-vn",
		output,
	})
}

func (t *Tool) exec(ctx context.Context, args []string) error {
	cmd := proc.Command(ctx, t.Path, args...)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		if errors.Is(ctx.Err(), context.Canceled) {
			return context.Canceled
		}
		return fmt.Errorf("FFmpeg 执行失败：%s", strings.TrimSpace(stderr.String()))
	}
	return nil
}
