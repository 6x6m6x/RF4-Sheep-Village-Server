package gameserver

import (
	"context"
	"testing"
)

// TestSetItemMarksWritesFavoriteBit 收藏标记必须落在 dbgaheblmei（位1）而不是
// hgaijieklek：客户端星标读前者，写进状态位会表现为「点了收藏没反应」。
func TestSetItemMarksWritesFavoriteBit(t *testing.T) {
	srv, _ := newRigTestServer(t)
	ctx := context.Background()
	const uid = int64(1000001)

	item, err := srv.CreateItem(ctx, uid, "tele_10012_tl16", "backpack", 1)
	if err != nil {
		t.Fatal(err)
	}
	row, err := srv.DB.GetItemByGUID(ctx, item.GUID)
	if err != nil || row == nil {
		t.Fatalf("取物品行失败: %v %v", row, err)
	}
	fields, err := FieldsFromJSON(row.FieldsJSON)
	if err != nil {
		t.Fatal(err)
	}
	stateIdx := fieldIdxByCS(row.WireClass, csStateEnum)
	if stateIdx < 0 {
		t.Fatal("竿类缺少状态位字段 hgaijieklek")
	}
	stateBefore := u64Of(fields[stateIdx].Num)

	before, after, ok := setItemMarks(fields, row.WireClass, 1, 1)
	if !ok {
		t.Fatal("竿类缺少标记位字段 dbgaheblmei")
	}
	if before != 0 || after&1 == 0 {
		t.Fatalf("收藏位置位失败: before=%d after=%d", before, after)
	}
	if got := u64Of(fields[stateIdx].Num); got != stateBefore {
		t.Fatalf("不应改动状态位 hgaijieklek: %d -> %d", stateBefore, got)
	}

	// 落库后重新读取，收藏位仍在。
	fj, err := FieldsToJSON(fields)
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.DB.UpdateItemFields(ctx, row.GUID, fj, row.Qty, row.Durability, row.Workmanship, row.RigGUID); err != nil {
		t.Fatal(err)
	}
	row2, err := srv.DB.GetItemByGUID(ctx, item.GUID)
	if err != nil || row2 == nil {
		t.Fatalf("重读物品行失败: %v", err)
	}
	f2, err := FieldsFromJSON(row2.FieldsJSON)
	if err != nil {
		t.Fatal(err)
	}
	markIdx := fieldIdxByCS(row2.WireClass, csItemMarks)
	if markIdx < 0 {
		t.Fatal("竿类缺少标记位字段 dbgaheblmei")
	}
	if got := u64Of(f2[markIdx].Num); got&1 == 0 {
		t.Fatalf("收藏位未落库: marks=%d", got)
	}

	// 取消收藏：op=0 清位。
	_, cleared, ok := setItemMarks(f2, row2.WireClass, 1, 0)
	if !ok || cleared&1 != 0 {
		t.Fatalf("取消收藏失败: cleared=%d ok=%v", cleared, ok)
	}
}

// TestSetItemMarksRejectsUnknownBits 标记位是 u16 枚举，且只允许已知实义位：
// 未知位 / 越界位的置位请求必须被拒绝，越界位也不能写进 dbgaheblmei。
func TestSetItemMarksRejectsUnknownBits(t *testing.T) {
	srv, _ := newRigTestServer(t)
	ctx := context.Background()
	item, err := srv.CreateItem(ctx, 1000001, "tele_10012_tl16", "backpack", 1)
	if err != nil {
		t.Fatal(err)
	}
	row, err := srv.DB.GetItemByGUID(ctx, item.GUID)
	if err != nil || row == nil {
		t.Fatalf("取物品行失败: %v %v", row, err)
	}
	fields, err := FieldsFromJSON(row.FieldsJSON)
	if err != nil {
		t.Fatal(err)
	}
	idx := fieldIdxByCS(row.WireClass, csItemMarks)
	if idx < 0 {
		t.Fatal("竿类缺少标记位字段")
	}
	fields[idx].Num = ptrU64(0x10003) // 越界位 0x10000 + 已知位 1/2

	if _, _, ok := setItemMarks(fields, row.WireClass, 2, 1); ok {
		t.Fatal("未知位 2 的置位请求应被拒绝")
	}
	if _, _, ok := setItemMarks(fields, row.WireClass, 0x10000, 1); ok {
		t.Fatal("越界位 0x10000 的置位请求应被拒绝")
	}
	if before, after, ok := setItemMarks(fields, row.WireClass, 16, 1); !ok || before != 3 || after != 19 {
		t.Fatalf("置 16 应得 before=3 after=19，实得 %d/%d ok=%v", before, after, ok)
	}
	if got := u64Of(fields[idx].Num); got != 19 {
		t.Fatalf("越界位应被丢弃，实得 %#x", got)
	}
	if _, cleared, ok := setItemMarks(fields, row.WireClass, 2, 0); !ok || cleared != 17 {
		t.Fatalf("清位不受白名单限制: cleared=%d ok=%v", cleared, ok)
	}
}

// TestSetItemMarksKeepsOtherBits 其他标记位（如 16=禁用删除/出售）不能被收藏操作清掉。
func TestSetItemMarksKeepsOtherBits(t *testing.T) {
	srv, _ := newRigTestServer(t)
	ctx := context.Background()
	const uid = int64(1000001)

	item, err := srv.CreateItem(ctx, uid, "tele_10012_tl16", "backpack", 1)
	if err != nil {
		t.Fatal(err)
	}
	row, err := srv.DB.GetItemByGUID(ctx, item.GUID)
	if err != nil || row == nil {
		t.Fatalf("取物品行失败: %v %v", row, err)
	}
	fields, err := FieldsFromJSON(row.FieldsJSON)
	if err != nil {
		t.Fatal(err)
	}
	idx := fieldIdxByCS(row.WireClass, csItemMarks)
	if idx < 0 {
		t.Fatal("竿类缺少标记位字段 dbgaheblmei")
	}
	fields[idx].Num = ptrU64(16)

	_, after, ok := setItemMarks(fields, row.WireClass, 1, 1)
	if !ok || after != 17 {
		t.Fatalf("置收藏位应保留其它位: after=%d ok=%v", after, ok)
	}
	_, cleared, ok := setItemMarks(fields, row.WireClass, 1, 0)
	if !ok || cleared != 16 {
		t.Fatalf("清收藏位不应影响其它位: cleared=%d ok=%v", cleared, ok)
	}
}
