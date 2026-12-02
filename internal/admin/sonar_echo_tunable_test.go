package admin

// sonar_echo 是声呐回波开关。出厂默认已经改为「开」——挪威海这类有网格资产的水域
// 开箱就该看见鱼群；后台必须能把它关回去（例如客户端解不开 15005 回波时回退空网格）。
// 开关值域与其它玩法开关一致：只认 0/1，写入后要通知主服刷参数。

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"rf4server/internal/config"
	"rf4server/internal/logging"
)

func TestSonarEchoTunableSwitch(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	if err := db.EnsureAdmin(ctx, "admin", "sonar-echo-test"); err != nil {
		t.Fatal(err)
	}
	s := NewServer(config.Admin{JWTSecret: "sonar-echo-test"}, db, logging.Discard(), WebFS())
	call := func(method, path, token, body string) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		w := httptest.NewRecorder()
		s.mux.ServeHTTP(w, r)
		return w
	}
	var login struct {
		Token string `json:"token"`
	}
	w := call(http.MethodPost, "/api/login", "", `{"username":"admin","password":"sonar-echo-test"}`)
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &login) != nil || login.Token == "" {
		t.Fatalf("login=%s", w.Body)
	}
	set := func(value string) int {
		return call(http.MethodPost, "/api/tunables", login.Token,
			`{"key":"sonar_echo","value":"`+value+`"}`).Code
	}

	// 非法值必须被拒，否则主服按数值解释会得到「开着但不是 1」的语义空洞。
	for _, bad := range []string{"2", "-1", "on", "true"} {
		if code := set(bad); code != http.StatusBadRequest {
			t.Fatalf("sonar_echo=%q code=%d, want 400", bad, code)
		}
	}

	// 关回去再打开：两个方向都要能落库，并且通知主服刷新。
	for _, v := range []string{"0", "1"} {
		if code := set(v); code != http.StatusOK {
			t.Fatalf("sonar_echo=%s code=%d, want 200", v, code)
		}
		assertQueueContains(t, db, "reload_tunables")
		if got, ok, err := db.TunableGet(ctx, "sonar_echo"); err != nil || !ok || got != v {
			t.Fatalf("写入 sonar_echo=%s 后回读 %q ok=%t err=%v", v, got, ok, err)
		}
	}
}
