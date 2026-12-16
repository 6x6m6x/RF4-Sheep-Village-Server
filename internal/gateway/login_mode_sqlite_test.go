package gateway

import (
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"

	"rf4server/internal/config"
	"rf4server/internal/store"
)

// TestSQLiteStoreLoginModeSwitch 端到端锁定「后台写 tunables → 网关登录模式随之切换」：
// 账号体系始终打底可用，开关只控制无凭据的 IP 免密。
func TestSQLiteStoreLoginModeSwitch(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "mode.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := db.Migrate(); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	st := NewSQLiteStore(db, slog.New(slog.NewTextHandler(io.Discard, nil)))

	// 后台建正式账号（与用户管理页走同一张 gw_account）。
	if err := db.AccountCreate(ctx, "formal", store.PasswordSHA1("pw1"), 1000001); err != nil {
		t.Fatal(err)
	}
	ls := &LoginServer{
		cfg:   config.Gateway{TokenTTL: 1, AccountsFallbackIP: true},
		store: st,
		log:   slog.New(slog.NewTextHandler(io.Discard, nil)),
		ipUID: newIPUIDTable(config.Gateway{UseridMapFile: filepath.Join(t.TempDir(), "ip.json")}),
	}
	registerTestLoginMetrics()
	login := func(q string) string {
		_, body := doLogin(ls, q)
		return body
	}

	// 未设置：IP 免密可用。
	if body := login("version=4.0.25034"); !strings.Contains(body, `success="true"`) {
		t.Fatalf("未设置开关应允许 IP 免密: %s", body)
	}
	// 后台写入 require_account_login=1：无凭据被拒，账号密码仍可用。
	if err := db.TunableSet(ctx, "require_account_login", "1", "admin"); err != nil {
		t.Fatal(err)
	}
	if body := login("version=4.0.25034"); strings.Contains(body, `success="true"`) {
		t.Fatalf("开关=1 应禁止 IP 免密: %s", body)
	}
	if body := login("login=formal&password=" + sha1Hex("pw1")); !strings.Contains(body, `success="true"`) {
		t.Fatalf("开关=1 时正式账号必须可用: %s", body)
	}
	// 后台改回 0：IP 免密恢复。
	if err := db.TunableSet(ctx, "require_account_login", "0", "admin"); err != nil {
		t.Fatal(err)
	}
	if body := login("version=4.0.25034"); !strings.Contains(body, `success="true"`) {
		t.Fatalf("开关=0 应恢复 IP 免密: %s", body)
	}
}
