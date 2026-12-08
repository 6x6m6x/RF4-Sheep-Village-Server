# 接入统计页四张生涯计数卡（断竿/断轮/参赛/获胜）

Status: done

## Problem Statement

玩家信息「统计」页顶部有五张生涯计数卡，只有「完成咖啡订购」有数字，另外四张恒为 0：

- 损坏的钓竿
- 损坏的渔轮
- 已参加赛事
- 已赢赛事

根因是档案 307.f13（322 `kkmhfbeldpg`）只填了 f5，f2/f3/f6/f7 一直没有数据源。

## Solution

把四张卡接到 `player_counters` 的权威计数器上，并补齐参赛/获胜的埋点。四张卡都**只读计数器、不数业务表行**，因为业务行会被删除，数出来的是「当前还剩多少」，会让生涯计数往回掉。

## User Stories

1. 作为玩家，我希望统计页的断竿/断轮/参赛/获胜四张卡显示真实累计值，而不是恒 0。
2. 边界：退出竞赛、被踢、整场清理之后，参赛与获胜计数**不回退**。
3. 边界：重复上报 6/7 报名（重连重发）不会把参赛次数刷高。
4. 边界：同一场竞赛反复读取 6/3 不会把冠军数重复累加，结果写入失败后可以安全重试。
5. 边界：计数表不可用时四张卡按 0 下发，档案其它字段照常，不崩。

## Implementation Decisions

### 四张卡的数据源

| 卡 | 322 字段 | 数据源 |
|---|---|---|
| 损坏的钓竿 | f2 | `player_counters.rod_breaks` |
| 损坏的渔轮 | f3 | `player_counters.reel_breaks` |
| 已参加赛事 | f6 | `player_counters.competitions_joined` |
| 已赢赛事 | f7 | `player_counters.competitions_won` |

### 为什么断竿断轮不数 `item_damage_log`

`item_damage_log.reel_overload` 同时记录**摩擦片磨穿**，而摩擦片每次钓鱼都可能磨薄一点。按日志行数统计会把每次普通磨损当成「坏了一个轮」，数字会疯涨。`reel_breaks` / `rod_breaks` 计数器只在耐久真被拉到 0 时加一，才是准确口径。

### 为什么参赛/获胜不数业务表行（本次修复的核心）

上一版实现用：

```sql
SELECT COUNT(*) FROM competition_member WHERE uid=?
SELECT COUNT(*) FROM competition_result WHERE uid=? AND rank=1
```

但这两张表的行是**会被删除**的：

- `LeaveCompetition`（`internal/store/repos_competition.go`）在报名阶段退出时 `DELETE FROM competition_member`；队长退出还需转移 owner；只剩一人时连带删竞赛与成绩。
- `KickCompetitionMember` 同样删成员行。
- `SaveCompetitionResults` 是**先 `DELETE` 该 comp_id 全部行再重插**。

于是「按行数数」实际数的是「当前仍在报名中的场次 / 当前仍保留结果记录的冠军场次」，玩家退出竞赛后参赛数会从 1 掉回 0。生涯计数卡必须单调不减，这与卡片语义直接冲突。

修复方式：

- 参赛：`hCompetitionJoin`（6/7）在 `JoinCompetition` 返回 `joined=true` 时，以
  `competition_join_counted:<uid>:<comp_id>` 做一次性标记，并在同一事务中累加
  `competitions_joined`。重复报名、退出后重报同一场都不会刷高；真正报名不同场次才 +1。
- 获胜：`SaveCompetitionResultsOnce` 在同一事务中完成
  `competition_results_saved:<comp_id>` 标记、结果行覆盖和 `rank=1` 的
  `competitions_won` 累加。结果写失败时标记与计数一起回滚，下一轮 6/3 可安全重试；
  重复读取仍刷新结果行，但不会重复累计冠军。

### 失败降级

- `careerStatCards` 任一项查询失败按 0，不阻塞档案下发。
- 参赛计数事务失败只记日志，不回滚已完成的报名；后续重报不会误判为首次，因此可能少计但不会多计。
- 结算标记/计数表不可用时，6/3 降级为只调用普通结果保存：成绩必须保住，冠军计数宁可漏计也不重复。

### 数据与迁移

无表结构变更、无迁移。新用到的 `competitions_joined` / `competitions_won` 是 `player_counters` 里新增的键，老档缺键时读作 0（`playerCounter` 用 `COALESCE(value,0)`），无需回填。

## Testing Decisions

- 单测（真实 SQLite + `BuildProfile307` 接缝）：`internal/gameserver/profile_career_cards_test.go`
  - 正常取值：断竿 2 / 断轮 1 / 参赛 2 / 获胜 1。
  - 口径隔离：塞 5 条 `reel_overload` 日志但 `reel_breaks=1`，若实现退化成数日志会得到 5 并失败；业务表故意放与计数器不同的值（成员 2 行、`rank=1` 成绩 2 行），若退化成数行会与期望不符。
  - **单调性**：`TestCareerCountersSurviveCompetitionRowDeletion` 先计数再删 `competition_member` / `competition_result` 行，断言参赛与获胜不回退。
  - 失败路径：删掉 `player_counters` 等表，档案仍下发、四张卡为 0。
- 行为（24/18 他人资料）：`profile_stats_2418_test.go` 给被查看玩家与会话玩家写**不同**计数器值，断言 f2/f3/f6/f7 取的是**被查看玩家**的值，排除「取会话玩家」与「固定 0」两种错误。
- 行为（6/7 去重）：`TestCareerJoinCounterCountsEachCompetitionOnce` 覆盖重复报名、退出后重报同一场、报名第二场。
- 行为（6/3 原子性）：`TestCompetitionResultsAtomicRetryAndOnce` 用 SQLite trigger 强制结果写入失败，验证标记同步回滚、故障恢复后补齐成绩且冠军只计一次。
- 行为（降级）：`TestCompetitionResultsSaveWithoutMarkerTable` 删除 `kv` 后验证成绩仍保存、冠军计数跳过。
- 回滚：把 `careerStatCards` 的参赛/获胜改回数行数，`TestCareerCountersSurviveCompetitionRowDeletion` 会红（已实测：`参赛 1→0`）。

## 证据等级

- `[事实]` 322 的 f2 断竿、f3 断轮、f5 咖啡、f6 参赛、f7 获胜：依据 `profilebuild.go` 里 2026-12-06 的实机探针注释（在 321 的 f11/f13/f22 与 322 的 f1~f3/f5~f7 同时打哨兵，只有 322 这几格点亮对应卡片）。
- `[事实]` 业务行会被删除：见 `repos_competition.go` 的 `LeaveCompetition` / `KickCompetitionMember` / `SaveCompetitionResults`。
- `[决策]` 参赛/获胜改用单调计数器：为了满足「生涯计数」语义，避免退出竞赛后数字回退。
- `[未验证]` 四张卡在真实客户端 4.0.25034 上的显示位置与顺序尚未实机确认；槽位顺序依据上述探针注释，若真机有出入需再调。

## Out of Scope

- 历史回填：老玩家此前的参赛/获胜历史无法从已删除的业务行恢复，计数从本改动上线后开始累计。
- 参赛/获胜的更细口径（例如「同一水域只算一次」「团体赛是否算个人参赛」）未做区分，按场次计。
- 322.f1 仍未使用（探针显示打哨兵时该格未点亮对应卡片）。

## 相关

- 上游 PR #704（本改动在其基础上修复计数口径缺陷）。
