# 玩家简介（24/18）显示实数据与列表/字节载荷修正

Status: done

## Problem

游戏内「玩家简介」窗口（`RUIProfileExplorerPanel`）打开后内容区报
「错误 · 发生内部错误。如果问题仍然存在，请联系客服。」，八个页签
（统计 / 资格 / 卡牌 / 稀有鱼 / 渔获 / 成就 / 奖赏 / 房子）全部不可用。

实机（客户端 4.0.25034，构建 20261207004133）clientlog 连续给出三类异常，
正好对应三种尝试过的响应形状：

| 响应形状 | 客户端异常 |
|---|---|
| 单个 `feaidppnpch` 对象 | `InvalidCastException: Unable to cast object of type 'lnhgjpfnhhi' to type 'IEnumerable'` |
| `args("184")` 列表（元素 2003） | `InvalidCastException: 'lnhgjpfnhhi' to 'Byte'` |
| `bytes(对象)`，但 f1/f2 为 null | 解码通过、模型静默失败（界面报错，无栈） |
| `bytes(对象)`，f4 误发 `args("114")` | `InvalidCastException: 'hpkbgahniab' to 'aheeaojecjf[]'`，栈顶 `feaidppnpch.plphdfehkjl` |

结论：
1. **载荷必须是 `bytes(对象)`**：客户端 dispatcher `kdnajnloahj.moochffnnbf`
   先把响应体当字节序列取出，再交给消息 reader `plphdfehkjl(byte[], ref int)`；
   直接发对象或 args 列表都会在派发阶段强转失败。
2. 对象内 10 个字段**一个都不能少**：客户端模型 `ddkpcmhdfdb` 建表时直接解引用
   各数组字段，任一为 null 都会让整窗建模失败并显示通用内部错误。
3. `f4` 的类型是**枚举数组** `aheeaojecjf[]`（值即成就 id：101–110、151–162、200…），
   不是 305（`hpkbgahniab`）对象数组；用 `args("114")` 会触发整型枚举数组强转异常。

## Solution

`hSocialUserProfile` 按客户端 DTO `lnhgjpfnhhi`（dump.cs 实证）逐字段填满：

| 字段 | DTO 类型 | 数据来源 | 容器码 |
|---|---|---|---|
| f0 | Int32 | 请求 args 的 uid | — |
| f1 | `hmdkpndnibj`（322） | `buildStats322W(profileClockBase(uid))`，统计页「游戏中的天」= f0/1440 | — |
| f2 | `ilhlknehckb`（321） | `buildStats321(uid)`，统计页主体（总渔获/稀有/鱼列表卡片） | 内部 129/125/126/127/128 |
| f3 | `jfljamcpnlk[]`（2016 外观装备） | 暂无数据源，空容器 | 186 |
| f4 | `aheeaojecjf[]`（枚举数组） | 玩家已解锁成就 id（101…1004，与枚举值域完全一致），编码为裸 u32 数组（0x05） | — |
| f5 | `iidloljandl[]`（2015 奖赏） | `playerRewardItems(uid)` + `makeRewardEntry` | 185 |
| f6 | `lhlbclekmin[]`（323 稀有鱼分组） | `buildFishTrophies323(uid)`（与 3/17 同一构造） | 132 |
| f7 | `nilojekmnip[]`（5010 资格分支） | 按分支聚合已完成规则数：分支号 = `rule_id/1000`（1..20），等级 = 该分支已完成条数 | 207 |
| f8 | String | **房屋场景键**：`place_access(kind='house')` 的 place（3/33 写入时已带 `_house` 后缀）；无房屋时用当前所在地图 + `_house` | — |
| f9 | `imdcjllgdcn[]`（卡牌册） | `playerTradingDecks(uid)` | 364 |

容器码来自 `internal/gameserver/assets/argcode_table.json` 的
`by_type_id[元素类型]`，与仓库既有 3/16→185、3/3→114、3/17→132 同源；
卡牌册是例外（`by_elem[11304]=364`，不是 `by_type_id` 的 365）。

编码外壳：`bytesWrappedObject(inner)`（0x08 + 长度 + 2003 对象）。

## Testing Decisions

- `internal/gameserver/profile_stats_2418_test.go`：
  `TestSocialUserProfileCarriesStatsForOtherPlayer` 固定 24/18 形状——
  响应是 bytes 包装的 `feaidppnpch`；f1 是 322 且 `f0/1440 == 在线小时`；
  f2 是 321 且 f6 鱼列表为 `args("129")`、含对应鱼卡；
  f3/f5/f6/f7 是非 null 的 args 容器（186/185/132/207）；f8 非空字符串。
  回滚任一项会直接变红。
- 实机验证（2026-12-07，构建 20261207004712 / 20261207005826）：玩家简介
  「统计」页正常渲染（游戏中的天、钓到的鱼数、稀有鱼数、捕渔量/最大渔获/最强/
  最多经验四张纪录卡）；「成就」页列出该账号已解锁的 3 条成就；
  「稀有鱼」页按水域分组、每鱼种一张卡，已捕显示重量/长度、未捕显示「未捕到」。

## Out of Scope

- f3（外观装备）与 f7（排行/进度）的数据源：目前发空容器，页签为空表。
- 24/19（资料卡）与 24/22（纪录鱼）本轮不动；它们仍是原来的 bytes/对象形状，
  若后续确认同族问题，再按本 spec 的结论单独处理。

## 追加：f4 枚举数组的编码（2026-12-07）

`aheeaojecjf` 在 dump.cs 里是 **enum : Int32**，值域 101–111、151–162、200–218、
240、250…1004，与仓库 `achievements_rules.go` 里的成就 id **完全一一对应**，
所以 f4 = 「该玩家已解锁的成就 id 列表」。

它**不是**容器码列表：
- `argcode_table.json` 的 512 条注册表（type_id → code，code 是按类型 id 顺序
  递增的序号）里没有任何枚举条目 —— 枚举不参与容器码分配；
- 该注册表里 `by_type_id[305]=114` 指向的是 305（`hpkbgahniab`）对象读取器，
  所以发 `args("114")` 会让客户端拿 305 对象列表去强转枚举数组，
  抛 `InvalidCastException: 'hpkbgahniab' to 'aheeaojecjf[]'`（已实机复现）。

正确编码是 **裸 u32 数组**（`0x05` + u16 数量 + 若干 u32），由客户端通用读取器
`lpdfanjcalm<aheeaojecjf>` 按元素值转成枚举。实现：
`PlayerAchievementStates(uid)` 取 unlocked 的 id，排序后 `proto.U32Arr`。

## 追加：f8 是房屋场景键（2026-12-07）

点「房子」页签时，客户端**不发任何请求**，而是用 f8 里的字符串直接调
`GameLevelLoader` 加载房屋场景；填非法值（此前填的是头像 URL）会导致
`NullReferenceException`（栈顶 `RF4.Client.GameLevelLoader`），界面弹
「连接服务器失败」——那不是网络错误，是场景加载失败被包装后的文案。

客户端字面量给出的房屋场景命名：

```
level_001_lake_house / level_003_viiveri_lake_house
level_012_north_sea_house / level_019_american_pond_house
```

实现口径：
- 有房屋：`HouseAccessList(uid)[0]` **原样**下发。注意 3/33 购买时
  `place_access.place` 存的就是带 `_house` 的 item_id（如
  `level_012_north_sea_house`），**不能再拼一次后缀**，否则客户端拿到
  `xxx_house_house`；
- 无房屋：退回该玩家当前地图键 + `_house`（当前地图已带后缀则原样用）。

实机验证（构建 20261207011756）：填 `level_019_american_pond_house` 后
「房子」页签正常加载，不再报错。

## 追加：f7 是「资格」页（2026-12-07）

点「资格」页签同样**不发任何请求**，整页由 f7（`nilojekmnip[]`，容器 207）驱动。
元素 `iahhndknkbe` 的 ops 是 `BYTE, U32, U64`：

- f0 = 资格**分支号**（客户端按 `qlfctn_*` 文案显示分支名：1=传统纺车竿、
  2=汉钩钩(jigging)…；0 显示未翻译的 `qlfctn_n_0`）；
- f1 = 界面上的「等级 N」= **完整通关的阶段数**（阶段 = `rule_id/100`，
  分支 = `rule_id/1000`，一个阶段的全部任务都完成才 +1；对照玩家信息页的
  「当前等级 0/7、已完成任务 3/21」——任务完成 3 条但阶段未满仍是 0 级）；
- f2 = 卡片上的**日期标签**（`RUIProfileQualificationTableItemView.m_date`，
  DTO 里是 `System.Int64 djklnnfnalh`）。它按 Windows FILETIME 解释：
  传 0 会渲染成 `1601/1/1`（FILETIME 纪元）；正确值是分支最近一次阶段通关时间。

永久分支为 1..8（9..20 是限时活动分支，不在这一页展示），因此固定下发 8 条，
等级 0 也下发（与玩家信息页一致，永远 8 张卡）。

分支号与规则 id 的关系：`branch = rule_id / 1000`，与
`qualification_texts_zh.json` 里 `branch_task_counts`（1..20，每支 21–30 条）
一致（1001→1、14401→14、20604→20）。

判别实验（构建 20261207013556）：塞 3 条假数据（分支 0/1/2、等级 10/11/12），
客户端画出 3 张卡：等级 10/11/12 + 分支名（`qlfctn_n_0` / 传统纺车竿 /
汉钩钩(jigging)），确认了 f0/f1 的语义。
