package gameserver

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"rf4server/internal/store"
)

func newCouponRepairTest(t *testing.T) (*Server, *store.Item) {
	t.Helper()
	db := openRecipeTestDB(t)
	db.SQL.SetMaxOpenConns(1)
	s := newSkillsCraftServer(t, db)
	const uid = 2100071
	if _, err := db.EnsureProfile(t.Context(), uid); err != nil {
		t.Fatal(err)
	}
	row := grantCoupons(t, s, uid, 1)[0]
	return s, mustItem(t, db, row.GUID)
}

// ahgeldclmdj 的 f11 是唯一数量槽，没有 UI 镜像。只允许 f6 时间戳和数量变化。
func checkCouponWrite(t *testing.T, before, after store.Item, want int64) {
	t.Helper()
	fields := snapshotFields(t, before.FieldsJSON)
	got := snapshotFields(t, after.FieldsJSON)
	if len(fields) != 13 || len(got) != 13 || u64Of(got[6].Num) <= u64Of(fields[6].Num) {
		t.Fatalf("券字段布局或创建时间异常: %s", after.FieldsJSON)
	}
	fields[6].Num = got[6].Num
	fields[11].Num = ptrU64(uint64(want))
	before.FieldsJSON = snapshotJSON(t, fields)
	before.Qty = want
	if after != before {
		t.Fatalf("券行不符\n得到 %+v\n期望 %+v", after, before)
	}
}

func TestCouponQuantityBoundaries(t *testing.T) {
	for _, tc := range []struct {
		input, expand, compensate int64
	}{
		{-10, 1, 7}, {-1, 1, 7}, {0, 1, 0}, {1, 1, 1}, {2, 2, 2}, {10, 10, 10},
	} {
		t.Run(fmt.Sprint(tc.input), func(t *testing.T) {
			s, row := newCouponRepairTest(t)
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			// 列和协议数量故意不一致。补偿拒绝负数时两者都要原样保留。
			splitExec(t, s.DB, "UPDATE item SET qty=7 WHERE guid=?", row.GUID)
			before := mustItem(t, s.DB, row.GUID)
			err := s.setCouponRowQuantity(ctx, row.GUID, tc.input)
			after := mustItem(t, s.DB, row.GUID)
			if tc.input < 0 {
				if err == nil || err.Error() != fmt.Sprintf("券数量不能为负: %d", tc.input) || after.Qty != tc.compensate || *after != *before {
					t.Fatalf("负数补偿未被拒绝或改动了券行: %v", err)
				}
			} else if err != nil {
				t.Fatal(err)
			} else {
				checkCouponWrite(t, *before, *after, tc.compensate)
			}
			if n, _ := couponRowCount(t, s, row.UID); n != 1 {
				t.Fatalf("补偿后券行数=%d", n)
			}

			splitExec(t, s.DB, "UPDATE item SET qty=7, fields_json=? WHERE guid=?", row.FieldsJSON, row.GUID)
			tx, err := s.DB.SQL.BeginTx(ctx, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer tx.Rollback()
			if err := s.setCouponRowQuantityTx(ctx, tx, row.GUID, tc.input); err != nil {
				t.Fatal(err)
			}
			if err := tx.Commit(); err != nil {
				t.Fatal(err)
			}
			checkCouponWrite(t, *before, *mustItem(t, s.DB, row.GUID), tc.expand)
			if n, _ := couponRowCount(t, s, row.UID); n != 1 {
				t.Fatalf("展开改量后券行数=%d", n)
			}
		})
	}
}

func TestCouponQuantityOuterRollback(t *testing.T) {
	s, row := newCouponRepairTest(t)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	// 时间在未来时每次只加 1，第二次写必须读取本事务第一次的结果。
	splitExec(t, s.DB, "UPDATE item SET fields_json=json_set(fields_json,'$[6].v',900000000000000000) WHERE guid=?", row.GUID)
	before := mustItem(t, s.DB, row.GUID)
	tx, err := s.DB.SQL.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if err := s.setCouponRowQuantityTx(ctx, tx, "missing", 1); !errors.Is(err, sql.ErrNoRows) || !strings.Contains(err.Error(), "梦鱼券展开读取 missing") {
		t.Fatalf("展开缺行: %v", err)
	}
	prev := before
	for i, qty := range []int64{10, 2} {
		if err := s.setCouponRowQuantityTx(ctx, tx, row.GUID, qty); err != nil {
			t.Fatal(err)
		}
		got, err := getItemTx(ctx, tx, row.GUID)
		if err != nil {
			t.Fatal(err)
		}
		checkCouponWrite(t, *prev, *got, qty)
		if ticks := u64Of(snapshotFields(t, got.FieldsJSON)[6].Num); ticks != 900000000000000001+uint64(i) {
			t.Fatalf("事务内时间戳=%d", ticks)
		}
		prev = got
	}
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	if *mustItem(t, s.DB, row.GUID) != *before {
		t.Fatal("回滚后券行未恢复")
	}
	if err := s.setCouponRowQuantityTx(ctx, tx, row.GUID, 1); !errors.Is(err, sql.ErrTxDone) {
		t.Fatalf("已结束事务: %v", err)
	}
}

func TestCouponQuantityErrors(t *testing.T) {
	s, row := newCouponRepairTest(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := s.setCouponRowQuantity(ctx, row.GUID, -1); err == nil || err.Error() != "券数量不能为负: -1" {
		t.Fatalf("应在开启事务前拒绝负数: %v", err)
	}
	if err := s.setCouponRowQuantity(ctx, row.GUID, 1); !errors.Is(err, context.Canceled) || !strings.Contains(err.Error(), "梦鱼券补偿开启事务") {
		t.Fatalf("开启事务: %v", err)
	}
	if err := s.setCouponRowQuantity(t.Context(), "missing", 1); !errors.Is(err, sql.ErrNoRows) || !strings.Contains(err.Error(), "梦鱼券补偿读取 missing") {
		t.Fatalf("补偿缺行: %v", err)
	}
	// 用缺列的临时表遮住 item，使查询本身失败，区别于找不到 GUID。
	splitExec(t, s.DB, "CREATE TEMP TABLE item(guid TEXT)")
	readErr := s.setCouponRowQuantity(t.Context(), row.GUID, 2)
	splitExec(t, s.DB, "DROP TABLE temp.item")
	if readErr == nil || errors.Is(readErr, sql.ErrNoRows) || !strings.Contains(readErr.Error(), "梦鱼券补偿读取 "+row.GUID) {
		t.Fatalf("查询失败: %v", readErr)
	}
	enableReadOnlyDB(t, s.DB)
	err := s.setCouponRowQuantity(t.Context(), row.GUID, 2)
	disableReadOnlyDB(t, s.DB)
	if err == nil || !strings.Contains(err.Error(), row.GUID+" 写回失败") || *mustItem(t, s.DB, row.GUID) != *row {
		t.Fatalf("只读写回: %v", err)
	}
	for _, tc := range []struct{ name, setup, want string }{
		{"empty", "UPDATE item SET fields_json=''", "字段解析失败: %!w(<nil>)"},
		{"array", "UPDATE item SET fields_json='[]'", "字段解析失败: %!w(<nil>)"},
		{"broken", "UPDATE item SET fields_json='['", "字段解析失败: fields_json 解析"},
		{"short", "UPDATE item SET fields_json='[{}]'", "无数量槽（wire_class=ahgeldclmdj）"},
		{"class", "UPDATE item SET wire_class='unknown'", "无数量槽（wire_class=unknown）"},
		{"ignore", "CREATE TEMP TRIGGER skip BEFORE UPDATE ON item BEGIN SELECT RAISE(IGNORE); END", ""},
		{"commit", `PRAGMA foreign_keys=ON;
            CREATE TEMP TABLE absent(id INTEGER PRIMARY KEY);
            CREATE TEMP TABLE deferred_check(id INTEGER REFERENCES absent(id) DEFERRABLE INITIALLY DEFERRED);
            CREATE TEMP TRIGGER fail_commit AFTER UPDATE ON item BEGIN INSERT INTO deferred_check VALUES(1); END`, "提交失败"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, row := newCouponRepairTest(t)
			splitExec(t, s.DB, tc.setup)
			before := mustItem(t, s.DB, row.GUID)
			err := s.setCouponRowQuantity(t.Context(), row.GUID, 10)
			if tc.want == "" { // 原实现不检查 RowsAffected。
				if err != nil {
					t.Fatal(err)
				}
			} else if err == nil || !strings.HasPrefix(err.Error(), "梦鱼券 "+row.GUID+" "+tc.want) {
				t.Fatalf("期望 %s，得到 %v", tc.want, err)
			}
			var syntax *json.SyntaxError
			if tc.name == "broken" && !errors.As(err, &syntax) {
				t.Fatalf("丢失 JSON 错误: %v", err)
			}
			if *mustItem(t, s.DB, row.GUID) != *before {
				t.Fatal("券行被改写")
			}
		})
	}
}

func TestCouponRepairRollbackAndRetry(t *testing.T) {
	s, row := newCouponRepairTest(t)
	db, ctx := s.DB, t.Context()
	seedCouponGrantAudit(t, db, row.UID, 4, 1000)
	seedTrophyCraftTxn(t, db, row.UID, "fish_board_l_16", 1100)
	checkMarker := func(key string, want bool) {
		t.Helper()
		_, done, err := db.KVGet(ctx, key)
		if done != want || (err != nil && !errors.Is(err, sql.ErrNoRows)) {
			t.Fatalf("%s 完成=%t 期望=%t err=%v", key, done, want, err)
		}
	}

	splitExec(t, db, "CREATE TEMP TRIGGER reject_qty BEFORE UPDATE OF qty ON item BEGIN SELECT RAISE(ABORT,'reject qty'); END")
	if n, err := s.repairCouponGrantQuantities(ctx); n != 0 || err == nil || !strings.Contains(err.Error(), "reject qty") {
		t.Fatalf("补偿写回失败: fixed=%d err=%v", n, err)
	}
	checkMarker(couponGrantRepairKey, false)
	if *mustItem(t, db, row.GUID) != *row {
		t.Fatal("补偿失败后券行变化")
	}
	splitExec(t, db, "DROP TRIGGER reject_qty")
	if n, err := s.repairCouponGrantQuantities(ctx); n != 1 || err != nil {
		t.Fatalf("补偿重试: fixed=%d err=%v", n, err)
	}
	checkMarker(couponGrantRepairKey, true)
	checkCouponWrite(t, *row, *mustItem(t, db, row.GUID), 3)

	// 原行归一、第一张新券插入后，让第二张插入失败。v2 逐玩家记日志并保留重试机会。
	before := splitState(t, db)
	splitExec(t, db, `CREATE TEMP TRIGGER reject_insert BEFORE INSERT ON item
        WHEN (SELECT COUNT(*) FROM item WHERE item_id=NEW.item_id)=2
        BEGIN SELECT RAISE(ABORT,'reject insert'); END`)
	if n, err := s.repairCouponRowLayout(ctx); n != 0 || err != nil || splitState(t, db) != before {
		t.Fatalf("展开未整体回滚: fixed=%d err=%v", n, err)
	}
	checkMarker(couponRowRepairKey, false)
	splitExec(t, db, "DROP TRIGGER reject_insert")
	for _, want := range []int{1, 0} {
		if n, err := s.repairCouponRowLayout(ctx); n != want || err != nil {
			t.Fatalf("展开重试: fixed=%d err=%v", n, err)
		}
		checkMarker(couponRowRepairKey, true)
		if n, qty := couponRowCount(t, s, row.UID); n != 3 || qty != 3 {
			t.Fatalf("期望 3 行 3 张，得到 %d 行 %d 张", n, qty)
		}
	}
}
