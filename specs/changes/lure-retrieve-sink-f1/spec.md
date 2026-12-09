# 拟饵收线下沉系数与活动钩下标解耦

Status: done

## Problem Statement

浮水型鱼形硬饵（`lureType=4`）静止浮水正常，但连接模拟服务端收线不下沉；同一客户端连官服同饵会下沉。服务端把拟饵 wire 的 `nkogmkobfng`（f1）当作“活动钩下标”下发，默认值 0；客户端却把该字段当作 `LureSimple` 的收线下沉系数，`f1=0` 会让下沉力归零。多钩拟饵又确实需要一个服务端内部的活动钩状态，不能简单删掉。

## Solution

活动钩下标改存独立从表 `lure_state`（以 item.guid 为主键），拟饵 f1 归还物理语义。启动迁移 00104 一次性把旧 f1 下标回填到从表，再把 DB 里的 f1 归位到真机标定值 1.0f。`materializeInto` 只做内存物化：新拟饵按物理语义写 f1，但不提前写从表；缺行按活动钩 0 读取，首次装钩或拆钩时在同一事务里惰性建行。`ItemToTree` 保持纯投影，不写数据库，也不覆盖 wire f1。玩家看到的行为是：硬饵收线重新下沉，多钩拟饵换钩、拆钩、补饵和活动钩关联保持原样。

## User Stories

1. 作为玩家，我希望浮水鱼形硬饵收线时能按熟悉的手感下沉。
2. 作为玩家，我希望多钩拟饵的当前钩、饵料关联和补饵选择不因这次修复改变。
3. 边界：旧存档升级后，活动钩仍指向升级前选中的钩，不会因为 f1 被改成物理值而跳回第一颗。
4. 边界：重复启动不会覆盖已写入的活动钩下标；item 删除或换主时从表行由 trigger 同步清理，不留孤儿。
5. 边界：官服精确 f1 无抓包，1.0f 是真机手感标定值；不同饵的沉速差异仍来自客户端本地定义表。

## Implementation Decisions

- 模块：`internal/gameserver/lure_hooks.go`（活动钩从表读写）、`item_repair.go`（钩槽剥离后的下标随迁）、`items.go`（新建拟饵写 f1、纯下发）、`bait_refill.go` / `rigmeta.go`（读取口径统一）。
- 数据：新增 `internal/store/migrations/00104_lure_active_ordinal.sql` 建 `lure_state(guid PRIMARY KEY, uid, active_ordinal)` 与 `idx_lure_state_uid`，并挂两个 trigger：`AFTER DELETE ON item` 删从表行、`AFTER UPDATE OF uid ON item` 同步 uid。只存拟饵，不往通用 `item` 表加列，不占用通用 `kv`。
- 迁移：00104 用一条 `INSERT OR IGNORE ... SELECT` 从旧 `fields_json[1].v` 回填下标，越界或被误写成浮点位模式（如 1.0f=1065353216、579.5f=1142496256）的值一律归 0；再用 `json_set(fields_json,'$[1].v',1065353216)` 把 f1 归位为 1.0f。靠 `schema_migrations` 登记保证幂等。
- 顺序：`repairLureHookSlots` 剥离垫底钩后，按剥离映射把从表下标随迁写回，确保活动钩不因数组缩短被切回第一颗。
- 兼容：SQL 迁移在建表的同时回填，旧库升级与新库创建走同一条路径。`ItemToTree` 不再做任何 wire 覆盖。
- 写入口径：f1 的 wire op 为 U32，新建拟饵走 `setWireFloat(obj.Fields, class, idx, lureRetrieveSinkF1)`，不用裸位模式。`materializeInto` 不写数据库；`lure_state` 缺行按 0 读取，首次装钩或拆钩时在同一事务里写入。真实读取错误必须向上返回，不得把数据库故障当成活动钩 0 写回。
- 回滚：旧程序读不到从表，会把 f1 的 1.0f 位模式当下标并回退到 0；回滚前需把 `lure_state` 的下标回填到 `fields_json[1]`。
- 为何不用通用 KV：`kv` 只有 `k/v` 两列，没有按 item 生命周期清理的 trigger，单物品删除/换主会留孤儿键，只能等删玩家时按 `%:uid:%` 清理；从表随 item 行事务写入、trigger 清理，语义也更明确。
- 为何不往 `item` 表加列：`item` 存所有物品，加拟饵专属列会让非拟饵行带上无意义的 0；项目既有惯例是 `rod_setting` / `fishing_state_by_rod` / `item_damage_log` 这类按 item guid 的从表。

## Testing Decisions

- 存储层：`internal/store/lure_active_ordinal_migration_test.go` 中 `TestLureActiveOrdinalMigration` 用 `openCatchHistoryDBAtVersion(t,103)` 构造 00103 旧库，插入 `f1=2` 的旧拟饵，重放迁移后验证从表回填为 2、f1 变为 `0x3F800000`、item 删除 trigger 清行；`TestLureActiveOrdinalMigrationRejectsBitPatternAsOrdinal` 验证被污染的位模式 f1 不被当成下标。
- 行为层：`TestCreateItemStoresRetrieveSinkF1` 验证新建拟饵落库的 f1 是物理值；`TestItemToTreeUsesStoredRetrieveSinkF1` 验证下发 f1 等于 DB 物理值且不写回；`TestLureStateClearedOnItemDelete` 验证从表随 item 删除清理；`TestLureStateCreatedLazilyAndNotOverwritten` 验证物化不写从表、首次维护才建行且重复物化不覆盖；`TestMaterializeDoesNotCreateOrphanLureState` 验证预览/失败路径不会产生孤儿行。
- 回归：`TestLureHookSelectionTracksSwapAndRemove`、`TestLureHookRemoveRecalculatesActiveOrdinal`、`TestRepairLureHookSlotsAdjustsActiveOrdinal` 验证换钩/拆钩/钩槽迁移后的活动钩仍由从表驱动。
- 期望值来自客户端反编译消费链、真机 A/B 标定值与已知字面量；不是“用同一段代码再算一遍”。
- 回滚后变红：删除从表读写后活动钩随迁测试失败；恢复 `ItemToTree` 覆盖后纯投影测试失败。

## Out of Scope

- 不改客户端，不声称还原官服精确 f1 数值。
- 不逐饵标定 `S/mass/direction`；统一 1.0f 是已知近似。
- 不改钩槽的短缩持久化与 `projectLureHookSlots` 投影语义。
- 不修改其他装备字段或命令响应形状。

## Further Notes

- `[事实]` IDA/dump.cs：`LureSimple.jnogceogjjj @0x18085D140` 在 `lureType=4` 时把 wire f1 写入 `Body+0x30`；`Body.gbedjhpgkpe @0x180E46A60` 明文读取该值进入下沉力公式。
- `[事实]` 真机 A/B：f1=0 不沉，579.5 过快，2.0 约快 1.41 倍，1.0 接近官服手感。
- `[推断]` 官服逐饵精确 f1：无抓包，不可静态定量；需要按客户端本地定义表参数标定。
- 一次性分析快照见 `docs/analysis-floating-lure-retrieve-sink-2026-12-08.md`。
