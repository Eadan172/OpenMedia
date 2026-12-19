package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/openmedia/openmedia/internal/downloader"
	"github.com/openmedia/openmedia/internal/history"
	"github.com/openmedia/openmedia/internal/queue"
	"github.com/openmedia/openmedia/internal/rights"
)

type testEnv struct {
	app    *app
	server *httptest.Server
	token  string
}

func newTestEnv(t *testing.T) *testEnv {
	t.Helper()
	dir := t.TempDir()

	store, err := history.Open(filepath.Join(dir, "downloads.db"))
	if err != nil {
		t.Fatalf("初始化存储失败：%v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	settings, err := loadSettings(filepath.Join(dir, "settings.json"))
	if err != nil {
		t.Fatalf("初始化设置失败：%v", err)
	}
	outputDir := filepath.Join(dir, "out")
	if _, err := settings.Save(Settings{OutputDir: outputDir}); err != nil {
		t.Fatalf("初始化输出目录失败：%v", err)
	}

	webDir := filepath.Join(dir, "web")
	if err := os.MkdirAll(webDir, 0o755); err != nil {
		t.Fatal(err)
	}
	index := `<!doctype html><html><head><meta name="openmedia-token" content="__OPENMEDIA_TOKEN__"></head><body>ok</body></html>`
	if err := os.WriteFile(filepath.Join(webDir, "index.html"), []byte(index), 0o644); err != nil {
		t.Fatal(err)
	}

	runner := downloader.New(downloader.Options{
		OutputDir:  outputDir,
		YtDlpPath:  "openmedia-test-ytdlp-does-not-exist",
		FFmpegPath: "openmedia-test-ffmpeg-does-not-exist",
	})
	manager := queue.NewManager(store, runner, runner, 1)
	guard := rights.NewGuard("127.0.0.1:8765")

	application := &app{
		version:           "1.1.0-test",
		runner:            runner,
		manager:           manager,
		store:             store,
		settings:          settings,
		guard:             guard,
		webDir:            webDir,
		dataDir:           dir,
		logPath:           filepath.Join(dir, "logs", "openmedia.log"),
		importRootDefault: filepath.Join(dir, "imports"),
		startedAt:         time.Now(),
	}

	server := httptest.NewServer(guard.Require(application.routes()))
	t.Cleanup(server.Close)

	return &testEnv{app: application, server: server, token: guard.Token()}
}

func (e *testEnv) request(t *testing.T, method, path, body string, withToken bool) (*http.Response, []byte) {
	t.Helper()
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	request, err := http.NewRequest(method, e.server.URL+path, reader)
	if err != nil {
		t.Fatal(err)
	}
	// 固定 Host，避免随机端口导致 Guard 的 Host 校验失败。
	request.Host = "127.0.0.1:8765"
	if body != "" {
		request.Header.Set("Content-Type", "application/json")
	}
	if withToken {
		request.Header.Set("X-OpenMedia-Token", e.token)
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	payload, err := io.ReadAll(response.Body)
	response.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	return response, payload
}

func TestIndexInjectsTokenAndSecurityHeaders(t *testing.T) {
	env := newTestEnv(t)
	response, payload := env.request(t, http.MethodGet, "/", "", false)

	if response.StatusCode != http.StatusOK {
		t.Fatalf("首页应返回 200，实际：%d", response.StatusCode)
	}
	if !bytes.Contains(payload, []byte(env.token)) {
		t.Fatal("首页应注入访问令牌")
	}
	if response.Header.Get("Content-Security-Policy") == "" {
		t.Fatal("应返回 CSP 头")
	}
	if response.Header.Get("X-Content-Type-Options") != "nosniff" {
		t.Fatal("应返回 nosniff 头")
	}
}

func TestAPIRoutesRequireToken(t *testing.T) {
	env := newTestEnv(t)
	response, _ := env.request(t, http.MethodGet, "/api/health", "", false)
	if response.StatusCode != http.StatusForbidden {
		t.Fatalf("无令牌访问 API 应返回 403，实际：%d", response.StatusCode)
	}
}

func TestAttestationGateAndPreviewValidation(t *testing.T) {
	env := newTestEnv(t)

	// 未确认授权声明时，下载请求必须被服务端拒绝。
	response, payload := env.request(t, http.MethodPost, "/api/download", `{"urls":["https://example.com/v/1"]}`, true)
	if response.StatusCode != http.StatusForbidden {
		t.Fatalf("未确认声明应返回 403，实际：%d，响应：%s", response.StatusCode, payload)
	}
	if !strings.Contains(string(payload), "授权声明") {
		t.Fatalf("错误信息应说明授权声明：%s", payload)
	}

	// 拒绝不勾选的确认请求。
	response, _ = env.request(t, http.MethodPost, "/api/attest", `{"acknowledged":false}`, true)
	if response.StatusCode != http.StatusBadRequest {
		t.Fatalf("未勾选确认应返回 400，实际：%d", response.StatusCode)
	}

	response, payload = env.request(t, http.MethodPost, "/api/attest", `{"acknowledged":true}`, true)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("确认声明应返回 200，实际：%d，响应：%s", response.StatusCode, payload)
	}

	// 非法协议应在进入下载引擎前被拒绝。
	response, payload = env.request(t, http.MethodPost, "/api/preview", `{"url":"ftp://example.com/a.mp4"}`, true)
	if response.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("非法协议应返回 422，实际：%d，响应：%s", response.StatusCode, payload)
	}

	response, payload = env.request(t, http.MethodPost, "/api/download", `{"urls":["ftp://example.com/a.mp4"]}`, true)
	if response.StatusCode != http.StatusBadRequest {
		t.Fatalf("非法链接下载应返回 400，实际：%d，响应：%s", response.StatusCode, payload)
	}
}

func TestHealthAndLogsEndpoints(t *testing.T) {
	env := newTestEnv(t)

	response, payload := env.request(t, http.MethodGet, "/api/health", "", true)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("health 应返回 200，实际：%d", response.StatusCode)
	}
	var health healthPayload
	if err := json.Unmarshal(payload, &health); err != nil {
		t.Fatalf("health 响应不是合法 JSON：%v", err)
	}
	if health.Version != "1.1.0-test" {
		t.Fatalf("版本不正确：%q", health.Version)
	}
	if health.BoundaryNotice == "" {
		t.Fatal("health 应包含平台边界提示")
	}

	response, payload = env.request(t, http.MethodGet, "/api/logs?lines=10", "", true)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("logs 应返回 200，实际：%d，响应：%s", response.StatusCode, payload)
	}
	var logs struct {
		Path  string   `json:"path"`
		Lines []string `json:"lines"`
	}
	if err := json.Unmarshal(payload, &logs); err != nil {
		t.Fatalf("logs 响应不是合法 JSON：%v", err)
	}
	if logs.Path == "" {
		t.Fatal("logs 应返回日志路径")
	}
}

func TestInvalidExportRequest(t *testing.T) {
	env := newTestEnv(t)

	response, _ := env.request(t, http.MethodPost, "/api/export", `{"ids":[]}`, true)
	if response.StatusCode != http.StatusBadRequest {
		t.Fatalf("空导出请求应返回 400，实际：%d", response.StatusCode)
	}

	response, _ = env.request(t, http.MethodPost, "/api/export", `{"ids":["not-exist"]}`, true)
	if response.StatusCode != http.StatusBadRequest {
		t.Fatalf("不存在的记录应返回 400，实际：%d", response.StatusCode)
	}
}

func TestRevealRejectsUnknownTask(t *testing.T) {
	env := newTestEnv(t)
	response, _ := env.request(t, http.MethodPost, "/api/tasks/missing/reveal", `{"target":"file"}`, true)
	if response.StatusCode != http.StatusNotFound {
		t.Fatalf("未知任务应返回 404，实际：%d", response.StatusCode)
	}
}
