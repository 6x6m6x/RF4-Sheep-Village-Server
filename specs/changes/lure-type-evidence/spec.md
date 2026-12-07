# 拟饵针对性：单品证据稀疏时按饵型兜底，饵属性链独立成层

Status: done

<!-- 状态取值：draft | ready | in-progress | done | cancelled
     完成时原地改这里，不要归档、不要搬家、不要另开第二份。 -->

## Problem Statement

路亚的「换饵」在这套判鱼模型里几乎不产生区别，玩家体感是「不管换哪款饵，出
的鱼都一样」。逐层量化后归因如下（[事实]，官方渔获数据 + 代码静态分析）：

- **单品证据分布极度偏斜**：全库 3178 款拟饵，`rf4records_catch` 里能归到具体 item
  的 (鱼, 饵) 组合 27306 组，但绝大多数单品只有个位数纪录。廓里湖 24 种鱼里，同一
  支竿换三款亮片，存活鱼种分别是 14 / 6 / 5 种——差异**全部来自「是否被长尾闸踢出
  池」**，与饵本身属性无关。
- **长尾闸只看单品**：某款饵在该鱼上的官方占比 <`bait_share_tail`(0.2%) 或样本
  不足 `bait_share_min_count`(5) 时直接 `continue` 出池。同一型别的其它饵已经有
  几百条证据，也救不回来。
- **饵属性链被指数折平**：`fishLureWeight` 作为 `fishBiteEnvironmentWeight` 的第 13
  个加权因子，与另外 12 个因子一起走 `math.Pow(v, 0.35)`。抽样 22 款拟饵的属性链
  原始值域只有 1.001~1.271，折平后只剩 1.000~1.088——**9% 的差异**。
- **颜色对 94% 的饵失效**：`lureColorFamily` 按饵名分词识别颜色，全库只有 5.6% 的
  拟饵名字里带颜色词（`Spiker #2 018`、`Brilliance Colorado 1/4 oz 002` 都没有），
  其余全部 `ColorKnown=false` → `colorWeight` 恒为 1.0。
- **档位内是常数**：食性证据四档里，中档恒 `0.35×`、尾档恒 `0.18×`，同一档位内
  A 饵与 B 饵拿到完全相同的分。满档的 `±15%` 波动来自 FNV 哈希，是伪随机不是偏好。

玩家侧后果：路亚只剩"能出哪些鱼"这一层差别，饵与鱼之间的匹配感（同型饵的取舍、
颜色与金属反光在清水/浑水的表现）完全不成立；换一套亮片就从多鱼种变成只剩掠食鱼。

## Solution

两处改动，都只动拟饵路径，手竿/浮钓/底钓/海钓不受影响：

1. **长尾闸为拟饵加一级饵型兜底**：单品证据不足时不直接出池，改看「这款饵所属的
   LureType 在这条鱼上的官方占比」；≥1% 说明这条鱼确实吃这类饵，保留在中档
   （`0.35×`），<1% 仍按原口径出池。
2. **饵属性链独立成层**：`fishLureWeight` 从 13 个因子中移出，改为生态权重末尾
   单独相乘、指数 1.0，让 1.27 倍的饵差真实传导；颜色未知时按饵型给默认色系，
   不再一律回到中性。

两处都是「救回本来就该能咬的鱼」与「让饵差真的算数」，不引入新道具数据、不改协议。

## User Stories

1. 作为路亚玩家，我希望换一款同型的亮片不会把整片水域的鱼种砍掉一半，以便选饵是在
   挑目标鱼而不是在赌哪款饵有官方纪录。
2. 作为路亚玩家，我希望同一型别里更重/更亮的饵对相应鱼种更有吸引力，以便饵重、
   尺寸、反光是有意义的取舍。
3. 作为路亚玩家，我希望在清水里用银亮色、浑水里用暗色能看出区别，以便颜色不是摆设。
4. 作为钓场运营者，我希望普通拟饵不会把草鱼、欧鳊这类非路亚鱼种刷出来，以便
   饵型兜底不能变成"什么都能钓"。
5. 边界：没有任何同型证据的饵仍要出池；天然饵（category 27）与吸引成分
   （LureType=17 的彩珠）不参与饵型兜底；数据未就绪时保守按原口径出池。

## Implementation Decisions

### 1. 饵型证据缓存（`internal/gameserver/fishing_bait_rules.go`、`server.go`）

- `Server` 新增 `rf4LureTypeShare map[string]map[int64]float64`，含义「每条鱼对每类
  拟饵的官方渔获占比 0~100」，与 `rf4ShareCache` 同锁（`rf4ShareMu`）、同 TTL
  （`rf4ShareTTL = 30 分钟`）。
- 聚合放在既有的 `loadRf4Share()` 里，不新增后台任务：
  - 单品聚合的 SQL 从 `GROUP BY fish_key,bait_id HAVING count(*)>=?` 改为**不带
    HAVING 的全量聚合**，`bait_share_min_count` 的过滤移到 Go 侧。原因：HAVING 会把
    窗口里只剩幸存饵，饵型证据就没法按该鱼全部渔获归组。改动后单品占比的分子分母
    与原口径逐位一致（分母是 `totals[fk]`，分子只放行 `cnt >= minCnt` 的行）。
  - 新增 `loadLureTypeIndex(ctx)` 建 `拟饵 item_id -> LureType` 反查表
    （`SELECT item_id, attrs_json FROM item_def WHERE category=17 AND item_id<>''`，
    取 `attrs.mbemakijdeh`）。
  - 同一轮游标里按 `linkTypes[bid]` 累加 `100*cnt/allTotals[fk]` 进 `typeCache`。
    分母用该鱼全部渔获，与鱼种级拟饵占比同口径。
- 新增 `rf4LureTypeShareOf(fishKey, lureType) float64`：未就绪返回 -1 并触发一次
  异步加载，语义与 `rf4BaitSample` / `rf4LureShareOf` 一致。
- 新增 `lureTypeEvidenceKeeps(ctx, fishKey, b)`：非 `catLure`、`lureType<=0`、
  `lureType==lureTypeAttraction(17)` 一律 false（保守失败）；否则判定
  `rf4LureTypeShareOf(...) >= 1`。1% 与鱼种级拟饵门的 `ls < 1 → 出池` 同口径。

### 2. 长尾闸接线（`filterFishBaitSet`）

- 原：`if grading && shareKnown && share < tail && !baitExemptFromTailGate(...) && total >= baitTailMinFishSamples { continue }`
- 新：命中长尾闸时不立刻 `continue`，先问 `b.category == catLure && s.lureTypeEvidenceKeeps(...)`；
  命中则保留并把 `scoreFloor` 置为 `maxBaitPreference*0.35`（中档），否则仍 `continue`。
- 新增循环内变量 `scoreFloor`（每条鱼每次判鱼重置）。打分块前置分支：
  `scoreFloor > 0` 时，只有 `full && allowed`（白名单点满）才给满档，其余一律
  `score = scoreFloor`。即**饵型证据最多把饵救回到中档，不能顶到满档**——满档仍然
  只认单品级证据或规则点名。
- 规则显式点名（`baitExemptFromTailGate`）与轮换组行为不变。

### 3. 饵属性链独立成层（`internal/gameserver/fish_ecology.go`）

- `fishBiteEnvironmentWeight` 的 `factors` 里移出 `fishLureWeight` 一项。
- 函数末尾单独相乘：
  `factor *= clampFloat(lure, .28, 1.75)`，`lure < 1` 时按既有 `skill.LureTolerance`
  向 1 靠拢（与因子循环里的容差处理同式），`clampFloat` 区间沿用 `fishLureWeight`
  自己的返回值域。
- 其余 13 个因子、`.35` 指数、`i==0` 的 `.05/.60` 特例全部不动。
- 无拟饵装配时 `fishLureWeight` 返回 1，乘法是恒等，手竿路径逐位不变。

### 4. 颜色按饵型兜底（`internal/gameserver/fish_bite_environment.go`）

- `fishLureWeight` 里 `lure.ColorKnown == false` 时用 `lureTypeDefaultColor(lure.Type)`
  取默认色系，`colorWeight = .75 + .25*w`（w 是该色系在这条鱼 `color_json` 里的偏好，
  w<=0 或色系为空时仍回到 1.0）。
  - 系数 `.75 + .25w` 而不是直接用 `w`：饵名没写颜色本身就是不确定性，兜底只该
    表达"这一型饵通常是什么色"，不该像真读到颜色那样满额生效。
- `lureTypeDefaultColor` 映射（按各型饵的官方产品构成）：`spinner/spoon/spinnerbait/
  pilker → silver`；`foam/tube/soft_eel/octopus/shrimp/worm/jig_head → natural`；
  `crank/jerkbait/stickbait/monojig/jig → gold`；`popper/surface → bright`；
  `fly → dark`；其余返回空串。
- `ColorKnown == true` 的路径完全不变。

### 5. 回滚与兼容

- 无表结构变更、无协议变更、无新增 tunable。
- 回滚 ①＝把长尾闸内层改回直接 `continue`；回滚 ②＝把 `fishLureWeight` 放回 factors
  列表；回滚 ③＝删掉 `else if` 颜色兜底分支。三处都是纯代码字面量，行为开关一律
  不设（与仓库既有约定一致：实机发现问题就改代码，不留运行时后门）。
- 数据未就绪（首次启动、TTL 刷新中、查询失败）时 `rf4LureTypeShareOf` 返回 -1，
  饵型兜底不放行，行为与本方案之前完全一致——上线首 30 秒不会有行为突变。

## Testing Decisions

接缝选在纯函数与既有测试基建上，期望值取代码可手算的口径，不用同码复算：

- **`internal/gameserver/lure_type_evidence_test.go`**（新）
  - `TestLureTypeEvidenceKeepsSparseSingleLure`：spinner 型证据充足、单品只 1 条 →
    断言饵型占比 ≥50%、另一个型别返回 -1、单品强证据满分（>1）、救回档
    ≈`maxBaitPreference*0.35`(0.60375)、满档 > 救回档。
  - `TestLureTypeEvidenceRejectsUnknownType`：crank / foam 在该鱼上零同型证据 →
    权重必须为 0（仍被长尾闸踢出池）。
  - `TestLureTypeEvidenceScopeExcludesNaturalBait`：`category=27` 与
    `lureType=lureTypeAttraction` 都不得走饵型兜底。
- **`internal/gameserver/lure_weight_layer_test.go`**（新）
  - `TestFishLureWeightNotFlattenedByEcologyExponent`：真实 SQLite + 生态档案，
    3g 与 42g 同型饵的 `fishLureWeight` 原始比值 1.109，`fishBiteEnvironmentWeight`
    的合成比值必须与之相差 ≤3%。折平时合成比值退化为 1.000。
  - `TestLureTypeDefaultColorFallback`：15 种 typeName 的默认色系映射；颜色未知时
    两款颜色偏好相反的鱼（`{"silver":1.45}` vs `{"silver":0.55}`）必须拿到不同权重。
- **既有测试不得回归**：`TestBaitEvidenceThresholdGrading`
  （`bait_evidence_threshold_test.go`）覆盖四档与长尾闸，是本改动的直接上游约束；
  `TestLureLightColorAndSkillAffectBiteWeight`（`fish_bite_environment_test.go`）
  覆盖颜色已知路径。
- **回滚变红（两处）**：
  - 把 `if !(b.category == catLure && s.lureTypeEvidenceKeeps(...))` 改成 `if true {`
    → `TestLureTypeEvidenceKeepsSparseSingleLure` 报
    `饵型救回应固定中档 0.603750，得到 0.000000`。
  - 把末尾 `if lure := s.fishLureWeight(...)` 改成 `if false && lure > 0`
    → `TestFishLureWeightNotFlattenedByEcologyExponent` 报
    `饵间差异被折平: 原始比值=1.109425 合成比值=1.000000`。
- **存储层**：`loadRf4Share` 的改动只影响聚合 SQL 形状，由上述用例的
  `s.loadRf4Share()` 同步预热路径覆盖；需保证既有 `bait_share_min_count` 语义不变
  （`TestBaitEvidenceThresholdGrading` 用 1 条纪录验证尾档时依赖它）。

## Out of Scope

- 档位内的"档内差异"（中档/尾档仍是常数 0.35/0.18 倍）。把档内也做连续化需要
  先定义"饵-鱼匹配度"这一新概念，与本次"让现有属性真的算数"是两件事。
- 满档的哈希抖动（满档 `1.0 + 0.5*variation`）。置零后饵间差异几乎不变，
  它是伪随机噪声而非偏好，本次不动。
- 颜色数据补全（给 3178 款饵补 `color` 字段）。需要外部数据源，不在本方案。
- `DiveDepthM` 的赋值链（全仓库只读不写，真实泳深永不生效）。独立问题。
- `fish_weight_override` 的档位生成口径（`tools/build_fish_weights.py` 三表未先
  归一就合并原始行数）。属鱼种出鱼率问题，与饵的针对性正交，另案处理。
- 海钓（rig 50~60）与拟饵吸引力成分（LureType=17）。

## Further Notes

证据分级（`docs/agents/domain.md`）：

- [事实] 廓里湖同一支竿换三款亮片，存活鱼种 14 / 6 / 5 种（按 `filterFishBaitSet`
  逐条复算）；把满档哈希置 0 后饵间 TVD 只变 0.1~0.3 → 差异来自"是否被踢出池"。
- [事实] 22 款拟饵属性链原始值域 1.001~1.271；`^0.35` 后 1.000~1.088。
- [事实] 3178 款拟饵里颜色可识别 178 款（5.6%）、Glow 54 款（1.7%）、Sound 129 款
  （4.1%）；`item_def.attrs_json` 的 22 个键里没有颜色字段。
- [事实] 长尾闸代码路径 `fishing_bait_rules.go` `filterFishBaitSet`，阈值
  `bait_share_tail` 默认 0.2、`baitTailMinFishSamples` 100、`bait_share_min_count` 5。
- [推断] 饵型占比 ≥1% 作为"这条鱼吃这类饵"的门槛：与鱼种级拟饵门的既有 1% 同口径，
  未单独标定；若实机发现救回过宽（非路亚鱼种被带出），先抬这个门槛而不是回滚。
- [事实] 改动只走 `bait_category==17` 分支，天然饵与吸引成分显式排除。
