// Package history 使用 SQLite 保存下载历史、任务状态与媒体去重索引。
//
// 表设计把“媒体实体”和“下载尝试”拆成两张表：
//   - media 以 (extractor, media_id) 唯一约束做资源去重；
//   - downloads 记录每次下载尝试，允许用户对同一媒体显式重新下载，
//     同时不破坏历史记录与去重约束。
package history

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite"

	"github.com/openmedia/openmedia/internal/queue"
)

const schema = `
CREATE TABLE IF NOT EXISTS media (
  id            INTEGER PRIMARY KEY AUTOINCREMENT,
  extractor     TEXT NOT NULL,
  media_id      TEXT NOT NULL,
  canonical_url TEXT NOT NULL,
  title         TEXT,
  uploader      TEXT,
  duration      INTEGER DEFAULT 0,
  rights_notice TEXT,
  cover_path    TEXT,
  created_at    TEXT NOT NULL,
  updated_at    TEXT NOT NULL,
  UNIQUE(extractor, media_id)
);

CREATE TABLE IF NOT EXISTS downloads (
  id            TEXT PRIMARY KEY,
  media_ref     INTEGER REFERENCES media(id),
  url           TEXT NOT NULL,
  canonical_url TEXT NOT NULL,
  quality       TEXT NOT NULL,
  status        TEXT NOT NULL,
  progress      REAL DEFAULT 0,
  speed         TEXT,
  eta           TEXT,
  output_path   TEXT,
  output_root   TEXT,
  rel_dir       TEXT,
  error_code    TEXT,
  error_message TEXT,
  subtitles     INTEGER DEFAULT 0,
  thumbnail     INTEGER DEFAULT 0,
  created_at    TEXT NOT NULL,
  updated_at    TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_downloads_media   ON downloads(media_ref);
CREATE INDEX IF NOT EXISTS idx_downloads_created ON downloads(created_at DESC);
CREATE INDEX IF NOT EXISTS idx_downloads_canonical ON downloads(canonical_url);
`

const taskColumns = `
  d.id, d.url, d.canonical_url,
  COALESCE(m.extractor, ''), COALESCE(m.media_id, ''), COALESCE(m.title, ''),
  COALESCE(m.uploader, ''), COALESCE(m.duration, 0), COALESCE(m.cover_path, ''),
  d.quality, d.status, d.progress,
  COALESCE(d.speed, ''), COALESCE(d.eta, ''), COALESCE(d.output_path, ''),
  COALESCE(d.output_root, ''), COALESCE(d.rel_dir, ''),
  COALESCE(d.error_code, ''), COALESCE(d.error_message, ''),
  d.subtitles, d.thumbnail, d.created_at, d.updated_at`

// Store 是 SQLite 存储实现，满足 queue.Store 接口。
type Store struct {
	db *sql.DB
}

// Open 打开（必要时创建）数据库并执行建表语句。
func Open(path string) (*Store, error) {
	if dir := filepath.Dir(path); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, fmt.Errorf("创建数据目录失败：%w", err)
		}
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, fmt.Errorf("打开数据库失败：%w", err)
	}
	// SQLite 单写者模型：限制连接数，避免并发写冲突。
	db.SetMaxOpenConns(1)

	pragmas := []string{
		"PRAGMA journal_mode=WAL",
		"PRAGMA busy_timeout=5000",
		"PRAGMA foreign_keys=ON",
	}
	for _, pragma := range pragmas {
		if _, err := db.Exec(pragma); err != nil {
			db.Close()
			return nil, fmt.Errorf("初始化数据库失败：%w", err)
		}
	}
	if _, err := db.Exec(schema); err != nil {
		db.Close()
		return nil, fmt.Errorf("建表失败：%w", err)
	}
	store := &Store{db: db}
	if err := store.migrate(context.Background()); err != nil {
		db.Close()
		return nil, fmt.Errorf("升级数据库结构失败：%w", err)
	}
	return store, nil
}

// migrate 为已有数据库补齐新增列，避免升级后旧数据无法读取。
func (s *Store) migrate(ctx context.Context) error {
	columns := []struct {
		table string
		name  string
		ddl   string
	}{
		{"media", "cover_path", `ALTER TABLE media ADD COLUMN cover_path TEXT`},
		{"downloads", "output_root", `ALTER TABLE downloads ADD COLUMN output_root TEXT`},
		{"downloads", "rel_dir", `ALTER TABLE downloads ADD COLUMN rel_dir TEXT`},
	}

	for _, column := range columns {
		exists, err := s.hasColumn(ctx, column.table, column.name)
		if err != nil {
			return err
		}
		if exists {
			continue
		}
		if _, err := s.db.ExecContext(ctx, column.ddl); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) hasColumn(ctx context.Context, table, column string) (bool, error) {
	rows, err := s.db.QueryContext(ctx, `PRAGMA table_info(`+table+`)`)
	if err != nil {
		return false, err
	}
	defer rows.Close()

	for rows.Next() {
		var (
			cid          int
			name         string
			columnType   string
			notNull      int
			defaultValue any
			primaryKey   int
		)
		if err := rows.Scan(&cid, &name, &columnType, &notNull, &defaultValue, &primaryKey); err != nil {
			return false, err
		}
		if name == column {
			return true, nil
		}
	}
	return false, rows.Err()
}

// Close 关闭数据库连接。
func (s *Store) Close() error {
	return s.db.Close()
}

// Save 以 UPSERT 方式写入任务，并同步维护媒体去重表。
func (s *Store) Save(ctx context.Context, task queue.Task) error {
	if task.ID == "" {
		return fmt.Errorf("任务缺少 ID")
	}
	now := time.Now().UTC()
	created := task.CreatedAt
	if created.IsZero() {
		created = now
	}
	updated := task.UpdatedAt
	if updated.IsZero() {
		updated = now
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("开启事务失败：%w", err)
	}
	defer tx.Rollback()

	var mediaRef sql.NullInt64
	if task.Extractor != "" && task.MediaID != "" {
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO media (extractor, media_id, canonical_url, title, uploader, duration, cover_path, created_at, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT(extractor, media_id) DO UPDATE SET
			  canonical_url = excluded.canonical_url,
			  title = excluded.title,
			  uploader = excluded.uploader,
			  duration = excluded.duration,
			  cover_path = COALESCE(NULLIF(excluded.cover_path, ''), media.cover_path),
			  updated_at = excluded.updated_at`,
			task.Extractor, task.MediaID, task.CanonicalURL, task.Title, task.Uploader, task.Duration, task.CoverPath,
			created.Format(time.RFC3339Nano), updated.Format(time.RFC3339Nano),
		); err != nil {
			return fmt.Errorf("写入媒体记录失败：%w", err)
		}
		var mediaID int64
		if err := tx.QueryRowContext(ctx,
			`SELECT id FROM media WHERE extractor = ? AND media_id = ?`,
			task.Extractor, task.MediaID,
		).Scan(&mediaID); err != nil {
			return fmt.Errorf("读取媒体记录失败：%w", err)
		}
		mediaRef = sql.NullInt64{Int64: mediaID, Valid: true}
	}

	if _, err := tx.ExecContext(ctx, `
		INSERT INTO downloads (id, media_ref, url, canonical_url, quality, status, progress, speed, eta,
		  output_path, output_root, rel_dir, error_code, error_message, subtitles, thumbnail, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
		  media_ref = excluded.media_ref,
		  canonical_url = excluded.canonical_url,
		  quality = excluded.quality,
		  status = excluded.status,
		  progress = excluded.progress,
		  speed = excluded.speed,
		  eta = excluded.eta,
		  output_path = excluded.output_path,
		  output_root = excluded.output_root,
		  rel_dir = excluded.rel_dir,
		  error_code = excluded.error_code,
		  error_message = excluded.error_message,
		  subtitles = excluded.subtitles,
		  thumbnail = excluded.thumbnail,
		  updated_at = excluded.updated_at`,
		task.ID, mediaRef, task.URL, task.CanonicalURL, task.Quality, string(task.Status), task.Progress,
		task.Speed, task.ETA, task.OutputPath, task.OutputRoot, task.RelDir,
		task.ErrorCode, task.ErrorMessage,
		boolToInt(task.Subtitles), boolToInt(task.Thumbnail),
		created.Format(time.RFC3339Nano), updated.Format(time.RFC3339Nano),
	); err != nil {
		return fmt.Errorf("写入下载记录失败：%w", err)
	}
	return tx.Commit()
}

// Get 按任务 ID 读取一条记录。
func (s *Store) Get(ctx context.Context, id string) (queue.Task, bool, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT `+taskColumns+`
		FROM downloads d LEFT JOIN media m ON m.id = d.media_ref
		WHERE d.id = ?`, id)
	task, err := scanTask(row)
	if err == sql.ErrNoRows {
		return queue.Task{}, false, nil
	}
	if err != nil {
		return queue.Task{}, false, fmt.Errorf("读取任务失败：%w", err)
	}
	return task, true, nil
}

// List 返回历史记录，query 为空时不过滤。
func (s *Store) List(ctx context.Context, query string, limit int) ([]queue.Task, error) {
	if limit <= 0 {
		limit = 100
	}
	if limit > 500 {
		limit = 500
	}

	base := `
		SELECT ` + taskColumns + `
		FROM downloads d LEFT JOIN media m ON m.id = d.media_ref`

	args := make([]any, 0, 3)
	if strings.TrimSpace(query) != "" {
		like := "%" + strings.TrimSpace(query) + "%"
		base += `
		WHERE m.title LIKE ? OR m.uploader LIKE ? OR d.url LIKE ?`
		args = append(args, like, like, like)
	}
	base += ` ORDER BY d.created_at DESC LIMIT ?`
	args = append(args, limit)

	rows, err := s.db.QueryContext(ctx, base, args...)
	if err != nil {
		return nil, fmt.Errorf("查询历史失败：%w", err)
	}
	defer rows.Close()

	tasks := make([]queue.Task, 0, 32)
	for rows.Next() {
		task, err := scanTask(rows)
		if err != nil {
			return nil, fmt.Errorf("解析历史失败：%w", err)
		}
		tasks = append(tasks, task)
	}
	return tasks, rows.Err()
}

// FindByMedia 按 (extractor, media_id) 查找最近一次下载记录，用于资源去重。
func (s *Store) FindByMedia(ctx context.Context, extractor, mediaID string) (queue.Task, bool, error) {
	if extractor == "" || mediaID == "" {
		return queue.Task{}, false, nil
	}
	row := s.db.QueryRowContext(ctx, `
		SELECT `+taskColumns+`
		FROM downloads d JOIN media m ON m.id = d.media_ref
		WHERE m.extractor = ? AND m.media_id = ?
		ORDER BY d.created_at DESC LIMIT 1`, extractor, mediaID)
	task, err := scanTask(row)
	if err == sql.ErrNoRows {
		return queue.Task{}, false, nil
	}
	if err != nil {
		return queue.Task{}, false, fmt.Errorf("去重查询失败：%w", err)
	}
	return task, true, nil
}

// FindByCanonicalURL 按规范化链接查找最近一次记录。
func (s *Store) FindByCanonicalURL(ctx context.Context, canonicalURL string) (queue.Task, bool, error) {
	if canonicalURL == "" {
		return queue.Task{}, false, nil
	}
	row := s.db.QueryRowContext(ctx, `
		SELECT `+taskColumns+`
		FROM downloads d LEFT JOIN media m ON m.id = d.media_ref
		WHERE d.canonical_url = ? OR d.url = ?
		ORDER BY d.created_at DESC LIMIT 1`, canonicalURL, canonicalURL)
	task, err := scanTask(row)
	if err == sql.ErrNoRows {
		return queue.Task{}, false, nil
	}
	if err != nil {
		return queue.Task{}, false, fmt.Errorf("去重查询失败：%w", err)
	}
	return task, true, nil
}

// Delete 删除一条下载记录，并清理不再被任何记录引用的媒体元数据。
// 媒体文件本身由调用方按需清理（见 /api/history/{id}?purge=1）。
func (s *Store) Delete(ctx context.Context, id string) error {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM downloads WHERE id = ?`, id); err != nil {
		return fmt.Errorf("删除记录失败：%w", err)
	}
	if _, err := s.db.ExecContext(ctx, `
		DELETE FROM media
		WHERE id NOT IN (SELECT media_ref FROM downloads WHERE media_ref IS NOT NULL)`); err != nil {
		return fmt.Errorf("清理孤立媒体元数据失败：%w", err)
	}
	return nil
}

// MarkInterrupted 在启动时把上次异常退出遗留的进行中任务标记为中断。
func (s *Store) MarkInterrupted(ctx context.Context) (int64, error) {
	result, err := s.db.ExecContext(ctx, `
		UPDATE downloads
		SET status = ?, error_code = 'interrupted',
		    error_message = '上次运行异常退出，任务被中断，可点击继续下载',
		    updated_at = ?
		WHERE status IN ('inspecting', 'downloading', 'merging', 'transcoding')`,
		string(queue.StatusInterrupted), time.Now().UTC().Format(time.RFC3339Nano))
	if err != nil {
		return 0, fmt.Errorf("标记中断任务失败：%w", err)
	}
	return result.RowsAffected()
}

func boolToInt(value bool) int {
	if value {
		return 1
	}
	return 0
}

type rowScanner interface {
	Scan(dest ...any) error
}

func scanTask(row rowScanner) (queue.Task, error) {
	var (
		task      queue.Task
		status    string
		progress  float64
		subtitles int
		thumbnail int
		createdAt string
		updatedAt string
	)

	if err := row.Scan(
		&task.ID, &task.URL, &task.CanonicalURL,
		&task.Extractor, &task.MediaID, &task.Title,
		&task.Uploader, &task.Duration, &task.CoverPath,
		&task.Quality, &status, &progress,
		&task.Speed, &task.ETA, &task.OutputPath,
		&task.OutputRoot, &task.RelDir,
		&task.ErrorCode, &task.ErrorMessage,
		&subtitles, &thumbnail, &createdAt, &updatedAt,
	); err != nil {
		return queue.Task{}, err
	}

	task.Status = queue.Status(status)
	task.Progress = progress
	task.Subtitles = subtitles == 1
	task.Thumbnail = thumbnail == 1
	task.CreatedAt = parseTime(createdAt)
	task.UpdatedAt = parseTime(updatedAt)
	return task, nil
}

func parseTime(value string) time.Time {
	if value == "" {
		return time.Time{}
	}
	layouts := []string{time.RFC3339Nano, time.RFC3339, "2006-01-02 15:04:05"}
	for _, layout := range layouts {
		if parsed, err := time.Parse(layout, value); err == nil {
			return parsed
		}
	}
	return time.Time{}
}
