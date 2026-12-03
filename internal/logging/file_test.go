package logging

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestOpenFileCreatesParentAndAppends(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "app.log")
	f, err := OpenFile(path)
	if err != nil {
		t.Fatalf("OpenFile: %v", err)
	}
	if err := f.WriteLine("第一行"); err != nil {
		t.Fatalf("WriteLine: %v", err)
	}
	if err := f.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	// 重新打开必须是追加而不是截断：重启后历史日志不能丢。
	f2, err := OpenFile(path)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	if err := f2.WriteLine("第二行"); err != nil {
		t.Fatalf("WriteLine after reopen: %v", err)
	}
	_ = f2.Close()

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	got := string(data)
	if !strings.Contains(got, "第一行\n") || !strings.Contains(got, "第二行\n") {
		t.Fatalf("日志内容不符，期望两行都在，实得 %q", got)
	}
	if strings.Count(got, "第一行") != 1 {
		t.Fatalf("首行被重复写入或截断：%q", got)
	}
}

func TestWriteLineAfterCloseFails(t *testing.T) {
	f, err := OpenFile(filepath.Join(t.TempDir(), "app.log"))
	if err != nil {
		t.Fatalf("OpenFile: %v", err)
	}
	if err := f.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := f.WriteLine("晚了"); err != os.ErrClosed {
		t.Fatalf("关闭后写入应返回 os.ErrClosed，实得 %v", err)
	}
	// 重复关闭必须安全：退出路径可能关两次。
	if err := f.Close(); err != nil {
		t.Fatalf("重复 Close: %v", err)
	}
	if f.Path() == "" {
		t.Fatalf("Path 不应为空")
	}
}

// 轮转后旧内容进 .1，当前文件重新从空开始。
func TestWriteLineRotatesWhenOverLimit(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "app.log")
	f, err := OpenFileWithLimit(path, 20, 3)
	if err != nil {
		t.Fatalf("OpenFileWithLimit: %v", err)
	}
	defer func() { _ = f.Close() }()

	for _, line := range []string{"AAAAAAAAAA", "BBBBBBBBBB", "CCCCCCCCCC"} {
		if err := f.WriteLine(line); err != nil {
			t.Fatalf("WriteLine(%q): %v", line, err)
		}
	}

	cur := mustRead(t, path)
	if strings.Contains(cur, "AAAAAAAAAA") {
		t.Fatalf("轮转后当前文件不应保留最旧的行，实得 %q", cur)
	}
	if !strings.Contains(cur, "CCCCCCCCCC") {
		t.Fatalf("最新一行必须写进当前文件，实得 %q", cur)
	}
	// 第二次轮转把第一次的 .1 顶到 .2：.1 是最新一份历史，.2 才是最早那份。
	prev := mustRead(t, path+".1")
	if !strings.Contains(prev, "BBBBBBBBBB") {
		t.Fatalf("最新的历史份应落在 .1，实得 %q", prev)
	}
	oldest := mustRead(t, path+".2")
	if !strings.Contains(oldest, "AAAAAAAAAA") {
		t.Fatalf("最早的历史份应顶到 .2，实得 %q", oldest)
	}
}

// 超过保留份数时最老的份被删除，份数不无限增长。
func TestRotateKeepsOnlyConfiguredCount(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "app.log")
	f, err := OpenFileWithLimit(path, 10, 2)
	if err != nil {
		t.Fatalf("OpenFileWithLimit: %v", err)
	}
	defer func() { _ = f.Close() }()

	for i := 0; i < 6; i++ {
		if err := f.WriteLine(strings.Repeat(string(rune('A'+i)), 10)); err != nil {
			t.Fatalf("WriteLine(%d): %v", i, err)
		}
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("ReadDir: %v", err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	if len(names) != 2 {
		t.Fatalf("保留 2 份时应只有 app.log 与 app.log.1，实得 %v", names)
	}
	if _, err := os.Stat(path + ".2"); !os.IsNotExist(err) {
		t.Fatalf("app.log.2 应已被删除，stat err=%v", err)
	}
}

// 单行本身就超过上限时不能每行轮转一次，否则会无限产出空文件。
func TestOversizedLineDoesNotSpinRotation(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "app.log")
	f, err := OpenFileWithLimit(path, 8, 3)
	if err != nil {
		t.Fatalf("OpenFileWithLimit: %v", err)
	}
	defer func() { _ = f.Close() }()

	if err := f.WriteLine("0123456789012345678901234567890"); err != nil {
		t.Fatalf("WriteLine: %v", err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("ReadDir: %v", err)
	}
	if len(entries) != 1 {
		t.Fatalf("首次写入不应轮转出空文件，实得 %d 个文件", len(entries))
	}
	if !strings.Contains(mustRead(t, path), "0123456789") {
		t.Fatalf("超长行必须完整写进当前文件")
	}
}

// 重启时接着上次的文件大小算，否则要重新涨满一轮才轮转。
func TestReopenResumesSizeAccounting(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "app.log")
	f, err := OpenFileWithLimit(path, 20, 2)
	if err != nil {
		t.Fatalf("OpenFileWithLimit: %v", err)
	}
	if err := f.WriteLine("AAAAAAAAAA"); err != nil {
		t.Fatalf("WriteLine: %v", err)
	}
	_ = f.Close()

	f2, err := OpenFileWithLimit(path, 20, 2)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer func() { _ = f2.Close() }()
	if err := f2.WriteLine("BBBBBBBBBB"); err != nil {
		t.Fatalf("WriteLine after reopen: %v", err)
	}

	if _, err := os.Stat(path + ".1"); err != nil {
		t.Fatalf("续写后总大小超过上限应触发轮转，stat .1 err=%v", err)
	}
}

// 轮转失败不能丢当前行，也不能让 size 归零（否则每行都重试改名）。
// 用目录占住 .1 让改名必然失败——Windows 和 POSIX 上改名到已存在目录都会报错。
func TestRotateFailureKeepsWriting(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "app.log")
	// .1 是目录（当前文件让不过去）；.2 是非空目录（删不掉，历史份也挪不过去）。
	// 两级都堵死，改名必然失败，而不是被正常地一路挪走。
	if err := os.Mkdir(path+".1", 0o755); err != nil {
		t.Fatalf("造障碍目录 .1: %v", err)
	}
	if err := os.Mkdir(path+".2", 0o755); err != nil {
		t.Fatalf("造障碍目录 .2: %v", err)
	}
	if err := os.WriteFile(filepath.Join(path+".2", "keep"), []byte("x"), 0o644); err != nil {
		t.Fatalf("填充 .2: %v", err)
	}
	f, err := OpenFileWithLimit(path, 10, 3)
	if err != nil {
		t.Fatalf("OpenFileWithLimit: %v", err)
	}
	defer func() { _ = f.Close() }()

	if err := f.WriteLine("AAAAAAAAAA"); err != nil {
		t.Fatalf("WriteLine: %v", err)
	}
	// 触发轮转：改名失败，但这一行必须照写不误。
	if err := f.WriteLine("BBBBBBBBBB"); err != nil {
		t.Fatalf("轮转失败时 WriteLine 不应报错（只影响历史份）: %v", err)
	}
	if err := f.WriteLine("CCCCCCCCCC"); err != nil {
		t.Fatalf("WriteLine: %v", err)
	}

	got := mustRead(t, path)
	for _, want := range []string{"AAAAAAAAAA", "BBBBBBBBBB", "CCCCCCCCCC"} {
		if !strings.Contains(got, want) {
			t.Fatalf("轮转失败后 %q 丢了，实得 %q", want, got)
		}
	}
	if f.size == 0 {
		t.Fatalf("轮转失败时 size 不能归零，否则每行都会重试改名")
	}
}

func mustRead(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile(%s): %v", path, err)
	}
	return string(data)
}
