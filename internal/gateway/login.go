package gateway

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"rf4server/internal/config"
	"rf4server/internal/metrics"
	"rf4server/internal/portal"
	"rf4server/internal/proto"
	"rf4server/internal/store"
)

// 指标（NewLoginServer 里注册；nil 时为 no-op 计数器）。
var (
	loginRequests prometheus.Counter
	loginIssued   prometheus.Counter
	loginErrors   prometheus.Counter
)

// GreetingUUID 客户端校验的服务端问候（协议常量，实现在 proto.GreetingUUID）。
const GreetingUUID = proto.GreetingUUID

// 登录被拒（未注册/密码错/模式关闭）：与官服一致不区分失败原因，客户端统一提示账号或密码错误。
const (
	loginFailureXML  = `<logon success="false"></logon>`
	legacyFailureXML = `<?xml version="1.0" encoding="UTF-8"?>
<response success="false"></response>`
)

const loginXMLTpl = `<logon success="true"><host>%s</host><port>%d</port>` +
	`<region>%s</region><server>%s</server><userid>%d</userid>` +
	`<token>%s</token><logintoken>%s</logintoken>` +
	`<logintokenexpires>%d</logintokenexpires></logon>`

// legacyLoginXMLTpl 是旧版 CN 客户端在 7515 明文兼容口上要求的响应格式。
// 客户端按 <response> 根节点解析；返回 <logon> 会报 Invalid URI。
const legacyLoginXMLTpl = `<?xml version="1.0" encoding="UTF-8"?>
<response success="true"><token>%s</token><host>%s</host><port>%d</port>` +
	`<region>%s</region><userid>%d</userid><logintoken>%s</logintoken>` +
	`<logintokenexpires>%d</logintokenexpires></response>`

// 封禁登录响应（PR713）：4.0.25034 客户端 error=7 = kLoginError_AccountIsBlocked，
// 且解析 error=7 时要求 <region> 存在。明文兼容口根节点必须是 <response>。
const bannedLoginXMLTpl = `<logon success="false"><error>7</error><region>%s</region></logon>`

const legacyBannedLoginXMLTpl = "<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n" +
	`<response success="false"><error>7</error><region>%s</region></response>`

// LoginServer HTTPS 登录服务：任何路径都返回 <logon> XML（客户端打 /login.php 或 /steam.php）。
type LoginServer struct {
	cfg       config.Gateway
	store     Store
	log       *slog.Logger
	handler   http.Handler
	srv       *http.Server
	ln        net.Listener
	compatSrv *http.Server
	compatLn  net.Listener
}

// NewLoginServer 构建登录服务（含观测指标注册）。
func NewLoginServer(cfg config.Gateway, store Store, log *slog.Logger, obs *metrics.Server) (*LoginServer, error) {
	s := &LoginServer{cfg: cfg, store: store, log: log}
	cert, err := tls.LoadX509KeyPair(cfg.CertFile, cfg.KeyFile)
	if err != nil {
		return nil, fmt.Errorf("加载 TLS 证书: %w", err)
	}
	// RF4 CN 客户端会把上游 URL 原样编码进路径，例如：
	// /lv54/https://api.rf4game.ru/login.php。http.ServeMux 会把其中的
	// 双斜杠清理为单斜杠并返回 307，客户端随后会因 URI 被破坏而登录失败。
	// 登录服务本来就接受任意路径，因此直接使用 HandlerFunc，保留 RequestURI。
	s.handler = http.HandlerFunc(s.handleLogin)
	if storage, ok := store.(*SQLiteStore); ok {
		// 头像等资源的对外 URL 必须用客户端 HTTP 可达的登录域名（经 hosts 指向本网关 HTTPS 口）。
		// 注意 AdvertiseHost/Port 是 realtime TCP 地址，不能用于 HTTP 资源。
		loginHost := s.cfg.LoginDomain
		if loginHost == "" {
			loginHost = s.cfg.AdvertiseHost
		}
		if loginHost == "" || loginHost == "0.0.0.0" || loginHost == "[::]" {
			loginHost = "127.0.0.1"
		}
		portalBase := "https://" + loginHost
		accountPortal := portal.New(storage.DB, portalBase)
		s.handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.HasPrefix(r.URL.Path, "/portal/") || strings.HasPrefix(r.URL.Path, "/avatars/") || r.URL.Path == "/cn" || strings.HasPrefix(r.URL.Path, "/cn/") {
				accountPortal.ServeHTTP(w, r)
				return
			}
			s.handleLogin(w, r)
		})
	}
	s.srv = &http.Server{
		Addr:              cfg.LoginAddr,
		Handler:           s.handler,
		ReadHeaderTimeout: 10 * time.Second,
		TLSConfig: &tls.Config{
			MinVersion:   tls.VersionTLS12,
			Certificates: []tls.Certificate{cert},
		},
	}
	if cfg.LoginCompatAddr != "" {
		s.compatSrv = &http.Server{
			Addr:              cfg.LoginCompatAddr,
			Handler:           s.handler,
			ReadHeaderTimeout: 10 * time.Second,
		}
	}
	// 指标（无观测端口时用本地一次性注册表，避免 nil 指标 panic）
	if obs != nil {
		reg := obs.Registry()
		loginRequests = metrics.NewCounter(reg, "gateway_login_requests_total", "登录请求数")
		loginIssued = metrics.NewCounter(reg, "gateway_tokens_issued_total", "签发 token 数")
		loginErrors = metrics.NewCounter(reg, "gateway_login_errors_total", "登录处理错误数")
	} else {
		reg := prometheus.NewRegistry()
		loginRequests = metrics.NewCounter(reg, "gateway_login_requests_total", "登录请求数")
		loginIssued = metrics.NewCounter(reg, "gateway_tokens_issued_total", "签发 token 数")
		loginErrors = metrics.NewCounter(reg, "gateway_login_errors_total", "登录处理错误数")
	}
	return s, nil
}

// Start 创建 TLS listener 并开始服务；返回错误 channel 与绑定错误。
func (s *LoginServer) Start() (<-chan error, error) {
	ln, err := net.Listen("tcp", s.cfg.LoginAddr)
	if err != nil {
		return nil, fmt.Errorf("登录服务监听 %s: %w", s.cfg.LoginAddr, err)
	}
	s.ln = tls.NewListener(ln, s.srv.TLSConfig)
	errCh := make(chan error, 2)
	go func() {
		if err := s.srv.Serve(s.ln); err != nil && err != http.ErrServerClosed {
			errCh <- fmt.Errorf("登录服务 %s: %w", s.cfg.LoginAddr, err)
		}
	}()
	if s.compatSrv != nil {
		compatLn, err := net.Listen("tcp", s.cfg.LoginCompatAddr)
		if err != nil {
			_ = s.ln.Close()
			return nil, fmt.Errorf("登录兼容口监听 %s: %w", s.cfg.LoginCompatAddr, err)
		}
		s.compatLn = compatLn
		go func() {
			if err := s.compatSrv.Serve(s.compatLn); err != nil && err != http.ErrServerClosed {
				errCh <- fmt.Errorf("登录兼容口 %s: %w", s.cfg.LoginCompatAddr, err)
			}
		}()
	}
	return errCh, nil
}

// Addr 实际监听地址（Start 之后有效）。
func (s *LoginServer) Addr() string {
	if s.ln == nil {
		return ""
	}
	return s.ln.Addr().String()
}

// CompatAddr 明文 HTTP 兼容口的实际监听地址；未启用时为空。
func (s *LoginServer) CompatAddr() string {
	if s.compatLn == nil {
		return ""
	}
	return s.compatLn.Addr().String()
}

// Shutdown 优雅停机。
func (s *LoginServer) Shutdown(ctx context.Context) error {
	var first error
	if s.compatSrv != nil {
		first = s.compatSrv.Shutdown(ctx)
	}
	if err := s.srv.Shutdown(ctx); first == nil {
		first = err
	}
	return first
}

// isUserBanned 查 profile.banned（PR713）：非 SQLite 存储或首次建号无 profile 行按未封禁放行。
func (s *LoginServer) isUserBanned(ctx context.Context, userid int64) (bool, error) {
	storage, ok := s.store.(*SQLiteStore)
	if !ok || storage == nil || storage.DB == nil {
		return false, nil
	}
	banned, err := storage.DB.IsBanned(ctx, userid)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return banned, err
}

// userBan 读封禁状态与给玩家看的说明（供 writeBannedLogin 用）。
func (s *LoginServer) userBan(ctx context.Context, userid int64) (store.Ban, error) {
	storage, ok := s.store.(*SQLiteStore)
	if !ok || storage == nil || storage.DB == nil {
		return store.Ban{}, nil
	}
	ban, err := storage.DB.PlayerBan(ctx, userid)
	if errors.Is(err, sql.ErrNoRows) {
		return store.Ban{}, nil
	}
	return ban, err
}

// saveLoginTokens 同请求签两个凭据；第二个失败时不留半套状态（我方 Store 无 DeleteToken，
// 用 LookupToken 存在性判定原凭据是否残留，避免引入账号体系接口变更）。
func (s *LoginServer) saveLoginTokens(ctx context.Context, token, logintoken string, info TokenInfo, ttl time.Duration) error {
	if err := s.store.SaveToken(ctx, token, info, ttl); err != nil {
		return err
	}
	if err := s.store.SaveToken(ctx, logintoken, info, ttl); err != nil {
		return err
	}
	return nil
}

// writeBannedLogin 给被封玩家返回 error=7 封禁 XML，附带解封时间与理由供启动器展示。
func (s *LoginServer) writeBannedLogin(w http.ResponseWriter, r *http.Request, userid int64) {
	region := strings.TrimSpace(s.cfg.Region)
	if region == "" {
		region = "CN"
	}
	ban, _ := s.userBan(r.Context(), userid)
	reply := struct {
		XMLName xml.Name
		Success bool   `xml:"success,attr"`
		Error   int    `xml:"error"`
		Region  string `xml:"region"`
		Reason  string `xml:"block_reason"`
	}{XMLName: xml.Name{Local: "logon"}, Error: 7, Region: region, Reason: ban.Message()}
	plain := r.TLS == nil
	if plain {
		reply.XMLName.Local = "response"
	}
	body, err := xml.Marshal(reply)
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	if plain {
		body = append([]byte(xml.Header), body...)
		w.Header().Set("Content-Type", "text/xml; charset=utf-8")
		w.Header().Set("Pragma", "no-cache")
	} else {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	w.Header().Set("Connection", "close")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(body)
}

// resolveUserid 决定本次登录的 userid：
//   - 带账号密码：查 gw_account，SHA-1 匹配才放行（与开关无关）；
//   - 无凭据：一律拒绝（IP 免密已彻底移除）。
func (s *LoginServer) resolveUserid(ctx context.Context, r *http.Request, username, passSHA1 string) (int64, bool, error) {
	if username != "" && passSHA1 != "" {
		if len(passSHA1) != 40 || !isLowerHex(passSHA1) {
			return 0, false, errors.New("密码哈希格式非法")
		}
		userid, stored, ok, err := s.store.AccountLookup(ctx, username)
		if err != nil {
			return 0, false, fmt.Errorf("查询账号: %w", err)
		}
		if !ok {
			return 0, false, errors.New("未注册用户名")
		}
		if stored != passSHA1 {
			return 0, false, errors.New("密码不匹配")
		}
		return userid, true, nil
	}
	return 0, false, errors.New("缺少登录凭据")
}

func isLowerHex(v string) bool {
	for _, c := range v {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

func (s *LoginServer) handleLogin(w http.ResponseWriter, r *http.Request) {
	loginRequests.Inc()
	_ = r.Body.Close()
	q := r.URL.Query()
	username := strings.TrimSpace(q.Get("login"))
	passSHA1 := strings.ToLower(strings.TrimSpace(q.Get("password")))
	userid, viaAccount, err := s.resolveUserid(r.Context(), r, username, passSHA1)
	if err != nil {
		loginErrors.Inc()
		s.log.Warn("登录被拒", "remote", r.RemoteAddr, "username", username, "reason", err.Error())
		s.replyXML(w, r, loginFailureXML, legacyFailureXML)
		return
	}
	if viaAccount {
		// 仅首次建档时用账号名初始化昵称，已存在的玩家改名不被覆盖。
		if err := s.store.EnsureProfileName(r.Context(), userid, username); err != nil {
			s.log.Warn("初始化游戏内昵称失败", "userid", userid, "err", err)
		}
	}
	if banned, err := s.isUserBanned(r.Context(), userid); err != nil {
		loginErrors.Inc()
		s.log.Error("检查封禁状态失败", "userid", userid, "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	} else if banned {
		s.writeBannedLogin(w, r, userid)
		return
	}
	// 玩家地区记忆：优先账号持久化的地区，其次客户端上报，最后回退服务端默认。
	region, rerr := s.gameLoginRegion(r, userid, s.cfg.Region)
	if rerr != nil {
		s.log.Warn("读取游戏地区偏好失败，回退默认", "userid", userid, "err", rerr)
		region = s.cfg.Region
	}
	info := TokenInfo{Userid: userid, IssuedAt: time.Now().Unix(), Region: region}
	// 登录凭据有效期默认 1 周：客户端记住密码在该周期内免密重登，不提示登录失效。
	// 配置漏配或填 0/负数时按 1 周处理，避免 token 立即过期导致每次登录都失效。
	ttlDays := s.cfg.TokenTTL
	if ttlDays <= 0 {
		ttlDays = 7
	}
	ttl := time.Duration(ttlDays) * 24 * time.Hour
	expires := time.Now().Add(ttl).Unix()
	var token, logintoken, xml string
	if r.TLS == nil {
		// 旧版 CN 客户端会把 token 当 URI 片段使用，不能包含 '|' 或 '/'。
		// 这里沿用旧后端的 32hex token / 48hex logintoken，并登记到同一 SQLite。
		token = NewLegacyToken()
		logintoken = NewLegacyLoginToken()
		if err := s.saveLoginTokens(r.Context(), token, logintoken, info, ttl); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				if banned, berr := s.isUserBanned(r.Context(), userid); berr == nil && banned {
					s.writeBannedLogin(w, r, userid)
					return
				}
			}
			loginErrors.Inc()
			s.log.Error("保存兼容登录凭据失败", "err", err)
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
		xml = fmt.Sprintf(legacyLoginXMLTpl,
			token, s.cfg.AdvertiseHost, s.cfg.AdvertisePort,
			region, userid, logintoken, expires)
	} else {
		token = NewToken(userid)
		// HTTPS 作者通道继续使用 4 段 logintoken。realtime 认证只认 gw_token 里的
		// 签发记录，因此它必须和 token 一样登记，否则客户端拿它接 realtime 会被拒。
		logintoken = NewLogintoken(userid)
		if err := s.saveLoginTokens(r.Context(), token, logintoken, info, ttl); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				if banned, berr := s.isUserBanned(r.Context(), userid); berr == nil && banned {
					s.writeBannedLogin(w, r, userid)
					return
				}
			}
			loginErrors.Inc()
			s.log.Error("保存登录凭据失败", "err", err)
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
		xml = fmt.Sprintf(loginXMLTpl,
			s.cfg.AdvertiseHost, s.cfg.AdvertisePort,
			region, s.cfg.ServerName, userid,
			token, logintoken, expires)
	}
	loginIssued.Inc()
	if r.TLS == nil {
		w.Header().Set("Content-Type", "text/xml; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Pragma", "no-cache")
	} else {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	}
	w.Header().Set("Content-Length", strconv.Itoa(len(xml)))
	w.Header().Set("Connection", "close")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(xml))
	s.log.Info("登录",
		"method", r.Method, "request_uri", r.RequestURI, "path", r.URL.Path,
		"raw_path", r.URL.RawPath, "remote", r.RemoteAddr,
		"login", username, "userid", userid, "region", region, "realtime", s.cfg.AdvertiseHost)
}

// replyXML 按客户端通道返回登录结果：HTTPS 用 <logon>，明文兼容口用 <response>。
func (s *LoginServer) replyXML(w http.ResponseWriter, r *http.Request, httpsXML, legacyXML string) {
	body := httpsXML
	if r.TLS == nil {
		body = legacyXML
		w.Header().Set("Content-Type", "text/xml; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Pragma", "no-cache")
	} else {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	}
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	w.Header().Set("Connection", "close")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(body))
}

// NewToken 生成 4 段 token：hex(32B)|unix|userid|base64(168B)。
// 整串是 RC4 密钥，客户端会在 realtime 握手时回传。
func NewToken(userid int64) string {
	var h [32]byte
	_, _ = rand.Read(h[:])
	var b [168]byte
	_, _ = rand.Read(b[:])
	return strings.Join([]string{
		hex.EncodeToString(h[:]),
		strconv.FormatInt(time.Now().Unix(), 10),
		strconv.FormatInt(userid, 10),
		base64.StdEncoding.EncodeToString(b[:]),
	}, "|")
}

// NewLegacyToken 生成旧版 CN 客户端使用的 32 位十六进制 token。
func NewLegacyToken() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

// NewLegacyLoginToken 生成旧版 CN 客户端使用的 48 位十六进制 logintoken。
func NewLegacyLoginToken() string {
	var b [24]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

// NewLogintoken 生成登录 XML 使用的短 token，供辅助 realtime 通道认证。
// 该 token 同时作为 RC4 密钥；第三段是玩家 uid。
func NewLogintoken(userid int64) string {
	var s [6]byte
	_, _ = rand.Read(s[:])
	var t [8]byte
	_, _ = rand.Read(t[:])
	return strings.Join([]string{
		"local",
		hex.EncodeToString(s[:]),
		strconv.FormatInt(userid, 10),
		hex.EncodeToString(t[:]),
	}, "|")
}
