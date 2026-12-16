package store

import (
	"context"
	"path/filepath"
	"strconv"
	"testing"
)

// openAccountTestDB 建一个迁移完毕的临时库。
func openAccountTestDB(t *testing.T) *DB {
	t.Helper()
	db, err := Open(filepath.Join(t.TempDir(), "account.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := db.Migrate(); err != nil {
		t.Fatal(err)
	}
	return db
}

// TestCreateAccountAllocatesDistinctUids 断言连续建号的 UID 互不相同，
// 且从 userid_start+AccountUIDOffset 起单调递增。
//
// 「读计数器 → 分配 → 写回」必须全在一个事务里：拆开会让两名玩家拿到同一个
// UID，进而共用一份档案与背包。
func TestCreateAccountAllocatesDistinctUids(t *testing.T) {
	db := openAccountTestDB(t)
	ctx := context.Background()
	const start int64 = 1000001
	seen := map[int64]bool{}
	for i := 0; i < 8; i++ {
		acc, err := db.CreateAccount(ctx, AccountInput{
			Username:     "angler" + string(rune('a'+i)),
			PasswordSHA1: "x",
		}, start)
		if err != nil {
			t.Fatalf("建号失败: %v", err)
		}
		if seen[acc.Userid] {
			t.Fatalf("UID 重复: %d", acc.Userid)
		}
		seen[acc.Userid] = true
	}
	first := start + AccountUIDOffset
	if !seen[first] {
		t.Fatalf("第一个账号 UID 应为 %d，实际分配集合 %v", first, seen)
	}
}

// TestCreateAccountRejectsDuplicateUsername 断言重名（大小写不敏感）返回 ErrAccountExists。
func TestCreateAccountRejectsDuplicateUsername(t *testing.T) {
	db := openAccountTestDB(t)
	ctx := context.Background()
	if _, err := db.CreateAccount(ctx, AccountInput{Username: "Angler", PasswordSHA1: "x"}, 1000001); err != nil {
		t.Fatalf("首次建号失败: %v", err)
	}
	_, err := db.CreateAccount(ctx, AccountInput{Username: "angler", PasswordSHA1: "y"}, 1000001)
	if err != ErrAccountExists {
		t.Fatalf("重名建号应返回 ErrAccountExists，实际 %v", err)
	}
}

// TestAccountLookupIsCaseInsensitive 断言账号名大小写不敏感。
func TestAccountLookupIsCaseInsensitive(t *testing.T) {
	db := openAccountTestDB(t)
	ctx := context.Background()
	if _, err := db.CreateAccount(ctx, AccountInput{Username: "Angler", PasswordSHA1: "abc"}, 1000001); err != nil {
		t.Fatalf("建号失败: %v", err)
	}
	acc, found, err := db.LookupAccountByUsername(ctx, "ANGLER")
	if err != nil || !found {
		t.Fatalf("应命中账号，found=%v err=%v", found, err)
	}
	if acc.Username != "Angler" {
		t.Fatalf("用户名应保留原始大小写，实际 %q", acc.Username)
	}
}

// TestAccountDisableRoundTrip 断言停用状态可写可读，且新号默认 active。
func TestAccountDisableRoundTrip(t *testing.T) {
	db := openAccountTestDB(t)
	ctx := context.Background()
	acc, err := db.CreateAccount(ctx, AccountInput{Username: "angler", PasswordSHA1: "abc"}, 1000001)
	if err != nil {
		t.Fatalf("建号失败: %v", err)
	}
	if acc.Status != AccountStatusActive {
		t.Fatalf("新账号状态应为 active，实际 %q", acc.Status)
	}
	disabled := AccountStatusDisabled
	updated, err := db.UpdateAccount(ctx, acc.Userid, AccountUpdate{Status: &disabled}, "admin")
	if err != nil {
		t.Fatalf("停用失败: %v", err)
	}
	if updated.Status != AccountStatusDisabled {
		t.Fatalf("停用后状态应为 disabled，实际 %q", updated.Status)
	}
	// 非法状态必须被拒绝。
	bad := "bogus"
	if _, err := db.UpdateAccount(ctx, acc.Userid, AccountUpdate{Status: &bad}, "admin"); err == nil {
		t.Fatal("非法状态应被拒绝")
	}
}

// TestUpdateAccountRejectsUnknownUserid 断言更新不存在账号返回 ErrAccountNotFound。
func TestUpdateAccountRejectsUnknownUserid(t *testing.T) {
	db := openAccountTestDB(t)
	note := "hi"
	if _, err := db.UpdateAccount(context.Background(), 999999, AccountUpdate{Note: &note}, "admin"); err != ErrAccountNotFound {
		t.Fatalf("应返回 ErrAccountNotFound，实际 %v", err)
	}
}

// TestCreateAccountCreatesLinkedProfile 断言创建账号时同事务创建关联玩家档案（默认与用户名相同，支持自定义昵称）。
func TestCreateAccountCreatesLinkedProfile(t *testing.T) {
	db := openAccountTestDB(t)
	ctx := context.Background()
	accDefault, err := db.CreateAccount(ctx, AccountInput{Username: "123", PasswordSHA1: "abc"}, 1000001)
	if err != nil {
		t.Fatalf("建号失败: %v", err)
	}
	pDef, err := db.GetProfile(ctx, accDefault.Userid)
	if err != nil {
		t.Fatalf("应自动创建默认档案: %v", err)
	}
	if pDef.Name != "123" {
		t.Fatalf("默认昵称应与用户名一致为 123，实际 %q", pDef.Name)
	}

	accCustom, err := db.CreateAccount(ctx, AccountInput{
		Username: "angler_nick", PasswordSHA1: "abc", Nickname: " 老钓友 ",
	}, 1000001)
	if err != nil {
		t.Fatalf("带昵称建号失败: %v", err)
	}
	pCustom, err := db.GetProfile(ctx, accCustom.Userid)
	if err != nil {
		t.Fatalf("应自动创建关联档案: %v", err)
	}
	if pCustom.Name != "老钓友" {
		t.Fatalf("关联档案昵称应为 老钓友，实际 %q", pCustom.Name)
	}
}

// TestDeleteAccountAndProfileClearsAllPlayerData 断言删除账号并清档会删除 gw_account、profile、item 等全部玩家数据。
func TestDeleteAccountAndProfileClearsAllPlayerData(t *testing.T) {
	db := openAccountTestDB(t)
	ctx := context.Background()
	acc, err := db.CreateAccount(ctx, AccountInput{Username: "angler", PasswordSHA1: "abc"}, 1000001)
	if err != nil {
		t.Fatalf("建号失败: %v", err)
	}
	if _, err := db.SQL.ExecContext(ctx,
		`INSERT INTO item(guid, uid, item_id, container, qty, fields_json) VALUES(?,?,?,?,?,?)`,
		"item-del-1", acc.Userid, "worm_01", "backpack", 1, "[]"); err != nil {
		t.Fatalf("写入物品失败: %v", err)
	}
	if _, err := db.SQL.ExecContext(ctx, `INSERT INTO gw_token(token, info_json, expires) VALUES(?,?,?)`,
		"tok-del-1", `{"userid":`+strconv.FormatInt(acc.Userid, 10)+`}`, 9999999999.0); err != nil {
		t.Fatalf("写入 token 失败: %v", err)
	}

	deletedAcc, profileDeleted, err := db.DeleteAccountAndProfile(ctx, acc.Userid)
	if err != nil {
		t.Fatalf("删除账号及档案失败: %v", err)
	}
	if deletedAcc.Userid != acc.Userid || !profileDeleted {
		t.Fatalf("返回值异常: acc=%+v profileDeleted=%v", deletedAcc, profileDeleted)
	}
	if _, found, err := db.LookupAccountByUserid(ctx, acc.Userid); err != nil || found {
		t.Fatalf("账号应已删除，found=%v err=%v", found, err)
	}
	if _, err := db.GetProfile(ctx, acc.Userid); err == nil {
		t.Fatal("关联角色档案应已被删除")
	}
	var itemCount int
	if err := db.SQL.QueryRowContext(ctx, `SELECT COUNT(*) FROM item WHERE uid=?`, acc.Userid).Scan(&itemCount); err != nil {
		t.Fatal(err)
	}
	if itemCount != 0 {
		t.Fatalf("关联物品应已清空，实得 %d", itemCount)
	}
	var tokCount int
	if err := db.SQL.QueryRowContext(ctx, `SELECT COUNT(*) FROM gw_token WHERE token='tok-del-1'`).Scan(&tokCount); err != nil {
		t.Fatal(err)
	}
	if tokCount != 0 {
		t.Fatalf("关联网关 token 应已吊销，实得 %d", tokCount)
	}
}

// TestDeleteProfileAloneKeepsAccountForFreshRelogin 断言仅删档案会保留登录账号，且重登可用 EnsureLoginProfile 重建新档。
func TestDeleteProfileAloneKeepsAccountForFreshRelogin(t *testing.T) {
	db := openAccountTestDB(t)
	ctx := context.Background()
	acc, err := db.CreateAccount(ctx, AccountInput{Username: "angler", PasswordSHA1: "abc", Nickname: "旧角色"}, 1000001)
	if err != nil {
		t.Fatalf("建号失败: %v", err)
	}
	if _, err := db.SQL.ExecContext(ctx,
		`INSERT INTO item(guid, uid, item_id, container, qty, fields_json) VALUES(?,?,?,?,?,?)`,
		"item-reset-1", acc.Userid, "worm_01", "backpack", 1, "[]"); err != nil {
		t.Fatalf("写入物品失败: %v", err)
	}
	if _, err := db.DeletePlayerProfile(ctx, acc.Userid); err != nil {
		t.Fatalf("仅删除档案失败: %v", err)
	}
	if _, found, err := db.LookupAccountByUserid(ctx, acc.Userid); err != nil || !found {
		t.Fatalf("仅删档案不应删除登录账号: found=%v err=%v", found, err)
	}
	if _, err := db.GetProfile(ctx, acc.Userid); err == nil {
		t.Fatal("旧档案应已清空")
	}
	fresh, err := db.EnsureLoginProfile(ctx, acc.Userid)
	if err != nil {
		t.Fatalf("重登建新档失败: %v", err)
	}
	if fresh.Name != "angler" || fresh.Level != 1 {
		t.Fatalf("重登应创建与账号同名的全新档案，实际 %+v", fresh)
	}
}

// TestUpdateAccountPasswordRevokesGatewayTokens 断言后台改密或停用账号会吊销该账号全部网关 token 与 handoff。
func TestUpdateAccountPasswordRevokesGatewayTokens(t *testing.T) {
	db := openAccountTestDB(t)
	ctx := context.Background()
	acc, err := db.CreateAccount(ctx, AccountInput{Username: "angler", PasswordSHA1: "old-sha1"}, 1000001)
	if err != nil {
		t.Fatalf("建号失败: %v", err)
	}
	other, err := db.CreateAccount(ctx, AccountInput{Username: "other", PasswordSHA1: "other-sha1"}, 1000001)
	if err != nil {
		t.Fatalf("建对照号失败: %v", err)
	}

	insertTok := func(token string, uid int64) {
		if _, err := db.SQL.ExecContext(ctx, `INSERT INTO gw_token(token, info_json, expires) VALUES(?,?,?)`,
			token, `{"userid":`+strconv.FormatInt(uid, 10)+`}`, 9999999999.0); err != nil {
			t.Fatalf("写入 gw_token 失败: %v", err)
		}
		if _, err := db.SQL.ExecContext(ctx, `INSERT INTO gw_handoff(token, state_json, saved_at) VALUES(?,?,?)`,
			token, `{}`, 1.0); err != nil {
			t.Fatalf("写入 gw_handoff 失败: %v", err)
		}
	}
	countTok := func(table, token string) int {
		var n int
		if err := db.SQL.QueryRowContext(ctx, `SELECT COUNT(*) FROM `+table+` WHERE token=?`, token).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}

	insertTok("tok-pwd-1", acc.Userid)
	insertTok("tok-other-1", other.Userid)

	note := "仅改备注"
	if _, err := db.UpdateAccount(ctx, acc.Userid, AccountUpdate{Note: &note}, "admin"); err != nil {
		t.Fatalf("修改备注失败: %v", err)
	}
	if countTok("gw_token", "tok-pwd-1") != 1 || countTok("gw_handoff", "tok-pwd-1") != 1 {
		t.Fatalf("仅修改备注不应吊销既有会话令牌")
	}

	newSHA1 := "new-sha1"
	if _, err := db.UpdateAccount(ctx, acc.Userid, AccountUpdate{PasswordSHA1: &newSHA1}, "admin"); err != nil {
		t.Fatalf("改密失败: %v", err)
	}
	if countTok("gw_token", "tok-pwd-1") != 0 || countTok("gw_handoff", "tok-pwd-1") != 0 {
		t.Fatalf("后台改密后旧 gw_token / gw_handoff 应已吊销")
	}
	if countTok("gw_token", "tok-other-1") != 1 || countTok("gw_handoff", "tok-other-1") != 1 {
		t.Fatalf("不应误删其他账号的会话令牌")
	}

	disabled := AccountStatusDisabled
	if _, err := db.UpdateAccount(ctx, other.Userid, AccountUpdate{Status: &disabled}, "admin"); err != nil {
		t.Fatalf("停用账号失败: %v", err)
	}
	if countTok("gw_token", "tok-other-1") != 0 || countTok("gw_handoff", "tok-other-1") != 0 {
		t.Fatalf("停用账号后旧 gw_token / gw_handoff 应已吊销")
	}
}
