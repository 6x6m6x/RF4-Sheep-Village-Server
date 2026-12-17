package gameserver

import (
	"math"
	"testing"

	"rf4server/internal/proto"
	"rf4server/internal/store"
)

func checkGrantStack(t *testing.T, db *store.DB, row *store.Item, want int64) {
	t.Helper()
	got, err := db.GetItemByGUID(t.Context(), row.GUID)
	if err != nil || got == nil || *got != *row || got.Qty != want {
		t.Fatalf("发放结果与库存不符，返回 %d，期望 %d，err=%v", row.Qty, want, err)
	}
	fields, err := FieldsFromJSON(got.FieldsJSON)
	if err != nil {
		t.Fatal(err)
	}
	for _, idx := range []int{stackQtyFieldIdx(got.WireClass), itemQtyFieldIdx(got.WireClass), qtyMirrorIdx(got.WireClass)} {
		if idx >= 0 && (idx >= len(fields) || u64Of(fields[idx].Num) != uint64(want)) {
			t.Fatalf("%s 数量槽 f%d 未同步到 %d", got.ItemID, idx, want)
		}
	}
}

func TestGrantItemUnitsReadOnly(t *testing.T) {
	s, db := newRigTestServer(t)
	const uid = 1000001
	for _, tc := range []struct {
		id    string
		first int64
	}{{"dip_op_c", 100}, {"fish_pieces", 30}, {"feedcompleted", 1}} {
		t.Run(tc.id, func(t *testing.T) {
			grant := func() ([]*store.Item, error) {
				return s.grantItemUnits(t.Context(), uid, tc.id, "backpack", 1)
			}
			first, err := grant()
			if err != nil || len(first) != 1 {
				t.Fatalf("首次发放: %v", err)
			}
			checkGrantStack(t, db, first[0], tc.first)
			second, err := grant()
			if err != nil || len(second) != 1 || second[0].GUID != first[0].GUID {
				t.Fatalf("追加发放: %v", err)
			}
			checkGrantStack(t, db, second[0], tc.first+1)
			before := splitState(t, db)
			enableReadOnlyDB(t, db)
			rows, grantErr := grant()
			disableReadOnlyDB(t, db)
			if splitState(t, db) != before {
				t.Fatal("拒写后库存发生变化")
			}
			checkGrantStack(t, db, second[0], tc.first+1)
			t.Logf("首次=%d 追加=%d 拒写后库存=%d 返回行数=%d err=%v", first[0].Qty, second[0].Qty, tc.first+1, len(rows), grantErr)
			if len(rows) > 0 {
				t.Errorf("拒写后仍返回待推送数量 %d", rows[0].Qty)
			}
			if grantErr == nil {
				t.Error("拒写后未返回错误")
			}
		})
	}
}

func TestAddToStackConcurrent(t *testing.T) {
	s, db := preparedRigServer(openTestDBFromTemplate(t, testDBRigItems), "rig")
	other, err := store.Open(db.Path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { other.Close() })
	peer, _ := preparedRigServer(other, "rig")
	servers := []*Server{s, peer}
	const uid, n = 1000001, 16
	for _, id := range []string{"feedcompleted", "fish_pieces"} {
		var initial int64
		if id == "fish_pieces" {
			if _, err := s.CreateItem(t.Context(), uid, id, "backpack", 1); err != nil {
				t.Fatal(err)
			}
			initial = 30
		}
		start := make(chan struct{})
		done := make(chan error, n)
		for i := range n {
			srv := servers[i%len(servers)]
			go func() {
				<-start
				_, _, err := srv.AddToStack(t.Context(), uid, id, "backpack", 1)
				done <- err
			}()
		}
		close(start)
		for range n {
			if err := <-done; err != nil {
				t.Error(err)
			}
		}
		var count, total int64
		if err := db.SQL.QueryRow("SELECT COUNT(*),SUM(qty) FROM item WHERE uid=? AND item_id=?", uid, id).Scan(&count, &total); err != nil {
			t.Fatal(err)
		}
		if count != 1 || total != initial+n {
			t.Errorf("%s 并发发放后 %d 堆共 %d 件，期望 1 堆 %d 件", id, count, total, initial+n)
		}
	}
}

func TestAddToStackRollback(t *testing.T) {
	for _, tc := range []struct {
		name, id, setup string
	}{
		{"update", "feedcompleted", `CREATE TEMP TRIGGER reject BEFORE UPDATE ON item BEGIN SELECT RAISE(ABORT,'reject update'); END`},
		{"ignored_update", "feedcompleted", `CREATE TEMP TRIGGER skip BEFORE UPDATE ON item BEGIN SELECT RAISE(IGNORE); END`},
		{"scan", "feedcompleted", `UPDATE item SET created_ts='bad timestamp' WHERE item_id='feedcompleted'`},
		{"source_query", "crushed_boils", `UPDATE item SET item_id='crushed_boils',fields_json='[' WHERE item_id='feedcompleted'`},
		{"json", "feedcompleted", `UPDATE item SET fields_json='[' WHERE item_id='feedcompleted'`},
		{"missing_qty", "feedcompleted", `UPDATE item SET fields_json='[]' WHERE item_id='feedcompleted'`},
		{"missing_mirror", "feedcompleted", `UPDATE item SET fields_json=json_remove(fields_json,'$[#-1]','$[#-1]') WHERE item_id='feedcompleted'`},
		{"invalid_op", "feedcompleted", `UPDATE item SET fields_json=json_set(fields_json,'$[10].f','str') WHERE item_id='feedcompleted'`},
		{"invalid_mirror", "feedcompleted", `UPDATE item SET fields_json=json_set(fields_json,'$[22].f','str') WHERE item_id='feedcompleted'`},
		{"missing_meta", "dip_op_c", `UPDATE item SET fields_json=json_remove(fields_json,'$[#-1]','$[#-1]') WHERE item_id='dip_op_c'`},
		{"commit", "feedcompleted", `PRAGMA foreign_keys=ON;
			CREATE TEMP TABLE absent(id INTEGER PRIMARY KEY);
			CREATE TEMP TABLE deferred_check(id INTEGER REFERENCES absent(id) DEFERRABLE INITIALLY DEFERRED);
			CREATE TEMP TRIGGER fail_commit AFTER UPDATE ON item BEGIN INSERT INTO deferred_check VALUES(1); END`},
		{"insert", "fish_pieces", `CREATE TEMP TRIGGER reject BEFORE INSERT ON item BEGIN SELECT RAISE(ABORT,'reject insert'); END`},
		{"ignored_insert", "fish_pieces", `CREATE TEMP TRIGGER skip BEFORE INSERT ON item BEGIN SELECT RAISE(IGNORE); END`},
		{"ignored_line_insert", "mono_15095", `CREATE TEMP TRIGGER skip BEFORE INSERT ON item BEGIN SELECT RAISE(IGNORE); END`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, db := newRigTestServer(t)
			row := splitTestItem(t, s, "feedcompleted", 3)
			gbRecordRecipe(t, s, row.GUID, []string{"mix_groundpeas"})
			splitTestItem(t, s, "dip_op_c", 1)
			splitExec(t, db, tc.setup)
			before := splitState(t, db)
			got, merged, err := s.AddToStack(t.Context(), splitUID, tc.id, "backpack", 1)
			if splitState(t, db) != before {
				t.Error("失败后库存、配方或装配发生变化")
			}
			if err == nil || merged || got != nil {
				t.Fatalf("发放失败应保留库存且不返回物品，err=%v merged=%t returned=%t", err, merged, got != nil)
			}
		})
	}
}

func TestAddToStackQuantityLimit(t *testing.T) {
	s, db := newRigTestServer(t)
	grant := func(units int64) (*store.Item, bool, error) {
		return s.AddToStack(t.Context(), splitUID, "dip_op_c", "backpack", units)
	}
	reject := func(units int64) {
		t.Helper()
		before := splitState(t, db)
		row, merged, err := grant(units)
		if err == nil || row != nil || merged || before != splitState(t, db) {
			t.Fatal("超出 U32 数量槽仍发放成功或修改了库存")
		}
	}
	reject(math.MaxUint32/100 + 1)
	first, merged, err := grant(2)
	if err != nil || merged {
		t.Fatalf("新建两份: %v", err)
	}
	checkGrantStack(t, db, first, 200)
	last, merged, err := grant(math.MaxUint32 - 200)
	if err != nil || !merged {
		t.Fatalf("按件追加到上限: %v", err)
	}
	checkGrantStack(t, db, last, math.MaxUint32)
	reject(1)
}

func TestAddToStackSelectsFirstMatchingStack(t *testing.T) {
	s, db := newRigTestServer(t)
	first := splitTestItem(t, s, "feedcompleted", 3)
	second := splitTestItem(t, s, "feedcompleted", 4)
	mounted := splitTestItem(t, s, "feedcompleted", 5)
	splitExec(t, db, `UPDATE item SET container='rig',rig_guid=? WHERE guid=?`, first.GUID, mounted.GUID)
	splitExec(t, db, `UPDATE item SET slot=2 WHERE guid=?`, first.GUID)
	splitExec(t, db, `UPDATE item SET slot=1,qty=99,durability=0.6,workmanship=0.7,buy_price=42 WHERE guid=?`, second.GUID)
	gbRecordRecipe(t, s, second.GUID, []string{"mix_groundpeas"})
	old := mustItem(t, db, second.GUID)
	other := mustItem(t, db, first.GUID)
	rig := mustItem(t, db, mounted.GUID)
	row, merged, err := s.AddToStack(t.Context(), splitUID, "feedcompleted", "backpack", 1)
	if err != nil || !merged || row == nil {
		t.Fatalf("并堆失败: %v", err)
	}
	checkGrantStack(t, db, row, 5)
	if mats := s.groundbaitInstanceMaterials(t.Context(), row.GUID); len(mats) != 1 || mats[0] != "mix_groundpeas" {
		t.Fatal("追加后窝料配方发生变化")
	}
	old.Qty, old.FieldsJSON = row.Qty, row.FieldsJSON
	if *old != *row || *mustItem(t, db, first.GUID) != *other || *mustItem(t, db, mounted.GUID) != *rig {
		t.Fatal("选堆错误或非数量属性发生变化")
	}
	for range 2 {
		line, merged, err := s.AddToStack(t.Context(), splitUID, "mono_15095", "backpack", 1)
		if err != nil || merged || line == nil || line.Qty != 1 || s.stackCountOf(t.Context(), line) <= 1 {
			t.Fatalf("钓线应按实例新建并保留长度: %v", err)
		}
	}
}

func TestGrantItemUnitsPushAfterCommit(t *testing.T) {
	for _, source := range []string{"admin", "loot"} {
		t.Run(source, func(t *testing.T) {
			s, db := newRigTestServer(t)
			sess, frames := progressNotificationSession(t, s, 1)
			row := splitTestItem(t, s, "feedcompleted", 1)
			// 物品和礼包播报均为同步推送。用同一隧道的下一条同步帧界定本次发放。
			readBatch := func() []*proto.Envelope {
				t.Helper()
				end := sess.Push(24, 27, buildChatEchoPush("", "end", uint64(sess.Userid), 1))
				var batch []*proto.Envelope
				for {
					env := nextPush(t, frames)
					if env.CallID == end {
						return batch
					}
					batch = append(batch, env)
				}
			}
			grant := func() string {
				if source == "admin" {
					s.execAdminCmd(&AdminCommand{Op: "grant_item", UID: sess.Userid, ItemID: row.ItemID, Qty: 1})
					return ""
				}
				box := lootBoxDef{ID: "test", Rewards: []lootBoxReward{{ItemID: row.ItemID, Qty: 1, Weight: 1}}, CarrierItem: "fish_pieces"}
				return s.grantLootBox(t.Context(), sess, box, nil, "随机")
			}
			before := splitState(t, db)
			splitExec(t, db, `CREATE TEMP TRIGGER reject BEFORE UPDATE ON item BEGIN SELECT RAISE(ABORT,'reject'); END`)
			got := grant()
			batch := readBatch()
			if got != "" || len(batch) != 0 || splitState(t, db) != before {
				t.Fatalf("拒写后不应推送、播报或发载体: item=%s frames=%d", got, len(batch))
			}
			splitExec(t, db, "DROP TRIGGER reject")
			got = grant()
			batch = readBatch()
			if source == "loot" {
				if got != row.ItemID || len(batch) != 3 || batch[1].Main != 4 || batch[1].Sub != 22 || batch[2].Main != 24 {
					t.Fatalf("礼包发放或播报失败: item=%s frames=%d", got, len(batch))
				}
			} else if len(batch) != 1 {
				t.Fatalf("管理指令推送数=%d", len(batch))
			}
			env := batch[0]
			if env.Main != 4 || env.Sub != 22 {
				t.Fatal("未收到目标堆 4/22")
			}
			body, _, err := proto.DecodeValue(env.Body, 0, s.Table())
			if err != nil || body.ArgCount() != 1 || !pushHasGUID(deepGUIDs(body), row.GUID) {
				t.Fatalf("4/22 缺少目标堆: %v", err)
			}
			if qty, ok := itemStackQtyValue(row.WireClass, body.ArgItem(0).Fields); !ok || qty != 2 {
				t.Fatalf("推送数量=%d", qty)
			}
			checkGrantStack(t, db, mustItem(t, db, row.GUID), 2)
		})
	}
}
