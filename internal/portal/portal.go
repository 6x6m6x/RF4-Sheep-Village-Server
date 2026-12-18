// Package portal serves the player page using the gateway's existing device identity.
package portal

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"database/sql"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"rf4server/internal/store"
)

// 头像文件与 URL 格式与 internal/admin/avatar.go 完全一致：两者共用同一
// avatars/ 目录和 profile.avatar 列，后台上传、玩家自助上传、游戏内资料卡
// 三处因此天然同步。
const avatarDir = "avatars"

var avatarExts = map[string]string{
	"image/png":  ".png",
	"image/jpeg": ".jpg",
	"image/webp": ".webp",
}

// 改名费用：1 金币 = 100（金币以百分位存储）。
const renameCostMinor int64 = 100

// 门户 ATM 汇率：1000 银币 = 1 金币，最小步长 10 银币 = 0.01 金币。
// 两种货币在 profile 表都以百分位存储，因此 10 银币 = 1000 minor，0.01 金币 = 1 minor。
const (
	atmRate         int64 = 1000
	atmStepSilver   int64 = 10
	atmMinorPerUnit int64 = 100
	atmCostMinor    int64 = 1000 // 10 银币 = 1000 silverMinor
	atmGainMinor    int64 = 1    // 0.01 金币 = 1 goldMinor
	// 无金币上限，单次可兑换量仅受当前银币余额约束。
)

//go:embed web
var assets embed.FS

type session struct {
	uid      int64
	username string
	host     string
	expires  time.Time
}

type Server struct {
	db       *store.DB
	baseURL  string // 头像等资源对外 URL 前缀（gateway login domain）
	mu       sync.Mutex
	sessions map[string]session
	mux      *http.ServeMux
}

// New 用账号密码识别玩家身份；不再按来源 IP 决定 UID。
// 账号与游戏登录共用 gw_account 表，由管理后台建号或个人中心自助注册。
func New(db *store.DB, baseURL ...string) *Server {
	base := ""
	if len(baseURL) > 0 {
		base = strings.TrimRight(baseURL[0], "/")
	}
	s := &Server{db: db, baseURL: base, sessions: map[string]session{}, mux: http.NewServeMux()}
	s.mux.HandleFunc("POST /portal/api/session", s.login)
	s.mux.HandleFunc("DELETE /portal/api/session", s.logout)
	s.mux.HandleFunc("POST /portal/api/register", s.register)
	s.mux.HandleFunc("POST /portal/api/password", s.changePassword)
	s.mux.HandleFunc("GET /portal/api/profile", s.profile)
	s.mux.HandleFunc("POST /portal/api/profile/name", s.rename)
	s.mux.HandleFunc("POST /portal/api/avatar", s.uploadAvatar)
	s.mux.HandleFunc("GET /avatars/", s.avatarFile)
	s.mux.HandleFunc("GET /portal/api/membership", s.membership)
	s.mux.HandleFunc("POST /portal/api/membership/purchase", s.purchase)
	s.mux.HandleFunc("POST /portal/api/exchange", s.exchangeSilver)
	// 我方定制：服务中心改名/头像（5000 金分）
	s.mux.HandleFunc("GET /portal/api/customize", s.customizeStatus)
	s.mux.HandleFunc("POST /portal/api/customize/name", s.customizeName)
	s.mux.HandleFunc("POST /portal/api/customize/avatar", s.customizeAvatar)
	s.mux.HandleFunc("/portal/api/", func(w http.ResponseWriter, r *http.Request) { fail(w, 404, "接口不存在") })

	// 客户端「注册 / 忘记密码」按钮跳转的是官网路径，而不是登录域名。
	// 这两个独立页复用个人中心的账号接口，hosts 把 rf4game.com 指到网关后即可命中。
	s.mux.HandleFunc("GET /portal/register", func(w http.ResponseWriter, r *http.Request) { s.servePage(w, "register.html") })
	s.mux.HandleFunc("GET /portal/password", func(w http.ResponseWriter, r *http.Request) { s.servePage(w, "password.html") })
	s.mux.HandleFunc("GET /cn", func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "/cn/", http.StatusFound) })
	s.mux.HandleFunc("GET /cn/", s.cnEntry)
	s.mux.HandleFunc("GET /cn/forgot/", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/portal/password", http.StatusFound)
	})

	files, _ := fs.Sub(assets, "web")
	s.mux.Handle("/portal/", http.StripPrefix("/portal/", http.FileServer(http.FS(files))))
	return s
}

// servePage 直接输出嵌入的个人中心页面，避免静态文件服务再拼一次路径。
func (s *Server) servePage(w http.ResponseWriter, name string) {
	data, err := assets.ReadFile("web/" + name)
	if err != nil {
		fail(w, 500, "页面读取失败")
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write(data)
}

// cnEntry 接住客户端的 https://rf4game.com/cn/#register。
// fragment 不会发到服务端，只能由页面脚本读取 location.hash 后分流。
func (s *Server) cnEntry(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = io.WriteString(w, `<!doctype html><html lang="zh-CN"><head><meta charset="utf-8"><title>正在打开个人中心…</title></head><body>正在打开个人中心…<script>`+
		`var h=location.hash||'';`+
		`location.replace(h.toLowerCase().indexOf('register')>=0?'/portal/register':'/portal/');`+
		`</script></body></html>`)
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "same-origin")
	if origin := r.Header.Get("Origin"); origin != "" {
		u, err := url.Parse(origin)
		if err != nil || u.Host != r.Host || (u.Scheme != "https" && u.Scheme != "http") {
			fail(w, 403, "请求来源无效")
			return
		}
	}
	s.mux.ServeHTTP(w, r)
}

func remoteHost(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}
func write(w http.ResponseWriter, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(value)
}
func fail(w http.ResponseWriter, code int, message string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": message})
}

// accountCredentials 是登录/注册/改密共用的账号密码请求体。
type accountCredentials struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

// badCredentials 与官服登录一致：未注册和密码错误不区分，避免账号枚举。
func badCredentials(w http.ResponseWriter) {
	fail(w, 401, "用户名或密码不正确")
}

// issueSession 为已校验的账号签发个人中心会话，顺带清理过期项并限制总量。
// 会话仍绑定来源 host：token 泄露到别的机器也不能用。
func (s *Server) issueSession(w http.ResponseWriter, r *http.Request, uid int64, username string) {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		fail(w, 500, "会话创建失败")
		return
	}
	token := hex.EncodeToString(b[:])
	s.mu.Lock()
	for key, value := range s.sessions {
		if !time.Now().Before(value.expires) {
			delete(s.sessions, key)
		}
	}
	if len(s.sessions) >= 1024 {
		s.mu.Unlock()
		fail(w, 503, "会话较多，请稍后重试")
		return
	}
	s.sessions[token] = session{uid: uid, username: username, host: remoteHost(r), expires: time.Now().Add(time.Hour)}
	s.mu.Unlock()
	write(w, map[string]any{"token": token, "userId": uid, "username": username})
}

// login 用账号密码登录个人中心；与游戏登录共用 accounts 表与 SHA-1 口径。
func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	var req accountCredentials
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	d.DisallowUnknownFields()
	if err := d.Decode(&req); err != nil {
		fail(w, 400, "登录参数无效")
		return
	}
	username := store.NormalizeUsername(req.Username)
	if username == "" || req.Password == "" {
		badCredentials(w)
		return
	}
	uid, passSHA1, ok, err := s.db.AccountLookup(r.Context(), username)
	if err != nil {
		fail(w, 500, "账号读取失败，请重试")
		return
	}
	if !ok || subtle.ConstantTimeCompare([]byte(passSHA1), []byte(store.PasswordSHA1(req.Password))) != 1 {
		badCredentials(w)
		return
	}
	if _, err := s.db.GetProfile(r.Context(), uid); err != nil {
		fail(w, 404, "角色档案不存在，请重新注册或从游戏创建角色")
		return
	}
	// 首次建档时用账号名初始化昵称；已存在则保留玩家改过的昵称。
	if err := s.db.EnsureProfileName(r.Context(), uid, username); err != nil {
		fail(w, 500, "初始化昵称失败，请重试")
		return
	}
	s.issueSession(w, r, uid, username)
}

// register 自助注册账号：校验复杂度、分配下一个 UID、建号并创建角色档案。
// 与管理后台建号共用同一张 accounts 表，不做自动登录以外的额外授权。
func (s *Server) register(w http.ResponseWriter, r *http.Request) {
	var req accountCredentials
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	d.DisallowUnknownFields()
	if err := d.Decode(&req); err != nil {
		fail(w, 400, "注册参数无效")
		return
	}
	username := store.NormalizeUsername(req.Username)
	if reason := validAccountName(username); reason != "" {
		fail(w, 400, reason)
		return
	}
	if err := store.ValidatePassword(req.Password); err != nil {
		fail(w, 400, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	uid, err := s.db.NextUseridSeq(ctx)
	if err != nil {
		fail(w, 500, "分配玩家编号失败，请重试")
		return
	}
	if err := s.db.AccountCreate(ctx, username, store.PasswordSHA1(req.Password), uid); err != nil {
		switch {
		case errors.Is(err, store.ErrAccountExists):
			fail(w, 409, "用户名已存在")
		case errors.Is(err, store.ErrUseridTaken):
			fail(w, 409, "玩家编号已被占用，请重试")
		default:
			fail(w, 500, "注册失败，请重试")
		}
		return
	}
	if err := s.db.EnsureProfileName(ctx, uid, username); err != nil {
		fail(w, 500, "创建角色档案失败，请重试")
		return
	}
	s.issueSession(w, r, uid, username)
}

// changePassword 校验旧密码后更新账号密码。必须已登录，且只能改自己账号。
func (s *Server) changePassword(w http.ResponseWriter, r *http.Request) {
	uid, ok := s.identity(w, r)
	if !ok {
		return
	}
	var req struct {
		OldPassword string `json:"oldPassword"`
		NewPassword string `json:"newPassword"`
	}
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	d.DisallowUnknownFields()
	if err := d.Decode(&req); err != nil {
		fail(w, 400, "改密参数无效")
		return
	}
	if err := store.ValidatePassword(req.NewPassword); err != nil {
		fail(w, 400, err.Error())
		return
	}
	// 昵称即登录名，改名后登录凭据会变：按 uid 实时取当前账号名，不用会话里的旧值。
	username := s.currentUsername(r.Context(), uid)
	storedUID, passSHA1, found, err := s.db.AccountLookup(r.Context(), username)
	if err != nil {
		fail(w, 500, "账号读取失败，请重试")
		return
	}
	if !found || storedUID != uid || subtle.ConstantTimeCompare([]byte(passSHA1), []byte(store.PasswordSHA1(req.OldPassword))) != 1 {
		badCredentials(w)
		return
	}
	if err := s.db.AccountSetPassword(r.Context(), username, store.PasswordSHA1(req.NewPassword)); err != nil {
		fail(w, 500, "密码修改失败，请重试")
		return
	}
	write(w, map[string]bool{"ok": true})
}

func (s *Server) identity(w http.ResponseWriter, r *http.Request) (int64, bool) {
	value, ok := s.authorizedSession(w, r)
	if !ok {
		return 0, false
	}
	return value.uid, true
}

// authorizedSession 校验会话（过期清理 + 绑定来源 host），返回完整会话信息。
func (s *Server) authorizedSession(w http.ResponseWriter, r *http.Request) (session, bool) {
	token := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	s.mu.Lock()
	value, ok := s.sessions[token]
	if ok && !time.Now().Before(value.expires) {
		delete(s.sessions, token)
		ok = false
	}
	s.mu.Unlock()
	if !ok || value.host != remoteHost(r) {
		fail(w, 401, "请重新进入当前设备的个人中心")
		return session{}, false
	}
	return value, true
}

// currentUsername 按 uid 从账号表取当前登录名。昵称即登录名，改名后必须实时读取。
func (s *Server) currentUsername(ctx context.Context, uid int64) string {
	var name string
	if err := s.db.SQL.QueryRowContext(ctx, `SELECT username FROM gw_account WHERE userid=?`, uid).Scan(&name); err != nil {
		return ""
	}
	return name
}

// sessionUsername 从会话取登录账号名；调用方须先通过 identity 鉴权。
func (s *Server) sessionUsername(r *http.Request) string {
	token := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	s.mu.Lock()
	username := s.sessions[token].username
	s.mu.Unlock()
	return username
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.identity(w, r); !ok {
		return
	}
	s.mu.Lock()
	delete(s.sessions, strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
	s.mu.Unlock()
	write(w, map[string]bool{"ok": true})
}

func (s *Server) profile(w http.ResponseWriter, r *http.Request) {
	uid, ok := s.identity(w, r)
	if !ok {
		return
	}
	p, err := s.db.GetProfile(r.Context(), uid)
	if err != nil {
		fail(w, 500, "角色资料未能读取，请重试")
		return
	}
	m := store.MembershipAt(p.Membership, p.MembershipExp, time.Now().Unix())
	var until any
	if m.ExpiresAt > 0 {
		until = m.ExpiresAt * 1000
	}
	// accountUsername 是登录凭据（session 里的账号名，只读）；nickname 是游戏内
	// 昵称（profile.name，可改名）。两者彻底分开，避免"改昵称=改账号"的错觉。
	accountUsername := s.currentUsername(r.Context(), uid)
	if accountUsername == "" {
		accountUsername = s.sessionUsername(r)
	}
	write(w, map[string]any{"userId": uid, "accountUsername": accountUsername, "username": p.Name, "nickname": p.Name, "avatar": p.Avatar, "level": p.Level, "stars": p.Stars, "region": p.Region, "premium": m.Active, "premiumUntil": until, "goldMinor": p.Gold, "silverMinor": p.Silver})
}

// validAccountName 返回空串表示合法。
// 昵称即登录名：注册、后台建号、两套改名入口统一走 store.ValidAccountName，
// 允许中文/空格/符号（只挡控制字符），长度上限与 profile.name 对齐为 24 字符。
func validAccountName(name string) string {
	return store.ValidAccountName(name)
}

func (s *Server) rename(w http.ResponseWriter, r *http.Request) {
	uid, ok := s.identity(w, r)
	if !ok {
		return
	}
	var req struct {
		Name string `json:"name"`
	}
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	d.DisallowUnknownFields()
	if err := d.Decode(&req); err != nil {
		fail(w, 400, "改名参数无效")
		return
	}
	name := strings.TrimSpace(req.Name)
	if reason := validAccountName(name); reason != "" {
		fail(w, 400, reason)
		return
	}
	// 改名收 1 金币（金币以百分位存储，1 金币 = 100），防止反复恶意改名。
	// 余额校验与扣款放在同一事务，避免并发绕过。
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	tx, err := s.db.SQL.BeginTx(ctx, &sql.TxOptions{})
	if err != nil {
		fail(w, 500, "改名事务失败，请重试")
		return
	}
	defer tx.Rollback()
	var gold int64
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE(gold,0) FROM profile WHERE uid=?`, uid).Scan(&gold); err != nil {
		fail(w, 500, "角色资料读取失败，请重试")
		return
	}
	if gold < renameCostMinor {
		fail(w, 400, "金币不足：改名需要 1 金币")
		return
	}
	// 昵称即登录名：同一事务同步 profile.name 与 gw_account.username，避免改完名旧名还能登录。
	if err := store.RenameAccountTx(ctx, tx, uid, name, time.Now().Unix()); err != nil {
		if errors.Is(err, store.ErrAccountExists) {
			fail(w, 409, "该昵称已被其他账号使用")
		} else {
			fail(w, 500, "改名保存失败，请重试")
		}
		return
	}
	if _, err := tx.ExecContext(ctx, `UPDATE profile SET gold=gold-? WHERE uid=?`, renameCostMinor, uid); err != nil {
		fail(w, 500, "改名保存失败，请重试")
		return
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO admin_queue(payload,created_ts) VALUES(?,?)`, fmt.Sprintf(`{"op":"refresh_player","uid":%d}`, uid), float64(time.Now().Unix())); err != nil {
		fail(w, 500, "改名保存失败，请重试")
		return
	}
	if err := tx.Commit(); err != nil {
		fail(w, 500, "改名保存失败，请重试")
		return
	}
	write(w, map[string]any{"ok": true, "name": name, "chargedGold": renameCostMinor})
}

// uploadAvatar 与后台 handlePlayerAvatarUpload 同构：嗅探真实类型、随机文件名、
// 临时文件 + rename 原子落盘，并把 /avatars/<name> 写入 profile.avatar。
func (s *Server) uploadAvatar(w http.ResponseWriter, r *http.Request) {
	uid, ok := s.identity(w, r)
	if !ok {
		return
	}
	if !s.db.HasAvatarColumn() {
		fail(w, 500, "数据库尚未升级到支持头像的版本")
		return
	}
	if err := r.ParseMultipartForm(8 << 20); err != nil {
		fail(w, 400, "头像文件过大或格式错误")
		return
	}
	f, header, err := r.FormFile("file")
	if err != nil {
		fail(w, 400, "缺少头像文件")
		return
	}
	defer f.Close()
	buf := make([]byte, 512)
	n, _ := io.ReadFull(f, buf)
	ext, ok := avatarExts[http.DetectContentType(buf[:n])]
	if !ok {
		fail(w, 400, "仅支持 PNG / JPEG / WebP")
		return
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		fail(w, 500, "读取头像失败")
		return
	}
	if err := os.MkdirAll(avatarDir, 0o755); err != nil {
		fail(w, 500, "创建头像目录失败")
		return
	}
	nonce := make([]byte, 4)
	_, _ = rand.Read(nonce)
	name := fmt.Sprintf("%d-%s%s", uid, hex.EncodeToString(nonce), ext)
	tmp := filepath.Join(avatarDir, name+".tmp")
	out, err := os.Create(tmp)
	if err != nil {
		fail(w, 500, "写入头像失败")
		return
	}
	if _, err := io.Copy(out, io.LimitReader(f, 8<<20)); err != nil {
		_ = out.Close()
		_ = os.Remove(tmp)
		fail(w, 500, "写入头像失败")
		return
	}
	_ = out.Close()
	final := filepath.Join(avatarDir, name)
	if err := os.Rename(tmp, final); err != nil {
		_ = os.Remove(tmp)
		fail(w, 500, "保存头像失败")
		return
	}
	url := "/avatars/" + name
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	if _, err := s.db.SQL.ExecContext(ctx, `UPDATE profile SET avatar=?, updated_ts=? WHERE uid=?`, url, float64(time.Now().Unix()), uid); err != nil {
		_ = os.Remove(final)
		fail(w, 500, "头像保存失败，请重试")
		return
	}
	_ = s.db.QueuePush(ctx, fmt.Sprintf(`{"op":"refresh_player","uid":%d}`, uid))
	write(w, map[string]any{"ok": true, "url": url, "name": header.Filename})
}

func (s *Server) avatarFile(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimPrefix(r.URL.Path, "/avatars/")
	if name == "" || strings.ContainsAny(name, "/\\") || name != filepath.Base(name) {
		http.NotFound(w, r)
		return
	}
	switch strings.ToLower(filepath.Ext(name)) {
	case ".png", ".jpg", ".webp":
	default:
		http.NotFound(w, r)
		return
	}
	http.ServeFile(w, r, filepath.Join(avatarDir, name))
}

func (s *Server) membership(w http.ResponseWriter, r *http.Request) {
	uid, ok := s.identity(w, r)
	if !ok {
		return
	}
	state, err := s.db.GetMembershipStatus(r.Context(), uid, time.Now().Unix())
	if err != nil {
		fail(w, 500, "会员状态未能读取，请重试")
		return
	}
	write(w, state)
}

func (s *Server) purchase(w http.ResponseWriter, r *http.Request) {
	uid, ok := s.identity(w, r)
	if !ok {
		return
	}
	var req struct {
		PlanID    string `json:"planID"`
		RequestID string `json:"requestID"`
	}
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024))
	d.DisallowUnknownFields()
	if err := d.Decode(&req); err != nil {
		fail(w, 400, "购买参数无效")
		return
	}
	purchase, err := s.db.PurchaseMembership(r.Context(), uid, req.PlanID, req.RequestID, time.Now().Unix())
	if err != nil {
		var business *store.MembershipError
		if errors.As(err, &business) {
			fail(w, 400, business.Message)
		} else {
			fail(w, 500, "购买未能确认，请重试本次订单")
		}
		return
	}
	state, err := s.db.GetMembershipStatus(r.Context(), uid, time.Now().Unix())
	if err != nil {
		fail(w, 500, "购买已保存，请重试本次订单查询结果")
		return
	}
	write(w, map[string]any{"membership": state.Membership, "balance": state.Balance, "plans": state.Plans, "purchase": purchase})
}

// atmExchange 把当前角色的银币按 1000:1 换成金币。
// 请求里的 silver 是玩家界面看到的银币整数；不足 1000 的余数不参与兑换，也不会被扣除。
func (s *Server) exchangeSilver(w http.ResponseWriter, r *http.Request) {
	uid, ok := s.identity(w, r)
	if !ok {
		return
	}
	var req struct {
		Units     int64  `json:"units"`     // 兑换份数，每份 100 金分
		RequestID string `json:"requestID"` // 幂等标识（客户端生成）
	}
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024))
	d.DisallowUnknownFields()
	if err := d.Decode(&req); err != nil {
		fail(w, 400, "兑换参数无效")
		return
	}
	result, err := s.db.PortalSilverToGold(r.Context(), uid, req.Units, time.Now().Unix())
	if err != nil {
		fail(w, 400, err.Error())
		return
	}
	write(w, map[string]any{"exchange": result})
}
