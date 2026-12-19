package history

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"github.com/openmedia/openmedia/internal/queue"
)

func newTask(id, mediaID, title string, status queue.Status) queue.Task {
	now := time.Now().UTC()
	return queue.Task{
		ID:           id,
		URL:          "https://example.com/" + mediaID,
		CanonicalURL: "https://example.com/" + mediaID,
		Extractor:    "Test",
		MediaID:      mediaID,
		Title:        title,
		Uploader:     "作者",
		Quality:      "best",
		Status:       status,
		CreatedAt:    now,
		UpdatedAt:    now,
	}
}

func TestStoreLifecycle(t *testing.T) {
	ctx := context.Background()
	store, err := Open(filepath.Join(t.TempDir(), "downloads.db"))
	if err != nil {
		t.Fatalf("打开数据库失败：%v", err)
	}
	defer store.Close()

	task := newTask("t1", "m1", "测试视频", queue.StatusDownloading)
	task.Progress = 12.5
	if err := store.Save(ctx, task); err != nil {
		t.Fatalf("保存失败：%v", err)
	}

	stored, found, err := store.Get(ctx, "t1")
	if err != nil || !found {
		t.Fatalf("读取失败：found=%v err=%v", found, err)
	}
	if stored.Title != "测试视频" || stored.Extractor != "Test" || stored.MediaID != "m1" {
		t.Fatalf("字段回读不正确：%+v", stored)
	}
	if stored.Progress != 12.5 {
		t.Fatalf("进度回读不正确：%v", stored.Progress)
	}

	if _, found, err := store.FindByMedia(ctx, "Test", "m1"); err != nil || !found {
		t.Fatalf("按媒体去重查询失败：found=%v err=%v", found, err)
	}
	if _, found, err := store.FindByCanonicalURL(ctx, "https://example.com/m1"); err != nil || !found {
		t.Fatalf("按链接查询失败：found=%v err=%v", found, err)
	}

	task.Status = queue.StatusCompleted
	task.OutputPath = `C:\media\测试视频.mp4`
	task.UpdatedAt = time.Now().UTC()
	if err := store.Save(ctx, task); err != nil {
		t.Fatalf("更新失败：%v", err)
	}
	updated, _, _ := store.Get(ctx, "t1")
	if updated.Status != queue.StatusCompleted || updated.OutputPath == "" {
		t.Fatalf("更新未生效：%+v", updated)
	}

	second := newTask("t2", "m2", "另一个视频", queue.StatusDownloading)
	if err := store.Save(ctx, second); err != nil {
		t.Fatal(err)
	}
	affected, err := store.MarkInterrupted(ctx)
	if err != nil {
		t.Fatalf("标记中断失败：%v", err)
	}
	if affected != 1 {
		t.Fatalf("应标记 1 个中断任务，实际 %d", affected)
	}
	interrupted, _, _ := store.Get(ctx, "t2")
	if interrupted.Status != queue.StatusInterrupted {
		t.Fatalf("中断状态不正确：%s", interrupted.Status)
	}

	list, err := store.List(ctx, "测试", 10)
	if err != nil {
		t.Fatalf("列表查询失败：%v", err)
	}
	if len(list) != 1 || list[0].ID != "t1" {
		t.Fatalf("搜索过滤结果不正确：%+v", list)
	}

	if err := store.Delete(ctx, "t1"); err != nil {
		t.Fatalf("删除失败：%v", err)
	}
	if _, found, _ := store.Get(ctx, "t1"); found {
		t.Fatal("删除后不应再查到记录")
	}
}

func TestMigrationAddsCoverColumn(t *testing.T) {
	path := filepath.Join(t.TempDir(), "legacy.db")

	// 构造 v1.1.0 之前没有 cover_path 列的旧库。
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`
		CREATE TABLE media (
		  id INTEGER PRIMARY KEY AUTOINCREMENT,
		  extractor TEXT NOT NULL,
		  media_id TEXT NOT NULL,
		  canonical_url TEXT NOT NULL,
		  title TEXT,
		  uploader TEXT,
		  duration INTEGER DEFAULT 0,
		  rights_notice TEXT,
		  created_at TEXT NOT NULL,
		  updated_at TEXT NOT NULL,
		  UNIQUE(extractor, media_id)
		);
		CREATE TABLE downloads (
		  id TEXT PRIMARY KEY,
		  media_ref INTEGER,
		  url TEXT NOT NULL,
		  canonical_url TEXT NOT NULL,
		  quality TEXT NOT NULL,
		  status TEXT NOT NULL,
		  progress REAL DEFAULT 0,
		  speed TEXT,
		  eta TEXT,
		  output_path TEXT,
		  error_code TEXT,
		  error_message TEXT,
		  subtitles INTEGER DEFAULT 0,
		  thumbnail INTEGER DEFAULT 0,
		  created_at TEXT NOT NULL,
		  updated_at TEXT NOT NULL
		);`); err != nil {
		t.Fatal(err)
	}
	db.Close()

	store, err := Open(path)
	if err != nil {
		t.Fatalf("旧库应能自动升级：%v", err)
	}
	defer store.Close()

	task := newTask("legacy-1", "media-legacy", "旧库视频", queue.StatusCompleted)
	task.CoverPath = `C:\covers\legacy-1.cover.jpg`
	task.OutputRoot = `C:\imports`
	task.RelDir = `jlpt-n1.txt\一级\二级`
	if err := store.Save(context.Background(), task); err != nil {
		t.Fatalf("升级后写入失败：%v", err)
	}

	stored, found, err := store.Get(context.Background(), "legacy-1")
	if err != nil || !found {
		t.Fatalf("读取失败：found=%v err=%v", found, err)
	}
	if stored.CoverPath != task.CoverPath {
		t.Fatalf("封面路径未正确保存：%q", stored.CoverPath)
	}
	if stored.RelDir != task.RelDir || stored.OutputRoot != task.OutputRoot {
		t.Fatalf("导入目录信息未正确保存：root=%q rel=%q", stored.OutputRoot, stored.RelDir)
	}
}

func TestStoreReusesMediaRow(t *testing.T) {
	ctx := context.Background()
	store, err := Open(filepath.Join(t.TempDir(), "downloads.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	first := newTask("a", "same-media", "标题 A", queue.StatusCompleted)
	second := newTask("b", "same-media", "标题 A", queue.StatusQueued)
	second.CreatedAt = first.CreatedAt.Add(time.Minute)
	second.UpdatedAt = second.CreatedAt

	if err := store.Save(ctx, first); err != nil {
		t.Fatal(err)
	}
	if err := store.Save(ctx, second); err != nil {
		t.Fatalf("同一媒体应允许写入新的下载尝试：%v", err)
	}

	stored, _, err := store.Get(ctx, "b")
	if err != nil {
		t.Fatal(err)
	}
	if stored.Title != "标题 A" {
		t.Fatalf("媒体信息应复用：%+v", stored)
	}
	if !stored.CreatedAt.Equal(second.CreatedAt) {
		t.Fatalf("创建时间不应被媒体表覆盖：%v", stored.CreatedAt)
	}
}
