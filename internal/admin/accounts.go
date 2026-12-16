// 玩家账号管理：管理员在后台创建/改密/停用/删除玩家登录账号。
//
// 产品约束（本功能的核心边界）：
//
//  1. 玩家账号有两个入口：个人中心自助注册（/portal/api/register）与管理员在此创建；
//     两边都落到 gw_account，账号数据/userid 完全共用。
//  2. 玩家账号只用于「游戏登录 + 个人中心」，不具备任何后台权限——
//     后台鉴权走独立的 admin_user 表 + JWT（见 api.go），玩家账号不在那张表里，
//     因此玩家账号的密码在后台登录接口上必然校验失败。
//
// 去掉邀请码后，邀请码表与相关逻辑不再参与注册准入。
package admin

import (
	"context"
	"crypto/sha1"
	"database/sql"
	"encoding/hex"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"rf4server/internal/store"
)

// accountView 是后台列表项。绝不返回 password_sha1。
type accountView struct {
	Userid    int64   `json:"userid"`
	Username  string  `json:"username"`
	Status    string  `json:"status"`
	Note      string  `json:"note"`
	CreatedBy string  `json:"created_by"`
	CreatedTS float64 `json:"created_ts"`
	UpdatedTS float64 `json:"updated_ts"`
	// HasProfile 表示该 UID 已有角色档案；ProfileName / ProfileLevel 用于后台联动展示。
	HasProfile   bool   `json:"has_profile"`
	ProfileName  string `json:"profile_name,omitempty"`
	ProfileLevel int64  `json:"profile_level,omitempty"`
}

func newAccountView(a store.Account, hasProfile bool, profileName string, profileLevel int64) accountView {
	status := a.Status
	if status == "" {
		status = store.AccountStatusActive
	}
	return accountView{
		Userid: a.Userid, Username: a.Username, Status: status, Note: a.Note,
		CreatedBy: a.CreatedBy, CreatedTS: a.CreatedTS, UpdatedTS: a.UpdatedTS,
		HasProfile: hasProfile, ProfileName: profileName, ProfileLevel: profileLevel,
	}
}

// handleAccountList 列出全部玩家账号。
func (s *Server) handleAccountList(w http.ResponseWriter, r *http.Request) {
	list, err := s.db.ListAccounts(r.Context())
	if err != nil {
		httpError(w, 500, "读取玩家账号失败")
		return
	}
	out := make([]accountView, 0, len(list))
	for _, a := range list {
		name, level, hasProfile := s.accountProfile(r, a.Userid)
		out = append(out, newAccountView(a, hasProfile, name, level))
	}
	writeJSON(w, out)
}

// accountProfile 判断该 UID 是否已有角色档案；读失败按「没有」处理。
func (s *Server) accountProfile(r *http.Request, uid int64) (string, int64, bool) {
	p, err := s.db.GetProfile(r.Context(), uid)
	if err != nil || p == nil {
		return "", 0, false
	}
	return p.Name, p.Level, true
}

type accountCreateRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
	Note     string `json:"note"`
	Nickname string `json:"nickname"`
}

// handleAccountCreate 创建普通玩家账号并原子创建关联玩家档案。
//
// 这是本次功能的主入口：管理员在后台建号，玩家拿这组用户名/密码去登录游戏。
func (s *Server) handleAccountCreate(w http.ResponseWriter, r *http.Request) {
	var req accountCreateRequest
	if err := readJSON(r, &req); err != nil {
		httpError(w, 400, "参数错误")
		return
	}
	username := strings.TrimSpace(req.Username)
	if !usernameValid(username) {
		httpError(w, 400, "用户名需为 3-20 位字母、数字或下划线")
		return
	}
	// 配置单账号名是保留名：建同名玩家账号会遮蔽旧存档的按 IP 身份。
	if s.cfg.Username != "" && strings.EqualFold(username, s.cfg.Username) {
		httpError(w, 409, "该用户名已被后台占用，请换一个")
		return
	}
	// 本地定制：与 portal 注册/改密一致，只要求密码非空；不强制 6-64 位。
	if err := store.ValidatePassword(req.Password); err != nil {
		httpError(w, 400, err.Error())
		return
	}
	nickname := strings.TrimSpace(req.Nickname)
	if utf8.RuneCountInString(nickname) > 24 {
		httpError(w, 400, "角色昵称不能超过 24 个字符")
		return
	}
	account, err := s.db.CreateAccount(r.Context(), store.AccountInput{
		Username:     username,
		PasswordSHA1: sha1Hex(req.Password),
		Note:         req.Note,
		CreatedBy:    adminOf(r),
		Nickname:     nickname,
	}, s.useridStart())
	if err != nil {
		if errors.Is(err, store.ErrAccountExists) {
			httpError(w, 409, "该用户名已被注册")
			return
		}
		httpError(w, 500, "创建账号失败")
		return
	}
	name, level, hasProfile := s.accountProfile(r, account.Userid)
	_ = s.db.AccountLog(r.Context(), account.Userid, account.Username,
		"create", adminOf(r), "由后台创建玩家账号")
	_ = s.db.AuditLogWrite(r.Context(), adminOf(r), "player_account_create",
		account.Username, mustJSON(map[string]any{"userid": account.Userid, "note": req.Note, "nickname": name}))
	writeJSON(w, newAccountView(*account, hasProfile, name, level))
}

type accountUpdateRequest struct {
	Userid   int64   `json:"userid"`
	Password *string `json:"password"`
	Status   *string `json:"status"`
	Note     *string `json:"note"`
}

// handleAccountUpdate 改密 / 停用启用 / 改备注。用户名不可改。
func (s *Server) handleAccountUpdate(w http.ResponseWriter, r *http.Request) {
	var req accountUpdateRequest
	if err := readJSON(r, &req); err != nil || req.Userid <= 0 {
		httpError(w, 400, "参数错误")
		return
	}
	patch := store.AccountUpdate{Status: req.Status, Note: req.Note}
	if req.Password != nil {
		if err := store.ValidatePassword(*req.Password); err != nil {
			httpError(w, 400, err.Error())
			return
		}
		hash := sha1Hex(*req.Password)
		patch.PasswordSHA1 = &hash
	}
	if patch.PasswordSHA1 == nil && patch.Status == nil && patch.Note == nil {
		httpError(w, 400, "没有需要更新的字段")
		return
	}
	updated, err := s.db.UpdateAccount(r.Context(), req.Userid, patch, adminOf(r))
	if err != nil {
		if errors.Is(err, store.ErrAccountNotFound) {
			httpError(w, 404, "玩家账号不存在")
			return
		}
		httpError(w, 400, err.Error())
		return
	}
	action := "update"
	detail := mustJSON(map[string]any{
		"password_changed": patch.PasswordSHA1 != nil,
		"status":           deref(patch.Status),
	})
	if patch.PasswordSHA1 != nil {
		action = "password_reset"
	}
	_ = s.db.AccountLog(r.Context(), updated.Userid, updated.Username, action, adminOf(r), detail)
	_ = s.db.AuditLogWrite(r.Context(), adminOf(r), "player_account_"+action,
		updated.Username, detail)
	name, level, hasProfile := s.accountProfile(r, updated.Userid)
	writeJSON(w, newAccountView(*updated, hasProfile, name, level))
}

type accountDeleteRequest struct {
	Userid int64 `json:"userid"`
}

// handleAccountDelete 删除玩家账号并连带清空对应玩家档案。
//
// 先删除 gw_account 与网关登录 token 阻止玩家重新接入，再清空玩家档案：
// 若 gameserver 在线则投递 delete_profile 指令并等待确认（保证踢掉在线会话不回写）；
// 若 gameserver 离线则直接调用 store.DeletePlayerProfile 清空玩家数据。
func (s *Server) handleAccountDelete(w http.ResponseWriter, r *http.Request) {
	var req accountDeleteRequest
	if err := readJSON(r, &req); err != nil || req.Userid <= 0 {
		httpError(w, 400, "参数错误")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()

	if _, found, err := s.db.LookupAccountByUserid(ctx, req.Userid); err != nil {
		s.log.l.Error("读取玩家账号失败", "userid", req.Userid, "err", err)
		httpError(w, 500, "读取玩家账号失败")
		return
	} else if !found {
		httpError(w, 404, "玩家账号不存在")
		return
	}

	p, err := s.db.GetProfile(ctx, req.Userid)
	if err != nil {
		if !errors.Is(err, sql.ErrNoRows) {
			s.log.l.Error("读取玩家档案失败", "uid", req.Userid, "err", err)
			httpError(w, http.StatusInternalServerError, "读取玩家档案失败")
			return
		}
		p = nil
	}

	admin := adminOf(r)
	deleted, err := s.db.DeleteAccount(ctx, req.Userid)
	if err != nil {
		if errors.Is(err, store.ErrAccountNotFound) {
			httpError(w, 404, "玩家账号不存在")
			return
		}
		httpError(w, 500, "删除账号失败")
		return
	}
	_ = s.db.AccountLog(ctx, deleted.Userid, deleted.Username,
		"delete", admin, "由后台删除玩家账号并清空对应档案")
	_ = s.db.AuditLogWrite(ctx, admin, "player_account_delete",
		deleted.Username, mustJSON(req))

	if p == nil {
		writeJSON(w, map[string]any{"deleted": true, "userid": req.Userid, "profile_deleted": false})
		return
	}

	targetUID := strconv.FormatInt(req.Userid, 10)
	if s.onlineUIDs(ctx) != nil {
		aw := adminWrite{admin: admin}
		aw.push(mustJSON(map[string]any{"op": "delete_profile", "uid": req.Userid, "admin": admin}))
		aw.audit("delete_player", targetUID, p.Name)
		if !s.commitAdmin(ctx, w, aw) {
			return
		}
		waitCtx, waitCancel := context.WithTimeout(r.Context(), s.deleteWait+2*time.Second)
		defer waitCancel()
		confirmed, werr := s.waitPlayerDeleted(waitCtx, req.Userid, p.CreatedTS)
		if werr != nil {
			s.log.l.Warn("删除账号后清理玩家档案未确认", "uid", req.Userid, "err", werr)
			if !errors.Is(werr, errPlayerDeleteUnconfirmed) &&
				!errors.Is(werr, context.DeadlineExceeded) && !errors.Is(werr, context.Canceled) {
				httpError(w, http.StatusInternalServerError, "删除确认失败："+werr.Error())
				return
			}
			httpError(w, http.StatusGatewayTimeout, "删除请求已提交，等待玩家档案清理确认")
			return
		}
		if confirmed {
			if aerr := s.writePlayerDeleteDoneAudit(aw.admin, targetUID, p.Name); aerr != nil {
				s.log.l.Warn("玩家档案删除完成审计写入失败", "uid", req.Userid, "err", aerr)
			}
		}
		writeJSON(w, map[string]any{"deleted": true, "userid": req.Userid, "profile_deleted": true})
		return
	}

	if _, derr := s.db.DeletePlayerProfile(ctx, req.Userid); derr != nil && !errors.Is(derr, store.ErrPlayerNotFound) {
		s.log.l.Error("删除账号后清空玩家档案失败", "uid", req.Userid, "err", derr)
		httpError(w, 500, "清空玩家档案失败")
		return
	}
	_ = s.db.AuditLogWrite(ctx, admin, "delete_player", targetUID, p.Name)
	if aerr := s.writePlayerDeleteDoneAudit(admin, targetUID, p.Name); aerr != nil {
		s.log.l.Warn("玩家档案删除完成审计写入失败", "uid", req.Userid, "err", aerr)
	}
	writeJSON(w, map[string]any{"deleted": true, "userid": req.Userid, "profile_deleted": true})
}

// handleAccountLogs 读取账号生命周期日志（userid<=0 时读全部）。
func (s *Server) handleAccountLogs(w http.ResponseWriter, r *http.Request) {
	uid, _ := strconv.ParseInt(r.URL.Query().Get("userid"), 10, 64)
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	logs, err := s.db.ListAccountLogs(r.Context(), uid, limit)
	if err != nil {
		httpError(w, 500, "读取账号日志失败")
		return
	}
	writeJSON(w, logs)
}

// useridStart 返回账号 UID 分配基数（gateway.userid_start）。
// admin 进程不直接持有 gateway 配置，这里读共享 kv；读不到时用默认值。
func (s *Server) useridStart() int64 {
	// admin 与 gateway 共享同一个库：gateway 首次登录时会把 userid_seq 写进 kv。
	// 账号 UID 必须与按 IP 发的 UID 区间分开（+AccountUIDOffset），因此这里只取基数。
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if v, ok, err := s.db.KVGet(ctx, "userid_start"); err == nil && ok {
		if n, convErr := strconv.ParseInt(strings.TrimSpace(v), 10, 64); convErr == nil && n > 0 {
			return n
		}
	}
	return defaultUseridStart
}

// defaultUseridStart 与 config 的 gateway.userid_start 默认值保持一致。
const defaultUseridStart = 1000001

// usernameValid 复用注册接口的用户名格式约束。
func usernameValid(name string) bool {
	if len(name) < 3 || len(name) > 20 {
		return false
	}
	for _, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '_':
		default:
			return false
		}
	}
	return true
}

// sha1Hex 是 SHA1(明文密码) 的小写十六进制。
//
// 与游戏登录保持一致：4.0.25034 客户端只上报 SHA1，服务端无法用 bcrypt。
// 后台建号时把明文转成同一个值落库，玩家才能用这组密码登录游戏。
func sha1Hex(value string) string {
	sum := sha1.Sum([]byte(value))
	return hex.EncodeToString(sum[:])
}

func deref(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}
