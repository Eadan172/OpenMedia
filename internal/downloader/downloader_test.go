package downloader

import (
	"testing"
)

func TestValidateURL(t *testing.T) {
	valid := []string{
		"https://www.bilibili.com/video/BV1xx411c7mD",
		"http://example.com/a.mp4",
		"https://example.com/watch?v=1&t=2",
	}
	for _, raw := range valid {
		if _, err := ValidateURL(raw); err != nil {
			t.Fatalf("ValidateURL(%q) 期望通过，实际错误：%v", raw, err)
		}
	}

	invalid := []string{
		"",
		"   ",
		"ftp://example.com/a.mp4",
		"javascript:alert(1)",
		"file:///tmp/hosts",
		"--exec=calc",
		"https://",
	}
	for _, raw := range invalid {
		if _, err := ValidateURL(raw); err == nil {
			t.Fatalf("ValidateURL(%q) 期望被拒绝，实际通过", raw)
		}
	}
}

func TestFormatSelector(t *testing.T) {
	cases := map[string]string{
		"best":  "bv*+ba/b",
		"1080":  "bv*[height<=1080]+ba/b[height<=1080]",
		"720":   "bv*[height<=720]+ba/b[height<=720]",
		"other": "bv*+ba/b",
	}
	for quality, want := range cases {
		if got := formatSelector(quality); got != want {
			t.Fatalf("formatSelector(%q) = %q，期望 %q", quality, got, want)
		}
	}
}

func TestParseProgress(t *testing.T) {
	progress, ok := parseProgress(progressPrefix + " 42.5%|1.20MiB/s|00:12")
	if !ok {
		t.Fatal("期望解析成功")
	}
	if progress.Percent != 42.5 || progress.Speed != "1.20MiB/s" || progress.ETA != "00:12" {
		t.Fatalf("解析结果不符：%+v", progress)
	}

	if _, ok := parseProgress(progressPrefix + "N/A|N/A|N/A"); ok {
		t.Fatal("N/A 进度不应解析成功")
	}
	if _, ok := parseProgress("普通日志行"); ok {
		t.Fatal("非进度行不应解析成功")
	}
}

func TestIsVideoFile(t *testing.T) {
	video := []string{"a.mp4", "a.MKV", "b.WebM", "c.ts", "d.mov", "e.flv", "f.m4v", "g.avi"}
	for _, path := range video {
		if !isVideoFile(path) {
			t.Fatalf("%q 应视为视频", path)
		}
	}
	notVideo := []string{"a.mp3", "a.m4a", "a.jpg", "a.vtt", "a"}
	for _, path := range notVideo {
		if isVideoFile(path) {
			t.Fatalf("%q 不应视为视频", path)
		}
	}
}

func TestMediaInfoHelpers(t *testing.T) {
	info := MediaInfo{
		Extractor:    "Bilibili",
		ExtractorKey: "",
		Channel:      "频道",
		Formats: []Format{
			{Height: 720},
			{Height: 1080},
			{Height: 720},
			{Height: 0},
		},
	}
	if info.Creator() != "频道" {
		t.Fatalf("Creator 应回退到频道，实际：%q", info.Creator())
	}
	if info.ExtractorName() != "Bilibili" {
		t.Fatalf("ExtractorName 应回退到 extractor，实际：%q", info.ExtractorName())
	}
	resolutions := info.Resolutions()
	if len(resolutions) != 2 || resolutions[0] != 1080 || resolutions[1] != 720 {
		t.Fatalf("Resolutions 去重排序不正确：%v", resolutions)
	}
}

func TestRunnerDefaults(t *testing.T) {
	runner := New(Options{})
	opts := runner.Options()
	if opts.YtDlpPath != "yt-dlp" {
		t.Fatalf("默认应使用 PATH 中的 yt-dlp，实际：%q", opts.YtDlpPath)
	}
	if opts.FilenameTemplate != defaultTemplate {
		t.Fatalf("默认命名模板不正确：%q", opts.FilenameTemplate)
	}
	if opts.SubtitleLangs == "" {
		t.Fatal("默认字幕语言不应为空")
	}

	runner.Update(Options{OutputDir: "/tmp/out", CompatibilityTranscode: true})
	opts = runner.Options()
	if opts.OutputDir != "/tmp/out" || !opts.CompatibilityTranscode {
		t.Fatalf("Update 未生效：%+v", opts)
	}
	runner.Update(Options{OutputDir: ""})
	if runner.Options().OutputDir != "/tmp/out" {
		t.Fatal("空值不应覆盖已有输出目录")
	}
}

func TestCookieArgs(t *testing.T) {
	if got := cookieArgs(Options{}); got != nil {
		t.Fatalf("未配置 Cookie 时不应追加参数：%v", got)
	}
	got := cookieArgs(Options{CookiesFile: "C:/cookies.txt", CookiesBrowser: "chrome"})
	if len(got) != 2 || got[0] != "--cookies" || got[1] != "C:/cookies.txt" {
		t.Fatalf("cookies 文件应优先于浏览器：%v", got)
	}
	got = cookieArgs(Options{CookiesBrowser: "edge"})
	if len(got) != 2 || got[0] != "--cookies-from-browser" || got[1] != "edge" {
		t.Fatalf("浏览器 Cookie 参数不正确：%v", got)
	}
}

func TestRuntimeArgs(t *testing.T) {
	if got := runtimeArgs(Options{}); got != nil {
		t.Fatalf("未探测到运行时时不应追加参数：%v", got)
	}
	got := runtimeArgs(Options{JSRuntime: "node"})
	if len(got) != 2 || got[0] != "--js-runtimes" || got[1] != "node" {
		t.Fatalf("JS 运行时参数不正确：%v", got)
	}
}
