package logging

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
)

// 日志轮转的默认上限。
//
// 单份 8 MiB、保留 3 份：TRACE 关着时日志约 0.02 MiB/天，一份就够写一年；
// 打开 TRACE 排查协议时约 1.4 MiB/天，单份约 6 天、三份约 17 天，够一次问题
// 从出现到被追。每路日志磁盘上限 24 MiB，gameserver+gateway+launcher 合计约 72 MiB，
// 对装在玩家机器上的本地服务是可接受的量级。
const (
	MaxLogBytes int64 = 8 << 20
	MaxLogFiles       = 3
)

// File 是按行追加、超过上限自动轮转的日志文件。
//
// 为什么不用 bufio：进程可能被强杀（launcher 用 Process.Kill 停子进程），
// 缓冲区里的行会整批丢失。这里每次写都直接落到句柄，崩溃最多丢正在写的那一行。
// 写失败不 panic，返回错误让调用方决定是否降级为只写 stdout。
type File struct {
	mu       sync.Mutex
	f        *os.File
	path     string
	size     int64
	maxBytes int64
	keep     int
	// retryAt 是轮转失败后的重试水位：别的进程占着文件时（Windows 改名要求独占），
	// 每行都撞一次改名是白费，等到再长出一截才重试。
	retryAt int64
	// rotateErr 记录最近一次改名失败的原因，供面板/诊断读取；写入路径不因它失败。
	rotateErr error
}

// OpenFile 打开（不存在则创建）日志文件，父目录不存在时一并创建。
// 超过 MaxLogBytes 时轮转，最多保留 MaxLogFiles 份（含正在写的那份）。
func OpenFile(path string) (*File, error) {
	return OpenFileWithLimit(path, MaxLogBytes, MaxLogFiles)
}

// OpenFileWithLimit 同 OpenFile，但可指定单份上限与保留份数。
// maxBytes <= 0 表示不轮转；keep 小于 1 时按 1 处理。
func OpenFileWithLimit(path string, maxBytes int64, keep int) (*File, error) {
	if keep < 1 {
		keep = 1
	}
	if dir := filepath.Dir(path); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, err
		}
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return nil, err
	}
	l := &File{f: f, path: path, maxBytes: maxBytes, keep: keep}
	// 沿用上次留下的文件时接着算大小，否则重启后要重新涨满一轮才轮转。
	if st, statErr := f.Stat(); statErr == nil {
		l.size = st.Size()
	}
	return l, nil
}

// WriteLine 追加一行（自动补换行），写之前按需轮转。
// 句柄已关闭时返回 os.ErrClosed。
func (l *File) WriteLine(line string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.f == nil {
		return os.ErrClosed
	}
	n := int64(len(line)) + 1
	// size > 0 的守卫：单行本身就超过上限时，不能每行都轮转出一个空文件。
	if l.maxBytes > 0 && l.size > 0 && l.size+n > l.maxBytes && l.size >= l.retryAt {
		// 改名失败只影响历史份，当前行照样能写，所以不当作写入错误往上抛；
		// 只有重开失败（写不进去）才算错。
		if err := l.rotateLocked(); err != nil {
			return err
		}
	}
	written, writeErr := l.f.WriteString(line + "\n")
	l.size += int64(written)
	return writeErr
}

// rotateLocked 把当前文件让给 .1，旧份依次后移，最老的丢弃。
// 保留份数是 path、path.1 … path.(keep-1)；调用方持锁。
// 重开失败才返回错误；改名失败只影响历史份，不丢当前行，所以先写后报。
//
// 改名在 Windows 上要求独占：别的进程（编辑器、tail）开着这个文件时会失败。
// 那种情况不能让调用方以为日志坏了，也不能每行都重试一次改名，
// 所以失败时把重试水位抬到当前大小的两倍，先继续往原文件追加。
func (l *File) rotateLocked() error {
	_ = l.f.Close()
	l.f = nil
	var renameErr error
	if l.keep > 1 {
		_ = os.Remove(seqPath(l.path, l.keep-1))
		for i := l.keep - 2; i >= 1; i-- {
			if err := os.Rename(seqPath(l.path, i), seqPath(l.path, i+1)); err != nil && !os.IsNotExist(err) && renameErr == nil {
				renameErr = err
			}
		}
		if err := os.Rename(l.path, seqPath(l.path, 1)); err != nil && renameErr == nil {
			renameErr = err
		}
	} else {
		// 只保留 1 份时没有历史文件可让，直接清空；否则大小永远降不下来，每行都轮转。
		if err := os.Remove(l.path); err != nil && !os.IsNotExist(err) && renameErr == nil {
			renameErr = err
		}
	}
	f, err := os.OpenFile(l.path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return fmt.Errorf("轮转后重开日志失败: %w", err)
	}
	l.f = f
	// 改名失败时文件没被让走，大小还是原来的，不能清零——清零会让下一条
	// 记录以为一切正常，接着按错误的大小判断轮转。
	if renameErr != nil {
		if st, statErr := f.Stat(); statErr == nil {
			l.size = st.Size()
		}
		l.retryAt = l.size * 2
		l.rotateErr = renameErr
		// 历史份没让走不是写入失败：返回 nil 让当前行继续写。
		return nil
	}
	l.size = 0
	l.retryAt = 0
	l.rotateErr = nil
	return nil
}

// seqPath 返回第 n 份的路径（n <= 0 即当前文件）。
func seqPath(path string, n int) string {
	if n <= 0 {
		return path
	}
	return fmt.Sprintf("%s.%d", path, n)
}

// RotateError 返回最近一次轮转改名失败的原因（成功轮转后清空）。
// 调用方可用它把「历史份没让走」告诉运维，而不是让日志悄悄涨大。
func (l *File) RotateError() error {
	if l == nil {
		return nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.rotateErr
}

// Path 返回文件路径（空接收者安全）。
func (l *File) Path() string {
	if l == nil {
		return ""
	}
	return l.path
}

// Close 关闭句柄；重复调用安全。
func (l *File) Close() error {
	if l == nil {
		return nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.f == nil {
		return nil
	}
	err := l.f.Close()
	l.f = nil
	return err
}
