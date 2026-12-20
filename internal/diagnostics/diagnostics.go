// Package diagnostics 负责外部依赖自检、失败原因归类，以及把技术错误
// 翻译成用户可读的提示与下一步建议。
//
// 设计原则：错误提示必须说明“能做什么”，而不是只回显 yt-dlp 的原始报错。
package diagnostics

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"

	"github.com/openmedia/openmedia/internal/proc"
)

// Category 是失败原因分类，写入数据库 error_code 字段，供 UI 分组展示。
type Category string

const (
	CategoryEngineMissing     Category = "engine_missing"
	CategoryFFmpegMissing     Category = "ffmpeg_missing"
	CategoryCookieRequired    Category = "cookie_required"
	CategoryLoginRequired     Category = "login_required"
	CategoryPrivate           Category = "private_or_removed"
	CategoryGeoBlocked        Category = "geo_blocked"
	CategoryFormatUnavailable Category = "format_unavailable"
	CategoryNetwork           Category = "network_error"
	CategoryDiskFull          Category = "disk_full"
	CategoryExtractorOutdated Category = "extractor_outdated"
	CategoryCancelled         Category = "cancelled"
	CategoryUnknown           Category = "unknown"
)

// Problem 是带有用户提示与建议动作的错误类型。
// downloader 返回该类型，queue 通过 errors.As 提取分类写库。
type Problem struct {
	Category Category `json:"category"`
	Message  string   `json:"message"`
	Action   string   `json:"action"`
	Detail   string   `json:"detail,omitempty"`
}

// Error 实现 error 接口，输出同时包含原因与建议。
func (p *Problem) Error() string {
	if p.Action == "" {
		return p.Message
	}
	return p.Message + "｜建议：" + p.Action
}

type rule struct {
	category Category
	keywords []string
	message  string
	action   string
}

// 关键词表按优先级从具体到宽泛排列，命中即返回。
var rules = []rule{
	{
		category: CategoryEngineMissing,
		keywords: []string{"executable file not found", "cannot find the file specified", "yt-dlp not found"},
		message:  "找不到下载引擎 yt-dlp",
		action:   "把 yt-dlp.exe 放入程序目录或上一级目录的 runtime 文件夹，或安装到 PATH；也可在设置中填写路径",
	},
	{
		category: CategoryFFmpegMissing,
		keywords: []string{"ffmpeg not found", "ffprobe not found", "ffmpeg-location"},
		message:  "无法调用 FFmpeg，音视频无法合并",
		action:   "把 ffmpeg.exe 放入程序目录或上一级目录的 runtime 文件夹，或安装到 PATH；也可在设置中填写路径",
	},
	{
		category: CategoryCookieRequired,
		keywords: []string{
			"could not copy chrome cookie database",
			"failed to decrypt", "unable to decrypt",
			"fresh cookies", "cookies are needed", "use --cookies",
			"cookie file", "cookies.txt", "cookie database",
		},
		message: "需要 Cookie 才能继续",
		action:  "在设置页选择浏览器登录态，或指定导出的 cookies.txt；浏览器正在运行会占用 Cookie 数据库，请先关闭浏览器再试",
	},
	{
		category: CategoryLoginRequired,
		keywords: []string{"sign in to confirm", "login required", "requires authentication", "please log in", "需要登录"},
		message:  "该内容要求登录后访问",
		action:   "在设置页配置 Cookie（浏览器登录态或 cookies.txt）后重试；OpenMedia 不会代管账号，也不会上传登录信息",
	},
	{
		category: CategoryPrivate,
		keywords: []string{"private video", "video unavailable", "has been removed", "does not exist", "账号已注销", "稿件不可见"},
		message:  "内容不可访问（私有、已删除或权限受限）",
		action:   "检查链接是否有效、是否有访问权限，不要尝试绕过访问控制",
	},
	{
		category: CategoryGeoBlocked,
		keywords: []string{"not available in your country", "geo restricted", "geo-restricted", "地区限制"},
		message:  "当前地区无法访问该内容",
		action:   "遵守平台规则；OpenMedia 不提供规避地区限制的功能",
	},
	{
		category: CategoryFormatUnavailable,
		keywords: []string{"requested format is not available", "no video formats found", "no formats found"},
		message:  "没有匹配所选画质的可用格式",
		action:   "重新解析该链接，或改用“最佳可用”画质重试",
	},
	{
		category: CategoryDiskFull,
		keywords: []string{"no space left", "disk full", "not enough space", "磁盘空间不足"},
		message:  "保存空间不足",
		action:   "清理磁盘或更换输出目录后重试",
	},
	{
		category: CategoryNetwork,
		keywords: []string{
			"connection reset", "timed out", "timeout", "temporary failure",
			"network is unreachable", "http error 5", "failed to resolve",
			"name or service not known", "getaddrinfo", "nodename nor servname",
			"temporary failure in name resolution", "errno 11001",
			"connection refused", "no route to host", "unable to connect",
			"failed to establish", "ssl error", "tls handshake error",
			"certificate verify failed",
		},
		message: "网络中断或平台响应异常",
		action:  "检查网络后重试；支持续传的格式会从断点继续",
	},
	{
		category: CategoryExtractorOutdated,
		keywords: []string{"unable to extract", "no suitable extractor", "unsupported url", "extractor error"},
		message:  "解析器可能已过期或暂不支持该页面",
		action:   "更新 yt-dlp 后重试；平台接口变更会直接影响可用性",
	},
	{
		category: CategoryCancelled,
		keywords: []string{"context canceled", "signal: killed", "operation was canceled"},
		message:  "任务已取消",
		action:   "如需继续，请点击“继续下载”",
	},
}

// Classify 根据 yt-dlp / FFmpeg 的输出归类失败原因。
func Classify(raw string) *Problem {
	detail := tail(raw, 600)
	lower := strings.ToLower(raw)
	for _, r := range rules {
		for _, kw := range r.keywords {
			if strings.Contains(lower, strings.ToLower(kw)) {
				return &Problem{Category: r.category, Message: r.message, Action: r.action, Detail: detail}
			}
		}
	}
	return &Problem{
		Category: CategoryUnknown,
		Message:  "下载失败，未能自动识别原因",
		Action:   "查看任务日志；必要时更新 yt-dlp 或更换链接重试",
		Detail:   detail,
	}
}

// ClassifyErr 在保留已有 Problem 的前提下归类任意错误。
func ClassifyErr(err error) *Problem {
	if err == nil {
		return nil
	}
	var problem *Problem
	if errors.As(err, &problem) {
		return problem
	}
	return Classify(err.Error())
}

// tail 只保留输出末尾若干字符，避免把整段日志塞进数据库。
func tail(s string, limit int) string {
	s = strings.TrimSpace(s)
	if len(s) <= limit {
		return s
	}
	return "…" + s[len(s)-limit:]
}

// ToolStatus 描述一个外部工具的可检测状态。
type ToolStatus struct {
	Name      string `json:"name"`
	Path      string `json:"path"`
	Version   string `json:"version"`
	Available bool   `json:"available"`
	Error     string `json:"error,omitempty"`
}

// Report 是依赖自检结果。
type Report struct {
	Ready bool         `json:"ready"`
	Tools []ToolStatus `json:"tools"`
	Notes []string     `json:"notes"`
}

// Summary 返回一行可直接展示的摘要，用于启动日志与界面顶部状态。
func (r Report) Summary() string {
	if r.Ready {
		return "依赖检查通过：yt-dlp 与 FFmpeg 均可用"
	}
	var missing []string
	for _, tool := range r.Tools {
		if !tool.Available {
			missing = append(missing, tool.Name)
		}
	}
	return "依赖缺失：" + strings.Join(missing, "、") + "（功能将受限）"
}

// Check 探测 yt-dlp 与 FFmpeg。传入空路径时从 PATH 查找。
func Check(ctx context.Context, ytdlpPath, ffmpegPath string) Report {
	tools := []ToolStatus{
		probe(ctx, "yt-dlp", ytdlpPath, "--version"),
		probe(ctx, "FFmpeg", ffmpegPath, "-version"),
	}
	report := Report{Tools: tools, Ready: true}
	for _, tool := range tools {
		if !tool.Available {
			report.Ready = false
		}
	}
	if !report.Ready {
		report.Notes = append(report.Notes, "依赖缺失时仍可浏览历史记录与设置，但无法解析或下载新链接")
	}
	return report
}

func probe(ctx context.Context, name, path string, args ...string) ToolStatus {
	status := ToolStatus{Name: name, Path: path}
	resolved, err := exec.LookPath(path)
	if err != nil || path == "" {
		// path 为空表示从 PATH 查找。
		if path == "" {
			resolved, err = exec.LookPath(lookupName(name))
		}
	}
	if err != nil {
		status.Error = "未在 PATH 中找到可执行文件"
		return status
	}
	status.Path = resolved

	runCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	cmd := proc.Command(runCtx, resolved, args...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		status.Error = "执行失败：" + strings.TrimSpace(string(out))
		return status
	}
	status.Available = true
	status.Version = firstLine(string(out))
	return status
}

func lookupName(displayName string) string {
	if displayName == "FFmpeg" {
		return "ffmpeg"
	}
	return "yt-dlp"
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if idx := strings.IndexAny(s, "\r\n"); idx >= 0 {
		s = s[:idx]
	}
	if len(s) > 160 {
		s = s[:160]
	}
	return s
}

// DescribeMissing 生成缺失依赖的可读说明。
func DescribeMissing(status ToolStatus) string {
	return fmt.Sprintf("%s 不可用：%s", status.Name, status.Error)
}
