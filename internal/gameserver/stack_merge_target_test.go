package gameserver

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"strings"
	"testing"

	"rf4server/internal/proto"
	"rf4server/internal/store"
)

func preparedStack(t *testing.T, s *Server, id string, qty, guid int64) *store.Item {
	t.Helper()
	it, err := s.prepareNewItemWithCount(t.Context(), splitUID, id, "backpack", qty, fmt.Sprintf("%032x", guid))
	if err != nil {
		t.Fatal(err)
	}
	return it
}

func stackTestTx(t *testing.T, db *store.DB) *sql.Tx {
	t.Helper()
	tx, err := beginEconomyTx(t.Context(), db)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tx.Rollback() })
	return tx
}

func TestStackMergeTargetOrder(t *testing.T) {
	for _, tc := range []struct {
		name    string
		slot    int64
		created float64
		guid    int64
	}{
		{"slot", 2, 1, 4},
		{"created_ts", 1, 3, 4},
		{"guid", 1, 2, 6},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, db := newStaticRigTestServer(t)
			ctx := t.Context()
			const id = "fish_pieces"
			if _, err := db.EnsureProfile(ctx, splitUID+1); err != nil {
				t.Fatal(err)
			}
			other := preparedStack(t, s, id, 10, 1)
			other.UID++
			mounted := preparedStack(t, s, id, 10, 2)
			mounted.Container, mounted.RigGUID = "rig", "rod"
			different := preparedStack(t, s, "dip_op_c", 10, 3)
			later := preparedStack(t, s, id, 10, tc.guid)
			later.Slot, later.CreatedTS = tc.slot, tc.created
			first := preparedStack(t, s, id, 10, 5)
			// 标准查询只限定容器，不额外过滤背包行的 rig_guid。
			first.Slot, first.CreatedTS, first.RigGUID = 1, 2, "rod"
			for _, it := range []*store.Item{other, mounted, different, later, first} {
				if err := db.InsertItem(ctx, it); err != nil {
					t.Fatal(err)
				}
			}
			row, merged, err := s.AddToStack(ctx, splitUID, id, "backpack", 1)
			if err != nil || !merged || row.GUID != first.GUID || row.Qty != 11 {
				t.Fatalf("按件追加: %+v %v", row, err)
			}
			gift := preparedStack(t, s, id, 5, 7)
			extra := preparedStack(t, s, id, 8, 8)
			tx := stackTestTx(t, db)
			row, merged, err = grantPreparedItemTx(ctx, tx, gift, true)
			if err != nil || !merged || row.GUID != first.GUID || row.Qty != 16 {
				t.Fatalf("普通发放: %+v %v", row, err)
			}
			row, err = grantEventStageGiftItemTx(ctx, tx, extra)
			if err != nil || row.GUID != first.GUID || row.Qty != 24 {
				t.Fatalf("阶段奖励: %+v %v", row, err)
			}
			row, merged, err = grantPreparedItemTx(ctx, tx, gift, false)
			if err != nil || merged || row.GUID != gift.GUID || row.Qty != 5 {
				t.Fatalf("禁止合堆: %+v %v", row, err)
			}
		})
	}
}

func TestStackMergeQuantityLimits(t *testing.T) {
	// 咖啡、碎沸粒和小药的数量槽均为 U32。无数量槽的旧行沿用 int64 上限。
	for _, class := range []string{"aafdnnmleob", "deckldefiap", "bpmmimcmpof"} {
		if got := bundleQuantityLimit(class); got != math.MaxUint32 {
			t.Errorf("%s 上限=%d", class, got)
		}
	}
	if got := bundleQuantityLimit(""); got != math.MaxInt64 {
		t.Errorf("无数量槽上限=%d", got)
	}
}

func TestStackMergeCapacity(t *testing.T) {
	const max = math.MaxUint32
	for _, tc := range []struct {
		name              string
		cur, add, want    int64
		overflow, invalid bool
	}{
		{"below", 10, 5, 15, false, false},
		{"exact", max - 5, 5, max, false, false},
		{"one_over", max - 4, 5, 5, true, false},
		{"full", max, 5, 5, true, false},
		{"zero", 10, 0, 11, false, true},
		{"negative", 10, -1, 11, false, true},
		{"over_limit", 10, max + 1, 0, true, true},
		{"int64", 10, math.MaxInt64, 0, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, db := newStaticRigTestServer(t)
			ctx := t.Context()
			const id = "fcb_coffee_can2"
			first := preparedStack(t, s, id, tc.cur, 1)
			second := preparedStack(t, s, id, 1, 2)
			gift := preparedStack(t, s, id, 5, 3)
			gift.Qty = tc.add
			for _, it := range []*store.Item{first, second} {
				if err := db.InsertItem(ctx, it); err != nil {
					t.Fatal(err)
				}
			}
			setStackOrder(t, db, first, second)
			tx := stackTestTx(t, db)
			row, merged, err := grantPreparedItemTx(ctx, tx, gift, true)
			if tc.overflow {
				if err == nil || err.Error() != "堆叠物品数量溢出: "+id || merged || row != nil {
					t.Fatalf("普通发放应报溢出: %+v %v", row, err)
				}
			} else if err != nil || !merged || row.GUID != first.GUID || row.Qty != tc.want {
				t.Fatalf("普通发放: %+v %v", row, err)
			}
			if err := tx.Rollback(); err != nil {
				t.Fatal(err)
			}
			tx = stackTestTx(t, db)
			row, err = grantEventStageGiftItemTx(ctx, tx, gift)
			if tc.invalid {
				if err == nil || err.Error() != "阶段奖励数量超出数量槽范围: "+id || row != nil {
					t.Fatalf("非法奖励: %+v %v", row, err)
				}
				return
			}
			wantGUID := first.GUID
			if tc.overflow {
				wantGUID = gift.GUID
			}
			if err != nil || row.GUID != wantGUID || row.Qty != tc.want {
				t.Fatalf("阶段奖励: %+v %v", row, err)
			}
			if err := tx.Commit(); err != nil {
				t.Fatal(err)
			}
			checkGrantStack(t, db, row, tc.want)
			checkGrantStack(t, db, second, 1)
			if tc.overflow {
				checkGrantStack(t, db, first, tc.cur)
			}
		})
	}
}

func TestStackMergeStageQtySlots(t *testing.T) {
	for _, tc := range []struct {
		remaining uint64
		want      int64
	}{{95, 195}, {0, 200}} {
		s, db := newStaticRigTestServer(t)
		old := seedCat58Row(t, db, splitUID, fmt.Sprintf("%032x", 1), tc.remaining)
		gift := preparedStack(t, s, "dip_op_c", 100, 2)
		tx := stackTestTx(t, db)
		row, err := grantEventStageGiftItemTx(t.Context(), tx, gift)
		if err != nil || row.GUID != old.GUID || row.Qty != tc.want {
			t.Fatalf("剩余 %d: %+v %v", tc.remaining, row, err)
		}
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}
		checkGrantStack(t, db, row, tc.want)
	}
}

// 每行都要看见同一事务中刚插入或刚更新的堆。第一种来源满后仍须整行另存。
func TestStackMergeStageSources(t *testing.T) {
	s, db := newStaticRigTestServer(t)
	ctx := t.Context()
	const red = "boil_red_12"
	const blue = "boil_blue_12"
	const max = math.MaxUint32
	cases := []struct {
		source string
		qty    int64
		target int
		want   int64
	}{
		{red, max - 5, 0, max - 5},
		{blue, 10, 1, 10},
		{red, 5, 0, max},
		{blue, 8, 1, 18},
		{red, 3, 4, 3},
		{"boil_red_16", 4, 5, 4},
		{"", 2, 6, 2},
		{"", 3, 6, 5},
	}
	gifts := make([]*store.Item, len(cases))
	for i, tc := range cases {
		it := preparedStack(t, s, crushedBoilsItemID, tc.qty, int64(i+1))
		fields, err := FieldsFromJSON(it.FieldsJSON)
		if err != nil {
			t.Fatal(err)
		}
		fields[0].Str = proto.S(tc.source)
		if i == 6 { // 来源字段缺失与空字符串匹配
			fields[0].Str = nil
		}
		it.FieldsJSON, err = FieldsToJSON(fields)
		if err != nil {
			t.Fatal(err)
		}
		gifts[i] = it
	}
	tx := stackTestTx(t, db)
	for i, tc := range cases {
		row, err := grantEventStageGiftItemTx(ctx, tx, gifts[i])
		if err != nil || row.GUID != gifts[tc.target].GUID || row.Qty != tc.want {
			t.Fatalf("奖励 %d: %+v %v", i, row, err)
		}
		stored, err := getItemTx(ctx, tx, row.GUID)
		if err != nil || stored.Qty != tc.want {
			t.Fatalf("库存 %d: %+v %v", i, stored, err)
		}
		if src, ok := crushedBoilSource(stored.FieldsJSON); !ok || src != tc.source {
			t.Fatalf("奖励 %d 来源=%q", i, src)
		}
	}
}

func TestStackMergeFailure(t *testing.T) {
	for _, tc := range []struct{ name, setup, want string }{
		{"scan", "UPDATE item SET created_ts='bad timestamp'", "created_ts"},
		{"source", "UPDATE item SET fields_json='['", "malformed JSON"},
		{"fields", "UPDATE item SET fields_json='['", "解析旧物品堆"},
		{"update", "CREATE TEMP TRIGGER reject BEFORE UPDATE ON item BEGIN SELECT RAISE(ABORT,'reject update'); END", "reject update"},
		{"definition", "", ""},
		{"cancel", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, db := newStaticRigTestServer(t)
			ctx := t.Context()
			id := "fish_pieces"
			if tc.name == "source" {
				id = crushedBoilsItemID
			}
			splitTestItem(t, s, id, 1)
			gift := preparedStack(t, s, id, 2, 2)
			if tc.setup != "" {
				splitExec(t, db, tc.setup)
			}
			before := splitState(t, db)
			tx := stackTestTx(t, db)
			var cause error
			switch tc.name {
			case "definition":
				gift.ItemID = "missing_stack_definition"
				cause = sql.ErrNoRows
			case "cancel":
				var cancel context.CancelFunc
				ctx, cancel = context.WithCancel(ctx)
				cancel()
				cause = context.Canceled
			}
			check := func(row *store.Item, err error) {
				t.Helper()
				if row != nil || err == nil || (cause != nil && !errors.Is(err, cause)) || !strings.Contains(err.Error(), tc.want) {
					t.Fatalf("错误返回: %+v %v", row, err)
				}
				if _, err := getItemTx(t.Context(), tx, gift.GUID); !errors.Is(err, sql.ErrNoRows) {
					t.Fatalf("失败后不应插入: %v", err)
				}
			}
			row, merged, err := grantPreparedItemTx(ctx, tx, gift, true)
			if merged {
				t.Fatal("错误返回合堆成功")
			}
			check(row, err)
			check(grantEventStageGiftItemTx(ctx, tx, gift))
			if err := tx.Rollback(); err != nil {
				t.Fatal(err)
			}
			if splitState(t, db) != before {
				t.Fatal("回滚后库存变化")
			}
		})
	}
}
