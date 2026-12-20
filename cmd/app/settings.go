package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/openmedia/openmedia/internal/rights"
)

// Settings 是持久化到用户数据目录的本地配置。
// Cookie 只保存 cookies.txt 路径或浏览器名，不保存 Cookie 内容本身。
type Settings struct {
	YtDlpPath              string `json:"ytdlp_path"`
	FFmpegPath             string `json:"ffmpeg_path"`
	OutputDir              string `json:"output_dir"`
	ImportRoot             string `json:"import_root"`
	Quality                string `json:"quality"`
	MaxConcurrency         int    `json:"max_concurrency"`
	SubtitleLanguages      string `json:"subtitle_languages"`
	FilenameTemplate       string `json:"filename_template"`
	DownloadSubtitles      bool   `json:"download_subtitles"`
	DownloadThumbnail      bool   `json:"download_thumbnail"`
	CompatibilityTranscode bool   `json:"compatibility_transcode"`
	// CookiesFile 是 Netscape 格式 cookies.txt 的本地路径；
	// CookiesBrowser 指定从哪个已登录的浏览器读取 Cookie。文件优先。
	CookiesFile    string             `json:"cookies_file"`
	CookiesBrowser string             `json:"cookies_browser"`
	Attestation    rights.Attestation `json:"attestation"`
}

// settingsStore 负责配置文件的读写，写入使用临时文件 + 重命名，避免半写状态。
type settingsStore struct {
	mu      sync.Mutex
	path    string
	current Settings
}

func defaultOutputDir() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return "downloads"
	}
	return filepath.Join(home, "Videos", "OpenMedia")
}

func defaultSettings() Settings {
	return Settings{
		OutputDir:         defaultOutputDir(),
		Quality:           "best",
		MaxConcurrency:    2,
		SubtitleLanguages: "zh-Hans,zh-Hant,zh,en",
		FilenameTemplate:  "%(extractor)s/%(uploader,channel|Unknown)s/%(title).180B [%(id)s].%(ext)s",
	}
}

func loadSettings(path string) (*settingsStore, error) {
	store := &settingsStore{path: path, current: defaultSettings()}

	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return store, store.persistLocked(store.current)
	}
	if err != nil {
		return nil, fmt.Errorf("读取设置失败：%w", err)
	}
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &store.current); err != nil {
			return nil, fmt.Errorf("设置文件损坏：%w", err)
		}
	}
	store.current = normalizeSettings(store.current)
	return store, nil
}

// Snapshot 返回当前设置的副本。
func (s *settingsStore) Snapshot() Settings {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.current
}

// OverrideOutputDir 仅修改内存中的输出目录（用于 -output 参数），不写入磁盘。
func (s *settingsStore) OverrideOutputDir(dir string) {
	if strings.TrimSpace(dir) == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.current.OutputDir = dir
}

// OverrideImportRoot 仅修改内存中的批量导入根目录（用于 -import-root 参数）。
func (s *settingsStore) OverrideImportRoot(dir string) {
	if strings.TrimSpace(dir) == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.current.ImportRoot = dir
}

// Save 规范化并持久化设置。授权声明不允许通过该入口被清除。
func (s *settingsStore) Save(next Settings) (Settings, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	next.Attestation = s.current.Attestation
	next = normalizeSettings(next)
	if err := s.persistLocked(next); err != nil {
		return s.current, err
	}
	s.current = next
	return s.current, nil
}

// AcceptAttestation 记录用户对授权声明的确认。
func (s *settingsStore) AcceptAttestation() (Settings, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	updated := s.current
	updated.Attestation = rights.Accept()
	if err := s.persistLocked(updated); err != nil {
		return s.current, err
	}
	s.current = updated
	return s.current, nil
}

func (s *settingsStore) persistLocked(next Settings) error {
	payload, err := json.MarshalIndent(next, "", "  ")
	if err != nil {
		return err
	}
	payload = append(payload, '\n')

	if dir := filepath.Dir(s.path); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return fmt.Errorf("创建配置目录失败：%w", err)
		}
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, payload, 0o600); err != nil {
		return fmt.Errorf("写入设置失败：%w", err)
	}
	if err := os.Rename(tmp, s.path); err != nil {
		return fmt.Errorf("替换设置文件失败：%w", err)
	}
	return nil
}

func normalizeSettings(in Settings) Settings {
	defaults := defaultSettings()

	if strings.TrimSpace(in.OutputDir) == "" {
		in.OutputDir = defaults.OutputDir
	}
	switch in.Quality {
	case "best", "1080", "720", "audio":
	default:
		in.Quality = defaults.Quality
	}
	if in.MaxConcurrency < 1 {
		in.MaxConcurrency = 1
	}
	if in.MaxConcurrency > 4 {
		in.MaxConcurrency = 4
	}
	if strings.TrimSpace(in.SubtitleLanguages) == "" {
		in.SubtitleLanguages = defaults.SubtitleLanguages
	}
	if strings.TrimSpace(in.FilenameTemplate) == "" {
		in.FilenameTemplate = defaults.FilenameTemplate
	}
	in.CookiesFile = strings.TrimSpace(in.CookiesFile)
	in.CookiesBrowser = normalizeCookieBrowser(in.CookiesBrowser)
	return in
}

// cookieBrowsers 是 yt-dlp --cookies-from-browser 支持的浏览器名。
var cookieBrowsers = map[string]bool{
	"chrome": true, "chromium": true, "edge": true, "firefox": true,
	"brave": true, "opera": true, "vivaldi": true, "safari": true,
}

// normalizeCookieBrowser 只接受白名单内的浏览器名，其余一律视为不使用。
// 名称会直接作为命令行参数传给 yt-dlp，白名单可避免参数注入。
func normalizeCookieBrowser(value string) string {
	name := strings.ToLower(strings.TrimSpace(value))
	if cookieBrowsers[name] {
		return name
	}
	return ""
}
