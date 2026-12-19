package queue

import (
	"context"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// memStore 是测试用的内存存储实现。
type memStore struct {
	mu    sync.Mutex
	tasks map[string]Task
}

func newMemStore() *memStore {
	return &memStore{tasks: make(map[string]Task)}
}

func (m *memStore) Save(_ context.Context, task Task) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.tasks[task.ID] = task
	return nil
}

func (m *memStore) FindByMedia(_ context.Context, extractor, mediaID string) (Task, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var latest Task
	found := false
	for _, task := range m.tasks {
		if task.Extractor == extractor && task.MediaID == mediaID {
			if !found || task.CreatedAt.After(latest.CreatedAt) {
				latest = task
				found = true
			}
		}
	}
	return latest, found, nil
}

func (m *memStore) FindByCanonicalURL(_ context.Context, canonicalURL string) (Task, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var latest Task
	found := false
	for _, task := range m.tasks {
		if task.CanonicalURL == canonicalURL || task.URL == canonicalURL {
			if !found || task.CreatedAt.After(latest.CreatedAt) {
				latest = task
				found = true
			}
		}
	}
	return latest, found, nil
}

func (m *memStore) get(id string) (Task, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	task, ok := m.tasks[id]
	return task, ok
}

type fakeInspector struct {
	meta Metadata
	err  error
}

func (f fakeInspector) Inspect(_ context.Context, rawURL string) (Metadata, error) {
	if f.err != nil {
		return Metadata{}, f.err
	}
	meta := f.meta
	if meta.CanonicalURL == "" {
		meta.CanonicalURL = rawURL
	}
	if meta.Extractor == "" {
		meta.Extractor = "Test"
	}
	if meta.MediaID == "" {
		meta.MediaID = "id-" + rawURL
	}
	return meta, nil
}

type funcExecutor func(ctx context.Context, task Task, report func(Progress)) (Result, error)

func (f funcExecutor) Run(ctx context.Context, task Task, report func(Progress)) (Result, error) {
	return f(ctx, task, report)
}

func waitFor(t *testing.T, timeout time.Duration, condition func() bool, message string) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if condition() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("等待超时：%s", message)
}

func newTestManager(t *testing.T, store Store, inspector Inspector, executor Executor, concurrency int) (*Manager, context.CancelFunc) {
	t.Helper()
	manager := NewManager(store, inspector, executor, concurrency)
	ctx, cancel := context.WithCancel(context.Background())
	manager.Start(ctx)
	return manager, func() {
		cancel()
		manager.Close()
	}
}

func TestSubmitCompletesAndPersists(t *testing.T) {
	store := newMemStore()
	executor := funcExecutor(func(_ context.Context, task Task, report func(Progress)) (Result, error) {
		report(Progress{Percent: 50, Speed: "1MiB/s", ETA: "00:05"})
		return Result{OutputPath: "/tmp/" + task.ID + ".mp4"}, nil
	})

	manager, cleanup := newTestManager(t, store, fakeInspector{}, executor, 2)
	defer cleanup()

	task, duplicate, err := manager.Submit(context.Background(), Request{URL: "https://example.com/1"})
	if err != nil || duplicate {
		t.Fatalf("提交失败：err=%v duplicate=%v", err, duplicate)
	}

	waitFor(t, 3*time.Second, func() bool {
		current, ok := manager.Get(task.ID)
		return ok && current.Status == StatusCompleted
	}, "任务应完成")

	current, _ := manager.Get(task.ID)
	if current.OutputPath == "" {
		t.Fatal("完成状态应写入输出路径")
	}
	saved, ok := store.get(task.ID)
	if !ok || saved.Status != StatusCompleted {
		t.Fatalf("存储中的状态不正确：%+v", saved)
	}
}

func TestDeduplicateCompletedURL(t *testing.T) {
	store := newMemStore()
	_ = store.Save(context.Background(), Task{
		ID:           "existing",
		URL:          "https://example.com/dup",
		CanonicalURL: "https://example.com/dup",
		Status:       StatusCompleted,
		CreatedAt:    time.Now().Add(-time.Hour),
	})
	executor := funcExecutor(func(_ context.Context, _ Task, _ func(Progress)) (Result, error) {
		return Result{OutputPath: "/tmp/a.mp4"}, nil
	})

	manager, cleanup := newTestManager(t, store, fakeInspector{}, executor, 1)
	defer cleanup()

	task, duplicate, err := manager.Submit(context.Background(), Request{URL: "https://example.com/dup"})
	if err != nil {
		t.Fatal(err)
	}
	if !duplicate || task.ID != "existing" {
		t.Fatalf("应命中重复并返回原任务，实际 duplicate=%v id=%s", duplicate, task.ID)
	}
}

func TestForceBypassesDedupe(t *testing.T) {
	store := newMemStore()
	_ = store.Save(context.Background(), Task{
		ID:           "existing",
		URL:          "https://example.com/dup",
		CanonicalURL: "https://example.com/dup",
		Status:       StatusCompleted,
		CreatedAt:    time.Now().Add(-time.Hour),
	})
	executor := funcExecutor(func(_ context.Context, _ Task, _ func(Progress)) (Result, error) {
		return Result{OutputPath: "/tmp/a.mp4"}, nil
	})

	manager, cleanup := newTestManager(t, store, fakeInspector{}, executor, 1)
	defer cleanup()

	_, duplicate, err := manager.Submit(context.Background(), Request{URL: "https://example.com/dup", Force: true})
	if err != nil {
		t.Fatal(err)
	}
	if duplicate {
		t.Fatal("force=true 时不应判定为重复")
	}
}

func TestCancelRunningTask(t *testing.T) {
	started := make(chan struct{})
	executor := funcExecutor(func(ctx context.Context, _ Task, _ func(Progress)) (Result, error) {
		close(started)
		<-ctx.Done()
		return Result{}, ctx.Err()
	})

	manager, cleanup := newTestManager(t, newMemStore(), fakeInspector{}, executor, 1)
	defer cleanup()

	task, _, err := manager.Submit(context.Background(), Request{URL: "https://example.com/cancel"})
	if err != nil {
		t.Fatal(err)
	}
	<-started

	waitFor(t, 2*time.Second, func() bool {
		current, _ := manager.Get(task.ID)
		return current.Status == StatusDownloading
	}, "任务应进入下载中")

	if _, err := manager.Cancel(task.ID); err != nil {
		t.Fatalf("取消失败：%v", err)
	}

	waitFor(t, 3*time.Second, func() bool {
		current, _ := manager.Get(task.ID)
		return current.Status == StatusCancelled
	}, "取消后状态应为 cancelled，而不是 failed")
}

func TestRetryAfterFailure(t *testing.T) {
	var attempts int32
	executor := funcExecutor(func(_ context.Context, _ Task, _ func(Progress)) (Result, error) {
		if atomic.AddInt32(&attempts, 1) == 1 {
			return Result{}, context.DeadlineExceeded
		}
		return Result{OutputPath: "/tmp/ok.mp4"}, nil
	})

	manager, cleanup := newTestManager(t, newMemStore(), fakeInspector{}, executor, 1)
	defer cleanup()

	task, _, err := manager.Submit(context.Background(), Request{URL: "https://example.com/retry"})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, 3*time.Second, func() bool {
		current, _ := manager.Get(task.ID)
		return current.Status == StatusFailed
	}, "首次应失败")

	if _, err := manager.Retry(context.Background(), task.ID); err != nil {
		t.Fatalf("重试失败：%v", err)
	}
	waitFor(t, 3*time.Second, func() bool {
		current, _ := manager.Get(task.ID)
		return current.Status == StatusCompleted
	}, "重试后应完成")
}

func TestConcurrencyLimit(t *testing.T) {
	var active int32
	var maxActive int32

	executor := funcExecutor(func(ctx context.Context, _ Task, _ func(Progress)) (Result, error) {
		current := atomic.AddInt32(&active, 1)
		for {
			previous := atomic.LoadInt32(&maxActive)
			if current <= previous || atomic.CompareAndSwapInt32(&maxActive, previous, current) {
				break
			}
		}
		time.Sleep(80 * time.Millisecond)
		atomic.AddInt32(&active, -1)
		return Result{OutputPath: "/tmp/x.mp4"}, nil
	})

	manager, cleanup := newTestManager(t, newMemStore(), fakeInspector{}, executor, 2)
	defer cleanup()

	for i := 0; i < 5; i++ {
		if _, _, err := manager.Submit(context.Background(), Request{URL: "https://example.com/" + string(rune('a'+i))}); err != nil {
			t.Fatal(err)
		}
	}

	waitFor(t, 5*time.Second, func() bool {
		done := 0
		for _, task := range manager.List() {
			if task.Status == StatusCompleted {
				done++
			}
		}
		return done == 5
	}, "5 个任务应全部完成")

	if maxActive > 2 {
		t.Fatalf("并发超过限制：max=%d", maxActive)
	}
}

func TestSkippedResultMarksDuplicate(t *testing.T) {
	executor := funcExecutor(func(_ context.Context, _ Task, _ func(Progress)) (Result, error) {
		return Result{Skipped: true, SkipReason: "目标目录已存在同一媒体文件"}, nil
	})

	manager, cleanup := newTestManager(t, newMemStore(), fakeInspector{}, executor, 1)
	defer cleanup()

	task, _, err := manager.Submit(context.Background(), Request{URL: "https://example.com/skip"})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, 3*time.Second, func() bool {
		current, _ := manager.Get(task.ID)
		return current.Status == StatusDuplicate
	}, "已存在文件时应标记为 duplicate")

	current, _ := manager.Get(task.ID)
	if !strings.Contains(current.ErrorMessage, "已存在") {
		t.Fatalf("重复提示不正确：%q", current.ErrorMessage)
	}
}

func TestProgressStageTranscoding(t *testing.T) {
	executor := funcExecutor(func(_ context.Context, task Task, report func(Progress)) (Result, error) {
		report(Progress{Percent: 100, Stage: "transcoding"})
		time.Sleep(30 * time.Millisecond)
		return Result{OutputPath: "/tmp/t.mp4", Warning: "转码失败，已保留原文件"}, nil
	})

	manager, cleanup := newTestManager(t, newMemStore(), fakeInspector{}, executor, 1)
	defer cleanup()

	task, _, err := manager.Submit(context.Background(), Request{URL: "https://example.com/transcode"})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, 3*time.Second, func() bool {
		current, _ := manager.Get(task.ID)
		return current.Status == StatusCompleted
	}, "任务应完成")

	current, _ := manager.Get(task.ID)
	if current.ErrorMessage != "转码失败，已保留原文件" {
		t.Fatalf("警告信息应保留在结果中，实际：%q", current.ErrorMessage)
	}
}
