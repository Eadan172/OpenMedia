package rights

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRedact(t *testing.T) {
	input := "Cookie: SESSDATA=abc123; Authorization: Bearer token-value\n--cookies ./cookies.txt token=xyz"
	output := Redact(input)

	for _, leaked := range []string{"SESSDATA=abc123", "token-value", "cookies.txt", "xyz"} {
		if strings.Contains(output, leaked) {
			t.Fatalf("敏感串 %q 未被隐藏，输出：%s", leaked, output)
		}
	}
	if !strings.Contains(output, "[已隐藏]") {
		t.Fatalf("应包含脱敏占位符，输出：%s", output)
	}
}

func TestIsLoopbackAddr(t *testing.T) {
	allowed := []string{"127.0.0.1:8765", "localhost:8765", "[::1]:8765"}
	for _, addr := range allowed {
		if !IsLoopbackAddr(addr) {
			t.Fatalf("%q 应判定为回环地址", addr)
		}
	}
	denied := []string{"0.0.0.0:8765", "198.51.100.10:8765", "example.com:8765", "8765"}
	for _, addr := range denied {
		if IsLoopbackAddr(addr) {
			t.Fatalf("%q 不应判定为回环地址", addr)
		}
	}
}

func TestGuardRejectsUnauthorized(t *testing.T) {
	guard := NewGuard("127.0.0.1:8765")
	handler := guard.Require(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	do := func(method, path, host, token, origin string) int {
		request := httptest.NewRequest(method, "http://"+host+path, nil)
		request.Host = host
		if token != "" {
			request.Header.Set("X-OpenMedia-Token", token)
		}
		if origin != "" {
			request.Header.Set("Origin", origin)
		}
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, request)
		return recorder.Code
	}

	if code := do(http.MethodGet, "/api/health", "127.0.0.1:8765", "", ""); code != http.StatusForbidden {
		t.Fatalf("缺少令牌应返回 403，实际：%d", code)
	}
	if code := do(http.MethodGet, "/api/health", "127.0.0.1:8765", "wrong", ""); code != http.StatusForbidden {
		t.Fatalf("错误令牌应返回 403，实际：%d", code)
	}
	if code := do(http.MethodGet, "/api/health", "evil.example:8765", guard.Token(), ""); code != http.StatusForbidden {
		t.Fatalf("非本机 Host 应返回 403，实际：%d", code)
	}
	if code := do(http.MethodPost, "/api/download", "127.0.0.1:8765", guard.Token(), "http://evil.example"); code != http.StatusForbidden {
		t.Fatalf("跨站 Origin 应返回 403，实际：%d", code)
	}
	if code := do(http.MethodGet, "/api/health", "127.0.0.1:8765", guard.Token(), ""); code != http.StatusOK {
		t.Fatalf("合法请求应返回 200，实际：%d", code)
	}
	if code := do(http.MethodPost, "/api/attest", "localhost:8765", guard.Token(), "http://localhost:8765"); code != http.StatusOK {
		t.Fatalf("同源 POST 应返回 200，实际：%d", code)
	}
}

func TestAttestationLifecycle(t *testing.T) {
	if (Attestation{}).Accepted() {
		t.Fatal("空声明不应视为已确认")
	}
	accepted := Accept()
	if !accepted.Accepted() {
		t.Fatal("Accept() 生成的声明应有效")
	}
	stale := accepted
	stale.Version = "2000-01-01"
	if stale.Accepted() {
		t.Fatal("旧版本声明不应有效")
	}
}

func TestWriteSidecar(t *testing.T) {
	dir := t.TempDir()
	output := filepath.Join(dir, "示例视频.mp4")
	if err := os.WriteFile(output, []byte("fake"), 0o644); err != nil {
		t.Fatal(err)
	}

	path, err := WriteSidecar(output, Metadata{
		Tool:        "OpenMedia",
		SourceURL:   "https://example.com/v/1",
		Attestation: Accept(),
	})
	if err != nil {
		t.Fatalf("写 sidecar 失败：%v", err)
	}
	if filepath.Ext(path) != ".json" && !strings.HasSuffix(path, SidecarSuffix) {
		t.Fatalf("sidecar 文件名不符合预期：%s", path)
	}
	payload, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(payload), MetadataNotice) {
		t.Fatal("sidecar 应包含版权声明")
	}
	if !strings.Contains(string(payload), "https://example.com/v/1") {
		t.Fatal("sidecar 应包含来源链接")
	}
}
