package gameserver

// 竿受力磨损必须同步推进顶层 item.durability 列。
// 钓组页读 wire 树里的嵌套子件（竿坯/导环）耐久，能看到损耗；而工坊 21/1、
// 组件分析页读 item.durability 顶层列。旧实现 applyRodStressWear 只把磨损写进
// fields_json、把 row.Durability 原值传回，导致这两个页面恒显示 0% 损耗。
// 本测试钉住顶层列随零件下降，回滚修复即变红。

import (
	"context"
	"math"
	"testing"
)

func TestRodStressWearLowersTopDurability(t *testing.T) {
	srv, db := newRigTestServer(t)
	ctx := context.Background()
	rod, err := srv.CreateItem(ctx, wearTestUID, "feeder_10125_FD360", "backpack", 1)
	if err != nil {
		t.Fatalf("造竿失败: %v", err)
	}
	before := wearReelRow(t, db, ctx, rod.GUID).Durability
	if before <= 0 {
		t.Fatalf("竿初始耐久应大于 0，实得 %v", before)
	}

	// 给足受力秒，触发竿坯/导环磨损（不需要轮子，竿侧路径独立落库）。
	counts := reelPartCounts{StressSecs: 600}
	parts := srv.applyRodStressWear(ctx, wearTestUID, rod.GUID, counts)
	if len(parts) == 0 {
		t.Fatal("受力磨损应磨到竿坯/导环")
	}

	row := wearReelRow(t, db, ctx, rod.GUID)
	if !(row.Durability < before) {
		t.Fatalf("顶层耐久必须随零件下降：%.6f -> %.6f", before, row.Durability)
	}

	// 顶层耐久应等于零件聚合（竿以最弱可磨件为本体）。
	fields, err := FieldsFromJSON(row.FieldsJSON)
	if err != nil {
		t.Fatalf("解析竿字段树失败: %v", err)
	}
	body, ok := srv.rodBodyDurabilityInFields(ctx, fields)
	if !ok {
		t.Fatal("竿应能按零件聚合出本体耐久")
	}
	if math.Abs(row.Durability-body) > 1e-6 {
		t.Fatalf("顶层耐久必须等于零件聚合：库里 %.6f 聚合 %.6f", row.Durability, body)
	}
}
