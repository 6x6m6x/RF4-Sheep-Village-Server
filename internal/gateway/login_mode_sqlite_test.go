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

// TestSQLiteAccountLoginNoFallback 真库验证：账号密码始终可用，无凭据一律拒绝。
func TestSQLiteAccountLoginNoFallback(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "mode.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.Migrate(); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := db.AccountCreate(ctx, "formal", store.PasswordSHA1("pw1"), 1000001); err != nil {
		t.Fatal(err)
	}
	ls := &LoginServer{
		cfg:   config.Gateway{TokenTTL: 1},
		store: NewSQLiteStore(db, slog.New(slog.NewTextHandler(io.Discard, nil))),
		log:   slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
	registerTestLoginMetrics()
	login := func(q string) string {
		_, body := doLogin(ls, q)
		return body
	}
	if body := login("version=4.0.25034&login=formal&password=" + sha1Hex("pw1")); !strings.Contains(body, `success="true"`) {
		t.Fatalf("账号密码登录失败: %s", body)
	}
	if body := login("version=4.0.25034"); strings.Contains(body, `success="true"`) {
		t.Fatalf("无凭据必须拒绝: %s", body)
	}
}
