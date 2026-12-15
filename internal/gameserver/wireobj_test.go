package gameserver

import (
	"database/sql"
	"encoding/json"
	"maps"
	"reflect"
	"testing"

	"rf4server/internal/proto"
	"rf4server/internal/store"
	"rf4server/internal/wiregen"
)

// 固定 001122...eeff 与各槽位名派生的 GUID，期望值不依赖物化代码或字段表。
const (
	goldenHost = "00112233445566778899aabbccddeeff"
	goldenSub  = "4f56c14d5627733dce431ac055fbce77" // part
	goldenHook = "810b82cda7598ebeef6a8eeceed4a7be" // gpoaffnjbdo0
	goldenRod  = "30c549862b61ba88a6be63655cfd8873" // rod
	goldenPart = "3cb007a6a56ece8b732e7754ed4b6a4d" // part-3
)

// 子件共有的 13 个尾字段。工艺 0.75，耐久 0.5 或 1，U32 保留 f32 位型。
func goldenChild(class string, tid uint32, guid string, id, state, durability uint64, prefix ...proto.Field) *proto.Value {
	fields := append(prefix,
		proto.FGuid(guid), proto.FOptGuid(goldenHost), proto.FNum("BYTE", 4),
		proto.FNum("U32", id), proto.FNum("U32", 0x3f400000), proto.FNum("U32", durability),
		proto.FNum("U64", 0), proto.FNum("U64", 0), proto.FNum("U32", state),
		proto.FVal("VAL", proto.Null()), proto.FVal("VAL", proto.Null()),
		proto.FNum("U32", 0), proto.FNum("U16", 0))
	return proto.Obj(class, tid, fields...)
}

func checkWireObj(t *testing.T, got, want *proto.Value) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		actual, _ := json.Marshal(got)
		expected, _ := json.Marshal(want)
		t.Errorf("got %s\nwant %s", actual, expected)
	}
}

func TestWireObjGolden(t *testing.T) {
	s, db := newDetachTestServer(t)
	ctx := t.Context()
	host := &store.Item{GUID: goldenHost, Workmanship: 0.75, Durability: 0.5}
	// 只写测试库副本。钩的定义故意与实例 ID、容器、强度冲突，锁定 attrs 覆盖顺序。
	_, err := db.SQL.ExecContext(ctx, `INSERT OR REPLACE INTO item_def(numeric_id,item_id,category,attrs_json) VALUES
		(0,'gold_zero',12,'{}'),
		(990001,'gold_knob',34,'{}'),
		(990002,'gold_bearing',7,'{"hgaijieklek":16}'),
		(990003,'gold_handle',4,'{"hgaijieklek":32}'),
		(990004,'gold_washer',9,'{"hgaijieklek":64,"omghfmdfjpc":1090519040,"ppibbfgiffa":77}'),
		(990005,'gold_hook',12,'{"hgaijieklek":8,"kngaaefkpka":1090519040,"nlmnpekipjc":55,"iofbjlaadfg":91,"mfllbndghhe":2}'),
		(990006,'gold_weak',12,'{"kngaaefkpka":0,"nlmnpekipjc":56}'),
		(990007,'gold_unknown',990007,'{"nlmnpekipjc":57}'),
		(990008,'gold_guide',5,'{"hgaijieklek":128}'),
		(990009,'gold_special',990009,'{"label":"fixture","hgaijieklek":32,"nlmnpekipjc":59,"kngaaefkpka":1090519040}')`)
	if err != nil {
		t.Fatal(err)
	}

	// 串行测试，在副本上构造缺 reader、非法 op 和缺少 CS 名的类。
	categories, ops, meta, kinds := categoryWireClass, wiregen.ClassOps, wiregen.ClassMeta, subUnbuildedKinds
	t.Cleanup(func() {
		categoryWireClass, wiregen.ClassOps, wiregen.ClassMeta, subUnbuildedKinds = categories, ops, meta, kinds
	})
	categoryWireClass, wiregen.ClassOps, wiregen.ClassMeta = maps.Clone(categories), maps.Clone(ops), maps.Clone(meta)
	subUnbuildedKinds = map[float64]bool{88: true}

	const half, full = 0x3f000000, 0x3f800000
	cfg := func(id string) map[string]any { return map[string]any{"nhjofmmmngl": "gold_" + id} }
	sub := func(t *testing.T, config any, want *proto.Value) {
		t.Helper()
		got := s.materializeSubObjects(ctx, map[string]any{"part": config}, []string{"part"}, goldenHost, 0.75, 0.5)
		if got == nil || (want == nil && len(got) != 0) || (want != nil && len(got) != 1) {
			t.Fatalf("unexpected slots: %v", got)
		}
		checkWireObj(t, got["part"], want)
	}
	hook := func(config any, i int, key string) *proto.Value {
		return s.lureHookAt(ctx, map[string]any{"gpoaffnjbdo": []any{config}}, goldenHost, i, key, 0.75, 0.5)
	}
	factory := func(t *testing.T, id string, slot int, want *proto.Value) {
		t.Helper()
		got, err := s.buildFactoryChild(ctx, host, "gold_"+id, slot)
		if err != nil {
			t.Fatal(err)
		}
		checkWireObj(t, got, want)
	}
	part := func(t *testing.T, id string, want *proto.Value) {
		t.Helper()
		got, err := s.buildPartInstance(ctx, host, "gold_"+id, "part-3")
		if err != nil {
			t.Fatal(err)
		}
		checkWireObj(t, got, want)
	}

	mounted := cfg("hook")
	mounted["hgaijieklek"] = float64(3)
	washer := cfg("washer")
	washer["omghfmdfjpc"] = float64(0x41800000) // cfg 16，定义 8
	t.Run("materializeSubObjects", func(t *testing.T) {
		sub(t, cfg("knob"), goldenChild("bndpebpblfk", 148, goldenSub, 990001, 0, half))
		sub(t, cfg("bearing"), goldenChild("oiebifopill", 146, goldenSub, 990002, 1040, full))
		sub(t, cfg("handle"), goldenChild("hgabifpnhmk", 156, goldenSub, 990003, 1056, full))
		sub(t, washer, goldenChild("loedbndnill", 147, goldenSub, 990004, 1088, half, proto.FNum("U32", 0x41400000)))
		sub(t, mounted, goldenChild("agedjipcnpe", 131, goldenSub, 990005, 1027, half, proto.FNum("U32", 0x40800000)))
		sub(t, cfg("weak"), goldenChild("agedjipcnpe", 131, goldenSub, 990006, 0, half, proto.FNum("U32", 56)))
		sub(t, cfg("unknown"), goldenChild("ohciikgjghe", 140, goldenSub, 990007, 0, half,
			proto.FNum("U32", 0), proto.FNum("U32", 57), proto.FNum("U32", 0)))
	})

	t.Run("lureHookAt", func(t *testing.T) {
		original := lureFactoryHookKey(0)
		checkWireObj(t, hook(mounted, 0, original), goldenChild("agedjipcnpe", 131, goldenHook, 990005, 3, half, proto.FNum("U32", 0x40800000)))
		// 没有 cfg 状态时保留 applyDefAttrs 已写入的 8。
		checkWireObj(t, hook(cfg("hook"), 0, lureRestoredHookKey(0)), goldenChild("agedjipcnpe", 131,
			"84766b0c3c6ddcd7bb7437e0a94c6ff2", 990005, 8, half, proto.FNum("U32", 0x40800000)))
		checkWireObj(t, hook(cfg("weak"), 0, original), goldenChild("agedjipcnpe", 131, goldenHook, 990006, 0, half, proto.FNum("U32", 56)))
		checkWireObj(t, hook(washer, 0, original), goldenChild("loedbndnill", 147, goldenHook, 990004, 64, half, proto.FNum("U32", 77)))
		bearing := cfg("bearing")
		bearing["mgkfaekpnoj"] = float64(88)
		sub(t, bearing, nil)
		checkWireObj(t, hook(bearing, 0, original), goldenChild("oiebifopill", 146, goldenHook, 990002, 16, half))
	})

	t.Run("buildFactoryChild", func(t *testing.T) {
		factory(t, "guide", 0, goldenChild("knocoeggfdk", 159, goldenRod, 990008, 2176, half))
		factory(t, "handle", 1, goldenChild("hgabifpnhmk", 156, "555d6737b09049cf536792d17559a611", 990003, 32, full))
		factory(t, "guide", 2, goldenChild("knocoeggfdk", 159, "692c8068a720a947fe0ed0b951113fc4", 990008, 128, half))
	})

	t.Run("buildPartInstance", func(t *testing.T) {
		part(t, "handle", goldenChild("hgabifpnhmk", 156, goldenPart, 990003, 1056, half))
		part(t, "washer", goldenChild("loedbndnill", 147, goldenPart, 990004, 1088, half, proto.FNum("U32", 0x40c00000)))
	})

	t.Run("attrsAfterIdentity", func(t *testing.T) {
		want := func(guid string, state uint64) *proto.Value {
			want := goldenChild("agedjipcnpe", 131, guid, 91, state, half, proto.FNum("U32", 55))
			want.Fields[3] = proto.FNum("BYTE", 2)
			return want
		}
		factory(t, "hook", 0, want(goldenRod, 2056))
		part(t, "hook", want(goldenPart, 1032))
	})

	t.Run("skipAndErrors", func(t *testing.T) {
		checkWireObj(t, hook(cfg("hook"), -1, goldenHook), nil)
		checkWireObj(t, hook(cfg("hook"), 1, goldenHook), nil)
		for _, config := range []any{nil, map[string]any{}, cfg("zero"), cfg("missing")} {
			sub(t, config, nil)
			checkWireObj(t, hook(config, 0, goldenHook), nil)
		}
		categoryWireClass[990009] = wireClassEntry{Class: "gold_invalid"}
		wiregen.ClassOps["gold_invalid"] = []string{"INVALID"}
		_, makeErr := wiregen.MakeObj("gold_invalid", nil)
		for id, wantErr := range map[string]error{"gold_missing": sql.ErrNoRows, "gold_special": makeErr} {
			got, err := s.buildFactoryChild(ctx, host, id, 0)
			if got != nil || err == nil || !reflect.DeepEqual(err, wantErr) {
				t.Errorf("factory %s: got (%v, %v), want (nil, %v)", id, got, err, wantErr)
			}
			got, err = s.buildPartInstance(ctx, host, id, "part-3")
			if got != nil || err == nil || !reflect.DeepEqual(err, wantErr) {
				t.Errorf("part %s: got (%v, %v), want (nil, %v)", id, got, err, wantErr)
			}
		}
		for _, class := range []string{"gold_missing", "gold_invalid"} {
			categoryWireClass[990009] = wireClassEntry{Class: class}
			sub(t, cfg("special"), nil)
			checkWireObj(t, hook(cfg("special"), 0, goldenHook), nil)
		}
	})

	t.Run("shortFields", func(t *testing.T) {
		const class = "gold_short"
		categoryWireClass[990009] = wireClassEntry{Class: class}
		wiregen.ClassOps[class] = []string{"BYTE"}
		want := proto.Obj(class, 0, proto.FNum("BYTE", 0))
		// 人为令元数据超出字段表，区分跳过写入和直接按索引写入。
		for _, cs := range []string{csGUID, csNumericID, csStateEnum} {
			wiregen.ClassMeta[class] = wiregen.ClassInfo{Fields: []wiregen.FieldInfo{{Idx: 1, Name: cs}}}
			sub(t, cfg("special"), want)
			checkWireObj(t, hook(cfg("special"), 0, goldenHook), want)
			for _, build := range []string{"factory", "part"} {
				t.Run(cs+"/"+build, func(t *testing.T) {
					defer func() {
						if recover() == nil {
							t.Error("expected out-of-bounds panic")
						}
					}()
					if build == "factory" {
						_, _ = s.buildFactoryChild(ctx, host, "gold_special", 0)
					} else {
						_, _ = s.buildPartInstance(ctx, host, "gold_special", "part-3")
					}
				})
			}
		}
	})

	for _, parentOp := range []string{"GUID16", "OPTGUID"} {
		t.Run("fallback/"+parentOp, func(t *testing.T) {
			const class = "gold_fallback"
			categoryWireClass[990009] = wireClassEntry{Class: class}
			wiregen.ClassOps[class] = []string{"GUID16", parentOp, "FLOAT", "DOUBLE", "U16", "STR", "FLOAT"}
			wiregen.ClassMeta[class] = wiregen.ClassInfo{Fields: []wiregen.FieldInfo{
				{Idx: 2, Name: csWorkmanship}, {Idx: 3, Name: csDurability}, {Idx: 4, Name: csStrength},
				{Idx: 5, Name: "label"}, {Idx: 6, Name: csStateEnum},
			}}
			// FLOAT 状态让 attrs 只写 Float，Num 仍为 0，可区分定义回退与不写。
			const zero = "00000000000000000000000000000000"
			parent := ""
			if parentOp == "GUID16" {
				parent = zero
			}
			want := func(guid, parent string, state uint64) *proto.Value {
				return proto.Obj(class, 0, proto.FGuid(guid), proto.Field{Op: parentOp, Hex: parent},
					proto.Field{Op: "FLOAT", Num: ptrU64(0), Float: 0.75},
					proto.Field{Op: "DOUBLE", Num: ptrU64(0), Float: 0.5},
					proto.FNum("U16", 59), proto.FStr("STR", proto.S("fixture")),
					proto.Field{Op: "FLOAT", Num: ptrU64(state), Float: 0x1p-144})
			}
			sub(t, cfg("special"), want(zero, parent, 1056))
			checkWireObj(t, hook(cfg("special"), 0, goldenHook), want(zero, parent, 0))
			factory(t, "special", 0, want(goldenRod, goldenHost, 2080))
			part(t, "special", want(goldenPart, parent, 1056))
		})
	}
}
