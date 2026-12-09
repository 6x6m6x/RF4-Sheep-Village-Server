package gameserver

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"testing"
	"time"

	"rf4server/internal/tunnel"
)

// TestAdminKickDisconnectsGatewaySession 验证 kick/ban 管理指令不仅关闭主服会话，
// 还必须通过隧道发送 TypeClose（携带 admin_kick / banned 原因）通知网关发送 Hermes CLOSE 帧。
func TestAdminKickDisconnectsGatewaySession(t *testing.T) {
	for _, tc := range []struct {
		name       string
		cmd        AdminCommand
		wantReason string
	}{
		{
			name:       "default_kick",
			cmd:        AdminCommand{Op: "kick", UID: 1000011},
			wantReason: "admin_kick",
		},
		{
			name:       "ban_kick",
			cmd:        AdminCommand{Op: "kick", UID: 1000012, Reason: "banned"},
			wantReason: "banned",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv, _ := newDetachTestServer(t)
			if err := srv.EnsurePlayer(t.Context(), tc.cmd.UID); err != nil {
				t.Fatal(err)
			}
			serverConn, clientConn := cleanupTestTunnel(t, srv.cfg.Tunnel.PSK)
			sess := newSession(srv, 21001, "tok-"+tc.name, tc.cmd.UID, serverConn)
			srv.mu.Lock()
			srv.sessions[sess.ID] = sess
			srv.byToken[sess.Token] = sess
			srv.mu.Unlock()

			gotCh := make(chan struct {
				rt      tunnel.RecordType
				sid     uint64
				payload string
			}, 4)
			go func() {
				for {
					rt, sid, payload, err := clientConn.ReadRecord()
					if err != nil {
						return
					}
					gotCh <- struct {
						rt      tunnel.RecordType
						sid     uint64
						payload string
					}{rt, sid, string(payload)}
				}
			}()

			srv.execAdminCmd(&tc.cmd)

			if !sess.Closed() {
				t.Fatal("主服会话未关闭")
			}
			if srv.byID(sess.ID) != nil {
				t.Fatal("主服会话未从会话表移除")
			}
			select {
			case rec := <-gotCh:
				if rec.rt != tunnel.TypeClose || rec.sid != sess.ID || rec.payload != tc.wantReason {
					t.Fatalf("隧道记录不符: rt=%v sid=%d payload=%q, want CLOSE sid=%d %q",
						rec.rt, rec.sid, rec.payload, sess.ID, tc.wantReason)
				}
			case <-time.After(2 * time.Second):
				t.Fatal("管理指令踢人未向网关发送 TypeClose（网关连接保持存活）")
			}
		})
	}
}

// TestAdminKickRejectsLateOpenByRevokedToken 验证 admin_queue 被先消费、
// 网关 OPEN 稍后才到主服时，旧 token 仍会收到 TypeClose，不会重新建立会话。
func TestAdminKickRejectsLateOpenByRevokedToken(t *testing.T) {
	srv, _ := newDetachTestServer(t)
	const uid int64 = 1000016
	if err := srv.EnsurePlayer(t.Context(), uid); err != nil {
		t.Fatal(err)
	}
	token := "late-open-revoked-token"
	hash := revokedTokenHashesForTest(token)
	srv.execAdminCmd(&AdminCommand{
		Op: "kick", UID: uid, Reason: "admin_kick",
		RevokedTokenHashes: []string{hash},
	})

	serverConn, clientConn := cleanupTestTunnel(t, srv.cfg.Tunnel.PSK)
	type rec struct {
		rt      tunnel.RecordType
		sid     uint64
		payload string
	}
	gotCh := make(chan rec, 4)
	go func() {
		for {
			rt, sid, payload, err := clientConn.ReadRecord()
			if err != nil {
				return
			}
			gotCh <- rec{rt, sid, string(payload)}
		}
	}()

	const sid uint64 = 21005
	raw, err := json.Marshal(tunnel.OpenPayload{
		Token: token, Userid: uid, ClientIP: "127.0.0.1",
	})
	if err != nil {
		t.Fatal(err)
	}
	srv.openSession(serverConn, sid, raw)
	if srv.byID(sid) != nil {
		t.Fatal("迟到 OPEN 不应重新建立会话")
	}
	select {
	case rec := <-gotCh:
		if rec.rt != tunnel.TypeClose || rec.sid != sid || rec.payload != "admin_kick" {
			t.Fatalf("迟到 OPEN 应收到 CLOSE(admin_kick)，实得 rt=%v sid=%d payload=%q", rec.rt, rec.sid, rec.payload)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("迟到 OPEN 未收到强制关闭")
	}
}

func revokedTokenHashesForTest(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// TestOpenSessionRejectsBannedSynchronouslyWithoutBootPush 验证封禁玩家接入主服时：
// 必须同步拦截并下发 TypeClose("banned")，绝不能先发 0/1 boot 包导致客户端卡在「载入个人资料」。
func TestOpenSessionRejectsBannedSynchronouslyWithoutBootPush(t *testing.T) {
	srv, db := newDetachTestServer(t)
	const uid int64 = 1000013
	if err := srv.EnsurePlayer(t.Context(), uid); err != nil {
		t.Fatal(err)
	}
	if err := db.SetBanned(t.Context(), uid, true); err != nil {
		t.Fatal(err)
	}

	serverConn, clientConn := cleanupTestTunnel(t, srv.cfg.Tunnel.PSK)
	type rec struct {
		rt      tunnel.RecordType
		sid     uint64
		payload string
	}
	gotCh := make(chan rec, 8)
	go func() {
		for {
			rt, sid, payload, err := clientConn.ReadRecord()
			if err != nil {
				return
			}
			gotCh <- rec{rt, sid, string(payload)}
		}
	}()

	const sid uint64 = 21002
	raw, _ := json.Marshal(tunnel.OpenPayload{
		Token:     "banned-player-token",
		Userid:    uid,
		Reconnect: false,
		ClientIP:  "127.0.0.1",
	})
	srv.openSession(serverConn, sid, raw)

	if srv.byID(sid) != nil {
		t.Fatal("封禁会话不应留在活跃会话表里")
	}

	select {
	case r := <-gotCh:
		if r.rt != tunnel.TypeClose || r.sid != sid || r.payload != "banned" {
			t.Fatalf("封禁接入首条隧道记录应为 CLOSE(\"banned\")，实得 rt=%v sid=%d payload=%q（若为 DATA 0/1 客户端将卡在载入个人资料）",
				r.rt, r.sid, r.payload)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("封禁接入未向网关发送 TypeClose(\"banned\")")
	}

	// 再观察一小段时间，确认不会延迟下发 0/1 或 2/2 保活数据。
	select {
	case extra := <-gotCh:
		t.Fatalf("封禁会话断开后仍收到多余隧道记录: rt=%v sid=%d", extra.rt, extra.sid)
	case <-time.After(150 * time.Millisecond):
	}
}

// TestKeepaliveDisconnectsBannedPlayer 验证即使管理队列通知丢失，保活兜底也会检测封禁并主动下发 TypeClose("banned")。
func TestKeepaliveDisconnectsBannedPlayer(t *testing.T) {
	srv, db := newDetachTestServer(t)
	const uid int64 = 1000014
	if err := srv.EnsurePlayer(t.Context(), uid); err != nil {
		t.Fatal(err)
	}
	serverConn, clientConn := cleanupTestTunnel(t, srv.cfg.Tunnel.PSK)
	sess := newSession(srv, 21003, "tok-keepalive-ban", uid, serverConn)
	srv.mu.Lock()
	srv.sessions[sess.ID] = sess
	srv.byToken[sess.Token] = sess
	srv.mu.Unlock()
	t.Cleanup(func() { sess.Close("test_cleanup") })

	type rec struct {
		rt      tunnel.RecordType
		sid     uint64
		payload string
	}
	gotCh := make(chan rec, 8)
	go func() {
		for {
			rt, sid, payload, err := clientConn.ReadRecord()
			if err != nil {
				return
			}
			gotCh <- rec{rt, sid, string(payload)}
		}
	}()

	// 直接改库封禁，不发 admin_queue，验证保活首拍（500ms）就能把在线会话踢下线。
	if err := db.SetBanned(t.Context(), uid, true); err != nil {
		t.Fatal(err)
	}
	sess.startKeepalive()

	select {
	case r := <-gotCh:
		if r.rt != tunnel.TypeClose || r.sid != sess.ID || r.payload != "banned" {
			t.Fatalf("保活检测封禁应发送 CLOSE(\"banned\")，实得 rt=%v sid=%d payload=%q", r.rt, r.sid, r.payload)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("保活兜底未在预期时间内踢下线已封禁玩家")
	}
	if !sess.Closed() {
		t.Fatal("保活踢出后会话应已关闭")
	}
}
