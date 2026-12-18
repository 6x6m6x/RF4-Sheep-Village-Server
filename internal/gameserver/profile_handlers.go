package gameserver

import (
	"time"

	"rf4server/internal/proto"
)

// ---------------------------------------------------------------------------
// 3/20 change_name / 3/21 change_region / 3/23 邮箱验证码
// ---------------------------------------------------------------------------

// hChangeName 处理 3/20 改名：读取首个非空字符串，写入 profile，
// 然后返回数据库中的完整档案 307。空名称交给兜底链。
func hChangeName(ctx *Ctx) ([]byte, bool) {
	srv := ctx.Sess.Srv
	if !srv.requireDB(ctx) {
		return nil, false
	}
	name := argFirstStr(ctx.Tree)
	if name == "" {
		return nil, false // 交给兜底链
	}
	cctx := ctx.Sess.pushCtx()
	// 昵称即登录名：3/20 改名必须同步 gw_account.username，否则旧名仍能登录。
	if err := srv.DB.RenameAccount(cctx, ctx.Sess.Userid, name, time.Now().Unix()); err != nil {
		ctx.Log.Warn("3/20 改名落库失败", "err", err)
		return nil, false
	}
	ctx.Log.Info("3/20 改名", "name", name)
	return replyProfile307(ctx)
}

// hChangeRegion 处理 3/21 换区：读取首个非空字符串或整数作为区域，
// 以字符串形式写入 profile，然后返回完整档案 307。无参数时仅返回当前档案。
func hChangeRegion(ctx *Ctx) ([]byte, bool) {
	srv := ctx.Sess.Srv
	if !srv.requireDB(ctx) {
		return nil, false
	}
	if region, has := argFirstStrOrInt(ctx.Tree); has {
		if _, err := srv.DB.SQL.ExecContext(ctx.Sess.pushCtx(),
			`UPDATE profile SET region=?, updated_ts=? WHERE uid=?`,
			region, float64(time.Now().Unix()), ctx.Sess.Userid); err != nil {
			ctx.Log.Warn("3/21 换区落库失败", "err", err)
		} else {
			ctx.Log.Info("3/21 换区", "region", region)
		}
	}
	return replyProfile307(ctx)
}

// hVerifyEmail 处理 3/23 邮箱验证。请求为 [token, code]。
//
// 当前没有验证码校验依据，因此接受任意提交。处理器把 3/22 保存在
// email_pending 中的邮箱写入 profile，清除挂起状态，设置 email_verified，
// 并返回数据库中的完整档案 307。
func hVerifyEmail(ctx *Ctx) ([]byte, bool) {
	srv := ctx.Sess.Srv
	if !srv.requireDB(ctx) {
		return nil, false
	}
	strs := argStringsTop(ctx.Tree)
	token, code := "", ""
	if len(strs) > 0 {
		token = strs[0]
	}
	if len(strs) > 1 {
		code = strs[1]
	}
	// 邮箱来自 3/22 写入的 email_pending，支持 map 和裸字符串两种形态。
	// 没有挂起邮箱时仍返回当前档案，保持重复请求幂等。
	email := ""
	if v, ok := ctx.Sess.GetState("email_pending"); ok && v != nil {
		switch t := v.(type) {
		case map[string]any:
			if s, isStr := t["email"].(string); isStr {
				email = s
			}
		case string:
			email = t
		}
	}
	cctx := ctx.Sess.pushCtx()
	if email != "" {
		if _, err := srv.DB.SQL.ExecContext(cctx,
			`UPDATE profile SET email=?, updated_ts=? WHERE uid=?`,
			email, float64(time.Now().Unix()), ctx.Sess.Userid); err != nil {
			ctx.Log.Warn("3/23 邮箱落库失败", "err", err)
		}
	}
	ctx.Sess.SetState("email_pending", nil) // 清除挂起邮箱
	ctx.Sess.SetState("email_verified", true)
	ctx.Log.Info("3/23 邮箱验证 -> 回档案", "token", token, "hasCode", code != "")
	return replyProfile307(ctx)
}

// replyProfile307 构造并返回数据库中的完整档案 307，供 3/20、3/21、3/23 共用。
func replyProfile307(ctx *Ctx) ([]byte, bool) {
	tree, err := ctx.Sess.Srv.BuildProfile307W(ctx.Sess.pushCtx(), ctx.Sess.Userid,
		ctx.Sess.Srv.profileClockBase(ctx.Sess.pushCtx(), ctx.Sess.Userid))
	if err != nil {
		ctx.Log.Warn("307 构造失败", "err", err)
		return nil, false
	}
	body, err := proto.EncodeValue(tree, ctx.Sess.Table())
	if err != nil {
		return nil, false
	}
	return body, true
}
