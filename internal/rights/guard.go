package rights

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"net"
	"net/http"
	"net/url"
	"strings"
)

// Guard 实现本地访问控制：
//   - 监听地址必须是回环地址（由 IsLoopbackAddr 在启动时校验）；
//   - 校验 Host 头，抵御 DNS rebinding；
//   - 所有 /api 请求必须携带本次进程启动时生成的随机令牌；
//   - 状态变更请求额外校验 Origin / Sec-Fetch-Site，抵御跨站请求伪造。
type Guard struct {
	token string
	hosts map[string]struct{}
}

// NewGuard 按监听地址生成守卫与随机令牌。
func NewGuard(listenAddr string) *Guard {
	guard := &Guard{token: randomToken(), hosts: make(map[string]struct{})}

	host, port, err := net.SplitHostPort(listenAddr)
	if err != nil {
		return guard
	}
	names := []string{host}
	switch host {
	case "127.0.0.1", "::1":
		names = append(names, "localhost")
	}
	for _, name := range names {
		guard.hosts[net.JoinHostPort(name, port)] = struct{}{}
	}
	return guard
}

// Token 返回当前会话令牌，用于注入本地页面。
func (g *Guard) Token() string { return g.token }

// IsLoopbackAddr 判断监听地址是否只绑定回环接口。
func IsLoopbackAddr(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return false
	}
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// Require 是 HTTP 中间件，对静态资源与 API 分别施加校验。
func (g *Guard) Require(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := g.checkHost(r); err != nil {
			deny(w, err)
			return
		}
		if strings.HasPrefix(r.URL.Path, "/api/") {
			if err := g.checkToken(r); err != nil {
				deny(w, err)
				return
			}
			if isStateChanging(r.Method) {
				if err := g.checkOrigin(r); err != nil {
					deny(w, err)
					return
				}
			}
		}
		next.ServeHTTP(w, r)
	})
}

func (g *Guard) checkHost(r *http.Request) error {
	if len(g.hosts) == 0 {
		return invalidRequestError("服务未正确配置监听地址")
	}
	if _, ok := g.hosts[r.Host]; !ok {
		return invalidRequestError("拒绝非本机 Host 的请求：" + r.Host)
	}
	return nil
}

func (g *Guard) checkToken(r *http.Request) error {
	got := r.Header.Get("X-OpenMedia-Token")
	if got == "" && r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/cover") {
		// <img> 标签无法自定义请求头，封面接口允许通过查询参数传递令牌。
		got = r.URL.Query().Get("token")
	}
	if got == "" {
		return invalidRequestError("缺少访问令牌，请从本地页面进入")
	}
	if subtle.ConstantTimeCompare([]byte(got), []byte(g.token)) != 1 {
		return invalidRequestError("访问令牌无效，请刷新本地页面后重试")
	}
	return nil
}

func (g *Guard) checkOrigin(r *http.Request) error {
	origin := r.Header.Get("Origin")
	if origin == "" {
		if strings.EqualFold(r.Header.Get("Sec-Fetch-Site"), "cross-site") {
			return invalidRequestError("拒绝跨站请求")
		}
		return nil
	}
	parsed, err := url.Parse(origin)
	if err != nil {
		return invalidRequestError("Origin 头无法解析")
	}
	if _, ok := g.hosts[parsed.Host]; !ok {
		return invalidRequestError("拒绝来自其他来源的请求：" + parsed.Host)
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return invalidRequestError("Origin 协议不被允许")
	}
	return nil
}

func isStateChanging(method string) bool {
	switch method {
	case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		return true
	}
	return false
}

type requestError struct{ msg string }

func (e requestError) Error() string { return e.msg }

func invalidRequestError(msg string) error { return requestError{msg: msg} }

func deny(w http.ResponseWriter, err error) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusForbidden)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
}

func randomToken() string {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return ""
	}
	return hex.EncodeToString(buf)
}
