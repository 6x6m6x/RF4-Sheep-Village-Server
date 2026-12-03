package supervisor

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// 停止路径的真实回归：子进程 stdout 尾行和 supervise 的“已停止”都必须落盘，
// 句柄只能在两者都写完之后关闭。旧实现在 StopOne 里立刻关句柄，最终行只留在内存。
func TestStopOneFinalLineAndTailReachLogFile(t *testing.T) {
	if os.Getenv("RF4_LOG_TAIL_HELPER") == "1" {
		fmt.Println("stdout-tail-before-stop")
		time.Sleep(30 * time.Second)
		os.Exit(0)
	}

	exe, err := os.Executable()
	if err != nil {
		t.Skipf("取不到测试可执行文件: %v", err)
	}
	logDir := filepath.Join(t.TempDir(), "logs")
	s := New(filepath.Dir(exe), "config.yaml", logDir)
	defer s.Close()
	p := s.procs["gateway"]
	p.spec.ExeName = filepath.Base(exe)
	p.spec.Args = []string{"-test.run=^TestStopOneFinalLineAndTailReachLogFile$"}
	t.Setenv("RF4_LOG_TAIL_HELPER", "1")

	if err := s.launch(p); err != nil {
		t.Fatalf("launch: %v", err)
	}

	// 等 stdout 真的被 scanner 收进环形缓冲，避免 kill 早于子进程写出尾行。
	deadline := time.Now().Add(5 * time.Second)
	seenTail := false
	for time.Now().Before(deadline) {
		p.ringMu.Lock()
		seenTail = strings.Contains(strings.Join(p.ring, "\n"), "stdout-tail-before-stop")
		p.ringMu.Unlock()
		if seenTail {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !seenTail {
		t.Fatal("子进程 stdout 尾行未被读取，用例前提不成立")
	}

	if err := s.StopOne("gateway"); err != nil {
		t.Fatalf("StopOne: %v", err)
	}
	s.supervise(p)

	data, err := os.ReadFile(s.LogFilePath("gateway"))
	if err != nil {
		t.Fatalf("读取日志文件: %v", err)
	}
	got := string(data)
	for _, want := range []string{"stdout-tail-before-stop", "[gateway] 已停止"} {
		if !strings.Contains(got, want) {
			t.Fatalf("落盘日志缺少 %q，实得 %q", want, got)
		}
	}

	p.ringMu.Lock()
	stillOpen := p.logFile != nil
	p.ringMu.Unlock()
	if stillOpen {
		t.Fatal("supervise 收尾后日志句柄仍未关闭")
	}
}
