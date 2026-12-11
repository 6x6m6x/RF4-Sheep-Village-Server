# 嘬饵率与钩型几何解耦

Status: in-progress

## Problem Statement

嘬饵判定（首次抬竿被判成"鱼只嘬了饵、没吞钩"）的概率此前由钩型几何算出：`solid = .96 - .45*max(0, r-.8)` 再按 `r<.25` 乘 `0.55+1.8r` 并夹到 `[0.15, 0.96]`，其中 `r = 鱼重 / hookGapeG`、`hookGapeG = 8.0 × 钩体长度mm³ × 1.35`。这套公式把"钩太小"直接翻译成"高概率空竿"：

- 新手初始钩（号数 6、钩体长度 3.3mm，`8.0×3.3³≈287g`，乘过载系数后 `hookGapeG≈388g`）遇上 995g 鱼时 `r≈2.56`、`solid=0.166`，抬竿有 83.4% 被判嘬饵静默离场；遇上 1737g 时 85.0%。
- 同时 `hold` 又按同一几何扣一次脱钩率，3.3mm 钩 + 995g 鱼的综合失败率 91.5%（先 `1-solid` 判嘬饵，没判中再抽 `1-hold`）。
- 反过来 24mm 大钩遇 100g 小鱼 `r≈0.0007`，`solid` 被压到 0.529（嘬饵 47.1%），同样大批空竿。
- 站内鱼重分布里 500g~1kg 占 47.5%，手竿中位鱼重 860g，恰好整段落在新手钩的失败区。

本体规则里钩号只决定钩条强度与外观，没有"鱼嘴太大咬不住小钩"的判定（`internal/gameserver/gear_physics.go:472-478` 注释已自认该几何是假想模型）。嘬饵是鱼对饵料的试探行为，取决于饵型、水温、鱼种习性与摄食欲望，与钩号大小无关。

## Solution

1. **嘬饵率与钩型几何彻底解耦**：`solidP = 1 - hook_nibble_rate`，默认嘬饵率 4%，与鱼重、钩号、钩门容量都无关。型号级差异只走后台钩型档案的 `solid_scale`。
2. **保持率下限从 0.50 提到 0.75**：钩门塞不下更大的鱼嘴是几何事实，超载仍按 `hold = clamp(.98-.30*(r-1), .75, .98)` 下降，但主要后果交给钩条强度（`HookStrengthKg` 断件路径）表现成拉断/拉直，而不是静默脱钩。
3. **大小钩与大小鱼的匹配只留在发鱼端**：`hookSpawnCompatibility` 的 `r<0.25` 与 `r>1` 分支继续按钩型软匹配偏置档位权重——这是"这条鱼基本不来"，发生在鱼被推到玩家面前之前，不是空竿惩罚。
4. **`hold` 的同源闸门保留，`solidP` 退出该闸门**：`hold` 仍只在 `RolledFish.HookSpawnMatched` 为真时按几何下降，未筛选时固定 1；`solidP` 不再受此约束，否则默认配置（档位比例开启）下嘬饵开关会完全空转。
5. **嘬饵率可调**：新增 tunable `hook_nibble_rate`，范围 `0..1`，默认 `0.04`；后台"鱼口与规则 → 其它"页新增浮点输入框。置 0 即完全关闭嘬饵判定（与 `hook_nibble_enabled=0` 的区别是后者连开关都不算打开）。

## User Stories

1. 作为新手玩家，我用初始 3.3mm 钩钓到 500g~1kg 的主流鱼时，抬竿应当大概率中鱼，而不是八成空竿。
2. 作为管理员，我希望嘬饵率是一个独立可调的数值，能按服务器手感在 0%~100% 之间调，而不是被钩号几何锁死。
3. 作为玩家，我换大钩时应当更容易遇到大鱼、换小钩更容易遇到小鱼，但两种钩都不会因为"钩不对"而在抬竿瞬间被静默否决。
4. 边界：超容量鱼被拉直/拉断钩是可见的物理反馈；蓝冠天命鱼继续绕过全部钩型判定。

## Implementation Decisions

- `internal/gameserver/fish_hunt.go`：新增 `hookVacuousNibbleRate = .04` 与 `hookVacuousSolid`；`hookSolidHold` 拆成 `hookSolidHoldAt(solid, weightG, spec)`，只负责保持率；`solid` 参数由调用方给定。
- `internal/gameserver/fish_hunt.go`：新增 `(s *Server) hookSolidP() float64`，读 `hook_nibble_rate`（默认 4%），NaN/Inf 回退默认值，结果夹到 `[0,1]`。
- `internal/gameserver/fish_hunt.go`：`applyHookBiteQuality` 改为 `solid, hold := hookSolidHoldAt(s.hookSolidP(), f.WeightG, spec)`；`if !f.HookSpawnMatched { hold = 1 }`（不再清 solid）。
- `internal/gameserver/fish_hunt.go`：`hookSolidHold` 的保持率下限 `.50` → `.75`。
- `internal/admin/api.go`：`hook_nibble_rate` 走浮点校验 `[0,1]`，越界返回 `admin.api.hook_nibble_rate_range`。
- `internal/admin/web/app/pages/rules.js`：在"钩型与咬口"分组内、`hook_spawn_match_strength` 之后新增 `hook_nibble_rate` 浮点行（min 0、max 1、默认 0.04）。
- 文案：`internal/admin/web/app/locales/{zh,en,ru,ja,fr}.json` 改写 `admin.rules.close_4`、`admin.m3.t001`、`admin.hooks.hook_2`，新增 `admin.rules.hook_nibble_rate`、`admin.rules.hook_nibble_rate_help`、`admin.api.hook_nibble_rate_range`；`locales.data.js` 由 `tools/gen_admin_i18n.py` 重新生成，不手改。
- 数据与迁移：只写现有 `tunables` 键值表，无表结构变更。已有服务器未配置该键时按 4% 生效。
- 兼容：无客户端协议变化；`hookSolidHold` 对外签名不变（内部转调 `hookSolidHoldAt`），钩型档案的 `solid_scale`/`hold_scale`/两个 floor 字段语义不变。

## Testing Decisions

- `TestHookNibbleRateIndependentOfHookGeometry`：3.3mm 与 24mm 两种钩、`HookSpawnMatched` 真/假四种组合各抽 4000 次，嘬饵率必须都落在 4%±1.5%。
- `TestHookNibbleRateTunable`：`hook_nibble_rate=0` 必须零嘬饵；`=0.30` 实测落在 0.30±0.03。
- `TestHookSolidPRejectsNonFiniteRate`：`hook_nibble_rate` 为 NaN/±Inf 时必须回退到默认基线 `hookVacuousSolid`，越界值被夹到 `[0,1]` 两端。守卫若被移除，`+Inf` 会得到 `0.0000`、`-Inf` 会得到 `1.0000`——即整条嘬饵判定反转或彻底失效。
- `TestHookNibbleRateAPI`（`internal/admin`）：后台保存接口对 `-0.1`/`1.1`/`NaN`/`Inf`/空串一律 400，合法值 `0`/`0.04`/`1` 保存成功并推送 `reload_tunables`，与同页 `hook_spawn_match_strength` 的校验口径一致。
- `TestDisabledNibbleStillVetoesOnHookRetention`：`hook_nibble_enabled=0`、`HookSpawnMatched=true`、`HookHoldP=1e-9` 时，真实 14/11 仍须走保持率否决并重排，锁住“关闭开关不等于完全不会空竿”的后台文案语义。
- `TestHookQualityPrefersDifferentFishSizes`：保留大小钩 `hookScore` 排序；新增断言 `hookSolidHold` 的 solid 恒为基线、`hold` 落在 `[0.75,1)`、发鱼端 `hookSpawnCompatibility` 仍显著区分大小钩。
- `TestStrikeHookGateEndToEnd`：四个子用例走完整 14/11——档位比例开启未筛选、保底奖杯跳过筛选、软匹配生效（三者都必须挂上鱼且 `BiteQuality=solid`），以及嘬饵率置 1 时必须判 `nibble` 且不挂鱼。
- `TestHookRetentionGatedBySpawnMatch`：未筛选时 `HookHoldP=1`；软匹配生效后 995g+3.3mm 的保持率必须掉到 0.75（新下限）而不是 0.511。
- 回滚后变红：删掉 `hookSolidP()` 改用固定 `hookVacuousSolid` 后 `TestHookNibbleRateTunable` 红；把 `solid` 重新按 `r` 压回 `hookSolidHoldAt` 后 `TestHookNibbleRateIndependentOfHookGeometry` 与 `TestStrikeHookGateEndToEnd` 红；删掉 `hookSolidP()` 里的 NaN/Inf 守卫后 `TestHookSolidPRejectsNonFiniteRate` 红。

## 放松约束声明

本 spec **放松了 `specs/capabilities/bite-and-bait.md` 的一条现有 ❌**，按 `CLAUDE.md`
元规则（「放松现有红线或门禁的改动，需维护者 + 至少一名相关领域核心贡献者确认」）
需要在合入前取得双确认，记录如下。

- 被放松的旧 ❌（本次改动前位于该文件第 5 节）：「❌ 顺手改 `hookSolidHold` 的绝对
  概率曲线来"修"这个不一致 → 钩型档案里配的咬口/保持倍率与
  `over_capacity_hold_floor` 一起失真，失去可回退性」。
- 本 PR 做的正是这条 ❌ 所禁止的事：把 `solidP` 从"鱼重 / 钩门容量"的几何抽样改成
  与钩型无关的固定基线（默认 4%）。
- 放松的理由与代价：旧曲线把小钩翻译成"八成空竿"，而钩号在官方本体里只决定钩条强度
  与外观；代价是钩型档案 `solid_scale` 从此直接乘在固定基线上，旧的"按钩号自动变严"
  不再存在，改回旧行为只能靠改代码（`hookSolidHold` 薄壳已保留原签名，回退时把
  `hookSolidHoldAt` 的 `solid` 参数重新按 `r` 计算即可）。
- 确认记录（2026-12-06）：
  - 维护者 `glance522`（仓库 admin）在当前审查对话中明确要求完成剩余修复并合入 PR #693。
  - `HelloWorldwangjiacheng` 的审查 `6210776949` 独立复算了旧/新概率与回滚测试，
    确认核心改动论证成立；其提出的其余阻塞项已由本 revision 处理。
  - 上述记录构成本次放松约束的维护者与领域复核证据；若维护者要求更换复核人，应在
    合入前替换本条记录，而不是继续沿用默认契约。

## Out of Scope

- 不改客户端协议、14/15 推送语义与 14/9/14/11 判定流程。
- 不改发鱼端 `hookSpawnCompatibility` 的公式与 `hook_spawn_match_strength` 的档位权重逻辑。
- 不改钩条强度断件路径（`gear_damage.go` 的 `part:"hook"` 候选）。
- 不重新标定钩型档案 `hook_bite_profile` 的现有倍率字段与默认值（线上 1141 行全部为 1.0）。

## Further Notes

- `[事实]` `hookGapeG = clamp(8.0 × 钩体长度mm³, 50, 2_000_000) × 1.35`；3.3mm → 容量 287g / 钩门 388g，5.5mm → 1331g / 1797g，10mm → 8000g / 10800g。
- `[事实]` 旧公式在 3.3mm 钩上的嘬饵率：100g→4%、300g→4%、500g→26%、995g→83%、1737g→85%；同一尾 995g 鱼另抽保持率后综合失败 91.5%。
- `[事实]` 站内 7315 条发鱼记录中 500g~1kg 占 47.5%，手竿 n=193 的 P50 为 860g。
- `[事实]` 本体规则里钩号只决定强度与外观，`gear_physics.go` 注释自认"鱼嘴太大咬不住小钩"是假想模型、默认关闭。
- `[假设]` 4% 的默认嘬饵率与玩家"偶尔空一竿"的手感一致；若服务器想更严厉，可由管理员上调 `hook_nibble_rate`，不需要改代码。
- `[假设]` 保持率下限取 0.75：超容量鱼仍有可见的跑鱼率，但不会把"钩太小"变成主要失败原因。该值没有官方对照样本，是按"超载后果应由断钩/拉直承担"定的手感下限。
- `[事实]` `hookSolidHoldAt` 的 `weightG <= 0 || !spec.HookPresent` 与 `gape <= 0` 早退分支
  返回 `hold = 1.0`（旧实现返回 0.98）、`solid` 为调用方传入的基线（旧实现返回 0.98）。
  这两条分支在钓组有钩且 `weightG > 0` 时不可达，属防御性早退；取值变化不影响任何
  现有路径，记录在此以备查。
- `[事实]` `over_capacity_hold_floor` 只做"抬高"（`internal/gameserver/hook_profiles.go:130-132`
  的 `if hold < p.OverCapacityHoldFloor { hold = p.OverCapacityHoldFloor }`）。保持倍率为
  出厂值 1 时基础保持率现在恒 ≥ 0.75，因此该档案值 < 0.75 时不再产生效果（倍率小于 1
  时基础值可低于 0.75，下限仍可用），后台说明已同步改为「出厂保持倍率为 1 时基础下限
  已是 0.75，低于 0.75 的值因此不生效；0 表示不启用」。
