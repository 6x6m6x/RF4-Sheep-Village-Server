package admin

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"rf4server/internal/config"
	"rf4server/internal/logging"
	"rf4server/internal/store"
)

// newExtraTestServer 构造带 JWT 的管理后台测试服务器。
func newExtraTestServer(t *testing.T) (*Server, string, *store.DB) {
	t.Helper()
	db := testDB(t)
	_ = db.EnsureAdmin(context.Background(), "admin", "admin123")
	srv := NewServer(config.Admin{HTTPAddr: "127.0.0.1:0", JWTSecret: "test"}, db, logging.Discard(), nil)
	r := httptest.NewRequest("POST", "/api/login", strings.NewReader(`{"username":"admin","password":"admin123"}`))
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, r)
	var lr struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &lr); err != nil || lr.Token == "" {
		t.Fatalf("管理登录失败: %s", w.Body.String())
	}
	return srv, lr.Token, db
}

func callExtra(t *testing.T, srv *Server, token, method, path, body string) (int, string) {
	t.Helper()
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, r)
	return w.Code, w.Body.String()
}

func TestMailTemplateAndBroadcastAPI(t *testing.T) {
	srv, token, db := newExtraTestServer(t)
	ctx := context.Background()

	code, body := callExtra(t, srv, token, "POST", "/api/mail/template/save",
		`{"name":"周补偿","subject":"补偿","body":"抱歉","attachments_json":"[]"}`)
	if code != 200 {
		t.Fatalf("保存模板失败: %d %s", code, body)
	}
	var sr struct {
		ID int64 `json:"id"`
	}
	_ = json.Unmarshal([]byte(body), &sr)
	if sr.ID <= 0 {
		t.Fatalf("模板 id 异常: %s", body)
	}
	code, body = callExtra(t, srv, token, "GET", "/api/mail/templates", "")
	if code != 200 || !strings.Contains(body, "周补偿") {
		t.Fatalf("模板列表异常: %d %s", code, body)
	}

	code, body = callExtra(t, srv, token, "POST", "/api/mail/send", `{"uids":[11,12,11],"text":"hi"}`)
	if code != 200 || !strings.Contains(body, `"queued":2`) {
		t.Fatalf("群发应去重为 2 封: %d %s", code, body)
	}
	raw1, ok1, _ := db.QueuePop(ctx)
	raw2, ok2, _ := db.QueuePop(ctx)
	if !ok1 || !ok2 || !strings.Contains(raw1, `"uid":11`) || !strings.Contains(raw2, `"uid":12`) {
		t.Fatalf("队列消息异常: %s / %s", raw1, raw2)
	}
	// 兼容旧的单 uid 参数。
	code, body = callExtra(t, srv, token, "POST", "/api/mail/send", `{"uid":99,"text":"hi"}`)
	if code != 200 || !strings.Contains(body, `"queued":1`) {
		t.Fatalf("单 uid 兼容失败: %d %s", code, body)
	}

	code, _ = callExtra(t, srv, token, "POST", "/api/mail/template/delete",
		`{"id":`+jsonNumber(sr.ID)+`}`)
	if code != 200 {
		t.Fatalf("删除模板失败: %d", code)
	}
	code, body = callExtra(t, srv, token, "GET", "/api/mail/templates", "")
	if code != 200 || strings.Contains(body, "周补偿") {
		t.Fatalf("模板未删除: %d %s", code, body)
	}
}

func jsonNumber(v int64) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func TestAvatarVisibleInPlayerList(t *testing.T) {
	srv, token, db := newExtraTestServer(t)
	ctx := context.Background()
	if _, err := db.EnsureProfile(ctx, 888); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.ExecContext(ctx,
		`UPDATE profile SET avatar='http://x/a.png' WHERE uid=888`); err != nil {
		t.Fatal(err)
	}
	code, body := callExtra(t, srv, token, "GET", "/api/players", "")
	if code != 200 || !strings.Contains(body, `"avatar":"http://x/a.png"`) {
		t.Fatalf("玩家列表应下发头像: %d %s", code, body)
	}
}
