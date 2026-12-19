package store

import (
	"context"
	"database/sql"
	"time"
)

// AchievementState 是 player_achievements 的单条权威状态。
type AchievementState struct {
	AchID    int64
	Unlocked bool
	Progress float64
	Claimed  bool
	TS       float64
}

// AchievementDefinitions 返回协议展示顺序中的成就 id。
func (d *DB) AchievementDefinitions(ctx context.Context) ([]int64, error) {
	rows, err := d.SQL.QueryContext(ctx, `SELECT id FROM achievement_def ORDER BY sort, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]int64, 0, 130)
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// PlayerAchievementStates 返回指定玩家已有的成就状态；缺失行表示全零状态。
func (d *DB) PlayerAchievementStates(ctx context.Context, uid int64) (map[int64]AchievementState, error) {
	rows, err := d.SQL.QueryContext(ctx, `
		SELECT ach_id, unlocked, progress, claimed, ts
		FROM player_achievements WHERE uid=?`, uid)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[int64]AchievementState)
	for rows.Next() {
		var st AchievementState
		var unlocked, claimed int64
		if err := rows.Scan(&st.AchID, &unlocked, &st.Progress, &claimed, &st.TS); err != nil {
			return nil, err
		}
		st.Unlocked = unlocked != 0
		st.Claimed = claimed != 0
		out[st.AchID] = st
	}
	return out, rows.Err()
}

// UnlockAchievement 幂等解锁；完成时间只在首次写入时落库。
func (d *DB) UnlockAchievement(ctx context.Context, uid, achID int64, progress, ts float64) error {
	if ts <= 0 {
		ts = float64(time.Now().Unix())
	}
	_, err := d.SQL.ExecContext(ctx, `
		INSERT INTO player_achievements(uid, ach_id, unlocked, progress, claimed, ts)
		VALUES(?, ?, 1, ?, 0, ?)
		ON CONFLICT(uid, ach_id) DO UPDATE SET
			unlocked=1,
			progress=CASE WHEN excluded.progress > player_achievements.progress
			              THEN excluded.progress ELSE player_achievements.progress END,
			ts=CASE WHEN player_achievements.ts > 0 THEN player_achievements.ts
			        ELSE excluded.ts END`,
		uid, achID, progress, ts)
	return err
}

// SetAchievementProgress 记录未解锁进度。
func (d *DB) SetAchievementProgress(ctx context.Context, uid, achID int64, progress float64) error {
	_, err := d.SQL.ExecContext(ctx, `
		INSERT INTO player_achievements(uid, ach_id, unlocked, progress, claimed, ts)
		VALUES(?, ?, 0, ?, 0, 0)
		ON CONFLICT(uid, ach_id) DO UPDATE SET progress=excluded.progress`,
		uid, achID, progress)
	return err
}

// ClaimAchievement 原子领取；unlocked=0 或已领取时返回 false。
func (d *DB) ClaimAchievement(ctx context.Context, uid, achID int64) (bool, error) {
	res, err := d.SQL.ExecContext(ctx, `
		UPDATE player_achievements SET claimed=1
		WHERE uid=? AND ach_id=? AND unlocked=1 AND claimed=0`, uid, achID)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// UnlockAndClaimAchievement 用一条 SQL 同时写入 unlocked=1 / progress / claimed=1，
// 返回本次是否首次点亮。客户端只有 claimed=1 会点亮图标，本模拟器无发奖链路，
// 所以解锁与点亮本就是同一次状态变更；单条 UPSERT 不会留下
// unlocked=1, claimed=0 的中间态，WHERE 子句保证已点亮的成就不再返回 true。
func (d *DB) UnlockAndClaimAchievement(ctx context.Context, uid, achID int64, progress, ts float64) (bool, error) {
	if ts <= 0 {
		ts = float64(time.Now().Unix())
	}
	res, err := d.SQL.ExecContext(ctx, `
		INSERT INTO player_achievements(uid, ach_id, unlocked, progress, claimed, ts)
		VALUES(?, ?, 1, ?, 1, ?)
		ON CONFLICT(uid, ach_id) DO UPDATE SET
			unlocked=1,
			progress=CASE WHEN excluded.progress > player_achievements.progress
			              THEN excluded.progress ELSE player_achievements.progress END,
			claimed=1,
			ts=CASE WHEN player_achievements.ts > 0 THEN player_achievements.ts
			        ELSE excluded.ts END
		WHERE player_achievements.claimed=0`,
		uid, achID, progress, ts)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// CatchRecord 是 catch_log 的个人纪录行，也是 3/17、24/22 与竞赛计分的数据源。
type CatchRecord struct {
	ID       int64
	TS       float64
	Loc      string
	Spot     int64
	FishKey  string
	NameZh   string
	WeightG  int64
	LengthM  float64
	Source   string
	Bait     string
	Grade    int64
	XP       int64
	Silver   int64
	LocLevel string
	// GUID 是这尾鱼的实例 guid（catch_log.catch_guid）。3/17 纪录卡的预览模型族
	// 与渔护/溜鱼必须由同一尾鱼推导（见 fishModelVariantForFish），缺了它就退化
	// 成鱼种默认族——也就是玩家在渔夫稀有鱼面板里看到的那个淘汰老模型。
	GUID string
	// 比赛严格过滤用的装备快照（tackle_cat 为 00055 原生列，其余为 00101 迁移）：
	// 0=未知/未限制。
	TackleCat int64 // 钓法大类 f16：1=浮钓 2=路亚 3=底钓 11=海钓
	RodType   int64 // 竿型 f20：item_def.attrs_json.fopbhlmkcpe
	RodPower  int64 // 竿强 f30：item_def.attrs_json.ndpfblpkagj
	RigType   int64 // 钓组 f18：fishing_state.rig_type
}

// PlayerCatchRecords 按记录顺序返回玩家的全部个人钓获。
func (d *DB) PlayerCatchRecords(ctx context.Context, uid int64) ([]CatchRecord, error) {
	rows, err := d.SQL.QueryContext(ctx, `
		SELECT id, COALESCE(ts,0), COALESCE(loc,''), COALESCE(spot,0),
		       COALESCE(fish_key,''), COALESCE(name_zh,''), COALESCE(weight_g,0),
		       COALESCE(length_m,0), COALESCE(source,''), COALESCE(bait,''),
		       COALESCE(grade,0), COALESCE(xp,0), COALESCE(silver,0), COALESCE(loc_level,''),
		       COALESCE(catch_guid,''), COALESCE(tackle_cat,0),
		       COALESCE(rod_type,0), COALESCE(rod_power,0), COALESCE(rig_type,0)
		FROM catch_log WHERE uid=? ORDER BY id`, uid)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]CatchRecord, 0)
	for rows.Next() {
		var r CatchRecord
		if err := rows.Scan(&r.ID, &r.TS, &r.Loc, &r.Spot, &r.FishKey, &r.NameZh,
			&r.WeightG, &r.LengthM, &r.Source, &r.Bait, &r.Grade, &r.XP, &r.Silver,
			&r.LocLevel, &r.GUID, &r.TackleCat, &r.RodType, &r.RodPower, &r.RigType); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// BestCatchByWater 返回玩家在指定水域/地点的最重纪录；water 为空时查该玩家全部纪录。
func (d *DB) BestCatchByWater(ctx context.Context, uid int64, water string) (*CatchRecord, error) {
	const cols = `id, COALESCE(ts,0), COALESCE(loc,''), COALESCE(spot,0),
		COALESCE(fish_key,''), COALESCE(name_zh,''), COALESCE(weight_g,0),
		COALESCE(length_m,0), COALESCE(source,''), COALESCE(bait,''),
		COALESCE(grade,0), COALESCE(xp,0), COALESCE(silver,0), COALESCE(loc_level,''),
		COALESCE(catch_guid,'')`
	var row *sql.Row
	if water == "" {
		row = d.SQL.QueryRowContext(ctx, `SELECT `+cols+` FROM catch_log
			WHERE uid=? AND COALESCE(fish_key,'')<>''
			ORDER BY weight_g DESC, ts ASC, id ASC LIMIT 1`, uid)
	} else {
		row = d.SQL.QueryRowContext(ctx, `SELECT `+cols+` FROM catch_log
			WHERE uid=? AND (loc=? OR loc_level=?) AND COALESCE(fish_key,'')<>''
			ORDER BY weight_g DESC, ts ASC, id ASC LIMIT 1`, uid, water, water)
	}
	var r CatchRecord
	err := row.Scan(&r.ID, &r.TS, &r.Loc, &r.Spot, &r.FishKey, &r.NameZh,
		&r.WeightG, &r.LengthM, &r.Source, &r.Bait, &r.Grade, &r.XP, &r.Silver,
		&r.LocLevel, &r.GUID)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &r, nil
}

// LeaderboardFilter 是 24/21「记录与排行榜」的筛选条件。
type LeaderboardFilter struct {
	SinceTS      float64 // >0 时只看该时间戳之后的渔获（周榜）；0 表示全部时间
	TackleCat    int64   // >=0 时只看该钓法大类（1 浮钓 / 2 路亚 / 3 底钓 / 11 海钓）；<0 不限
	PerFishLimit int64   // 每个鱼种最多几条纪录
	MaxFish      int64   // 最多取几个鱼种
}

// LeaderboardCatch 是排行榜上的一条渔获（不含钓法是给协议用的最小集）。
type LeaderboardCatch struct {
	FishKey  string
	LocLevel string
	Bait     string
	WeightG  int64
	XP       int64
	TS       float64
	UID      int64
	UserName string
	Avatar   string // profile.avatar，交给 gameserver 补成可加载的绝对 URL
}

// LeaderboardCatches 返回排行榜渔获：按鱼种分组、每组按重量降序取前 PerFishLimit 条。
// 排序口径与 BestCatchByWater 一致（weight_g DESC, ts ASC），保证同一尾鱼在各处口径相同。
func (d *DB) LeaderboardCatches(ctx context.Context, f LeaderboardFilter) ([]LeaderboardCatch, error) {
	perFish := f.PerFishLimit
	if perFish <= 0 {
		perFish = 3
	}
	rows, err := d.SQL.QueryContext(ctx, `
		SELECT fish_key, loc_level, bait, weight_g, xp, ts, uid, user_name, avatar FROM (
			SELECT c.fish_key AS fish_key,
			       COALESCE(c.loc_level,'') AS loc_level,
			       COALESCE(c.bait,'') AS bait,
			       COALESCE(c.weight_g,0) AS weight_g,
			       COALESCE(c.xp,0) AS xp,
			       COALESCE(c.ts,0) AS ts,
			       c.uid AS uid,
			       COALESCE(p.name,'') AS user_name,
			       COALESCE(p.avatar,'') AS avatar,
			       ROW_NUMBER() OVER (
			           PARTITION BY c.fish_key
			           ORDER BY COALESCE(c.weight_g,0) DESC, COALESCE(c.ts,0) ASC, c.id ASC
			       ) AS rn
			FROM catch_log c
			LEFT JOIN profile p ON p.uid = c.uid
			WHERE COALESCE(c.fish_key,'') <> ''
			  AND (? = 0 OR COALESCE(c.ts,0) >= ?)
			  AND (? < 0 OR COALESCE(c.tackle_cat,0) = ?)
		)
		WHERE rn <= ?
		ORDER BY fish_key, rn`,
		f.SinceTS, f.SinceTS, f.TackleCat, f.TackleCat, perFish)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]LeaderboardCatch, 0)
	for rows.Next() {
		var c LeaderboardCatch
		if err := rows.Scan(&c.FishKey, &c.LocLevel, &c.Bait, &c.WeightG,
			&c.XP, &c.TS, &c.UID, &c.UserName, &c.Avatar); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// TopPlayer 是 24/20「排行榜（最有经验的）」上的一行玩家。
type TopPlayer struct {
	UID       int64
	Name      string
	Level     int64
	XP        int64
	Avatar    string // profile.avatar，交给 gameserver 补成可加载的绝对 URL
	CreatedTS float64
	// PlaySeconds 累计在线秒数（kv 的 play_seconds:<uid>）；没有记录为 0。
	// 「游戏中的天」列与「玩家信息 → 统计」面板同口径：1 游戏日 = 1 真实小时。
	PlaySeconds int64
}

// TopPlayersByXP 返回按经验降序的玩家，用于 24/20。
// 只取有角色名且未被封禁的档案；排序 (xp DESC, uid ASC) 保证结果稳定可复现。
// 在线时长用 LEFT JOIN 一次取回（kv.k 是主键，按前缀拼键可走索引），
// 避免每行再查一次库。
func (d *DB) TopPlayersByXP(ctx context.Context, limit int64) ([]TopPlayer, error) {
	if limit <= 0 {
		limit = 50
	}
	rows, err := d.SQL.QueryContext(ctx, `
		SELECT p.uid, COALESCE(p.name,''), COALESCE(p.level,1), COALESCE(p.xp,0),
		       COALESCE(p.avatar,''), COALESCE(p.created_ts,0), COALESCE(CAST(k.v AS INTEGER),0)
		FROM profile p
		LEFT JOIN kv k ON k.k = ? || p.uid
		WHERE COALESCE(p.name,'') <> '' AND COALESCE(p.banned,0) = 0
		ORDER BY COALESCE(p.xp,0) DESC, p.uid ASC
		LIMIT ?`, playSecondsKeyPrefix, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]TopPlayer, 0, limit)
	for rows.Next() {
		var p TopPlayer
		if err := rows.Scan(&p.UID, &p.Name, &p.Level, &p.XP, &p.Avatar, &p.CreatedTS,
			&p.PlaySeconds); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}
