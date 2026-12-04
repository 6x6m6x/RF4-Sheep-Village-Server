package admin

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"rf4server/internal/config"
	"rf4server/internal/logging"
)

// 解耦回归：画笔前端由 rf4server/internal/ecology/paint 提供，原生 web/ 里只剩一行 shim；
// API handler 同样来自 mod，原生只负责认证包装与路由注册。
func TestPaintModWiring(t *testing.T) {
	db := testDB(t)
	if err := db.EnsureAdmin(context.Background(), "admin", "admin123"); err != nil {
		t.Fatal(err)
	}
	srv := NewServer(config.Admin{HTTPAddr: "127.0.0.1:0", JWTSecret: "test"}, db, logging.Discard(), WebFS())
	if _, err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv.Shutdown(context.Background()) })
	base := "http://" + srv.Addr()
	client := &http.Client{Timeout: 5 * time.Second}
	get := func(path string) (int, string) {
		t.Helper()
		resp, err := client.Get(base + path)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}
	code, body := get("/paint-assets/paint.js")
	if code != 200 || !strings.Contains(body, "export async function paintEditor") {
		t.Fatalf("mod paint asset: %d %s", code, body[:min(len(body), 200)])
	}
	code, body = get("/app/pages/paint.js")
	if code != 200 || !strings.Contains(body, "../../paint-assets/paint.js") {
		t.Fatalf("native shim: %d %s", code, body[:min(len(body), 200)])
	}

	r, _ := http.NewRequest("POST", base+"/api/login", strings.NewReader(`{"username":"admin","password":"admin123"}`))
	r.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	var login struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal(b, &login); err != nil || login.Token == "" {
		t.Fatalf("login: %s %v", string(b), err)
	}
	r2, _ := http.NewRequest("GET", base+"/api/fish/paint?loc=test", nil)
	r2.Header.Set("Authorization", "Bearer "+login.Token)
	resp2, err := client.Do(r2)
	if err != nil {
		t.Fatal(err)
	}
	defer resp2.Body.Close()
	if resp2.StatusCode != 200 {
		t.Fatalf("mod paint API: %d", resp2.StatusCode)
	}
	authedGet := func(path string) *http.Response {
		t.Helper()
		req, _ := http.NewRequest("GET", base+path, nil)
		req.Header.Set("Authorization", "Bearer "+login.Token)
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		return resp
	}
	for _, path := range []string{
		"/api/fish/water?loc=test",
		"/api/fish/paint/boost?loc=test&fish_key=carp",
		"/api/fish/paint/boosts?loc=test",
		"/api/fish/hotspots?loc=test",
	} {
		resp := authedGet(path)
		body, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode != 200 {
			t.Fatalf("%s: %d %s", path, resp.StatusCode, body)
		}
	}
	for _, path := range []string{
		"/api/fish/fish-bait-ranks?loc=test",
		"/api/fish/hotspot-catch-expect?loc=test",
		"/api/fish/paint/export",
		"/api/fish/water/export",
	} {
		resp := authedGet(path)
		body, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode != 400 || !strings.Contains(string(body), "error") {
			t.Fatalf("%s: %d %s", path, resp.StatusCode, body)
		}
	}
	authedPost := func(path, payload string) *http.Response {
		t.Helper()
		req, _ := http.NewRequest("POST", base+path, strings.NewReader(payload))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+login.Token)
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		return resp
	}
	for _, tc := range []struct{ path, payload string }{
		{"/api/fish/paint/boost", `{}`},
		{"/api/fish/water", `{}`},
		{"/api/fish/water/import", `{}`},
	} {
		resp := authedPost(tc.path, tc.payload)
		body, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode != 400 || !strings.Contains(string(body), "error") {
			t.Fatalf("%s: %d %s", tc.path, resp.StatusCode, body)
		}
	}
	rImport, _ := http.NewRequest("POST", base+"/api/fish/paint/import", strings.NewReader(`{"loc":"test","bundle":{"format":"wrong","version":1}}`))
	rImport.Header.Set("Content-Type", "application/json")
	rImport.Header.Set("Authorization", "Bearer "+login.Token)
	respImport, err := client.Do(rImport)
	if err != nil {
		t.Fatal(err)
	}
	bodyImport, _ := io.ReadAll(respImport.Body)
	_ = respImport.Body.Close()
	if respImport.StatusCode != 400 || !strings.Contains(string(bodyImport), "format") {
		t.Fatalf("paint import API: %d %s", respImport.StatusCode, bodyImport)
	}

	// 新接口要由 mod handler 注册；给空 items 应走业务校验返回 400，而不是路由 404。
	r3, _ := http.NewRequest("POST", base+"/api/fish/paint/zone-config", strings.NewReader(`{"loc":"test","items":[]}`))
	r3.Header.Set("Content-Type", "application/json")
	r3.Header.Set("Authorization", "Bearer "+login.Token)
	resp3, err := client.Do(r3)
	if err != nil {
		t.Fatal(err)
	}
	defer resp3.Body.Close()
	b3, _ := io.ReadAll(resp3.Body)
	if resp3.StatusCode != 400 || !strings.Contains(string(b3), "error") {
		t.Fatalf("zone-config API: %d %s", resp3.StatusCode, string(b3))
	}

	// 新增的开关/通用点位接口也要由 mod handler 注册。
	r4, _ := http.NewRequest("GET", base+"/api/fish/paint/global-zone-config?loc=test", nil)
	r4.Header.Set("Authorization", "Bearer "+login.Token)
	resp4, err := client.Do(r4)
	if err != nil {
		t.Fatal(err)
	}
	defer resp4.Body.Close()
	if resp4.StatusCode != 200 {
		b4, _ := io.ReadAll(resp4.Body)
		t.Fatalf("global-zone-config API: %d %s", resp4.StatusCode, string(b4))
	}
	r5, _ := http.NewRequest("POST", base+"/api/fish/paint/zone-enabled", strings.NewReader(`{"loc":"test"}`))
	r5.Header.Set("Content-Type", "application/json")
	r5.Header.Set("Authorization", "Bearer "+login.Token)
	resp5, err := client.Do(r5)
	if err != nil {
		t.Fatal(err)
	}
	defer resp5.Body.Close()
	b5, _ := io.ReadAll(resp5.Body)
	if resp5.StatusCode != 400 || !strings.Contains(string(b5), "error") {
		t.Fatalf("zone-enabled API: %d %s", resp5.StatusCode, string(b5))
	}

	// 饵落点查看是只读诊断接口；缺参数必须走 400，不能被 SPA 兜底成 200。
	r6, _ := http.NewRequest("GET", base+"/api/fish/bait-drop-weights?loc=test", nil)
	r6.Header.Set("Authorization", "Bearer "+login.Token)
	resp6, err := client.Do(r6)
	if err != nil {
		t.Fatal(err)
	}
	defer resp6.Body.Close()
	b6, _ := io.ReadAll(resp6.Body)
	if resp6.StatusCode != 400 || !strings.Contains(string(b6), "error") {
		t.Fatalf("bait-drop-weights API: %d %s", resp6.StatusCode, string(b6))
	}
}
