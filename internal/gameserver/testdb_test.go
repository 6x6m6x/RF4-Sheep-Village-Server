package gameserver

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"rf4server/internal/store"
)

var gameserverTestDBRoot string

func TestMain(m *testing.M) {
	root, err := os.MkdirTemp("", "rf4-gameserver-test-*")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	gameserverTestDBRoot = root
	code := m.Run()
	_ = os.RemoveAll(root)
	os.Exit(code)
}

type testDBTemplateKind int

const (
	testDBMigrated testDBTemplateKind = iota
	testDBItems
	testDBSkills
	testDBRecipes
)

// testDBTemplateSlot 缓存一份模板库的路径，每个 kind 只构建一次。
type testDBTemplateSlot struct {
	once sync.Once
	path string
	err  error
}

// testDBTemplates 按 testDBTemplateKind 下标取槽位。必须显式按枚举长度分配：
// 写成 [...]struct{...}{} 会得到长度为 0 的数组，任何 kind 都越界，
// 依赖静态目录的用例会全部静默 SKIP 而不是失败（2026-11-06 实测）。
var testDBTemplates = make([]testDBTemplateSlot, int(testDBRecipes)+1)

func testDBTemplatePath(kind testDBTemplateKind) (string, error) {
	if kind < 0 || int(kind) >= len(testDBTemplates) {
		return "", fmt.Errorf("未知测试数据库模板: %d", kind)
	}
	slot := &testDBTemplates[kind]
	slot.once.Do(func() {
		names := map[testDBTemplateKind]string{
			testDBMigrated: "migrated.db",
			testDBItems:    "item-def.db",
			testDBSkills:   "skills.db",
			testDBRecipes:  "recipes.db",
		}
		slot.path = filepath.Join(gameserverTestDBRoot, names[kind])
		slot.err = buildTestDBTemplate(slot.path, testDBTemplateTables(kind))
	})
	return slot.path, slot.err
}

func testDBTemplateTables(kind testDBTemplateKind) []string {
	switch kind {
	case testDBItems:
		return []string{"item_def"}
	case testDBSkills:
		return []string{"item_def", "skill_def", "skill_cat_def"}
	case testDBRecipes:
		// shop_item：贩卖机配方（*_vend）按货架价收费，ShelfPriceLowest 需要它。
		return []string{"item_def", "recipe", "shop_item"}
	default:
		return nil
	}
}

func buildTestDBTemplate(path string, staticTables []string) error {
	db, err := store.Open(path)
	if err != nil {
		return err
	}
	defer db.Close()
	if err := db.Migrate(); err != nil {
		return err
	}
	if len(staticTables) > 0 {
		staticPath := filepath.Join("..", "..", "server_data", "static.sqlite3")
		if _, err := db.SQL.Exec(`ATTACH DATABASE ? AS src`, staticPath); err != nil {
			return fmt.Errorf("附加静态库: %w", err)
		}
		for _, table := range staticTables {
			if _, err := db.SQL.Exec(`INSERT OR IGNORE INTO main.` + table + ` SELECT * FROM src.` + table); err != nil {
				_, _ = db.SQL.Exec(`DETACH DATABASE src`)
				return fmt.Errorf("导入静态表 %s: %w", table, err)
			}
		}
		if _, err := db.SQL.Exec(`DETACH DATABASE src`); err != nil {
			return err
		}
	}
	_, _ = db.SQL.Exec(`PRAGMA wal_checkpoint(TRUNCATE)`)
	return nil
}

func seedTestDBFile(t testing.TB, path string, kind testDBTemplateKind) {
	t.Helper()
	template, err := testDBTemplatePath(kind)
	if err != nil {
		t.Skipf("准备测试数据库模板: %v", err)
	}
	copyTestDBFile(t, template, path)
}

func openMigratedTestDB(t *testing.T) *store.DB {
	t.Helper()
	return openTestDBFromTemplate(t, testDBMigrated)
}

func openItemTestDB(t *testing.T) *store.DB {
	t.Helper()
	return openTestDBFromTemplate(t, testDBItems)
}

func openSkillCraftTestDB(t *testing.T) *store.DB {
	t.Helper()
	return openTestDBFromTemplate(t, testDBSkills)
}

func openRecipeTestDB(t *testing.T) *store.DB {
	t.Helper()
	return openTestDBFromTemplate(t, testDBRecipes)
}

func staticTestDBPath() string {
	return filepath.Join("..", "..", "server_data", "static.sqlite3")
}

// sampleForShort 在 -short 下截取稳定前缀，正常测试仍覆盖完整集合。
func sampleForShort[T any](t *testing.T, values []T, n int) []T {
	t.Helper()
	if !testing.Short() || len(values) <= n {
		return values
	}
	t.Logf("-short: 抽样 %d/%d", n, len(values))
	return values[:n]
}

// openStaticDBAtPath 打开已有主库并只读挂载静态资料库。
func openStaticDBAtPath(t testing.TB, path string) *store.DB {
	t.Helper()
	db, err := store.OpenWithStatic(path, staticTestDBPath())
	if err != nil {
		t.Fatalf("打开测试 SQLite（只读静态库）: %v", err)
	}
	if err := db.EnableStaticReadOnly(t.Context()); err != nil {
		_ = db.Close()
		t.Fatalf("启用测试静态库只读保护: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

// openStaticTestDB 只复制小型迁移库，静态资料表通过只读 ATTACH 复用
// server_data/static.sqlite3。适用于只读 item_def/recipe 等静态表、
// 但会写入玩家表的用例，避免每次测试复制整份静态资料。
func openStaticTestDB(t *testing.T) *store.DB {
	t.Helper()
	path := filepath.Join(t.TempDir(), "test.db")
	seedTestDBFile(t, path, testDBMigrated)
	return openStaticDBAtPath(t, path)
}

func openTestDBFromTemplate(t *testing.T, kind testDBTemplateKind) *store.DB {
	t.Helper()
	path := filepath.Join(t.TempDir(), "test.db")
	seedTestDBFile(t, path, kind)
	db, err := store.Open(path)
	if err != nil {
		t.Fatalf("打开测试 SQLite: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

// testDBTemplateCache 把模板库内容缓存到内存：2598 个子测试各要一份独立库，
// 若每次都从磁盘读 19MB 模板，Windows 上数百并发 XReadFile syscall 会把
// 全量测试拖到 10 分钟超时（2026-12-04 实测）。内存缓存后只剩写入目标文件。
var testDBTemplateCache sync.Map // src path -> []byte

func copyTestDBFile(t *testing.T, src, dst string) {
	t.Helper()
	data, ok := testDBTemplateCache.Load(src)
	if !ok {
		b, err := os.ReadFile(src)
		if err != nil {
			t.Fatalf("读取数据库模板: %v", err)
		}
		data, _ = testDBTemplateCache.LoadOrStore(src, b)
	}
	if err := os.WriteFile(dst, data.([]byte), 0o600); err != nil {
		t.Fatalf("复制数据库模板: %v", err)
	}
}

const fastBiteDelaySeconds = 0.5

func enableFastBites(t *testing.T, db *store.DB, srv *Server) {
	t.Helper()
	if err := db.TunableSet(t.Context(), "bite_delay_fixed", "0.5", "test"); err != nil {
		t.Fatalf("设置快速咬钩: %v", err)
	}
	srv.tunMu.Lock()
	srv.tunCache = map[string]float64{"bite_delay_fixed": fastBiteDelaySeconds}
	srv.tunAt = time.Now()
	srv.tunMu.Unlock()
}

func backdateCastForFastBite(t *testing.T, srv *Server, uid int64) {
	t.Helper()
	st := srv.stateFor(uid)
	st.mu.Lock()
	defer st.mu.Unlock()
	st.CastTs = time.Now().Add(-13 * time.Second)
	if st.FallSeen && !st.FallTs.IsZero() {
		st.FallTs = st.CastTs
	}
	st.RigSettled = true
}
