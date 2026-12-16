package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	"fmt"
	"time"
)

func execCatchLog(ctx context.Context, q dbtx, query string, args ...any) error {
	_, err := q.ExecContext(ctx, query, args...)
	return err
}

// CatchLogInsert 记录一次新增钓获；入护重试由 KeepFishingCatch 按鱼 GUID 去重。
// 钓法快照未知（0）时使用，正常钓获请用 CatchLogInsertTackle。
func (d *DB) CatchLogInsert(ctx context.Context, uid int64, loc string, spot int64, fishKey, nameZh string, weightG int64, lengthM float64, source, bait string, grade, xp, silver int64, locLevel string) error {
	return d.CatchLogInsertTackle(ctx, uid, loc, spot, fishKey, nameZh, weightG, lengthM,
		source, bait, grade, xp, silver, locLevel, 0)
}

// CatchLogInsertTackle 同上，并写入钓法大类快照（1=浮钓 2=路亚 3=底钓 11=海钓，0=未知）。
// 321 统计的浮钓/路亚/底钓纪录卡与竿/钓组聚合按该列分族，缺快照只能回退旧口径。
func (d *DB) CatchLogInsertTackle(ctx context.Context, uid int64, loc string, spot int64, fishKey, nameZh string, weightG int64, lengthM float64, source, bait string, grade, xp, silver int64, locLevel string, tackleCat int64) error {
	var identifier [16]byte
	if _, err := rand.Read(identifier[:]); err != nil {
		return err
	}
	// 保留亚秒精度，避免同秒事件排序退化；记录卡时间可精确到 100ns。
	ts := float64(time.Now().UnixNano()) / 1e9
	return execCatchLog(ctx, d.SQL, `
		INSERT INTO catch_log(ts, loc, spot, fish_key, name_zh, weight_g, length_m, source,
		                      bait, grade, xp, silver, loc_level, uid, catch_guid, tackle_cat)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		ts, loc, spot, fishKey, nameZh, weightG, lengthM, source,
		bait, grade, xp, silver, locLevel, uid, fmt.Sprintf("%x", identifier), tackleCat)
}

// 恢复记录不写钓法和钩子，沿用库默认值。冲突交给恢复事务处理。
func insertRestoredCatchLogTx(ctx context.Context, tx *sql.Tx, uid int64, level, loc string, now float64, r CatchRecord, guid string) error {
	return execCatchLog(ctx, tx, `INSERT INTO catch_log(ts,loc,spot,fish_key,name_zh,weight_g,length_m,source,bait,grade,xp,silver,loc_level,uid,catch_guid)
			VALUES(?,?,0,?,?,?,?,?,'',?,0,0,?,?,?)`,
		now, loc, r.FishKey, r.NameZh, r.WeightG, r.LengthM, restoredRecordSource, r.Grade, level, uid, guid)
}

// 入护补插与结算的 source 都是 SQL 字面量，仅结算在末尾追加 hook。
func catchLogFishArgs(uid int64, r CatchRecord, tackleCat int64) []any {
	return []any{r.TS, r.Loc, r.Spot, r.FishKey, r.NameZh, r.WeightG, r.LengthM,
		r.Bait, r.Grade, r.XP, r.Silver, r.LocLevel, uid, r.GUID, tackleCat}
}

func insertKeptCatchLogTx(ctx context.Context, tx *sql.Tx, e *KeepnetEntry, xp, silver int64) error {
	args := catchLogFishArgs(e.UID, CatchRecord{
		TS: e.TS, Loc: e.KeepLoc, Spot: e.KeepSpot, FishKey: e.Species, NameZh: e.NameZh,
		WeightG: e.WeightG, LengthM: e.LengthM, Bait: e.KeepBait, Grade: e.Cat,
		XP: xp, Silver: silver, LocLevel: e.KeepLevel, GUID: e.EchoGUID,
	}, e.TackleCat)
	return execCatchLog(ctx, tx, `INSERT INTO catch_log(
			ts,loc,spot,fish_key,name_zh,weight_g,length_m,source,bait,grade,xp,silver,loc_level,uid,catch_guid,tackle_cat)
			VALUES(?,?,?,?,?,?,?,'keep',?,?,?,?,?,?,?,?)
			ON CONFLICT(uid,source,catch_guid) WHERE catch_guid IS NOT NULL DO NOTHING`, args...)
}

// InsertSettledCatchLogTx 在结算事务中写入 source='catch'，重放时保留首条记录。
func InsertSettledCatchLogTx(ctx context.Context, tx *sql.Tx, uid int64, r CatchRecord, tackleCat int64, hook string) error {
	args := append(catchLogFishArgs(uid, r, tackleCat), hook)
	return execCatchLog(ctx, tx, `INSERT INTO catch_log(
		ts,loc,spot,fish_key,name_zh,weight_g,length_m,source,bait,grade,xp,silver,loc_level,uid,catch_guid,tackle_cat,hook)
		VALUES(?,?,?,?,?,?,?,'catch',?,?,?,?,?,?,?,?,?)
		ON CONFLICT(uid,source,catch_guid) WHERE catch_guid IS NOT NULL DO NOTHING`, args...)
}
