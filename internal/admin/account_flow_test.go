package admin

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"rf4server/internal/config"
	"rf4server/internal/logging"
	"rf4server/internal/portal"
	"rf4server/internal/store"
)

// accountFlowCall 对任意 httptest 服务发一个 JSON 请求。
func accountFlowCall(t *testing.T, base, method, path, token, body string) (int, string) {
	t.Helper()
	var rd io.Reader
	if body != "" {
		rd = bytes.NewReader([]byte(body))
	}
	req, err := http.NewRequest(method, base+path, rd)
	if err != nil {
		t.Fatal(err)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	client := &http.Client{}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	out, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(out)
}

// startAdminFlowServer 起一个共享 db 的后台 HTTP 服务。
func startAdminFlowServer(t *testing.T, db *store.DB) *httptest.Server {
	t.Helper()
	if err := db.EnsureAdmin(context.Background(), "admin", "admin123"); err != nil {
		t.Fatal(err)
	}
	cfg := config.Admin{HTTPAddr: "127.0.0.1:0", JWTSecret: "flow-test-secret", Username: "admin", Password: "admin123"}
	srv := NewServer(cfg, db, logging.Discard(), WebFS())
	srv.deleteWait = 0
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	return ts
}

// TestPortalRegisterVisibleInAdmin 个人中心注册后，后台「用户管理」应能列出同一账号。
func TestPortalRegisterVisibleInAdmin(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()

	portalTS := httptest.NewServer(portal.New(db))
	t.Cleanup(portalTS.Close)

	// 个人中心自助注册：只要求非空密码。
	code, body := accountFlowCall(t, portalTS.URL, "POST", "/portal/api/register", "",
		`{"username":"self_reg_user","password":"1"}`)
	if code != 200 {
		t.Fatalf("个人中心注册应 200: %d %s", code, body)
	}
	var reg struct {
		UserID   int64  `json:"userId"`
		Username string `json:"username"`
	}
	if err := json.Unmarshal([]byte(body), &reg); err != nil || reg.UserID <= 0 {
		t.Fatalf("注册响应无 userId: %v %s", err, body)
	}
	// 底层必须落到 gw_account。
	acc, found, err := db.LookupAccountByUsername(ctx, "self_reg_user")
	if err != nil || !found || acc.Userid != reg.UserID {
		t.Fatalf("账号未落 gw_account: found=%v err=%v acc=%+v uid=%d", found, err, acc, reg.UserID)
	}

	adminTS := startAdminFlowServer(t, db)
	token := adminToken(t, func(method, path, token, body string) (int, string) {
		return accountFlowCall(t, adminTS.URL, method, path, token, body)
	})
	code, body = accountFlowCall(t, adminTS.URL, "GET", "/api/accounts", token, "")
	if code != 200 {
		t.Fatalf("后台账号列表应 200: %d %s", code, body)
	}
	var list []struct {
		Userid   int64  `json:"userid"`
		Username string `json:"username"`
	}
	if err := json.Unmarshal([]byte(body), &list); err != nil {
		t.Fatalf("账号列表解析失败: %v %s", err, body)
	}
	hit := false
	for _, a := range list {
		if a.Username == "self_reg_user" && a.Userid == reg.UserID {
			hit = true
		}
	}
	if !hit {
		t.Fatalf("个人中心注册的账号未出现在用户管理: %s", body)
	}
}

// TestAdminCreatedAccountPasswordChangeInPortal 后台「用户管理」新增账号后，
// 该账号应能在个人中心登录并修改密码，旧密码随即失效。
func TestAdminCreatedAccountPasswordChangeInPortal(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	adminTS := startAdminFlowServer(t, db)
	callAdmin := func(method, path, token, body string) (int, string) {
		return accountFlowCall(t, adminTS.URL, method, path, token, body)
	}
	token := adminToken(t, callAdmin)

	code, body := callAdmin("POST", "/api/accounts", token,
		`{"username":"admin_made_user","password":"oldPass"}`)
	if code != 200 {
		t.Fatalf("后台建号应 200: %d %s", code, body)
	}
	var created struct {
		Userid int64 `json:"userid"`
	}
	if err := json.Unmarshal([]byte(body), &created); err != nil || created.Userid <= 0 {
		t.Fatalf("建号响应无 userid: %v %s", err, body)
	}

	portalTS := httptest.NewServer(portal.New(db))
	t.Cleanup(portalTS.Close)
	callPortal := func(method, path, token, body string) (int, string) {
		return accountFlowCall(t, portalTS.URL, method, path, token, body)
	}

	// 用后台设置的初始密码登录个人中心。
	code, body = callPortal("POST", "/portal/api/session", "",
		`{"username":"admin_made_user","password":"oldPass"}`)
	if code != 200 {
		t.Fatalf("新账号应能在个人中心登录: %d %s", code, body)
	}
	var session struct {
		Token  string `json:"token"`
		UserID int64  `json:"userId"`
	}
	if err := json.Unmarshal([]byte(body), &session); err != nil || session.Token == "" || session.UserID != created.Userid {
		t.Fatalf("登录响应异常: %v %s", err, body)
	}

	// 个人中心改密：非空即可，不强制 8 位。
	code, body = callPortal("POST", "/portal/api/password", session.Token,
		`{"oldPassword":"oldPass","newPassword":"9"}`)
	if code != 200 {
		t.Fatalf("个人中心改密应 200: %d %s", code, body)
	}
	// 新密码可登录。
	if code, body = callPortal("POST", "/portal/api/session", "",
		`{"username":"admin_made_user","password":"9"}`); code != 200 {
		t.Fatalf("新密码应能登录: %d %s", code, body)
	}
	// 旧密码失效。
	if code, body = callPortal("POST", "/portal/api/session", "",
		`{"username":"admin_made_user","password":"oldPass"}`); code != 401 {
		t.Fatalf("旧密码应失效(401): %d %s", code, body)
	}
	// 底层哈希确已变更。
	acc, found, err := db.LookupAccountByUsername(ctx, "admin_made_user")
	if err != nil || !found || acc.PasswordSHA1 == store.PasswordSHA1("oldPass") {
		t.Fatalf("gw_account 密码未更新: found=%v err=%v acc=%+v", found, err, acc)
	}
}

// TestPlayerDeleteRemovesLinkedAccount 后台「玩家」页删除玩家档案后，
// 「用户管理」不应再保留同一 UID 的登录账号。
func TestPlayerDeleteRemovesLinkedAccount(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	adminTS := startAdminFlowServer(t, db)
	callAdmin := func(method, path, token, body string) (int, string) {
		return accountFlowCall(t, adminTS.URL, method, path, token, body)
	}
	token := adminToken(t, callAdmin)

	code, body := callAdmin("POST", "/api/accounts", token,
		`{"username":"to_be_deleted","password":"pass1"}`)
	if code != 200 {
		t.Fatalf("后台建号应 200: %d %s", code, body)
	}
	var created struct {
		Userid int64 `json:"userid"`
	}
	if err := json.Unmarshal([]byte(body), &created); err != nil || created.Userid <= 0 {
		t.Fatalf("建号响应无 userid: %v %s", err, body)
	}
	if _, found, _ := db.LookupAccountByUserid(ctx, created.Userid); !found {
		t.Fatal("删除前账号应存在")
	}

	// 玩家页删除（deleteWait=0，没有 gameserver 消费会返回 504，但账号必须已联动删除）。
	code, body = callAdmin("POST", "/api/players/delete", token,
		`{"uid":`+strconv.FormatInt(created.Userid, 10)+`}`)
	if code != http.StatusGatewayTimeout {
		t.Fatalf("删除玩家应返回 504（等待 gameserver 确认）: %d %s", code, body)
	}
	if _, found, err := db.LookupAccountByUserid(ctx, created.Userid); err != nil || found {
		t.Fatalf("玩家删除后账号应同步删除: found=%v err=%v", found, err)
	}
	code, body = callAdmin("GET", "/api/accounts", token, "")
	if code != 200 || strings.Contains(body, "to_be_deleted") {
		t.Fatalf("用户管理不应再显示已删玩家账号: %d %s", code, body)
	}
}
