package gameserver

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"

	"rf4server/internal/proto"
)

type fightSample struct {
	key     string
	weights [4]int64
}

func fightSamples(t *testing.T, s *Server) []fightSample {
	t.Helper()
	rows, err := s.DB.SQL.QueryContext(t.Context(), `SELECT fish_key, COALESCE(trophy_g, 500),
		COALESCE(trophy_line_g, 0), COALESCE(super_trophy_line_g, 0) FROM species_weight ORDER BY fish_key`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var samples []fightSample
	for rows.Next() {
		var sample fightSample
		w := &sample.weights
		if err := rows.Scan(&sample.key, &w[1], &w[2], &w[3]); err != nil {
			t.Fatal(err)
		}
		w[0] = max(1, w[1]/3)
		// 旧鱼种键没有完整的奖杯线，用递增的测试重量补齐四档。
		for i := 2; i < len(w); i++ {
			if w[i] <= w[i-1] {
				w[i] = 2 * w[i-1]
			}
		}
		samples = append(samples, sample)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if len(samples) == 0 {
		t.Fatal("鱼种表为空")
	}
	return samples
}

// 同一鱼种以相同受阻功率和初始疲劳比例对抗。客户端累计疲劳的速率
// 正比于 5*(1-f6)，力量比为 1-(累计疲劳/容量)^2，f8 拉力不直接参与。
func TestFishManeuversEnduranceByWeight(t *testing.T) {
	s, _ := newStaticRigTestServer(t)
	samples := fightSamples(t, s)
	for _, sample := range samples {
		var prevCapacity, prevWork float64
		for i, grams := range sample.weights {
			fish := &RolledFish{FishGUID: newFishGUID(), Species: sample.key, Grade: int64(i + 1), WeightG: grams}
			obj := s.buildFish27(fish, "", "", 5)
			capacity, resistance := f32At(obj, 5), f32At(obj, 6)
			if !(resistance >= 0 && resistance < 1) {
				t.Fatalf("%s %dg 抗疲劳系数无效 %g", sample.key, grams, resistance)
			}
			// 固定容量系数为 1，初始疲劳为 0。力量降至一半所需的累计受阻功。
			work := capacity * math.Sqrt(.5) / (5 * (1 - resistance))
			if !(capacity > prevCapacity && work > prevWork) || math.IsInf(work, 0) {
				t.Fatalf("%s %dg 加重后耐力未增加，容量 %g → %g，半力所需受阻功 %g → %g",
					sample.key, grams, prevCapacity, capacity, prevWork, work)
			}
			prevCapacity, prevWork = capacity, work
		}
	}
	t.Logf("渔获=%d 每种四档，耐力相邻对比=%d", len(samples), 3*len(samples))
}

// 只比较客户端搏鱼阶段能重复抽到的动作。排除初始咬钩阶段、
// 限次开场、水面和贴身特技，不能靠鱼重、拉力或模型名区分鱼种。
func TestFishManeuversAllSpecies(t *testing.T) {
	s, _ := newStaticRigTestServer(t)
	samples := fightSamples(t, s)

	profiles := map[string]string{}
	stages := map[uint32]int{}
	var passive, shortOnly []string
	for _, sample := range samples {
		key := sample.key
		plan, ok := speciesFightPlans[key]
		if !ok {
			t.Fatalf("%s 未配置独立动作", key)
		}
		fish := &RolledFish{FishGUID: newFishGUID(), Species: key, Grade: 2, WeightG: 1000, LengthM: 0.4, Force: 10}
		body := proto.Args524(proto.Guid("11111111111111111111111111111111"), s.buildFish27(fish, "", "", 5))
		raw, err := proto.EncodeValue(body, s.Table())
		if err != nil {
			t.Fatalf("%s 编码失败: %v", key, err)
		}
		decoded := decodeTreeValue(t, s, raw).ArgItem(1)
		if decoded == nil || decoded.TypeID != 27 {
			t.Fatalf("%s 缺少 14/14 的判鱼对象", key)
		}
		curves := decoded.Field(21).Val
		if curves == nil || curves.ArgCodeStr() != "27" || curves.ArgCount() == 0 {
			t.Fatalf("%s 缺少 14/14 的 27.f21 动作数组", key)
		}
		// 道具鱼会让客户端跳过常规搏鱼调度，即使动作表完整也不挣扎。
		if prop := decoded.Field(24).Val; prop == nil || prop.Kind != proto.KindNull {
			t.Fatalf("%s 错误设置了道具鱼标记", key)
		}
		var signature []string
		var opening uint32
		seen := map[uint32]bool{}
		var weight, active, short, swim float64
		for _, row := range curves.Items {
			if row.TypeID != 26 || len(row.Fields) != 19 {
				t.Fatalf("%s 动作行格式不符", key)
			}
			id := row.Fields[0].U32()
			if id < 300 {
				continue
			}
			switch id {
			case 300, 301, 302, 304, 305, 306, 309:
			default:
				t.Fatalf("%s 不能由客户端选择的动作 %d", key, id)
			}
			w, maxSec := f32At(row, 1), f32At(row, 3)
			for col := 1; col <= 14; col++ {
				if v := f32At(row, col); math.IsNaN(v) || math.IsInf(v, 0) {
					t.Fatalf("%s 动作 %d 的 f%d 非有限数", key, id, col)
				}
			}
			if w <= 0 || f32At(row, 8) <= 0 || f32At(row, 8) > f32At(row, 9) ||
				row.Fields[17].U32() > row.Fields[18].U32() {
				t.Fatalf("%s 动作 %d 的权重、张力或重复次数不合法", key, id)
			}
			// 贴身挣扎由客户端覆写时长，原始行时长为零。
			if id != 309 && (f32At(row, 2) <= 0 || f32At(row, 2) > maxSec ||
				f32At(row, 4) <= 0 || f32At(row, 4) > f32At(row, 5)) {
				t.Fatalf("%s 动作 %d 的时长或游速不合法", key, id)
			}
			priority, limit := row.Fields[15].U32(), row.Fields[16].U32()
			if priority != 0 || limit != 0 {
				if opening != 0 || priority != 100 || limit != 1 || row.Fields[18].U32() != 1 || maxSec > 1.5 {
					t.Fatalf("%s 开场必须短促且最多一次，动作 %d 优先级 %d 上限 %d", key, id, priority, limit)
				}
				opening = id
				continue
			}
			// 客户端排除的是正在执行的行。两条 301 仍能相互交替，绕过单行时限。
			if id == 301 && seen[id] {
				t.Errorf("%s 有多条 301，会造成连续顺线回游", key)
			}
			if !seen[id] {
				stages[id]++
				seen[id] = true
			}
			if id == 306 || id == 309 {
				continue
			}
			if id == 301 && (maxSec > 2.25 || row.Fields[18].U32() != 1) {
				t.Fatalf("%s 朝玩家回游时间过长或连续重复", key)
			}
			weight += w
			if id == 300 || id == 301 {
				swim += w
			}
			if id == 304 || id == 305 {
				active += w
			}
			if id == 302 && maxSec <= 1 {
				short += w
			}
			signature = append(signature, fmt.Sprintf("%d/%.3f/%.3f/%.3f/%.3f/%.3f", id, w, f32At(row, 2), maxSec, f32At(row, 4), f32At(row, 5)))
		}
		slices.Sort(signature)
		name := strings.Join(signature, ";")
		if other, exists := profiles[name]; exists {
			t.Errorf("%s 与 %s 共用常规水下动作", key, other)
		}
		profiles[name] = key
		if int(opening) != plan.opening || (opening != 0 && !seen[opening]) {
			t.Fatalf("%s 开场 %d 与配置不符或缺少可重复动作", key, opening)
		}
		if math.Abs(swim-plan.swim/100) > 1e-6 {
			t.Fatalf("%s 游动与回游的总权重 %g，期望 %g", key, swim, plan.swim/100)
		}
		if !seen[301] || !seen[302] || math.Abs(weight-1) > 1e-6 {
			t.Fatalf("%s 水下动作不完整或权重和异常 %f", key, weight)
		}
		if short/weight > .70 {
			shortOnly = append(shortOnly, key)
		}
		switch key {
		case "chlamys_isl", "dreissena", "freshwater_mussel", "mytilus_ed", "ostrea_ed":
			if seen[304] || seen[305] || seen[306] {
				t.Fatalf("%s 贝类不应主动横切、翻滚或甩头", key)
			}
		case "ed_crab", "rk_crab", "crawfish", "c_squid":
			if !seen[304] || seen[305] || seen[306] {
				t.Fatalf("%s 水下应能侧移，不应翻滚或甩头", key)
			}
		default:
			// 水层或钓组状态可能排除下潜和水面动作。客户端还会排除当前行，
			// 所以只剩 301/304/305 时，停掉任意一行后仍要能选到挣扎动作。
			if !seen[304] || !seen[305] {
				t.Fatalf("%s 缺少可重复的横切或翻滚", key)
			}
			if active/weight < .12 {
				passive = append(passive, key)
			}
		}
	}
	t.Logf("渔获=%d 独立水下动作组合=%d 各动作覆盖=%v 横切和翻滚权重不足12%%=%d 单秒短潜超过70%%=%d", len(samples), len(profiles), stages, len(passive), len(shortOnly))
	if len(passive) > 0 || len(shortOnly) > 0 {
		t.Errorf("挣扎动作不足: %v，过度依赖短潜: %v", passive, shortOnly)
	}
}

func TestFishManeuversIsolateBaseAndFixture(t *testing.T) {
	s, _ := newRigTestServer(t)
	_, base := s.fightCurveBaseFor("e.chub")
	original := slices.Clone(base)
	for _, key := range []string{"a_char", "beluga", "e.chub", "a_char"} {
		name, rows := s.fightCurvePoolFor(key)
		if name != key || len(rows) == 0 {
			t.Fatalf("%s 未命中独立动作池", key)
		}
		rows[0][8] = 0
		_, after := s.fightCurveBaseFor(key)
		if !slices.Equal(after, original) {
			t.Fatalf("%s 污染了共享的 e.chub 基准池", key)
		}
	}
	setBaitRuleTunable(t, s, "fight_curves_fixture", "1")
	for _, key := range []string{"n.pike", "a_char", "eel"} {
		curves := s.buildFightCurves(key, 10)
		if len(curves.Items) != 2 || curves.Items[0].Fields[0].U32() != 105 ||
			curves.Items[1].Fields[0].U32() != 301 || f32At(curves.Items[1], 1) != 348 {
			t.Fatalf("%s 改写了原始诊断对照报文", key)
		}
	}
}

// 不从 speciesFightPlans 生成期望值。即使所有配置仍然不同，也要能从
// 实际下发的常规动作辨认出横切型、翻滚型和持续下潜型的鱼。
func TestFishManeuversSpeciesTraits(t *testing.T) {
	s, _ := newRigTestServer(t)
	for _, tc := range []struct {
		key                   string
		opening, dominant     uint32
		minWeight, minSeconds float64
	}{
		{"thynnus_t", 304, 304, .35, 1.8},
		{"a_salmon", 304, 304, .30, 1.5},
		{"eel", 305, 305, .30, 1.5},
		{"beluga", 302, 302, .40, 5},
		{"zander", 302, 302, .30, 3},
	} {
		t.Run(tc.key, func(t *testing.T) {
			const pull = 100
			curves := s.buildFightCurves(tc.key, pull)
			var opening uint32
			longest := map[uint32]*proto.Value{}
			for _, row := range curves.Items {
				id := row.Fields[0].U32()
				if id != 302 && id != 304 && id != 305 {
					continue
				}
				if row.Fields[15].U32() > 0 {
					opening = id
					continue
				}
				// 同号短潜和强力下冲不计入持续下潜的权重。
				if prev := longest[id]; prev == nil || f32At(row, 3) > f32At(prev, 3) {
					longest[id] = row
				}
			}
			main := longest[tc.dominant]
			if opening != tc.opening || main == nil || f32At(main, 1) < tc.minWeight || f32At(main, 3) < tc.minSeconds {
				t.Fatalf("开场 %d 或主要动作 %d 的权重、时长不符", opening, tc.dominant)
			}
			for id, low := range map[uint32]float64{302: .75, 304: .70, 305: .50} {
				row := longest[id]
				if row == nil || f32At(row, 8) != low*pull || f32At(row, 9) != pull {
					t.Fatalf("动作 %d 缺失或张力区间偏离标定", id)
				}
				if id != tc.dominant && f32At(row, 1) >= f32At(main, 1) {
					t.Fatalf("动作 %d 的权重不应高于或等于主要动作 %d", id, tc.dominant)
				}
			}
		})
	}
}

// 只比较同一条鱼的下发参数。开场应先发力再收力，不能把常规的低速
// 持续下潜简单截短充当逃逸，也不能通过提高张力上限制造爆发。
func TestFishManeuversEscapeResponse(t *testing.T) {
	s, _ := newStaticRigTestServer(t)
	for _, sample := range fightSamples(t, s) {
		key := sample.key
		curves := s.buildFightCurves(key, 100)
		var first, regular *proto.Value
		var surface int
		for _, row := range curves.Items {
			id := row.Fields[0].U32()
			if key == "n.pike" && id == 306 {
				surface++
				if row.Fields[15].U32() != 0 || row.Fields[16].U32() != 0 ||
					f32At(row, 1) <= 0 || f32At(row, 2) != 12 || f32At(row, 3) != 24 {
					t.Error("狗鱼的洗鳃应可在近水面反复抽选，折算后单段为 0.12 至 0.24 秒")
				}
			}
			if id == 0 || int(id) != speciesFightPlans[key].opening {
				continue
			}
			if row.Fields[15].U32() != 0 {
				first = row
			} else if regular == nil || f32At(row, 5) < f32At(regular, 5) {
				// 同号的强力下冲可能更长。用游动参数上限辨认低速顶线。
				regular = row
			}
		}
		if key == "n.pike" && surface != 1 {
			t.Errorf("狗鱼洗鳃配置行数为 %d，期望 1", surface)
		}
		if speciesFightPlans[key].opening == freeStart {
			continue
		}
		if first == nil || regular == nil {
			t.Fatalf("%s 缺少相互对应的开场和常规动作", key)
		}
		if f32At(first, 6) <= f32At(first, 7) || f32At(first, 6) != f32At(regular, 7) ||
			f32At(first, 7) != f32At(regular, 6) || f32At(first, 4) <= f32At(regular, 4) ||
			f32At(first, 8) != f32At(regular, 8) || f32At(first, 9) != f32At(regular, 9) {
			t.Errorf("%s 开场缺少快速起动、逐步收力，或提高了张力上限", key)
		}
	}
}
