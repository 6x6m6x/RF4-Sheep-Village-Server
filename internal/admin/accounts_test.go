package admin

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"rf4server/internal/config"
	"rf4server/internal/logging"
	"rf4server/internal/store"
)

// startAccountTestServer 起一个真实的 admin HTTP 服务，返回 call 帮助函数。
func startAccountTestServer(t *testing.T) (*store.DB, func(method, path, token, body string) (int, string)) {
	t.Helper()
	db := testDB(t)
	if err := db.EnsureAdmin(context.Background(), "admin", "admin123"); err != nil {
		t.Fatal(err)
	}
	cfg := config.Admin{HTTPAddr: "127.0.0.1:0", JWTSecret: "test-secret-for-accounts", Username: "admin", Password: "admin123"}
	srv := NewServer(cfg, db, logging.Discard(), WebFS())
	if _, err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv.Shutdown(context.Background()) })
	base := "http://" + srv.Addr()
	client := &http.Client{Timeout: 5 * time.Second}
	call := func(method, path, token, body string) (int, string) {
		req, err := http.NewRequest(method, base+path, bytes.NewReader([]byte(body)))
		if err != nil {
			t.Fatal(err)
		}
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var buf bytes.Buffer
		_, _ = buf.ReadFrom(resp.Body)
		return resp.StatusCode, buf.String()
	}
	return db, call
}

// adminToken 登录后台并返回 JWT。
func adminToken(t *testing.T, call func(method, path, token, body string) (int, string)) string {
	t.Helper()
	code, body := call("POST", "/api/login", "", `{"username":"admin","password":"admin123"}`)
	if code != 200 {
		t.Fatalf("管理员登录应 200: %d %s", code, body)
	}
	var lr struct {
		Token string `json:"token"`
	}
	_ = json.Unmarshal([]byte(body), &lr)
	if lr.Token == "" {
		t.Fatal("登录未返回 token")
	}
	return lr.Token
}

// TestAdminCreatesPlayerAccount 断言管理员能在后台建号，且玩家账号可登录游戏
// （账号命中 gw_account、绑定固定 UID），但**不能**登录管理后台。
//
// 这是本次产品的核心边界：后台账号与个人中心自助注册共用 gw_account；
// 玩家账号是「登录身份」，与后台 admin_user 完全隔离。
func TestAdminCreatesPlayerAccount(t *testing.T) {
	db, call := startAccountTestServer(t)
	token := adminToken(t, call)

	// 未登录不能建号。
	if code, _ := call("POST", "/api/accounts", "", `{"username":"angler","password":"secret123"}`); code != 401 {
		t.Fatalf("未登录建号应 401，实得 %d", code)
	}

	// 建号。
	code, body := call("POST", "/api/accounts", token, `{"username":"angler","password":"secret123","note":"首位玩家"}`)
	if code != 200 {
		t.Fatalf("建号应 200: %d %s", code, body)
	}
	var created map[string]any
	_ = json.Unmarshal([]byte(body), &created)
	uid, _ := created["userid"].(float64)
	if uid <= 0 {
		t.Fatalf("建号未返回 userid: %s", body)
	}
	// 首个账号 UID 必须是 userid_start+AccountUIDOffset。
	if int64(uid) != defaultUseridStart+store.AccountUIDOffset {
		t.Fatalf("首个账号 UID 应为 %d，实得 %d", defaultUseridStart+store.AccountUIDOffset, int64(uid))
	}
	if created["status"] != store.AccountStatusActive {
		t.Fatalf("新账号状态应为 active: %s", body)
	}
	// 响应里绝不能出现密码哈希。
	if strings.Contains(body, "password") {
		t.Fatalf("账号响应不应包含密码字段: %s", body)
	}

	// 账号已落库，且能按用户名（大小写不敏感）查到。
	acc, found, err := db.LookupAccountByUsername(context.Background(), "ANGLER")
	if err != nil || !found {
		t.Fatalf("账号应已入库: found=%v err=%v", found, err)
	}
	if acc.Userid != int64(uid) {
		t.Fatalf("入库 UID 不一致: %d vs %d", acc.Userid, int64(uid))
	}

	// 建号后角色档案必须已补建，且默认档案名与用户名一致。
	if created["profile_name"] != "angler" {
		t.Fatalf("建号默认档案名应为 angler，实得 %v", created["profile_name"])
	}
	if p, err := db.GetProfile(context.Background(), acc.Userid); err != nil {
		t.Fatalf("建号后应已补建角色档案: %v", err)
	} else if p.Name != "angler" {
		t.Fatalf("建号默认档案名应为 angler，实得 %q", p.Name)
	}

	// 重名（大小写不敏感）应 409。
	if code, _ := call("POST", "/api/accounts", token, `{"username":"Angler","password":"secret123"}`); code != 409 {
		t.Fatalf("重名建号应 409，实得 %d", code)
	}

	// 昵称即登录名：符号/中文合法，只挡控制字符；本地定制允许任意非空密码。
	if code, _ := call("POST", "/api/accounts", token, `{"username":"a\u0001b","password":"secret123"}`); code != 400 {
		t.Fatalf("含控制字符的用户名应 400，实得 %d", code)
	}
	if code, _ := call("POST", "/api/accounts", token, `{"username":"喜羊羊★","password":"secret123"}`); code != 200 {
		t.Fatalf("中文/符号昵称应允许建号，实得 %d", code)
	}
	if code, _ := call("POST", "/api/accounts", token, `{"username":"angler2","password":"123"}`); code != 200 {
		t.Fatalf("非空短密码应允许建号，实得 %d", code)
	}

	// 列表可见。
	code, body = call("GET", "/api/accounts", token, "")
	if code != 200 || !strings.Contains(body, `"angler"`) {
		t.Fatalf("列表应含新账号: %d %s", code, body)
	}

	// 改密。
	code, body = call("POST", "/api/accounts/update", token,
		`{"userid":`+itoa(int64(uid))+`,"password":"newsecret456"}`)
	if code != 200 {
		t.Fatalf("改密应 200: %d %s", code, body)
	}
	acc, _, _ = db.LookupAccountByUsername(context.Background(), "angler")
	if acc.PasswordSHA1 == "" {
		t.Fatal("改密后密码哈希不应为空")
	}

	// 停用后账号状态变 disabled。
	code, body = call("POST", "/api/accounts/update", token,
		`{"userid":`+itoa(int64(uid))+`,"status":"disabled"}`)
	if code != 200 {
		t.Fatalf("停用应 200: %d %s", code, body)
	}
	acc, _, _ = db.LookupAccountByUsername(context.Background(), "angler")
	if acc.Status != store.AccountStatusDisabled {
		t.Fatalf("停用后状态应为 disabled: %q", acc.Status)
	}

	// 账号日志里应有 create / password_reset / update 记录。
	logs, err := db.ListAccountLogs(context.Background(), int64(uid), 50)
	if err != nil {
		t.Fatalf("读账号日志失败: %v", err)
	}
	actions := map[string]bool{}
	for _, l := range logs {
		actions[l.Action] = true
	}
	for _, want := range []string{"create", "password_reset", "update"} {
		if !actions[want] {
			t.Fatalf("账号日志缺少 %q: %+v", want, logs)
		}
	}
}

// TestPlayerAccountCannotLoginAdmin 断言玩家账号（gw_account）无法登录管理后台。
//
// 后台鉴权只认 admin_user 表 + bcrypt；玩家账号根本不在那张表里，
// 所以即使密码完全正确，/api/login 也必须 401。
func TestPlayerAccountCannotLoginAdmin(t *testing.T) {
	db, call := startAccountTestServer(t)
	token := adminToken(t, call)

	code, body := call("POST", "/api/accounts", token, `{"username":"angler","password":"secret123"}`)
	if code != 200 {
		t.Fatalf("建号失败: %d %s", code, body)
	}

	// 同名同密码登录后台必须失败。
	code, body = call("POST", "/api/login", "", `{"username":"angler","password":"secret123"}`)
	if code != 401 {
		t.Fatalf("玩家账号登录后台必须 401，实得 %d %s", code, body)
	}

	// 玩家账号不在 admin_user 表里。
	var n int
	if err := db.SQL.QueryRow(`SELECT COUNT(*) FROM admin_user WHERE username='angler'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("玩家账号不应出现在 admin_user 表，实得 %d 行", n)
	}

	// 管理员仍能正常登录（确认不是把所有登录都拦掉了）。
	if code, _ := call("POST", "/api/login", "", `{"username":"admin","password":"admin123"}`); code != 200 {
		t.Fatalf("管理员登录应仍为 200，实得 %d", code)
	}
}

// TestAdminDeletesPlayerAccountClearsProfile 断言删除玩家账号会连带清空对应玩家档案与物品（gameserver 离线分支）。
func TestAdminDeletesPlayerAccountClearsProfile(t *testing.T) {
	db, call := startAccountTestServer(t)
	token := adminToken(t, call)

	code, body := call("POST", "/api/accounts", token, `{"username":"angler","password":"secret123"}`)
	if code != 200 {
		t.Fatalf("建号失败: %d %s", code, body)
	}
	var created map[string]any
	_ = json.Unmarshal([]byte(body), &created)
	uid := int64(created["userid"].(float64))

	if _, err := db.SQL.Exec(`INSERT INTO item(guid, uid, item_id, container, qty, fields_json) VALUES(?,?,?,?,?,?)`,
		"acc-del-item-1", uid, "worm_01", "backpack", 2, "[]"); err != nil {
		t.Fatalf("写入测试物品失败: %v", err)
	}

	if code, body := call("POST", "/api/accounts/delete", token, `{"userid":`+itoa(uid)+`}`); code != 200 {
		t.Fatalf("删除账号应 200: %d %s", code, body)
	}
	if _, found, _ := db.LookupAccountByUserid(context.Background(), uid); found {
		t.Fatal("账号应已删除")
	}
	if _, err := db.GetProfile(context.Background(), uid); err == nil {
		t.Fatal("关联角色档案应已被删除")
	}
	var items int
	if err := db.SQL.QueryRow(`SELECT COUNT(*) FROM item WHERE uid=?`, uid).Scan(&items); err != nil {
		t.Fatal(err)
	}
	if items != 0 {
		t.Fatalf("关联物品应已清空，实得 %d", items)
	}
	// 再删一次应 404。
	if code, _ := call("POST", "/api/accounts/delete", token, `{"userid":`+itoa(uid)+`}`); code != 404 {
		t.Fatalf("删除不存在账号应 404，实得 %d", code)
	}
}

// TestAdminDeletesPlayerAccountViaGameserverQueue 断言 gameserver 在线时，
// 删除玩家账号会投递 delete_profile 指令并等待确认，账号与档案一并清空。
func TestAdminDeletesPlayerAccountViaGameserverQueue(t *testing.T) {
	db, call := startAccountTestServer(t)
	token := adminToken(t, call)
	ctx := context.Background()

	code, body := call("POST", "/api/accounts", token, `{"username":"angler_gs","password":"secret123"}`)
	if code != 200 {
		t.Fatalf("建号失败: %d %s", code, body)
	}
	var created map[string]any
	_ = json.Unmarshal([]byte(body), &created)
	uid := int64(created["userid"].(float64))

	snap, _ := json.Marshal(onlineUIDsSnapshot{UpdatedAt: time.Now().Unix(), UIDs: []int64{uid}})
	if err := db.KVSet(ctx, "stats:online_uids", string(snap)); err != nil {
		t.Fatal(err)
	}

	stop := make(chan struct{})
	done := make(chan error, 1)
	t.Cleanup(func() { close(stop) })
	go func() {
		for {
			select {
			case <-stop:
				return
			default:
			}
			raw, ok, err := db.QueuePop(ctx)
			if err == nil && ok && strings.Contains(raw, `"op":"delete_profile"`) {
				_, derr := db.DeletePlayerProfile(ctx, uid)
				done <- derr
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
	}()

	code, body = call("POST", "/api/accounts/delete", token, `{"userid":`+itoa(uid)+`}`)
	if code != 200 {
		t.Fatalf("在线分支删除账号应 200: %d %s", code, body)
	}
	if err := <-done; err != nil {
		t.Fatalf("模拟 gameserver 删除档案失败: %v", err)
	}
	if _, found, _ := db.LookupAccountByUserid(ctx, uid); found {
		t.Fatal("账号应已删除")
	}
	if _, err := db.GetProfile(ctx, uid); err == nil {
		t.Fatal("档案应已删除")
	}
}

// TestAdminAccountProfileIntegration 覆盖「123 建号自动建 123 存档 → 仅删存档保留账号且重登新建 123 存档 → 删账号连带删存档」。
func TestAdminAccountProfileIntegration(t *testing.T) {
	db, call := startAccountTestServer(t)
	token := adminToken(t, call)
	ctx := context.Background()

	// 1. 管理员添加账号为 123 的玩家（不填昵称）→ 自动创建名称为 123 的玩家存档。
	code, body := call("POST", "/api/accounts", token, `{"username":"123","password":"secret123","note":"VIP"}`)
	if code != 200 {
		t.Fatalf("建号失败: %d %s", code, body)
	}
	var created map[string]any
	_ = json.Unmarshal([]byte(body), &created)
	uid := int64(created["userid"].(float64))
	if created["has_profile"] != true || created["profile_name"] != "123" {
		t.Fatalf("创建返回应包含同名关联档案 123: %s", body)
	}

	// 玩家列表应带出关联账号字段并支持按账号名搜索。
	code, body = call("GET", "/api/players?q=123", token, "")
	if code != 200 || !strings.Contains(body, `"account_username":"123"`) || !strings.Contains(body, `"name":"123"`) {
		t.Fatalf("玩家列表应返回并可按账号名检索: %d %s", code, body)
	}

	// 玩家详情应包含 linked account。
	code, body = call("GET", "/api/players/detail?uid="+itoa(uid), token, "")
	var detail struct {
		Account struct {
			Userid   int64  `json:"userid"`
			Username string `json:"username"`
		} `json:"account"`
	}
	_ = json.Unmarshal([]byte(body), &detail)
	if code != 200 || detail.Account.Userid != uid || detail.Account.Username != "123" {
		t.Fatalf("玩家详情应返回关联账号信息: %d %s", code, body)
	}

	// 2. 管理员直接删除 123 的存档：不能删除 123 的账号，列表显示 has_profile=false。
	if _, err := db.DeletePlayerProfile(ctx, uid); err != nil {
		t.Fatalf("仅删除档案失败: %v", err)
	}
	code, body = call("GET", "/api/accounts", token, "")
	if code != 200 || !strings.Contains(body, `"username":"123"`) || !strings.Contains(body, `"has_profile":false`) {
		t.Fatalf("删档后账号应保留且 has_profile=false: %d %s", code, body)
	}
	// 玩家 123 重新进入游戏后创建新的同名存档 123。
	fresh, err := db.EnsureLoginProfile(ctx, uid)
	if err != nil {
		t.Fatalf("删档后重登建新档失败: %v", err)
	}
	if fresh.Name != "123" {
		t.Fatalf("重登新建存档名应为 123，实得 %q", fresh.Name)
	}

	// 3. 管理员删除玩家 123 的账号：对应的 123 存档也一并删除。
	if code, body := call("POST", "/api/accounts/delete", token, `{"userid":`+itoa(uid)+`}`); code != 200 {
		t.Fatalf("删除账号 123 失败: %d %s", code, body)
	}
	if _, found, _ := db.LookupAccountByUserid(ctx, uid); found {
		t.Fatal("账号 123 应已删除")
	}
	if _, err := db.GetProfile(ctx, uid); err == nil {
		t.Fatal("账号 123 对应的存档应一并删除")
	}
}

// itoa 是 int64 → 十进制字符串的小工具（避免测试里散落 strconv）。
func itoa(v int64) string {
	if v == 0 {
		return "0"
	}
	neg := v < 0
	if neg {
		v = -v
	}
	var buf [20]byte
	i := len(buf)
	for v > 0 {
		i--
		buf[i] = byte('0' + v%10)
		v /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}
