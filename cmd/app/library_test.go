package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/openmedia/openmedia/internal/queue"
	"github.com/openmedia/openmedia/internal/rights"
)

func writeTestFile(t *testing.T, path string, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func seedCompletedTask(t *testing.T, env *testEnv, id, mediaID string) (queue.Task, string) {
	t.Helper()
	root := env.app.settings.Snapshot().OutputDir
	mediaPath := filepath.Join(root, "Channel", "示例视频 ["+mediaID+"].mp4")
	writeTestFile(t, mediaPath, "video-bytes")
	writeTestFile(t, filepath.Join(root, "Channel", "示例视频 ["+mediaID+"].cover.jpg"), "cover-bytes")
	writeTestFile(t, filepath.Join(root, "Channel", "示例视频 ["+mediaID+"]"+rights.SidecarSuffix), `{"tool":"OpenMedia"}`)
	writeTestFile(t, filepath.Join(root, "Channel", "示例视频 ["+mediaID+"].zh-Hans.vtt"), "WEBVTT")
	writeTestFile(t, filepath.Join(root, "Channel", "示例视频 ["+mediaID+"].mp4.part"), "partial")
	writeTestFile(t, filepath.Join(root, "Channel", "无关文件.txt"), "keep-me")

	now := time.Now().UTC()
	task := queue.Task{
		ID:           id,
		URL:          "https://example.com/" + mediaID,
		CanonicalURL: "https://example.com/" + mediaID,
		Extractor:    "Test",
		MediaID:      mediaID,
		Title:        "示例视频",
		Uploader:     "频道",
		Quality:      "best",
		Status:       queue.StatusCompleted,
		OutputPath:   mediaPath,
		CoverPath:    filepath.Join(root, "Channel", "示例视频 ["+mediaID+"].cover.jpg"),
		CreatedAt:    now,
		UpdatedAt:    now,
	}
	if err := env.app.store.Save(context.Background(), task); err != nil {
		t.Fatal(err)
	}
	return task, mediaPath
}

func TestPurgeAssociatedFilesDeletesAllDerivedFiles(t *testing.T) {
	env := newTestEnv(t)
	task, mediaPath := seedCompletedTask(t, env, "purge-1", "m-purge-1")

	removed, warnings := env.app.purgeAssociatedFiles(task, true)
	if len(warnings) != 0 {
		t.Fatalf("不应有删除警告：%v", warnings)
	}
	if len(removed) != 5 {
		t.Fatalf("应删除 5 个关联文件，实际 %d：%v", len(removed), removed)
	}

	dir := filepath.Dir(mediaPath)
	for _, name := range []string{
		"示例视频 [m-purge-1].mp4",
		"示例视频 [m-purge-1].cover.jpg",
		"示例视频 [m-purge-1]" + rights.SidecarSuffix,
		"示例视频 [m-purge-1].zh-Hans.vtt",
		"示例视频 [m-purge-1].mp4.part",
	} {
		if _, err := os.Stat(filepath.Join(dir, name)); !os.IsNotExist(err) {
			t.Fatalf("%s 应已被删除", name)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "无关文件.txt")); err != nil {
		t.Fatal("无关文件不应被删除")
	}
}

func TestPurgeKeepsMediaWhenNotRequested(t *testing.T) {
	env := newTestEnv(t)
	task, mediaPath := seedCompletedTask(t, env, "purge-2", "m-purge-2")

	if _, warnings := env.app.purgeAssociatedFiles(task, false); len(warnings) != 0 {
		t.Fatalf("不应有警告：%v", warnings)
	}
	if _, err := os.Stat(mediaPath); err != nil {
		t.Fatal("未勾选删除媒体文件时应保留视频")
	}
	cover := filepath.Join(filepath.Dir(mediaPath), "示例视频 [m-purge-2].cover.jpg")
	if _, err := os.Stat(cover); !os.IsNotExist(err) {
		t.Fatal("封面属于派生物，应被删除")
	}
}

func TestDeleteHistoryWithPurgeOverHTTP(t *testing.T) {
	env := newTestEnv(t)
	task, mediaPath := seedCompletedTask(t, env, "purge-3", "m-purge-3")

	response, payload := env.request(t, "DELETE", "/api/history/purge-3?purge=1&media=1", "", true)
	if response.StatusCode != 200 {
		t.Fatalf("删除应返回 200，实际 %d：%s", response.StatusCode, payload)
	}
	if _, err := os.Stat(mediaPath); !os.IsNotExist(err) {
		t.Fatal("媒体文件应已被删除")
	}
	if _, found, _ := env.app.store.Get(context.Background(), task.ID); found {
		t.Fatal("历史记录应已被删除")
	}

	// 重复删除应返回 404，避免前端误判成功。
	response, _ = env.request(t, "DELETE", "/api/history/purge-3?purge=1&media=1", "", true)
	if response.StatusCode != 404 {
		t.Fatalf("重复删除应返回 404，实际 %d", response.StatusCode)
	}
}

func TestCoverEndpointWithQueryToken(t *testing.T) {
	env := newTestEnv(t)
	task, _ := seedCompletedTask(t, env, "cover-1", "m-cover-1")

	// 无令牌应被拒绝。
	response, _ := env.request(t, "GET", "/api/history/cover-1/cover", "", false)
	if response.StatusCode != 403 {
		t.Fatalf("缺少令牌应返回 403，实际 %d", response.StatusCode)
	}

	// img 标签无法带请求头，允许通过查询参数传递令牌。
	response, payload := env.request(t, "GET", "/api/history/cover-1/cover?token="+env.token, "", false)
	if response.StatusCode != 200 {
		t.Fatalf("封面接口应返回 200，实际 %d：%s", response.StatusCode, payload)
	}
	if string(payload) != "cover-bytes" {
		t.Fatalf("封面内容不正确：%q", payload)
	}
	if response.Header.Get("Content-Type") != "image/jpeg" {
		t.Fatalf("Content-Type 应为 image/jpeg，实际 %q", response.Header.Get("Content-Type"))
	}

	// 记录中存在封面路径，接口不应尝试重新生成。
	stored, _, _ := env.app.store.Get(context.Background(), task.ID)
	if stored.CoverPath != task.CoverPath {
		t.Fatalf("封面路径未持久化：%q", stored.CoverPath)
	}
}
