package gameserver

// 零件受力磨损必须推进【子件自己的版本戳 adhajflcpcd】。
// 客户端处理 4/22 时按零件标识找到配置、比较该配置版本，版本更高才替换
// （docs/analysis-client-fight-equipment-evidence-2026-12-05.md §4）。
// 顶层轮/竿版本戳 bump 只让钓组页读到新值；组件页读的是各子件，子件版本
// 不动就被当成旧配置跳过，损耗停在登录时的快照。实测 磨损1.pcapng：主齿轮
// 耐久一路降但版本戳 f6 恒 0，重登（4/5 全量重建）才更新。本测试钉住该修复。

import (
	"testing"
)

func TestPartWearBumpsChildVersionStamp(t *testing.T) {
	srv, db, ctx, reelGUID, _ := wearReelFixture(t)
	row := wearReelRow(t, db, ctx, reelGUID)
	fields, err := FieldsFromJSON(row.FieldsJSON)
	if err != nil {
		t.Fatalf("解析轮字段树失败: %v", err)
	}

	// 主齿轮是受力磨损矩阵内的子件。
	gear, _, _, ok := srv.selectedReelPart(ctx, fields, reelPartCatGear)
	if !ok || gear == nil {
		t.Fatal("轮子缺少主齿轮子件")
	}
	stampIdx := fieldIdxByCS(gear.Class, csCreated)
	if stampIdx < 0 || stampIdx >= len(gear.Fields) {
		t.Fatalf("主齿轮类 %s 缺少版本戳字段", gear.Class)
	}
	stampBefore := u64Of(gear.Fields[stampIdx].Num)
	durBefore := reelChildDurability(gear)

	// 触发受力磨损。
	worn := srv.wearReelPartsInFields(ctx, fields, reelPartCounts{StressSecs: 600})
	if _, hit := worn["reel_gear"]; !hit && len(worn) == 0 {
		// 不依赖具体 ItemID，只要有任一子件被磨即可；below 直接断言齿轮。
		t.Fatal("受力磨损应磨到轮内零件")
	}
	durAfter := reelChildDurability(gear)
	if !(durAfter < durBefore) {
		t.Fatalf("主齿轮耐久必须下降：%.6f -> %.6f", durBefore, durAfter)
	}
	stampAfter := u64Of(gear.Fields[stampIdx].Num)
	if stampAfter <= stampBefore {
		t.Fatalf("主齿轮版本戳必须随磨损推进，客户端才会替换配置：%d -> %d",
			stampBefore, stampAfter)
	}
}

// 摩擦片磨损走独立通道（degradeFrictionWasherFields），同样必须推进子件版本戳：
// 它制动力/耐久镜像变化后，客户端组件页靠该子件版本决定是否替换配置。
func TestFrictionWasherWearBumpsChildVersionStamp(t *testing.T) {
	srv, db, ctx, reelGUID, _ := wearReelFixture(t)
	row := wearReelRow(t, db, ctx, reelGUID)
	fields, err := FieldsFromJSON(row.FieldsJSON)
	if err != nil {
		t.Fatalf("解析轮字段树失败: %v", err)
	}
	washer, def, _, ok := srv.selectedReelPart(ctx, fields, reelPartCatWasher)
	if !ok || washer == nil || def == nil {
		t.Fatal("轮子缺少摩擦片子件")
	}
	stampIdx := fieldIdxByCS(washer.Class, csCreated)
	if stampIdx < 0 || stampIdx >= len(washer.Fields) {
		t.Fatalf("摩擦片类 %s 缺少版本戳字段", washer.Class)
	}
	stampBefore := u64Of(washer.Fields[stampIdx].Num)

	if _, found := srv.degradeFrictionWasherFields(ctx, row, fields, 0.1); !found {
		t.Fatal("摩擦片磨损应命中子件")
	}
	stampAfter := u64Of(washer.Fields[stampIdx].Num)
	if stampAfter <= stampBefore {
		t.Fatalf("摩擦片版本戳必须随磨损推进：%d -> %d", stampBefore, stampAfter)
	}
}
