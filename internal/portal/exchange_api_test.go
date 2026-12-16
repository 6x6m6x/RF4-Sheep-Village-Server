package portal

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"rf4server/internal/store"
)

// 45 万银币（=4500 万银分）兑换 1 份（200 万银分 → 100 金分）必须成功。
// 账号体系：先建账号登录拿会话，再调兑换接口。
func TestExchangeSilverEndpoint(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "ex.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.Migrate(); err != nil {
		t.Fatal(err)
	}
	if err := db.AccountCreate(context.Background(), "tester", store.PasswordSHA1("pw"), 42); err != nil {
		t.Fatal(err)
	}
	// 45 万银币 = 45,000,000 银分；金币 0
	if _, err := db.SQL.Exec(`UPDATE profile SET silver=45000000,gold=0 WHERE uid=42`); err != nil {
		t.Fatal(err)
	}
	s := New(db)
	call := func(method, path, token, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "https://game.test"+path, strings.NewReader(body))
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		return w
	}
	w := call("POST", "/portal/api/session", "", `{"username":"tester","password":"pw"}`)
	var login struct {
		Token string `json:"token"`
	}
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &login) != nil || login.Token == "" {
		t.Fatalf("登录失败: %d %s", w.Code, w.Body.String())
	}
	w = call("POST", "/portal/api/exchange", login.Token, `{"units":1,"requestID":"ex-0001"}`)
	if w.Code != 200 {
		t.Fatalf("兑换失败: %d %s", w.Code, w.Body.String())
	}
	p, _ := db.GetProfile(context.Background(), 42)
	if p.Gold != 100 || p.Silver != 43000000 {
		t.Fatalf("兑换后 gold=%d silver=%d 期望100/43000000", p.Gold, p.Silver)
	}
}
