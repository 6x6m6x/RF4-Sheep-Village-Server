package gameserver

// 补饵机制手册（bait-source-stack-guide）§10 的核心回归：
// 计件饵挂到钓组时是带 csSplitSource 的子实例，消耗时优先扣背包来源堆，
// 竿上挂载实例 GUID 不变——客户端不会重新挑一堆挂上（"续上别的棒子"）。

import (
	"context"
	"fmt"
	"testing"

	"rf4server/internal/store"
)

// TestPVASourceStackKeepsMountedBait 来源堆 5→4，连续 4 竿只扣来源堆，
// 竿上棒 GUID 不变；第 5 竿来源堆空才消耗当前棒（不自动补棒）。
func TestPVASourceStackKeepsMountedBait(t *testing.T) {
	s, db := newRigTestServer(t)
	ctx := t.Context()
	rod := baitTestRod(t, s)
	source, mounted := baitTestMount(t, s, rod, "pva_stick", 5, 30)
	if src, _ := db.GetItemByGUID(ctx, source); src == nil || src.Qty != 4 {
		t.Fatalf("挂载后来源堆应为 4，实得 %+v", src)
	}
	for i := 1; i <= 4; i++ {
		change, err := s.consumeBaitEvent(ctx, 1000001, rod, fmt.Sprintf("cast-%d", i), []string{mounted}, true)
		if err != nil {
			t.Fatal(err)
		}
		if !containsGUID(change.Updated, source) {
			t.Fatalf("第 %d 竿应更新来源堆: %+v", i, change)
		}
		if containsGUID(change.Removed, mounted) || containsGUID(change.Updated, mounted) {
			t.Fatalf("第 %d 竿挂载实例不应变化: %+v", i, change)
		}
		want := int64(4 - i)
		row, _ := db.GetItemByGUID(ctx, source)
		if want > 0 && (row == nil || row.Qty != want) {
			t.Fatalf("第 %d 竿后来源堆应为 %d，实得 %+v", i, want, row)
		}
		if want == 0 && row != nil {
			t.Fatalf("第 %d 竿后来源堆应耗尽删行，实得 %+v", i, row)
		}
		if row, _ := db.GetItemByGUID(ctx, mounted); row == nil {
			t.Fatalf("第 %d 竿后竿上棒应保留", i)
		}
	}
	// 第 5 竿：来源堆已空，来源堆失效 → 消耗当前棒。
	change, err := s.consumeBaitEvent(ctx, 1000001, rod, "cast-5", []string{mounted}, true)
	if err != nil {
		t.Fatal(err)
	}
	if !containsGUID(change.Removed, mounted) {
		t.Fatalf("来源堆用尽后应消耗当前棒: %+v", change)
	}
	if row, _ := db.GetItemByGUID(ctx, mounted); row != nil {
		t.Fatal("来源堆用尽后当前棒应被消耗")
	}
}

// TestPVAWholeStackMountConsumesImmediately 整堆上钩（无 csSplitSource）首竿即消耗当前棒。
func TestPVAWholeStackMountConsumesImmediately(t *testing.T) {
	s, db := newRigTestServer(t)
	ctx := t.Context()
	rod := baitTestRod(t, s)
	_, mounted := baitTestMount(t, s, rod, "pva_stick", 1, 30)
	if src := splitSourceGUID(mustGetItem(t, db, ctx, mounted)); src != "" {
		t.Fatalf("整堆上钩不应有来源堆引用: %s", src)
	}
	change, err := s.consumeBaitEvent(ctx, 1000001, rod, "cast-whole", []string{mounted}, true)
	if err != nil {
		t.Fatal(err)
	}
	if !containsGUID(change.Removed, mounted) {
		t.Fatalf("整堆上钩首竿应消耗当前棒: %+v", change)
	}
}

// TestPVASourceStackMissingConsumesCurrent 来源堆被移到别的钓组 → 失效，
// 消耗当前棒，不动那堆（绝不按 item_id 找同款替代）。
func TestPVASourceStackMissingConsumesCurrent(t *testing.T) {
	s, db := newRigTestServer(t)
	ctx := t.Context()
	rod := baitTestRod(t, s)
	source, mounted := baitTestMount(t, s, rod, "pva_stick", 5, 30)
	if _, err := db.SQL.ExecContext(ctx, `UPDATE item SET container='bank' WHERE guid=?`, source); err != nil {
		t.Fatal(err)
	}
	change, err := s.consumeBaitEvent(ctx, 1000001, rod, "cast-missing", []string{mounted}, true)
	if err != nil {
		t.Fatal(err)
	}
	if !containsGUID(change.Removed, mounted) || containsGUID(change.Updated, source) || containsGUID(change.Removed, source) {
		t.Fatalf("来源堆失效应只消耗当前棒: %+v", change)
	}
	if row, _ := db.GetItemByGUID(ctx, source); row == nil || row.Qty != 4 {
		t.Fatalf("失效来源堆不应变化: %+v", row)
	}
}

// TestPVASourceStackReplayNoDoubleConsume 同一 event 重放 3 次只扣 1 份。
func TestPVASourceStackReplayNoDoubleConsume(t *testing.T) {
	s, db := newRigTestServer(t)
	ctx := t.Context()
	rod := baitTestRod(t, s)
	source, mounted := baitTestMount(t, s, rod, "pva_stick", 5, 30)
	for i := 0; i < 3; i++ {
		change, err := s.consumeBaitEvent(ctx, 1000001, rod, "cast-replay", []string{mounted}, true)
		if err != nil {
			t.Fatal(err)
		}
		if !containsGUID(change.Updated, source) {
			t.Fatalf("重放应返回首次回执: %+v", change)
		}
	}
	if row, _ := db.GetItemByGUID(ctx, source); row == nil || row.Qty != 3 {
		t.Fatalf("重放 3 次只应扣 1 份，实得 %+v", row)
	}
}

// TestPVASourceStackRecordsGroundbaitEachCast 每竿都写入 PVA 账本（PVAReady 成就 210 依赖）。
func TestPVASourceStackRecordsGroundbaitEachCast(t *testing.T) {
	s, _ := newRigTestServer(t)
	ctx := t.Context()
	rod := baitTestRod(t, s)
	_, mounted := baitTestMount(t, s, rod, "pva_stick", 5, 30)
	for i := 1; i <= 3; i++ {
		change, err := s.consumeBaitEvent(ctx, 1000001, rod, fmt.Sprintf("cast-gb-%d", i), []string{mounted}, true)
		if err != nil {
			t.Fatal(err)
		}
		if len(change.Groundbait) != 1 || change.Groundbait[0].Category != catPVAStick ||
			change.Groundbait[0].GUID != mounted {
			t.Fatalf("第 %d 竿应写 PVA 账本（GUID=挂载实例）: %+v", i, change)
		}
	}
}

// TestGroundbaitSourceStackKeepsMountedAndNoRefill 窝料来源堆保留挂载实例、
// 每竿写账本、不写 refill/rebait、用尽后不自动续别的窝料。
func TestGroundbaitSourceStackKeepsMountedAndNoRefill(t *testing.T) {
	s, db := newRigTestServer(t)
	ctx := t.Context()
	rod := baitTestRod(t, s)
	_, mounted := baitTestMount(t, s, rod, "feedcompleted", 3, 46)
	for i := 1; i <= 2; i++ {
		change, err := s.consumeBaitEvent(ctx, 1000001, rod, fmt.Sprintf("cast-g-%d", i), []string{mounted}, true)
		if err != nil {
			t.Fatal(err)
		}
		if len(change.Groundbait) != 1 || change.Groundbait[0].Category != catGroundbaitMix {
			t.Fatalf("第 %d 竿应写窝料账本: %+v", i, change)
		}
		if row, _ := db.GetItemByGUID(ctx, mounted); row == nil {
			t.Fatalf("第 %d 竿挂载实例应保留", i)
		}
	}
	// 用尽后消耗当前实例，不留补挂请求（不续别的窝料）。
	change, err := s.consumeBaitEvent(ctx, 1000001, rod, "cast-g-4", []string{mounted}, true)
	if err != nil {
		t.Fatal(err)
	}
	if !containsGUID(change.Removed, mounted) {
		t.Fatalf("窝料用尽应消耗当前实例: %+v", change)
	}
	var refills int
	if err := db.SQL.QueryRowContext(ctx, `SELECT COUNT(*) FROM rod_setting WHERE guid=? AND key LIKE 'refill:%'`, rod).Scan(&refills); err != nil {
		t.Fatal(err)
	}
	if refills != 0 {
		t.Fatalf("窝料不应写补挂请求，实得 %d", refills)
	}
}

// TestFishPiecesSourceStackAndOldRebaitFallback 鱼片来源堆命中时不写 rebait；
// 用尽后消耗当前鱼片并留 refill，下一抛竿前补挂（单钩）。
func TestFishPiecesSourceStackAndOldRebaitFallback(t *testing.T) {
	s, ctx, rod, lure := marineAttractantRig(t, "pilkr_10212_90340", 50)
	source, child := baitTestMount(t, s, rod, "fish_pieces", 2, 350)
	// 第一口：来源堆有货 → 只扣来源堆，钩上鱼片保留，不写 refill。
	change, err := s.consumeBaitEvent(ctx, 1000001, rod, "bite-1", []string{child}, false)
	if err != nil {
		t.Fatal(err)
	}
	if !containsGUID(change.Updated, source) || containsGUID(change.Removed, child) {
		t.Fatalf("第一口应只扣来源堆: %+v", change)
	}
	if row, _ := s.DB.GetItemByGUID(ctx, child); row == nil {
		t.Fatal("来源堆有货时钩上鱼片应保留")
	}
	var refills int
	if err := s.DB.SQL.QueryRowContext(ctx, `SELECT COUNT(*) FROM rod_setting WHERE guid=? AND key LIKE 'refill:%'`, rod).Scan(&refills); err != nil {
		t.Fatal(err)
	}
	if refills != 0 {
		t.Fatalf("来源堆有货时不应写 refill，实得 %d", refills)
	}
	// 第二口：来源堆空 → 消耗当前鱼片并写 refill。
	change, err = s.consumeBaitEvent(ctx, 1000001, rod, "bite-2", []string{child}, false)
	if err != nil {
		t.Fatal(err)
	}
	if !containsGUID(change.Removed, child) {
		t.Fatalf("第二口应消耗当前鱼片: %+v", change)
	}
	if err := s.DB.SQL.QueryRowContext(ctx, `SELECT COUNT(*) FROM rod_setting WHERE guid=? AND key LIKE 'refill:%'`, rod).Scan(&refills); err != nil {
		t.Fatal(err)
	}
	if refills != 1 {
		t.Fatalf("来源堆用尽后应留下 1 条 refill，实得 %d", refills)
	}
	// 下一抛竿前补挂：从备份堆拆 1 份挂回原槽位。
	if _, err := s.CreateItem(ctx, 1000001, "fish_pieces", "backpack", 3); err != nil {
		t.Fatal(err)
	}
	if _, err := s.reloadBaitForCast(ctx, 1000001, rod); err != nil {
		t.Fatal(err)
	}
	if lure == "" {
		t.Fatal("测试环境缺少拟饵")
	}
}

func mustGetItem(t *testing.T, db interface {
	GetItemByGUID(ctx context.Context, guid string) (*store.Item, error)
}, ctx context.Context, guid string) *store.Item {
	t.Helper()
	row, err := db.GetItemByGUID(ctx, guid)
	if err != nil {
		t.Fatal(err)
	}
	return row
}
