// Package downloader 以子进程方式封装 yt-dlp 与 FFmpeg。
//
// 安全约束：
//   - 只用 proc.Command 直接启动可执行文件，不经过 shell，避免命令注入；
//   - 只接受 http/https 链接，且拒绝以 "-" 开头的参数注入形式；
//   - 认证信息不进入命令行、不写日志，错误文本统一经 rights.Redact 处理。
package downloader

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/openmedia/openmedia/internal/diagnostics"
	"github.com/openmedia/openmedia/internal/importer"
	"github.com/openmedia/openmedia/internal/media"
	"github.com/openmedia/openmedia/internal/proc"
	"github.com/openmedia/openmedia/internal/queue"
	"github.com/openmedia/openmedia/internal/rights"
)

const (
	progressPrefix = "OPENMEDIA_PROGRESS "
	filePathPrefix = "OPENMEDIA_FILE "
	// stderrLimit 限制保留的 stderr 字节数，只用于错误归类。
	stderrLimit = 16 * 1024
	// defaultTemplate 与设计文档中的归档模板一致；uploader 缺失时回退到 channel，
	// 仍为空则使用 Unknown，避免出现 "NA" 目录。
	defaultTemplate = "%(extractor)s/%(uploader,channel|Unknown)s/%(title).180B [%(id)s].%(ext)s"
	// importTemplate 用于批量导入：文件直接落在清单层级目录内，不再按平台/作者分层。
	importTemplate = "%(title).180B [%(id)s].%(ext)s"
)

// Options 是执行器的可调配置。
type Options struct {
	YtDlpPath        string
	FFmpegPath       string
	OutputDir        string
	FilenameTemplate string
	SubtitleLangs    string
	Attestation      rights.Attestation
	ToolVersion      string
	// CookiesFile 是 Netscape 格式 cookies.txt 的路径。
	// CookiesBrowser 指定从哪个本地浏览器读取 Cookie（chrome/edge/firefox/brave 等）。
	// 两者同时设置时优先使用文件，行为更可预期，也方便浏览器读取失败时改用导出文件。
	CookiesFile    string
	CookiesBrowser string
	// JSRuntime 是用于求解 YouTube JS 挑战的运行时（deno/node/bun/quickjs）。
	// 为空时创建执行器会自动探测，探测不到则不传该参数。
	JSRuntime string
	// CompatibilityTranscode 为 true 时，视频下载完成后转码为 H.264/AAC MP4，
	// 用于老旧播放器或剪辑软件的兼容性需求。默认关闭，优先无损合并。
	CompatibilityTranscode bool
}

// Runner 同时实现 queue.Inspector 与 queue.Executor。
type Runner struct {
	mu   sync.RWMutex
	opts Options
}

// New 创建执行器并补齐默认值。
func New(opts Options) *Runner {
	if opts.FilenameTemplate == "" {
		opts.FilenameTemplate = defaultTemplate
	}
	if opts.SubtitleLangs == "" {
		opts.SubtitleLangs = "zh-Hans,zh-Hant,zh,en"
	}
	if opts.YtDlpPath == "" {
		opts.YtDlpPath = "yt-dlp"
	}
	if opts.JSRuntime == "" {
		opts.JSRuntime = detectJSRuntime()
	}
	return &Runner{opts: opts}
}

// Update 合并新配置。空字符串表示保留原值，避免设置项被意外清空。
func (r *Runner) Update(next Options) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if next.YtDlpPath != "" {
		r.opts.YtDlpPath = next.YtDlpPath
	}
	if next.FFmpegPath != "" {
		r.opts.FFmpegPath = next.FFmpegPath
	}
	if next.OutputDir != "" {
		r.opts.OutputDir = next.OutputDir
	}
	if next.FilenameTemplate != "" {
		r.opts.FilenameTemplate = next.FilenameTemplate
	}
	if next.SubtitleLangs != "" {
		r.opts.SubtitleLangs = next.SubtitleLangs
	}
	if next.ToolVersion != "" {
		r.opts.ToolVersion = next.ToolVersion
	}
	if next.JSRuntime != "" {
		r.opts.JSRuntime = next.JSRuntime
	}
	// 布尔开关由调用方传入完整配置决定，因此直接覆盖。
	r.opts.CompatibilityTranscode = next.CompatibilityTranscode
	// Cookie 配置允许被清空，因此也直接覆盖（调用方需传入完整值）。
	r.opts.CookiesFile = next.CookiesFile
	r.opts.CookiesBrowser = next.CookiesBrowser
	// 只有有效的授权声明才覆盖，避免保存设置时把已确认的声明清空。
	if next.Attestation.Accepted() {
		r.opts.Attestation = next.Attestation
	}
}

// cookieArgs 返回 yt-dlp 的 Cookie 参数；文件优先于浏览器读取。
func cookieArgs(cfg Options) []string {
	if cfg.CookiesFile != "" {
		return []string{"--cookies", cfg.CookiesFile}
	}
	if cfg.CookiesBrowser != "" {
		return []string{"--cookies-from-browser", cfg.CookiesBrowser}
	}
	return nil
}

// runtimeArgs 返回 JS 运行时参数。YouTube 的格式解析依赖 JS 挑战求解，
// 没有运行时只能拿到封面/故事板，表现为「Requested format is not available」。
func runtimeArgs(cfg Options) []string {
	if cfg.JSRuntime == "" {
		return nil
	}
	return []string{"--js-runtimes", cfg.JSRuntime}
}

// detectJSRuntime 按 yt-dlp 的优先级探测可用的 JS 运行时。
func detectJSRuntime() string {
	for _, name := range []string{"deno", "node", "bun", "quickjs"} {
		if path, err := exec.LookPath(name); err == nil && path != "" {
			return name
		}
	}
	return ""
}

// SetAttestation 更新用户授权声明，用于写入版权元数据。
func (r *Runner) SetAttestation(attestation rights.Attestation) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.opts.Attestation = attestation
}

func (r *Runner) config() Options {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.opts
}

// Options 返回当前配置的副本，供依赖自检与界面展示使用。
func (r *Runner) Options() Options {
	return r.config()
}

// Format 是 yt-dlp 返回的单个格式条目（只保留 MVP 需要的字段）。
type Format struct {
	FormatID string  `json:"format_id"`
	Ext      string  `json:"ext"`
	Width    int     `json:"width"`
	Height   int     `json:"height"`
	FPS      float64 `json:"fps"`
	VCodec   string  `json:"vcodec"`
	ACodec   string  `json:"acodec"`
	TBR      float64 `json:"tbr"`
	Filesize int64   `json:"filesize"`
}

// MediaInfo 是 --dump-single-json 的关键字段子集。
type MediaInfo struct {
	ID           string   `json:"id"`
	Title        string   `json:"title"`
	Uploader     string   `json:"uploader"`
	Channel      string   `json:"channel"`
	Duration     float64  `json:"duration"`
	Thumbnail    string   `json:"thumbnail"`
	WebpageURL   string   `json:"webpage_url"`
	OriginalURL  string   `json:"original_url"`
	Extractor    string   `json:"extractor"`
	ExtractorKey string   `json:"extractor_key"`
	IsLive       bool     `json:"is_live"`
	Formats      []Format `json:"formats"`
}

// Creator 返回作者或频道名。
func (m MediaInfo) Creator() string {
	if m.Uploader != "" {
		return m.Uploader
	}
	return m.Channel
}

// ExtractorName 返回平台标识。
func (m MediaInfo) ExtractorName() string {
	if m.ExtractorKey != "" {
		return m.ExtractorKey
	}
	return m.Extractor
}

// Resolutions 汇总可用分辨率（去重、降序），用于界面展示画质概览。
func (m MediaInfo) Resolutions() []int {
	seen := make(map[int]struct{})
	for _, format := range m.Formats {
		if format.Height > 0 {
			seen[format.Height] = struct{}{}
		}
	}
	list := make([]int, 0, len(seen))
	for height := range seen {
		list = append(list, height)
	}
	for i := 0; i < len(list); i++ {
		for j := i + 1; j < len(list); j++ {
			if list[j] > list[i] {
				list[i], list[j] = list[j], list[i]
			}
		}
	}
	return list
}

// ValidateURL 只允许 http/https，并拒绝参数注入形式。
func ValidateURL(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", fmt.Errorf("链接为空")
	}
	if strings.HasPrefix(trimmed, "-") {
		return "", fmt.Errorf("链接不能以 \"-\" 开头")
	}
	parsed, err := url.Parse(trimmed)
	if err != nil {
		return "", fmt.Errorf("链接格式无效")
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return "", fmt.Errorf("仅支持 http/https 链接")
	}
	if parsed.Host == "" {
		return "", fmt.Errorf("链接缺少主机名")
	}
	return parsed.String(), nil
}

// Preview 解析链接元数据，不下载媒体内容。
func (r *Runner) Preview(ctx context.Context, rawURL string) (*MediaInfo, error) {
	target, err := ValidateURL(rawURL)
	if err != nil {
		return nil, &diagnostics.Problem{
			Category: diagnostics.CategoryUnknown,
			Message:  "链接不可用：" + err.Error(),
			Action:   "粘贴完整的视频页面链接后重试",
		}
	}
	cfg := r.config()

	args := []string{
		"--dump-single-json",
		"--no-warnings",
		"--skip-download",
		"--no-playlist",
		"--no-progress",
	}
	args = append(args, cookieArgs(cfg)...)
	args = append(args, runtimeArgs(cfg)...)
	if cfg.FFmpegPath != "" {
		args = append(args, "--ffmpeg-location", cfg.FFmpegPath)
	}
	args = append(args, target)

	stdout, stderr, err := runCommand(ctx, cfg.YtDlpPath, args)
	if err != nil {
		return nil, classifyRunError(ctx, err, stderr)
	}
	var info MediaInfo
	if err := json.Unmarshal(stdout, &info); err != nil {
		return nil, &diagnostics.Problem{
			Category: diagnostics.CategoryExtractorOutdated,
			Message:  "解析结果无法识别，可能是解析器过期或页面结构变更",
			Action:   "更新 yt-dlp 后重试",
			Detail:   rights.Redact(trimString(string(stderr), 400)),
		}
	}
	if info.Title == "" {
		info.Title = info.ID
	}
	if info.WebpageURL == "" {
		info.WebpageURL = target
	}
	return &info, nil
}

// Inspect 实现 queue.Inspector。
func (r *Runner) Inspect(ctx context.Context, rawURL string) (queue.Metadata, error) {
	info, err := r.Preview(ctx, rawURL)
	if err != nil {
		return queue.Metadata{}, err
	}
	canonical := info.WebpageURL
	if canonical == "" {
		canonical = info.OriginalURL
	}
	if canonical == "" {
		canonical = rawURL
	}
	duration := int(math.Round(info.Duration))
	return queue.Metadata{
		CanonicalURL: canonical,
		Extractor:    info.ExtractorName(),
		MediaID:      info.ID,
		Title:        info.Title,
		Uploader:     info.Creator(),
		Duration:     duration,
	}, nil
}

// Run 实现 queue.Executor：启动 yt-dlp 下载并按需合并音视频。
func (r *Runner) Run(ctx context.Context, task queue.Task, report func(queue.Progress)) (queue.Result, error) {
	target, err := ValidateURL(task.URL)
	if err != nil {
		return queue.Result{}, &diagnostics.Problem{
			Category: diagnostics.CategoryUnknown,
			Message:  "链接不可用：" + err.Error(),
			Action:   "重新提交有效的 http/https 链接",
		}
	}
	cfg := r.config()
	if cfg.OutputDir == "" && task.OutputRoot == "" {
		return queue.Result{}, &diagnostics.Problem{
			Category: diagnostics.CategoryUnknown,
			Message:  "未配置输出目录",
			Action:   "在设置页填写保存目录",
		}
	}

	// 批量导入任务把文件写入指定根目录下的清单层级子目录；
	// 普通任务继续使用全局输出目录与文件名模板。
	baseDir := cfg.OutputDir
	template := cfg.FilenameTemplate
	relDir := ""
	if task.OutputRoot != "" {
		relDir = safeRelDir(task.RelDir)
		if relDir == "" {
			return queue.Result{}, &diagnostics.Problem{
				Category: diagnostics.CategoryUnknown,
				Message:  "批量导入的归档目录无效",
				Action:   "重新导入清单文件",
			}
		}
		baseDir = task.OutputRoot
		template = importTemplate
	}

	targetDir := filepath.Join(baseDir, relDir)
	if mkErr := os.MkdirAll(targetDir, 0o755); mkErr != nil {
		return queue.Result{}, &diagnostics.Problem{
			Category: diagnostics.CategoryDiskFull,
			Message:  "无法创建输出目录：" + mkErr.Error(),
			Action:   "检查目录权限或更换保存位置",
		}
	}

	// 下载前检查目标目录是否已有同一媒体文件，存在则跳过，避免重复占用带宽。
	if task.MediaID != "" {
		if existing, found := importer.FindExistingByMediaID(targetDir, task.MediaID); found {
			return queue.Result{
				Skipped:    true,
				SkipReason: "目标目录已存在同一媒体文件，已跳过：" + filepath.Base(existing),
			}, nil
		}
	}

	// 仅音频模式：抽取音频并转为 MP3，便于播客、音乐类内容使用。
	audioOnly := task.Quality == "audio"

	args := []string{
		"--newline",
		"--no-colors",
		"--continue",
		"--no-overwrites",
		"--output", filepath.Join(targetDir, template),
		"--progress-template", "download:" + progressPrefix + "%(progress._percent_str)s|%(progress._speed_str)s|%(progress._eta_str)s",
		"--print", "after_move:" + filePathPrefix + "%(filepath)s",
	}
	args = append(args, cookieArgs(cfg)...)
	args = append(args, runtimeArgs(cfg)...)
	if audioOnly {
		args = append(args,
			"--format", "ba/b",
			"--extract-audio",
			"--audio-format", "mp3",
			"--audio-quality", "0",
		)
	} else {
		args = append(args,
			"--format", formatSelector(task.Quality),
			"--merge-output-format", "mp4",
		)
	}
	if task.Subtitles {
		args = append(args,
			"--write-subs",
			"--write-auto-subs",
			"--sub-langs", cfg.SubtitleLangs,
			"--sub-format", "vtt/srt/ass/best",
		)
	}
	if task.Thumbnail {
		// 统一转为 JPG；转换由 FFmpeg 完成，不能只改扩展名。
		args = append(args, "--write-thumbnail", "--convert-thumbnails", "jpg")
	}
	if cfg.FFmpegPath != "" {
		args = append(args, "--ffmpeg-location", cfg.FFmpegPath)
	}
	args = append(args, target)

	outputPath, stderr, err := r.stream(ctx, cfg.YtDlpPath, args, report)
	if err != nil {
		return queue.Result{}, classifyRunError(ctx, err, stderr)
	}
	if outputPath == "" {
		return queue.Result{}, &diagnostics.Problem{
			Category: diagnostics.CategoryUnknown,
			Message:  "下载进程结束，但未获取到最终文件路径",
			Action:   "查看任务日志确认 yt-dlp 输出，必要时重新下载",
			Detail:   rights.Redact(trimString(string(stderr), 400)),
		}
	}

	// 兼容性转码：仅对视频生效，且必须由用户主动开启。失败时保留原文件并记录警告。
	finalPath := outputPath
	warning := ""
	if cfg.CompatibilityTranscode && !audioOnly && isVideoFile(finalPath) {
		if report != nil {
			report(queue.Progress{Percent: 100, Stage: "transcoding"})
		}
		tool := media.New(cfg.FFmpegPath)
		compatPath := strings.TrimSuffix(finalPath, filepath.Ext(finalPath)) + " [H264].mp4"
		if err := tool.TranscodeH264(ctx, finalPath, compatPath, 23); err != nil {
			warning = "兼容转码失败，已保留原文件：" + rights.Redact(err.Error())
		} else {
			finalPath = compatPath
		}
	}

	// 抽取首帧作为历史记录封面；失败不影响下载结果。
	coverPath := ""
	if !audioOnly && isVideoFile(finalPath) {
		candidate := strings.TrimSuffix(finalPath, filepath.Ext(finalPath)) + ".cover.jpg"
		if err := media.New(cfg.FFmpegPath).ExtractCover(ctx, finalPath, candidate, 480); err != nil {
			if warning == "" {
				warning = "封面生成失败：" + rights.Redact(err.Error())
			}
		} else {
			coverPath = candidate
		}
	}

	// 写入版权元数据 sidecar。失败不影响下载结果，仅作为警告。
	_, _ = rights.WriteSidecar(finalPath, rights.Metadata{
		Tool:         "OpenMedia",
		ToolVersion:  cfg.ToolVersion,
		SourceURL:    task.URL,
		Extractor:    task.Extractor,
		MediaID:      task.MediaID,
		Title:        task.Title,
		Uploader:     task.Uploader,
		Attestation:  cfg.Attestation,
		DownloadedAt: time.Now().UTC(),
	})

	return queue.Result{OutputPath: finalPath, CoverPath: coverPath, Warning: warning}, nil
}

// isVideoFile 判断输出是否为可转码的视频文件，音频模式不触发转码。
func isVideoFile(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".mp4", ".mkv", ".webm", ".flv", ".mov", ".ts", ".m4v", ".avi":
		return true
	}
	return false
}

// safeRelDir 校验并规范化导入任务的相对目录，拒绝绝对路径与 .. 穿越。
func safeRelDir(rel string) string {
	rel = strings.TrimSpace(rel)
	if rel == "" {
		return ""
	}
	cleaned := filepath.Clean(rel)
	if cleaned == "." || filepath.IsAbs(cleaned) || filepath.VolumeName(cleaned) != "" {
		return ""
	}
	for _, part := range strings.Split(cleaned, string(os.PathSeparator)) {
		if part == "" || part == "." || part == ".." {
			return ""
		}
	}
	return cleaned
}

// stream 启动下载进程，逐行解析进度与最终路径，同时限制 stderr 保留量。
func (r *Runner) stream(ctx context.Context, executable string, args []string, report func(queue.Progress)) (string, []byte, error) {
	cmd := proc.Command(ctx, executable, args...)
	cmd.WaitDelay = 10 * time.Second

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return "", nil, err
	}
	var stderrBuf bytes.Buffer
	cmd.Stderr = &stderrBuf

	if err := cmd.Start(); err != nil {
		return "", stderrBuf.Bytes(), err
	}

	var outputPath string
	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for scanner.Scan() {
		line := scanner.Text()
		switch {
		case strings.HasPrefix(line, progressPrefix):
			if report != nil {
				if progress, ok := parseProgress(line); ok {
					report(progress)
				}
			}
		case strings.HasPrefix(line, filePathPrefix):
			outputPath = strings.TrimSpace(strings.TrimPrefix(line, filePathPrefix))
		}
	}

	waitErr := cmd.Wait()
	stderr := stderrBuf.Bytes()
	if len(stderr) > stderrLimit {
		stderr = stderr[len(stderr)-stderrLimit:]
	}
	if waitErr != nil {
		return outputPath, stderr, waitErr
	}
	return outputPath, stderr, nil
}

func parseProgress(line string) (queue.Progress, bool) {
	payload := strings.TrimPrefix(line, progressPrefix)
	parts := strings.Split(payload, "|")
	if len(parts) < 3 {
		return queue.Progress{}, false
	}
	percentText := strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(parts[0]), "%"))
	percent, err := strconv.ParseFloat(percentText, 64)
	if err != nil {
		return queue.Progress{}, false
	}
	return queue.Progress{
		Percent: percent,
		Speed:   strings.TrimSpace(parts[1]),
		ETA:     strings.TrimSpace(parts[2]),
	}, true
}

// runCommand 执行一次性命令并返回 stdout 与 stderr。
func runCommand(ctx context.Context, executable string, args []string) ([]byte, []byte, error) {
	cmd := proc.Command(ctx, executable, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	return stdout.Bytes(), stderr.Bytes(), err
}

// classifyRunError 把进程错误转换为带建议的用户提示。
func classifyRunError(ctx context.Context, err error, stderr []byte) error {
	if ctx.Err() != nil {
		return &diagnostics.Problem{
			Category: diagnostics.CategoryCancelled,
			Message:  "任务已取消",
			Action:   "如需继续，请点击“继续下载”",
		}
	}
	if errors.Is(err, exec.ErrNotFound) {
		return &diagnostics.Problem{
			Category: diagnostics.CategoryEngineMissing,
			Message:  "找不到下载引擎 yt-dlp",
			Action:   "安装 yt-dlp 并确保在 PATH 中，或在设置中填写绝对路径",
		}
	}
	raw := string(stderr)
	if trimmed := strings.TrimSpace(raw); trimmed != "" {
		problem := diagnostics.Classify(raw)
		problem.Detail = rights.Redact(trimString(trimmed, 600))
		return problem
	}
	return &diagnostics.Problem{
		Category: diagnostics.CategoryUnknown,
		Message:  "下载进程异常退出：" + err.Error(),
		Action:   "查看任务日志后重试，必要时更新 yt-dlp",
	}
}

// formatSelector 把界面画质选项映射为 yt-dlp 格式表达式。
func formatSelector(quality string) string {
	switch quality {
	case "1080":
		return "bv*[height<=1080]+ba/b[height<=1080]"
	case "720":
		return "bv*[height<=720]+ba/b[height<=720]"
	default:
		return "bv*+ba/b"
	}
}

func trimString(s string, limit int) string {
	s = strings.TrimSpace(s)
	runes := []rune(s)
	if len(runes) <= limit {
		return s
	}
	return "…" + string(runes[len(runes)-limit:])
}
