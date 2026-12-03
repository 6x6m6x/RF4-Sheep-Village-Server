package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"rf4server/internal/logging"
)

// launcher 自己写的日志和 supervisor 的进度行必须共用同一个 logging.File。
// 用小轮转上限做探针：若 supervisor 另外开一个默认 8MiB 句柄，logs/launcher.log
// 不会轮转出 .1，测试就会失败。
func TestLauncherAndSupervisorShareLogHandle(t *testing.T) {
	logDir := t.TempDir()
	path := filepath.Join(logDir, "launcher.log")
	f, err := logging.OpenFileWithLimit(path, 60, 2)
	if err != nil {
		t.Fatalf("OpenFileWithLimit: %v", err)
	}
	sup := newSupervisor(t.TempDir(), "config.yaml", logDir, f)
	defer sup.Close()

	for i := 0; i < 6; i++ {
		_ = sup.StopOne("gateway")
	}

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读 launcher.log: %v", err)
	}
	if !strings.Contains(string(data), "停止 gateway") {
		t.Fatalf("supervisor 进度行未写入注入句柄，实得 %q", data)
	}
	if _, err := os.Stat(path + ".1"); err != nil {
		t.Fatalf("注入句柄的轮转上限未生效，疑似 supervisor 另开句柄: %v", err)
	}
}
