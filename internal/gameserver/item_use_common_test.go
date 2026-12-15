package gameserver

import (
	"bytes"
	"fmt"
	"testing"

	"rf4server/internal/proto"
)

func checkItemUseFailure(t *testing.T, ctx *Ctx, use Handler, kind, message string) {
	t.Helper()
	body, handled := use(ctx)
	got, present, _, failure := ctx.replyCapture.snapshot()
	want := proto.BuildFailureEnvelope(ctx.CallID, kind, message)
	if body != nil || !handled || !present || !failure || !bytes.Equal(got, want) || len(ctx.afterResponse) != 0 {
		t.Fatalf("body=%x handled=%v failure=%v pushes=%d got=%x want=%x", body, handled, failure, len(ctx.afterResponse), got, want)
	}
}

func TestItemUseRejections(t *testing.T) {
	const book, premium, drink = "spinning_book", "premium_3d", "rd_red_vine"
	for _, tc := range []struct {
		name, item, setup, message string
	}{
		{"book owner", book, "UPDATE item SET uid=1000002", "只能阅读自己背包中的技能书"},
		{"book container before class", book, "UPDATE item SET container='tent', type_id=0", "只能阅读自己背包中的技能书"},
		{"book class", book, "UPDATE item SET type_id=0", "技能书状态无效，请刷新背包"},
		{"book missing category", book, `UPDATE item_def SET attrs_json='{}' WHERE item_id='spinning_book'`, "技能书缺少有效的技能类别"},
		{"book category limit", book, `UPDATE item_def SET attrs_json='{"ndnngghaelp":12}' WHERE item_id='spinning_book'`, "技能书缺少有效的技能类别"},
		{"book missing target", book, `UPDATE item_def SET attrs_json='{"ndnngghaelp":2}' WHERE item_id='spinning_book'`, "技能书缺少目标熟练度"},
		{"book target", book, `UPDATE item_def SET attrs_json='{"ndnngghaelp":2,"fejmchnmimb":0}' WHERE item_id='spinning_book'`, "技能书目标熟练度无效"},
		{"membership rig", premium, "UPDATE item SET rig_guid='mounted'", "只能使用自己背包中的会员物品"},
		{"zero days", premium, `UPDATE item_def SET attrs_json='{"mgbjgaebnne":0}' WHERE item_id='premium_3d'`, "会员时长无效"},
		{"too many days", premium, `UPDATE item_def SET attrs_json='{"mgbjgaebnne":3661}' WHERE item_id='premium_3d'`, "会员时长无效"},
		{"permanent", premium, "UPDATE profile SET membership=2", "物品使用未完成，请重试"},
		{"drink container", drink, "UPDATE item SET container='tent'", "只能使用自己背包中的消耗品"},
		{"drink class", drink, "UPDATE item SET type_id=0", "消耗品状态无效，请刷新背包"},
		{"drink quantity", drink, "UPDATE item SET qty=0", "饮品数量无效，请刷新背包"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, db := newEconomyTxTestServer(t)
			if _, err := db.EnsureProfile(t.Context(), 1000001); err != nil {
				t.Fatal(err)
			}
			row := economyTestItem(t, s, 1000001, tc.item, "backpack", 1)
			if _, err := db.SQL.Exec(tc.setup); err != nil {
				t.Fatal(err)
			}
			before, err := db.GetItemByGUID(t.Context(), row.GUID)
			if err != nil {
				t.Fatal(err)
			}
			ctx := drinkUseTestCtx(t, s, 1, row.GUID, 0)
			checkItemUseFailure(t, ctx, hItemUse, "System.InvalidOperationException", tc.message)
			if after, err := db.GetItemByGUID(t.Context(), row.GUID); err != nil || *after != *before {
				t.Fatalf("拒绝后物品变动: %+v err=%v", after, err)
			}
		})
	}
}

func TestItemUseLookupAndFallback(t *testing.T) {
	for _, tc := range []struct {
		item, owner, retry string
		use                func(*Server, *Ctx) ([]byte, bool)
	}{
		{"spinning_book", "只能阅读自己背包中的技能书", "阅读技能书未完成，请重试", (*Server).useSkillBook},
		{"premium_3d", "只能使用自己背包中的会员物品", "物品使用未完成，请重试", (*Server).useMembershipItem},
		{"rd_red_vine", "只能使用自己背包中的消耗品", "饮用未完成，请重试", (*Server).useAlcoholDrink},
	} {
		t.Run(tc.item, func(t *testing.T) {
			s, db := newEconomyTxTestServer(t)
			row := economyTestItem(t, s, 1000001, tc.item, "backpack", 1)
			use := func(ctx *Ctx) ([]byte, bool) { return tc.use(s, ctx) }
			closed := drinkUseTestCtx(t, s, 1, row.GUID, 1)
			closed.Sess.closed.Store(true)
			checkItemUseFailure(t, closed, use, "System.InvalidOperationException", "会话已关闭，请重新连接")

			missingStorage := drinkUseTestCtx(t, s, 1, row.GUID, 0)
			missingStorage.Tree = proto.Args524(proto.Null(), proto.Guid(row.GUID))
			checkItemUseFailure(t, missingStorage, use, "System.InvalidOperationException", tc.owner)
			checkItemUseFailure(t, drinkUseTestCtx(t, s, 1, row.GUID, 1), use, "System.InvalidOperationException", tc.owner)

			fallback := func(ctx *Ctx) {
				t.Helper()
				body, handled := use(ctx)
				if body != nil || handled || ctx.replyCapture.present || len(ctx.afterResponse) != 0 {
					t.Fatalf("应交给下一处理器: tree=%+v body=%x handled=%v", ctx.Tree, body, handled)
				}
			}
			for _, tree := range []*proto.Value{
				nil, proto.Args524(proto.U32(0)), proto.Args524(proto.U32(0), proto.U32(1)),
				proto.Args524(proto.U32(0), proto.Guid(zeroGUID)),
				proto.Args524(proto.U32(0), proto.Guid(row.GUID), proto.U32(1)),
			} {
				ctx := drinkUseTestCtx(t, s, 2, row.GUID, 0)
				ctx.Tree = tree
				fallback(ctx)
			}
			fallback(drinkUseTestCtx(t, s, 3, NewItemGUID(), 0))
			if _, err := db.SQL.Exec("UPDATE item_def SET category='bad' WHERE numeric_id=?", row.NumericID); err != nil {
				t.Fatal(err)
			}
			checkItemUseFailure(t, drinkUseTestCtx(t, s, 3, row.GUID, 0), use, "System.InvalidOperationException", tc.retry)
			if _, err := db.SQL.Exec("UPDATE item SET numeric_id=-1 WHERE guid=?", row.GUID); err != nil {
				t.Fatal(err)
			}
			fallback(drinkUseTestCtx(t, s, 4, row.GUID, 0))
			// SQLite 非数字文本会触发 Scan 错误，不能按缺行回退。
			if _, err := db.SQL.Exec("UPDATE item SET numeric_id='bad' WHERE guid=?", row.GUID); err != nil {
				t.Fatal(err)
			}
			checkItemUseFailure(t, drinkUseTestCtx(t, s, 5, row.GUID, 0), use, "System.InvalidOperationException", tc.retry)
		})
	}
}

func TestItemUseDrinkReceiptBeforeArgs(t *testing.T) {
	s := newDrinkUseTestServer(t)
	row := drinkUseTestItem(t, s, "rd_red_vine", 2, 0)
	body, handled := s.useAlcoholDrink(drinkUseTestCtx(t, s, 1, row.GUID, 0))
	if !handled || len(body) == 0 {
		t.Fatal("首次饮用失败")
	}
	replay := drinkUseTestCtx(t, s, 1, row.GUID, 0)
	replay.Tree = nil
	if got, ok := s.useAlcoholDrink(replay); !ok || !bytes.Equal(body, got) || len(replay.afterResponse) != 0 {
		t.Fatalf("回执应先于参数校验: handled=%v body=%x", ok, got)
	}
	conflict := drinkUseTestCtx(t, s, 1, row.GUID, 1)
	conflict.Tree = nil
	checkItemUseFailure(t, conflict, s.useAlcoholDrink, "System.InvalidOperationException", "饮用请求与已处理的请求不一致")
	drinkUseTestQty(t, s, row.GUID, 1, 0)
	drinkUseTestCount(t, s, "SELECT COUNT(*) FROM drink_bonus_effect", 1)
}

func TestItemUseFullResult(t *testing.T) {
	s := newDrinkUseTestServer(t)
	setSatiety(t, s, 1)
	food := drinkUseTestItem(t, s, "carrot", 1, 0)
	checkItemUseFailure(t, drinkUseTestCtx(t, s, 2, food.GUID, 0), s.useAlcoholDrink, "RF4.API.APIError", "55")
	drinkUseTestQty(t, s, food.GUID, 1, 0)
}

func TestItemUseSnapshotAndPushOrder(t *testing.T) {
	const uid = 1000001
	for _, tc := range []struct {
		item      string
		count     int64
		callbacks int
	}{
		{"spinning_book", 1, 1},
		{"premium_3d", 2, 1},
		{"rd_red_vine", 2, 1},
		{"carrot", 1, 2},
	} {
		t.Run(tc.item, func(t *testing.T) {
			s, db := newEconomyTxTestServer(t)
			if _, err := db.EnsureProfile(t.Context(), uid); err != nil {
				t.Fatal(err)
			}
			if err := db.KVSet(t.Context(), drinkReportKey(uid), "1"); err != nil {
				t.Fatal(err)
			}
			setSatiety(t, s, 0.3)
			// 直接构造已有堆叠，会员品类不走普通计件合并。
			row, err := s.prepareNewItemWithCount(t.Context(), uid, tc.item, "backpack", tc.count, "")
			if err != nil {
				t.Fatal(err)
			}
			if err := db.InsertItem(t.Context(), row); err != nil {
				t.Fatal(err)
			}
			h := newMailTestSession(t, s, 1, uid)
			ctx := drinkUseTestCtx(t, s, 1, row.GUID, 0)
			ctx.Sess = h.sess
			body, handled := hItemUse(ctx)
			if !handled || len(body) == 0 || len(ctx.afterResponse) != tc.callbacks {
				t.Fatalf("handled=%v body=%x callbacks=%d", handled, body, len(ctx.afterResponse))
			}
			snapshot := decodeTreeValue(t, s, body)
			if snapshot.TypeID != 800 {
				t.Fatalf("快照类型=%d", snapshot.TypeID)
			}
			ctx.afterResponse[0]()
			switch tc.item {
			case "spinning_book":
				nextMailTestPush(t, h, 2, 4)
			case "premium_3d":
				nextMailTestPush(t, h, 2, 1)
				p, err := db.GetProfile(t.Context(), uid)
				if err != nil {
					t.Fatal(err)
				}
				var count int
				err = db.SQL.QueryRow(`SELECT COUNT(*) FROM txn WHERE uid=? AND kind='membership_item' AND item_id=? AND guid=?
					AND silver_delta=0 AND gold_delta=0 AND note=?`, uid, tc.item, row.GUID, fmt.Sprintf("+3 days -> %d", p.MembershipExp)).Scan(&count)
				if err != nil || count != 1 {
					t.Fatalf("会员流水 count=%d err=%v", count, err)
				}
			}
			if tc.count == 1 {
				removed := snapshot.Field(2).Val
				push := nextMailTestPush(t, h, 4, 21).ArgItem(0)
				for _, v := range []*proto.Value{removed, push} {
					if v.ArgCount() != 1 || v.ArgItem(0).Hex != row.GUID {
						t.Fatalf("移除列表=%+v", v)
					}
				}
			} else {
				updated := snapshot.Field(1).Val
				push := nextMailTestPush(t, h, 4, 22)
				for _, v := range []*proto.Value{updated, push} {
					item := v.ArgItem(0)
					if v.ArgCount() != 1 || item == nil || item.Class != row.WireClass || item.Field(fieldIdxByCS(item.Class, csGUID)).Hex != row.GUID ||
						u64Of(item.Field(stackQtyFieldIdx(item.Class)).Num) != 1 {
						t.Fatalf("更新列表=%+v", v)
					}
				}
				if got, err := db.GetItemByGUID(t.Context(), row.GUID); err != nil || got.Qty != 1 {
					t.Fatalf("扣物后实例=%+v err=%v", got, err)
				}
			}
			switch tc.item {
			case "rd_red_vine":
				nextMailTestPush(t, h, 24, 27)
			case "carrot":
				ctx.afterResponse[1]()
				nextMailTestPush(t, h, 2, 2)
			}
		})
	}
}
