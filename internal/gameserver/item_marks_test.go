package gameserver

import (
	"context"
	"log/slog"
	"strings"
	"testing"

	"rf4server/internal/proto"
)

// 客户端按 GUID 比较物品版本，4/22 的版本必须比点击前高才能替换缓存。
func TestItemMarksFavoriteVersion(t *testing.T) {
	for _, id := range []string{"spinnerbaits_1710", "tele_10012_tl16"} {
		t.Run(id, func(t *testing.T) {
			srv, _ := newRigTestServer(t)
			sess, peer := newTunnelProbe(t, srv)
			item, err := srv.CreateItem(t.Context(), sess.Userid, id, "backpack", 1)
			if err != nil {
				t.Fatal(err)
			}
			guids := []string{item.GUID}
			singleItem := func(body []byte) *proto.Value {
				t.Helper()
				list := decodeTreeValue(t, srv, body)
				if list.ArgCodeStr() != "61" || list.ArgCount() != 1 ||
					list.ArgItem(0).Field(fieldIdxByCS(item.WireClass, csGUID)).Hex != item.GUID {
					t.Fatal("物品列表应只包含目标物品")
				}
				return list.ArgItem(0)
			}
			details := func() *proto.Value {
				t.Helper()
				body, ok := hItemDetails(miscCtx(newProbeSess(srv), 4, 5, probeArgsGuids(guids)))
				if !ok {
					t.Fatal("4/5 读取物品详情失败")
				}
				return singleItem(body)
			}
			prev := treeCreatedVersion(t, details())
			ops := []uint32{1, 1, 0, 0, 1}
			for i, op := range ops {
				call := uint32(i + 1)
				req := proto.Args524(proto.U32(0), proto.GuidArr(guids), proto.U32(1), proto.U32(op))
				body, err := proto.EncodeValue(req, srv.Table())
				if err != nil {
					t.Fatal(err)
				}
				srv.handleEnvelopePayload(sess, proto.BuildRequestEnvelope(call, 4, 9, append(body, 0)))
				del := awaitPushEnvelope(t, peer)
				add := awaitPushEnvelope(t, peer)
				resp := awaitPushEnvelope(t, peer)
				if del.Main != 4 || del.Sub != 21 || add.Main != 4 || add.Sub != 22 || resp.Marker != -2 || resp.CallID != call {
					t.Fatalf("第 %d 次操作应依次收到 4/21、4/22 和 4/9 响应", call)
				}
				pushed := singleItem(add.Body)
				version := treeCreatedVersion(t, pushed)
				if version <= prev {
					t.Fatalf("收藏 op=%d 后 4/22 仍是旧版本：%d → %d", op, prev, version)
				}
				snapshot := snapshotTreeAt(t, resp.Body, 0, item.GUID)
				for source, tree := range map[string]*proto.Value{"4/22": pushed, "4/9": snapshot, "4/5": details()} {
					got := treeCreatedVersion(t, tree)
					marks := tree.Field(fieldIdxByCS(tree.Class, csItemMarks))
					if got != version || marks.Num == nil || marks.U64()&1 != uint64(op) {
						t.Fatalf("%s 版本=%d 标记=%d，期望版本=%d 收藏=%d", source, got, marks.U64(), version, op)
					}
				}
				prev = version
			}
		})
	}
}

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

	before, after, _, ok := setItemMarks(fields, row.WireClass, 1, 1)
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
	_, cleared, _, ok := setItemMarks(f2, row2.WireClass, 1, 0)
	if !ok || cleared&1 != 0 {
		t.Fatalf("取消收藏失败: cleared=%d ok=%v", cleared, ok)
	}
}

// TestSetItemMarksRejectsUnknownBits 标记位是 u16 枚举，且只允许已知实义位：
// 未知位 / 越界位的置位请求必须被拒绝，存量越界位在写回时截断。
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

	if _, _, _, ok := setItemMarks(fields, row.WireClass, 2, 1); ok {
		t.Fatal("未知位 2 的置位请求应被拒绝")
	}
	if _, _, _, ok := setItemMarks(fields, row.WireClass, 0x10000, 1); ok {
		t.Fatal("越界位 0x10000 的置位请求应被拒绝")
	}
	if _, _, _, ok := setItemMarks(fields, row.WireClass, 0x10000, 0); ok {
		t.Fatal("越界位 0x10000 的清位请求也应被拒绝")
	}
	before, after, truncated, ok := setItemMarks(fields, row.WireClass, 16, 1)
	if !ok || !truncated || before != 3 || after != 19 {
		t.Fatalf("置 16 应得 before=3 after=19 并标记截断，实得 %d/%d truncated=%v ok=%v", before, after, truncated, ok)
	}
	if got := u64Of(fields[idx].Num); got != 19 {
		t.Fatalf("存量越界位应在写回时截断，实得 %#x", got)
	}
	if _, cleared, _, ok := setItemMarks(fields, row.WireClass, 2, 0); !ok || cleared != 17 {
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

	_, after, _, ok := setItemMarks(fields, row.WireClass, 1, 1)
	if !ok || after != 17 {
		t.Fatalf("置收藏位应保留其它位: after=%d ok=%v", after, ok)
	}
	_, cleared, _, ok := setItemMarks(fields, row.WireClass, 1, 0)
	if !ok || cleared != 16 {
		t.Fatalf("清收藏位不应影响其它位: cleared=%d ok=%v", cleared, ok)
	}
}

// TestItemMarksTruncationPersistsOnSameValue 覆盖低 16 位不变、但高位需要清理的
// 同值请求：4/9 必须真正写库，重读 SQLite 时只保留低 16 位。
func TestItemMarksTruncationPersistsOnSameValue(t *testing.T) {
	srv, sess, ctx := newMiscProbe(t)
	guids, err := srv.DB.ItemGUIDsByContainers(ctx, 1000001, []string{"backpack"})
	if err != nil {
		t.Fatal(err)
	}
	g := ""
	for _, cand := range guids {
		row, err := srv.DB.GetItemByGUID(ctx, cand)
		if err == nil && row != nil && fieldIdxByCS(row.WireClass, csItemMarks) >= 0 {
			g = cand
			break
		}
	}
	if g == "" {
		t.Fatal("播种物品均无标记位字段")
	}
	row, err := srv.DB.GetItemByGUID(ctx, g)
	if err != nil || row == nil {
		t.Fatalf("取物品行失败: %v %v", row, err)
	}
	fields, err := FieldsFromJSON(row.FieldsJSON)
	if err != nil {
		t.Fatal(err)
	}
	idx := fieldIdxByCS(row.WireClass, csItemMarks)
	fields[idx].Num = ptrU64(0x10003) // 收藏位已为 1，低 16 位不会因本次请求变化。
	fj, err := FieldsToJSON(fields)
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.DB.UpdateItemFields(ctx, row.GUID, fj, row.Qty, row.Durability, row.Workmanship, row.RigGUID); err != nil {
		t.Fatal(err)
	}
	if got := miscItemMarks(t, srv, g); got != 0x10003 {
		t.Fatalf("脏位夹具写入失败: %#x", got)
	}

	sink := &panicLogSink{}
	body, ok := hItemSetFlag(miscCtxLog(sess, 4, 9,
		proto.Args524(proto.GuidArr([]string{g}), proto.U32(0), proto.U32(1), proto.U32(1)),
		slog.New(slog.NewTextHandler(sink, nil))))
	if !ok || len(body) == 0 {
		t.Fatal("4/9 同值截断请求未处理")
	}
	if got := miscItemMarks(t, srv, g); got != 3 {
		t.Fatalf("同值请求应截断并写回低 16 位，实得 %#x", got)
	}
	if !strings.Contains(sink.String(), "已截断写回") {
		t.Fatalf("截断写回应记告警，实得日志: %s", sink.String())
	}
}

// TestItemMarksRejectsNullSentinel 截断与置位后的结果不能是 U16 null 哨兵：
// 无法无损表示时保持数据库原值，也不发送删旧/新增推送。
func TestItemMarksRejectsNullSentinel(t *testing.T) {
	srv, sess, ctx := newMiscProbe(t)
	guids, err := srv.DB.ItemGUIDsByContainers(ctx, 1000001, []string{"backpack"})
	if err != nil {
		t.Fatal(err)
	}
	g := ""
	for _, cand := range guids {
		row, err := srv.DB.GetItemByGUID(ctx, cand)
		if err == nil && row != nil && fieldIdxByCS(row.WireClass, csItemMarks) >= 0 {
			g = cand
			break
		}
	}
	if g == "" {
		t.Fatal("播种物品均无标记位字段")
	}
	row, err := srv.DB.GetItemByGUID(ctx, g)
	if err != nil || row == nil {
		t.Fatalf("取物品行失败: %v %v", row, err)
	}
	fields, err := FieldsFromJSON(row.FieldsJSON)
	if err != nil {
		t.Fatal(err)
	}
	idx := fieldIdxByCS(row.WireClass, csItemMarks)
	fields[idx].Num = ptrU64(0x1FFFE) // 截断为 0xFFFE，再置收藏位会得到 0xFFFF。
	fj, err := FieldsToJSON(fields)
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.DB.UpdateItemFields(ctx, row.GUID, fj, row.Qty, row.Durability, row.Workmanship, row.RigGUID); err != nil {
		t.Fatal(err)
	}
	if got := miscItemMarks(t, srv, g); got != 0x1FFFE {
		t.Fatalf("哨兵边界夹具写入失败: %#x", got)
	}
	gc := attachTestTunnel(t, srv, sess)
	sink := &panicLogSink{}
	body, ok := hItemSetFlag(miscCtxLog(sess, 4, 9,
		proto.Args524(proto.GuidArr([]string{g}), proto.U32(0), proto.U32(1), proto.U32(1)),
		slog.New(slog.NewTextHandler(sink, nil))))
	if !ok || len(body) == 0 {
		t.Fatal("4/9 哨兵边界请求未处理")
	}
	if got := miscItemMarks(t, srv, g); got != 0x1FFFE {
		t.Fatalf("结果为 null 哨兵时不应写库，实得 %#x", got)
	}
	if !strings.Contains(sink.String(), "null 哨兵") {
		t.Fatalf("哨兵拒绝应记告警，实得日志: %s", sink.String())
	}
	assertNoMiscPush(t, gc)
}

// firstMarkedGUID 返回播种物品中第一件带标记位字段的 GUID。
func firstMarkedGUID(t *testing.T, srv *Server) string {
	t.Helper()
	guids, err := srv.DB.ItemGUIDsByContainers(context.Background(), 1000001, []string{"backpack"})
	if err != nil {
		t.Fatal(err)
	}
	for _, g := range guids {
		row, err := srv.DB.GetItemByGUID(context.Background(), g)
		if err == nil && row != nil && fieldIdxByCS(row.WireClass, csItemMarks) >= 0 {
			return g
		}
	}
	t.Fatal("播种物品均无标记位字段")
	return ""
}

// TestItemMarksParamWarnings 多组整数与白名单外置位必须留下可观测告警。
func TestItemMarksParamWarnings(t *testing.T) {
	srv, sess, _ := newMiscProbe(t)
	g := firstMarkedGUID(t, srv)

	groupSink := &panicLogSink{}
	if _, ok := hItemSetFlag(miscCtxLog(sess, 4, 9, proto.Args524(
		proto.GuidArr([]string{g}), proto.U32(0), proto.U32(1), proto.U32(1), proto.U32(1)),
		slog.New(slog.NewTextHandler(groupSink, nil)))); !ok {
		t.Fatal("4/9 多组整数未处理")
	}
	if !strings.Contains(groupSink.String(), "参数多于一组") {
		t.Fatalf("多组整数应记告警，实得日志: %s", groupSink.String())
	}

	bitSink := &panicLogSink{}
	if _, ok := hItemSetFlag(miscCtxLog(sess, 4, 9, proto.Args524(
		proto.GuidArr([]string{g}), proto.U32(0), proto.U32(2), proto.U32(1)),
		slog.New(slog.NewTextHandler(bitSink, nil)))); !ok {
		t.Fatal("4/9 未知位未处理")
	}
	if !strings.Contains(bitSink.String(), "拒绝未知标记位") {
		t.Fatalf("未知位应记告警，实得日志: %s", bitSink.String())
	}
}

// TestItemMarksWriteFailureLogsWarn 写库失败时必须留痕，状态不变且不推送。
func TestItemMarksWriteFailureLogsWarn(t *testing.T) {
	srv, sess, _ := newMiscProbe(t)
	g := firstMarkedGUID(t, srv)
	before := miscItemMarks(t, srv, g)
	gc := attachTestTunnel(t, srv, sess)
	enableReadOnlyDB(t, srv.DB)

	sink := &panicLogSink{}
	body, ok := hItemSetFlag(miscCtxLog(sess, 4, 9,
		proto.Args524(proto.GuidArr([]string{g}), proto.U32(0), proto.U32(1), proto.U32(1)),
		slog.New(slog.NewTextHandler(sink, nil))))
	if !ok || len(body) == 0 {
		t.Fatal("写库失败时仍应回 800 快照")
	}
	if !strings.Contains(sink.String(), "落库失败") {
		t.Fatalf("写库失败应记告警，实得日志: %s", sink.String())
	}
	if got := miscItemMarks(t, srv, g); got != before {
		t.Fatalf("写库失败不应改变标记位: %d -> %d", before, got)
	}
	assertNoMiscPush(t, gc)
}

// TestItemMarksReadFailureLogsWarn 读库故障必须与“物品不存在/非本人”区分，
// 并记录可定位到 GUID 与命令号的告警。
func TestItemMarksReadFailureLogsWarn(t *testing.T) {
	srv, sess, _ := newMiscProbe(t)
	g := firstMarkedGUID(t, srv)
	if err := srv.DB.SQL.Close(); err != nil {
		t.Fatalf("关闭测试数据库失败: %v", err)
	}
	if err := srv.DB.SQL.Ping(); err == nil {
		t.Fatal("测试数据库仍可用，读库失败路径未被覆盖")
	}

	sink := &panicLogSink{}
	body, ok := hItemSetFlag(miscCtxLog(sess, 4, 9,
		proto.Args524(proto.GuidArr([]string{g}), proto.U32(0), proto.U32(1), proto.U32(1)),
		slog.New(slog.NewTextHandler(sink, nil))))
	if !ok || len(body) == 0 {
		t.Fatal("读库失败时仍应回 800 快照")
	}
	logText := sink.String()
	for _, want := range []string{"4/9 读取物品失败", "guid=" + shortGUID(g), "cmd=4/9"} {
		if !strings.Contains(logText, want) {
			t.Fatalf("读库失败日志缺少 %q，实得: %s", want, logText)
		}
	}
}

// TestItemMarksPushFailureLogsWarn 两帧推送都失败时必须分别留痕，不能只减少 pushed。
func TestItemMarksPushFailureLogsWarn(t *testing.T) {
	srv, sess, _ := newMiscProbe(t)
	g := firstMarkedGUID(t, srv)

	sink := &panicLogSink{}
	body, ok := hItemSetFlag(miscCtxLog(sess, 4, 9,
		proto.Args524(proto.GuidArr([]string{g}), proto.U32(0), proto.U32(1), proto.U32(1)),
		slog.New(slog.NewTextHandler(sink, nil))))
	if !ok || len(body) == 0 {
		t.Fatal("推送失败时仍应回 800 快照")
	}
	logText := sink.String()
	for _, want := range []string{
		"4/9 推送 4/21 失败", "cmd=4/21",
		"4/9 推送 4/22 失败", "cmd=4/22",
		"guid=" + shortGUID(g),
	} {
		if !strings.Contains(logText, want) {
			t.Fatalf("推送失败日志缺少 %q，实得: %s", want, logText)
		}
	}
}

// TestItemMarksPushRebuildFailuresLogWarn 写库成功后重读失败或构树失败都不能静默。
func TestItemMarksPushRebuildFailuresLogWarn(t *testing.T) {
	t.Run("重读失败", func(t *testing.T) {
		srv, sess, _ := newMiscProbe(t)
		g := firstMarkedGUID(t, srv)
		trigger := `CREATE TRIGGER item_mark_delete_after_update
			AFTER UPDATE OF fields_json ON item
			WHEN NEW.guid = '` + g + `'
			BEGIN
				DELETE FROM item WHERE guid = NEW.guid;
			END`
		if _, err := srv.DB.SQL.Exec(trigger); err != nil {
			t.Fatalf("创建重读失败触发器: %v", err)
		}

		sink := &panicLogSink{}
		body, ok := hItemSetFlag(miscCtxLog(sess, 4, 9,
			proto.Args524(proto.GuidArr([]string{g}), proto.U32(0), proto.U32(1), proto.U32(1)),
			slog.New(slog.NewTextHandler(sink, nil))))
		if !ok || len(body) == 0 {
			t.Fatal("推送重读失败时仍应回 800 快照")
		}
		logText := sink.String()
		for _, want := range []string{"4/9 推送重读物品失败", "guid=" + shortGUID(g), "cmd=4/9"} {
			if !strings.Contains(logText, want) {
				t.Fatalf("推送重读失败日志缺少 %q，实得: %s", want, logText)
			}
		}
	})

	t.Run("构树失败", func(t *testing.T) {
		srv, sess, _ := newMiscProbe(t)
		g := firstMarkedGUID(t, srv)
		trigger := `CREATE TRIGGER item_mark_corrupt_after_update
			AFTER UPDATE OF fields_json ON item
			WHEN NEW.guid = '` + g + `' AND NEW.fields_json <> 'not-json'
			BEGIN
				UPDATE item SET fields_json = 'not-json' WHERE guid = NEW.guid;
			END`
		if _, err := srv.DB.SQL.Exec(trigger); err != nil {
			t.Fatalf("创建构树失败触发器: %v", err)
		}

		sink := &panicLogSink{}
		body, ok := hItemSetFlag(miscCtxLog(sess, 4, 9,
			proto.Args524(proto.GuidArr([]string{g}), proto.U32(0), proto.U32(1), proto.U32(1)),
			slog.New(slog.NewTextHandler(sink, nil))))
		if !ok || len(body) == 0 {
			t.Fatal("构树失败时仍应回 800 快照")
		}
		logText := sink.String()
		for _, want := range []string{"4/9 构建推送物品树失败", "guid=" + shortGUID(g), "cmd=4/22"} {
			if !strings.Contains(logText, want) {
				t.Fatalf("构树失败日志缺少 %q，实得: %s", want, logText)
			}
		}
	})
}

// TestItemMarksRejectsForeignGUID 4/9 只能修改当前会话玩家的物品。
func TestItemMarksRejectsForeignGUID(t *testing.T) {
	srv, sess, ctx := newMiscProbe(t)
	foreign, err := srv.CreateItem(ctx, 1000002, "tele_10012_tl16", "backpack", 1)
	if err != nil {
		t.Fatal(err)
	}
	row, err := srv.DB.GetItemByGUID(ctx, foreign.GUID)
	if err != nil || row == nil {
		t.Fatalf("读取他人物品失败: %v", err)
	}
	if row.UID != 1000002 {
		t.Fatalf("夹具归属错误: uid=%d", row.UID)
	}
	before := miscItemMarks(t, srv, foreign.GUID)
	gc := attachTestTunnel(t, srv, sess)

	body, ok := hItemSetFlag(miscCtx(sess, 4, 9,
		proto.Args524(proto.GuidArr([]string{foreign.GUID}), proto.U32(0), proto.U32(1), proto.U32(1))))
	if !ok || len(body) == 0 {
		t.Fatal("跨玩家请求仍应回 800 快照")
	}
	if after := miscItemMarks(t, srv, foreign.GUID); after != before {
		t.Fatalf("跨玩家请求不应改库: %d -> %d", before, after)
	}
	assertNoMiscPush(t, gc)
}
