package store

import "testing"

// TestLureActiveOrdinalMigration 验证 00104：旧档把活动钩下标写在拟饵
// fields_json[1]（f1），迁移把它回填到 lure_state 从表，并把 f1 改写为
// 客户端真正消费的物理下沉系数 1.0f（位模式 0x3F800000）。
func TestLureActiveOrdinalMigration(t *testing.T) {
	db := openCatchHistoryDBAtVersion(t, 103)

	// 旧格式拟饵：f0 = VAL 钩数组占位，f1 = 活动钩下标 2。
	legacy := `[{"f":"val","v":{"code":"60","items":[]}},{"f":"u32","v":2}]`
	if _, err := db.SQL.Exec(`INSERT INTO item(guid,uid,item_id,wire_class,fields_json)
		VALUES('lure-legacy',9001,'plug_s_2360','ioombppcnlh',?);`, legacy); err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(); err != nil {
		t.Fatal(err)
	}

	// 活动钩下标回填到从表。
	var ordinal int
	if err := db.SQL.QueryRow(`SELECT active_ordinal FROM lure_state WHERE guid='lure-legacy'`).Scan(&ordinal); err != nil {
		t.Fatal(err)
	}
	if ordinal != 2 {
		t.Fatalf("旧 f1=2 应回填到 lure_state，实得 %d", ordinal)
	}

	// f1 归还物理语义：1.0f 的 u32 位模式。
	var f1 int64
	if err := db.SQL.QueryRow(`SELECT json_extract(fields_json,'$[1].v') FROM item WHERE guid='lure-legacy'`).Scan(&f1); err != nil {
		t.Fatal(err)
	}
	if f1 != 1065353216 {
		t.Fatalf("f1 应为 0x3F800000(1065353216)，实得 %d", f1)
	}

	// item 删除 trigger 清理从表，不留孤儿行。
	if _, err := db.SQL.Exec(`DELETE FROM item WHERE guid='lure-legacy'`); err != nil {
		t.Fatal(err)
	}
	assertCount(t, db, `SELECT COUNT(*) FROM lure_state WHERE guid='lure-legacy'`, 0)

	// 重复迁移幂等：schema_migrations 已登记，不重放。
	if err := db.Migrate(); err != nil {
		t.Fatal(err)
	}
}

// TestLureActiveOrdinalMigrationRejectsBitPatternAsOrdinal 验证被历史代码
// 污染成浮点位模式的 f1（1.0f / 579.5f）不会被当成钩下标回填。这类值远大于
// 合理下标范围，一律归 0；f1 本身仍归位为物理值 1.0f。
func TestLureActiveOrdinalMigrationRejectsBitPatternAsOrdinal(t *testing.T) {
	db := openCatchHistoryDBAtVersion(t, 103)
	for i, f1Bits := range []int64{1065353216, 1142496256} { // 1.0f, 579.5f
		guid := "lure-bits-" + string(rune('a'+i))
		legacy := `[{"f":"val","v":{"code":"60","items":[]}},{"f":"u32","v":` +
			itoa(f1Bits) + `}]`
		if _, err := db.SQL.Exec(`INSERT INTO item(guid,uid,item_id,wire_class,fields_json)
			VALUES(?,?,?,'ioombppcnlh',?);`, guid, int64(9002+i), "plug_s_2360", legacy); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Migrate(); err != nil {
		t.Fatal(err)
	}
	for i := range 2 {
		guid := "lure-bits-" + string(rune('a'+i))
		var ordinal int
		if err := db.SQL.QueryRow(`SELECT active_ordinal FROM lure_state WHERE guid=?`, guid).Scan(&ordinal); err != nil {
			t.Fatal(err)
		}
		if ordinal != 0 {
			t.Fatalf("位模式 f1 不应回填为下标，实得 %d", ordinal)
		}
		var f1 int64
		if err := db.SQL.QueryRow(`SELECT json_extract(fields_json,'$[1].v') FROM item WHERE guid=?`, guid).Scan(&f1); err != nil {
			t.Fatal(err)
		}
		if f1 != 1065353216 {
			t.Fatalf("f1 应归位为 1.0f 位模式，实得 %d", f1)
		}
	}
}

func itoa(v int64) string {
	if v == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for v > 0 {
		i--
		buf[i] = byte('0' + v%10)
		v /= 10
	}
	return string(buf[i:])
}
