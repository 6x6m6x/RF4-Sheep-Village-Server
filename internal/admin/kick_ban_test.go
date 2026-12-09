package admin

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"
)

// TestHandleKickAndBanRevokeTokensAndQueueReason 验证管理后台踢人/封号接口：
// 1) 踢人：吊销目标玩家的 gw_token 与 gw_handoff（不影响其他玩家），入队 reason=admin_kick；
// 2) 封禁：同事务写 profile.banned=1、吊销 gw_token 与 gw_handoff，入队 reason=banned；
// 3) 解封：写 profile.banned=0，不入队 kick；
// 4) 审计失败时整笔回滚，不留半提交状态。
func TestHandleKickAndBanRevokeTokensAndQueueReason(t *testing.T) {
	db := testDB(t)
	uid := seedAdmin(t, db)
	const otherUID int64 = 1000002
	ctx := context.Background()
	if _, err := db.EnsureProfile(ctx, otherUID); err != nil {
		t.Fatal(err)
	}

	seedSessions := func() {
		exp := float64(time.Now().Add(time.Hour).Unix())
		now := float64(time.Now().Unix())
		stmts := []struct {
			q    string
			args []any
		}{
			{`INSERT OR REPLACE INTO gw_token(token,info_json,expires) VALUES(?,?,?)`,
				[]any{"tok-target-main", `{"userid":1000001,"issued_at":1,"region":"CN"}`, exp}},
			{`INSERT OR REPLACE INTO gw_token(token,info_json,expires) VALUES(?,?,?)`,
				[]any{"tok-other-main", `{"userid":1000002,"issued_at":1,"region":"CN"}`, exp}},
			{`INSERT OR REPLACE INTO gw_handoff(token,state_json,saved_at) VALUES(?,?,?)`,
				[]any{"tok-target-main", `{"userid":1000001,"next_wire_id":5}`, now}},
			{`INSERT OR REPLACE INTO gw_handoff(token,state_json,saved_at) VALUES(?,?,?)`,
				[]any{"local|orphan|1000001|abcd", `{"next_wire_id":3}`, now}},
			{`INSERT OR REPLACE INTO gw_handoff(token,state_json,saved_at) VALUES(?,?,?)`,
				[]any{"tok-other-main", `{"userid":1000002,"next_wire_id":5}`, now}},
		}
		for _, s := range stmts {
			if _, err := db.SQL.Exec(s.q, s.args...); err != nil {
				t.Fatal(err)
			}
		}
	}
	countRow := func(q string) int {
		t.Helper()
		var n int
		if err := db.SQL.QueryRow(q).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}

	base, token := startQueueTestServer(t, db)

	// 1. 踢人：清目标 gw_token / gw_handoff（含孤儿 handoff），保留其他玩家，队列带 reason=admin_kick。
	seedSessions()
	code, body := adminPost(t, base, token, "/api/players/kick", `{"uid":1000001}`)
	if code != 200 {
		t.Fatalf("kick 失败: code=%d body=%s", code, body)
	}
	if n := countRow(`SELECT COUNT(*) FROM gw_token WHERE token='tok-target-main'`); n != 0 {
		t.Fatalf("踢人未清理目标 gw_token: %d", n)
	}
	if n := countRow(`SELECT COUNT(*) FROM gw_handoff WHERE token IN ('tok-target-main','local|orphan|1000001|abcd')`); n != 0 {
		t.Fatalf("踢人未清理目标 gw_handoff: %d", n)
	}
	if n := countRow(`SELECT COUNT(*) FROM gw_token WHERE token='tok-other-main'`); n != 1 {
		t.Fatalf("踢人误伤其他玩家 gw_token: %d", n)
	}
	if n := countRow(`SELECT COUNT(*) FROM gw_handoff WHERE token='tok-other-main'`); n != 1 {
		t.Fatalf("踢人误伤其他玩家 gw_handoff: %d", n)
	}
	raw, ok, err := db.QueuePop(ctx)
	if err != nil || !ok {
		t.Fatalf("kick 指令未入队: ok=%v err=%v", ok, err)
	}
	var cmd map[string]any
	if err := json.Unmarshal([]byte(raw), &cmd); err != nil || cmd["op"] != "kick" || cmd["reason"] != "admin_kick" {
		t.Fatalf("kick 指令载荷不符: %s", raw)
	}
	wantHash := revokedTokenHashes([]string{"tok-target-main"})[0]
	if hashes, ok := cmd["revoked_token_hashes"].([]any); !ok || !slices.Contains(hashes, any(wantHash)) {
		t.Fatalf("kick 指令未携带被吊销 token 的哈希: %s", raw)
	}

	// 2. 封禁：置 banned=1，吊销凭据与重连状态，并入队 reason=banned。
	seedSessions()
	code, body = adminPost(t, base, token, "/api/players/ban", `{"uid":1000001,"banned":true}`)
	if code != 200 {
		t.Fatalf("ban 失败: code=%d body=%s", code, body)
	}
	if banned, err := db.IsBanned(ctx, uid); err != nil || !banned {
		t.Fatalf("封禁未写入 profile.banned: banned=%v err=%v", banned, err)
	}
	if n := countRow(`SELECT COUNT(*) FROM gw_token WHERE token='tok-target-main'`); n != 0 {
		t.Fatalf("封禁未清理 gw_token: %d", n)
	}
	if n := countRow(`SELECT COUNT(*) FROM gw_handoff WHERE token IN ('tok-target-main','local|orphan|1000001|abcd')`); n != 0 {
		t.Fatalf("封禁未清理 gw_handoff: %d", n)
	}
	if n := countRow(`SELECT COUNT(*) FROM gw_token WHERE token='tok-other-main'`); n != 1 {
		t.Fatalf("封禁误伤其他玩家 gw_token: %d", n)
	}
	raw, ok, err = db.QueuePop(ctx)
	if err != nil || !ok {
		t.Fatalf("封禁未入队强制下线指令: ok=%v err=%v", ok, err)
	}
	cmd = nil
	if err := json.Unmarshal([]byte(raw), &cmd); err != nil || cmd["op"] != "kick" || cmd["reason"] != "banned" {
		t.Fatalf("封禁指令载荷不符: %s", raw)
	}
	if hashes, ok := cmd["revoked_token_hashes"].([]any); !ok || !slices.Contains(hashes, any(wantHash)) {
		t.Fatalf("封禁指令未携带被吊销 token 的哈希: %s", raw)
	}

	// 3. 解封：置 banned=0，不入队 kick。
	code, body = adminPost(t, base, token, "/api/players/ban", `{"uid":1000001,"banned":false}`)
	if code != 200 {
		t.Fatalf("unban 失败: code=%d body=%s", code, body)
	}
	if banned, err := db.IsBanned(ctx, uid); err != nil || banned {
		t.Fatalf("解封未清除 profile.banned: banned=%v err=%v", banned, err)
	}
	if raw, ok, err := db.QueuePop(ctx); err != nil || ok {
		t.Fatalf("解封不应入队 kick: ok=%v raw=%q err=%v", ok, raw, err)
	}

	// 4. 审计失败时，封禁与凭据清理应随同一事务回滚，不留半提交状态。
	seedSessions()
	if _, err := db.SQL.Exec(`CREATE TRIGGER fail_ban_audit BEFORE INSERT ON audit_log
		WHEN NEW.action='ban'
		BEGIN SELECT RAISE(ABORT,'ban audit rejected'); END`); err != nil {
		t.Fatal(err)
	}
	code, body = adminPost(t, base, token, "/api/players/ban", `{"uid":1000001,"banned":true}`)
	if code < 500 || code > 599 || !strings.Contains(body, "操作未生效") {
		t.Fatalf("封禁审计失败应 5xx 且提示未生效: code=%d body=%s", code, body)
	}
	if banned, err := db.IsBanned(ctx, uid); err != nil || banned {
		t.Fatalf("封禁事务未回滚 profile.banned: banned=%v err=%v", banned, err)
	}
	if n := countRow(`SELECT COUNT(*) FROM gw_token WHERE token='tok-target-main'`); n != 1 {
		t.Fatalf("封禁事务回滚后目标 gw_token 应保留: %d", n)
	}
	if raw, ok, err := db.QueuePop(ctx); err != nil || ok {
		t.Fatalf("封禁事务回滚后不应残留队列指令: ok=%v raw=%q err=%v", ok, raw, err)
	}
}
