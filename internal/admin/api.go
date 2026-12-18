// Package admin —— Web 管理后台：JWT 认证 + REST API + 内嵌 SPA。
//
// 全部变更操作写 audit_log；需要在线推送或走游戏域事务的指令写入共享
// SQLite admin_queue，由 gameserver 执行。
package admin

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/golang-jwt/jwt/v5"

	"rf4server"
	"rf4server/internal/config"
	"rf4server/internal/gameserver"
	"rf4server/internal/logging"
	"rf4server/internal/store"
)

// Server 管理后台。
type Server struct {
	cfg    config.Admin
	db     *store.DB
	log    *plog
	jwtKey []byte
	mux    *http.ServeMux
	srv    *http.Server
	ln     net.Listener

	// 会话计数（由 gameserver 统计写入共享 KV；这里只读展示）
	sessionCount atomic.Int64

	// 版本更新检测结果（由 launcher 注入；nil = 尚未检测）
	updateInfo atomic.Pointer[UpdateInfo]

	// 发布包根目录的「发布说明.md」；为空时按工作目录 / 可执行文件位置查找。
	releaseNotesPath string

	// 可选图标包按 Server 实例缓存；缺包或坏包保持 404 降级。
	icons iconArchive

	// 内嵌前端根；handleIndexPage 用它渲染语言页面壳（i18n）。
	webFS fs.FS

	// deleteWait 是删除玩家档案后等待 gameserver 确认的最长时间；
	// 测试里可设为 0，生产走 NewServer 的默认值。
	deleteWait time.Duration
}

type plog struct{ l logger }

type logger interface {
	Info(string, ...any)
	Warn(string, ...any)
	Error(string, ...any)
}

const releaseNotesFilename = "发布说明.md"

// NewServer 构建管理后台（webFS 为内嵌前端，nil 时只有 API）。
// 运行时指令写入共享 SQLite 队列，由 gameserver 轮询消费。
func NewServer(cfg config.Admin, db *store.DB, log logger, webFS fs.FS) *Server {
	s := &Server{cfg: cfg, db: db, log: &plog{l: log}, jwtKey: []byte(cfg.JWTSecret), webFS: webFS,
		deleteWait: 6 * time.Second}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/login", s.handleLogin)

	auth := func(h http.HandlerFunc) http.HandlerFunc {
		return s.withAuth(h)
	}
	mux.HandleFunc("GET /api/me", auth(s.handleMe))
	mux.HandleFunc("GET /api/dashboard", s.withOptionalAuth(s.handleDashboard)) // 匿名只给健康状态，登录后才给运行态统计
	mux.HandleFunc("GET /api/tunables", s.handleTunableList)                    // 匿名只读：不登录也能看
	mux.HandleFunc("POST /api/tunables", auth(s.handleTunableSet))
	mux.HandleFunc("POST /api/skill_gain_mode", auth(s.handleSkillGainModeSet))
	mux.HandleFunc("POST /api/fish_tv_test", auth(s.handleFishTVTest))
	mux.HandleFunc("POST /api/players/say", auth(s.handlePlayerSay))
	mux.HandleFunc("GET /api/players", auth(s.handlePlayers))
	mux.HandleFunc("GET /api/players/detail", auth(s.handlePlayerDetail))
	mux.HandleFunc("POST /api/players/update", auth(s.handlePlayerUpdate))
	mux.HandleFunc("GET /api/players/records", auth(s.handlePlayerRecords))
	mux.HandleFunc("POST /api/players/records", auth(s.handlePlayerRecordsSave))
	mux.HandleFunc("POST /api/players/avatar", auth(s.handlePlayerAvatarUpload))
	// IP 绑定 / 彻底删除（实现见 features_extra.go）。
	mux.HandleFunc("GET /api/players/ip-bindings", auth(s.handleIPBindingsList))
	mux.HandleFunc("POST /api/players/ip-binding", auth(s.handleIPBindingSet))
	mux.HandleFunc("POST /api/players/delete", auth(s.handlePlayerDeleteV2))
	mux.HandleFunc("GET /avatars/", s.handleAvatarFile)
	mux.HandleFunc("POST /api/players/membership", auth(s.handlePlayerMembership))
	mux.HandleFunc("POST /api/players/grant", auth(s.handleGrantItem))
	mux.HandleFunc("POST /api/players/items/delete", auth(s.handlePlayerItemDelete))
	mux.HandleFunc("POST /api/players/items/quantity", auth(s.handlePlayerItemQuantity))
	mux.HandleFunc("POST /api/players/mail/delete", auth(s.handlePlayerMailDelete))
	mux.HandleFunc("POST /api/players/keepnet/add", auth(s.handlePlayerKeepnetAdd))
	mux.HandleFunc("POST /api/players/keepnet/delete", auth(s.handlePlayerKeepnetDelete))
	mux.HandleFunc("POST /api/players/skills/update", auth(s.handlePlayerSkillUpdate))
	mux.HandleFunc("POST /api/players/skills/points", auth(s.handlePlayerSkillPoints))
	mux.HandleFunc("POST /api/players/kick", auth(s.handleKick))
	mux.HandleFunc("POST /api/players/happy-hour/reset", auth(s.handleHappyHourReset))
	mux.HandleFunc("POST /api/players/ban", auth(s.handleBan))
	// 用户管理（玩家登录账号：个人中心注册与后台建号共用 gw_account）
	mux.HandleFunc("GET /api/accounts", auth(s.handleAccountList))
	mux.HandleFunc("POST /api/accounts", auth(s.handleAccountCreate))
	mux.HandleFunc("POST /api/accounts/update", auth(s.handleAccountUpdate))
	mux.HandleFunc("POST /api/accounts/delete", auth(s.handleAccountDelete))
	mux.HandleFunc("GET /api/accounts/logs", auth(s.handleAccountLogs))
	mux.HandleFunc("POST /api/players/achievements/complete", auth(s.handleCompleteAllAchievements))
	mux.HandleFunc("POST /api/players/qualifications/complete", auth(s.handleCompleteAllQualifications))
	mux.HandleFunc("GET /api/reward-trophies", auth(s.handleRewardTrophyCatalog))
	mux.HandleFunc("POST /api/players/reward-trophies", auth(s.handleGrantRewardTrophies))
	mux.HandleFunc("POST /api/players/cards/grant-all", auth(s.handleGrantAllCards))
	mux.HandleFunc("POST /api/players/cards/cleanup-invalid", auth(s.handleCleanupInvalidCards))
	mux.HandleFunc("POST /api/players/qual-title", auth(s.handleSetQualTitle))
	mux.HandleFunc("GET /api/catalog/items", s.handleCatalogItems)   // 匿名只读：不登录也能看
	mux.HandleFunc("GET /api/catalog/groups", s.handleCatalogGroups) // 匿名只读：不登录也能看
	mux.HandleFunc("GET /api/stores", s.handleStores)                // 匿名只读：不登录也能看
	mux.HandleFunc("GET /api/stores/items", s.handleStoreItems)      // 匿名只读：不登录也能看
	mux.HandleFunc("POST /api/stores/items/update", auth(s.handleStoreItemUpdate))
	mux.HandleFunc("POST /api/stores/items/reset", auth(s.handleStoreItemReset))
	mux.HandleFunc("POST /api/stores/items/sync", auth(s.handleStoreItemsSync))
	mux.HandleFunc("GET /api/fish/areas", s.handleFishAreas)   // 匿名只读：不登录也能看
	mux.HandleFunc("GET /api/fish/config", s.handleFishConfig) // 匿名只读：不登录也能看
	mux.HandleFunc("POST /api/fish/config", auth(s.handleFishConfigSave))
	mux.HandleFunc("POST /api/fish/config/reset", auth(s.handleFishConfigReset))
	mux.HandleFunc("GET /api/fish/pool", s.handleFishPool)           // 匿名只读：不登录也能看
	mux.HandleFunc("GET /api/fish/spawn_mode", s.handleSpawnModeGet) // 匿名只读：不登录也能看
	mux.HandleFunc("POST /api/fish/spawn_mode", auth(s.handleSpawnModeSet))
	mux.HandleFunc("GET /api/fish/bite_mode", s.handleBiteModeGet) // 匿名只读：不登录也能看
	mux.HandleFunc("POST /api/fish/bite_mode", auth(s.handleBiteModeSet))
	mux.HandleFunc("GET /api/weather/maps", s.handleWeatherMapList) // 匿名只读
	mux.HandleFunc("PUT /api/weather/control", auth(s.handleWeatherControlSave))
	mux.HandleFunc("DELETE /api/weather/control", auth(s.handleWeatherControlReset))
	// 升级经验曲线（全局运营配置）
	mux.HandleFunc("GET /api/levelxp/list", s.handleLevelXPList) // 匿名只读
	mux.HandleFunc("PUT /api/levelxp/config", auth(s.handleLevelXPSave))
	mux.HandleFunc("DELETE /api/levelxp/config", auth(s.handleLevelXPReset))
	mux.HandleFunc("GET /api/hooks/profiles", s.handleHookProfiles) // 匿名只读：不登录也能看
	mux.HandleFunc("POST /api/hooks/profiles", auth(s.handleHookProfileSave))
	mux.HandleFunc("GET /api/bait/prefs", s.handleBaitPrefs)           // 匿名只读：不登录也能看
	mux.HandleFunc("GET /api/bait/items", s.handleBaitItems)           // 匿名只读：不登录也能看
	mux.HandleFunc("GET /api/bait/categories", s.handleBaitCategories) // 匿名只读：不登录也能看
	mux.HandleFunc("PUT /api/bait/rules", auth(s.handleBaitRuleSave))
	mux.HandleFunc("POST /api/bait/rules/reset", auth(s.handleBaitRuleReset))
	mux.HandleFunc("GET /api/fish/sea-now", s.handleFishSeaNow)                // 匿名只读：不登录也能看
	mux.HandleFunc("GET /api/fish/sea-zone-latest", s.handleFishSeaZoneLatest) // 匿名只读：不登录也能看
	mux.HandleFunc("GET /api/fish/sea-zones", s.handleFishSeaZones)            // 匿名只读：不登录也能看
	mux.HandleFunc("GET /api/fish/zones", s.handleFishZones)                   // 匿名只读：不登录也能看
	mux.HandleFunc("POST /api/fish/zones", auth(s.handleFishZoneSave))
	mux.HandleFunc("POST /api/fish/zones/delete", auth(s.handleFishZoneDelete))
	mux.HandleFunc("POST /api/mail/send", auth(s.handleMailSend))
	// 邮件模板（实现见 features_extra.go）。
	mux.HandleFunc("GET /api/mail/templates", auth(s.handleMailTemplateList))
	mux.HandleFunc("POST /api/mail/template/save", auth(s.handleMailTemplateSave))
	mux.HandleFunc("POST /api/mail/template/delete", auth(s.handleMailTemplateDelete))
	mux.HandleFunc("GET /api/cafe/config", auth(s.handleCafeConfig))
	mux.HandleFunc("POST /api/cafe/band", auth(s.handleCafeBandSet))
	mux.HandleFunc("GET /api/cafe/fish/search", auth(s.handleCafeFishSearch))
	mux.HandleFunc("POST /api/cafe/blacklist/add", auth(s.handleCafeBlacklistAdd))
	mux.HandleFunc("POST /api/cafe/blacklist/remove", auth(s.handleCafeBlacklistRemove))
	// 消耗品效果编辑（酒类/饮料/食品 + 自定义鱼口/奖杯效果）。
	mux.HandleFunc("GET /api/consumable/effects", auth(s.handleConsumableEffectList))
	mux.HandleFunc("PUT /api/consumable/effects", auth(s.handleConsumableEffectSave))
	mux.HandleFunc("DELETE /api/consumable/effects", auth(s.handleConsumableEffectReset))
	mux.HandleFunc("PUT /api/consumable/settings", auth(s.handleConsumableEffectSettingsSave))
	mux.HandleFunc("POST /api/cafe/giant-subsidy-blacklist/add", auth(s.handleCafeGiantSubsidyBlacklistAdd))
	mux.HandleFunc("POST /api/cafe/giant-subsidy-blacklist/remove", auth(s.handleCafeGiantSubsidyBlacklistRemove))
	mux.HandleFunc("POST /api/cafe/slot-mix", auth(s.handleCafeSlotMixSet))
	mux.HandleFunc("POST /api/cafe/subsidy", auth(s.handleCafeSubsidySet))
	mux.HandleFunc("POST /api/cafe/quantity", auth(s.handleCafeQuantitySet))
	mux.HandleFunc("POST /api/cafe/period", auth(s.handleCafePeriodSet))
	mux.HandleFunc("GET /api/cafe/pool", auth(s.handleCafePool))
	mux.HandleFunc("POST /api/cafe/pool/regenerate", auth(s.handleCafePoolRegenerate))
	mux.HandleFunc("POST /api/cafe/orders/clear", auth(s.handleCafeOrdersClear))
	mux.HandleFunc("GET /api/audit", auth(s.handleAudit))          // 含管理员账号与操作明细，必须登录（上游安全修复）
	mux.HandleFunc("GET /api/about", s.handleAbout)                // 匿名只读：不登录也能看
	mux.HandleFunc("GET /api/release-notes", s.handleReleaseNotes) // 匿名只读：不登录也能看

	// 纸地图贴图运行时加载（素材不入仓库，见 paper_maps.go）：
	// 先于 SPA FileServer 注册，web/ 内已不再内嵌 maps 目录。
	mux.Handle("GET /maps/", http.HandlerFunc(s.handleMapTextures))
	// 物品与鱼种图标同理由 ref/ 运行时加载（见 item_icons.go）。
	mux.Handle("GET /icons/", http.HandlerFunc(s.handleIcons))
	if webFS != nil {
		// 页面壳按语言改写（?lang= / cookie lang / Accept-Language），其余静态资源照旧。
		mux.HandleFunc("GET /{$}", s.handleIndexPage)
		mux.HandleFunc("GET /index.html", s.handleIndexPage)
		mux.Handle("/", http.FileServer(http.FS(webFS)))
	}
	s.mux = mux
	s.srv = &http.Server{Addr: cfg.HTTPAddr, Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	return s
}

// Handler 返回管理后台路由，供统一入口直接挂载；不依赖独立监听端口。
func (s *Server) Handler() http.Handler { return s.mux }

// SetSessionCount 供外部更新在线会话数。
func (s *Server) SetSessionCount(n int64) { s.sessionCount.Store(n) }

// UpdateInfo 是版本更新检测结果在管理后台 API 中的投影；
// 由 launcher 检测后注入，admin 自身不做网络请求。
type UpdateInfo struct {
	Available      bool   `json:"available"`
	Channel        string `json:"channel"` // stable | preview
	CurrentVersion string `json:"current_version"`
	LatestVersion  string `json:"latest_version"`
	NotesURL       string `json:"notes_url,omitempty"`
	DownloadURL    string `json:"download_url,omitempty"`
	// DownloadMirrorURL 国内加速直链（gh-proxy 包裹的 release 附件）。
	DownloadMirrorURL string `json:"download_mirror_url,omitempty"`
	// PreviewVersion / PreviewDownloadMirror 最新 preview 通道摘要。
	PreviewVersion        string `json:"preview_version,omitempty"`
	PreviewDownloadMirror string `json:"preview_download_mirror,omitempty"`
	Forced                bool   `json:"forced,omitempty"`
}

// SetUpdateInfo 供 launcher 推送最近一次更新检测结果（nil 清空）。
func (s *Server) SetUpdateInfo(u *UpdateInfo) { s.updateInfo.Store(u) }

// updatePayload 返回应并入响应的 update 字段（nil 时调用方应省略该键）。
func (s *Server) updatePayload() *UpdateInfo { return s.updateInfo.Load() }

// Start 启动监听（返回错误 channel 与绑定错误）。
func (s *Server) Start() (<-chan error, error) {
	ln, err := net.Listen("tcp", s.cfg.HTTPAddr)
	if err != nil {
		return nil, err
	}
	s.ln = ln
	errCh := make(chan error, 1)
	go func() {
		if err := s.srv.Serve(ln); err != nil && err != http.ErrServerClosed {
			errCh <- err
		}
	}()
	return errCh, nil
}

// Addr 实际监听地址（Start 后有效）。
func (s *Server) Addr() string {
	if s.ln == nil {
		return s.cfg.HTTPAddr
	}
	return s.ln.Addr().String()
}

// Shutdown 优雅停机。
func (s *Server) Shutdown(ctx context.Context) error { return s.srv.Shutdown(ctx) }

// ---- 认证 ----

type claims struct {
	Username string `json:"username"`
	jwt.RegisteredClaims
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := readJSON(r, &req); err != nil {
		httpError(w, 400, "参数错误")
		return
	}
	ok, err := s.db.AdminVerify(r.Context(), req.Username, req.Password)
	if err != nil || !ok {
		s.log.l.Warn("管理登录失败", "user", req.Username)
		httpError(w, 401, "用户名或密码错误")
		return
	}
	if err := s.db.AuditLogWrite(r.Context(), req.Username, "login", "", ""); err != nil {
		s.log.l.Error("登录审计写入失败", "admin", req.Username, "err", err)
	}
	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims{
		Username: req.Username,
		RegisteredClaims: jwt.RegisteredClaims{
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(12 * time.Hour)),
		},
	})
	signed, err := token.SignedString(s.jwtKey)
	if err != nil {
		httpError(w, 500, "签发失败")
		return
	}
	writeJSON(w, map[string]string{"token": signed})
}

func (s *Server) withAuth(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") {
			httpError(w, 401, "未认证")
			return
		}
		username := s.parseAdmin(r.Header.Get("Authorization"))
		if username == "" {
			httpError(w, 401, "会话过期")
			return
		}
		h(w, r.WithContext(context.WithValue(r.Context(), ctxAdmin{}, username)))
	}
}

// withOptionalAuth 只解析可选令牌：有效时按管理员处理，缺失或失效时按匿名继续。
// 用于既对匿名开放、又要按登录态裁剪响应字段的只读接口。
func (s *Server) withOptionalAuth(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if username := s.parseAdmin(r.Header.Get("Authorization")); username != "" {
			r = r.WithContext(context.WithValue(r.Context(), ctxAdmin{}, username))
		}
		h(w, r)
	}
}

// VerifyToken 校验 Authorization 头（Bearer <jwt>）并返回管理员名；缺失或无效返回空串。
// 供 launcher 等外部模块用同一个 jwt_secret 校验管理令牌，避免重复实现。
func VerifyToken(jwtSecret []byte, authz string) string {
	if !strings.HasPrefix(authz, "Bearer ") {
		return ""
	}
	tok, err := jwt.ParseWithClaims(strings.TrimPrefix(authz, "Bearer "), &claims{},
		func(t *jwt.Token) (any, error) { return jwtSecret, nil })
	if err != nil || !tok.Valid {
		return ""
	}
	cl, ok := tok.Claims.(*claims)
	if !ok || cl == nil {
		return ""
	}
	return cl.Username
}

// parseAdmin 校验 Authorization 头里的 JWT 并返回管理员名；缺失或无效返回空串。
func (s *Server) parseAdmin(authz string) string {
	return VerifyToken(s.jwtKey, authz)
}

type ctxAdmin struct{}

func adminOf(r *http.Request) string {
	v, _ := r.Context().Value(ctxAdmin{}).(string)
	return v
}

func (s *Server) handleMe(w http.ResponseWriter, r *http.Request) {
	payload := map[string]any{"username": adminOf(r)}
	if u := s.updatePayload(); u != nil {
		payload["update"] = u
	}
	writeJSON(w, payload)
}

// ---- 仪表盘 ----

func (s *Server) handleDashboard(w http.ResponseWriter, r *http.Request) {
	// 默认口令/默认签名密钥的告警在总览页直接可见，不必翻日志；匿名请求也需要看到。
	payload := map[string]any{"pg": "up", "warnings": s.cfg.WeakWarnings()}
	if u := s.updatePayload(); u != nil {
		payload["update"] = u
	}
	// 匿名只报告数据库可用；角色数、物品数、邮件数与审计条数属于运行态数据，
	// 只随已登录的会话下发。
	if adminOf(r) == "" {
		writeJSON(w, payload)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	var players, items, mails, audits int64
	_ = s.db.SQL.QueryRowContext(ctx, `SELECT COUNT(*) FROM profile`).Scan(&players)
	_ = s.db.SQL.QueryRowContext(ctx, `SELECT COUNT(*) FROM item`).Scan(&items)
	_ = s.db.SQL.QueryRowContext(ctx, `SELECT COUNT(*) FROM mail`).Scan(&mails)
	_ = s.db.SQL.QueryRowContext(ctx, `SELECT COUNT(*) FROM audit_log`).Scan(&audits)
	tunables, _ := s.db.TunableList(ctx)
	payload["sessions"] = s.sessionCount.Load()
	payload["players"] = players
	payload["items"] = items
	payload["mails"] = mails
	payload["audits"] = audits
	payload["tunables"] = len(tunables)
	writeJSON(w, payload)
}

// ---- 运行参数 ----

func (s *Server) handleTunableList(w http.ResponseWriter, r *http.Request) {
	m, err := s.db.TunableList(r.Context())
	if err != nil {
		httpError(w, 500, err.Error())
		return
	}
	writeJSON(w, m)
}

// eventSwitchPeer 返回与指定活动开关互斥的另一个开关；非活动开关返回空串。
func eventSwitchPeer(key string) string {
	switch key {
	case "event_newyear_enabled":
		return "event_anniversary_enabled"
	case "event_anniversary_enabled":
		return "event_newyear_enabled"
	}
	return ""
}

// validateEventBranches 校验活动分支配置：逗号分隔的 9~20 整数，空串表示不下发。
func validateEventBranches(value string) error {
	if strings.TrimSpace(value) == "" {
		return nil
	}
	for _, part := range strings.Split(value, ",") {
		n, err := strconv.Atoi(strings.TrimSpace(part))
		if err != nil || n < 9 || n > 20 {
			return fmt.Errorf("活动分支只能是 9~20 的 ID，用逗号分隔")
		}
	}
	return nil
}

// validateEventStageGifts 校验活动阶段奖励的 JSON 形状。
// 阶段范围使用 gameserver 的实际活动任务表，数量上限与 gameserver
// 的运行时钳制一致。空字符串用于清空整份配置。
func validateEventStageGifts(value string) error {
	if strings.TrimSpace(value) == "" {
		return nil
	}
	var parsed map[string]map[string][]struct {
		Item string `json:"item"`
		Qty  int64  `json:"qty"`
	}
	if err := json.Unmarshal([]byte(value), &parsed); err != nil {
		return fmt.Errorf("阶段奖励必须是有效 JSON")
	}
	for branch, stages := range parsed {
		n, err := strconv.Atoi(branch)
		if err != nil || n < 9 || n > 20 {
			return fmt.Errorf("阶段奖励分支只能是 9~20 的 ID")
		}
		for stage, gifts := range stages {
			s, err := strconv.Atoi(stage)
			if err != nil || s < 0 || s > gameserver.EventStageCount(int64(n)) {
				return fmt.Errorf("活动分支 %d 的阶段只能是 0~%d（0 表示全部完成）", n, gameserver.EventStageCount(int64(n)))
			}
			if len(gifts) == 0 {
				return fmt.Errorf("阶段奖励 %s/%s 至少要有一件物品", branch, stage)
			}
			for _, gift := range gifts {
				if strings.TrimSpace(gift.Item) == "" {
					return fmt.Errorf("阶段奖励 %s/%s 的物品 ID 不能为空", branch, stage)
				}
				if gift.Qty < 1 || gift.Qty > 99 {
					return fmt.Errorf("阶段奖励 %s/%s 的数量必须在 1~99", branch, stage)
				}
			}
		}
	}
	return nil
}

func (s *Server) validateEventStageGiftItems(ctx context.Context, value string) error {
	if strings.TrimSpace(value) == "" {
		return nil
	}
	var parsed map[string]map[string][]struct {
		Item string `json:"item"`
	}
	if err := json.Unmarshal([]byte(value), &parsed); err != nil {
		return err
	}
	checked := make(map[string]bool)
	for _, stages := range parsed {
		for _, gifts := range stages {
			for _, gift := range gifts {
				if checked[gift.Item] {
					continue
				}
				var exists bool
				query := `SELECT EXISTS(
					SELECT 1 FROM item_def d
					LEFT JOIN item_catalog c ON c.item_id=d.item_id
					WHERE d.item_id=? AND ` + completeCatalogCondition() + `)`
				if err := s.db.SQL.QueryRowContext(ctx, query, gift.Item).Scan(&exists); err != nil {
					return fmt.Errorf("奖励物品目录读取失败: %w", err)
				}
				if !exists {
					return fmt.Errorf("奖励物品不存在或不是完整商品: %s", gift.Item)
				}
				checked[gift.Item] = true
			}
		}
	}
	return nil
}

// boolTunableKeys 是只接受 "0"/"1" 的开关型 tunable。
// 集中成一张表：新增开关只加一行，不必改判断链，也不会漏掉值域校验。
// 包含上游 15 项 + 我方定制 4 项 + PR648 的 sonar_echo。
var boolTunableKeys = map[string]bool{
	"workshop_instant_repair": true, // PR795 工坊秒修复
	"fish_ecology_enabled":    true, "fish_bait_rules_enabled": true,
	"fish_distribution_enabled": true, "fish_weather_enabled": true,
	"marine_layer_enabled": true, "happy_hour_enabled": true,
	"grade_ratio_enabled": true, "fish_hunt_enabled": true,
	"two_stage_hunt_enabled": true, "hook_nibble_enabled": true,
	"float_f19_force_one":       true,
	"event_anniversary_enabled": true, "event_newyear_enabled": true,
	"condition_health_enabled": true, "condition_fishing_pause_enabled": true,
	"bite_pace_enabled": true,
	// 我方定制开关（不能丢 0/1 校验）
	"fish_catch_channel": true, "fish_escape_channel": true,
	"gear_assistant_enabled": true, "loot_box_trophy_guarantee": true,
	// PR648 探鱼器回声
	"sonar_echo": true,
	// 账号体系：登录模式总闸（0=允许IP免密测试 / 1=必须账号密码）
	"require_account_login": true,
}

// tunableRange 是数值型 tunable 的合法区间 [min, max]。
// 下限不是随手取的：它要保证「这个值在数字层面真的有意义」，而不只是「>0 合法」。
type tunableRange struct {
	min float64
	max float64
}

// reelWearTunableRanges 是摩擦片磨损参数的合法区间。
//
// 下限的来由（踩过的坑）：磨损率直接乘进制动力，而制动力是 38.1kg 量级，
// float64 在这个量级的半数舍入门槛约 3.553e-15 kg。单次 tick 的减量若小于它，
// 减完之后 cur-wear 仍等于 cur —— 参数看着生效、实际一分不磨，属于静默失效。
// 反算出手理论最小档位率约 8.39e-17，这里取 1e-12（约 1.2 万倍余量）作为硬下限，
// 既挡住无意义的小值，又给调参留足空间。
var reelWearTunableRanges = map[string]tunableRange{
	// 统一打滑基准磨损率（不分档位）：低于 1e-12 会被 float64 精度吃掉。
	"reel_slip_wear": {min: 1e-12, max: 1},
	// 校准秒数是除数：太小时每小时磨损率被放大到失真。缺省 41.7s 对齐官服实测。
	"reel_slip_calibration_seconds": {min: 0.01, max: 3600},
	// 打滑门槛倍率：1=只要超泄力就磨（旧口径），>1 给死区（官服 1.04× 零磨损）。
	"reel_slip_deadband_ratio": {min: 1, max: 10},
	// 受力磨损速率（百分点/受力秒）：0 关通道；上限 0.01%/s 已比官服量级快 25 倍。
	"wear_stress_oil_per_s":      {min: 0, max: 0.01},
	"wear_stress_gear_per_s":     {min: 0, max: 0.01},
	"wear_stress_bearing_per_s":  {min: 0, max: 0.01},
	"wear_stress_spool_per_s":    {min: 0, max: 0.01},
	"wear_stress_guides_per_s":   {min: 0, max: 0.01},
	"wear_stress_rodblank_per_s": {min: 0, max: 0.01},
	"wear_leader_per_stress_sec": {min: 0, max: 0.01},
	// 负载节拍：太小会让每次上报折算成极短时长，磨损几乎不涨。
	"reel_load_tick_seconds":     {min: 0.01, max: 600},
	"reel_load_max_tick_seconds": {min: 0.01, max: 600},
}

func (s *Server) handleTunableSet(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Key   string `json:"key"`
		Value string `json:"value"`
	}
	if err := readJSON(r, &req); err != nil || req.Key == "" {
		httpError(w, 400, "参数错误")
		return
	}
	if boolTunableKeys[req.Key] && req.Value != "0" && req.Value != "1" {
		httpError(w, 400, "开关只能为 0 或 1")
		return
	}
	if req.Key == "happy_hour_daily_minutes" {
		v, err := strconv.Atoi(strings.TrimSpace(req.Value))
		if err != nil || v < int(store.HappyHourMinDailyMinutes) || v > int(store.HappyHourMaxDailyMinutes) {
			httpError(w, 400, fmt.Sprintf("欢乐时光每日时长必须是 %d ~ %d 分钟的整数",
				store.HappyHourMinDailyMinutes, store.HappyHourMaxDailyMinutes))
			return
		}
	}
	if req.Key == store.FishDistributionPeriodKey {
		hours, ok := store.ParseFishDistributionHours(req.Value)
		if !ok {
			httpError(w, 400, "鱼群重排周期须在 0.5~168 现实小时之间")
			return
		}
		req.Value = strconv.FormatFloat(hours, 'f', -1, 64)
	}
	if req.Key == "hook_spawn_match_strength" {
		v, err := strconv.ParseFloat(req.Value, 64)
		if err != nil || math.IsNaN(v) || math.IsInf(v, 0) || v < 0 || v > 2 {
			httpError(w, 400, "钩型发鱼软匹配强度必须在 0~2")
			return
		}
	}
	if req.Key == "hook_nibble_rate" {
		v, err := strconv.ParseFloat(req.Value, 64)
		if err != nil || math.IsNaN(v) || math.IsInf(v, 0) || v < 0 || v > 1 {
			httpError(w, 400, "嘬饵率必须在 0~1")
			return
		}
	}
	if req.Key == "lure_cast_hit_percent" {
		v, err := strconv.ParseFloat(strings.TrimSpace(req.Value), 64)
		if err != nil || math.IsNaN(v) || math.IsInf(v, 0) || v < 0 || v > 100 {
			httpError(w, 400, "路亚每杆出鱼率必须在 0~100")
			return
		}
	}
	if strings.HasPrefix(req.Key, "grade_pct_") {
		v, err := strconv.ParseFloat(req.Value, 64)
		if err != nil || math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
			httpError(w, 400, "鱼获档位权重必须是非负数字")
			return
		}
	}
	if strings.HasPrefix(req.Key, "skill_grade_mult_") {
		v, err := strconv.ParseFloat(strings.TrimSpace(req.Value), 64)
		if err != nil || math.IsNaN(v) || math.IsInf(v, 0) || v < 0 || v > 20 {
			httpError(w, 400, "鱼获档位熟练度倍数必须在 0 ~ 20 之间")
			return
		}
	}
	if strings.HasPrefix(req.Key, "bite_off_") {
		switch req.Key {
		case "bite_off_enabled":
			if req.Value != "0" && req.Value != "1" {
				httpError(w, 400, "咬断线组开关只能为 0 或 1")
				return
			}
		case "bite_off_species":
			// 空串表示整层关闭；其余按逗号分隔的鱼种 key 存，不做白名单校验
			// （越界 key 只会在运行时永不命中，不影响其他鱼种）。
		default:
			v, err := strconv.ParseFloat(strings.TrimSpace(req.Value), 64)
			if err != nil || math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
				httpError(w, 400, "咬断线组参数必须是非负数字")
				return
			}
			switch req.Key {
			case "bite_off_over_pct", "bite_off_under_pct":
				if v > 100 {
					httpError(w, 400, "咬断概率必须在 0 ~ 100 之间")
					return
				}
			case "bite_off_sprint_seconds":
				if v < 1 || v > 120 {
					httpError(w, 400, "冲刺判定间隔必须在 1 ~ 120 秒之间")
					return
				}
			}
		}
	}
	if strings.HasPrefix(req.Key, "skill_gain_pct_") {
		v, err := strconv.ParseFloat(strings.TrimSpace(req.Value), 64)
		if err != nil || math.IsNaN(v) || math.IsInf(v, 0) || v < 0 || v > 100 {
			httpError(w, 400, "技能升级概率必须在 0 ~ 100 之间（0=原版）")
			return
		}
	}
	if strings.HasPrefix(req.Key, "two_stage_daily_") || strings.HasPrefix(req.Key, "two_stage_baited_") {
		v, err := strconv.ParseFloat(req.Value, 64)
		if err != nil || math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
			httpError(w, 400, "两档制权重必须是非负数字")
			return
		}
	}
	if req.Key == "event_branches" {
		if err := validateEventBranches(req.Value); err != nil {
			httpError(w, 400, err.Error())
			return
		}
	}
	if req.Key == "event_stage_gifts" {
		if err := validateEventStageGifts(req.Value); err != nil {
			httpError(w, 400, err.Error())
			return
		}
		if err := s.validateEventStageGiftItems(r.Context(), req.Value); err != nil {
			httpError(w, 400, err.Error())
			return
		}
	}
	// 摩擦片磨损相关参数：必须是有限数且落在 [min, max]。
	// 下限不是保守估计：低于它磨损量会被 float64 精度吃掉，参数静默失效。
	// 见 specs/changes/reel-wear-tunables。
	if rng, ok := reelWearTunableRanges[req.Key]; ok {
		v, err := strconv.ParseFloat(strings.TrimSpace(req.Value), 64)
		if err != nil || math.IsNaN(v) || math.IsInf(v, 0) || v < rng.min || v > rng.max {
			httpError(w, 400, fmt.Sprintf("该参数必须在 %s ~ %s 之间（下限低于精度门槛会静默失效）",
				strconv.FormatFloat(rng.min, 'g', -1, 64),
				strconv.FormatFloat(rng.max, 'g', -1, 64)))
			return
		}
	}
	if err := s.db.TunableSet(r.Context(), req.Key, req.Value, adminOf(r)); err != nil {
		httpError(w, 500, err.Error())
		return
	}
	aw := adminWrite{admin: adminOf(r)}
	aw.markBusinessApplied()
	aw.audit("tunable", req.Key, req.Value)
	// 两个限时活动互斥：开启任一个自动关闭另一个。5012 同时出现阶段 5/6 时
	// 客户端只显示新年入口，周年面板会变成不可达。
	if req.Value == "1" {
		if peer := eventSwitchPeer(req.Key); peer != "" {
			if err := s.db.TunableSet(r.Context(), peer, "0", adminOf(r)); err != nil {
				httpError(w, 500, err.Error())
				return
			}
			aw.audit("tunable", peer, "0")
		}
	}
	// 通知主服立即刷新运行参数；后台也会按缓存周期生效。
	aw.push(mustJSON(map[string]any{"op": "reload_tunables"}))
	if !s.commitAdmin(r.Context(), w, aw) {
		return
	}
	writeJSON(w, map[string]any{"ok": true})
}

// ---- 发鱼模式 ----

// spawnModeFor 推导当前发鱼模式。三开关互斥由后台维护；直改数据库出现的
// 组合按 grade_ratio > two_stage > fish_hunt 的优先级解释，全 0 是旧采样路径。
func spawnModeFor(t map[string]string) string {
	if t["grade_ratio_enabled"] == "1" {
		return "grade_ratio"
	}
	if t["two_stage_hunt_enabled"] == "1" {
		return "two_stage"
	}
	if t["fish_hunt_enabled"] == "1" {
		return "fish_hunt"
	}
	return "legacy"
}

// handleBiteModeGet/Set 鱼汛模式二选一（legacy/realistic），
// 原子统管硬性门/生态/天气/吃饵/分布/海钓水层六个开关；mixed 表示手动改过单个开关。
func (s *Server) handleBiteModeGet(w http.ResponseWriter, r *http.Request) {
	t, err := s.db.TunableList(r.Context())
	if err != nil {
		httpError(w, 500, err.Error())
		return
	}
	writeJSON(w, map[string]any{"mode": store.BiteModeFor(t)})
}

func (s *Server) handleBiteModeSet(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Mode string `json:"mode"`
	}
	if err := readJSON(r, &req); err != nil {
		httpError(w, 400, "参数错误")
		return
	}
	if req.Mode != "legacy" && req.Mode != "realistic" {
		httpError(w, 400, "鱼汛模式只能是 legacy 或 realistic")
		return
	}
	if err := s.db.BiteModeSet(r.Context(), req.Mode, adminOf(r)); err != nil {
		httpError(w, 500, err.Error())
		return
	}
	aw := adminWrite{admin: adminOf(r)}
	aw.markBusinessApplied()
	aw.audit("bite_mode", "mode", req.Mode)
	aw.push(mustJSON(map[string]any{"op": "reload_tunables"}))
	if !s.commitAdmin(r.Context(), w, aw) {
		return
	}
	writeJSON(w, map[string]any{"ok": true, "mode": req.Mode})
}

func (s *Server) handleSpawnModeGet(w http.ResponseWriter, r *http.Request) {
	t, err := s.db.TunableList(r.Context())
	if err != nil {
		httpError(w, 500, err.Error())
		return
	}
	writeJSON(w, map[string]any{"mode": spawnModeFor(t)})
}

func (s *Server) handleSpawnModeSet(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Mode string `json:"mode"`
	}
	if err := readJSON(r, &req); err != nil {
		httpError(w, 400, "参数错误")
		return
	}
	switch req.Mode {
	case "grade_ratio", "fish_hunt", "two_stage":
	default:
		httpError(w, 400, "发鱼模式只能是 grade_ratio、fish_hunt 或 two_stage")
		return
	}
	if err := s.db.SpawnModeSet(r.Context(), req.Mode, adminOf(r)); err != nil {
		httpError(w, 500, err.Error())
		return
	}
	aw := adminWrite{admin: adminOf(r)}
	aw.markBusinessApplied()
	aw.audit("spawn_mode", "mode", req.Mode)
	// 通知主服立即刷新运行参数；后台也会按缓存周期生效。
	aw.push(mustJSON(map[string]any{"op": "reload_tunables"}))
	if !s.commitAdmin(r.Context(), w, aw) {
		return
	}
	writeJSON(w, map[string]any{"ok": true, "mode": req.Mode})
}

// handleSkillGainModeSet 原子切换八类技能的升级概率模式。
func (s *Server) handleSkillGainModeSet(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Mode string `json:"mode"`
	}
	if err := readJSON(r, &req); err != nil {
		httpError(w, 400, "参数错误")
		return
	}
	switch req.Mode {
	case "native", "fixed100", "custom":
	default:
		httpError(w, 400, "技能升级概率模式只能是 native、fixed100 或 custom")
		return
	}
	if err := s.db.SkillGainModeSet(r.Context(), req.Mode, adminOf(r)); err != nil {
		httpError(w, 500, err.Error())
		return
	}
	aw := adminWrite{admin: adminOf(r)}
	aw.markBusinessApplied()
	aw.audit("skill_gain_mode", "mode", req.Mode)
	aw.push(mustJSON(map[string]any{"op": "reload_tunables"}))
	if !s.commitAdmin(r.Context(), w, aw) {
		return
	}
	writeJSON(w, map[string]any{"ok": true, "mode": req.Mode})
}

// ---- 玩家管理 ----

type playerRow struct {
	UID             int64   `json:"uid"`
	Name            string  `json:"name"`
	AccountUsername string  `json:"account_username,omitempty"`
	Level           int64   `json:"level"`
	XP              int64   `json:"xp"`
	Silver          int64   `json:"silver"`
	Gold            int64   `json:"gold"`
	Bank            int64   `json:"bank"`
	Avatar          string  `json:"avatar"` // 头像 URL：玩家列表也下发，便于他人查看
	Banned          bool    `json:"banned"`
	BanUntil        int64   `json:"ban_until"`
	BanReason       string  `json:"ban_reason"`
	Online          bool    `json:"online"`
	OnlineKnown     bool    `json:"online_known"`
	Updated         float64 `json:"updated_ts"`
}

func (s *Server) handlePlayers(w http.ResponseWriter, r *http.Request) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	rows := make([]playerRow, 0)
	var err error
	// 历史库可能没有 avatar 列，用常量占位保证 Scan 顺序一致。
	avatarSel := "COALESCE(avatar,''), "
	if !s.db.HasAvatarColumn() {
		avatarSel = "'' AS avatar, "
	}
	selectCols := `SELECT uid, name, level, xp, silver, gold, bank, ` + avatarSel +
		`COALESCE((SELECT username FROM gw_account WHERE userid=p.uid),''), ` +
		store.ActiveBanSQL + `, COALESCE(ban_until,0), COALESCE(ban_reason,''), COALESCE(updated_ts,0) FROM profile p`
	if q == "" {
		err = queryPlayers(ctx, s.db, &rows, selectCols+` ORDER BY uid LIMIT 100`)
	} else {
		err = queryPlayers(ctx, s.db, &rows,
			selectCols+` WHERE CAST(uid AS TEXT)=? OR name LIKE '%'||?||'%' ORDER BY uid LIMIT 100`, q, q)
	}
	if err != nil {
		httpError(w, 500, err.Error())
		return
	}
	online := s.onlineUIDs(ctx)
	for i := range rows {
		rows[i].Online = online[rows[i].UID]
		rows[i].OnlineKnown = online != nil
	}
	writeJSON(w, rows)
}

const onlineUIDsMaxAge = 30 * time.Second

type onlineUIDsSnapshot struct {
	UpdatedAt int64   `json:"updated_at"`
	UIDs      []int64 `json:"uids"`
}

// onlineUIDs 读取 gameserver 每 5 秒发布的在线玩家快照；键缺失、格式错误或
// 快照超过 onlineUIDsMaxAge 时按全部离线处理，避免异常退出后的陈旧名单长期生效。
func (s *Server) onlineUIDs(ctx context.Context) map[int64]bool {
	raw, ok, err := s.db.KVGet(ctx, "stats:online_uids")
	if err != nil || !ok || strings.TrimSpace(raw) == "" {
		return nil
	}
	var snap onlineUIDsSnapshot
	if err := json.Unmarshal([]byte(raw), &snap); err != nil || snap.UpdatedAt <= 0 {
		return nil
	}
	age := time.Since(time.Unix(snap.UpdatedAt, 0))
	if age < -5*time.Second || age > onlineUIDsMaxAge {
		return nil
	}
	out := make(map[int64]bool, len(snap.UIDs))
	for _, uid := range snap.UIDs {
		if uid > 0 {
			out[uid] = true
		}
	}
	return out
}

func queryPlayers(ctx context.Context, db *store.DB, out *[]playerRow, q string, args ...any) error {
	rows, err := db.SQL.QueryContext(ctx, q, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var p playerRow
		var banned int64
		if err := rows.Scan(&p.UID, &p.Name, &p.Level, &p.XP, &p.Silver, &p.Gold, &p.Bank, &p.Avatar, &p.AccountUsername, &banned, &p.BanUntil, &p.BanReason, &p.Updated); err != nil {
			return err
		}
		p.Banned = banned != 0
		*out = append(*out, p)
	}
	return rows.Err()
}

func (s *Server) handlePlayerDetail(w http.ResponseWriter, r *http.Request) {
	uid, _ := strconv.ParseInt(r.URL.Query().Get("uid"), 10, 64)
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	p, err := s.db.GetProfile(ctx, uid)
	if err != nil {
		httpError(w, 404, "玩家不存在")
		return
	}
	// 列表未包含选中玩家时，轮询只需核对档案身份与当前封禁状态。
	if r.URL.Query().Get("ban_only") == "1" {
		ban, _ := s.db.PlayerBan(ctx, uid)
		writeJSON(w, map[string]any{
			"uid": p.UID, "banned": ban.Active,
			"ban_until": ban.Until, "ban_reason": ban.Reason,
		})
		return
	}
	items, _ := s.db.ListPlayerItemsAdmin(ctx, uid)
	keepnet, _ := s.db.KeepnetList(ctx, uid)
	mails, _ := s.db.MailList(ctx, uid, false)
	skills, _ := s.db.ListPlayerSkillsAdmin(ctx, uid)
	mailRows := make([]map[string]any, 0, len(mails))
	for _, m := range mails {
		mailRows = append(mailRows, map[string]any{
			"id": m.ID, "sender": m.Sender, "text": m.Text, "kind": m.Kind,
			"created_ts": m.CreatedTS, "read": m.Read,
		})
	}
	skillTotal, skillSpent, skillBonus, skillAvail := s.db.SkillPointsAvailable(ctx, uid)
	happy, _ := s.db.GetHappyHourStatus(ctx, uid, time.Now())
	ban, _ := s.db.PlayerBan(ctx, uid)
	// 关联登录账号（个人中心注册 / 后台建号共用 gw_account）。
	var account any
	if acc, found, _ := s.db.LookupAccountByUserid(ctx, uid); found && acc != nil {
		account = map[string]any{
			"userid": acc.Userid, "username": acc.Username, "status": acc.Status,
			"created_ts": acc.CreatedTS, "updated_ts": acc.UpdatedTS,
		}
	}
	writeJSON(w, map[string]any{
		"uid": p.UID, "name": p.Name, "level": p.Level, "xp": p.XP,
		"silver": p.Silver, "gold": p.Gold, "bank": p.Bank,
		"membership": p.Membership, "membership_exp": p.MembershipExp,
		"membership_active": store.MembershipAt(p.Membership, p.MembershipExp, time.Now().Unix()).Active,
		"stars":             p.Stars, "email": p.Email, "avatar": p.Avatar,
		"role": p.Role, "banned": p.Banned,
		"ban_until": ban.Until, "ban_reason": ban.Reason,
		"item_count": len(items), "keepnet_count": len(keepnet), "mail_count": len(mails),
		"items": items, "keepnet": keepnet, "mails": mailRows, "skills": skills,
		"skill_total": skillTotal, "skill_spent": skillSpent,
		"skill_bonus": skillBonus, "available_points": skillAvail,
		"happy_hour": happy,
		"account":    account,
	})
}

func (s *Server) handlePlayerUpdate(w http.ResponseWriter, r *http.Request) {
	var req struct {
		UID           int64   `json:"uid"`
		Name          *string `json:"name"`
		Level         *int64  `json:"level"`
		XP            *int64  `json:"xp"`
		Silver        *int64  `json:"silver"`
		Gold          *int64  `json:"gold"`
		Bank          *int64  `json:"bank"`
		Membership    *int64  `json:"membership"`
		MembershipExp *int64  `json:"membership_exp"`
		Avatar        *string `json:"avatar"`
		Role          *int64  `json:"role"` // 玩家角色：0=普通，1=管理员（24/19 资料卡 f3 下发给客户端）
	}
	if err := readJSON(r, &req); err != nil || req.UID == 0 {
		httpError(w, 400, "参数错误")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	p, err := s.db.GetProfile(ctx, req.UID)
	if err != nil {
		httpError(w, 404, "玩家不存在")
		return
	}
	apply := func(cur int64, nv *int64) int64 {
		if nv != nil {
			return *nv
		}
		return cur
	}
	name := p.Name
	if req.Name != nil && *req.Name != "" {
		name = *req.Name
	}
	// 昵称即登录名：后台改昵称必须同步 gw_account.username，且不能撞已有账号。
	if name != p.Name {
		if reason := store.ValidAccountName(name); reason != "" {
			httpError(w, 400, reason)
			return
		}
		taken, terr := s.db.UsernameTakenByOther(ctx, name, req.UID)
		if terr != nil {
			httpError(w, 500, "账号名检查失败")
			return
		}
		if taken {
			httpError(w, 409, "该昵称已被其他账号使用")
			return
		}
	}
	// 等级和经验必须保持一致：只改等级时按进度曲线回填对应经验；
	// 否则下一次经验结算会按累计经验重新计算等级。
	lvl, xpAfter := gameserver.AdminResolveLevelXP(req.Level, req.XP, p.Level, p.XP)
	membership, exp := p.Membership, p.MembershipExp
	if req.Membership != nil || req.MembershipExp != nil {
		membership = apply(membership, req.Membership)
		exp = apply(exp, req.MembershipExp)
		if membership != 1 {
			exp = 0
		}
		if membership < 0 || membership > 2 || (membership == 1 && (exp <= time.Now().Unix() || exp > 253402300799)) {
			httpError(w, 400, "请选择有效的会员类型和到期时间")
			return
		}
	}
	avatar := p.Avatar
	if req.Avatar != nil {
		avatar = strings.TrimSpace(*req.Avatar)
	}
	role := apply(p.Role, req.Role)
	if role < 0 || role > 255 {
		httpError(w, 400, "角色值需在 0~255 之间（24/19 资料卡 f3 是单字节）")
		return
	}
	avatarSet := ""
	args := []any{name, lvl, xpAfter,
		apply(p.Silver, req.Silver), apply(p.Gold, req.Gold), apply(p.Bank, req.Bank),
		membership, exp, role}
	if s.db.HasAvatarColumn() {
		avatarSet = ", avatar=?"
		args = append(args, avatar)
	}
	args = append(args, float64(time.Now().Unix()), req.UID)
	if name != p.Name {
		if _, err := s.db.SQL.ExecContext(ctx,
			`UPDATE gw_account SET username=?, updated_ts=? WHERE userid=?`,
			name, float64(time.Now().Unix()), req.UID); err != nil {
			httpError(w, 500, err.Error())
			return
		}
	}
	_, err = s.db.SQL.ExecContext(ctx, `
		UPDATE profile SET name=?, level=?, xp=?, silver=?, gold=?, bank=?,
		 membership=?, membership_exp=?, role=?`+avatarSet+`, updated_ts=?
		WHERE uid=?`, args...)
	if err != nil {
		httpError(w, 500, err.Error())
		return
	}
	detail, _ := json.Marshal(req)
	aw := adminWrite{admin: adminOf(r)}
	aw.markBusinessApplied()
	aw.audit("player_update", strconv.FormatInt(req.UID, 10), string(detail))
	aw.push(mustJSON(map[string]any{"op": "refresh_player", "uid": req.UID}))
	if !s.commitAdmin(ctx, w, aw) {
		return
	}
	writeJSON(w, map[string]any{"ok": true})
}

// handlePlayerAvatarUpload 处理 POST /api/players/avatar（multipart 上传头像）。
//
// 图片保存到 <主库目录>/avatars/<uid><ext>，并把 profile.avatar 写成
// /avatars/<uid><ext>（后台与游戏客户端同机时可经 127.0.0.1:<admin端口>
// 直接拉取）。保存后投递 refresh_player，在线玩家档案立即刷新。
func (s *Server) handlePlayerAvatarUpload(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseMultipartForm(8 << 20); err != nil { // 最大 8MB
		httpError(w, 400, "请选择图片文件（最大 8MB）")
		return
	}
	uid, _ := strconv.ParseInt(r.FormValue("uid"), 10, 64)
	if uid == 0 {
		httpError(w, 400, "参数错误")
		return
	}
	file, hdr, err := r.FormFile("file")
	if err != nil {
		httpError(w, 400, "请选择图片文件")
		return
	}
	defer file.Close()
	ext := strings.ToLower(filepath.Ext(hdr.Filename))
	switch ext {
	case ".png", ".jpg", ".jpeg", ".gif", ".webp":
	default:
		switch strings.ToLower(hdr.Header.Get("Content-Type")) {
		case "image/png":
			ext = ".png"
		case "image/jpeg":
			ext = ".jpg"
		case "image/gif":
			ext = ".gif"
		case "image/webp":
			ext = ".webp"
		default:
			ext = ".png"
		}
	}
	dir := s.avatarDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		httpError(w, 500, err.Error())
		return
	}
	rel := fmt.Sprintf("/avatars/%d%s", uid, ext)
	dst, err := os.Create(filepath.Join(dir, fmt.Sprintf("%d%s", uid, ext)))
	if err != nil {
		httpError(w, 500, err.Error())
		return
	}
	if _, err := io.Copy(dst, file); err != nil {
		dst.Close()
		httpError(w, 500, err.Error())
		return
	}
	if err := dst.Close(); err != nil {
		httpError(w, 500, err.Error())
		return
	}
	// 游戏客户端没有基准地址，必须存完整 URL 才能拉到图；
	// 客户端与本机同机（gateway advertise 127.0.0.1），走 admin 端口托管。
	url := rel
	if base := s.publicBaseURL(); base != "" {
		url = base + rel
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	if _, err := s.db.SQL.ExecContext(ctx,
		`UPDATE profile SET avatar=?, updated_ts=? WHERE uid=?`,
		url, float64(time.Now().Unix()), uid); err != nil {
		httpError(w, 500, err.Error())
		return
	}
	_ = s.db.AuditLogWrite(ctx, adminOf(r), "avatar_upload", strconv.FormatInt(uid, 10), url)
	_ = s.db.QueuePush(ctx, mustJSON(map[string]any{"op": "refresh_player", "uid": uid}))
	writeJSON(w, map[string]any{"ok": true, "avatar": url})
}

// publicBaseURL 由 admin 监听地址推导对外的 http://host:port 基址。
func (s *Server) publicBaseURL() string {
	addr := s.cfg.HTTPAddr
	if addr == "" {
		return ""
	}
	if i := strings.LastIndex(addr, ":"); i >= 0 && strings.Trim(addr[i+1:], "") != "" {
		host := addr[:i]
		if host == "" || host == "0.0.0.0" || host == "[::]" {
			host = "127.0.0.1"
		}
		return "http://" + host + addr[i:]
	}
	return ""
}

// avatarDir 头像文件目录：与主库同级的 avatars/。
func (s *Server) avatarDir() string {
	return filepath.Join(filepath.Dir(s.db.Path), "avatars")
}

// handleAvatarFile 处理 GET /avatars/<name>：无鉴权静态托管，游戏客户端
// 拉取头像走这条路径。
func (s *Server) handleAvatarFile(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimPrefix(r.URL.Path, "/avatars/")
	if name == "" || strings.ContainsAny(name, "/\\") || strings.Contains(name, "..") {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	http.ServeFile(w, r, filepath.Join(s.avatarDir(), name))
}

// handleGrantItem 将发物品指令写入共享队列，由主服务器执行以保持在线状态一致。
func (s *Server) handleGrantItem(w http.ResponseWriter, r *http.Request) {
	var req struct {
		UID    int64  `json:"uid"`
		ItemID string `json:"item_id"`
		Qty    int64  `json:"qty"`
	}
	if err := readJSON(r, &req); err != nil || req.UID == 0 || req.ItemID == "" {
		httpError(w, 400, "参数错误")
		return
	}
	if req.Qty <= 0 {
		req.Qty = 1
	}
	if err := gameserver.ValidateCouponGrantQty(r.Context(), s.db, req.ItemID, req.Qty); err != nil {
		httpError(w, 400, err.Error())
		return
	}
	aw := adminWrite{admin: adminOf(r)}
	aw.push(mustJSON(map[string]any{
		"op": "grant_item", "uid": req.UID, "item_id": req.ItemID, "qty": req.Qty,
	}))
	aw.audit("grant_item", strconv.FormatInt(req.UID, 10), fmt.Sprintf("%s x%d", req.ItemID, req.Qty))
	if !s.commitAdmin(r.Context(), w, aw) {
		return
	}
	writeJSON(w, map[string]any{"ok": true})
}

// handleFishTVTest 将鱼汛通道测试指令写入共享队列，由主服务器推送到客户端
// handlePlayerSay 管理后台代替指定玩家发言：走 admin_queue 广播给全体在线玩家。
func (s *Server) handlePlayerSay(w http.ResponseWriter, r *http.Request) {
	var req struct {
		UID  int64  `json:"uid"`
		Text string `json:"text"`
		Kind int64  `json:"kind"`
	}
	if err := readJSON(r, &req); err != nil || req.UID <= 0 || strings.TrimSpace(req.Text) == "" {
		httpError(w, 400, "需要 uid 和非空消息内容")
		return
	}
	if req.Kind < 0 || req.Kind > 2 {
		httpError(w, 400, "发言样式只能是 0/1/2")
		return
	}
	_ = s.db.QueuePush(r.Context(), mustJSON(map[string]any{
		"op": "player_say", "uid": req.UID, "text": req.Text, "kind": req.Kind,
	}))
	_ = s.db.AuditLogWrite(r.Context(), adminOf(r), "player_say", strconv.FormatInt(req.UID, 10), req.Text)
	writeJSON(w, map[string]any{"ok": true})
}

// 聊天窗，用于探测 24/27..31 通道、401.f0 消息类型和 401.f4 模板参数。
func (s *Server) handleFishTVTest(w http.ResponseWriter, r *http.Request) {
	var req struct {
		UID     int64  `json:"uid"`
		Channel int64  `json:"channel"`
		Kind    int64  `json:"kind"`
		KVShape int64  `json:"kv_shape"`
		Species string `json:"species"`
		WeightG int64  `json:"weight_g"`
		Text    string `json:"text"`
	}
	if err := readJSON(r, &req); err != nil {
		httpError(w, 400, "参数错误")
		return
	}
	if req.Channel < 24 || req.Channel > 31 {
		httpError(w, 400, "channel 取值 24..31")
		return
	}
	if req.Kind < -36 || req.Kind > 36 {
		httpError(w, 400, "kind 取值 -36..36")
		return
	}
	aw := adminWrite{admin: adminOf(r)}
	aw.push(mustJSON(map[string]any{
		"op": "fish_tv_test", "uid": req.UID, "channel": req.Channel, "kind": req.Kind,
		"kv_shape": req.KVShape, "species": req.Species, "weight_g": req.WeightG,
		"text": req.Text,
	}))
	if !s.commitAdmin(r.Context(), w, aw) {
		return
	}
	writeJSON(w, map[string]any{"ok": true})
}
func (s *Server) handleKick(w http.ResponseWriter, r *http.Request) {
	var req struct {
		UID int64 `json:"uid"`
	}
	if err := readJSON(r, &req); err != nil || req.UID == 0 {
		httpError(w, 400, "参数错误")
		return
	}
	aw := adminWrite{admin: adminOf(r)}
	var revoked []string
	aw.exec(func(ctx context.Context, tx *sql.Tx) error {
		var err error
		revoked, err = s.db.RevokePlayerTokensTx(ctx, tx, req.UID)
		if err != nil {
			return err
		}
		return s.db.QueuePushTx(ctx, tx, mustJSON(map[string]any{
			"op": "kick", "uid": req.UID, "reason": "admin_kick",
			"revoked_token_hashes": revokedTokenHashes(revoked),
		}))
	})
	aw.audit("kick", strconv.FormatInt(req.UID, 10), "")
	if !s.commitAdmin(r.Context(), w, aw) {
		return
	}
	writeJSON(w, map[string]any{"ok": true})
}

// handleHappyHourReset 把玩家恢复到当天首次登录、尚未激活欢乐时光的状态。
func (s *Server) handleHappyHourReset(w http.ResponseWriter, r *http.Request) {
	var req struct {
		UID int64 `json:"uid"`
	}
	if err := readJSON(r, &req); err != nil || req.UID <= 0 {
		httpError(w, 400, "参数错误")
		return
	}
	if _, err := s.db.GetProfile(r.Context(), req.UID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			httpError(w, http.StatusNotFound, "玩家不存在")
			return
		}
		s.log.l.Error("读取玩家档案失败", "uid", req.UID, "err", err)
		httpError(w, http.StatusInternalServerError, "读取玩家档案失败")
		return
	}
	aw := adminWrite{admin: adminOf(r)}
	aw.push(mustJSON(map[string]any{"op": "reset_happy_hour", "uid": req.UID}))
	aw.audit("happy_hour_reset", strconv.FormatInt(req.UID, 10), "恢复为当天未激活")
	if !s.commitAdmin(r.Context(), w, aw) {
		return
	}
	writeJSON(w, map[string]any{"ok": true})
}

func (s *Server) handleBan(w http.ResponseWriter, r *http.Request) {
	var req struct {
		UID    int64  `json:"uid"`
		Banned *bool  `json:"banned"`
		Until  int64  `json:"ban_until"`
		Reason string `json:"ban_reason"`
	}
	if err := readJSON(r, &req); err != nil || req.UID <= 0 || req.Banned == nil {
		httpError(w, 400, "参数错误")
		return
	}
	ban := store.Ban{Active: *req.Banned}
	if ban.Active {
		ban.Until = req.Until
		ban.Reason = strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(req.Reason, "\r\n", "\n"), "\r", "\n"))
	}
	invalidTime := ban.Until != 0 && (ban.Until <= time.Now().Unix() || ban.Until > 253402300799)
	invalidText := strings.IndexFunc(ban.Reason, func(r rune) bool { return (r < 32 && r != '\n' && r != '\t') || r == 0xfffe || r == 0xffff }) >= 0
	if invalidTime || invalidText || utf8.RuneCountInString(ban.Reason) > 600 {
		httpError(w, 400, "参数错误")
		return
	}
	aw := adminWrite{admin: adminOf(r)}
	var revoked []string
	aw.exec(func(ctx context.Context, tx *sql.Tx) error {
		var err error
		revoked, err = s.db.SetBanTx(ctx, tx, req.UID, ban)
		if err != nil || !ban.Active {
			return err
		}
		return s.db.QueuePushTx(ctx, tx, mustJSON(map[string]any{
			"op": "kick", "uid": req.UID, "reason": "banned",
			"revoked_token_hashes": revokedTokenHashes(revoked),
		}))
	})
	action := "unban"
	if ban.Active {
		action = "ban"
	}
	aw.audit(action, strconv.FormatInt(req.UID, 10), ban.Reason)
	if !s.commitAdmin(r.Context(), w, aw) {
		return
	}
	writeJSON(w, map[string]any{"ok": true})
}

func revokedTokenHashes(tokens []string) []string {
	out := make([]string, 0, len(tokens))
	for _, token := range tokens {
		sum := sha256.Sum256([]byte(token))
		out = append(out, hex.EncodeToString(sum[:]))
	}
	return out
}

var errPlayerDeleteUnconfirmed = errors.New("服务器尚未确认删除完成")

// handlePlayerDeleteV2 删除玩家档案（上游实现）。会话关闭与逐表删除必须由 gameserver 执行，
// 这里只投递指令并等待 profile 消失；超时不代表指令没入队，所以错误文案要求
// 管理员刷新核对，而不是提示重复提交。
//
// 当前后台只部署配置里的管理员账号，因此删除档案对登录后的管理会话开放；
// 若将来引入普通操作角色，再在这里补权限判定。
func (s *Server) handlePlayerDeleteV2(w http.ResponseWriter, r *http.Request) {
	var req struct {
		UID int64 `json:"uid"`
	}
	if err := readJSON(r, &req); err != nil || req.UID <= 0 {
		httpError(w, 400, "参数错误")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	p, err := s.db.GetProfile(ctx, req.UID)
	if err != nil {
		// 只有「档案不存在」才是 404；数据库故障、超时必须报 500，不能误导管理员。
		if errors.Is(err, sql.ErrNoRows) {
			httpError(w, http.StatusNotFound, "玩家不存在")
			return
		}
		s.log.l.Error("读取玩家档案失败", "uid", req.UID, "err", err)
		httpError(w, http.StatusInternalServerError, "读取玩家档案失败")
		return
	}
	admin := adminOf(r)
	// 联动删除登录账号（gw_account + 网关 token）。无账号老存档忽略。
	if acc, aerr := s.db.DeleteAccount(ctx, req.UID); aerr != nil {
		if !errors.Is(aerr, store.ErrAccountNotFound) {
			s.log.l.Error("删除玩家账号失败", "uid", req.UID, "err", aerr)
			httpError(w, http.StatusInternalServerError, "删除玩家账号失败")
			return
		}
	} else if acc != nil {
		_ = s.db.AccountLog(ctx, acc.Userid, acc.Username, "delete", admin, "由后台删除玩家档案联动删除账号")
		_ = s.db.AuditLogWrite(ctx, admin, "player_account_delete", acc.Username,
			mustJSON(map[string]any{"userid": acc.Userid, "source": "player_delete"}))
	}
	aw := adminWrite{admin: admin}
	aw.push(mustJSON(map[string]any{"op": "delete_profile", "uid": req.UID, "admin": admin}))
	aw.audit("delete_player", strconv.FormatInt(req.UID, 10), p.Name)
	if !s.commitAdmin(ctx, w, aw) {
		return
	}
	// 投递与等待用两个独立上下文：commitAdmin 慢时不能吃掉等待窗口。
	waitCtx, waitCancel := context.WithTimeout(r.Context(), s.deleteWait+2*time.Second)
	defer waitCancel()
	confirmed, err := s.waitPlayerDeleted(waitCtx, req.UID, p.CreatedTS)
	if err != nil {
		s.log.l.Warn("玩家档案删除未确认", "uid", req.UID, "err", err)
		// 只有「等待窗口内未确认」才是 504（指令可能稍后执行）；轮询期间的存储
		// 故障按 500 返回，避免把数据库错误报成网关超时。
		if !errors.Is(err, errPlayerDeleteUnconfirmed) &&
			!errors.Is(err, context.DeadlineExceeded) && !errors.Is(err, context.Canceled) {
			httpError(w, http.StatusInternalServerError, "等待服务器确认删除失败："+err.Error())
			return
		}
		httpError(w, http.StatusGatewayTimeout,
			"删除指令已提交，但服务器尚未确认完成；请稍后刷新列表核对，避免重复提交")
		return
	}
	// 前面的 delete_player 表示「指令已受理」；档案消失后再补一条完成态审计。
	// gameserver 删除成功后也会写同一条（504 / 延迟完成场景），store 负责去重。
	if confirmed {
		if aerr := s.writePlayerDeleteDoneAudit(aw.admin, strconv.FormatInt(req.UID, 10), p.Name); aerr != nil {
			s.log.l.Warn("玩家档案删除完成审计写入失败", "uid", req.UID, "err", aerr)
		}
	}
	writeJSON(w, map[string]any{"ok": true})
}

// writePlayerDeleteDoneAudit 写完成态审计。
// 用独立的短超时上下文：客户端在确认后立刻断开时请求 ctx 会被取消，审计不能跟着丢。
// 去重条件由 store 统一维护：每个受理的删除请求最多一条完成记录，UID 复用时
// 第二次删除仍会新增；gameserver 删除成功后也会写同一条，先写者生效。
func (s *Server) writePlayerDeleteDoneAudit(admin, target, detail string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	return s.db.WritePlayerDeleteDoneAudit(ctx, admin, target, detail)
}

// waitPlayerDeleted 轮询「受理时的原档案」是否已消失，返回是否确认完成。
// 只看 profile 是否存在会把「删除后玩家立刻重登建号」误报成超时：重登由
// EnsureLoginProfile 清墓碑并建全新档案，因此还要比较受理时记下的 created_ts。
func (s *Server) waitPlayerDeleted(ctx context.Context, uid int64, createdTS float64) (bool, error) {
	if s.deleteWait <= 0 {
		return false, errPlayerDeleteUnconfirmed
	}
	deadline := time.Now().Add(s.deleteWait)
	ticker := time.NewTicker(150 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return false, ctx.Err()
		case <-ticker.C:
			cur, err := s.db.GetProfile(ctx, uid)
			if errors.Is(err, sql.ErrNoRows) {
				return true, nil
			}
			if err != nil {
				return false, err
			}
			if cur.CreatedTS != createdTS {
				// 原档案已删，当前是玩家重登后新建的档案；删除本身已成功。
				return true, nil
			}
			if time.Now().After(deadline) {
				return false, errPlayerDeleteUnconfirmed
			}
		}
	}
}

// handleAbout 返回 README.md，供管理后台「关于」页展示。
// 优先读取发布包内的本地文件；缺失时回退到编译期内嵌副本。
func (s *Server) handleAbout(w http.ResponseWriter, r *http.Request) {
	content := rf4server.README
	if path, err := findLocalFile("README.md"); err == nil {
		if local, err := readLocalTextFile(path); err == nil {
			content = local
		}
	}
	writeJSON(w, map[string]string{"content": content})
}

// handleReleaseNotes 读取发布包根目录的「发布说明.md」。
// 打包脚本会在发布包根目录生成该文件；同时兼容从 bin/ 目录启动。
func (s *Server) handleReleaseNotes(w http.ResponseWriter, r *http.Request) {
	path, err := s.findReleaseNotes()
	if err != nil {
		httpError(w, http.StatusNotFound, err.Error())
		return
	}
	content, err := readLocalTextFile(path)
	if err != nil {
		httpError(w, http.StatusInternalServerError, "读取发布说明失败: "+err.Error())
		return
	}
	writeJSON(w, map[string]string{
		"filename": releaseNotesFilename,
		"content":  content,
	})
}

func (s *Server) findReleaseNotes() (string, error) {
	if s.releaseNotesPath != "" {
		info, err := os.Stat(s.releaseNotesPath)
		if err != nil || info.IsDir() {
			return "", fmt.Errorf("未找到 %s；请从完整发布包启动，或先执行打包流程", releaseNotesFilename)
		}
		return s.releaseNotesPath, nil
	}
	path, err := findLocalFile(releaseNotesFilename)
	if err != nil {
		return "", fmt.Errorf("未找到 %s；请从完整发布包启动，或先执行打包流程", releaseNotesFilename)
	}
	return path, nil
}

func findLocalFile(name string) (string, error) {
	seen := map[string]struct{}{}
	var candidates []string
	add := func(dir string) {
		if dir == "" {
			return
		}
		path := filepath.Clean(filepath.Join(dir, name))
		if _, ok := seen[path]; ok {
			return
		}
		seen[path] = struct{}{}
		candidates = append(candidates, path)
	}
	if cwd, err := os.Getwd(); err == nil {
		add(cwd)
		add(filepath.Dir(cwd))
	}
	if exe, err := os.Executable(); err == nil {
		dir := filepath.Dir(exe)
		add(dir)
		add(filepath.Dir(dir))
	}
	for _, path := range candidates {
		if info, err := os.Stat(path); err == nil && !info.IsDir() {
			return path, nil
		}
	}
	return "", fmt.Errorf("未找到 %s", name)
}

func readLocalTextFile(path string) (string, error) {
	info, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	if info.Size() > 4<<20 {
		return "", fmt.Errorf("文件超过 4 MiB")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	return strings.TrimPrefix(string(raw), "\ufeff"), nil
}

func (s *Server) handleAudit(w http.ResponseWriter, r *http.Request) {
	limit, _ := strconv.ParseInt(r.URL.Query().Get("limit"), 10, 64)
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	entries, err := s.db.AuditList(r.Context(), limit)
	if err != nil {
		httpError(w, 500, err.Error())
		return
	}
	if entries == nil {
		entries = make([]*store.AuditEntry, 0)
	}
	writeJSON(w, entries)
}

// ---- HTTP 辅助 ----

func readJSON(r *http.Request, v any) error {
	defer r.Body.Close()
	b, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(v)
}

func httpError(w http.ResponseWriter, code int, msg string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": msg})
}

func mustJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

var _ = logging.Attrs
