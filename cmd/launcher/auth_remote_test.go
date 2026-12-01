package main

import "testing"

func TestReadOnlyStatusPath(t *testing.T) {
	allowed := []string{"/api/status", "/api/overview", "/api/hosts"}
	for _, p := range allowed {
		if !isReadOnlyStatusPath(p) {
			t.Errorf("%s 应允许远程只读访问", p)
		}
	}
	blocked := []string{"/api/start", "/api/stop", "/api/restart", "/api/game/launch",
		"/api/logs", "/api/admin/retry", "/api/update/dismiss", "/api/status/extra"}
	for _, p := range blocked {
		if isReadOnlyStatusPath(p) {
			t.Errorf("%s 不应在只读白名单", p)
		}
	}
}
