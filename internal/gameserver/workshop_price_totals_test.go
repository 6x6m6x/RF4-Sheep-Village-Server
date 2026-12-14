package gameserver

import (
	"strconv"
	"testing"

	"rf4server/internal/logging"
	"rf4server/internal/proto"
)

func TestWorkshopPulsarPrices(t *testing.T) {
	srv, db := newStaticRigTestServer(t)
	ctx := t.Context()
	const uid = 1000001
	if _, _, err := srv.LoadCompatTable(); err != nil {
		t.Fatal(err)
	}
	if _, err := db.EnsureProfile(ctx, uid); err != nil {
		t.Fatal(err)
	}
	if err := db.UpdateBalance(ctx, uid, 100000, 0, 0); err != nil {
		t.Fatal(err)
	}
	row, err := srv.CreateItem(ctx, uid, "spin_5400", "backpack", 1)
	if err != nil {
		t.Fatal(err)
	}
	fields := snapshotFields(t, row.FieldsJSON)
	oil, _ := snapshotPart(t, srv, fields, reelPartCatOil)
	setReelChildDurability(oil, .9998983)
	if err := db.UpdateItemFields(ctx, row.GUID, snapshotJSON(t, fields), row.Qty, 0, row.Workmanship, row.RigGUID); err != nil {
		t.Fatal(err)
	}
	prices := func() map[string]uint64 {
		t.Helper()
		c := &Ctx{Sess: newProbeSess(srv), Tree: proto.Args524(proto.StrVal("workshop_01"), proto.Guid(row.GUID)), Log: logging.Discard()}
		body, ok := hWorkshopDiag(c)
		if !ok {
			t.Fatal("21/2 failed")
		}
		diag, _, err := proto.DecodeValue(body, 0, srv.Table())
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]uint64{}
		for _, part := range diag.Fields[1].Val.Items {
			if part.Fields[3].Val.Fields[0].U64() != 0 {
				t.Error("诊断行不应重复携带工单银币金额")
			}
			for _, job := range part.Fields[5].Val.Items {
				id := *job.Fields[0].Str
				out[id] = job.Fields[2].Val.Fields[0].U64()
				if job.Fields[1].Val.Fields[0].U64() != 0 {
					t.Errorf("%s 不应额外折抵", id)
				}
			}
		}
		return out
	}
	got := prices()
	for id, price := range reelOilSilver {
		if got[id] != uint64(price) {
			t.Errorf("%s 工单价 %d 与轮油价目 %d 不符", id, got[id], price)
		}
	}
	for id, want := range map[string]uint64{
		"spk_reel_oil": 2980, "oil_aquatica": 1380, "ef_reel_oil": 490,
		"blg_reel_oil": 4590, "c_zg_reel_oil": 15980, "msh_reel_oil": 3580,
		"rgm_SPK-GR-PLS2": 23980, "rgm_SPK-GR-PLS4": 26890, "rgm_SPK-GR-PLS6": 36986,
	} {
		if got[id] != want {
			t.Errorf("%s 标价 %d，期望 %d", id, got[id], want)
		}
	}
	// 在惟有诺克河，即使请求带了其他地图的店铺名，仍按 85% 逐件取整。
	srv.setLevel(uid, "level_002_kirzah_river")
	got = prices()
	if got["oil_aquatica"] != 1173 || got["rgm_SPK-GR-PLS4"] != 22857 {
		t.Errorf("轮油和齿轮地图报价 %d / %d", got["oil_aquatica"], got["rgm_SPK-GR-PLS4"])
	}
	req := workshopOrderRequestQuoted(row.GUID, 24030, workshopOrderLine(52, "rgm_SPK-GR-PLS4"), workshopOrderLine(10, "oil_aquatica"))
	if ok, charged := runWorkshopOrderViaDispatch(t, srv, req); !ok || charged != 24030 {
		t.Fatalf("换件扣费 %d，期望 24030", charged)
	}
	if ok, charged := runWorkshopOrderViaDispatch(t, srv, req); !ok || charged != 0 {
		t.Fatalf("已换好配件重复确认扣费 %d", charged)
	}
}

func testWorkshopRates(t *testing.T, srv *Server, host string) workshopRates {
	t.Helper()
	book, err := srv.workshopPrices(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return book.rates(host, 1)
}

func TestWorkshopPricesFollowEquipment(t *testing.T) {
	srv, _ := newStaticRigTestServer(t)
	for _, tc := range []struct {
		host, part string
		cat, want  int64
	}{
		// 同一个齿轮在原装轮和改装轮上的基价不同，改装后维修沿用同一基价。
		{"spin_5399", "rgm_SPK-GR-PLS4", 52, 29800},
		{"spin_5400", "rgm_SPK-GR-PLS4", 52, 26890},
		// 共用导环的竿，按对应竿型固定更换价。
		{"feeder_10125_FD330", "rcs_basic_fd", 5, 400},
		{"feeder_10125_FD390", "rcs_basic_fd", 5, 445},
		{"elcon_5999", "rengine_1", 81, 540628}, // 仅金币定价的电轮
	} {
		rates := testWorkshopRates(t, srv, tc.host)
		replacement, gold := rates.line(tc.part, tc.cat, 1, false)
		repair, _ := rates.line(tc.part, tc.cat, 0, true)
		if replacement != tc.want || repair != tc.want || gold != (tc.want+55)/110 {
			t.Errorf("%s %s 更换=%d 金币=%d 全损=%d，预计基价=%d", tc.host, tc.part, replacement, gold, repair, tc.want)
		}
	}
}

func TestWorkshopCatalogCoverage(t *testing.T) {
	srv, db := newStaticRigTestServer(t)
	book, err := srv.workshopPrices(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	var equipment, oils int
	if err := db.SQL.QueryRowContext(t.Context(), "SELECT count(*), sum(category=10) FROM item_def WHERE category IN (3,6,10)").Scan(&equipment, &oils); err != nil {
		t.Fatal(err)
	}
	if len(book.models) != equipment-oils || len(reelOilSilver) != oils || oils == 0 {
		t.Fatal("静态装备或轮油价目不完整")
	}
	parts := 0
	for host, model := range book.models {
		if model.value <= 0 {
			t.Fatalf("%s 缺少整机基价", host)
		}
		rates := book.rates(host, 1)
		for cat, id := range model.stock {
			parts++
			if price, _ := rates.line(id, cat, 0, true); price <= 0 {
				t.Errorf("%s 出厂件 %s 品类 %d 全损未报价", host, id, cat)
			}
			if price, _ := rates.line(id, cat, 1, true); price != 0 {
				t.Errorf("%s 完好件 %s 不应收费", host, id)
			}
		}
		if model.category == gearCatReel {
			for id, want := range reelOilSilver {
				if price, _ := rates.line(id, 10, .95, true); price != want {
					t.Fatalf("%s 的 %s 换油价 %d，期望 %d", host, id, price, want)
				}
			}
		}
	}
	total, _, err := srv.LoadCompatTable()
	if err != nil || total == 0 {
		t.Fatalf("兼容表加载失败 %v", err)
	}
	for host, byCat := range compatTable {
		rates := book.rates(host, 1)
		for key, ids := range byCat {
			cat, err := strconv.ParseInt(key, 10, 64)
			if err != nil {
				t.Fatal(err)
			}
			for _, id := range ids {
				price, gold := rates.line(id, cat, 1, false)
				repair, _ := rates.line(id, cat, 0, true)
				if _, known := book.quality[id]; !known || price <= 0 || gold <= 0 || price != repair {
					t.Fatalf("%s 配件 %s 更换=%d 金币=%d 全损=%d", host, id, price, gold, repair)
				}
			}
		}
	}
	t.Logf("装备 %d，出厂件 %d，兼容组合 %d，轮油 %d", len(book.models), parts, total, len(reelOilSilver))
}
