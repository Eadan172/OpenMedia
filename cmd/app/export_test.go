package main

import (
	"archive/zip"
	"os"
	"path/filepath"
	"testing"
)

func TestWithinRoot(t *testing.T) {
	root := t.TempDir()

	inside := filepath.Join(root, "视频", "a.mp4")
	if !withinRoot(root, inside) {
		t.Fatalf("%q 应判定为在根目录内", inside)
	}
	if !withinRoot(root, root) {
		t.Fatal("根目录本身应判定为在内")
	}
	if withinRoot(root, filepath.Join(root, "..", "evil.mp4")) {
		t.Fatal("上级目录路径应被拒绝")
	}
	if withinRoot(root, filepath.Join(root, "..", filepath.Base(root)+"-sibling", "a.mp4")) {
		t.Fatal("同名前缀的兄弟目录应被拒绝")
	}
	other := t.TempDir()
	if withinRoot(root, filepath.Join(other, "a.mp4")) {
		t.Fatal("其他目录应被拒绝")
	}
}

func TestWriteArchive(t *testing.T) {
	root := t.TempDir()
	videoDir := filepath.Join(root, "Video")
	if err := os.MkdirAll(videoDir, 0o755); err != nil {
		t.Fatal(err)
	}
	video := filepath.Join(videoDir, "示例 [id].mp4")
	sidecar := filepath.Join(videoDir, "示例 [id].rights.json")
	if err := os.WriteFile(video, []byte("video-bytes"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(sidecar, []byte(`{"tool":"OpenMedia"}`), 0o644); err != nil {
		t.Fatal(err)
	}

	target := filepath.Join(t.TempDir(), "export.zip")
	entries := []archiveEntry{
		{Path: video, Name: "Video/示例 [id].mp4"},
		{Path: sidecar, Name: "Video/示例 [id].rights.json"},
	}
	if err := writeArchive(target, entries); err != nil {
		t.Fatalf("打包失败：%v", err)
	}

	reader, err := zip.OpenReader(target)
	if err != nil {
		t.Fatalf("打开 ZIP 失败：%v", err)
	}
	defer reader.Close()

	names := make(map[string]bool)
	for _, file := range reader.File {
		names[file.Name] = true
	}
	if len(reader.File) != 2 {
		t.Fatalf("ZIP 条目数不正确：%d", len(reader.File))
	}
	if !names["Video/示例 [id].mp4"] || !names["Video/示例 [id].rights.json"] {
		t.Fatalf("ZIP 内路径不正确：%v", names)
	}
}
