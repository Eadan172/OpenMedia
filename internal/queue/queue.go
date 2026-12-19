// Package queue 实现任务模型、去重入口与并发调度。
//
// 约束：Worker 数量固定，真正并行度由可调的访问槽位（1-4）控制，
// 避免对同一平台发起过多并发请求。
package queue

import (
	"context"
	"errors"
	"time"
)

// Status 表示任务的生命周期状态。
type Status string

const (
	StatusQueued      Status = "queued"
	StatusInspecting  Status = "inspecting"
	StatusDownloading Status = "downloading"
	StatusMerging     Status = "merging"
	StatusTranscoding Status = "transcoding"
	StatusCompleted   Status = "completed"
	StatusFailed      Status = "failed"
	StatusCancelled   Status = "cancelled"
	StatusDuplicate   Status = "duplicate"
	StatusInterrupted Status = "interrupted"
)

// Terminal 判断任务是否已进入终态。
func (s Status) Terminal() bool {
	switch s {
	case StatusCompleted, StatusFailed, StatusCancelled, StatusDuplicate:
		return true
	}
	return false
}

// Retryable 判断任务是否允许重新入队。
func (s Status) Retryable() bool {
	switch s {
	case StatusFailed, StatusCancelled, StatusInterrupted, StatusDuplicate:
		return true
	}
	return false
}

// 常见错误。
var (
	ErrTaskNotFound = errors.New("任务不存在")
	ErrTaskFinished = errors.New("任务已结束")
	ErrQueueClosed  = errors.New("调度器已关闭")
	ErrInvalidURL   = errors.New("链接无效")
)

// Task 是一条下载任务，字段与 SQLite 表结构保持对应。
type Task struct {
	ID           string    `json:"id"`
	URL          string    `json:"url"`
	CanonicalURL string    `json:"canonical_url"`
	Extractor    string    `json:"extractor"`
	MediaID      string    `json:"media_id"`
	Title        string    `json:"title"`
	Uploader     string    `json:"uploader"`
	Duration     int       `json:"duration"`
	Quality      string    `json:"quality"`
	Status       Status    `json:"status"`
	Progress     float64   `json:"progress"`
	Speed        string    `json:"speed"`
	ETA          string    `json:"eta"`
	OutputPath   string    `json:"output_path"`
	CoverPath    string    `json:"cover_path"`
	ErrorCode    string    `json:"error_code"`
	ErrorMessage string    `json:"error_message"`
	Subtitles    bool      `json:"subtitles"`
	Thumbnail    bool      `json:"thumbnail"`
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`

	// OutputRoot 与 RelDir 用于批量导入：把文件写入指定根目录下的层级子目录。
	// 为空时沿用全局输出目录与命名模板。
	OutputRoot string `json:"-"`
	RelDir     string `json:"rel_dir,omitempty"`

	// Forced 为 true 时跳过去重检查，用于用户显式选择的“重新下载”。
	Forced bool `json:"-"`
}

// Request 描述一次入队请求。
type Request struct {
	URL          string
	CanonicalURL string
	Quality      string
	Subtitles    bool
	Thumbnail    bool
	Force        bool
	OutputRoot   string
	RelDir       string
}

// Progress 是执行器上报的下载进度。
// Stage 非空时表示进入后处理阶段（例如 transcoding），调度器据此更新状态。
type Progress struct {
	Percent float64
	Speed   string
	ETA     string
	Stage   string
}

// Metadata 是解析阶段得到的媒体标识信息。
type Metadata struct {
	CanonicalURL string
	Extractor    string
	MediaID      string
	Title        string
	Uploader     string
	Duration     int
}

// Result 是执行器成功后的结果。
type Result struct {
	OutputPath string
	// CoverPath 是通过 FFmpeg 抽取的视频首帧封面（JPG）。
	CoverPath string
	// Skipped 为 true 表示目标目录已存在同媒体文件，本次未下载。
	Skipped    bool
	SkipReason string
	// Warning 记录不影响成功状态的问题（例如兼容转码失败、字幕不可用）。
	Warning string
}

// Store 是任务持久化接口，由 internal/history 实现。
type Store interface {
	Save(ctx context.Context, task Task) error
	FindByMedia(ctx context.Context, extractor, mediaID string) (Task, bool, error)
	FindByCanonicalURL(ctx context.Context, canonicalURL string) (Task, bool, error)
}

// Inspector 负责解析链接元数据，由 internal/downloader 实现。
type Inspector interface {
	Inspect(ctx context.Context, rawURL string) (Metadata, error)
}

// Executor 负责实际下载，由 internal/downloader 实现。
type Executor interface {
	Run(ctx context.Context, task Task, report func(Progress)) (Result, error)
}
