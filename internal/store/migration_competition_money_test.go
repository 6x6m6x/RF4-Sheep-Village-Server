package store

import (
	"context"
	"testing"
)

// 已有玩家库（跑到 00100）带旧数据，升级到含 00101/00102 的新版本：
// 新列补上且默认 0，旧数据一字不改，重复 Migrate 幂等（写入铁律）。
func TestMigrationCompetitionEquipmentAndConfirmedOnExistingDB(t *testing.T) {
	db := openCatchHistoryDBAtVersion(t, 100)
	ctx := context.Background()

	// 造旧数据：一条钓获 + 一个比赛成员。
	if _, err := db.SQL.Exec(`
		INSERT INTO catch_log(ts,loc,fish_key,name_zh,weight_g,source,uid)
		VALUES(1000,'level_001_lake','perch','鲈鱼',500,'keep',77)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.Exec(`
		INSERT INTO competition(id,name,state,owner,created_ts) VALUES('old-comp','老比赛',3,77,1000)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.Exec(`
		INSERT INTO competition_member(comp_id,uid,team,ready) VALUES('old-comp',77,1,1)`); err != nil {
		t.Fatal(err)
	}

	// 升级到最新。
	if err := db.Migrate(); err != nil {
		t.Fatalf("迁移旧库失败: %v", err)
	}

	// 新列存在且默认 0。
	for col, table := range map[string]string{
		"rod_type": "catch_log", "rod_power": "catch_log", "rig_type": "catch_log",
		"confirmed": "competition_member",
	} {
		var n int
		if err := db.SQL.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('`+table+`') WHERE name=?`, col).Scan(&n); err != nil || n != 1 {
			t.Fatalf("列 %s.%s 应存在, n=%d err=%v", table, col, n, err)
		}
	}
	var rodType, confirmed int
	if err := db.SQL.QueryRow(`SELECT rod_type FROM catch_log WHERE uid=77`).Scan(&rodType); err != nil || rodType != 0 {
		t.Fatalf("旧钓获 rod_type 应默认 0, 实得 %d err=%v", rodType, err)
	}
	if err := db.SQL.QueryRow(`SELECT confirmed FROM competition_member WHERE uid=77`).Scan(&confirmed); err != nil || confirmed != 0 {
		t.Fatalf("旧成员 confirmed 应默认 0, 实得 %d err=%v", confirmed, err)
	}
	// 旧数据完整。
	var fish string
	var weight int64
	if err := db.SQL.QueryRow(`SELECT fish_key, weight_g FROM catch_log WHERE uid=77`).Scan(&fish, &weight); err != nil || fish != "perch" || weight != 500 {
		t.Fatalf("旧钓获数据被改动: fish=%s weight=%d err=%v", fish, weight, err)
	}

	// 新列可被写入（确认成绩）。
	if err := db.ConfirmCompetitionMember(ctx, "old-comp", 77); err != nil {
		t.Fatal(err)
	}
	if err := db.SQL.QueryRow(`SELECT confirmed FROM competition_member WHERE uid=77`).Scan(&confirmed); err != nil || confirmed != 1 {
		t.Fatalf("确认后 confirmed 应为 1, 实得 %d", confirmed)
	}

	// 幂等：重复 Migrate 不报错、不重复加列。
	if err := db.Migrate(); err != nil {
		t.Fatalf("重复迁移失败: %v", err)
	}
	var cnt int
	if err := db.SQL.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('catch_log') WHERE name='rod_type'`).Scan(&cnt); err != nil || cnt != 1 {
		t.Fatalf("重复迁移导致重复列, cnt=%d err=%v", cnt, err)
	}
}
