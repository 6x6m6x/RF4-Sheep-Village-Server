package gateway

import (
	"context"
	"io"
	"log/slog"
	"strconv"
	"strings"
	"testing"
	"time"

	"rf4server/internal/config"
)

// 登录凭据有效期默认 1 周：客户端记住密码在该周期内免密重登，不提示失效。
// 配置漏配（TokenTTL<=0）也必须按 1 周处理，避免 token 立即过期导致每次登录都失效。
func TestLoginTokenTTLDefaultsToOneWeek(t *testing.T) {
	registerTestLoginMetrics()
	for _, ttl := range []int{0, -1, 7} {
		st := NewMemStore(1000001)
		if err := st.AccountCreate(context.Background(), "alice", "Passw0rd", 1000001); err != nil {
			t.Fatal(err)
		}
		ls := &LoginServer{cfg: config.Gateway{TokenTTL: ttl}, store: st,
			log: slog.New(slog.NewTextHandler(io.Discard, nil))}
		code, body := doLogin(ls, "login=alice&password="+sha1Hex("Passw0rd"))
		if code != 200 || !strings.Contains(body, `success="true"`) {
			t.Fatalf("ttl=%d 登录应成功: code=%d body=%s", ttl, code, body)
		}
		// 解析 logintokenexpires（Unix 秒），应在约 7 天后。
		exp := extractLoginExpires(t, body)
		want := time.Now().Add(7 * 24 * time.Hour).Unix()
		if diff := exp - want; diff < -120 || diff > 120 {
			t.Fatalf("ttl=%d 有效期应约 7 天，实际 exp=%d want≈%d (diff=%d)", ttl, exp, want, diff)
		}
	}
}

func extractLoginExpires(t *testing.T, body string) int64 {
	t.Helper()
	const tag = "<logintokenexpires>"
	i := strings.Index(body, tag)
	if i < 0 {
		t.Fatalf("登录响应缺 logintokenexpires: %s", body)
	}
	rest := body[i+len(tag):]
	j := strings.Index(rest, "</logintokenexpires>")
	if j < 0 {
		t.Fatalf("logintokenexpires 未闭合: %s", body)
	}
	v, err := strconv.ParseInt(rest[:j], 10, 64)
	if err != nil {
		t.Fatalf("logintokenexpires 非法: %s", rest[:j])
	}
	return v
}
