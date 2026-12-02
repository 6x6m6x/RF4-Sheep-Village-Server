package store

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
)

// TestGetProfileCardMatchesGetProfile 验证 24/19 轻量卡查询与完整档案查询
// 在资料卡用到的 5 个字段上完全一致（含 region 空值与 avatar 缺列降级）。
// 这是把 24/19 从 GetProfile 切到 GetProfileCard 的安全网：行为零变化。
func TestGetProfileCardMatchesGetProfile(t *testing.T) {
	db := openSocialTestDB(t)
	ctx := context.Background()
	const uid = int64(1000001)
	if _, err := db.EnsureProfile(ctx, uid); err != nil {
		t.Fatal(err)
	}
	// 造一个有代表性的档案：非空昵称/头像/等级/角色/区域。
	if _, err := db.SQL.ExecContext(ctx,
		`UPDATE profile SET name=?, avatar=?, level=?, role=?, region=? WHERE uid=?`,
		"羊村老王", "https://example.com/a.png", 27, 2, "RU", uid); err != nil {
		t.Fatal(err)
	}
	full, err := db.GetProfile(ctx, uid)
	if err != nil {
		t.Fatal(err)
	}
	card, err := db.GetProfileCard(ctx, uid)
	if err != nil {
		t.Fatal(err)
	}
	if card.UID != full.UID || card.Name != full.Name || card.Avatar != full.Avatar ||
		card.Level != full.Level || card.Role != full.Role || card.Region != full.Region {
		t.Fatalf("资料卡字段与完整档案不一致: card=%+v full=%+v", card, full)
	}

	// region 为空串时 COALESCE 不生效（只对 NULL 生效），两路必须都保持空串。
	// 这里只要求与 GetProfile 一致，不改任何既有回落语义。
	if _, err := db.SQL.ExecContext(ctx, `UPDATE profile SET region='' WHERE uid=?`, uid); err != nil {
		t.Fatal(err)
	}
	full, _ = db.GetProfile(ctx, uid)
	card, _ = db.GetProfileCard(ctx, uid)
	if card.Region != full.Region {
		t.Fatalf("空 region 两路不一致: card=%q full=%q", card.Region, full.Region)
	}

	// 不存在的 uid 两路都应返回 sql.ErrNoRows（24/19 依赖此判空）。
	if _, err := db.GetProfileCard(ctx, 999999); err != sql.ErrNoRows {
		t.Fatalf("不存在的 uid 应返回 ErrNoRows, 实得 %v", err)
	}

	// 极旧库无 avatar 列时降级为空串，与 GetProfile 行为一致。
	oldDB, err := Open(filepath.Join(t.TempDir(), "old.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = oldDB.Close() })
	if _, err := oldDB.SQL.Exec(`CREATE TABLE profile(uid INTEGER PRIMARY KEY, name TEXT, level INTEGER DEFAULT 1, xp INTEGER DEFAULT 0, silver INTEGER DEFAULT 0, gold INTEGER DEFAULT 0, region TEXT, membership INTEGER DEFAULT 0, membership_exp INTEGER DEFAULT 0, stars INTEGER DEFAULT 0, bank INTEGER DEFAULT 0, email TEXT, role INTEGER DEFAULT 0, banned INTEGER DEFAULT 0, created_ts REAL DEFAULT 0, updated_ts REAL DEFAULT 0)`); err != nil {
		t.Fatal(err)
	}
	if _, err := oldDB.SQL.Exec(`INSERT INTO profile(uid,name,level,role,region) VALUES(1,'old',5,0,'CN')`); err != nil {
		t.Fatal(err)
	}
	oldCard, err := oldDB.GetProfileCard(context.Background(), 1)
	if err != nil {
		t.Fatalf("无 avatar 列应降级而非报错: %v", err)
	}
	oldFull, err := oldDB.GetProfile(context.Background(), 1)
	if err != nil {
		t.Fatalf("GetProfile 无 avatar 列应降级: %v", err)
	}
	if oldCard.Avatar != "" || oldFull.Avatar != "" || oldCard.Name != oldFull.Name {
		t.Fatalf("旧库降级不一致: card=%+v full=%+v", oldCard, oldFull)
	}
}
