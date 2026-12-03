package gameserver

import (
	"bytes"
	"log/slog"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"rf4server/internal/config"
	"rf4server/internal/logging"
	"rf4server/internal/proto"
)

// 入站主路径必须和出站共用 traceCommand：2/1 这种高频命令即使总开关打开
// 也不能打 TRACE 收；普通命令必须留下同一行，避免测试靠“请求没进来”碰巧通过。
func TestInboundTraceSkipsHighFrequencyCommands(t *testing.T) {
	origCmds := traceCmds
	defer func() { traceCmds = origCmds }()
	traceCmds = true

	connection, peer := cleanupTestTunnel(t, "trace-inbound-test")
	defer func() { _ = peer.Close() }()
	go func() {
		for {
			if _, _, _, err := peer.ReadRecord(); err != nil {
				return
			}
		}
	}()

	var buf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelInfo}))
	srv := NewServer(config.Game{Tunnel: config.Tunnel{PSK: "trace-inbound-test"}}, logging.Discard(), nil)
	srv.dispatch.Register(2, 1, func(*Ctx) ([]byte, bool) { return emptyArgsBody(), true })
	srv.dispatch.Register(250, 1, func(*Ctx) ([]byte, bool) { return emptyArgsBody(), true })
	sess := newSession(srv, 1, "local|trace-inbound|1000001|test", 1000001, connection)
	sess.log = logger
	defer sess.Close("test_finished")

	send := func(callID uint32, main, sub uint8) {
		t.Helper()
		body := append(append([]byte(nil), emptyArgsBody()...), 0x01) // fire-and-forget，避免回包干扰
		srv.handleEnvelopePayload(sess, proto.BuildRequestEnvelope(callID, main, sub, body))
	}
	send(11, 2, 1)
	send(12, 250, 1)

	logs := buf.String()
	if strings.Contains(logs, `msg="TRACE 收" cmd=2/1`) {
		t.Fatalf("2/1 属于高频命令，入站不应写 TRACE 收，实得：%s", logs)
	}
	if !strings.Contains(logs, `msg="TRACE 收" cmd=250/1`) {
		t.Fatalf("250/1 不属于高频命令，入站应写 TRACE 收，实得：%s", logs)
	}
}

// 回执重放同样要走 traceCommand：首次回包与重放回包都不能给高频命令打 TRACE，
// 普通命令两条都要留下，才能证明测试走的是真实 dispatch + DB 回执路径。
func TestReceiptReplayTraceSkipsHighFrequencyCommands(t *testing.T) {
	origCmds := traceCmds
	defer func() { traceCmds = origCmds }()
	traceCmds = true

	srv, db := newReceiptTestServer(t, filepath.Join(t.TempDir(), "trace-receipt.db"))
	defer db.Close()
	var calls atomic.Int32
	want := emptyArgsBody()
	handler := func(*Ctx) ([]byte, bool) {
		calls.Add(1)
		return want, true
	}
	srv.dispatch.Register(2, 1, handler)
	srv.dispatch.Register(250, 1, handler)

	h := newReceiptTestSession(t, srv, 1, "1|2|1000001|trace-receipt")
	var buf bytes.Buffer
	h.sess.log = slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelInfo}))

	request := func(callID uint32, main, sub uint8) {
		t.Helper()
		h.send(main, sub, callID, want, 0x00)
		if resp := waitReceiptResponse(t, h); string(resp.Body) != string(want) {
			t.Fatalf("响应不符 cmd=%d/%d body=%x", main, sub, resp.Body)
		}
	}

	request(301, 250, 1)
	if logs := buf.String(); !strings.Contains(logs, `msg="TRACE 回" cmd=250/1`) {
		t.Fatalf("普通命令首次回包应写 TRACE 回，实得：%s", logs)
	}
	buf.Reset()
	request(301, 250, 1)
	if logs := buf.String(); !strings.Contains(logs, `msg="TRACE 回(回执重放)" cmd=250/1`) {
		t.Fatalf("普通命令重放应写 TRACE 回(回执重放)，实得：%s", logs)
	}

	buf.Reset()
	request(302, 2, 1)
	if logs := buf.String(); strings.Contains(logs, `msg="TRACE 回" cmd=2/1`) {
		t.Fatalf("2/1 高频命令首次回包不应写 TRACE 回，实得：%s", logs)
	}
	buf.Reset()
	request(302, 2, 1)
	if logs := buf.String(); strings.Contains(logs, `msg="TRACE 回(回执重放)" cmd=2/1`) {
		t.Fatalf("2/1 高频命令重放不应写 TRACE 回(回执重放)，实得：%s", logs)
	}
	if got := calls.Load(); got != 2 {
		t.Fatalf("每条命令只应执行一次，实得 %d", got)
	}
}
