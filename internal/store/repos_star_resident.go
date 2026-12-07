package store

import (
	"context"
	"database/sql"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
)

func unixNow() int64 { return time.Now().Unix() }

// 明星居民状态：1=在池（发鱼+榜单），0=被玩家留下（榜单+鱼池同时移除）。
const (
	StarResidentInPool  int64 = 1
	StarResidentRemoved int64 = 0
)

// StarResident 一条明星居民（公共鱼）。字段与旧 NamedFish 完全兼容，
// 因此 repos2.go 用 type NamedFish = StarResident 做别名，历史调用可继续编译。
// TS/CatchTS 分别来自新表的 created_ts / last_catch_ts，语义与旧表一致。
type StarResident struct {
	FishID  string
	Species string
	Name    string
	Owner   string
	Place   string
	WeightG int64
	LengthM float64
	Grade   int64
	TS      float64 // created_ts，命名时刻
	Catches int64
	// CatchID/Bait 来自兼容层，新表没有独立列；保留字段只为旧调用签名。
	CatchID int64
	Bait    string
	UID     int64
	CatchTS float64 // last_catch_ts，最后钓获时刻
	State   int64
}

// StarResidentCatch 一条钓获历史，对应官方 24/24 的 history 条目。
// ID 是钓获玩家 UID（官方 history.id），不是自增行号。
type StarResidentCatch struct {
	ID       int64 // 玩家 UID
	FishID   string
	CaughtAt float64 // Unix 秒，钓获时刻
	WeightG  int64
	LengthM  float64
	Bait     string
}

// namedFishPlacePrefix 把 level_019_american_pond / loc16_31 / lvl_016_03
// 统一归一到 level_NNN_ 前缀；空白返回空串。手册 §8 的权威口径。
func namedFishPlacePrefix(place string) string {
	place = strings.TrimSpace(place)
	if place == "" {
		return ""
	}
	if strings.HasPrefix(place, "level_") {
		body := place[len("level_"):]
		if i := strings.IndexByte(body, '_'); i > 0 {
			body = body[:i]
		}
		n, err := strconv.Atoi(body)
		if err != nil || n <= 0 {
			return ""
		}
		return "level_" + fmt03(n) + "_"
	}
	return sublocPrefix(place)
}

// starPlaceMatches 判断存储的 place 是否命中查询口径：
// 精确相等、level 前缀归一相等都算命中；给精确场景名（非 level_ 开头）时
// 只认精确相等，不按水域放宽。手册 §8。
func starPlaceMatches(stored, query string) bool {
	if stored == query {
		return true
	}
	if strings.HasPrefix(query, "level_") {
		q := namedFishPlacePrefix(query)
		return q != "" && namedFishPlacePrefix(stored) == q
	}
	return false
}

func scanStarResident(scanner interface{ Scan(...any) error }) (*StarResident, error) {
	sr := &StarResident{}
	err := scanner.Scan(&sr.FishID, &sr.Species, &sr.Name, &sr.Owner, &sr.Place,
		&sr.WeightG, &sr.LengthM, &sr.Grade, &sr.TS, &sr.Catches, &sr.UID,
		&sr.CatchTS, &sr.State)
	if err != nil {
		return nil, err
	}
	return sr, nil
}

const starResidentSelect = `SELECT fish_id, species, name, COALESCE(owner,''), COALESCE(place,''),
	COALESCE(weight_g,0), COALESCE(length_m,0), COALESCE(grade,0), COALESCE(created_ts,0),
	COALESCE(catches,0), COALESCE(uid,0), COALESCE(last_catch_ts,0), COALESCE(state,1)
	FROM star_resident`

// StarResidentGet 按稳定 GUID 取一条明星居民。
func (d *DB) StarResidentGet(ctx context.Context, fishID string) (*StarResident, error) {
	if d == nil || d.SQL == nil || fishID == "" {
		return nil, sql.ErrNoRows
	}
	row := d.SQL.QueryRowContext(ctx, starResidentSelect+` WHERE fish_id=?`, fishID)
	return scanStarResident(row)
}

// StarResidentIsNamed 报告该鱼是否已被命名（含被留下的鱼：GUID 仍唯一）。
func (d *DB) StarResidentIsNamed(ctx context.Context, fishID string) bool {
	if d == nil || d.SQL == nil || fishID == "" {
		return false
	}
	var n int
	_ = d.SQL.QueryRowContext(ctx, `SELECT COUNT(*) FROM star_resident WHERE fish_id=?`, fishID).Scan(&n)
	return n > 0
}

// StarResidentInsert 首次命名：同事务写本体 + 首条 history。并发下只有第一个
// INSERT 成功，冲突报错而不是把 ON CONFLICT DO NOTHING 的 0 行误报成功。
func (d *DB) StarResidentInsert(ctx context.Context, sr *StarResident, first *StarResidentCatch) error {
	if sr == nil || sr.FishID == "" {
		return fmt.Errorf("缺少明星居民 fish_id")
	}
	tx, err := d.SQL.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	now := sr.TS
	if now == 0 {
		now = float64(unixNow())
	}
	// 首次命名（first 非空）catches 自动置 1；兼容旧 NamedFishInsert 的
	// 无 history 调用尊重调用方传入的 catches。
	catches := sr.Catches
	if first != nil {
		catches = 1
	}
	res, err := tx.ExecContext(ctx, `
		INSERT INTO star_resident(fish_id,species,name,owner,uid,place,grade,weight_g,length_m,catches,state,created_ts,updated_ts,last_catch_ts)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT (fish_id) DO NOTHING`,
		sr.FishID, sr.Species, sr.Name, sr.Owner, sr.UID, sr.Place, sr.Grade,
		sr.WeightG, sr.LengthM, catches, StarResidentInPool, now, now, sr.CatchTS)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return fmt.Errorf("star resident %s already exists", sr.FishID)
	}
	if first != nil {
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO star_resident_catch(fish_id,uid,caught_ts,weight_g,length_m,bait)
			VALUES(?,?,?,?,?,?)`,
			sr.FishID, first.ID, first.CaughtAt, first.WeightG, first.LengthM, first.Bait); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// StarResidentNoteCatch 放生（14/6）：写本次钓获历史快照 → 当前体重按比例增长 →
// 回池 state=1。历史与 catch_log 都是 insert-only，增长只更新当前体型。
func (d *DB) StarResidentNoteCatch(ctx context.Context, fishID, place string, c StarResidentCatch, growth float64) error {
	if fishID == "" || d == nil || d.SQL == nil {
		return nil
	}
	tx, err := d.SQL.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	var oldW int64
	var oldL float64
	var state int64
	if err := tx.QueryRowContext(ctx,
		`SELECT COALESCE(weight_g,0), COALESCE(length_m,0), COALESCE(state,1) FROM star_resident WHERE fish_id=?`,
		fishID).Scan(&oldW, &oldL, &state); err != nil {
		return err
	}
	if state != StarResidentInPool {
		return fmt.Errorf("star resident %s already removed", fishID)
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO star_resident_catch(fish_id,uid,caught_ts,weight_g,length_m,bait)
		VALUES(?,?,?,?,?,?)`,
		fishID, c.ID, c.CaughtAt, c.WeightG, c.LengthM, c.Bait); err != nil {
		return err
	}
	delta := int64(math.Round(float64(oldW) * growth))
	if delta < 1 {
		delta = 1
	}
	newW := oldW + delta
	newL := oldL
	if oldW > 0 && oldL > 0 {
		newL = round5(oldL * math.Cbrt(float64(newW)/float64(oldW)))
	}
	now := float64(unixNow())
	var err2 error
	if place != "" {
		_, err2 = tx.ExecContext(ctx, `
			UPDATE star_resident
			SET weight_g=?, length_m=?, catches=catches+1, last_catch_ts=?, updated_ts=?, place=?,
			    state=?
			WHERE fish_id=?`, newW, newL, c.CaughtAt, now, place, StarResidentInPool, fishID)
	} else {
		_, err2 = tx.ExecContext(ctx, `
			UPDATE star_resident
			SET weight_g=?, length_m=?, catches=catches+1, last_catch_ts=?, updated_ts=?, state=?
			WHERE fish_id=?`, newW, newL, c.CaughtAt, now, StarResidentInPool, fishID)
	}
	if err2 != nil {
		return err2
	}
	return tx.Commit()
}

// StarResidentNoteKeep 入护（14/5）：仅当 state=InPool 时写最后一条历史并把
// state 置 Removed；已移除时重复调用为空操作（幂等）。
func (d *DB) StarResidentNoteKeep(ctx context.Context, fishID string, c StarResidentCatch) error {
	if fishID == "" || d == nil || d.SQL == nil {
		return nil
	}
	tx, err := d.SQL.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	var state int64
	if err := tx.QueryRowContext(ctx,
		`SELECT COALESCE(state,1) FROM star_resident WHERE fish_id=?`, fishID).Scan(&state); err != nil {
		if err == sql.ErrNoRows {
			return nil
		}
		return err
	}
	if state != StarResidentInPool {
		return nil
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO star_resident_catch(fish_id,uid,caught_ts,weight_g,length_m,bait)
		VALUES(?,?,?,?,?,?)`,
		fishID, c.ID, c.CaughtAt, c.WeightG, c.LengthM, c.Bait); err != nil {
		return err
	}
	now := float64(unixNow())
	if _, err := tx.ExecContext(ctx, `
		UPDATE star_resident SET state=?, last_catch_ts=?, updated_ts=? WHERE fish_id=?`,
		StarResidentRemoved, c.CaughtAt, now, fishID); err != nil {
		return err
	}
	return tx.Commit()
}

// StarResidentNoteRecatch 兼容旧调用：只把 catches+1，不写历史。
// 生产路径禁止用它替代 NoteCatch。
func (d *DB) StarResidentNoteRecatch(ctx context.Context, fishID string) error {
	if fishID == "" || d == nil || d.SQL == nil {
		return nil
	}
	res, err := d.SQL.ExecContext(ctx,
		`UPDATE star_resident SET catches=catches+1 WHERE fish_id=?`, fishID)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return fmt.Errorf("star resident %s not found", fishID)
	}
	return nil
}

// StarResidentList 读取某水域在池的明星居民榜单。Go 侧按归一前缀过滤，
// 兼容 level key 与旧 loc/lvl 场景名；place 为空返回全部。
func (d *DB) StarResidentList(ctx context.Context, place string) ([]StarResident, error) {
	out := []StarResident{}
	if d == nil || d.SQL == nil {
		return out, nil
	}
	rows, err := d.SQL.QueryContext(ctx, starResidentSelect+` WHERE state=? ORDER BY weight_g DESC`, StarResidentInPool)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		sr, err := scanStarResident(rows)
		if err != nil {
			return out, err
		}
		if place == "" || starPlaceMatches(sr.Place, place) {
			out = append(out, *sr)
		}
	}
	return out, rows.Err()
}

// StarResidentCandidates 发鱼候选：state=1 且同鱼种；place 为空的老数据不限水域。
func (d *DB) StarResidentCandidates(ctx context.Context, place, species string) ([]StarResident, error) {
	out := []StarResident{}
	if d == nil || d.SQL == nil || species == "" {
		return out, nil
	}
	rows, err := d.SQL.QueryContext(ctx,
		starResidentSelect+` WHERE state=? AND species=? ORDER BY fish_id`, StarResidentInPool, species)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		sr, err := scanStarResident(rows)
		if err != nil {
			return out, err
		}
		if sr.Place == "" || starPlaceMatches(sr.Place, place) {
			out = append(out, *sr)
		}
	}
	return out, rows.Err()
}

// StarResidentHistoryList 读取一条明星居民的全部钓获历史（时间升序）。
// 权威数据源是 star_resident_catch，不再从 catch_log 反推。
func (d *DB) StarResidentHistoryList(ctx context.Context, fishID string) ([]StarResidentCatch, error) {
	out := []StarResidentCatch{}
	if d == nil || d.SQL == nil || fishID == "" {
		return out, nil
	}
	rows, err := d.SQL.QueryContext(ctx, `
		SELECT COALESCE(uid,0), caught_ts, weight_g, length_m, COALESCE(bait,'')
		FROM star_resident_catch WHERE fish_id=? ORDER BY caught_ts, id`, fishID)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var c StarResidentCatch
		if err := rows.Scan(&c.ID, &c.CaughtAt, &c.WeightG, &c.LengthM, &c.Bait); err != nil {
			return out, err
		}
		c.FishID = fishID
		out = append(out, c)
	}
	return out, rows.Err()
}

// namedHistoryFromStar 把新表历史转成兼容层 NamedFishHistory 形状。
func namedHistoryFromStar(in []StarResidentCatch) []NamedFishHistory {
	out := make([]NamedFishHistory, 0, len(in))
	for _, c := range in {
		out = append(out, NamedFishHistory{
			ID: c.ID, WeightG: c.WeightG, LengthM: c.LengthM, Bait: c.Bait,
			TS: c.CaughtAt, CaughtAt: c.CaughtAt,
		})
	}
	return out
}

func round5(v float64) float64 {
	return math.Round(v*100000) / 100000
}
