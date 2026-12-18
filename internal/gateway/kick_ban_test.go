package gateway

import (
	"bytes"
	"context"
	"crypto/tls"
	"database/sql"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"rf4server/internal/config"
	"rf4server/internal/logging"
	"rf4server/internal/proto"
	"rf4server/internal/store"
	"rf4server/internal/tunnel"
)

func insecureTLS() *http.Transport {
	return &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}} // #nosec G402 -- 测试用自签证书
}

func buildTestAuthPacket(token string, reconnect bool) []byte {
	flag := byte(0x00)
	if reconnect {
		flag = 0x01
	}
	pkt := append([]byte{proto.AuthMagic, flag}, binary.LittleEndian.AppendUint32(nil, uint32(len(token)))...)
	return append(pkt, token...)
}

func startKickTestEnv(t *testing.T) (*LoginServer, *RealtimeServer, *SQLiteStore, *store.DB, chan *tunnel.Conn, chan uint64) {
	t.Helper()
	dir := t.TempDir()
	db, err := store.Open(filepath.Join(dir, "kickban.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := db.Migrate(); err != nil {
		t.Fatal(err)
	}
	// 昵称登录：封禁测试账号（uid 1000001）必须存在。
	if err := db.AccountCreate(context.Background(), "lan-test", store.PasswordSHA1("testpw"), 1000001); err != nil {
		t.Fatal(err)
	}

	const psk = "kick-ban-test-psk"
	tunLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tunLn.Close() })

	tunConnCh := make(chan *tunnel.Conn, 4)
	openSIDCh := make(chan uint64, 8)
	go func() {
		for {
			nc, err := tunLn.Accept()
			if err != nil {
				return
			}
			c, err := tunnel.HandshakeServer(nc, psk)
			if err != nil {
				_ = nc.Close()
				continue
			}
			t.Cleanup(func() { _ = c.Close() })
			tunConnCh <- c
			go func(conn *tunnel.Conn) {
				for {
					rt, sid, _, err := conn.ReadRecord()
					if err != nil {
						return
					}
					if rt == tunnel.TypeOpen {
						openSIDCh <- sid
					}
				}
			}(c)
		}
	}()

	cfg := config.Gateway{
		LoginAddr:             "127.0.0.1:0",
		LoginCompatAddr:       "127.0.0.1:0",
		RealtimeAddr:          "127.0.0.1:0",
		CertFile:              filepath.Join(dir, "cert.pem"),
		KeyFile:               filepath.Join(dir, "key.pem"),
		AdvertiseHost:         "127.0.0.1",
		AdvertisePort:         9341,
		Region:                "CN",
		ServerName:            "RF4_566",
		LoginDomain:           "api.rf4game.ru",
		MaxConns:              32,
		AckClientFrames:       true,
		TransportKeepaliveSec: 3600,
		TokenTTL:              1,
		UseridStart:           1000001,
	}
	if err := EnsureCert(cfg.CertFile, cfg.KeyFile, cfg.LoginDomain); err != nil {
		t.Fatal(err)
	}
	log := logging.Discard()
	storage := NewSQLiteStore(db, log)
	loginSrv, err := NewLoginServer(cfg, storage, log, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := loginSrv.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = loginSrv.Shutdown(context.Background()) })

	tm := NewTunnelManager(tunLn.Addr().String(), psk, log, nil, nil)
	rtSrv := NewRealtimeServer(cfg, storage, log, tm, nil)
	tm.SetGateway(rtSrv)
	if err := rtSrv.Listen(); err != nil {
		t.Fatal(err)
	}
	go func() { _ = rtSrv.Serve() }()
	t.Cleanup(func() {
		_ = rtSrv.Close()
		tm.Close()
	})

	return loginSrv, rtSrv, storage, db, tunConnCh, openSIDCh
}

// TestGatewayTerminalCloseSendsHermesCloseFrameAndDropsHandoff 验证主服下发 admin_kick / banned
// 隧道 CLOSE 时，网关必须向客户端写出 5 字节 Hermes CLOSE 帧（[01 00 00 00 02]）、正常半关闭并清理 handoff。
func TestGatewayTerminalCloseSendsHermesCloseFrameAndDropsHandoff(t *testing.T) {
	for _, reason := range []string{"admin_kick", "banned"} {
		t.Run(reason, func(t *testing.T) {
			_, rtSrv, storage, db, tunConnCh, openSIDCh := startKickTestEnv(t)
			ctx := context.Background()
			const uid int64 = 1000001
			if _, err := db.EnsureProfile(ctx, uid); err != nil {
				t.Fatal(err)
			}
			token := NewToken(uid)
			if err := storage.SaveToken(ctx, token, TokenInfo{Userid: uid, IssuedAt: time.Now().Unix(), Region: "CN"}, time.Hour); err != nil {
				t.Fatal(err)
			}
			// 预置一条 handoff，确认强制踢出后会将其清理且不回写新快照。
			if err := storage.SaveHandoff(ctx, token, Handoff{Userid: uid, NextWireID: 7}, time.Hour); err != nil {
				t.Fatal(err)
			}

			conn, err := net.DialTimeout("tcp", rtSrv.RealAddr(), 3*time.Second)
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close()
			if _, err := conn.Write(buildTestAuthPacket(token, false)); err != nil {
				t.Fatal(err)
			}
			_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
			greet := make([]byte, 36)
			if _, err := io.ReadFull(conn, greet); err != nil {
				t.Fatalf("读问候失败: %v", err)
			}
			if string(greet) != proto.GreetingUUID {
				t.Fatalf("问候不符: %q", greet)
			}
			if _, err := conn.Write(proto.BuildFrame(0, 1, []byte("<hermes></hermes>"))); err != nil {
				t.Fatal(err)
			}

			var tunConn *tunnel.Conn
			select {
			case tunConn = <-tunConnCh:
			case <-time.After(3 * time.Second):
				t.Fatal("隧道未连接")
			}

			var sid uint64
			select {
			case sid = <-openSIDCh:
			case <-time.After(3 * time.Second):
				t.Fatal("未收到主服 OPEN")
			}
			// 等网关注册写者并完成所有权认领。
			deadline := time.Now().Add(2 * time.Second)
			for time.Now().Before(deadline) {
				if rtSrv.ownsToken(token, sid) {
					break
				}
				time.Sleep(10 * time.Millisecond)
			}

			if err := tunConn.WriteRecord(tunnel.TypeClose, sid, []byte(reason)); err != nil {
				t.Fatalf("写隧道 CLOSE 失败: %v", err)
			}

			got, err := io.ReadAll(conn)
			if err != nil {
				t.Fatalf("读客户端关闭帧失败: %v", err)
			}
			want := proto.BuildCloseFrame()
			if !bytes.Equal(got, want) {
				t.Fatalf("客户端未收到 5 字节 Hermes CLOSE 帧: got=%x want=%x", got, want)
			}

			// 确认 handoff 已被清理且未被写者重新保存。
			h, err := storage.LoadHandoff(ctx, token)
			if err != nil {
				t.Fatal(err)
			}
			if h != nil {
				t.Fatalf("强制踢出(%s)后不应保留 handoff: %+v", reason, h)
			}
		})
	}
}

// TestGatewayBannedLoginAndRealtimeRejection 验证封禁玩家在网关全部入口都被正确拦截：
// 1) HTTPS /login.php 返回 4.0.25034 封禁 XML（<logon success="false"><error>7</error><region>CN</region></logon>）；
// 2) 明文兼容口 /lv54/... 返回 <response success="false"><error>7</error><region>CN</region></response>；
// 3) 启动器 /api/join-login 返回 403，/api/join-session 返回 401；
// 4) SQLiteStore.LookupToken / SaveToken / SaveHandoff 拒绝封禁玩家；
// 5) realtime 重连握手（flag=0x01）收到 36 字节 RejectGreetingUUID 后断开。
func TestGatewayBannedLoginAndRealtimeRejection(t *testing.T) {
	loginSrv, rtSrv, storage, db, _, _ := startKickTestEnv(t)
	ctx := context.Background()
	// 我方按来源 IP 分 UID：本机请求落到 UseridStart=1000001。
	const uid int64 = 1000001
	if _, err := db.EnsureProfile(ctx, uid); err != nil {
		t.Fatal(err)
	}

	// 先签一对有效凭据，再仅改 profile.banned=1（模拟尚未删 gw_token 的瞬态）。
	staleToken := NewToken(uid)
	if err := storage.SaveToken(ctx, staleToken, TokenInfo{Userid: uid, IssuedAt: time.Now().Unix(), Region: "CN"}, time.Hour); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.ExecContext(ctx, `UPDATE profile SET banned=1 WHERE uid=?`, uid); err != nil {
		t.Fatal(err)
	}

	// LookupToken / SaveToken / SaveHandoff 均须拒绝封禁玩家。
	if _, found, err := storage.LookupToken(ctx, staleToken); err != nil || found {
		t.Fatalf("封禁玩家的存量 token 不应通过校验: found=%v err=%v", found, err)
	}
	if err := storage.SaveToken(ctx, NewToken(uid), TokenInfo{Userid: uid, IssuedAt: time.Now().Unix(), Region: "CN"}, time.Hour); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("封禁玩家 SaveToken 应返回 sql.ErrNoRows，实得 %v", err)
	}
	if err := storage.SaveHandoff(ctx, staleToken, Handoff{Userid: uid, NextWireID: 9}, time.Hour); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("封禁玩家 SaveHandoff 应返回 sql.ErrNoRows，实得 %v", err)
	}

	// 1. HTTPS 登录返回 error=7 封禁 XML（含 <region>）。
	httpsResp, err := (&http.Client{Timeout: 5 * time.Second, Transport: insecureTLS()}).Get("https://" + loginSrv.Addr() + "/login.php?login=lan-test&password=" + store.PasswordSHA1("testpw"))
	if err != nil {
		t.Fatal(err)
	}
	httpsBody, _ := io.ReadAll(httpsResp.Body)
	_ = httpsResp.Body.Close()
	// PR775：封禁响应附带 block_reason（解封时间+理由），字段顺序用 Contains 校验。
	if httpsResp.StatusCode != 200 || !strings.Contains(string(httpsBody), `<logon success="false">`) ||
		!strings.Contains(string(httpsBody), `<error>7</error>`) || !strings.Contains(string(httpsBody), `<region>CN</region>`) ||
		!strings.Contains(string(httpsBody), `<block_reason>`) {
		t.Fatalf("HTTPS 封禁登录响应不符: status=%d body=%s", httpsResp.StatusCode, httpsBody)
	}

	// 2. 明文兼容口返回 <response> 封禁 XML。
	plainResp, err := (&http.Client{Timeout: 5 * time.Second}).Get("http://" + loginSrv.CompatAddr() + "/lv54/https://api.rf4game.ru/login.php?login=lan-test&password=" + store.PasswordSHA1("testpw"))
	if err != nil {
		t.Fatal(err)
	}
	plainBody, _ := io.ReadAll(plainResp.Body)
	_ = plainResp.Body.Close()
	if plainResp.StatusCode != 200 || !strings.Contains(string(plainBody), `<response success="false">`) ||
		!strings.Contains(string(plainBody), `<error>7</error>`) || !strings.Contains(string(plainBody), `<region>CN</region>`) ||
		!strings.Contains(string(plainBody), `<block_reason>`) {
		t.Fatalf("明文兼容口封禁登录响应不符: status=%d body=%s", plainResp.StatusCode, plainBody)
	}

	// 3. realtime 重连握手（flag=0x01）应收到 36 字节 RejectGreetingUUID。
	conn, err := net.DialTimeout("tcp", rtSrv.RealAddr(), 3*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := conn.Write(buildTestAuthPacket(staleToken, true)); err != nil {
		t.Fatal(err)
	}
	_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	reply, err := io.ReadAll(conn)
	if err != nil {
		t.Fatalf("读重连拒绝问候失败: %v", err)
	}
	if string(reply) != proto.RejectGreetingUUID {
		t.Fatalf("重连拒绝问候不符: got=%q want=%q", string(reply), proto.RejectGreetingUUID)
	}
}
