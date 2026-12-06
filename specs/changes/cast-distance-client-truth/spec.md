# 抛投距离以客户端 14/2 上报值为准

Status: in-progress

<!-- 状态取值：draft | ready | in-progress | done | cancelled -->

## Problem Statement

资格任务 5402「用竞赛竿抛投 30 米以上钓获 ≥10000 经验」在实机上无法完成。
判定逻辑本身正确，问题出在上游：玩家真实抛到 30 米以上，服务端记下来的却是 22.5 米。

实机证据（2026-12-05，客户端 4.0.25034）：Monster Match 440（60g Test）+ 30000 型杯，
站在岸边连抛七次，客户端上报 30.31~31.38m，服务端每次日志都是

```text
实际抛投请求 requested_m=30.79 max_m=22.52 power_ratio=1.367
抛投请求超满竿上限，按上限收口  capped_m=22.52
```

根因是 `hCast` 拿服务端模型（158.f1 = `castDistanceForRig`）去收口客户端上报的真值。
模型只是同一个物理量的估计，估计偏低时误差就变成玩家侧的真实损失——同一尾真实
远投被截成模型上限，`st.CastM` 永远够不到 30 米门槛。

同一成因在成就系统早有记录（`achievements_rules.go:maxAchievementCastM` 的注释）：
「不拿 actionMaxM 做上限：模型与客户端实测仍有偏差（requested_m=38.81 / max_m=20.75），
用它 clamp 会把已验证的成就误杀」。抛投侧一直没跟上这条结论。

## Solution

`st.CastM` 改为以客户端 14/2 上报值为唯一真源，服务端只做合法性校验：

- NaN / Inf / 负值 → 归零（视为未上报）；
- 超过 `maxCastDistanceM`（150m）→ 压到上限。

模型值 `actionMaxM` 仍写进诊断日志供对拍，但不参与收口与判定。轮管卡（153.f5）的
机械止线语义务必保留：它由客户端自行截停，服务端兜底不变。

`maxCastDistanceM` 取 150m 与成就系统 `maxAchievementCastM` 同值：既有锚点中最远的
鲤鱼竿重装实测也只有 135~146m，150m 足以拦住伪造值而不误伤真实远投。

## User Stories

1. 作为玩家，我用远投配置真实抛出 30 米以上时，资格 5402 的进度能正常计入，
   不再因为服务端模型低估而被截到 22.5 米。
2. 作为玩家，我拉红区（上报略高于模型上限）是正常玩法，不会因此少算距离，
   成就 1000-1004（30/45/60/80/100m）与本杆资格判定用同一个距离口径。
3. 作为管理员，客户端被改成上报 NaN / 负数 / 几百米时，这些值不会变成有效距离，
   也不会白拿成就阶梯。

## Implementation Decisions

- `internal/gameserver/handlers_game.go`：`hCast` 中删掉「带轮装配按 `actionMaxM`
  收口」这一支，换成 NaN/Inf/负值归零 + 超过 `maxCastDistanceM` 压到上限；
  轮管卡截停逻辑不变；成就事件继续用同一个 `castM`。
- `internal/gameserver/cast_distance.go`：新增常量 `maxCastDistanceM = 150.0`，
  与成就系统 `maxAchievementCastM` 对齐。`castDistanceForRig` 及其标称曲线不动——
  它仍是 14/1 的力度条量程（158.f1）与日志对拍的数据源。
- **不动线杯曲线 21..24 段**：`castSpoolSizeFactor` 保持既有值。上一版曾把
  21..24 沿 15..20 的斜率外推，但唯一实机锚点是 spool 17（落在未改动的 15..20 段），
  21..24 没有独立锚点，属未验证调参。本次改为采信客户端真值后，模型低估不再
  影响玩家，外推失去必要性，故撤回。
- 不改协议形状：14/2 的字段、14/1 的 158.f1 语义、成就事件结构均不变，只改取值口径。

## Testing Decisions

- 真实 `hCast` 路径（构造 14/2 报文）而不是只测常量：
  - `TestCastOverMaxRequestedFollowsClient`：1.3 倍、2.0 倍模型上限都被采信；
    超过物理上限的伪造值压到 `maxCastDistanceM`。
  - `TestCastOverMaxRequestedRejectsInvalidInput`：NaN 与负值归零。
  - `TestCastOverMaxRequestedCountsForAchievements`：走完整 14/2，再读
    `PlayerAchievementStates`，逐档断言 1000-1004 的解锁状态与本次采信距离一致。
  - `TestCastOverMaxRequestedInvalidInputDoesNotUnlockAchievements`：NaN / 负值
    / 超大伪造值同样逐档断言，确认非法输入不会白拿成就。
  - `TestCastOverMaxRequestedCountsForQualification`：走完整 14/2 后取采信距离，
    用资格规则 5402 的 `Counted` 断言「客户端上报的 30m+ 可计入」以及「29.9m 仍拒绝」。
    这是评审指出的覆盖缺口：此前新用例只读成就状态，资格侧没有断言。
  - `TestCastOverMaxRequestedInvalidInputQualificationBoundary`：锁定超大伪造值被钳到
    恰好 150m 时，资格侧距离条件仍成立、成就侧按开区间逐档判定，明确两侧不对称属预期。
  - `TestCastOverMaxRequestedAdvancesQualification5402`：端到端补链路。上面两条资格
    用例直接调 `Counted`，绕过了 `evaluateQualificationsTx` 的竿型闸门与经验门槛；
    这条走 `evaluateQualifications`，断言「手竿不计（限竞赛竿）」「9999 XP 不计」
    「竞赛竿 + 采信距离 + 20000 XP 达标」。
- 反向验证（把 `actionMaxM` 收口加回 `hCast`）时六条用例同时变红，含新增的端到端用例。
- 删除的旧用例说明：main 里那份 `TestCastOverMaxRequestedDoesNotUnlockAchievements`
  的前提是「红区不得解锁高于模型上限的成就阶梯」，该前提在新语义下已反转；
  它原有的正/负对照覆盖由 `TestCastOverMaxRequestedCountsForAchievements`
  与 `assertCastAchievements`（逐档断言 1000-1004）接手。
- 既有锚点用例（`TestCastOfficialULAnchor`、`TestCastCarpRigMatchesForumRange`、
  `TestCastMHAnchorRegression`、`TestAchievementCastDistanceTiers`）保持不变，
  它们测的是模型本身与成就规则，本次未改。
- 反向验证：把「按 `actionMaxM` 收口」加回 `hCast`，`TestCastOverMaxRequestedCountsForAchievements`
  立刻变红（实测 `客户端上报的 40.41 m 应被采信，实得 31.08`）。
- 期望值来源：实机上报值与既有官服锚点，不是从服务端代码反推。

## Out of Scope

- 线杯曲线 21..24 段的外推（缺独立锚点，已撤回，见 Implementation Decisions）。
- `castDistanceForRig` 标称曲线本身的重定标（沿用已有 spec `cast-distance-calibration`）。
- 轮管卡（153.f5）语义与其客户端贴卡行为。
- 实机回归：本次只有自动化验证，未再跑一次客户端远投。

## Further Notes

- `[事实]` 2026-12-05 实机七次连抛，客户端上报 30.31~31.38m，模型上限 22.52m，
  七次全部被截断；这是资格 5402 不可达的直接原因。
- `[事实]` 成就系统早已不用 `actionMaxM` 收口，注释记录了同型证据
  （requested_m=38.81 / max_m=20.75）。本次把抛投侧统一到同一口径。
- `[推断]` 模型低估主要来自非路亚族的标称指数与线杯分段，未逐项反解；
  采信客户端真值后这些偏差不再影响玩家判定，只影响 14/1 力度条与日志。
- 安全边界：改客户端可上报的 `castM` 上限是 150m，但**两条路径的后果不同**，
  必须分别看：
  - **成就 1000-1004**（`castOver`）是开区间 `m < castM < maxAchievementCastM`，
    改前就已有 150m 上限，本次不变；被钳到恰好 150 的伪造值落在区间外，一档都不解锁。
  - **资格 5402**（`qCastDistanceAtLeast(30)`）是下界判定 `CastM >= 30`，此前
    生效上限是模型值（`actionMaxM`，实机约 22.5m，等于物理上不可达）；本次改为
    客户端值后，距离条件**完全由客户端决定**（150 >= 30 恒成立）。
    它仍需钓到 ≥10000 XP 的鱼，所以不是无条件完成，但「抛够 30m」这一维确实
    不再有服务端独立校验。
  - 因此 `150` 这个恰好值在两条路径上判定相反：成就一档不解锁、资格距离条件满足。
    这是「下界判定 + 上界钳制」的必然结果，属有意行为，已由
    `TestCastOverMaxRequestedInvalidInputQualificationBoundary` 锁定。
- `[推断]` 若要给资格侧也加上界，正确做法是把 5402 改成区间判定（例如
  `30 <= castM < maxCastDistanceM`），但那会改动任务语义，超出本次范围。
