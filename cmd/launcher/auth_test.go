package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"rf4server/internal/config"
)

func TestIsLoopbackRemote(t *testing.T) {
	cases := []struct {
		addr string
		want bool
	}{
		{"127.0.0.1:12345", true},
		{"[::1]:12345", true},
		{"localhost:9500", true},
		{"192.168.1.10:54321", false},
		{"10.0.0.5:1234", false},
		{"", false},
	}
	for _, c := range cases {
		if got := isLoopbackRemote(c.addr); got != c.want {
			t.Errorf("isLoopbackRemote(%q) = %v, want %v", c.addr, got, c.want)
		}
	}
}

func TestWithRemoteAuth(t *testing.T) {
	a := &app{cfg: &config.Config{Admin: config.Admin{JWTSecret: "test-secret"}}}
	ok := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	h := a.withRemoteAuth(ok)

	// 页面壳与 admin 子树：任何来源都放行（admin 自己有 JWT）。
	for _, p := range []string{"/", "/admin", "/admin/", "/admin/api/login"} {
		r := httptest.NewRequest("GET", p, nil)
		r.RemoteAddr = "192.168.1.10:1234"
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != http.StatusNoContent {
			t.Errorf("path %s remote should pass, got %d", p, w.Code)
		}
	}

	// 非 /api/ 静态资源：放行。
	r := httptest.NewRequest("GET", "/style.css", nil)
	r.RemoteAddr = "192.168.1.10:1234"
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusNoContent {
		t.Errorf("static should pass, got %d", w.Code)
	}

	// 回环来源的 /api/status：无令牌放行（本机默认体验）。
	r = httptest.NewRequest("GET", "/api/status", nil)
	r.RemoteAddr = "127.0.0.1:1234"
	w = httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusNoContent {
		t.Errorf("loopback /api/status should pass, got %d", w.Code)
	}

	// 远程来源的 /api/status：只读状态接口免登录（commit 3dc749b2，
	// 另一台机器打开控制中心首页即可看到运行状态），无令牌放行 204。
	r = httptest.NewRequest("GET", "/api/status", nil)
	r.RemoteAddr = "192.168.1.10:1234"
	w = httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusNoContent {
		t.Errorf("remote read-only /api/status should pass, got %d", w.Code)
	}
	// 只读白名单之外的 /api/ 仍需令牌：远程 GET /api/logs → 401。
	r = httptest.NewRequest("GET", "/api/logs", nil)
	r.RemoteAddr = "192.168.1.10:1234"
	w = httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusUnauthorized {
		t.Errorf("remote /api/logs (not read-only) without token should 401, got %d", w.Code)
	}
	// 控制类 POST /api/status 也不在只读白名单（只读仅 GET）→ 401。
	r = httptest.NewRequest("POST", "/api/status", nil)
	r.RemoteAddr = "192.168.1.10:1234"
	w = httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusUnauthorized {
		t.Errorf("remote POST /api/status without token should 401, got %d", w.Code)
	}

	// 远程来源的 /api/start：无效令牌 → 401。
	r = httptest.NewRequest("POST", "/api/start", nil)
	r.RemoteAddr = "192.168.1.10:1234"
	r.Header.Set("Authorization", "Bearer invalid.token.here")
	w = httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusUnauthorized {
		t.Errorf("remote /api/start with bad token should 401, got %d", w.Code)
	}

	// 伪造 X-Forwarded-For 不能绕过回环判定（用 RemoteAddr 为准）。
	r = httptest.NewRequest("POST", "/api/stop?name=gameserver", nil)
	r.RemoteAddr = "192.168.1.10:1234"
	r.Header.Set("X-Forwarded-For", "127.0.0.1")
	w = httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusUnauthorized {
		t.Errorf("spoofed X-Forwarded-For must not bypass auth, got %d", w.Code)
	}

	// 远程来源 + 有效令牌（用同一 secret 签发）→ 放行。
	tok := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{
		"username": "admin", "exp": time.Now().Add(time.Hour).Unix(),
	})
	signed, err := tok.SignedString([]byte("test-secret"))
	if err != nil {
		t.Fatal(err)
	}
	r = httptest.NewRequest("POST", "/api/restart?name=gateway", nil)
	r.RemoteAddr = "192.168.1.10:1234"
	r.Header.Set("Authorization", "Bearer "+signed)
	w = httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusNoContent {
		t.Errorf("remote with valid token should pass, got %d", w.Code)
	}
}
