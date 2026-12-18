// Package testdb 为业务测试提供独立的已迁移 SQLite 副本。
// 迁移、升级和恢复测试应直接打开各自的原始数据库。
package testdb

import (
	"os"
	"path/filepath"
	"sync"
	"testing"
)

// New 接收打开函数以便 store 包内测试也能使用，避免循环依赖。
// 每个包只保存一份只读字节快照，不共享连接或可写文件。
func New[T interface {
	Migrate() error
	Close() error
}](open func(string) (T, error)) func(testing.TB) T {
	snapshot := sync.OnceValues(func() ([]byte, error) {
		dir, err := os.MkdirTemp("", "rf4-testdb-*")
		if err != nil {
			return nil, err
		}
		defer os.RemoveAll(dir)
		path := filepath.Join(dir, "template.db")
		db, err := open(path)
		if err != nil {
			return nil, err
		}
		// 最后一个连接关闭时 SQLite 将 WAL 写回主库。
		migrateErr := db.Migrate()
		closeErr := db.Close()
		if migrateErr != nil {
			return nil, migrateErr
		}
		if closeErr != nil {
			return nil, closeErr
		}
		return os.ReadFile(path)
	})
	return func(t testing.TB) T {
		t.Helper()
		data, err := snapshot()
		if err != nil {
			t.Fatalf("构建测试数据库模板: %v", err)
		}
		path := filepath.Join(t.TempDir(), "test.db")
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
		db, err := open(path)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = db.Close() })
		return db
	}
}
