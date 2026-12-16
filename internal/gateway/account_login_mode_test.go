package gateway

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"rf4server/internal/config"
)

// errTunableStore 让 TunableGet 读库失败，验证「读失败=禁止 IP 免密」的安全策略。
type errTunableStore struct {
	Store
}

func (s *errTunableStore) TunableGet(context.Context, string) (string, bool, error) {
	return "", false, errors.New("模拟 tunables 读库失败")
}

// 构造一个开启 IP 免密、且 tunables 可控的登录服务。
func newLoginModeTestServer(t *testing.T) *LoginServer {
	t.Helper()
	st := NewMemStore(1000001)
	if err := st.AccountCreate(context.Background(), "alice", "Passw0rd", 1000001); err != nil {
		t.Fatal(err)
	}
	ls := &LoginServer{
		cfg:   config.Gateway{TokenTTL: 1, AccountsFallbackIP: true},
		store: st,
		log:   slog.New(slog.NewTextHandler(io.Discard, nil)),
		ipUID: newIPUIDTable(config.Gateway{UseridMapFile: filepath.Join(t.TempDir(), "gateway_ip_uids.json")}),
	}
	registerTestLoginMetrics()
	return ls
}

// TestAccountLoginModeDefaultAllowsFallback 开关未设置时维持原测试行为：无凭据按 IP 登录。
func TestAccountLoginModeDefaultAllowsFallback(t *testing.T) {
	ls := newLoginModeTestServer(t)
	code, body := doLogin(ls, "version=4.0.25034")
	if code != 200 || !strings.Contains(body, `success="true"`) {
		t.Fatalf("开关未设置应允许 IP 免密: code=%d body=%s", code, body)
	}
}

// TestAccountLoginModeRequireBlocksFallback 开关=1 时禁止无密码 IP 免密。
func TestAccountLoginModeRequireBlocksFallback(t *testing.T) {
	ls := newLoginModeTestServer(t)
	ls.store.(*MemStore).TunableSet(context.Background(), tunableRequireAccountLogin, "1")
	code, body := doLogin(ls, "version=4.0.25034")
	if code != 200 || strings.Contains(body, `success="true"`) {
		t.Fatalf("禁止无密码时无凭据登录必须被拒: code=%d body=%s", code, body)
	}
}

// TestAccountLoginModeOffRestoresFallback 开关=0 时恢复 IP 免密（白天开、晚上关）。
func TestAccountLoginModeOffRestoresFallback(t *testing.T) {
	ls := newLoginModeTestServer(t)
	st := ls.store.(*MemStore)
	st.TunableSet(context.Background(), tunableRequireAccountLogin, "1")
	if code, body := doLogin(ls, "version=4.0.25034"); code != 200 || strings.Contains(body, `success="true"`) {
		t.Fatalf("禁止后应先被拒: code=%d body=%s", code, body)
	}
	st.TunableSet(context.Background(), tunableRequireAccountLogin, "0")
	code, body := doLogin(ls, "version=4.0.25034")
	if code != 200 || !strings.Contains(body, `success="true"`) {
		t.Fatalf("关闭限制后应恢复 IP 免密: code=%d body=%s", code, body)
	}
}

// TestAccountLoginModeStillAllowsCredentials 无论开关状态，账号密码登录始终可用（打底）。
func TestAccountLoginModeStillAllowsCredentials(t *testing.T) {
	ls := newLoginModeTestServer(t)
	for _, v := range []string{"1", "0"} {
		ls.store.(*MemStore).TunableSet(context.Background(), tunableRequireAccountLogin, v)
		code, body := doLogin(ls, "login=alice&password="+sha1Hex("Passw0rd")+"&version=4.0.25034")
		if code != 200 || !strings.Contains(body, `success="true"`) || !strings.Contains(body, "1000001") {
			t.Fatalf("开关=%s 时账号登录应始终可用: code=%d body=%s", v, code, body)
		}
	}
}

// TestAccountLoginModeReadErrorFailsClosed tunables 读库失败时按「禁止」处理，
// 避免开关开着却因读失败放行 IP 免密，导致上错账号。
func TestAccountLoginModeReadErrorFailsClosed(t *testing.T) {
	ls := newLoginModeTestServer(t)
	ls.store = &errTunableStore{Store: ls.store}
	code, body := doLogin(ls, "version=4.0.25034")
	if code != 200 || strings.Contains(body, `success="true"`) {
		t.Fatalf("读库失败时无凭据登录必须被拒: code=%d body=%s", code, body)
	}
	// 账号密码登录不读开关，仍可用。
	code, body = doLogin(ls, "login=alice&password="+sha1Hex("Passw0rd"))
	if code != 200 || !strings.Contains(body, `success="true"`) {
		t.Fatalf("读库失败不应影响账号登录: code=%d body=%s", code, body)
	}
}

// TestResolveUseridModeMatrix 直接锁定 resolveUserid 的模式判定矩阵。
func TestResolveUseridModeMatrix(t *testing.T) {
	cases := []struct {
		name     string
		value    string
		set      bool
		fallback bool
		noCredOK bool
	}{
		{"未设置-配置开", "", false, true, true},
		{"未设置-配置关", "", false, false, false},
		{"禁止-配置开", "1", true, true, false},
		{"禁止-配置关", "1", true, false, false},
		{"允许-配置开", "0", true, true, true},
		{"允许-配置关", "0", true, false, false},
		{"脏值-配置开", "yes", true, true, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			st := NewMemStore(1000001)
			if tc.set {
				st.TunableSet(context.Background(), tunableRequireAccountLogin, tc.value)
			}
			ls := &LoginServer{
				cfg:   config.Gateway{TokenTTL: 1, AccountsFallbackIP: tc.fallback},
				store: st,
				log:   slog.New(slog.NewTextHandler(io.Discard, nil)),
				ipUID: newIPUIDTable(config.Gateway{UseridMapFile: filepath.Join(t.TempDir(), "ip.json")}),
			}
			registerTestLoginMetrics()
			req := httptest.NewRequest("GET", "https://api.rf4game.ru/login.php?version=4.0.25034", nil)
			uid, viaAccount, err := ls.resolveUserid(req.Context(), req, "", "")
			if tc.noCredOK {
				if err != nil || uid <= 0 || viaAccount {
					t.Fatalf("应允许无凭据 IP 登录: uid=%d via=%v err=%v", uid, viaAccount, err)
				}
			} else if err == nil {
				t.Fatalf("应拒绝无凭据登录，实得 uid=%d via=%v", uid, viaAccount)
			}
		})
	}
}
