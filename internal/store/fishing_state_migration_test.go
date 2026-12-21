package store

import (
	"testing"
)

// 00135 升级须失败回滚、重复幂等，并保留旧在途快照的 PVA 标记与时间戳。
func TestFishingState135CastIDUpgradeAndRollback(t *testing.T) {
	db := openCatchHistoryDBAtVersion(t, 134)
	ctx := t.Context()
	mustExec(t, db, `INSERT INTO fishing_state(uid,rod_guid,gear_guid,cast_active,pva_ready,cast_ts_ns,updated_ts)
		VALUES(7,'rod-a','rod-a',1,1,123456789,42)`)
	mustExec(t, db, `CREATE TRIGGER fail_cast_id BEFORE INSERT ON schema_migrations
		WHEN NEW.name='migrations/00135_fishing_state_cast_id.sql'
		BEGIN SELECT RAISE(ABORT,'test migration failure'); END`)
	if err := db.Migrate(); err == nil {
		t.Fatal("迁移登记失败应回滚")
	}
	assertCount(t, db, `SELECT count(*) FROM pragma_table_info('fishing_state') WHERE name='cast_id'`, 0)
	assertCount(t, db, `SELECT count(*) FROM fishing_state WHERE uid=7 AND pva_ready=1 AND cast_ts_ns=123456789`, 1)
	mustExec(t, db, "DROP TRIGGER fail_cast_id")
	if err := db.Migrate(); err != nil {
		t.Fatal(err)
	}
	st, err := db.LoadFishingState(ctx, 7)
	if err != nil || st == nil || st.CastID != "" || !st.PVAReady || st.CastTS.UnixNano() != 123456789 {
		t.Fatalf("旧杆应保留原时间和 PVA 标记，实得 %+v err=%v", st, err)
	}
	st.CastID = "new-cast"
	if err := db.SaveFishingState(ctx, st); err != nil {
		t.Fatal(err)
	}
	// 列已在但登记缺失时只补登记，重复迁移不得覆盖已保存的 ID。
	mustExec(t, db, "DELETE FROM schema_migrations WHERE version=135")
	for range 2 {
		if err := db.Migrate(); err != nil {
			t.Fatal(err)
		}
	}
	assertCount(t, db, `SELECT count(*) FROM schema_migrations WHERE version=135 AND name='migrations/00135_fishing_state_cast_id.sql'`, 1)
	states, err := db.LoadFishingStates(ctx, 7)
	if err != nil || len(states) != 1 || states[0].CastID != "new-cast" {
		t.Fatalf("抛投 ID 未保留: %+v err=%v", states, err)
	}
}

// 00048 必须可从 47 版旧库升级、失败不留半列、重复执行幂等，并保留旧记录。
func TestFishingState48UpgradeAndRollback(t *testing.T) {
	db := openCatchHistoryDBAtVersion(t, 47)
	ctx := t.Context()
	if _, err := db.SQL.Exec(`INSERT INTO fishing_state(
			uid, gear_guid, rig_type, loc, spot, depth_cm, cast_active, cast_ts_ns,
			updated_ts, rod_guid
		) VALUES(7,'rod-a',5,'level_001_lake',22,37,1,123456789,42,'rod-a')`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.Exec(`CREATE TRIGGER fail_fishing_state_cast_m BEFORE INSERT ON schema_migrations
		WHEN NEW.name='migrations/00048_fishing_state_cast_m.sql'
		BEGIN SELECT RAISE(ABORT,'test migration failure'); END`); err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(); err == nil {
		t.Fatal("失败的迁移被报告为成功")
	}
	assertCount(t, db, `SELECT COUNT(*) FROM pragma_table_info('fishing_state') WHERE name='cast_m'`, 0)
	assertCount(t, db, `SELECT COUNT(*) FROM fishing_state WHERE uid=7`, 1)
	if _, err := db.SQL.Exec(`DROP TRIGGER fail_fishing_state_cast_m`); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := db.Migrate(); err != nil {
			t.Fatalf("迁移重试失败: %v", err)
		}
	}
	assertCount(t, db, `SELECT COUNT(*) FROM schema_migrations WHERE version=48 AND name='migrations/00048_fishing_state_cast_m.sql'`, 1)
	assertCount(t, db, `SELECT COUNT(*) FROM pragma_table_info('fishing_state') WHERE name='cast_m'`, 1)
	states, err := db.LoadFishingStates(ctx, 7)
	if err != nil {
		t.Fatal(err)
	}
	if len(states) != 1 {
		t.Fatalf("旧记录数量=%d，期望 1", len(states))
	}
	got := states[0]
	if got.RodGUID != "rod-a" || got.DepthCM != 37 || !got.CastActive || got.CastM != 0 {
		t.Fatalf("旧记录迁移结果不符: %+v", got)
	}
}

// 00074 必须可从 73 版旧库升级，默认值为 false；失败不留半列，重复执行幂等，
// 且新列能随同一根竿的快照写回。
func TestFishingState74PVAReadyUpgradeAndRollback(t *testing.T) {
	db := openCatchHistoryDBAtVersion(t, 73)
	ctx := t.Context()
	if _, err := db.SQL.Exec(`INSERT INTO fishing_state(
			uid, gear_guid, rig_type, loc, spot, depth_cm, cast_active, cast_ts_ns,
			updated_ts, rod_guid
		) VALUES(7,'rod-a',12,'level_001_lake',22,37,1,123456789,42,'rod-a')`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.Exec(`CREATE TRIGGER fail_fishing_state_pva_ready BEFORE INSERT ON schema_migrations
		WHEN NEW.name='migrations/00074_fishing_state_pva_ready.sql'
		BEGIN SELECT RAISE(ABORT,'test migration failure'); END`); err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(); err == nil {
		t.Fatal("失败的迁移被报告为成功")
	}
	assertCount(t, db, `SELECT COUNT(*) FROM pragma_table_info('fishing_state') WHERE name='pva_ready'`, 0)
	assertCount(t, db, `SELECT COUNT(*) FROM fishing_state WHERE uid=7`, 1)
	if _, err := db.SQL.Exec(`DROP TRIGGER fail_fishing_state_pva_ready`); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := db.Migrate(); err != nil {
			t.Fatal(err)
		}
	}
	assertCount(t, db, `SELECT COUNT(*) FROM schema_migrations WHERE version=74 AND name='migrations/00074_fishing_state_pva_ready.sql'`, 1)
	assertCount(t, db, `SELECT COUNT(*) FROM pragma_table_info('fishing_state') WHERE name='pva_ready'`, 1)
	states, err := db.LoadFishingStates(ctx, 7)
	if err != nil || len(states) != 1 {
		t.Fatalf("旧记录数量=%d，期望 1: %v", len(states), err)
	}
	if states[0].PVAReady {
		t.Fatal("旧库默认 pva_ready 应为 false")
	}
	if err := db.SaveFishingState(ctx, &FishingState{UID: 7, RodGUID: "rod-a", GearGUID: "rod-a", PVAReady: true}); err != nil {
		t.Fatal(err)
	}
	states, err = db.LoadFishingStates(ctx, 7)
	if err != nil || len(states) != 1 || !states[0].PVAReady {
		t.Fatalf("pva_ready 写回失败: %+v %v", states, err)
	}
}
