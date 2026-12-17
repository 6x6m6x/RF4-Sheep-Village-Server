package gameserver

import (
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"testing"
	"time"

	"rf4server/internal/proto"
	"rf4server/internal/store"
)

func TestItemConstructionUnits(t *testing.T) {
	s, db := newStaticRigTestServer(t)
	ctx := t.Context()
	for _, tc := range []struct{ units, created, prepared int64 }{
		{-1, -1, 1}, {0, 0, 1}, {1, 1, 1}, {2, 2, 2},
	} {
		t.Run(fmt.Sprint(tc.units), func(t *testing.T) {
			created, err := s.CreateItem(ctx, 1000001, "feedcompleted", "backpack", tc.units)
			if err != nil {
				t.Fatal(err)
			}
			checkGrantStack(t, db, created, tc.created)
			prepared, err := s.prepareNewItem(ctx, 1000001, "feedcompleted", "backpack", tc.units, "")
			if err != nil {
				t.Fatal(err)
			}
			if _, err := db.GetItemByGUID(ctx, prepared.GUID); !errors.Is(err, sql.ErrNoRows) {
				t.Fatalf("预构造后查询物品: %v", err)
			}
			fields, err := FieldsFromJSON(prepared.FieldsJSON)
			if err != nil {
				t.Fatal(err)
			}
			if b, err := hex.DecodeString(prepared.GUID); err != nil || len(b) != 16 || fields[fieldIdxByCS(prepared.WireClass, csGUID)].Hex != prepared.GUID {
				t.Fatal("预构造自动 GUID 无效")
			}
			if prepared.Qty != tc.prepared || fields[10].U32() != uint32(tc.prepared) || fields[22].U32() != uint32(tc.prepared) {
				t.Fatalf("预构造数量应为 %d: %+v", tc.prepared, prepared)
			}
			t.Logf("units=%d CreateItem=%d prepareNewItem=%d", tc.units, created.Qty, prepared.Qty)
		})
	}
}

// 使用相同的母件 GUID，使派生子件也可逐字段比较。只在验证时间值后消除时差。
func TestItemConstructionSnapshot(t *testing.T) {
	s, db := newStaticRigTestServer(t)
	ctx := t.Context()
	for _, tc := range []struct {
		id, class          string
		typeID, units, qty int64
	}{
		{"distiller", "jceogpbfpjh", 163, 2, 1},
		{"worm_asurv", "kbnbcppjkaf", 100, 2, 60},
		{"crushed_boils", "deckldefiap", 125, 2, 2},
		{"aroma_aniseoil", "dpghngjmnap", 126, 2, 10},
		{"dip_op_c", "bpmmimcmpof", 721, 2, 200},
		{"coupon_chuchelo", "ahgeldclmdj", 13018, 1, 1},
		{"mono_15097", "ohciikgjghe", 140, 2, 1},
		{"br_leader_40077", "cjigljdikhe", 138, 2, 1},
		{"sh_leader_40815", "oldfpclaabo", 137, 1, 1},
		{"spinnerbaits_1244", "ioombppcnlh", 141, 1, 1},
		{"spin_5184", "dgjinoebdop", 149, 1, 1},
		{"feeder_10126_FD390", "cnolibojkao", 157, 1, 1},
		{"box_worm_asurv_100", "coacllgmnml", 3100, 1, 1},
		{"tcdeck_carp", "ckfmndabaei", 11304, 1, 1},
	} {
		t.Run(tc.id, func(t *testing.T) {
			start := time.Now()
			created, err := s.CreateItem(ctx, 1000001, tc.id, "backpack", tc.units)
			if err != nil {
				t.Fatal(err)
			}
			stored, err := db.GetItemByGUID(ctx, created.GUID)
			if err != nil || *stored != *created {
				t.Fatalf("落库行与返回值不符: %v", err)
			}
			prepared, err := s.prepareNewItem(ctx, 1000001, tc.id, "backpack", tc.units, created.GUID)
			if err != nil {
				t.Fatal(err)
			}
			if created.UID != 1000001 || created.ItemID != tc.id || created.WireClass != tc.class || created.TypeID != tc.typeID || created.Qty != tc.qty ||
				created.Durability != 1 || created.Workmanship != 1 || created.Slot != 0 {
				t.Fatalf("实例默认值错误: %+v", created)
			}
			a := constructionSnapshot(t, *created, start)
			b := constructionSnapshot(t, *prepared, start)
			if a != b {
				t.Fatalf("创建与预构造不同:\n%+v\n%+v", a, b)
			}
		})
	}
}

func constructionSnapshot(t *testing.T, it store.Item, start time.Time) store.Item {
	t.Helper()
	fields, err := FieldsFromJSON(it.FieldsJSON)
	if err != nil {
		t.Fatal(err)
	}
	field := func(cs string) *proto.Field {
		idx := fieldIdxByCS(it.WireClass, cs)
		if idx < 0 || idx >= len(fields) {
			t.Fatalf("缺少字段 %s", cs)
		}
		return &fields[idx]
	}
	if guid, err := hex.DecodeString(it.GUID); err != nil || len(guid) != 16 ||
		field(csGUID).Hex != it.GUID || field(csNumericID).U32() != uint32(it.NumericID) {
		t.Fatalf("实例标识不一致: %+v", it)
	}
	if it.ItemID != "tcdeck_carp" && it.Container != "backpack" {
		t.Fatalf("容器错误: %s", it.Container)
	}
	switch it.ItemID {
	case "crushed_boils", "aroma_aniseoil", "dip_op_c":
		if field(csQty).U32() != uint32(it.Qty) || field("dnmfciolgep").U32() != uint32(it.Qty) {
			t.Fatal("双数量槽未同步")
		}
	case "coupon_chuchelo":
		if field("dnmfciolgep").U32() != 1 {
			t.Fatal("券数量不为一")
		}
	case "mono_15097", "br_leader_40077":
		want := uint32(100)
		if it.ItemID == "br_leader_40077" {
			want = 15
		}
		if field(csQty).U32() != want {
			t.Fatalf("线长应为 %d", want)
		}
	case "spinnerbaits_1244":
		if hooks := fields[0].Val; hooks == nil || len(hooks.Items) == 0 {
			t.Fatal("缺少出厂钩")
		}
	case "sh_leader_40815":
		if part := fields[1].Val; part == nil || part.Kind != proto.KindObj {
			t.Fatal("未物化前导线")
		}
	case "feeder_10126_FD390", "spin_5184":
		if field(csStateEnum).U32() != 16896|2048 {
			t.Fatal("装备状态位不符")
		}
		idx, key := 3, "mlfjkaoicdn"
		if it.ItemID == "feeder_10126_FD390" {
			idx, key = 0, "rod"
			if rig := fields[5].Val; rig == nil || rig.TypeID != 153 {
				t.Fatal("缺少默认钓组")
			}
		}
		part := fields[idx].Val
		if part == nil || part.Field(fieldIdxByCS(part.Class, csParent)).Hex != it.GUID ||
			part.Field(fieldIdxByCS(part.Class, csGUID)).Hex != uuidLike(it.GUID, key) {
			t.Fatal("出厂件 GUID 或父件错误")
		}
	case "tcdeck_carp":
		list := fields[0].Val
		if it.Container != "native:18" || list == nil || list.Code == nil || *list.Code != "362" || len(list.Items) != 0 {
			t.Fatal("卡册初始化错误")
		}
	}
	now := time.Now()
	created, updated := field(csCreated), field(csUpdated)
	ticks, ft := int64(u64Of(created.Num)), int64(u64Of(updated.Num))
	if created.Op != "U64" || ticks < start.UnixNano()/100+621_355_968_000_000_000 || ticks > netTicksNow() {
		t.Fatalf("创建 Ticks 错误: %d", ticks)
	}
	if updated.Op != "U64" || ft < proto.UnixToFiletime(start.Unix()) || ft > proto.UnixToFiletime(now.Unix()) || ft%10_000_000 != 0 {
		t.Fatalf("更新 FILETIME 错误: %d", ft)
	}
	if it.CreatedTS < float64(start.Unix()) || it.CreatedTS > float64(now.Unix()) {
		t.Fatalf("创建时间错误: %v", it.CreatedTS)
	}
	*created.Num, *updated.Num, it.CreatedTS = 0, 0, 0
	it.FieldsJSON, err = FieldsToJSON(fields)
	if err != nil {
		t.Fatal(err)
	}
	return it
}

func TestItemConstructionErrors(t *testing.T) {
	s, _ := newStaticRigTestServer(t)
	ctx := t.Context()
	if _, err := s.CreateItem(ctx, 1000001, "missing_item", "backpack", 1); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("缺失定义: %v", err)
	}
	if _, err := s.prepareNewItem(ctx, 1000001, "missing_item", "backpack", 1, ""); err == nil || err.Error() != "物品定义不存在: missing_item" {
		t.Fatalf("预构造缺失定义: %v", err)
	}
	for _, n := range []int64{-1, 0, 2} {
		_, err := s.CreateItem(ctx, 1000001, couponChucheloItemID, "backpack", n)
		if err == nil || err.Error() != fmt.Sprintf("构造物品 coupon_chuchelo: 梦鱼券需按张建行，CreateItem 不支持 units=%d", n) {
			t.Fatalf("创建券: %v", err)
		}
		_, err = s.prepareNewItem(ctx, 1000001, couponChucheloItemID, "backpack", n, "")
		if err == nil || err.Error() != fmt.Sprintf("梦鱼券需按张建行，prepareNewItem 不支持 units=%d", n) {
			t.Fatalf("预构造券: %v", err)
		}
	}
}

func TestItemConstructionRollback(t *testing.T) {
	s, db := newStaticRigTestServer(t)
	ctx := t.Context()
	const guid = "00112233445566778899aabbccddeeff"
	it, err := s.prepareNewItem(ctx, 1000001, "card_perch", "backpack", 1, guid)
	if err != nil {
		t.Fatal(err)
	}
	fields, err := FieldsFromJSON(it.FieldsJSON)
	if err != nil {
		t.Fatal(err)
	}
	fish := fields[0].Val
	if it.WireClass != "dapkdcghfmg" || it.TypeID != 11301 || it.GUID != guid || it.Container != "native:18" || fields[fieldIdxByCS(it.WireClass, csGUID)].Hex != guid ||
		fish == nil || fish.TypeID != 25 || fish.Fields[0].StrOr() != "perch" {
		t.Fatalf("卡片初始化错误: %+v", it)
	}
	if b, err := hex.DecodeString(fish.Field(16).Hex); err != nil || len(b) != 16 || fish.Field(16).Hex == guid {
		t.Fatal("嵌套鱼 GUID 无效")
	}
	if err := s.insertPreparedRows(ctx, []*store.Item{it, it}); err == nil {
		t.Fatal("重复 GUID 应导致整批失败")
	}
	if _, err := db.GetItemByGUID(ctx, guid); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("回滚后仍有卡片: %v", err)
	}
	if err := s.insertPreparedRows(ctx, []*store.Item{it}); err != nil {
		t.Fatalf("回滚后重试失败: %v", err)
	}
	stored, err := db.GetItemByGUID(ctx, guid)
	if err != nil || *stored != *it {
		t.Fatalf("卡片入库后不一致: %v", err)
	}
}
