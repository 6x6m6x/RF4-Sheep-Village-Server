package gameserver

import (
	"context"
	"database/sql"
	"errors"
)

// WorkshopInstantKey 后台开关：工坊秒修复。打开后诊断工单的工时显示 0，
// 玩家付款后立即完工（我方工坊本就是按客户端确认价即时结算，无等待队列）。
const WorkshopInstantKey = "workshop_instant_repair"

// workshopInstant 直接读 tunables，不用 30 秒玩法缓存：开关切换即时生效。
func workshopInstant(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}) (bool, error) {
	var on bool
	err := q.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM tunables WHERE key=? AND value='1')", WorkshopInstantKey).Scan(&on)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return on, err
}
