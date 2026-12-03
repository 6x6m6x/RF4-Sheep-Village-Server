package supervisor

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// 落盘是"日志有没有留在机器上"的唯一保证：面板只读内存环形，进程一退就没了。
func TestProcLogPersistsToFile(t *testing.T) {
	logDir := filepath.Join(t.TempDir(), "logs")
	s := New(t.TempDir(), "config.yaml", logDir)
	p := s.procs["gameserver"]

	s.openLogFile(p)
	p.logf("声呐鱼群 %d", 7)
	p.logf("第二行")
	p.closeLogFile()

	path := s.LogFilePath("gameserver")
	if path == "" {
		t.Fatalf("LogFilePath 为空，落盘未配置")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读取日志文件: %v", err)
	}
	got := string(data)
	if !strings.Contains(got, "声呐鱼群 7") || !strings.Contains(got, "第二行") {
		t.Fatalf("落盘内容缺行，实得 %q", got)
	}
}

// 旧实现首次打开失败后 p.logFile 一直为 nil 却被当成"已打开"，重启也不再重开：
// 目录权限修好、磁盘腾出空间之后仍然一条不写。这里锁死"每次拉起都重开"。
func TestOpenLogFileRetriesAfterFailure(t *testing.T) {
	root := t.TempDir()
	blocker := filepath.Join(root, "blocked")
	if err := os.WriteFile(blocker, []byte("x"), 0o644); err != nil {
		t.Fatalf("准备占位文件: %v", err)
	}
	// 父路径是普通文件，MkdirAll 必然失败。
	logDir := filepath.Join(blocker, "logs")
	s := New(t.TempDir(), "config.yaml", logDir)
	p := s.procs["gateway"]

	s.openLogFile(p)
	p.ringMu.Lock()
	logErr := p.logErr
	p.ringMu.Unlock()
	if logErr == "" {
		t.Fatalf("打开失败时必须记录原因，而不是静默丢日志")
	}
	// 失败原因要能在 /api/status 里被看见。
	var reported string
	for _, info := range s.Status() {
		if info.Name == "gateway" {
			reported = info.LogError
		}
	}
	if reported != logErr {
		t.Fatalf("Status().LogError=%q，期望 %q", reported, logErr)
	}

	// 障碍移除后再拉起一次：必须真正写进去。
	if err := os.Remove(blocker); err != nil {
		t.Fatalf("移除占位文件: %v", err)
	}
	s.openLogFile(p)
	p.logf("恢复后的第一行")
	p.closeLogFile()

	data, err := os.ReadFile(s.LogFilePath("gateway"))
	if err != nil {
		t.Fatalf("重试后应能读到日志文件: %v", err)
	}
	if !strings.Contains(string(data), "恢复后的第一行") {
		t.Fatalf("重试后仍未落盘，实得 %q", string(data))
	}
}

// 端到端：真实拉起一个子进程，它的 stdout 必须出现在 logs/<name>.log 里。
// 这一层是前面两个用例补不上的——管道读取 goroutine、进程退出时机都参与其中。
func TestLaunchedProcessStdoutReachesLogFile(t *testing.T) {
	if os.Getenv("RF4_LOG_PERSIST_HELPER") == "1" {
		fmt.Println("探鱼器回声：真网格")
		fmt.Println("helper done")
		os.Exit(0)
	}

	exe, err := os.Executable()
	if err != nil {
		t.Skipf("取不到测试可执行文件: %v", err)
	}
	logDir := filepath.Join(t.TempDir(), "logs")
	s := New(filepath.Dir(exe), "config.yaml", logDir)
	p := &proc{spec: Spec{Name: "probe", ExeName: filepath.Base(exe), LogFile: "probe.log"},
		stopReq: false}
	p.spec.Args = []string{"-test.run=TestLaunchedProcessStdoutReachesLogFile"}

	t.Setenv("RF4_LOG_PERSIST_HELPER", "1")
	if err := s.launch(p); err != nil {
		t.Fatalf("launch: %v", err)
	}
	cmd := p.cmd
	go func() { _ = cmd.Wait() }()

	// 这个 proc 不属于 s.procs（不是内置进程），路径直接由 logDir 推出。
	path := filepath.Join(logDir, "probe.log")
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		data, err := os.ReadFile(path)
		if err == nil && strings.Contains(string(data), "探鱼器回声：真网格") {
			p.closeLogFile() // 释放句柄，否则 TempDir 清理会失败
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	p.closeLogFile()
	data, _ := os.ReadFile(path)
	t.Fatalf("子进程 stdout 未落盘，实得 %q", string(data))
}

// 停止行必须落进文件：StopOne 若先关句柄再写「收到停止指令」，这一行会只剩在内存环形里，
// 进程一退就彻底没了——重启后看日志的人看不到是谁停的。
func TestStopOneWritesStopLineBeforeClosingHandle(t *testing.T) {
	if os.Getenv("RF4_STOP_LINE_HELPER") == "1" {
		time.Sleep(30 * time.Second)
		os.Exit(0)
	}

	logDir := filepath.Join(t.TempDir(), "logs")
	s := New(t.TempDir(), "config.yaml", logDir)
	defer s.Close() // StopOne 会顺带写 launcher.log，句柄留着 TempDir 清理会失败
	p := s.procs["gateway"]

	cmd := exec.Command(os.Args[0], "-test.run=TestStopOneWritesStopLineBeforeClosingHandle")
	cmd.Env = append(os.Environ(), "RF4_STOP_LINE_HELPER=1")
	if err := cmd.Start(); err != nil {
		t.Fatalf("启动占位子进程: %v", err)
	}
	defer func() { _ = cmd.Process.Kill(); _, _ = cmd.Process.Wait() }()

	s.mu.Lock()
	p.cmd = cmd
	s.mu.Unlock()

	s.openLogFile(p)
	p.logf("准备停止")
	if err := s.StopOne("gateway"); err != nil {
		t.Fatalf("StopOne: %v", err)
	}

	data, err := os.ReadFile(s.LogFilePath("gateway"))
	if err != nil {
		t.Fatalf("读取日志文件: %v", err)
	}
	got := string(data)
	if !strings.Contains(got, "准备停止") {
		t.Fatalf("停止前的行丢了，实得 %q", got)
	}
	if !strings.Contains(got, "[gateway] 收到停止指令") {
		t.Fatalf("停止行没落盘，实得 %q", got)
	}
}

// 未配置日志目录时不能凭空造出路径，Status 里也不该出现 log_file。
func TestLogFilePathEmptyWithoutLogDir(t *testing.T) {
	s := New(t.TempDir(), "config.yaml", "")
	if got := s.LogFilePath("gameserver"); got != "" {
		t.Fatalf("logDir 为空时 LogFilePath=%q，期望空", got)
	}
	if got := s.LauncherLogPath(); got != "" {
		t.Fatalf("logDir 为空时 LauncherLogPath=%q，期望空", got)
	}
}
