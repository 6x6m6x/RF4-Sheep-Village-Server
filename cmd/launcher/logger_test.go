package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"rf4server/internal/logging"
)

// launcher.exe 是以 -H=windowsgui 构建的，没有控制台：写 stdout 等于丢弃。
// 不落盘的直接后果是"启动失败""hosts 切换失败"在机器上不留任何痕迹。
func TestPanelLoggerWritesToFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "logs", "launcher.log")
	f, err := logging.OpenFile(path)
	if err != nil {
		t.Fatalf("OpenFile: %v", err)
	}
	l := panelLogger{f: f}
	l.Info("hosts 已指向本地服")
	l.Warn("hosts 自动切换失败")
	l.Error("进程启动失败")
	_ = f.Close()

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读取 launcher.log: %v", err)
	}
	got := string(data)
	for _, want := range []string{"hosts 已指向本地服", "hosts 自动切换失败", "进程启动失败"} {
		if !strings.Contains(got, want) {
			t.Fatalf("launcher.log 缺少 %q，实得 %q", want, got)
		}
	}
	if !strings.Contains(got, "launcher WARN:") || !strings.Contains(got, "launcher ERROR:") {
		t.Fatalf("级别前缀缺失，实得 %q", got)
	}
}

// 没有落盘句柄时不能 panic：早期初始化阶段（配置还没加载）就是这个状态。
func TestPanelLoggerWithoutFileIsSafe(t *testing.T) {
	panelLogger{}.Info("无句柄")
	panelLogger{}.Warn("无句柄")
	panelLogger{}.Error("无句柄")
}
