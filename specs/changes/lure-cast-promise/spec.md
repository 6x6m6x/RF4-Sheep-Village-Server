# 路亚每杆出鱼率做成整杆承诺（lure-cast-promise）

Status: done

## Problem Statement

路亚没有「每杆出鱼率」这个口径：一杆在水里可以反复出鱼——`emptyWeatherBiteLocked`
写明空轮只消耗一次咬钩机会、不消耗这一杆——后台也没有对应旋钮。要控制「抛多少杆出
多少鱼」就只能新加一道骰子。

但只加**第一道**骰子会名不副实：掷中之后还要连续过关（[事实]，代码静态分析）：

- `onRodBiteTimerTicket`（`internal/gameserver/fishing.go`）在
  `fish_bait_rules_enabled` 或 `fish_weather_enabled` 打开时把整杆开口率
  `math.Min(.95, probability)` 硬截到 95%，再照常掷一次；
- `rollFishForRig`（`internal/gameserver/fishing.go`）选出候选鱼后又掷一次逐鱼吃口
  骰 `acceptHappyHourBite(fishingBaitInterest(interest, bonus), weatherFishActivity)`，
  未命中直接 `return nil` 整杆作废。食性中级档的 `interest` 是常数
  `maxBaitPreference × 0.35 / maxBaitPreference = 0.35`，再乘天气活动度，该图加权
  平均接受率只有 0.34。

三层串联后，写 95 的实际单杆出鱼率约 0.95 × 0.95 × 0.34 ≈ 0.31。新的旋钮一旦
落地就带着这个语义，等于埋一个「填多少都不准」的坑，所以必须做成整杆承诺。

## Solution

把 `lure_cast_hit_percent` 定义成**整杆出鱼率的承诺**，而不是第一层骰子的系数：

1. 抛投时（`scheduleBiteState`）先掷一次本杆有无鱼，掷空整杆作废。
2. 掷中后，`fishRollContext.lurePromised` 置位并一路带到判鱼链：
   - `onRodBiteTimerTicket` 的整杆开口率不再否决该杆；
   - `rollFishForRig` 的逐鱼吃口骰不再否决该杆；
   - 候选鱼被环境因素（鱼群散布归零、窝料压制、生态权重）剔空时，用保底口径
     （`pityEnv`）放宽重判一次，仍按原鱼种权重抽签。
3. 关闭（值 0）时完全走旧口径，`lurePromised` 恒 false，逐位不变。

鱼种层面的硬约束（食性硬门 G1、禁饵、区域独占名册）不放宽——那些是「这条鱼不该被
这款饵钓到」的语义，不属于「这一杆有没有鱼」。

## User Stories

- 作为服主，我把「路亚每杆出鱼率」写成 95，就期望 10 杆里 9 杆上鱼；不再需要用三层
  概率相乘去反推该填多少。
- 作为玩家，我在路亚抛投后收线，不会出现「掷中了却因为鱼不愿意开口而整杆空掉」这种
  无法感知的失败。
- 作为维护者，我关闭这个旋钮后，判鱼链与改动前逐位一致。

## Implementation Decisions

- 承诺只作用于淡水路亚索饵族（`rigTypeLureFamily && !marineRigType`），与既有
  `lureOneCastMode` 同一判定，不扩展到海钓铁板与手竿。
- `lurePromised` 随 `fishRollContext` 值拷贝传播，与 `pityEnv` / `paceOn` 同一模式，
  不改存档格式、不加全局状态。
- 逐鱼吃口骰本身保留：`lurePromised` 为 false 的路径（手竿、底钓、海钓、以及旋钮关闭
  时的全部钓法）照旧走接受骰，天气与欢乐时光的相对差异不受影响。
- 空的候选池放宽只放宽环境类因素，食性硬门与禁饵不放宽（与既有
  `bite_gate_pity_rounds` 保底杂口同一原则）。
- 判鱼链里三处 `return nil` 补上 `markEmpty` 空因（逐鱼吃口骰未过 / 生态窝料权重归零），
  免得后台日志继续落进兜底文案「概率/权重全零」，掩盖真实原因。

## Testing Decisions

- `internal/gameserver/lure_promised_bite_test.go`：同一随机值（0.99）下，未承诺时被
  接受骰拒绝、`lurePromised` 时给口——证明承诺不再被下游骰子否决。
- 既有 `internal/gameserver/lure_one_cast_test.go` 继续覆盖旋钮折算与作用域，保证只影响
  淡水路亚、关闭即旧口径。
- 回滚后应变红：把 `!c.lurePromised` 从接受骰判断里去掉，
  `TestLurePromisedBiteSkipsAcceptanceRoll` 立即失败；恢复后绿。
- 实机验证：部署后用同一支路亚竿连续抛投，日志中「路亚一杆一口保底出鱼」与
  「逐鱼吃口骰未过」的出现频次应显著变化，单杆出鱼率贴近旋钮设定值。

## Out of Scope

- 不改整杆开口率的来源（`bite_probability`、海钓水层分摊、窝料死窝闸门）——它们仍然
  作用于非承诺路径与掷空后的重排。
- 不调整 `maxBaitPreference` 档位常数、不改食性分级阈值，饵的针对性沿用
  `lure-type-evidence` 方案。
- 不改客户端提示文案，玩家侧没有任何新增提示。
