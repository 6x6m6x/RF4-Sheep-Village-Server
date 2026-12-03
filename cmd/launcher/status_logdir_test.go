package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"rf4server/internal/config"
	"rf4server/internal/supervisor"
)

// /api/status 必须能回答"日志落在哪"：只有一个 log_dir 字段，
// 否则面板和排查都只能回到"文件在哪"的原点。
func TestStatusReportsLogDir(t *testing.T) {
	logDir := filepath.Join(t.TempDir(), "logs")
	a := &app{cfg: &config.Config{}, sup: supervisor.New(t.TempDir(), "config.yaml", logDir)}
	rr := httptest.NewRecorder()
	a.handleStatus(rr, httptest.NewRequest(http.MethodGet, "/api/status", nil))
	if rr.Code != http.StatusOK {
		t.Fatalf("code=%d, want 200", rr.Code)
	}
	var body struct {
		LogDir string `json:"log_dir"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &body); err != nil {
		t.Fatalf("解析响应: %v", err)
	}
	if body.LogDir == "" {
		t.Fatalf("log_dir 为空，面板无法指出日志路径")
	}
	if filepath.Base(body.LogDir) != "logs" {
		t.Fatalf("log_dir=%q，期望以 logs 结尾", body.LogDir)
	}
}
