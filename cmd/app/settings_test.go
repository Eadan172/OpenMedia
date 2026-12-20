package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestNormalizeSettings(t *testing.T) {
	out := normalizeSettings(Settings{MaxConcurrency: 9, Quality: "4k", DownloadSubtitles: true})
	if out.MaxConcurrency != 4 {
		t.Fatalf("并发上限应被钳制为 4，实际：%d", out.MaxConcurrency)
	}
	if out.Quality != "best" {
		t.Fatalf("非法画质应回退为 best，实际：%q", out.Quality)
	}
	if out.OutputDir == "" {
		t.Fatal("输出目录应回填默认值")
	}
	if !out.DownloadSubtitles {
		t.Fatal("布尔设置应保留")
	}

	if got := normalizeSettings(Settings{MaxConcurrency: 0}).MaxConcurrency; got != 1 {
		t.Fatalf("并发下限应为 1，实际：%d", got)
	}
	if got := normalizeSettings(Settings{Quality: "audio"}).Quality; got != "audio" {
		t.Fatalf("仅音频模式应被接受，实际：%q", got)
	}
}

func TestNormalizeCookieBrowser(t *testing.T) {
	cases := map[string]string{
		"chrome":         "chrome",
		"Edge":           "edge",
		"  firefox  ":    "firefox",
		"unknown":        "",
		"chrome:Default": "", // 只接受白名单内的浏览器名，避免参数注入
		"":               "",
	}
	for input, want := range cases {
		if got := normalizeCookieBrowser(input); got != want {
			t.Fatalf("normalizeCookieBrowser(%q) = %q，期望 %q", input, got, want)
		}
	}
}

func TestSettingsPersistenceAndAttestation(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	store, err := loadSettings(path)
	if err != nil {
		t.Fatalf("初始化设置失败：%v", err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("首次加载应写入默认设置文件：%v", err)
	}

	accepted, err := store.AcceptAttestation()
	if err != nil {
		t.Fatalf("记录授权声明失败：%v", err)
	}
	if !accepted.Attestation.Accepted() {
		t.Fatal("授权声明应处于有效状态")
	}

	saved, err := store.Save(Settings{Quality: "720", MaxConcurrency: 3})
	if err != nil {
		t.Fatalf("保存设置失败：%v", err)
	}
	if saved.Quality != "720" || saved.MaxConcurrency != 3 {
		t.Fatalf("保存结果不正确：%+v", saved)
	}
	if !saved.Attestation.Accepted() {
		t.Fatal("保存设置不应清空授权声明")
	}

	reloaded, err := loadSettings(path)
	if err != nil {
		t.Fatalf("重新加载失败：%v", err)
	}
	snapshot := reloaded.Snapshot()
	if snapshot.Quality != "720" || !snapshot.Attestation.Accepted() {
		t.Fatalf("持久化内容不正确：%+v", snapshot)
	}
}

func TestNormalizeQuality(t *testing.T) {
	cases := []struct {
		requested string
		fallback  string
		expected  string
	}{
		{"1080", "best", "1080"},
		{"audio", "best", "audio"},
		{"unknown", "720", "720"},
		{"unknown", "invalid", "best"},
		{"", "", "best"},
	}
	for _, testCase := range cases {
		if got := normalizeQuality(testCase.requested, testCase.fallback); got != testCase.expected {
			t.Fatalf("normalizeQuality(%q, %q) = %q，期望 %q", testCase.requested, testCase.fallback, got, testCase.expected)
		}
	}
}
