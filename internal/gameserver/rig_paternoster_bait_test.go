package gameserver

import (
	"database/sql"
	"fmt"
	"strings"
	"testing"
	"time"

	"rf4server/internal/logging"
	"rf4server/internal/proto"
)

func TestPaternosterGummiReleasesOnlyItsBranchBait(t *testing.T) {
	for branch, kind := range []string{"拟饵", "海饵", "待补饵"} {
		t.Run(kind, func(t *testing.T) {
			s, db := newStaticRigTestServer(t)
			ctx := t.Context()
			rod := paternosterTestRod(t, s)
			i := int64(branch)
			other := (i + 1) % 3
			mountArmHook(t, s, rod, 250+other)
			neighbor := paternosterMountRet(t, s, rod, catLure, "shr_21108_1", 300+other)
			hook := mountArmHook(t, s, rod, 250+i)
			bead := paternosterMountRet(t, s, rod, catLure, "color_bead_009", 325+i)
			var source, bait string
			if kind == "拟饵" {
				bait = paternosterMountRet(t, s, rod, catLure, "shr_21108_1", 300+i)
			} else {
				source, bait = baitTestMount(t, s, rod, "fb_lugworm", 5, 300+i)
				if kind == "待补饵" {
					if _, err := s.consumeBaitEvent(ctx, 1000001, rod, "bite", []string{bait}, false); err != nil {
						t.Fatal(err)
					}
				}
			}
			gummi := splitTestItem(t, s, "gmh_20952_1", 1)
			res := s.rigSetComponent(ctx, 1000001, rod, 0, gummi.GUID, 250+i,
				rigSetOpts{ParentType: familyRod, EnforceCategory: true, SplitStack: true})
			if res.Rejected || res.Err != nil || res.MountedGUID != gummi.GUID {
				t.Fatalf("换弓角失败：%+v", res)
			}
			comps := s.storedRigComponents(ctx, rod)
			for guid, extra := range map[string]int64{neighbor: 300 + other, bead: 325 + i, gummi.GUID: 250 + i} {
				if _, c, ok := rigCompKeyForGUID(comps, guid); !ok || c.Extra != extra {
					t.Fatalf("槽位 %d 应保留 %s，实际 %+v", extra, guid, comps)
				}
			}
			for _, guid := range []string{hook, bait} {
				if _, _, ok := rigCompKeyForGUID(comps, guid); ok {
					t.Fatalf("换弓角后仍挂着旧件 %s", guid)
				}
			}
			rows, err := db.ListRigComponents(ctx, rod)
			if err != nil {
				t.Fatal(err)
			}
			for _, row := range rows {
				if row.GUID == hook || row.GUID == bait {
					t.Fatalf("投影残留旧件 %s", row.GUID)
				}
			}
			for _, key := range []string{"bait_hook:" + bait, fmt.Sprintf("rebait:%d", i)} {
				if _, err := db.GetRodSetting(ctx, rod, key); err != sql.ErrNoRows {
					t.Fatalf("旧设置 %s 未清理：%v", key, err)
				}
			}
			if row := mustItem(t, db, hook); row.Container != "backpack" || row.RigGUID != "" {
				t.Fatal("海钩未退包")
			}
			switch kind {
			case "拟饵":
				if row := mustItem(t, db, bait); row.Container != "backpack" || row.RigGUID != "" {
					t.Fatal("拟饵未退包")
				}
				for _, tree := range res.UpdatedTrees {
					if treeRootGUID(tree) == bait {
						return
					}
				}
				t.Fatal("更新段没有退回的拟饵")
			case "海饵":
				if baitQuantity(mustItem(t, db, source)) != 5 || !containsGUID(res.RemovedGUIDs, bait) {
					t.Fatal("海饵未并回原堆或移除段缺少子件")
				}
				for _, rel := range res.Released {
					if rel.GUID == bait && rel.SourceGUID == source && treeRootGUID(rel.SourceTree) == source {
						return
					}
				}
				t.Fatal("没有安排刷新退回的海饵来源堆")
			case "待补饵":
				if baitQuantity(mustItem(t, db, source)) != 4 {
					t.Fatal("已消耗的海饵不应退还")
				}
			}
		})
	}
}

func TestPaternosterGummiRefundFailureRollsBack(t *testing.T) {
	s, db := newStaticRigTestServer(t)
	rod := paternosterTestRod(t, s)
	mountArmHook(t, s, rod, 251)
	baitTestMount(t, s, rod, "fb_lugworm", 5, 301)
	gummi := splitTestItem(t, s, "gmh_20952_1", 1)
	before := splitState(t, db)
	splitExec(t, db, `CREATE TEMP TRIGGER fail_refund BEFORE DELETE ON item
		WHEN OLD.item_id='fb_lugworm' BEGIN SELECT RAISE(ABORT,'refund'); END`)
	res := s.rigSetComponent(t.Context(), 1000001, rod, 0, gummi.GUID, 251,
		rigSetOpts{ParentType: familyRod, EnforceCategory: true, SplitStack: true})
	if !res.Rejected || res.Err == nil || splitState(t, db) != before {
		t.Fatal("海饵回收失败时必须回滚整次换装")
	}
}

// #800：三支线共用一堆沙蚕，第一支线中鱼后，后两支线不能前移占掉空位。
func TestPaternosterLandingRefillsFirstBranch(t *testing.T) {
	s, db := newRigTestServer(t)
	ctx := t.Context()
	sess, peer := newTunnelProbe(t, s)
	uid := sess.Userid
	rod := paternosterTestRod(t, s)
	stock := splitTestItem(t, s, "fb_lugworm", 10)
	s.setStackCount(ctx, stock, 10)
	var baits [3]string
	for i := range int64(3) {
		mountArmHook(t, s, rod, 250+i)
		paternosterMount(t, s, rod, catLure, "fire_stick_003", 325+i)
		res := s.rigSetComponent(ctx, uid, rod, 0, stock.GUID, 300+i,
			rigSetOpts{ParentType: familyRod, SplitStack: true, EnforceCategory: true})
		if res.Rejected || res.MountedGUID == "" {
			t.Fatalf("挂沙蚕失败：%+v", res)
		}
		baits[i] = res.MountedGUID
	}
	sets := s.baitedHookSets(ctx, rod)
	if len(sets) != 3 || !containsGUID(sets[0].baitGUIDs, baits[0]) {
		t.Fatalf("钩饵分组错误：%+v", sets)
	}
	fish := &RolledFish{FishGUID: newFishGUID(), Species: "atl_cod", Grade: 1,
		WeightG: 500, LengthM: .25, HookGUID: sets[0].hookGUID, BaitsKnown: true,
		BaitGUIDs: strings.Join(sets[0].baitGUIDs, " ")}
	st := s.stateFor(uid)
	st.mu.Lock()
	st.GearGuid, st.RigType, st.Bait = rod, 57, "fb_lugworm"
	st.CastActive, st.InWater, st.CastTs = true, true, time.Now().Add(-time.Minute)
	st.Pending, st.Hooked = fish, true
	st.mu.Unlock()
	end := &Ctx{Sess: sess, Main: 14, Sub: 4, ExpectResponse: true, Log: logging.Discard()}
	if body, ok := hFishingEnd(end); !ok || len(body) == 0 {
		t.Fatal("14/4 收竿未处理")
	}
	for _, fn := range end.afterResponse {
		fn()
	}
	comps := s.storedRigComponents(ctx, rod)
	fresh := comps[rigCompKey(catBait, 0)]
	if fresh.Extra != 300 || fresh.GUID == baits[0] ||
		comps[rigCompKey(catBait, 1)].GUID != baits[1] || comps[rigCompKey(catBait, 2)].GUID != baits[2] {
		t.Fatalf("收竿应只补回 300 位，实际为 %+v", comps)
	}
	if got := baitQuantity(mustItem(t, db, stock.GUID)); got != 6 {
		t.Fatalf("挂三份、补一份后应剩 6 份，实际 %d", got)
	}
	// 扣饵先推空钩，补挂后应先推新饵，再推引用它的竿。
	for range 32 {
		env := awaitPushEnvelope(t, peer)
		if env.Main != 4 || env.Sub != 22 {
			continue
		}
		tree, _, err := proto.DecodeValue(env.Body, 0, sess.Table())
		if err != nil {
			t.Fatal(err)
		}
		seen := false
		for _, item := range tree.Items {
			switch treeRootGUID(item) {
			case fresh.GUID:
				seen = true
			case rod:
				if seen && rigCompsOf(item.Field(5).Val)[rigCompKey(catBait, 0)] == fresh {
					return
				}
			}
		}
	}
	t.Fatal("未收到新饵及挂回第一支线的竿")
}
