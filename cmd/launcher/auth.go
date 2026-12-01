package main

import (
	"net"
	"net/http"
	"strings"

	"rf4server/internal/admin"
)

// withRemoteAuth 给统一控制面板的非 /admin/ 接口加认证。
//
// 设计：
//   - /admin/ 子树由 admin.Server 自己用 JWT 保护，不在此重复校验。
//   - 页面壳「/」无敏感信息且是登录入口，放行（远程要先进页面才能登录管理后台）。
//   - 其余 /api/* 是运行控制接口（启停服务/读日志/改 hosts/启动游戏等），
//     回环来源（本机双击启动的默认体验）放行；非回环来源必须带有效管理 JWT。
//
// 只根据 r.RemoteAddr（TCP 实际来源）判断回环，不看 X-Forwarded-For 等可伪造头。
func (a *app) withRemoteAuth(next http.Handler) http.Handler {
	secret := []byte(a.cfg.Admin.JWTSecret)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Path
		if p == "/" || p == "/admin" || strings.HasPrefix(p, "/admin/") {
			next.ServeHTTP(w, r)
			return
		}
		if !strings.HasPrefix(p, "/api/") {
			next.ServeHTTP(w, r)
			return
		}
		if isLoopbackRemote(r.RemoteAddr) {
			next.ServeHTTP(w, r)
			return
		}
		// 远程只读状态接口免登录：另一台机器打开控制中心首页即可看到
		// 启动/运行状态；所有控制类 API（start/stop/restart 等）仍需 Bearer token。
		if r.Method == http.MethodGet && isReadOnlyStatusPath(p) {
			next.ServeHTTP(w, r)
			return
		}
		if admin.VerifyToken(secret, r.Header.Get("Authorization")) == "" {
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			w.Header().Set("WWW-Authenticate", "Bearer")
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":"远程访问需要管理登录：请先在「管理后台」页登录，再操作运行控制"}`))
			return
		}
		next.ServeHTTP(w, r)
	})
}

// isLoopbackRemote 判断 TCP 对端是否为回环地址。
// 用 net.SplitHostPort 拆端口，兼容 "127.0.0.1:1234" 与 "[::1]:1234"。
func isLoopbackRemote(remoteAddr string) bool {
	host, _, err := net.SplitHostPort(remoteAddr)
	if err != nil {
		host = strings.TrimSpace(remoteAddr)
	}
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// isReadOnlyStatusPath 列出远程可免登录读取的状态接口。
// 只包含 GET 且无副作用的端点；任何会改变服务状态的接口都不在此列。
func isReadOnlyStatusPath(p string) bool {
	switch p {
	case "/api/status", "/api/overview", "/api/hosts":
		return true
	}
	return false
}
