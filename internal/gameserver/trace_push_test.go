package gameserver

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"

	"rf4server/internal/config"
	"rf4server/internal/logging"
	"rf4server/internal/proto"
)

// Push 是出站主路径：2/2 世界时钟每 5 秒一次，绝不能打 TRACE 行。
// 这条用例走真实隧道与真实推送，失败时能区分「规则没生效」和「推送早退」。
func TestPushSkipsTraceForHighFrequencyCommand(t *testing.T) {
	origCmds := traceCmds
	defer func() { traceCmds = origCmds }()
	traceCmds = true

	connection, peer := cleanupTestTunnel(t, "trace-push-test")
	defer func() { _ = peer.Close() }()
	drained := make(chan struct{})
	go func() {
		defer close(drained)
		for {
			if _, _, _, err := peer.ReadRecord(); err != nil {
				return
			}
		}
	}()

	var buf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelInfo}))
	srv := NewServer(config.Game{Tunnel: config.Tunnel{PSK: "trace-push-test"}}, logging.Discard(), nil)
	sess := newSession(srv, 1, "local|trace|1000001|test", 1000001, connection)
	sess.log = logger
	defer sess.Close("test_finished")

	if id := sess.Push(2, 2, proto.Args524(BuildPose308())); id == 0 {
		t.Fatal("2/2 推送未能发出，用例前提不成立")
	}
	if strings.Contains(buf.String(), "TRACE 推") {
		t.Fatalf("2/2 属于高频命令，推送不应写 TRACE 行，实得：%s", buf.String())
	}

	// 正向对照：2/9 不在排除表里，同一路 Push 必须留下 TRACE 行，
	// 否则这条用例可能是因为推送整体没走通而「碰巧」通过。
	buf.Reset()
	sess.Push2_9(100, 12)
	if !strings.Contains(buf.String(), "TRACE 推") {
		t.Fatalf("2/9 不属于高频命令，推送应写 TRACE 行，实得：%s", buf.String())
	}
}
