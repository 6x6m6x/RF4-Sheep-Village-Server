package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// gpdlbgpjhac 表示竞赛状态。
const (
	CompetitionAborted      int64 = 0
	CompetitionRegistration int64 = 1
	CompetitionRunning      int64 = 2
	CompetitionFinished     int64 = 3
	CompetitionCreated      int64 = 5
)

var (
	ErrCompetitionNotFound      = errors.New("competition not found")
	ErrCompetitionFull          = errors.New("competition full")
	ErrCompetitionForbidden     = errors.New("competition owner permission required")
	ErrCompetitionState         = errors.New("competition state does not allow this operation")
	ErrCompetitionNotMember     = errors.New("competition member required")
	ErrCompetitionOwnerCannotGo = errors.New("competition owner cannot kick self")
	// ErrCompetitionInsufficientFunds 报名时银币不足，报名与扣款在同一事务内回滚。
	ErrCompetitionInsufficientFunds = errors.New("insufficient silver for competition entry fee")
	// ErrCompetitionInsufficientGold 金币报名时 gold 不足，语义与银币版一致。
	ErrCompetitionInsufficientGold = errors.New("insufficient gold for competition entry fee")
)

// competitionFeeCurrency 费种：0/null=银币（受每日限额），1=金币（不受每日限额）。
// 与 gameserver.competitionCond.FeeCurrency 同一个字段，对应赛事对象 f11。
func competitionFeeCurrency(condJSON string) int64 {
	var cond struct {
		FeeCurrency int64 `json:"fee_currency,omitempty"`
	}
	if json.Unmarshal([]byte(condJSON), &cond) != nil {
		return 0
	}
	if cond.FeeCurrency == 1 {
		return 1
	}
	return 0
}

// competitionEntryFeeOf 从 CondJSON 取报名门票（协议单位，与 profile.silver/gold 同单位）。
// 与 gameserver.competitionCond.EntryFee 是同一个字段，玩家看到的 f10=1500 表示 15 银币。
func competitionEntryFeeOf(condJSON string) int64 {
	var cond struct {
		EntryFee int64 `json:"entry_fee,omitempty"`
	}
	if json.Unmarshal([]byte(condJSON), &cond) != nil || cond.EntryFee < 0 {
		return 0
	}
	return cond.EntryFee
}

// debitCompetitionEntryFeeTx 事务内扣报名门票并记流水。fee<=0（免门票）直接跳过。
// 银币（费种 0/null）：从 silver 扣，同时扣 307.f19 每日预算，不足返回 ErrCompetitionInsufficientFunds。
// 金币（费种 1）：从 gold 扣，不受每日预算约束，不足返回 ErrCompetitionInsufficientGold。
// 用 WHERE 余额>=? + RowsAffected 判断，让调用方回滚整个报名事务，
// 绝不允许"报名成功但没扣钱"或"扣了钱没报上名"。
func debitCompetitionEntryFeeTx(ctx context.Context, tx *sql.Tx, uid int64, fee int64, compID string, condJSON string) error {
	if fee <= 0 {
		return nil
	}
	now := float64(time.Now().Unix())
	// 报名玩家可能还没有 profile 行（全新账号），先补建再扣，避免 UPDATE 影响 0 行被误判为余额不足。
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO profile(uid, name, created_ts, updated_ts)
		VALUES(?, 'player', ?, ?) ON CONFLICT (uid) DO NOTHING`, uid, now, now); err != nil {
		return err
	}
	if competitionFeeCurrency(condJSON) == 1 {
		// 金币报名：不扣每日预算，直接扣 gold。
		res, err := tx.ExecContext(ctx, `
			UPDATE profile SET gold=gold-?, updated_ts=?
			WHERE uid=? AND gold>=?`, fee, now, uid, fee)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return ErrCompetitionInsufficientGold
		}
		_, err = tx.ExecContext(ctx, `
			INSERT INTO txn(uid, ts, kind, item_id, guid, silver_delta, gold_delta, note)
			VALUES(?, ?, 'competition_entry', NULL, ?, 0, ?, ?)`,
			uid, now, compID, -fee, fmt.Sprintf("competition %s entry fee (gold)", compID))
		return err
	}
	// 银币报名：先扣每日预算（官服 f19 随报名按门票递减）。
	if _, err := debitCompetitionBudgetTx(ctx, tx, uid, fee, time.Now()); err != nil {
		return err
	}
	res, err := tx.ExecContext(ctx, `
		UPDATE profile SET silver=silver-?, updated_ts=?
		WHERE uid=? AND silver>=?`, fee, now, uid, fee)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return ErrCompetitionInsufficientFunds
	}
	_, err = tx.ExecContext(ctx, `
		INSERT INTO txn(uid, ts, kind, item_id, guid, silver_delta, gold_delta, note)
		VALUES(?, ?, 'competition_entry', NULL, ?, ?, 0, ?)`,
		uid, now, compID, -fee, fmt.Sprintf("competition %s entry fee", compID))
	return err
}

// refundCompetitionBudgetTx 报名退款时返还每日预算（f19 = 上限 - 今日已花，退款即 remaining 回升）。
// 返还后不超过当日上限，避免反复退/扣刷高额度；跨日先重置。
func refundCompetitionBudgetTx(ctx context.Context, tx *sql.Tx, uid int64, fee int64, now time.Time) error {
	day := competitionBudgetDay(now)
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO competition_budget(uid,local_day,remaining) VALUES(?,?,?)
		ON CONFLICT(uid) DO UPDATE SET local_day=excluded.local_day, remaining=excluded.remaining
		WHERE competition_budget.local_day<>excluded.local_day`,
		uid, day, CompetitionBudgetDefault); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `
		UPDATE competition_budget SET remaining=MIN(?, remaining+?) WHERE uid=?`,
		CompetitionBudgetDefault, fee, uid)
	return err
}

// refundCompetitionEntryFeeTx 事务内退还报名门票：银币退 silver 且返还每日预算，金币退 gold。
// 用 kv(comp_entry_refunded_<compID>_<uid>) 防重复退款，重复调用直接跳过。
func refundCompetitionEntryFeeTx(ctx context.Context, tx *sql.Tx, uid int64, fee int64, compID, condJSON string) error {
	if fee <= 0 {
		return nil
	}
	key := fmt.Sprintf("comp_entry_refunded_%s_%d", compID, uid)
	var seen string
	err := tx.QueryRowContext(ctx, `SELECT v FROM kv WHERE k=?`, key).Scan(&seen)
	if err == nil {
		return nil // 已退过，幂等
	}
	if err != sql.ErrNoRows {
		return err
	}
	now := float64(time.Now().Unix())
	isGold := competitionFeeCurrency(condJSON) == 1
	if isGold {
		_, err = tx.ExecContext(ctx, `UPDATE profile SET gold=gold+?, updated_ts=? WHERE uid=?`, fee, now, uid)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `
			INSERT INTO txn(uid, ts, kind, item_id, guid, silver_delta, gold_delta, note)
			VALUES(?, ?, 'competition_refund', NULL, ?, 0, ?, ?)`,
			uid, now, compID, fee, fmt.Sprintf("competition %s entry refund (gold)", compID))
	} else {
		if err := refundCompetitionBudgetTx(ctx, tx, uid, fee, time.Now()); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE profile SET silver=silver+?, updated_ts=? WHERE uid=?`, fee, now, uid)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `
			INSERT INTO txn(uid, ts, kind, item_id, guid, silver_delta, gold_delta, note)
			VALUES(?, ?, 'competition_refund', NULL, ?, ?, 0, ?)`,
			uid, now, compID, fee, fmt.Sprintf("competition %s entry refund", compID))
	}
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO kv(k,v) VALUES(?, '1')`, key)
	return err
}

// AwardCompetitionPrize 结算后把奖金池发给冠军，整场只发一次
// （kv comp_prize_awarded_<compID> 存获奖 uid，重复调用返回 false 不重复发）。
// amount<=0 时不发。费种决定加 silver 还是 gold，与报名扣费币种一致。
func (d *DB) AwardCompetitionPrize(ctx context.Context, compID string, uid int64, amount int64, isGold bool) (bool, error) {
	if amount <= 0 || uid <= 0 {
		return false, nil
	}
	tx, err := d.SQL.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback() }()
	key := "comp_prize_awarded_" + compID
	var seen string
	err = tx.QueryRowContext(ctx, `SELECT v FROM kv WHERE k=?`, key).Scan(&seen)
	if err == nil {
		return false, nil // 已发过，幂等
	}
	if err != sql.ErrNoRows {
		return false, err
	}
	now := float64(time.Now().Unix())
	if isGold {
		_, err = tx.ExecContext(ctx, `UPDATE profile SET gold=gold+?, updated_ts=? WHERE uid=?`, amount, now, uid)
		if err != nil {
			return false, err
		}
		_, err = tx.ExecContext(ctx, `
			INSERT INTO txn(uid, ts, kind, item_id, guid, silver_delta, gold_delta, note)
			VALUES(?, ?, 'competition_prize', NULL, ?, 0, ?, ?)`,
			uid, now, compID, amount, fmt.Sprintf("competition %s prize (gold)", compID))
	} else {
		_, err = tx.ExecContext(ctx, `UPDATE profile SET silver=silver+?, updated_ts=? WHERE uid=?`, amount, now, uid)
		if err != nil {
			return false, err
		}
		_, err = tx.ExecContext(ctx, `
			INSERT INTO txn(uid, ts, kind, item_id, guid, silver_delta, gold_delta, note)
			VALUES(?, ?, 'competition_prize', NULL, ?, ?, 0, ?)`,
			uid, now, compID, amount, fmt.Sprintf("competition %s prize", compID))
	}
	if err != nil {
		return false, err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO kv(k,v) VALUES(?, ?)`, key, fmt.Sprint(uid)); err != nil {
		return false, err
	}
	if err = tx.Commit(); err != nil {
		return false, err
	}
	return true, nil
}

type Competition struct {
	ID          string
	Name        string
	State       int64
	Owner       int64
	MapKey      string
	MaxMembers  int64
	CondJSON    string
	CreatedTS   float64
	DurationSec int64
	StartedTS   float64
	FinishedTS  float64
	Members     []CompetitionMember
}

type CompetitionMember struct {
	UID   int64
	Team  int64
	Ready bool
}

type CompetitionResult struct {
	CompID    string
	UID       int64
	Rank      int64
	Score     int64
	WeightG   int64
	Grade     int64
	UpdatedTS float64
}

type CompetitionPatch struct {
	Name        *string
	MapKey      *string
	MaxMembers  *int64
	CondJSON    *string
	DurationSec *int64
}

const competitionCols = `id, COALESCE(name,''), state, owner, COALESCE(map_key,''),
	COALESCE(max_members,0), COALESCE(cond_json,''), COALESCE(created_ts,0),
	COALESCE(duration_sec,3600), COALESCE(started_ts,0), COALESCE(finished_ts,0)`

type competitionScanner interface {
	Scan(dest ...any) error
}

func scanCompetition(scanner competitionScanner, c *Competition) error {
	return scanner.Scan(&c.ID, &c.Name, &c.State, &c.Owner, &c.MapKey,
		&c.MaxMembers, &c.CondJSON, &c.CreatedTS, &c.DurationSec, &c.StartedTS, &c.FinishedTS)
}

func (d *DB) ListCompetitions(ctx context.Context, state *int64) ([]*Competition, error) {
	var (
		rows *sql.Rows
		err  error
	)
	if state == nil {
		// 官服行为：比赛结束后赛事从列表销毁。排除已结束(3)/已中止(0)，
		// 否则玩家一进游戏就在 6/1 列表看到历史赛事并反复弹确认结果。
		// 显式传 state 的调用（后台按状态筛选）保持原样，不受此过滤影响。
		rows, err = d.SQL.QueryContext(ctx,
			`SELECT `+competitionCols+` FROM competition WHERE state NOT IN (0,3) ORDER BY created_ts, id`)
	} else {
		rows, err = d.SQL.QueryContext(ctx, `SELECT `+competitionCols+` FROM competition WHERE state=? ORDER BY created_ts, id`, *state)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]*Competition, 0)
	for rows.Next() {
		c := &Competition{}
		if err := scanCompetition(rows, c); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	// 官服 6/1 实包：列表里每个赛事对象都带完整参赛者数组 f23。
	// 6/1 面板的"1/4 人"与"开始比赛"按钮都读这份数据，只查赛事主表会让
	// f23 为空，表现为 0/4 且房主按钮始终不可用。
	for _, c := range out {
		members, err := d.competitionMembers(ctx, c.ID)
		if err != nil {
			return nil, err
		}
		c.Members = members
	}
	return out, nil
}

func (d *DB) GetCompetition(ctx context.Context, compID string) (*Competition, error) {
	row := d.SQL.QueryRowContext(ctx, `SELECT `+competitionCols+` FROM competition WHERE id=?`, compID)
	c := &Competition{}
	if err := scanCompetition(row, c); err != nil {
		if err == sql.ErrNoRows {
			return nil, ErrCompetitionNotFound
		}
		return nil, err
	}
	members, err := d.competitionMembers(ctx, compID)
	if err != nil {
		return nil, err
	}
	c.Members = members
	return c, nil
}

func (d *DB) competitionMembers(ctx context.Context, compID string) ([]CompetitionMember, error) {
	// 官服 6/16 实包中房主排在第一位（f1=1），其余参赛者 f1=0。
	// 客户端按数组顺序识别房主/队长，按 uid 排序会在房主 uid 较大时
	// 把他排到后面，进而出现"人数算不上房主、开始按钮灰掉"。
	rows, err := d.SQL.QueryContext(ctx, `
		SELECT uid, team, ready FROM competition_member WHERE comp_id=?
		ORDER BY team DESC, rowid`, compID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanCompetitionMembers(rows)
}

func scanCompetitionMembers(rows *sql.Rows) ([]CompetitionMember, error) {
	out := make([]CompetitionMember, 0)
	for rows.Next() {
		var m CompetitionMember
		var ready int64
		if err := rows.Scan(&m.UID, &m.Team, &ready); err != nil {
			return nil, err
		}
		m.Ready = ready != 0
		out = append(out, m)
	}
	return out, rows.Err()
}

// ActiveCompetitionForUser 只返回仍在报名/进行中/创建态的赛事，不回退历史。
//
// 官服行为：比赛结束后赛事从列表销毁，客户端上线/加载时不应拿到已结束赛事
// （否则会反复弹"确认比赛结果"）。6/2 load、6/8/6/10/6/12 操作、6/7 加入、
// 渔获推送等"当前赛事"场景都用本函数；只有 6/3 主动查成绩才用
// CompetitionForUser（允许回退到已结束赛事读取 standings）。
func (d *DB) ActiveCompetitionForUser(ctx context.Context, uid int64) (*Competition, error) {
	var compID string
	err := d.SQL.QueryRowContext(ctx, `
		SELECT m.comp_id FROM competition_member m
		JOIN competition c ON c.id=m.comp_id
		WHERE m.uid=? AND c.state IN (1,2,5)
		ORDER BY m.rowid DESC
		LIMIT 1`, uid).Scan(&compID)
	if err == sql.ErrNoRows {
		// 老赛事房主未写成员行，按 owner 反查活跃赛事。
		err = d.SQL.QueryRowContext(ctx,
			`SELECT id FROM competition WHERE owner=? AND state IN (1,2,5)
			 ORDER BY created_ts DESC LIMIT 1`, uid).Scan(&compID)
	}
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return d.GetCompetition(ctx, compID)
}

func (d *DB) CompetitionForUser(ctx context.Context, uid int64) (*Competition, error) {
	var compID string
	// 6/8/6/10/6/11/6/12 请求都不带比赛 ID，全靠 uid 反查。测试服同一账号
	// 会留下多场历史赛事：若按 rowid 升序取到最早那场已结束比赛，准备/开始
	// 会因状态不允许而失败，比赛聊天也会推给上一场的成员。优先取仍在
	// 报名/进行中的最近一场，没有活跃赛事时才回退到历史记录。
	err := d.SQL.QueryRowContext(ctx, `
		SELECT m.comp_id FROM competition_member m
		JOIN competition c ON c.id=m.comp_id
		WHERE m.uid=?
		ORDER BY CASE WHEN c.state IN (1,2,5) THEN 0 ELSE 1 END, m.rowid DESC
		LIMIT 1`, uid).Scan(&compID)
	if err == sql.ErrNoRows {
		// 老赛事创建时房主没有写进 competition_member，6/12/6/10 请求
		// 都不带比赛 ID，仅靠成员表反查会让房主"找不到自己的比赛"，
		// 表现就是点开始毫无反应。回退按 owner 查仍在报名/进行中的赛事。
		err = d.SQL.QueryRowContext(ctx, `
			SELECT id FROM competition WHERE owner=? AND state IN (1,2,5)
			ORDER BY created_ts DESC LIMIT 1`, uid).Scan(&compID)
	}
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return d.GetCompetition(ctx, compID)
}

// CreateCompetition 在同一事务中写竞赛与创建者成员关系；autoJoin 时直接进入报名态。
func (d *DB) CreateCompetition(ctx context.Context, c *Competition, autoJoin bool) error {
	if c == nil || c.ID == "" {
		return fmt.Errorf("create competition: empty id")
	}
	if c.State == CompetitionAborted || c.State == 0 {
		c.State = CompetitionCreated
	}
	if c.CreatedTS <= 0 {
		c.CreatedTS = float64(time.Now().Unix())
	}
	if c.DurationSec <= 0 {
		c.DurationSec = 3600
	}
	tx, err := d.SQL.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO competition(id,name,state,owner,map_key,max_members,cond_json,created_ts,
		                       duration_sec,started_ts,finished_ts)
		VALUES(?,?,?,?,?,?,?,?,?,0,0)`,
		c.ID, c.Name, c.State, c.Owner, c.MapKey, c.MaxMembers, c.CondJSON, c.CreatedTS,
		c.DurationSec); err != nil {
		return err
	}
	if autoJoin {
		// 创建者即首位参赛者：报名与扣门票同一事务，余额不足则比赛也不创建。
		if err := debitCompetitionEntryFeeTx(ctx, tx, c.Owner, competitionEntryFeeOf(c.CondJSON), c.ID, c.CondJSON); err != nil {
			return err
		}
		// 官服 6/16 实包：房主在创建后成员状态恒为 f2=2（已准备），
		// 客户端要求全员（含房主）f2=2 才点亮"开始比赛"按钮。
		// 本地此前把房主 ready 写成 0（f2=1），参赛者准备好后房主仍无法开始。
		// 官服创建包里房主 f1=1（队长），玩家加入时 f1=0。
		// 写成 0 会让客户端认不出房主，开始按钮一直灰着。
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO competition_member(comp_id,uid,team,ready) VALUES(?,?,1,1)`,
			c.ID, c.Owner); err != nil {
			return err
		}
		if c.State == CompetitionCreated {
			if _, err := tx.ExecContext(ctx, `UPDATE competition SET state=? WHERE id=?`,
				CompetitionRegistration, c.ID); err != nil {
				return err
			}
			c.State = CompetitionRegistration
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	c.Members = nil
	if autoJoin {
		c.Members = []CompetitionMember{{UID: c.Owner, Team: 1, Ready: true}}
	}
	return nil
}

func getCompetitionCoreTx(ctx context.Context, tx *sql.Tx, compID string) (*Competition, error) {
	row := tx.QueryRowContext(ctx, `SELECT `+competitionCols+` FROM competition WHERE id=?`, compID)
	c := &Competition{}
	if err := scanCompetition(row, c); err != nil {
		if err == sql.ErrNoRows {
			return nil, ErrCompetitionNotFound
		}
		return nil, err
	}
	return c, nil
}

// JoinCompetition 幂等加入；满员、已开始或不存在分别返回明确错误。
func (d *DB) JoinCompetition(ctx context.Context, compID string, uid, team int64) (*Competition, bool, error) {
	tx, err := d.SQL.BeginTx(ctx, nil)
	if err != nil {
		return nil, false, err
	}
	defer func() { _ = tx.Rollback() }()
	c, err := getCompetitionCoreTx(ctx, tx, compID)
	if err != nil {
		return nil, false, err
	}
	var ready int64
	err = tx.QueryRowContext(ctx, `SELECT ready FROM competition_member WHERE comp_id=? AND uid=?`,
		compID, uid).Scan(&ready)
	if err == nil {
		if err := tx.Commit(); err != nil {
			return nil, false, err
		}
		out, err := d.GetCompetition(ctx, compID)
		return out, false, err
	}
	if err != sql.ErrNoRows {
		return nil, false, err
	}
	if c.State != CompetitionCreated && c.State != CompetitionRegistration {
		return nil, false, ErrCompetitionState
	}
	var count int64
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM competition_member WHERE comp_id=?`, compID).Scan(&count); err != nil {
		return nil, false, err
	}
	if c.MaxMembers > 0 && count >= c.MaxMembers {
		return nil, false, ErrCompetitionFull
	}
	// 扣门票与报名同一事务：幂等检查已在上面完成，重复报名不会再走到这里，
	// 余额不足直接回滚，不会出现"报名成功但没扣钱"。
	if err := debitCompetitionEntryFeeTx(ctx, tx, uid, competitionEntryFeeOf(c.CondJSON), compID, c.CondJSON); err != nil {
		return nil, false, err
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO competition_member(comp_id,uid,team,ready) VALUES(?,?,?,0)`,
		compID, uid, team); err != nil {
		return nil, false, err
	}
	if c.State == CompetitionCreated {
		if _, err := tx.ExecContext(ctx, `UPDATE competition SET state=? WHERE id=?`,
			CompetitionRegistration, compID); err != nil {
			return nil, false, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, false, err
	}
	out, err := d.GetCompetition(ctx, compID)
	return out, true, err
}

// SetCompetitionReady 幂等更新准备标记，不把准备标记误写成竞赛状态。
func (d *DB) SetCompetitionReady(ctx context.Context, compID string, uid int64, ready bool) (*Competition, bool, error) {
	tx, err := d.SQL.BeginTx(ctx, nil)
	if err != nil {
		return nil, false, err
	}
	defer func() { _ = tx.Rollback() }()
	c, err := getCompetitionCoreTx(ctx, tx, compID)
	if err != nil {
		return nil, false, err
	}
	if c.State != CompetitionCreated && c.State != CompetitionRegistration {
		return nil, false, ErrCompetitionState
	}
	var old int64
	if err := tx.QueryRowContext(ctx, `SELECT ready FROM competition_member WHERE comp_id=? AND uid=?`,
		compID, uid).Scan(&old); err != nil {
		if err == sql.ErrNoRows {
			return nil, false, ErrCompetitionNotMember
		}
		return nil, false, err
	}
	newReady := int64(0)
	if ready {
		newReady = 1
	}
	if old == newReady {
		if err := tx.Commit(); err != nil {
			return nil, false, err
		}
		out, err := d.GetCompetition(ctx, compID)
		return out, false, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE competition_member SET ready=? WHERE comp_id=? AND uid=?`,
		newReady, compID, uid); err != nil {
		return nil, false, err
	}
	if err := tx.Commit(); err != nil {
		return nil, false, err
	}
	out, err := d.GetCompetition(ctx, compID)
	return out, true, err
}

func (d *DB) SetCompetitionTeam(ctx context.Context, compID string, uid, team int64) (*Competition, bool, error) {
	tx, err := d.SQL.BeginTx(ctx, nil)
	if err != nil {
		return nil, false, err
	}
	defer func() { _ = tx.Rollback() }()
	c, err := getCompetitionCoreTx(ctx, tx, compID)
	if err != nil {
		return nil, false, err
	}
	if c.State != CompetitionCreated && c.State != CompetitionRegistration {
		return nil, false, ErrCompetitionState
	}
	res, err := tx.ExecContext(ctx, `UPDATE competition_member SET team=? WHERE comp_id=? AND uid=?`,
		team, compID, uid)
	if err != nil {
		return nil, false, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return nil, false, err
	}
	if n == 0 {
		// 查询失败必须上抛：吞掉会让数据库故障伪装成「非成员」。
		var exists int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM competition_member WHERE comp_id=? AND uid=?`,
			compID, uid).Scan(&exists); err != nil {
			return nil, false, err
		}
		if exists == 0 {
			return nil, false, ErrCompetitionNotMember
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, false, err
	}
	out, err := d.GetCompetition(ctx, compID)
	return out, n > 0, err
}

// LeaveCompetition 允许报名阶段退出；队长退出时事务内确定性地转移给最小 uid 成员。
// 报名阶段退出原路退款（银币+返还每日预算 / 金币），用 kv 防重复；比赛中/已结束不退。
// 房主退出时整场解散（官服行为），全员各自退款；普通成员退出只退自己。
func (d *DB) LeaveCompetition(ctx context.Context, compID string, uid int64) (*Competition, error) {
	tx, err := d.SQL.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	c, err := getCompetitionCoreTx(ctx, tx, compID)
	if err != nil {
		return nil, err
	}
	if c.State != CompetitionCreated && c.State != CompetitionRegistration {
		return nil, ErrCompetitionState
	}
	var exists int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM competition_member WHERE comp_id=? AND uid=?`,
		compID, uid).Scan(&exists); err != nil {
		return nil, err
	}
	if exists == 0 {
		if err := tx.Commit(); err != nil {
			return nil, err
		}
		return d.GetCompetition(ctx, compID)
	}
	fee := competitionEntryFeeOf(c.CondJSON)
	condJSON := c.CondJSON
	isOwner := c.Owner == uid

	// 房主报名阶段点取消 → 整场解散，全员退款（官服 §6.4）。
	if isOwner {
		members, err := competitionMembersTx(ctx, tx, compID)
		if err != nil {
			return nil, err
		}
		for _, m := range members {
			if err := refundCompetitionEntryFeeTx(ctx, tx, m.UID, fee, compID, condJSON); err != nil {
				return nil, err
			}
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM competition_result WHERE comp_id=?`, compID); err != nil {
			return nil, err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM competition_member WHERE comp_id=?`, compID); err != nil {
			return nil, err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM competition WHERE id=?`, compID); err != nil {
			return nil, err
		}
		return nil, tx.Commit()
	}

	// 普通成员退出：只退自己。
	if err := refundCompetitionEntryFeeTx(ctx, tx, uid, fee, compID, condJSON); err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM competition_member WHERE comp_id=? AND uid=?`,
		compID, uid); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return d.GetCompetition(ctx, compID)
}

// competitionMembersTx 事务内读赛事全部成员 uid。
func competitionMembersTx(ctx context.Context, tx *sql.Tx, compID string) ([]CompetitionMember, error) {
	rows, err := tx.QueryContext(ctx, `SELECT uid, team, ready FROM competition_member WHERE comp_id=? ORDER BY uid`, compID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]CompetitionMember, 0)
	for rows.Next() {
		var m CompetitionMember
		if err := rows.Scan(&m.UID, &m.Team, &m.Ready); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// UpdateCompetition 只允许队长在报名阶段修改。
func (d *DB) UpdateCompetition(ctx context.Context, compID string, actor int64, patch CompetitionPatch) (*Competition, error) {
	tx, err := d.SQL.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	c, err := getCompetitionCoreTx(ctx, tx, compID)
	if err != nil {
		return nil, err
	}
	if c.Owner != actor {
		return nil, ErrCompetitionForbidden
	}
	if c.State != CompetitionCreated && c.State != CompetitionRegistration {
		return nil, ErrCompetitionState
	}
	if patch.Name != nil {
		c.Name = *patch.Name
	}
	if patch.MapKey != nil {
		c.MapKey = *patch.MapKey
	}
	if patch.MaxMembers != nil {
		c.MaxMembers = *patch.MaxMembers
	}
	if patch.CondJSON != nil {
		c.CondJSON = *patch.CondJSON
	}
	if patch.DurationSec != nil && *patch.DurationSec > 0 {
		c.DurationSec = *patch.DurationSec
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE competition SET name=?, map_key=?, max_members=?, cond_json=?, duration_sec=?
		WHERE id=?`, c.Name, c.MapKey, c.MaxMembers, c.CondJSON, c.DurationSec, compID); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return d.GetCompetition(ctx, compID)
}

// KickCompetitionMember 只允许队长踢人；目标不存在时幂等成功。
func (d *DB) KickCompetitionMember(ctx context.Context, compID string, actor, target int64) (*Competition, error) {
	tx, err := d.SQL.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	c, err := getCompetitionCoreTx(ctx, tx, compID)
	if err != nil {
		return nil, err
	}
	if c.Owner != actor {
		return nil, ErrCompetitionForbidden
	}
	if target == actor {
		return nil, ErrCompetitionOwnerCannotGo
	}
	if c.State != CompetitionCreated && c.State != CompetitionRegistration {
		return nil, ErrCompetitionState
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM competition_member WHERE comp_id=? AND uid=?`,
		compID, target); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return d.GetCompetition(ctx, compID)
}

// StartCompetition 只允许队长开始，并从报名态原子切到进行态。
func (d *DB) StartCompetition(ctx context.Context, compID string, actor int64) (*Competition, error) {
	tx, err := d.SQL.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	c, err := getCompetitionCoreTx(ctx, tx, compID)
	if err != nil {
		return nil, err
	}
	if c.Owner != actor {
		return nil, ErrCompetitionForbidden
	}
	if c.State != CompetitionRegistration && c.State != CompetitionCreated {
		return nil, ErrCompetitionState
	}
	now := float64(time.Now().Unix())
	if _, err := tx.ExecContext(ctx, `UPDATE competition SET state=?, started_ts=? WHERE id=?`,
		CompetitionRunning, now, compID); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return d.GetCompetition(ctx, compID)
}

// FinishCompetition 是内部结算入口，不暴露给非队长客户端。
func (d *DB) FinishCompetition(ctx context.Context, compID string) (*Competition, error) {
	now := float64(time.Now().Unix())
	res, err := d.SQL.ExecContext(ctx, `
		UPDATE competition SET state=?, finished_ts=?
		WHERE id=? AND state=?`, CompetitionFinished, now, compID, CompetitionRunning)
	if err != nil {
		return nil, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return nil, err
	}
	if n == 0 {
		c, err := d.GetCompetition(ctx, compID)
		if err != nil {
			return nil, err
		}
		if c.State != CompetitionFinished {
			return nil, ErrCompetitionState
		}
		return c, nil
	}
	return d.GetCompetition(ctx, compID)
}

// FinishCompetitionIfDue 在读取结果时结算已到期的进行中竞赛。
func (d *DB) FinishCompetitionIfDue(ctx context.Context, compID string, now float64) (*Competition, bool, error) {
	c, err := d.GetCompetition(ctx, compID)
	if err != nil {
		return nil, false, err
	}
	if c.State != CompetitionRunning || c.StartedTS <= 0 || c.DurationSec <= 0 ||
		now < c.StartedTS+float64(c.DurationSec) {
		return c, false, nil
	}
	c, err = d.FinishCompetition(ctx, compID)
	return c, err == nil, err
}

func (d *DB) SaveCompetitionResults(ctx context.Context, compID string, rows []CompetitionResult) error {
	tx, err := d.SQL.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err := saveCompetitionResultsTx(ctx, tx, compID, rows); err != nil {
		return err
	}
	return tx.Commit()
}

// SaveCompetitionResultsOnce 原子地保存一场竞赛结果，并只在首次结算时累加
// winnerCounterKey 对应的冠军计数器。markerKey 已存在时仍会刷新结果行，但不会
// 再次累计冠军；结果写入失败时标记与计数一起回滚，后续读取可以安全重试。
func (d *DB) SaveCompetitionResultsOnce(
	ctx context.Context,
	compID string,
	rows []CompetitionResult,
	markerKey, winnerCounterKey string,
) (bool, error) {
	tx, err := d.SQL.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback() }()

	first := false
	if markerKey != "" {
		res, err := tx.ExecContext(ctx,
			`INSERT INTO kv(k,v) VALUES(?,'1') ON CONFLICT(k) DO NOTHING`, markerKey)
		if err != nil {
			return false, err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return false, err
		}
		first = n > 0
	}
	if err := saveCompetitionResultsTx(ctx, tx, compID, rows); err != nil {
		return false, err
	}
	if first && winnerCounterKey != "" {
		for _, r := range rows {
			if r.Rank != 1 {
				continue
			}
			if _, err := tx.ExecContext(ctx, `
				INSERT INTO player_counters(uid,key,value) VALUES(?,?,1)
				ON CONFLICT(uid,key) DO UPDATE SET value=value+1`,
				r.UID, winnerCounterKey); err != nil {
				return false, err
			}
		}
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	return first, nil
}

func saveCompetitionResultsTx(ctx context.Context, tx *sql.Tx, compID string, rows []CompetitionResult) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM competition_result WHERE comp_id=?`, compID); err != nil {
		return err
	}
	for _, r := range rows {
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO competition_result(comp_id,uid,rank,score,weight_g,grade,updated_ts)
			VALUES(?,?,?,?,?,?,?)`,
			compID, r.UID, r.Rank, r.Score, r.WeightG, r.Grade, r.UpdatedTS); err != nil {
			return err
		}
	}
	return nil
}

// ConfirmCompetitionMember 把成员标记为"已确认成绩"（competition_member.confirmed=1）。
// 手册 §7：已结束比赛的 6/8 是确认成绩，只打标记，绝不删成员行，否则成绩单缺人。
// 幂等：重复确认不报错。成员不存在时返回 ErrCompetitionNotMember。
func (d *DB) ConfirmCompetitionMember(ctx context.Context, compID string, uid int64) error {
	res, err := d.SQL.ExecContext(ctx, `
		UPDATE competition_member SET confirmed=1 WHERE comp_id=? AND uid=?`, compID, uid)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrCompetitionNotMember
	}
	return nil
}

func (d *DB) ListCompetitionResults(ctx context.Context, compID string) ([]CompetitionResult, error) {
	rows, err := d.SQL.QueryContext(ctx, `
		SELECT comp_id, uid, rank, score, weight_g, grade, updated_ts
		FROM competition_result WHERE comp_id=? ORDER BY rank, uid`, compID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]CompetitionResult, 0)
	for rows.Next() {
		var r CompetitionResult
		if err := rows.Scan(&r.CompID, &r.UID, &r.Rank, &r.Score, &r.WeightG,
			&r.Grade, &r.UpdatedTS); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
