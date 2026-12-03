package admin

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"rf4server/internal/config"
	"rf4server/internal/logging"
	"rf4server/internal/store"
)

var adminTestClient = &http.Client{Timeout: 5 * time.Second}

func adminCall(t *testing.T, base, method, path, token, body string) (int, string) {
	t.Helper()
	var rd io.Reader
	if body != "" {
		rd = bytes.NewReader([]byte(body))
	}
	req, err := http.NewRequest(method, base+path, rd)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := adminTestClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	out, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(out)
}

func adminLoginToken(t *testing.T, base, username, password string) string {
	t.Helper()
	code, body := adminCall(t, base, "POST", "/api/login", "", `{"username":"`+username+`","password":"`+password+`"}`)
	if code != 200 {
		t.Fatalf("登录 %s 失败: %d %s", username, code, body)
	}
	var out struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal([]byte(body), &out); err != nil || out.Token == "" {
		t.Fatalf("登录响应无 token: %v %s", err, body)
	}
	return out.Token
}

// TestPlayerDeleteRequiresLoginAndEnqueues 锁定删除接口的鉴权与指令入队：
// 未登录请求 401 且不写队列；登录后的管理会话返回 200 并投递 delete_profile。
func TestPlayerDeleteRequiresLoginAndEnqueues(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	if err := db.EnsureAdmin(ctx, "admin", "admin123"); err != nil {
		t.Fatal(err)
	}
	const uid = int64(1000001)
	if _, err := db.EnsureProfile(ctx, uid); err != nil {
		t.Fatal(err)
	}

	cfg := config.Admin{HTTPAddr: "127.0.0.1:0", JWTSecret: "test"}
	srv := NewServer(cfg, db, logging.Discard(), WebFS())
	srv.deleteWait = 0 // 本测试只验证接口与入队，不依赖 gameserver 消费
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	base := ts.URL

	code, body := adminCall(t, base, "POST", "/api/players/delete", "", `{"uid":1000001}`)
	if code != http.StatusUnauthorized {
		t.Fatalf("未登录删除应 401: %d %s", code, body)
	}
	if n := adminQueueCount(t, db); n != 0 {
		t.Fatalf("未登录删除不应入队，队列 %d 条", n)
	}
	if _, err := db.GetProfile(ctx, uid); err != nil {
		t.Fatalf("未登录删除不应影响档案: %v", err)
	}

	adminToken := adminLoginToken(t, base, "admin", "admin123")
	code, body = adminCall(t, base, "GET", "/api/players/detail?uid=1000001", adminToken, "")
	if code != 200 || !strings.Contains(body, `"name":"player"`) {
		t.Fatalf("读取玩家详情失败: %d %s", code, body)
	}
	code, body = adminCall(t, base, "POST", "/api/players/delete", adminToken, `{"uid":1000001}`)
	if code != http.StatusGatewayTimeout {
		t.Fatalf("无 gameserver 消费时删除应 504: %d %s", code, body)
	}
	if !strings.Contains(body, "尚未确认") {
		t.Fatalf("504 文案应提示尚未确认: %s", body)
	}
	raw, ok, err := db.QueuePop(ctx)
	if err != nil || !ok {
		t.Fatalf("删除指令未入队: ok=%v err=%v", ok, err)
	}
	if !strings.Contains(raw, `"op":"delete_profile"`) || !strings.Contains(raw, `"uid":1000001`) {
		t.Fatalf("队列指令不符: %s", raw)
	}
	// 模拟 gameserver 消费后的结果，确认 store 删除与接口预期一致。
	if _, err := db.DeletePlayerProfile(ctx, uid); err != nil {
		t.Fatal(err)
	}
	if _, err := db.GetProfile(ctx, uid); err == nil {
		t.Fatal("档案应已删除")
	}
}

// TestPlayerDeleteWritesCompletionAudit 覆盖等待确认路径：模拟 gameserver 消费
// delete_profile 并删除档案后，接口返回 200，并同时留下「受理」与「完成」两条审计。
func TestPlayerDeleteWritesCompletionAudit(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	if err := db.EnsureAdmin(ctx, "admin", "admin123"); err != nil {
		t.Fatal(err)
	}
	const uid = int64(1000002)
	if _, err := db.EnsureProfile(ctx, uid); err != nil {
		t.Fatal(err)
	}

	cfg := config.Admin{HTTPAddr: "127.0.0.1:0", JWTSecret: "test"}
	srv := NewServer(cfg, db, logging.Discard(), WebFS())
	srv.deleteWait = 2 * time.Second
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)

	// 模拟 gameserver 的队列消费：弹出 delete_profile 后删除档案。
	consumed := make(chan struct{})
	simErr := make(chan error, 1)
	stop := make(chan struct{})
	t.Cleanup(func() { close(stop) })
	go func() {
		defer close(consumed)
		for {
			select {
			case <-stop:
				return
			default:
			}
			raw, ok, err := db.QueuePop(ctx)
			if err == nil && ok && strings.Contains(raw, `"op":"delete_profile"`) {
				_, derr := db.DeletePlayerProfile(ctx, uid)
				simErr <- derr
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
	}()

	adminToken := adminLoginToken(t, ts.URL, "admin", "admin123")
	code, body := adminCall(t, ts.URL, "POST", "/api/players/delete", adminToken, `{"uid":1000002}`)
	if code != 200 {
		t.Fatalf("确认删除后应 200: %d %s", code, body)
	}
	select {
	case <-consumed:
	case <-time.After(3 * time.Second):
		t.Fatal("模拟 gameserver 未消费到 delete_profile")
	}
	if err := <-simErr; err != nil {
		t.Fatalf("模拟删除失败: %v", err)
	}

	for _, action := range []string{"delete_player", "delete_player_done"} {
		var n int64
		if err := db.SQL.QueryRow(`SELECT COUNT(*) FROM audit_log WHERE action=? AND target=?`, action, "1000002").Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n != 1 {
			t.Fatalf("审计 %s 应有 1 条，实得 %d", action, n)
		}
	}
}

func adminQueueCount(t *testing.T, db *store.DB) int64 {
	t.Helper()
	var n int64
	if err := db.SQL.QueryRow(`SELECT COUNT(*) FROM admin_queue`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// TestPlayerDeleteRejectsBadArgsAndMissingProfile 覆盖 400 与 404：
// 参数非法或档案不存在都不能入队。
func TestPlayerDeleteRejectsBadArgsAndMissingProfile(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	if err := db.EnsureAdmin(ctx, "admin", "admin123"); err != nil {
		t.Fatal(err)
	}
	cfg := config.Admin{HTTPAddr: "127.0.0.1:0", JWTSecret: "test"}
	srv := NewServer(cfg, db, logging.Discard(), WebFS())
	srv.deleteWait = time.Second
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	token := adminLoginToken(t, ts.URL, "admin", "admin123")

	for _, tc := range []struct {
		name string
		body string
		want int
	}{
		{"uid 为 0", `{"uid":0}`, http.StatusBadRequest},
		{"JSON 非法", `{`, http.StatusBadRequest},
		{"档案不存在", `{"uid":999999}`, http.StatusNotFound},
	} {
		code, body := adminCall(t, ts.URL, "POST", "/api/players/delete", token, tc.body)
		if code != tc.want {
			t.Fatalf("%s 应返回 %d: %d %s", tc.name, tc.want, code, body)
		}
	}
	if n := adminQueueCount(t, db); n != 0 {
		t.Fatalf("失败请求不应入队，队列 %d 条", n)
	}
}

// TestPlayerDeleteReloginIsConfirmed 覆盖「删除后玩家立刻重登建号」：
// 原档案已删、当前 profile 是重登新建的，不能误报 504。
func TestPlayerDeleteReloginIsConfirmed(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	if err := db.EnsureAdmin(ctx, "admin", "admin123"); err != nil {
		t.Fatal(err)
	}
	const uid = int64(1000004)
	if _, err := db.EnsureProfile(ctx, uid); err != nil {
		t.Fatal(err)
	}
	cfg := config.Admin{HTTPAddr: "127.0.0.1:0", JWTSecret: "test"}
	srv := NewServer(cfg, db, logging.Discard(), WebFS())
	srv.deleteWait = 3 * time.Second
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)

	consumed := make(chan error, 1)
	stop := make(chan struct{})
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
				if _, derr := db.DeletePlayerProfile(ctx, uid); derr != nil {
					consumed <- derr
					return
				}
				if _, derr := db.EnsureLoginProfile(ctx, uid); derr != nil {
					consumed <- derr
					return
				}
				// 登录建号与受理可能落在同一秒，显式错开 created_ts，避免依赖时钟粒度。
				if _, derr := db.SQL.ExecContext(ctx,
					`UPDATE profile SET created_ts=created_ts+1 WHERE uid=?`, uid); derr != nil {
					consumed <- derr
					return
				}
				consumed <- nil
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
	}()

	token := adminLoginToken(t, ts.URL, "admin", "admin123")
	code, body := adminCall(t, ts.URL, "POST", "/api/players/delete", token, `{"uid":1000004}`)
	if code != 200 {
		t.Fatalf("重登建号后删除应确认成功: %d %s", code, body)
	}
	if err := <-consumed; err != nil {
		t.Fatalf("模拟删除/重登失败: %v", err)
	}
}

// TestPlayerDeletePollingDBErrorReturns500 覆盖等待确认期间存储故障：
// 必须报 500，不能把数据库错误报成 504 网关超时。
func TestPlayerDeletePollingDBErrorReturns500(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	if err := db.EnsureAdmin(ctx, "admin", "admin123"); err != nil {
		t.Fatal(err)
	}
	const uid = int64(1000005)
	if _, err := db.EnsureProfile(ctx, uid); err != nil {
		t.Fatal(err)
	}
	cfg := config.Admin{HTTPAddr: "127.0.0.1:0", JWTSecret: "test"}
	srv := NewServer(cfg, db, logging.Discard(), WebFS())
	srv.deleteWait = 3 * time.Second
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)

	// 指令入队后把 profile 表改名，让轮询读取失败。
	done := make(chan struct{})
	stop := make(chan struct{})
	t.Cleanup(func() { close(stop) })
	go func() {
		defer close(done)
		for {
			select {
			case <-stop:
				return
			default:
			}
			raw, ok, err := db.QueuePop(ctx)
			if err == nil && ok && strings.Contains(raw, `"op":"delete_profile"`) {
				_, _ = db.SQL.ExecContext(ctx, `ALTER TABLE profile RENAME TO profile_unavailable`)
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
	}()

	token := adminLoginToken(t, ts.URL, "admin", "admin123")
	code, body := adminCall(t, ts.URL, "POST", "/api/players/delete", token, `{"uid":1000005}`)
	<-done
	if code != http.StatusInternalServerError {
		t.Fatalf("轮询期存储故障应 500: %d %s", code, body)
	}
}
