// Package rights 把版权保护、隐私保护与本地访问控制实现为强制逻辑，
// 而不是只写在免责声明里。
//
// 三个职责：
//  1. 授权声明（Attestation）：用户必须在提交下载前确认有权保存内容，
//     该确认随任务写入版权元数据 sidecar；
//  2. 版权元数据（Metadata）：每个下载文件旁生成 .rights.json，记录来源与授权声明；
//  3. 隐私保护（Redact）：日志与错误信息中屏蔽 Cookie、Authorization 等敏感串。
package rights

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// TermsVersion 是授权声明的版本号。条款文案变更时必须递增，
// 用户需重新确认后才能继续提交下载。
const TermsVersion = "2026-12-01"

// Terms 是提交下载前必须确认的授权声明。
const Terms = "我确认：我只下载本人拥有版权、已获得授权，或平台条款与当地法律允许保存的内容；我不会绕过 DRM、付费墙、登录限制或地区限制，也不会将下载内容用于未获授权的传播或商业用途。"

// Attestation 记录用户对授权声明的确认状态。
type Attestation struct {
	Acknowledged bool       `json:"acknowledged"`
	Version      string     `json:"version"`
	AcceptedAt   *time.Time `json:"accepted_at,omitempty"`
}

// Accepted 判断当前声明是否有效（已确认、版本一致、存在确认时间）。
func (a Attestation) Accepted() bool {
	return a.Acknowledged && a.Version == TermsVersion && a.AcceptedAt != nil
}

// Accept 生成一条新的确认记录。
func Accept() Attestation {
	now := time.Now().UTC()
	return Attestation{Acknowledged: true, Version: TermsVersion, AcceptedAt: &now}
}

// SidecarSuffix 是版权元数据文件后缀。
const SidecarSuffix = ".rights.json"

// MetadataNotice 会写入每个 sidecar，避免被误读为版权归属证明。
const MetadataNotice = "本文件由 OpenMedia 在本地生成，仅记录内容来源与用户授权声明，不代表内容版权归属，也不构成任何再分发授权。"

// Metadata 是下载文件的版权元数据，保存为同名 .rights.json 文件。
type Metadata struct {
	Tool         string      `json:"tool"`
	ToolVersion  string      `json:"tool_version"`
	SourceURL    string      `json:"source_url"`
	Extractor    string      `json:"extractor,omitempty"`
	MediaID      string      `json:"media_id,omitempty"`
	Title        string      `json:"title,omitempty"`
	Uploader     string      `json:"uploader,omitempty"`
	DownloadedAt time.Time   `json:"downloaded_at"`
	Attestation  Attestation `json:"attestation"`
	Notice       string      `json:"notice"`
}

// WriteSidecar 在输出文件同目录写入版权元数据。
// 写入失败不应让下载任务失败，调用方可以将错误记录为警告。
func WriteSidecar(outputPath string, meta Metadata) (string, error) {
	if outputPath == "" {
		return "", os.ErrInvalid
	}
	if meta.Notice == "" {
		meta.Notice = MetadataNotice
	}
	if meta.DownloadedAt.IsZero() {
		meta.DownloadedAt = time.Now().UTC()
	}
	dir := filepath.Dir(outputPath)
	base := strings.TrimSuffix(filepath.Base(outputPath), filepath.Ext(outputPath))
	target := filepath.Join(dir, base+SidecarSuffix)

	payload, err := json.MarshalIndent(meta, "", "  ")
	if err != nil {
		return "", err
	}
	payload = append(payload, '\n')
	if err := os.WriteFile(target, payload, 0o644); err != nil {
		return "", err
	}
	return target, nil
}

// redactRules 覆盖常见认证信息的书写形式。
var redactRules = []struct {
	pattern     *regexp.Regexp
	replacement string
}{
	{regexp.MustCompile(`(?i)(cookie\s*[:=]\s*)[^\r\n]+`), "${1}[已隐藏]"},
	{regexp.MustCompile(`(?i)(set-cookie\s*:\s*)[^\r\n]+`), "${1}[已隐藏]"},
	{regexp.MustCompile(`(?i)(authorization\s*[:=]\s*)[^\r\n]+`), "${1}[已隐藏]"},
	{regexp.MustCompile(`(?i)(--cookies(?:-from-browser)?\s+)\S+`), "${1}[已隐藏]"},
	{regexp.MustCompile(`(?i)(bearer\s+)[A-Za-z0-9._\-]+`), "${1}[已隐藏]"},
	{regexp.MustCompile(`(?i)((?:token|passwd|password|secret)\s*[=:]\s*)[^\s&,;]+`), "${1}[已隐藏]"},
}

// Redact 屏蔽字符串中的认证信息。所有写日志与返回前端的错误文本都应经过它。
func Redact(s string) string {
	for _, rule := range redactRules {
		s = rule.pattern.ReplaceAllString(s, rule.replacement)
	}
	return s
}
