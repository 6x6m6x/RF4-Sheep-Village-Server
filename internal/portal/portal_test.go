package portal

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"rf4server/internal/store"
)

// 账号体系：会话按账号识别（不再绑 IP）；验证登录、购买幂等、登出、静态资源。
func TestPortalIdentityPurchaseReplayAndLogout(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "portal.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.Migrate(); err != nil {
		t.Fatal(err)
	}
	if err := db.AccountCreate(context.Background(), "user42", store.PasswordSHA1("pw"), 42); err != nil {
		t.Fatal(err)
	}
	if err := db.AccountCreate(context.Background(), "user43", store.PasswordSHA1("pw"), 43); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.Exec(`UPDATE profile SET gold=10000 WHERE uid=42`); err != nil {
		t.Fatal(err)
	}
	s := New(db)
	call := func(method, path, token, body, origin string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "https://game.test"+path, strings.NewReader(body))
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		return w
	}
	if w := call("GET", "/portal/api/profile", "", "", ""); w.Code != 401 {
		t.Fatal(w.Code)
	}
	if w := call("POST", "/portal/api/session", "", `{"username":"user42","password":"pw"}`, "https://other.test"); w.Code != 403 {
		t.Fatal(w.Code)
	}
	w := call("POST", "/portal/api/session", "", `{"username":"user42","password":"pw"}`, "")
	var result struct {
		Token string `json:"token"`
	}
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &result) != nil || result.Token == "" {
		t.Fatal(w.Body.String())
	}
	token := result.Token
	// 账号会话不绑设备：任意来源 IP 都可用同一 token。
	if w := call("GET", "/portal/api/profile", token, "", ""); w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	if w := call("POST", "/portal/api/membership/purchase", token, `{"uid":43,"planID":"premium_1d","requestID":"purchase-0001"}`, ""); w.Code != 400 {
		t.Fatal("accepted caller-selected uid")
	}
	for range 2 {
		if w := call("POST", "/portal/api/membership/purchase", token, `{"planID":"premium_1d","requestID":"purchase-0001"}`, ""); w.Code != 200 {
			t.Fatal(w.Body.String())
		}
	}
	p, err := db.GetProfile(context.Background(), 42)
	other, _ := db.GetProfile(context.Background(), 43)
	if err != nil || p.MembershipExp <= time.Now().Unix() || other.Gold != 0 {
		t.Fatalf("purchase identity/replay failed: %+v %+v %v", p, other, err)
	}
	if w := call("DELETE", "/portal/api/session", token, "", ""); w.Code != 200 {
		t.Fatal(w.Code)
	}
	if w := call("GET", "/portal/api/profile", token, "", ""); w.Code != 401 {
		t.Fatal("logout did not revoke session")
	}
	for _, path := range []string{"/portal/", "/portal/local.js", "/portal/local.css"} {
		if w := call("GET", path, "", "", ""); w.Code != 200 {
			t.Fatalf("missing asset %s: %d", path, w.Code)
		}
	}
	if w := call("GET", "/portal/api/debug", "", "", ""); w.Code != 404 {
		t.Fatal("excluded debug endpoint exposed")
	}
}
