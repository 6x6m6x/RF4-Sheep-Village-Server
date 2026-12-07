# 24/21 记录与排行榜显示实数据

Status: done

## Problem

游戏内「记录和排行榜」窗口（`RUIRecordsExplorerPanel` / `RUIRecordsControlPanel`，页签
记录 / 超轻型 / "轻"记录 / 手竿记录 / 底轻记录 / 海钓记录 / 排行榜）打开后**没有任何数据**，
只显示「错误 · 发生内部错误」。

实机日志显示客户端会连续请求 24/21：

```
cmd=24/21 args["absolute", u32, "DEF", "zh-CN"] → {"success":true,...,"records":[]}
cmd=24/21 args["absolute", u32, "UL",  "zh-CN"] → ... "records":[]
（L / TL / BL / SEA 各一次）
cmd=24/20 args["most_exp"]                       → 兜底空壳
```

`hSocialAbsoluteRecords` 里 `records` 是**硬编码空数组**，所以窗口永远没有行。
另外 24/20 没有 handler，走兜底返回 `args()` 空壳。

## Solution

按实机报文逐字段反推出客户端真正要的 JSON 形状，并用 `catch_log` 填真实数据。

响应形状（全部由 frida 抓 `JObject` 取值 + 异常构造点定位，非猜测）：

```json
{"success":true,"id":"absolute","type":"UL","locale":"zh-CN","region":"GL","modified":0,
 "records":[
   {"fish":{"id":"bream"},
    "records":[
      {"location":{"id":"level_001_lake"},
       "bait_lure":{"id":"worm_01"},
       "user":{"id":1000011,"name":"12345","avatar":"<绝对URL>","skin":"<绝对URL>"},
       "date":1764000000,"exp":111,"weight":1111}]}]}
```

关键约束（每条都有实机报错点位作证据）：

| 约定 | 违反时的客户端表现 |
|---|---|
| `records[]` = **一个鱼种一组**，组内 `records[]` 是渔获 | 结构不对：`Value cannot be null`（lastKey=records） |
| `fish/location/bait_lure/user` 是**对象** | `InvalidCastException`（lastKey=fish / location / user） |
| `date`、`exp` 是 **JSON 数字** | `FormatException: Input string was not in a correct format` |
| `weight` 是**裸数字**（克），不能是字符串 | `Error reading JObject from JsonReader`（字符串会被当子对象再解析） |
| `user.avatar` / `user.skin` **不能为空**，要是合法绝对 URL | `Invalid URI: The format of the URI could not be determined.`（栈底为 `UnityWebRequest.Get`） |

`fish.id` = `catch_log.fish_key`、`location.id` = `loc_level`、`bait_lure.id` = `bait`，
客户端自己用这些 id 解析名称与图标（实机验证：`bream`→欧鳊、`level_001_lake`→克马羚诺也湖、
`worm_01`→红虫图标）。

## Implementation Decisions

- `internal/store/repos_social.go`：新增 `LeaderboardCatches` + `LeaderboardFilter`。
  用 `ROW_NUMBER() OVER (PARTITION BY fish_key ORDER BY weight_g DESC, ts ASC, id ASC)`
  取每鱼种前 N 条，排序口径与既有 `BestCatchByWater` 一致（同一尾鱼在各处同口径）。
- `internal/gameserver/social_handlers.go`：`hSocialAbsoluteRecords` 改为按 id/type 查询并
  序列化上述结构；DB 不可用或查询失败时返回**空数组**（不是 null），窗口显示空表而不是报错。
- 页签映射：`TL→tackleCatFloat(1)`、`BL→tackleCatBottom(3)`、`SEA→tackleCatMarine(11)`、
  `DEF→不限`；`id != "absolute"`（每周的/周领先者/周获奖者）按最近 7 天过滤。
- **已知限制**：`UL`（超轻型）与 `L`（"轻"）是**竿的功率等级**，`catch_log` 只落了钓法大类
  `tackle_cat`，无法区分；这两档按「不限」处理（列出全部渔获，不隐藏数据）。
- 不新增/修改表结构，不加迁移；`records` 为空时形状不变。

## Testing Decisions

- `internal/gameserver/records_board_test.go`：
  `TestRecordsBoardGroupsByFishWithTypedScalars` 用 `int64` 字段反序列化（若 date/exp/weight
  发成字符串会直接失败），并断言：按鱼种分组、组内按重量降序、每鱼种上限 3 条、
  `avatar/skin` 非空、`TL` 只出浮钓族、`SEA` 为空数组。
- 实机验证：探针（同一形状、从 `payload.json` 热加载）先确认窗口能渲染；
  再用真实库数据生成同一形状确认「一鱼种一行、行内多尾」；最后部署正式构建复验。

## Out of Scope

- `UL` / `L` 的功率等级区分（需要 `catch_log` 记录竿功率等级 + 迁移 + 结算链路改动）。
- 「排行榜」的其它子榜（本周/周领先者等）只按经验榜返回。

## 追加：24/20「排行榜」也一并实现（2026-12-06）

同一个窗口里的「排行榜」页签走的是 **24/20**（`args["most_exp"]`），与 24/21 完全不同的响应：

```json
{"success":true,"id":"most_exp","type":"DEF","locale":"zh-CN","region":"GL","modified":0,
 "users":[{"name":"...","avatar":"<绝对URL>","skin":"<绝对URL>",
           "level":45,"exp":30000,"xp":30000,"days":12, ...}]}
```

实机证据：
- 缺 `users` 数组时客户端抛 `Value cannot be null.`（lastKey=users）——这是「排行榜」报
  「内部错误」的直接原因。
- 补上 `users:[{...}]` 后表格正常渲染，列为 `位置 / 玩家 / 级别 / 游戏中的天`；
  位置由客户端按数组下标生成，`玩家` 取 `name` + `avatar`（URL 必须合法，空串会
  `Invalid URI`）。
- 「游戏中的天」的确切键名未逐一确认，实现里同值给出
  `days/gameDays/playedDays/totalDays/playDays/game_days` 六个候选键，
  客户端只取它认识的那个，多余键被忽略（不需要再迭代一轮）。

实现：`store.TopPlayersByXP`（按 `xp DESC, uid ASC`，排除无名与封禁档案）+
`hSocialMostExp`；天数由累计在线时长折算（见 `profile-playtime-days`）。测试：
`records_board_mostexp_test.go`（排序、封禁过滤、avatar 非空、days 存在）。

**「游戏中的天」列（已解决，2026-12-06）**：该列读取 `users[].game_time`，客户端**原样显示**
不做单位换算。判别方法：给 `game_time = 113*3600 = 406800`，界面显示 406800。
口径与「玩家信息 → 统计」面板一致：**1 游戏日 = 1 真实小时**（游戏时间 24 倍速），
即 `game_time = 已过真实秒数 / 3600`。
