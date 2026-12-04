package store

import (
	"context"
	"database/sql"
	"errors"
	"strconv"
	"strings"
	"time"
)

// 欢乐时光资格跟随会员，但时长仍是每天 1 小时：永久会员有长期资格，
// 限时会员在到期前有资格，非会员没有资格；所有有资格玩家共享同一份
// 每日 60 分钟额度，按 Asia/Shanghai 本地日重置。
// happy_hour / happy_hour_exp 列保留但不再作为真值来源；
// happy_hour_state 记录当天已消耗的活跃钓鱼时长。

// 资格类型历史枚举（会员类型同为 0/1/2，保留常量便于对照）。
const (
	HappyHourNone      = int64(0)
	HappyHourLimited   = int64(1)
	HappyHourUnlimited = int64(2)
)

// HappyHourDefaultDailyMinutes 是未配置时的默认每日额度（分钟）。
// 实际额度由 tunables.happy_hour_daily_minutes 控制，后台「游戏参数」可改。
const HappyHourDefaultDailyMinutes = int64(60)

const (
	HappyHourMinDailyMinutes = int64(1)
	HappyHourMaxDailyMinutes = int64(24 * 60)
)

// HappyHourDefaultDailyMillis 是默认每日额度对应的毫秒数。
const HappyHourDefaultDailyMillis = HappyHourDefaultDailyMinutes * 60 * 1000

// HappyHourMemberMillis 历史常量：会员每日欢乐时光额度（1 小时）。
// 保留供旧代码兼容；新逻辑走 tunables.happy_hour_daily_minutes。
const HappyHourMemberMillis = HappyHourDefaultDailyMillis

// HappyHourUnlimitedSeconds 历史哨兵，仅供旧后台展示兼容，不再表示无限时长。
const HappyHourUnlimitedSeconds = int64(9999 * 60)

var happyHourZone = time.FixedZone("Asia/Shanghai", 8*60*60)

// happyHourDailyMillis 把配置值解析成毫秒；非法值回退默认 60 分钟。
func happyHourDailyMillis(raw string) int64 {
	n, err := strconv.ParseInt(strings.TrimSpace(raw), 10, 64)
	if err != nil || n < HappyHourMinDailyMinutes || n > HappyHourMaxDailyMinutes {
		return HappyHourDefaultDailyMillis
	}
	return n * 60 * 1000
}

type HappyHourEntitlement struct {
	Qualified bool `json:"qualified"`
	// Unlimited 只表示永久会员类型；欢乐时光仍受每日额度限制。
	Unlimited bool  `json:"unlimited"`
	ExpiresAt int64 `json:"expires_at"`
	// RemainingSeconds 是会员剩余秒数；永久会员为 0，由每日额度决定。
	RemainingSeconds int64 `json:"remaining_seconds"`
}

// HappyHourEntitled 按会员类型和到期时间计算欢乐时光资格。
func HappyHourEntitled(kind, expiresAt, now int64) HappyHourEntitlement {
	if kind == HappyHourUnlimited {
		return HappyHourEntitlement{Qualified: true, Unlimited: true}
	}
	if kind == HappyHourLimited && expiresAt > now {
		return HappyHourEntitlement{Qualified: true, ExpiresAt: expiresAt, RemainingSeconds: expiresAt - now}
	}
	return HappyHourEntitlement{ExpiresAt: expiresAt}
}

type HappyHourStatus struct {
	Enabled          bool    `json:"enabled"`
	Qualified        bool    `json:"qualified"`
	Unlimited        bool    `json:"unlimited"`
	ExpiresAt        int64   `json:"expires_at"`
	Started          bool    `json:"started"`
	Active           bool    `json:"active"`
	RemainingSeconds int64   `json:"remaining_seconds"`
	XPBonus          float64 `json:"xp_bonus"`
	BiteBonus        float64 `json:"bite_bonus"`
	ProficiencyBonus float64 `json:"proficiency_bonus"`
}

func happyHourDay(now time.Time) string { return now.In(happyHourZone).Format("2006-01-02") }

// happyHourStatus 把每日额度剩余与会员剩余取小后写入展示字段。
func happyHourStatus(enabled bool, ent HappyHourEntitlement, started, active bool, used, daily int64) HappyHourStatus {
	remaining := int64(0)
	if ent.Qualified {
		remaining = max(int64(0), daily-used)
		if !ent.Unlimited && ent.RemainingSeconds*1000 < remaining {
			remaining = max(int64(0), ent.RemainingSeconds*1000)
		}
	}
	r := HappyHourStatus{Enabled: enabled, Qualified: ent.Qualified, Unlimited: ent.Unlimited, ExpiresAt: ent.ExpiresAt,
		Started: started, RemainingSeconds: (remaining + 999) / 1000}
	r.Active = enabled && ent.Qualified && active && remaining > 0
	if r.Active {
		r.XPBonus, r.BiteBonus, r.ProficiencyBonus = .5, .1, .25
	}
	return r
}

func happyHourEntitlementTx(ctx context.Context, tx *sql.Tx, uid, now int64) (HappyHourEntitlement, error) {
	var kind, expires int64
	err := tx.QueryRowContext(ctx, `SELECT COALESCE(membership,0),COALESCE(membership_exp,0) FROM profile WHERE uid=?`, uid).
		Scan(&kind, &expires)
	if errors.Is(err, sql.ErrNoRows) {
		return HappyHourEntitlement{}, nil
	}
	if err != nil {
		return HappyHourEntitlement{}, err
	}
	return HappyHourEntitled(kind, expires, now), nil
}

func (d *DB) happyHourEntitlement(ctx context.Context, uid, now int64) (HappyHourEntitlement, error) {
	var kind, expires int64
	err := d.SQL.QueryRowContext(ctx, `SELECT COALESCE(membership,0),COALESCE(membership_exp,0) FROM profile WHERE uid=?`, uid).
		Scan(&kind, &expires)
	if errors.Is(err, sql.ErrNoRows) {
		return HappyHourEntitlement{}, nil
	}
	if err != nil {
		return HappyHourEntitlement{}, err
	}
	return HappyHourEntitled(kind, expires, now), nil
}

// AdvanceHappyHour 维护当天欢乐时光：start 表示首次抛竿/挖饵/制作触发激活；
// 激活后只要会话在线就按真实时间累计，离线、重登前的空档不补扣。
// 每日额度按本地日重置，跨日后需要重新触发激活。
func (d *DB) AdvanceHappyHour(ctx context.Context, uid int64, owner string, now time.Time, start, online, takeover bool, maxGap time.Duration) (HappyHourStatus, error) {
	tx, err := d.SQL.BeginTx(ctx, nil)
	if err != nil {
		return HappyHourStatus{}, err
	}
	defer tx.Rollback()
	// 先取得写锁，多个连接不能同时消费同一账户的时长。
	if _, err := tx.ExecContext(ctx, `UPDATE happy_hour_state SET active=active WHERE uid=?`, uid); err != nil {
		return HappyHourStatus{}, err
	}
	enabled := true
	var flag string
	if err := tx.QueryRowContext(ctx, `SELECT value FROM tunables WHERE key='happy_hour_enabled'`).Scan(&flag); err == nil {
		enabled = flag == "1"
	} else if !errors.Is(err, sql.ErrNoRows) {
		return HappyHourStatus{}, err
	}
	daily := HappyHourDefaultDailyMillis
	var raw string
	if err := tx.QueryRowContext(ctx, `SELECT value FROM tunables WHERE key='happy_hour_daily_minutes'`).Scan(&raw); err == nil {
		daily = happyHourDailyMillis(raw)
	} else if !errors.Is(err, sql.ErrNoRows) {
		return HappyHourStatus{}, err
	}
	ent, err := happyHourEntitlementTx(ctx, tx, uid, now.Unix())
	if err != nil {
		return HappyHourStatus{}, err
	}
	var day, previousOwner string
	var used, last int64
	var previousActive bool
	err = tx.QueryRowContext(ctx, `SELECT local_day,used_millis,last_tick,session_key,active FROM happy_hour_state WHERE uid=?`, uid).
		Scan(&day, &used, &last, &previousOwner, &previousActive)
	exists := err == nil
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return HappyHourStatus{}, err
	}
	millis, currentDay := now.UnixMilli(), happyHourDay(now)
	started := exists && day == currentDay
	if !started {
		// 新的一天从零开始；昨天的 active 不能跨天继续，也不能挡住新会话。
		used, last, previousActive = 0, millis, false
	}
	// 另一个在线会话仍在活跃时，新会话不能顶掉它，避免两个客户端同时吃加成。
	if exists && previousOwner != owner && (!takeover || previousActive && millis-last < max(30000, maxGap.Milliseconds())) {
		return happyHourStatus(enabled, ent, started, false, used, daily), nil
	}
	if started && exists && previousOwner == owner && previousActive {
		elapsed := max(int64(0), millis-last)
		if maxGap > 0 {
			elapsed = min(elapsed, maxGap.Milliseconds())
		}
		used = min(daily, used+elapsed)
	}
	if start && enabled && ent.Qualified {
		started = true
	}
	active := started && enabled && ent.Qualified && online && used < daily
	if !exists && !started {
		return happyHourStatus(enabled, ent, false, false, 0, daily), nil
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO happy_hour_state(uid,local_day,used_millis,last_tick,session_key,active)
		VALUES(?,?,?,?,?,?) ON CONFLICT(uid) DO UPDATE SET local_day=excluded.local_day,
		used_millis=excluded.used_millis,last_tick=excluded.last_tick,session_key=excluded.session_key,active=excluded.active`,
		uid, currentDay, used, millis, owner, active); err != nil {
		return HappyHourStatus{}, err
	}
	if err := tx.Commit(); err != nil {
		return HappyHourStatus{}, err
	}
	return happyHourStatus(enabled, ent, started, active, used, daily), nil
}

func (d *DB) GetHappyHourStatus(ctx context.Context, uid int64, now time.Time) (HappyHourStatus, error) {
	enabled := true
	if flag, found, err := d.TunableGet(ctx, "happy_hour_enabled"); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return HappyHourStatus{}, err
	} else if found {
		enabled = flag == "1"
	}
	daily := HappyHourDefaultDailyMillis
	if raw, found, err := d.TunableGet(ctx, "happy_hour_daily_minutes"); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return HappyHourStatus{}, err
	} else if found {
		daily = happyHourDailyMillis(raw)
	}
	ent, err := d.happyHourEntitlement(ctx, uid, now.Unix())
	if err != nil {
		return HappyHourStatus{}, err
	}
	var day string
	var used, last int64
	var active bool
	err = d.SQL.QueryRowContext(ctx, `SELECT local_day,used_millis,active,last_tick FROM happy_hour_state WHERE uid=?`, uid).
		Scan(&day, &used, &active, &last)
	if errors.Is(err, sql.ErrNoRows) || err == nil && day != happyHourDay(now) {
		return happyHourStatus(enabled, ent, false, false, 0, daily), nil
	}
	if err != nil {
		return HappyHourStatus{}, err
	}
	return happyHourStatus(enabled, ent, true, active && now.UnixMilli()-last <= 30000, used, daily), nil
}

// ResetHappyHour 清掉玩家当天的激活状态与已用额度，回到当天首次登录、
// 尚未抛竿/挖饵/制作之前的状态。
func (d *DB) ResetHappyHour(ctx context.Context, uid int64) error {
	_, err := d.SQL.ExecContext(ctx, `DELETE FROM happy_hour_state WHERE uid=?`, uid)
	return err
}
