package store

import (
	"context"
	"strings"
	"testing"
)

// 在真正的 INSERT 前占用同一唯一键，覆盖随机 GUID 和入护预检查后的冲突。
func forceCatchLogConflict(t *testing.T, db *DB) {
	t.Helper()
	if _, err := db.SQL.Exec(`CREATE TRIGGER occupy_catch_key BEFORE INSERT ON catch_log
		WHEN NEW.fish_key='perch' BEGIN
		INSERT INTO catch_log(ts,uid,source,catch_guid,fish_key)
		VALUES(0,NEW.uid,NEW.source,NEW.catch_guid,'first');
		END`); err != nil {
		t.Fatal(err)
	}
}

func TestCatchLogPlainInsert(t *testing.T) {
	db := openIntegrityTestDB(t)
	insert := func() error {
		return db.CatchLogInsertTackle(context.Background(), 42, "湖", 7, "perch", "鲈", 321, .25,
			"keep", "worm", 2, 13, 5, "lake", 11)
	}
	for range 2 {
		if err := insert(); err != nil {
			t.Fatal(err)
		}
	}
	assertCount(t, db, `SELECT COUNT(DISTINCT catch_guid) FROM catch_log
		WHERE uid=42 AND loc='湖' AND spot=7 AND fish_key='perch' AND name_zh='鲈'
		AND weight_g=321 AND length_m=0.25 AND source='keep' AND bait='worm' AND grade=2
		AND xp=13 AND silver=5 AND loc_level='lake' AND tackle_cat=11 AND hook=''
		AND length(catch_guid)=32 AND catch_guid NOT GLOB '*[^0-9a-f]*'`, 2)
	forceCatchLogConflict(t, db)
	if err := insert(); err == nil || !strings.Contains(err.Error(), "UNIQUE constraint failed") {
		t.Fatalf("普通新增应返回唯一键冲突，得到 %v", err)
	}
	assertCount(t, db, `SELECT COUNT(*) FROM catch_log`, 2)
}

func TestCatchLogRestoreInsert(t *testing.T) {
	db := openIntegrityTestDB(t)
	ctx := context.Background()
	if _, err := db.EnsureProfile(ctx, 42); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.Exec(`INSERT INTO loc_alias(alias,loc) VALUES('test_lake','湖');
		INSERT INTO map_fish_roster(loc,fish_key) VALUES('test_lake','perch')`); err != nil {
		t.Fatal(err)
	}
	r := CatchRecord{FishKey: "perch", NameZh: "鲈", WeightG: 321, LengthM: .25, Grade: 2,
		Source: "keep", GUID: "ignored", Bait: "worm", XP: 13, Silver: 5, Spot: 7}
	restore := func() error {
		return db.RestoreFishRecords(ctx, "test", 42, "test_lake", []CatchRecord{r}, "backup")
	}
	var oldGUID string
	for range 2 {
		if err := restore(); err != nil {
			t.Fatal(err)
		}
		assertCount(t, db, `SELECT COUNT(*) FROM catch_log`, 1)
		var guid string
		err := db.SQL.QueryRow(`SELECT catch_guid FROM catch_log WHERE uid=42 AND loc='湖'
			AND loc_level='test_lake' AND fish_key='perch' AND name_zh='鲈' AND grade=2
			AND weight_g=321 AND length_m=0.25 AND source='admin_record_restore'
			AND spot=0 AND bait='' AND xp=0 AND silver=0 AND tackle_cat=0 AND hook=''
			AND length(catch_guid)=32 AND catch_guid NOT GLOB '*[^0-9a-f]*'
			AND ts=(SELECT ts FROM audit_log WHERE action='fish_records_restore' ORDER BY rowid DESC LIMIT 1)`).Scan(&guid)
		if err != nil || guid == oldGUID {
			t.Fatalf("恢复记录未按原值重建 guid=%q err=%v", guid, err)
		}
		oldGUID = guid
	}
	forceCatchLogConflict(t, db)
	if err := restore(); err == nil || !strings.Contains(err.Error(), "UNIQUE constraint failed") {
		t.Fatalf("恢复应返回唯一键冲突，得到 %v", err)
	}
	var guid string
	if err := db.SQL.QueryRow(`SELECT catch_guid FROM catch_log`).Scan(&guid); err != nil || guid != oldGUID {
		t.Fatalf("恢复失败应回滚删除 guid=%q err=%v", guid, err)
	}
}

func TestCatchLogKeepFallback(t *testing.T) {
	db := openIntegrityTestDB(t)
	e := &KeepnetEntry{UID: 42, EchoGUID: "11111111111111111111111111111111", TS: 123.5,
		KeepLoc: "湖", KeepLevel: "lake", KeepSpot: 7, Species: "perch", NameZh: "鲈",
		WeightG: 321, LengthM: .25, KeepBait: "worm", Cat: 2, TackleCat: 11}
	keep := func() {
		t.Helper()
		if err := db.KeepFishingCatch(context.Background(), e, 13, 5); err != nil {
			t.Fatal(err)
		}
	}
	keep()
	keep()
	assertCount(t, db, `SELECT COUNT(*) FROM catch_log WHERE uid=42 AND ts=123.5 AND loc='湖'
		AND spot=7 AND fish_key='perch' AND name_zh='鲈' AND weight_g=321 AND length_m=0.25
		AND source='keep' AND bait='worm' AND grade=2 AND xp=13 AND silver=5 AND loc_level='lake'
		AND catch_guid='11111111111111111111111111111111' AND tackle_cat=11 AND hook=''`, 1)
	forceCatchLogConflict(t, db)
	e.EchoGUID = "22222222222222222222222222222222"
	keep()
	assertCount(t, db, `SELECT COUNT(*) FROM catch_log WHERE source='keep' AND fish_key='first'
		AND catch_guid='22222222222222222222222222222222'`, 1)
	assertCount(t, db, `SELECT COUNT(*) FROM catch_log`, 2)
}
