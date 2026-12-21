# 物品收藏即时生效

Status: done

## Problem Statement

玩家在背包里对物品点「收藏 / 取消收藏」后，界面上的收藏星标不会更新；关掉物品面板再打开，或按「我的最爱」筛选时，看到的仍是旧状态，只有退出重进（重新拉取物品）才正确。

旧实现按两参 `[flag, op]` 解析 `4/9`，实机是三参 `[组号, flag, op]`：组号 `0` 被当成 flag，真正的 flag `1` 被当成 op，没有置位任何位。

## Solution

点收藏 / 取消收藏后，服务端立即写库并让客户端重建该物品对象，背包格子星标与「我的最爱」筛选在本次点击即更新，不需要重开面板或重登。

已知取舍：重建物品对象会让当时打开着的该物品详情面板收起一次（客户端把「物件消失」当成显示对象被销毁）。

## User Stories

1. 作为玩家，我希望点收藏 / 取消后背包星标和「我的最爱」立刻反映新状态，以便不用重登去确认。
2. 边界：连续快速点击收藏 / 取消，每次都应即时生效，且背包物品数量不增不减。
3. 边界：断线重连或重登后，收藏状态与最后一次操作一致。
4. 边界（已知取舍）：收藏时若正开着该物品的详情面板，面板会被收起一次。

## Implementation Decisions

- `internal/gameserver/misc_fix.go`：`hItemSetFlag`（`4/9` `items/suflag`）
  - 参数只从 args 顶层取整数，按实机形态 `[组号, flag, op]` 解析，兼容两参 `[flag, op]` 与单参置位；不深入物品树，避免 obj 字段号混入。旧实现按两参解析，三参时把组号 `0` 当成 flag、把真正的 flag `1` 当成 op，实际没有置位任何位。顶层整数多于一组（超过 3 个）时按末组处理并记 `Warn`（多组形态未抓样）；同一 GUID 重复出现只处理一次，避免多推一轮 `4/21`+`4/22`。
  - `flag` 收窄到 `u16`（掩码 `0xFFFF`，与 `pfapfdlnfbj` 的字段宽度一致），置位只允许已知实义位：`1`=收藏、`16`=禁用删除/出售、`256`=钓鱼游；越界位或未知位的置位请求直接拒绝并记日志，清位仍须处于 `u16` 范围，但不受已知位白名单限制。
  - 标记位写 `dbgaheblmei`（`pfapfdlnfbj`，位 1 = 收藏），不写 `hgaijieklek`（服务端状态位：复古/限量/手工/损坏）。字段语义见 `internal/wiregen/tables.go` 中 `pfapfdlnfbj` 的说明。
  - 写库成功后逐件推 `4/21`（删旧）+ `4/22`（新树）；响应保持 `800` 容器快照（`dlbahppbdad`）。
  - 标记位已是目标值且无需截断时，同样推进版本戳并写回，再补发一轮 `4/21` + `4/22`（含 `flag=0` 的空请求）：客户端按 GUID 比较版本，同版本的 `4/22` 会被跳过，只有推进版本才能让修复前已失步的收藏靠再次点击自愈。若存量含越界高位，即使低 16 位不变也会截断写库，只有写库成功后才记「已截断写回」`Warn`；若计算结果恰好是 `0xFFFF` null 哨兵，则拒绝写回与推送并记 `Warn`。字段解析、序列化或落库失败时记 `Warn`（带 `guid` 与 `err`），不写库也不推送。读库故障、写库后重读/构树失败，以及 `4/21`、`4/22` 推送返回 0 时同样记 `Warn`，带 `guid` 与命令号；物品不存在和非本人物品保持静默跳过。
- `internal/gameserver/csnames.go`：常量 `csSubtype` 更名 `csItemMarks`（同一字段 `dbgaheblmei`，名称改为实际语义），调用点同步。
- 数据与迁移：不改表结构，不需要旧库升级。
- 协议与兼容：不改 `args code`、不改字段形状；客户端基线 `4.0.25034`。回滚口径见 Testing Decisions：只回滚实现、保留测试会整包编译失败；完整恢复旧实现则没有自动信号，需人工回归。

## Testing Decisions

- 协议层（编解码回环 + 推送帧断言）：`internal/gameserver/misc_fix_test.go`
  - `4_9_suflag`：位写入 / 清位 / 单参缺省置位，未知位与越界位的置位请求被拒绝，obj 字段号不干扰 flag/op 定位，多组 GUID 共用同一组参数，响应为 `800`。
  - `4_9_suflag_real_args`：实机三参形态 `[0, 1, 1]` 能置收藏位。
  - `4_9_suflag_resync_push`：连续三轮「收藏 → 取消 → 再收藏」，逐帧断言先 `4/21`（只带目标 GUID）再 `4/22`（树里收藏位等于本次操作），且背包物品数不变。
  - `4_9_suflag_same_value_resync`：同值也推进版本、写库并补发一轮 `4/21` + `4/22`，置位、清位与空 `flag` 三种方向各自用 `SELECT total_changes()` 断言确实写库，并校验推送树中的版本严格递增。
  - `4_9_suflag_duplicate_guid_last_arg_group`：同一 GUID 以数组和 `GUID16` obj 重复出现，且顶层有 4 个整数时按末组取 flag/op，只推一轮 `4/21` + `4/22`。
- 存储层（真实 SQLite）：`internal/gameserver/item_marks_test.go`
  - `TestItemMarksFavoriteVersion`：连续「收藏 → 再收藏 → 取消 → 再取消 → 收藏」时，每次 `4/9` 的 `4/22` 版本都严格递增，确保重复同状态也能刷新客户端缓存。
  - `TestSetItemMarksWritesFavoriteBit` / `TestSetItemMarksKeepsOtherBits`：收藏位落在 `dbgaheblmei`、不改动 `hgaijieklek`，落库后重读仍在，清位不误伤其它位。
  - `TestSetItemMarksRejectsUnknownBits`：未知位与越界位的置位请求被拒绝，越界位的清位请求同样被拒绝，存量越界位写回时截断。
  - `TestItemMarksTruncationPersistsOnSameValue`：通过 `4/9` 将同值请求的存量 `0x10003` 截断为 `3`，再重读 SQLite 确认写回，并断言「已截断写回」`Warn`。
  - `TestItemMarksRejectsNullSentinel`：覆盖 `0x1FFFE` 置收藏位会得到 `0xFFFF` 的边界，断言保持原值、无推送且记 `null 哨兵` `Warn`。
  - `TestItemMarksParamWarnings`：多组整数与白名单外置位分别断言 `Warn` 文本（可断言 logger）。
  - `TestItemMarksWriteFailureLogsWarn`：用 `PRAGMA query_only` 注入写失败，断言记「落库失败」`Warn`、状态不变、不推送。
  - `TestItemMarksReadFailureLogsWarn` / `TestItemMarksPushFailureLogsWarn` / `TestItemMarksPushRebuildFailuresLogWarn`：分别覆盖读库故障、两帧推送失败、写后重读失败与构树失败，断言日志带 `guid` 和命令号。
  - `TestItemMarksRejectsForeignGUID`：玩家 `1000002` 的物品由会话 `1000001` 发起 4/9，断言库值不变且没有 `4/21` / `4/22` 推送；移除归属守卫后该用例失败。
- 回归：`internal/gameserver/broken_flags_test.go` 同步到 `csItemMarks`。
- 护栏形态：`setItemMarks` / `csItemMarks` 是本 PR 新增符号。只回滚实现、保留测试时整包编译失败；完整恢复旧实现（含旧测试）时没有任何信号。因此测试按「新符号 + 新行为」编写，不承诺回滚会变红。

## Out of Scope

- 让详情面板不收起。实测该客户端只在物品对象被重新创建时重读收藏位；`4/22` 单推、`4/20`、`800` 响应的更新段、以及 `4/9` 回 `null` 都不会刷新界面。两者不可兼得，本次选择「状态正确优先」。
- 收藏排序、跨容器收藏、批量收藏 UI。
- 非法置位请求（越界位或白名单外的位）不改变状态，但仍回 `800` 快照，客户端视角是成功；只在服务端记 `Warn`。
- 客户端仍可置位 `16` / `256` 两个已知位，沿用既有放行决策，不在本 PR 新增授权裁决；具体客户端语义按 Further Notes 的 `[推断]` 口径待实机复核。
- 存量标记位里 ≥`0x10000` 的脏位在写回时按 `u16` 截断；若结果为 `0xFFFF` null 哨兵则拒绝写回与推送并记 `Warn`，否则只有实际写库成功后才记「已截断写回」`Warn`。

## Further Notes

证据来源：

- `[事实]` 旧实现按两参解析 `4/9`：`git show 5ea4297:internal/gameserver/misc_fix.go` 中 `flag, op = ints[0], ints[1]` 可直接复核。
- `[事实]` 标记位字段宽度是 `u16`：`internal/wiregen/tables.go:378` 起的 `ClassOps`（位置化 op 表）与 `ClassMeta` 的字段表按类名交叉，81 个含 `dbgaheblmei` 的类在该位全部是 `U16`；`internal/proto/primitives.go` 的 `PackU16` 无越界检查，`value.go` 把 `0xFFFF` 当 null 哨兵。
- `[推断]` 位 16 / 256 的语义：`internal/gameserver/trip_equip.go:182` 只能证明现有代码会对 `dbgaheblmei` 写入 `16|256`；具体含义来自同文件头注释与实机排查，不按独立事实举证。位 1=收藏的依据见下方实机对照实验条目。
- `[推断]` 实机请求形态是 `[组号, flag, op]`：依据是一次本地抓包的整数序列 `[0 1 1]` 与旧实现解析失败的对照；抓包原文未入库（`logs/` 被 `.gitignore` 忽略），仓库内无法复核原始字节。
- `[推断]` 客户端星标读 `dbgaheblmei`、当前会话只有 `4/21` + `4/22` 能刷新：依据实机对照实验（写 `hgaijieklek` 重登也不可见；`4/22` 单推、`4/20`、`800` 更新段、回 `null` 均无效），实验记录未入库。实现与测试注释只保留「为什么写这个字段」「`4/21` + `4/22` 是当前唯一重读通道」两类使用注意，不记录排查过程与原始字节。
- `[推断]` `4/21` 命中当前打开的物品时客户端会收起详情面板，服务端无法规避，故作为已知取舍记录。
