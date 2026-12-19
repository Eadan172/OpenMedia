package queue

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"sort"
	"sync"
	"time"

	"github.com/openmedia/openmedia/internal/diagnostics"
)

const (
	// maxConcurrency 是允许配置的最大并发下载数。
	maxConcurrency = 4
	// workerCount 是常驻 worker 数量，必须不少于 maxConcurrency。
	workerCount = 4
	// progressSaveInterval 控制进度写库频率，避免高频写入 SQLite。
	progressSaveInterval = 2 * time.Second
)

// Manager 维护任务集合与并发调度。
type Manager struct {
	store     Store
	inspector Inspector
	executor  Executor

	pending chan string

	mu        sync.Mutex
	cond      *sync.Cond
	tasks     map[string]*Task
	cancels   map[string]context.CancelFunc
	lastSaved map[string]time.Time
	limit     int
	active    int
	closed    bool

	workers sync.WaitGroup
}

// NewManager 创建调度器。store、inspector、executor 均不可为 nil。
func NewManager(store Store, inspector Inspector, executor Executor, concurrency int) *Manager {
	if concurrency < 1 {
		concurrency = 1
	}
	if concurrency > maxConcurrency {
		concurrency = maxConcurrency
	}
	manager := &Manager{
		store:     store,
		inspector: inspector,
		executor:  executor,
		pending:   make(chan string, 256),
		tasks:     make(map[string]*Task),
		cancels:   make(map[string]context.CancelFunc),
		lastSaved: make(map[string]time.Time),
		limit:     concurrency,
	}
	manager.cond = sync.NewCond(&manager.mu)
	return manager
}

// Start 启动常驻 worker。ctx 取消后 worker 退出，未完成任务由调用方重启时标记为 interrupted。
func (m *Manager) Start(ctx context.Context) {
	for i := 0; i < workerCount; i++ {
		m.workers.Add(1)
		go func() {
			defer m.workers.Done()
			m.loop(ctx)
		}()
	}
}

// Close 停止接收新任务并等待 worker 退出。
func (m *Manager) Close() {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	m.closed = true
	m.mu.Unlock()
	m.workers.Wait()
}

func (m *Manager) loop(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case id := <-m.pending:
			m.acquire()
			m.runTask(ctx, id)
			m.release()
		}
	}
}

func (m *Manager) acquire() {
	m.mu.Lock()
	for m.active >= m.limit && !m.closed {
		m.cond.Wait()
	}
	m.active++
	m.mu.Unlock()
}

func (m *Manager) release() {
	m.mu.Lock()
	m.active--
	m.cond.Broadcast()
	m.mu.Unlock()
}

// SetConcurrency 调整并发下载数，范围 1-4。
func (m *Manager) SetConcurrency(n int) {
	if n < 1 {
		n = 1
	}
	if n > maxConcurrency {
		n = maxConcurrency
	}
	m.mu.Lock()
	m.limit = n
	m.mu.Unlock()
	m.cond.Broadcast()
}

// Concurrency 返回当前并发上限。
func (m *Manager) Concurrency() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.limit
}

// Submit 创建并排队一条任务。返回的 bool 表示是否命中重复。
func (m *Manager) Submit(ctx context.Context, req Request) (Task, bool, error) {
	if req.URL == "" {
		return Task{}, false, ErrInvalidURL
	}
	if req.Quality == "" {
		req.Quality = "best"
	}

	canonical := req.CanonicalURL
	if canonical == "" {
		canonical = req.URL
	}

	if !req.Force && m.store != nil {
		existing, found, err := m.store.FindByCanonicalURL(ctx, canonical)
		if err == nil && found && existing.Status != StatusFailed && existing.Status != StatusCancelled && existing.Status != StatusInterrupted {
			return existing, true, nil
		}
	}

	now := time.Now()
	task := &Task{
		ID:           newID(),
		URL:          req.URL,
		CanonicalURL: canonical,
		Quality:      req.Quality,
		Status:       StatusQueued,
		Subtitles:    req.Subtitles,
		Thumbnail:    req.Thumbnail,
		Forced:       req.Force,
		OutputRoot:   req.OutputRoot,
		RelDir:       req.RelDir,
		CreatedAt:    now,
		UpdatedAt:    now,
	}

	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return Task{}, false, ErrQueueClosed
	}
	m.tasks[task.ID] = task
	snapshot := *task
	m.mu.Unlock()

	if err := m.persist(ctx, snapshot); err != nil {
		return snapshot, false, err
	}
	if err := m.enqueue(ctx, task.ID); err != nil {
		return snapshot, false, err
	}
	return snapshot, false, nil
}

// List 返回按创建时间倒序排列的任务快照。
func (m *Manager) List() []Task {
	m.mu.Lock()
	list := make([]Task, 0, len(m.tasks))
	for _, task := range m.tasks {
		list = append(list, *task)
	}
	m.mu.Unlock()

	sort.Slice(list, func(i, j int) bool {
		return list[i].CreatedAt.After(list[j].CreatedAt)
	})
	return list
}

// Get 返回单个任务快照。
func (m *Manager) Get(id string) (Task, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	task, ok := m.tasks[id]
	if !ok {
		return Task{}, false
	}
	return *task, true
}

// Cancel 取消一个排队中或进行中的任务。
func (m *Manager) Cancel(id string) (Task, error) {
	m.mu.Lock()
	task, ok := m.tasks[id]
	if !ok {
		m.mu.Unlock()
		return Task{}, ErrTaskNotFound
	}
	if task.Status.Terminal() {
		m.mu.Unlock()
		return *task, ErrTaskFinished
	}
	cancel := m.cancels[id]
	task.Status = StatusCancelled
	task.ErrorCode = string(diagnostics.CategoryCancelled)
	task.ErrorMessage = "任务已取消，可点击“继续下载”恢复"
	task.UpdatedAt = time.Now()
	snapshot := *task
	m.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	_ = m.persist(context.Background(), snapshot)
	return snapshot, nil
}

// Retry 把失败、取消或中断的任务重新排队，保留原始参数。
func (m *Manager) Retry(ctx context.Context, id string) (Task, error) {
	m.mu.Lock()
	task, ok := m.tasks[id]
	if !ok {
		m.mu.Unlock()
		return Task{}, ErrTaskNotFound
	}
	if !task.Status.Retryable() {
		m.mu.Unlock()
		return *task, ErrTaskFinished
	}
	task.Status = StatusQueued
	task.Progress = 0
	task.Speed = ""
	task.ETA = ""
	task.ErrorCode = ""
	task.ErrorMessage = ""
	task.UpdatedAt = time.Now()
	snapshot := *task
	m.mu.Unlock()

	if err := m.persist(ctx, snapshot); err != nil {
		return snapshot, err
	}
	if err := m.enqueue(ctx, id); err != nil {
		return snapshot, err
	}
	return snapshot, nil
}

func (m *Manager) enqueue(ctx context.Context, id string) error {
	// 阻塞式入队提供背压：批量导入上千条链接时不会为每条任务创建等待协程。
	select {
	case m.pending <- id:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (m *Manager) runTask(parent context.Context, id string) {
	m.mu.Lock()
	task, ok := m.tasks[id]
	if !ok || task.Status != StatusQueued {
		m.mu.Unlock()
		return
	}
	task.Status = StatusInspecting
	task.UpdatedAt = time.Now()
	current := *task
	m.mu.Unlock()

	ctx, cancel := context.WithCancel(parent)
	m.mu.Lock()
	m.cancels[id] = cancel
	m.mu.Unlock()
	defer func() {
		cancel()
		m.mu.Lock()
		delete(m.cancels, id)
		delete(m.lastSaved, id)
		m.mu.Unlock()
	}()

	_ = m.persist(ctx, current)

	meta, err := m.inspector.Inspect(ctx, current.URL)
	if err != nil {
		m.fail(ctx, id, err)
		return
	}

	updated, ok := m.mutate(ctx, id, func(t *Task) {
		t.CanonicalURL = meta.CanonicalURL
		t.Extractor = meta.Extractor
		t.MediaID = meta.MediaID
		t.Title = meta.Title
		t.Uploader = meta.Uploader
		t.Duration = meta.Duration
		t.Status = StatusDownloading
	})
	if !ok {
		return
	}

	if !updated.Forced && m.store != nil && meta.Extractor != "" && meta.MediaID != "" {
		existing, found, findErr := m.store.FindByMedia(ctx, meta.Extractor, meta.MediaID)
		if findErr == nil && found && existing.ID != id && existing.Status != StatusFailed && existing.Status != StatusCancelled && existing.Status != StatusInterrupted {
			// 已有该媒体的有效记录（含已完成），标记为重复，不重复占用带宽。
			m.mutate(ctx, id, func(t *Task) {
				t.Status = StatusDuplicate
				t.ErrorCode = "duplicate"
				t.ErrorMessage = "该媒体已存在历史记录，可在历史页选择重新下载"
				t.Progress = 0
			})
			return
		}
	}

	result, runErr := m.executor.Run(ctx, updated, func(p Progress) {
		m.reportProgress(ctx, id, p)
	})
	if runErr != nil {
		m.fail(ctx, id, runErr)
		return
	}

	// 目标目录已存在同一媒体文件：标记为重复，不重复占用带宽。
	if result.Skipped {
		m.mutate(ctx, id, func(t *Task) {
			t.Status = StatusDuplicate
			t.Progress = 0
			t.ErrorCode = "duplicate"
			t.ErrorMessage = result.SkipReason
			t.Speed = ""
			t.ETA = ""
		})
		return
	}

	m.mutate(ctx, id, func(t *Task) {
		t.Status = StatusMerging
		t.Progress = 100
	})
	m.mutate(ctx, id, func(t *Task) {
		t.Status = StatusCompleted
		t.Progress = 100
		t.OutputPath = result.OutputPath
		t.CoverPath = result.CoverPath
		t.Speed = ""
		t.ETA = ""
		t.ErrorCode = ""
		t.ErrorMessage = result.Warning
	})
}

func (m *Manager) reportProgress(ctx context.Context, id string, p Progress) {
	m.mu.Lock()
	task, ok := m.tasks[id]
	if !ok {
		m.mu.Unlock()
		return
	}
	task.Progress = p.Percent
	task.Speed = p.Speed
	task.ETA = p.ETA
	if p.Stage == "transcoding" {
		task.Status = StatusTranscoding
	}
	task.UpdatedAt = time.Now()
	snapshot := *task
	shouldSave := time.Since(m.lastSaved[id]) >= progressSaveInterval
	if shouldSave {
		m.lastSaved[id] = time.Now()
	}
	m.mu.Unlock()

	if shouldSave {
		_ = m.persist(ctx, snapshot)
	}
}

func (m *Manager) fail(ctx context.Context, id string, err error) {
	problem := diagnostics.ClassifyErr(err)
	m.mutate(ctx, id, func(t *Task) {
		// 用户主动取消时不覆盖为失败，保持可继续的语义。
		if problem.Category == diagnostics.CategoryCancelled {
			t.Status = StatusCancelled
		} else {
			t.Status = StatusFailed
		}
		t.ErrorCode = string(problem.Category)
		t.ErrorMessage = problem.Error()
		t.Speed = ""
		t.ETA = ""
	})
}

// mutate 在锁内修改任务并持久化，返回修改后的快照。
func (m *Manager) mutate(ctx context.Context, id string, fn func(t *Task)) (Task, bool) {
	m.mu.Lock()
	task, ok := m.tasks[id]
	if !ok {
		m.mu.Unlock()
		return Task{}, false
	}
	fn(task)
	task.UpdatedAt = time.Now()
	snapshot := *task
	m.mu.Unlock()

	_ = m.persist(ctx, snapshot)
	return snapshot, true
}

func (m *Manager) persist(parent context.Context, task Task) error {
	if m.store == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(parent), 3*time.Second)
	defer cancel()
	return m.store.Save(ctx, task)
}

func newID() string {
	buf := make([]byte, 8)
	if _, err := rand.Read(buf); err != nil {
		return hex.EncodeToString([]byte(time.Now().Format("20060102150405")))
	}
	return hex.EncodeToString(buf)
}
