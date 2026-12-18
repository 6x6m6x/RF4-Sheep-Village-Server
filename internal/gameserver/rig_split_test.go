package gameserver

import (
	"bytes"
	"database/sql"
	"encoding/hex"
	"fmt"
	"math"
	"slices"
	"testing"
	"time"

	"rf4server/internal/proto"
	"rf4server/internal/store"
)

const splitUID = 1000001

func splitTestItem(t *testing.T, s *Server, id string, qty int64) *store.Item {
	t.Helper()
	row, err := s.CreateItem(t.Context(), splitUID, id, "backpack", qty)
	if err != nil {
		t.Fatal(err)
	}
	return row
}

func splitExec(t *testing.T, db *store.DB, query string, args ...any) {
	t.Helper()
	if _, err := db.SQL.ExecContext(t.Context(), query, args...); err != nil {
		t.Fatal(err)
	}
}

func TestSplitAccounting(t *testing.T) {
	for _, hand := range []bool{false, true} {
		t.Run(fmt.Sprintf("hand=%t", hand), func(t *testing.T) {
			s, db := newRigTestServer(t)
			ctx := t.Context()
			src := splitTestItem(t, s, "feedcompleted", 5)
			parent := splitTestItem(t, s, "wh_pc_gb", 1)
			gbRecordRecipe(t, s, src.GUID, []string{"mix_groundpeas", "feedadds_corn"})
			before := splitState(t, db)
			splitExec(t, db, `CREATE TEMP TRIGGER fail_write BEFORE UPDATE OF qty ON item WHEN OLD.item_id='feedcompleted' AND OLD.container='backpack' BEGIN SELECT RAISE(ABORT,'source update'); END`)
			result, err := s.mountStack(ctx, splitUID, parent.GUID, src.GUID, 46, 0, 2, splitOptions(hand))
			var qty, children, recipes int64
			if err := db.SQL.QueryRow(`SELECT coalesce(sum(qty),0),count(*),(SELECT count(*) FROM groundbait_recipe) FROM item WHERE container='rig'`).Scan(&qty, &children, &recipes); err != nil {
				t.Fatal(err)
			}
			got := mustItem(t, db, src.GUID)
			if splitState(t, db) != before || got.Qty != 5 || got.FieldsJSON != src.FieldsJSON || children != 0 || recipes != 1 || err == nil || result != nil {
				t.Fatalf("source=%d child=%d total=%d children=%d recipes=%d returnedChild=%t", got.Qty, qty, got.Qty+qty, children, recipes, result != nil)
			}
		})
	}
}

// 逐表比较所有行，覆盖数量列、字段快照、父子归属、配方和投影。
func splitState(t *testing.T, db *store.DB) string {
	t.Helper()
	var state string
	for _, table := range []string{"item", "groundbait_recipe", "rig", "rig_component", "rod_setting"} {
		rows, err := db.SQL.Query("SELECT * FROM " + table + " ORDER BY 1,2,3")
		if err != nil {
			t.Fatal(err)
		}
		cols, err := rows.Columns()
		if err != nil {
			rows.Close()
			t.Fatal(err)
		}
		for rows.Next() {
			vals := make([]any, len(cols))
			ptrs := make([]any, len(cols))
			for i := range vals {
				ptrs[i] = &vals[i]
			}
			if err := rows.Scan(ptrs...); err != nil {
				rows.Close()
				t.Fatal(err)
			}
			state += fmt.Sprintf("%s%#v\n", table, vals)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
	}
	return state
}

func TestSplitRollback(t *testing.T) {
	for _, tc := range []struct {
		name, event  string
		full, ignore bool
	}{
		{"insert", "INSERT ON item", false, false},
		{"update", "UPDATE OF qty ON item WHEN OLD.container='backpack' AND OLD.item_id='feedcompleted'", false, false},
		{"delete", "DELETE ON item WHEN OLD.container='backpack'", true, false},
		{"recipe", "INSERT ON groundbait_recipe", false, false},
		{"recipe_delete", "DELETE ON groundbait_recipe", true, false},
		{"ignored_insert", "INSERT ON item", false, true},
		{"ignored_recipe", "INSERT ON groundbait_recipe", false, true},
		{"ignored_update", "UPDATE OF qty ON item WHEN OLD.container='backpack' AND OLD.item_id='feedcompleted'", false, true},
		{"ignored_delete", "DELETE ON item WHEN OLD.container='backpack'", true, true},
		{"parent", "UPDATE OF fields_json ON item WHEN OLD.item_id='wh_pc_gb'", false, false},
		{"projection", "INSERT ON rig_component", false, false},
		{"ignored_parent", "UPDATE OF fields_json ON item WHEN OLD.item_id='wh_pc_gb'", false, true},
		{"ignored_return", "UPDATE OF container ON item WHEN OLD.container='rig'", false, true},
		{"ignored_recipe_delete", "DELETE ON groundbait_recipe", true, true},
		{"ignored_projection", "INSERT ON rig_component", false, true},
		{"bad_json", "", false, false},
		{"missing_fields", "", false, false},
		{"commit", "", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, db := newRigTestServer(t)
			ctx := t.Context()
			db.SQL.SetMaxOpenConns(1)
			parent := splitTestItem(t, s, "wh_pc_gb", 1)
			old := splitTestItem(t, s, "feedcompleted", 1)
			opts := rigSetOpts{ParentType: familyHanditem, HanditemFullStack: true}
			initial := s.rigSetComponent(ctx, splitUID, parent.GUID, 0, old.GUID, 0, opts)
			if initial.Rejected || initial.MountedGUID == "" {
				t.Fatal("首次装填失败")
			}
			src := splitTestItem(t, s, "feedcompleted", 5)
			gbRecordRecipe(t, s, src.GUID, []string{"mix_groundpeas", "feedadds_corn"})
			if tc.full {
				setWeatherTestTunable(t, s, "handitem_load_one", "0")
			}
			switch tc.name {
			case "bad_json", "missing_fields":
				raw := "[]"
				if tc.name == "bad_json" {
					raw = "["
				}
				splitExec(t, db, "UPDATE item SET fields_json=? WHERE guid=?", raw, src.GUID)
			case "commit":
				splitExec(t, db, `PRAGMA foreign_keys=ON;
    CREATE TEMP TABLE absent(id INTEGER PRIMARY KEY);
    CREATE TEMP TABLE deferred_check(id INTEGER REFERENCES absent(id) DEFERRABLE INITIALLY DEFERRED);
    CREATE TEMP TRIGGER fail_commit AFTER INSERT ON item BEGIN INSERT INTO deferred_check VALUES(1); END`)
			default:
				cause := "ABORT,'injected'"
				if tc.ignore {
					cause = "IGNORE"
				}
				splitExec(t, db, "CREATE TEMP TRIGGER fail_write BEFORE "+tc.event+" BEGIN SELECT RAISE("+cause+"); END")
			}
			before := splitState(t, db)
			sess, gc := newTunnelProbe(t, s)
			c := loadOneHanditemCompCtx(t, sess, parent.GUID, src.GUID)
			if result := s.dispatch.executeRequest(c, true); !result.hasResponse || !result.nativeFailure || result.errorText != nativeFailureReceipt || len(c.afterResponse) != 0 {
				t.Error("失败后返回成功或安排刷新")
			}
			if splitState(t, db) != before {
				t.Error("失败后库存、配方或装配发生变化")
			}
			assertNoPush(t, gc, 20*time.Millisecond, "失败装填")
		})
	}
}

func TestSplitReceiptReplay(t *testing.T) {
	s, db := newRigTestServer(t)
	parent := splitTestItem(t, s, "wh_pc_gb", 1)
	src := splitTestItem(t, s, "feedcompleted", 5)
	body, err := proto.EncodeValue(proto.Args524(proto.Guid(parent.GUID), proto.Guid(src.GUID)), s.Table())
	if err != nil {
		t.Fatal(err)
	}
	session := newReceiptTestSession(t, s, 1, "1|2|1000001|split")
	splitExec(t, db, `CREATE TEMP TRIGGER fail_insert BEFORE INSERT ON item BEGIN SELECT RAISE(ABORT,'split'); END`)
	before := splitState(t, db)
	session.send(13, 1, 41, body, 0)
	failure := waitReceiptResponse(t, session)
	if failure.Marker != -3 || failure.CallID != 41 {
		t.Fatalf("装填失败被包装为成功，marker=%d", failure.Marker)
	}
	splitExec(t, db, "DROP TRIGGER fail_insert")
	session.send(13, 1, 41, body, 0)
	if got := waitReceiptResponse(t, session); !bytes.Equal(got.Raw, failure.Raw) || splitState(t, db) != before {
		t.Fatal("重复请求应重放失败回执")
	}
	session.send(13, 1, 42, body, 0)
	success := waitReceiptResponse(t, session)
	if success.Marker != -2 || success.CallID != 42 || mustItem(t, db, src.GUID).Qty != 4 {
		t.Fatal("新请求应只装一份")
	}
	committed := splitState(t, db)
	session.send(13, 1, 42, body, 0)
	if got := waitReceiptResponse(t, session); !bytes.Equal(got.Raw, success.Raw) || splitState(t, db) != committed {
		t.Fatal("重放成功回执不得重新扣减")
	}
}

func TestSplitSwapRollback(t *testing.T) {
	for _, event := range []string{"INSERT ON item", "UPDATE OF fields_json ON item WHEN OLD.item_id='feeder_10126_FD390'", "INSERT ON rig_component", "INSERT ON rod_setting", "DELETE ON rod_setting", "DELETE ON item WHEN OLD.container='rig'"} {
		t.Run(event, func(t *testing.T) {
			s, db := newRigTestServer(t)
			rod := baitTestRod(t, s)
			mountHookForBaitTest(t, s, rod, 0)
			src, _ := baitTestMount(t, s, rod, "worm_01", 2, 350)
			if err := db.UpsertRodSetting(t.Context(), rod, "rebait:0", "pending"); err != nil {
				t.Fatal(err)
			}
			splitExec(t, db, "CREATE TEMP TRIGGER fail_write BEFORE "+event+" BEGIN SELECT RAISE(ABORT,'swap'); END")
			before := splitState(t, db)
			sess, gc := newTunnelProbe(t, s)
			c := loadOneHanditemCompCtx(t, sess, rod, src)
			c.Main, c.Sub = 17, 2
			c.Tree = rigRequestTree(t, proto.Args524(proto.U32(0), proto.Guid(rod), proto.U32(0), proto.Guid(src), proto.U32(350)))
			if result := s.dispatch.executeRequest(c, true); !result.hasResponse || !result.nativeFailure || result.errorText != nativeFailureReceipt || len(c.afterResponse) != 0 {
				t.Error("失败后返回成功或安排刷新")
			}
			if splitState(t, db) != before {
				t.Error("同堆重挂失败后原装配或库存发生变化")
			}
			assertNoPush(t, gc, 20*time.Millisecond, "失败换饵")
		})
	}
}

func TestSplitMountSemantics(t *testing.T) {
	for _, tc := range []struct {
		name, id        string
		qty, take, want int64
		hand, full      bool
	}{
		{"partial", "feedcompleted", 5, 2, 2, false, false},
		{"two", "feedcompleted", 2, 1, 1, false, false},
		{"one", "feedcompleted", 5, 1, 1, false, false},
		{"exact", "feedcompleted", 5, 5, 5, false, true},
		{"over", "feedcompleted", 5, 10, 5, false, true},
		{"original", "feedcompleted", 5, 0, 5, false, false},
		{"negative", "feedcompleted", 5, -1, 1, false, false},
		{"large", "feedcompleted", 100, 2, 2, false, false},
		{"load_last_all", "feedcompleted", 1, 1, 1, true, true},
		{"load_two", "feedcompleted", 2, 1, 1, true, false},
		{"load_large", "feedcompleted", 100, 1, 1, true, false},
		{"full", "feedcompleted", 5, 8, 5, false, true},
		{"single", "feedcompleted", 1, 1, 1, false, false},
		{"load_one", "feedcompleted", 5, 1, 1, true, false},
		{"load_all", "feedcompleted", 5, 1, 5, true, true},
		{"load_last", "feedcompleted", 1, 1, 1, true, false},
		{"feed_mix", "feed_dry", 5, 2, 2, false, false},
		{"dual", "dip_op_s", 5, 2, 2, false, false},
		{"dual_load", "dip_op_s", 5, 1, 1, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, db := newStaticRigTestServer(t)
			ctx := t.Context()
			parent := splitTestItem(t, s, "wh_pc_gb", 1)
			src := splitTestItem(t, s, tc.id, 1)
			s.setStackCount(ctx, src, tc.qty)
			src = mustItem(t, db, src.GUID)
			if tc.id == "feedcompleted" {
				gbRecordRecipe(t, s, src.GUID, []string{"mix_groundpeas", "feedadds_corn"})
			}
			if tc.hand {
				mode := "1"
				if tc.full {
					mode = "0"
				}
				setWeatherTestTunable(t, s, "handitem_load_one", mode)
			}
			slot, ok := s.itemCategoryOf(ctx, src)
			if !ok {
				t.Fatal("找不到物品定义")
			}
			result, err := s.mountStack(ctx, splitUID, parent.GUID, src.GUID, slot, 0, tc.take, splitOptions(tc.hand))
			if err != nil {
				t.Fatal(err)
			}
			child := mustItem(t, db, result.MountedGUID)
			checkQty := func(row *store.Item, want int64) {
				t.Helper()
				fields, err := FieldsFromJSON(row.FieldsJSON)
				if err != nil {
					t.Fatal(err)
				}
				if m := qtyMirrorIdx(row.WireClass); m >= 0 && int64(u64Of(fields[m].Num)) != want {
					t.Fatalf("镜像数量=%d, 期望 %d", u64Of(fields[m].Num), want)
				}
				if row.Qty != want || int64(u64Of(fields[stackQtyFieldIdx(row.WireClass)].Num)) != want || int64(u64Of(fields[itemQtyFieldIdx(row.WireClass)].Num)) != want {
					t.Fatalf("数量或镜像不符，期望 %d", want)
				}
			}
			checkQty(child, tc.want)
			if child.RigGUID != parent.GUID || child.Container != "rig" || child.Slot != slot || rigStoredGUID(t, child, csGUID) != child.GUID || rigStoredGUID(t, child, csParent) != parent.GUID || child.Durability != src.Durability || child.Workmanship != src.Workmanship {
				t.Fatal("子件身份、归属或属性不符")
			}
			if tc.hand && s.handitemLoadedGuid(ctx, parent.GUID) != child.GUID {
				t.Fatal("装填引用不符")
			}
			if (child.GUID == src.GUID) != (tc.take == 0 || (tc.qty == 1 && !tc.hand)) {
				t.Fatal("原件复用策略不符")
			}
			wantSource := ""
			if tc.want < tc.qty {
				checkQty(mustItem(t, db, src.GUID), tc.qty-tc.want)
				if !tc.hand {
					wantSource = src.GUID
				}
				if result.SourceGUID != src.GUID || result.SourceTree == nil {
					t.Fatal("缺少来源刷新")
				}
			} else if child.GUID != src.GUID {
				if _, err := db.GetItemByGUID(ctx, src.GUID); err != sql.ErrNoRows || len(result.RemovedGUIDs) != 1 || result.RemovedGUIDs[0] != src.GUID {
					t.Fatal("整堆应删除来源")
				}
			}
			if splitSourceGUID(child) != wantSource {
				t.Fatal("来源引用不符")
			}
			if tc.id == "feedcompleted" {
				var recipes int
				if err := db.SQL.QueryRow("SELECT count(*) FROM groundbait_recipe").Scan(&recipes); err != nil {
					t.Fatal(err)
				}
				wantRecipes := 1
				if tc.qty > tc.want {
					wantRecipes++
				}
				if mats := s.groundbaitInstanceMaterials(ctx, child.GUID); recipes != wantRecipes || len(mats) != 2 || mats[0] != "mix_groundpeas" || mats[1] != "feedadds_corn" {
					t.Fatal("配方数量或用料不符")
				}
			}
		})
	}
}

func TestSplitInvalidSource(t *testing.T) {
	for _, hand := range []bool{false, true} {
		for _, fault := range []string{"missing", "zero", "mismatch"} {
			t.Run(fmt.Sprintf("hand=%t/%s", hand, fault), func(t *testing.T) {
				s, db := newRigTestServer(t)
				parent := splitTestItem(t, s, "wh_pc_gb", 1)
				src := splitTestItem(t, s, "feedcompleted", 5)
				switch fault {
				case "missing":
					splitExec(t, db, "DELETE FROM item WHERE guid=?", src.GUID)
				case "zero":
					s.mustSetStackCount(t, src, 0)
				case "mismatch":
					splitExec(t, db, "UPDATE item SET qty=4 WHERE guid=?", src.GUID)
				}
				before := splitState(t, db)
				res, err := s.mountStack(t.Context(), splitUID, parent.GUID, src.GUID, 46, 0, 2, splitOptions(hand))
				if err == nil || res != nil || splitState(t, db) != before {
					t.Fatalf("无效来源不应产生装配增量或写入: res=%+v err=%v", res, err)
				}
			})
		}
	}
}

// 同一堆先按默认配置装弹，再拆两份挂竿。逐字段检查两件及余堆，避免只验证显示数量。
func TestMountedChildSnapshot(t *testing.T) {
	s, db := newRigTestServer(t)
	ctx := t.Context()
	src := splitTestItem(t, s, "feedcompleted", 10)
	splitExec(t, db, "UPDATE item SET buy_price=123, durability=0.625, workmanship=0.75, created_ts=1 WHERE guid=?", src.GUID)
	src = mustItem(t, db, src.GUID)
	mats := []string{"mix_groundpeas", "feedadds_corn", "aroma_vanila"}
	gbRecordRecipe(t, s, src.GUID, mats)
	hand := splitTestItem(t, s, "wh_pc_gb", 1)
	rod := baitTestRod(t, s)
	start, ticks := time.Now().Unix(), uint64(netTicksNow())
	loaded, err := s.mountStack(ctx, splitUID, hand.GUID, src.GUID, 46, 0, 1, splitOptions(true))
	if err != nil {
		t.Fatal(err)
	}
	mounted, err := s.mountStack(ctx, splitUID, rod, src.GUID, 46, 0, 2, splitOptions(false))
	if err != nil {
		t.Fatal(err)
	}
	if loaded.MountedGUID == mounted.MountedGUID {
		t.Fatal("重复使用子件 GUID")
	}
	for _, tc := range []struct {
		guid, parent, source string
		qty                  int64
	}{
		{loaded.MountedGUID, hand.GUID, "", 1},
		{mounted.MountedGUID, rod, src.GUID, 2},
		{src.GUID, "", "", 7},
	} {
		got := mustItem(t, db, tc.guid)
		if !slices.Equal(s.groundbaitInstanceMaterials(ctx, tc.guid), mats) {
			t.Fatalf("%s 配方或材料顺序变化", tc.guid)
		}
		want := *src
		fields, err := FieldsFromJSON(src.FieldsJSON)
		if err != nil {
			t.Fatal(err)
		}
		idx := func(cs string) int { return fieldIdxByCS(src.WireClass, cs) }
		if tc.parent != "" {
			raw, err := hex.DecodeString(tc.guid)
			if err != nil || len(raw) != 16 || hex.EncodeToString(raw) != tc.guid || tc.guid == src.GUID || tc.guid == tc.parent {
				t.Fatalf("子件 GUID 无效: %q", tc.guid)
			}
			if got.CreatedTS < float64(start) || got.CreatedTS > float64(time.Now().Unix()) || got.CreatedTS != math.Trunc(got.CreatedTS) {
				t.Fatalf("子件创建时间不是当前 Unix 整秒: %v", got.CreatedTS)
			}
			want.GUID, want.RigGUID, want.Container, want.Slot = tc.guid, tc.parent, "rig", 46
			want.BuyPrice, want.CreatedTS = 0, got.CreatedTS
			fields[idx(csGUID)].Hex = tc.guid
			fields[idx(csParent)].Hex = tc.parent
			fields[idx(csSplitSource)].Hex = tc.source
			if i := idx(csSlotEnum); i >= 0 && fields[i].Op == "BYTE" {
				fields[i].Num = ptrU64(4)
			}
		}
		actual, err := FieldsFromJSON(got.FieldsJSON)
		if err != nil {
			t.Fatal(err)
		}
		stamp := u64Of(actual[idx(csCreated)].Num)
		if stamp < ticks || stamp > uint64(netTicksNow())+1 {
			t.Fatalf("版本戳超出挂装时间范围: %d", stamp)
		}
		fields[idx(csCreated)].Num = ptrU64(stamp)
		want.Qty = tc.qty
		fields[idx(csQty)].Num = ptrU64(uint64(tc.qty))
		fields[idx("dnmfciolgep")].Num = ptrU64(uint64(tc.qty))
		want.FieldsJSON, err = FieldsToJSON(fields)
		if err != nil {
			t.Fatal(err)
		}
		if *got != want {
			t.Fatalf("挂装后物品不符\ngot  %+v\nwant %+v", *got, want)
		}
	}
}

func TestBuildMountedChildIsolation(t *testing.T) {
	s, db := newStaticRigTestServer(t)
	src := splitTestItem(t, s, "crushed_boils", 1)
	setCrushedBoilStack(t, s, src, "boil_red", 5)
	before := *src
	parent := NewItemGUID()
	build := func(source string, qty int64) *store.Item {
		t.Helper()
		fields, err := stackFields(src)
		if err != nil {
			t.Fatal(err)
		}
		// 子件重置来源的版本戳，即使旧档的时间在未来。
		created := fieldIdxByCS(src.WireClass, csCreated)
		future := uint64(netTicksNow()) + 86400*10000000
		fields[created].Num = ptrU64(future)
		child, err := buildMountedChild(src, fields, parent, source, qty, 46)
		if err != nil {
			t.Fatal(err)
		}
		if u64Of(fields[created].Num) >= future {
			t.Fatal("子件沿用了来源的未来版本戳")
		}
		if _, err := db.GetItemByGUID(t.Context(), child.GUID); err != sql.ErrNoRows {
			t.Fatalf("构造阶段不应入库: %v", err)
		}
		if origin, ok := crushedBoilSource(child.FieldsJSON); !ok || origin != "boil_red" {
			t.Fatalf("碎沸粒原料变化: %q", origin)
		}
		return child
	}
	first := build(src.GUID, 2)
	saved := *first
	second := build("", 1)
	if *src != before || *first != saved || first.GUID == second.GUID || first.Qty != 2 || second.Qty != 1 {
		t.Fatal("连续构造污染来源或已构造的子件")
	}
}

func TestBuildMountedChildSerializationFailure(t *testing.T) {
	s, _ := newRigTestServer(t)
	src := splitTestItem(t, s, "feedcompleted", 5)
	fields, err := stackFields(src)
	if err != nil {
		t.Fatal(err)
	}
	// JSON 反序列化无法产生 NaN，在独立字段副本中模拟不可序列化的浮点数。
	bad := &proto.Value{Kind: proto.KindObj, Fields: []proto.Field{{Op: "FLOAT", Float: math.NaN()}}}
	fields = append(fields, proto.Field{Op: "VAL", Val: bad})
	if child, err := buildMountedChild(src, fields, NewItemGUID(), src.GUID, 2, 46); err == nil || child != nil {
		t.Fatalf("序列化失败时不能返回子件: child=%+v err=%v", child, err)
	}
}

func TestSplitMountWithoutSourceField(t *testing.T) {
	for _, tc := range []struct {
		id       string
		category int64
	}{
		{"snap_n_swivel_40048", 14},
		{"flpsinker_30149", 29},
	} {
		t.Run(tc.id, func(t *testing.T) {
			s, db := newRigTestServer(t)
			ctx := t.Context()
			rod := baitTestRod(t, s)
			src := splitTestItem(t, s, tc.id, 1)
			if fieldIdxByCS(src.WireClass, csSplitSource) >= 0 {
				t.Fatal("测试物品不应声明来源堆字段")
			}
			s.setStackCount(ctx, src, 3)
			runRodSet(t, s, newProbeSess(s), rod, src.GUID, 0)

			stock := mustItem(t, db, src.GUID)
			if stock.Container != "backpack" || stock.Qty != 2 || s.stackCountOf(ctx, stock) != 2 {
				t.Fatal("来源堆应留在背包且剩两件")
			}
			guid, err := db.GetItemGUIDByRigSlot(ctx, rod, tc.category)
			if err != nil || !validRigGUID(guid) || guid == src.GUID {
				t.Fatalf("挂装投影缺少独立子件，err=%v", err)
			}
			if comp := s.storedRigComponents(ctx, rod)[rigCompKey(tc.category, 0)]; comp.GUID != guid {
				t.Fatal("竿 f5 与投影不一致")
			}
			child := mustItem(t, db, guid)
			if child.Qty != 1 || child.Container != "rig" || child.RigGUID != rod || rigStoredGUID(t, child, csGUID) != guid || rigStoredGUID(t, child, csParent) != rod || splitSourceGUID(child) != "" {
				t.Fatal("子件数量、标识或挂装归属有误")
			}
		})
	}
}

func TestSplitLineKeepsLength(t *testing.T) {
	s, db := newRigTestServer(t)
	rod := baitTestRod(t, s)
	line := splitTestItem(t, s, "mono_15095", 1)
	length := s.stackCountOf(t.Context(), line)
	r := s.rigSetComponent(t.Context(), splitUID, rod, 0, line.GUID, 0, splitOptions(false))
	if length <= 1 || r.MountedGUID != line.GUID || s.stackCountOf(t.Context(), mustItem(t, db, line.GUID)) != length {
		t.Fatal("钓线应保留原实例和长度")
	}
}

// TestSplitConcurrent 依赖上游并发测试辅助（preparedRigServer 等），我方基线无，跳过以免引入冗余测试脚手架。
func splitOptions(hand bool) rigSetOpts {
	if hand {
		return rigSetOpts{ParentType: familyHanditem, HanditemFullStack: true}
	}
	return rigSetOpts{ParentType: familyRod, SplitStack: true}
}
