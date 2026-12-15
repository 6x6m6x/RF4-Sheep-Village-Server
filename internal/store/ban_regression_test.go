package store

import (
	"strings"
	"testing"
	"time"
)

// PR775 回归：限时封禁写入期限与理由，到期自动失效；Ban.Message 给玩家展示期限与理由。
func TestTimedBanExpiryAndMessage(t *testing.T) {
	db := openCatchHistoryDBAtVersion(t, 119)
	ctx := t.Context()
	if _, err := db.SQL.Exec(`INSERT INTO profile(uid,name,banned) VALUES(43,'old',1)`); err != nil {
		t.Fatal(err)
	}
	// 迁移到含 ban_until/ban_reason 的新版
	if err := db.Migrate(); err != nil {
		t.Fatal(err)
	}
	// 旧封禁（无期限）仍生效
	b, err := db.PlayerBan(ctx, 43)
	if err != nil || !b.Active || b.Until != 0 {
		t.Fatalf("legacy ban: %+v %v", b, err)
	}

	// 写入限时封禁 + 理由
	future := time.Now().Add(48 * time.Hour).Unix()
	if _, err := db.SQL.Exec(`UPDATE profile SET banned=1,ban_until=?,ban_reason=? WHERE uid=43`, future, "作弊"); err != nil {
		t.Fatal(err)
	}
	b, err = db.PlayerBan(ctx, 43)
	if err != nil || !b.Active || b.Until != future || b.Reason != "作弊" {
		t.Fatalf("timed ban: %+v %v", b, err)
	}
	msg := b.Message()
	if !strings.Contains(msg, "解封时间：") || !strings.Contains(msg, "封禁理由：作弊") || !strings.Contains(msg, "UTC+8") {
		t.Fatalf("ban message: %q", msg)
	}

	// 到期后自动失效
	if _, err := db.SQL.Exec(`UPDATE profile SET ban_until=? WHERE uid=43`, time.Now().Add(-time.Hour).Unix()); err != nil {
		t.Fatal(err)
	}
	if banned, err := db.IsBanned(ctx, 43); err != nil || banned {
		t.Fatalf("expired ban should be inactive: %v %v", banned, err)
	}
	if b, err := db.PlayerBan(ctx, 43); err != nil || b.Active {
		t.Fatalf("expired PlayerBan: %+v %v", b, err)
	}
}

// 永久封禁消息显示"永久封禁"，理由为空时显示"未提供"。
func TestPermanentBanMessage(t *testing.T) {
	b := Ban{Active: true}
	msg := b.Message()
	if !strings.Contains(msg, "永久封禁") || !strings.Contains(msg, "未提供") {
		t.Fatalf("permanent ban message: %q", msg)
	}
}
