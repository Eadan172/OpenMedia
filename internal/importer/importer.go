// Package importer 解析「主标题 / 分层标题 / 视频链接」清单文本，并生成
// 归档目录结构。解析过程逐行流式处理，内存占用与文件行数无关。
//
// 支持的格式：
//
//	一级标题
//	二级标题
//	https://example.com/a
//	https://example.com/b
//	++++++++++++++
//	另一个合集
//	https://example.com/c
//
// 规则：
//   - 第一个非空文本行作为一级标题；
//   - 链接之前连续出现的文本行按层级依次嵌套，最后一行即末级标题；
//   - 一行可包含一个或多个链接，共享同一层级；
//   - 整行只由 + 组成（至少 3 个）的分隔行表示新的合集，其后的第一个标题
//     重新作为一级标题，各合集互不嵌套；
//   - 以 # 或 * 开头的标注行（不含链接）直接跳过；
//   - 自动清理 BOM、零宽字符、不间断空格、制表符与多余空白。
package importer

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode"
)

const (
	// maxLineBytes 允许单行较长（含多个链接），但避免恶意输入占用内存。
	maxLineBytes = 4 << 20
	// maxDepth 限制目录层级，防止异常文本生成过深路径。
	maxDepth = 6
	// maxSegmentRunes 限制单级目录名长度，规避 Windows 路径上限。
	maxSegmentRunes = 80
)

var (
	// urlPattern 同时捕获非 http 协议，交给调用方校验后统一拒绝，便于报告具体行号。
	urlPattern = regexp.MustCompile(`[a-zA-Z][a-zA-Z0-9+.\-]*://[^\s<>"']+`)
	// windowsReserved 是 Windows 保留设备名，作为目录名时需要加后缀。
	windowsReserved = map[string]bool{
		"CON": true, "PRN": true, "AUX": true, "NUL": true,
		"COM1": true, "COM2": true, "COM3": true, "COM4": true, "COM5": true,
		"COM6": true, "COM7": true, "COM8": true, "COM9": true,
		"LPT1": true, "LPT2": true, "LPT3": true, "LPT4": true, "LPT5": true,
		"LPT6": true, "LPT7": true, "LPT8": true, "LPT9": true,
	}
	// listExtensions 是清单文件常用扩展名，生成根目录名时会被去掉。
	listExtensions = map[string]bool{".txt": true, ".md": true, ".list": true, ".csv": true}
)

// Entry 是一条待下载记录。
type Entry struct {
	URL     string   `json:"url"`
	Folders []string `json:"folders"`
	Line    int      `json:"line"`
}

// Result 是解析结果。
type Result struct {
	RootName     string   `json:"root_name"`
	Entries      []Entry  `json:"entries"`
	TotalLines   int      `json:"total_lines"`
	SkippedLines int      `json:"skipped_lines"`
	Warnings     []string `json:"warnings"`
}

// FolderCount 返回去重后的目录数量，用于预览。
func (r Result) FolderCount() int {
	seen := make(map[string]struct{}, len(r.Entries))
	for _, entry := range r.Entries {
		seen[strings.Join(entry.Folders, "/")] = struct{}{}
	}
	return len(seen)
}

// Parse 从 reader 逐行解析清单。sourceName 用于生成根目录名。
func Parse(reader io.Reader, sourceName string) (Result, error) {
	result := Result{RootName: RootName(sourceName)}

	scanner := bufio.NewScanner(reader)
	scanner.Buffer(make([]byte, 0, 64*1024), maxLineBytes)

	var (
		level1  string
		chain   []string
		seenURL bool
		lineNo  int
	)

	for scanner.Scan() {
		lineNo++
		result.TotalLines++

		line := cleanLine(scanner.Text())
		if line == "" {
			continue
		}
		// 分隔行开启一个新合集：清空层级，让随后的第一个标题重新作为一级目录。
		if isSeparator(line) {
			chain = nil
			seenURL = false
			continue
		}
		if isAnnotation(line) && !urlPattern.MatchString(line) {
			result.SkippedLines++
			continue
		}
		// 标注行即使带链接也去掉前缀标记后继续解析链接。
		line = strings.TrimSpace(strings.TrimLeft(line, "#*"))
		if line == "" {
			result.SkippedLines++
			continue
		}

		urls := extractURLs(line)
		if len(urls) == 0 {
			heading := cleanHeading(line)
			if heading == "" {
				continue
			}
			if level1 == "" {
				level1 = heading
				chain = []string{heading}
				continue
			}
			if len(chain) >= maxDepth {
				result.Warnings = append(result.Warnings,
					fmt.Sprintf("第 %d 行层级超过 %d 层，已忽略更深层级", lineNo, maxDepth))
				continue
			}
			// 第一个链接之后出现的标题视为同级的新末级目录，替换上一末级；
			// 仍只有一级标题时则作为下一级追加。
			if seenURL && len(chain) > 1 {
				chain[len(chain)-1] = heading
			} else {
				chain = append(chain, heading)
			}
			continue
		}

		// 同一行内「标题 + 链接」形式：行内文本作为末级标题。
		inline := strings.TrimSpace(strings.Trim(removeURLs(line), "-–—|:：,，;；"))
		folders := append([]string(nil), chain...)
		if len(folders) == 0 {
			folders = []string{}
		}
		if inline != "" {
			switch {
			case len(folders) == 0:
				folders = append(folders, inline)
			case folders[len(folders)-1] == inline:
				// 与当前末级相同，无需重复。
			case seenURL:
				folders[len(folders)-1] = inline
			default:
				if len(folders) < maxDepth {
					folders = append(folders, inline)
				}
			}
		}
		if len(folders) == 0 {
			result.Warnings = append(result.Warnings,
				fmt.Sprintf("第 %d 行的链接缺少标题，已跳过", lineNo))
			continue
		}

		segments := sanitizeSegments(folders)
		if len(segments) == 0 {
			result.Warnings = append(result.Warnings,
				fmt.Sprintf("第 %d 行的标题清理后为空，已跳过", lineNo))
			continue
		}
		for _, target := range urls {
			result.Entries = append(result.Entries, Entry{
				URL:     target,
				Folders: segments,
				Line:    lineNo,
			})
		}
		// 连续多个链接行共享当前层级，直到出现新的标题行。
		// 必须复制切片，避免后续替换末级标题时修改已生成的条目。
		chain = append([]string(nil), segments...)
		seenURL = true
	}

	if err := scanner.Err(); err != nil {
		return result, fmt.Errorf("读取清单失败：%w", err)
	}
	if len(result.Entries) == 0 {
		return result, fmt.Errorf("未解析到任何视频链接，请检查格式：每个链接上方需有一级/末级标题")
	}
	if result.RootName == "" {
		result.RootName = sanitizeSegment(level1)
	}
	if result.RootName == "" {
		result.RootName = "OpenMedia-import"
	}
	return result, nil
}

// RootName 从上传文件名生成根目录名，去掉清单扩展名并替换 Windows 非法字符。
// 保留扩展名会让目录名变成 “xxx.txt”，既不像归档目录，也容易与同名文件冲突。
func RootName(sourceName string) string {
	normalized := strings.ReplaceAll(sourceName, "\\", "/")
	if idx := strings.LastIndex(normalized, "/"); idx >= 0 {
		normalized = normalized[idx+1:]
	}
	name := strings.TrimSpace(normalized)
	if name == "" || name == "." || name == ".." {
		return ""
	}
	name = sanitizeSegment(name)
	if ext := filepath.Ext(name); listExtensions[strings.ToLower(ext)] {
		name = sanitizeSegment(strings.TrimSuffix(name, ext))
	}
	if len([]rune(name)) > 120 {
		name = string([]rune(name)[:120])
	}
	return name
}

// cleanLine 去除不可见字符并压缩空白。
func cleanLine(raw string) string {
	if raw == "" {
		return ""
	}
	var builder strings.Builder
	builder.Grow(len(raw))
	for _, char := range raw {
		switch {
		case char == '\ufeff':
			continue
		case char >= '\u200b' && char <= '\u200f':
			continue
		case char == '\u2060':
			continue
		case char == '\u00a0' || char == '\u3000' || char == '\t' || char == '\v' || char == '\f':
			builder.WriteRune(' ')
		case unicode.IsControl(char):
			continue
		default:
			builder.WriteRune(char)
		}
	}
	return strings.Join(strings.Fields(builder.String()), " ")
}

func isAnnotation(line string) bool {
	return strings.HasPrefix(line, "#") || strings.HasPrefix(line, "*") ||
		strings.HasPrefix(line, "//") || strings.HasPrefix(line, ">")
}

// isSeparator 判断是否为合集分隔行：整行只由 + 组成（至少 3 个）。
// 用它可以把一份清单拆成多个互不嵌套的合集。
func isSeparator(line string) bool {
	if len(line) < 3 {
		return false
	}
	for _, char := range line {
		if char != '+' {
			return false
		}
	}
	return true
}

func cleanHeading(line string) string {
	line = strings.TrimSpace(line)
	line = strings.Trim(line, "-–—_=*# ")
	if line == "" {
		return ""
	}
	return strings.Join(strings.Fields(line), " ")
}

func extractURLs(line string) []string {
	found := urlPattern.FindAllString(line, -1)
	if len(found) == 0 {
		return nil
	}
	urls := make([]string, 0, len(found))
	for _, raw := range found {
		cleaned := strings.TrimRight(raw, ".,;:!?)]}>，。；：！？）】”、'\"")
		if cleaned == "" {
			continue
		}
		urls = append(urls, cleaned)
	}
	return urls
}

func removeURLs(line string) string {
	return urlPattern.ReplaceAllString(line, " ")
}

func sanitizeSegments(chain []string) []string {
	segments := make([]string, 0, len(chain))
	for _, item := range chain {
		segment := sanitizeSegment(item)
		if segment == "" {
			continue
		}
		if len(segments) > 0 && segments[len(segments)-1] == segment {
			continue
		}
		segments = append(segments, segment)
	}
	if len(segments) > maxDepth {
		segments = segments[:maxDepth]
	}
	return segments
}

// sanitizeSegment 生成安全的单级目录名。
func sanitizeSegment(raw string) string {
	raw = cleanLine(raw)
	if raw == "" {
		return ""
	}
	var builder strings.Builder
	builder.Grow(len(raw))
	for _, char := range raw {
		switch char {
		case '<', '>', ':', '"', '/', '\\', '|', '?', '*':
			builder.WriteRune('_')
		default:
			if unicode.IsControl(char) {
				continue
			}
			builder.WriteRune(char)
		}
	}
	segment := strings.TrimSpace(builder.String())
	segment = strings.TrimRight(segment, ". ")
	if segment == "" || segment == "." || segment == ".." {
		return ""
	}
	if windowsReserved[strings.ToUpper(segment)] {
		segment += "_"
	}
	runes := []rune(segment)
	if len(runes) > maxSegmentRunes {
		segment = string(runes[:maxSegmentRunes])
		segment = strings.TrimRight(segment, ". ")
	}
	return segment
}

// mediaExtensions 是判断「已下载媒体文件」的扩展名集合。
var mediaExtensions = map[string]bool{
	".mp4": true, ".mkv": true, ".webm": true, ".flv": true,
	".ts": true, ".mov": true, ".m4v": true, ".avi": true,
	".mp3": true, ".m4a": true, ".opus": true, ".aac": true,
}

// FindExistingByMediaID 在目录中查找文件名包含 [mediaID] 的已完成媒体文件。
// 用于下载前跳过重复任务；.part / .ytdl 等临时文件与封面、字幕不计入。
func FindExistingByMediaID(dir, mediaID string) (string, bool) {
	mediaID = strings.TrimSpace(mediaID)
	if dir == "" || mediaID == "" {
		return "", false
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", false
	}
	needle := "[" + mediaID + "]"
	lowerNeedle := strings.ToLower(needle)
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		lowerName := strings.ToLower(name)
		if !strings.Contains(lowerName, lowerNeedle) {
			continue
		}
		if strings.HasSuffix(lowerName, ".part") || strings.HasSuffix(lowerName, ".ytdl") ||
			strings.HasSuffix(lowerName, ".tmp") {
			continue
		}
		if !mediaExtensions[strings.ToLower(filepath.Ext(name))] {
			continue
		}
		info, err := entry.Info()
		if err != nil || info.Size() == 0 {
			continue
		}
		return filepath.Join(dir, name), true
	}
	return "", false
}
