# 管理后台删除玩家档案

Status: done

## Problem Statement

管理后台的玩家详情页只能修改、踢下线或封禁玩家，没有删除档案的入口。测试账号、误建账号或需要彻底清理的账号只能长期留在 `profile` 与各玩家表中；手工逐表删除既容易漏表，也会在玩家在线时被会话关闭流程重新写回行。

## Solution

在玩家详情页操作栏提供一个「删除玩家档案」按钮。点击后二次确认，确认后由管理后台投递删除指令，gameserver 先关闭该玩家的全部在线会话，再在一个事务里清空该玩家的档案、背包、鱼护、邮件、技能、货币流水、钓鱼记录及相关运行时数据。删除完成后页面跳回玩家列表并提示「删除成功」；失败则留在当前页并提示原因。

删除不可撤销，也不提供回收站；操作前应备份玩家库。

## 功能说明

### 交互入口

- 玩家详情页操作栏末尾的「删除玩家档案」按钮（危险样式）。
- 点击后弹出二次确认：标题「删除玩家档案？」，说明「确定要永久删除当前玩家的全部档案信息吗？此操作不可撤销」，按钮「取消」「确认删除」。
- 请求期间按钮禁用并显示「删除中…」；成功后回到玩家列表并提示「删除成功」，失败留在当前页并提示错误原因。
- 窄屏下操作栏允许换行，按钮仍可点击。

### 删除范围

- 直接按 `uid` 清理的玩家表：`item`、`container_slot`、`owned_items`、`rig`、`rod_pod_setting`、`txn`、`mail`、`keepnet_items`、`skill`、`skill_node`、`player_counters`、`player_achievements`、`player_qualifications`、`device`、`catch_log`、`catch_seen`、`place_access`、`fishing_state`、`item_damage_log`、`membership_order`、`reel_performance`、`cafe_order_completion`、`player_condition`、`campfire_state`、`happy_hour_state`、`drink_bonus_clock`、`drink_bonus_effect`、`trip_state`、`trip_grant`、`groundbait_deposit`、`groundbait_clock`、`fish_hunt_state`、`craft_template`，最后删除 `profile`。
- 间接按 GUID 关联清理：`rig_component`（玩家的 `rig`）、`rod_setting`（玩家的物品）、`groundbait_recipe`（玩家的物品）、`rod_pod_alarm`（玩家的钓箱或物品）。
- 共享数据语义：
  - `market_offer`：删除该玩家作为卖家的挂单；作为买家的成交记录只清空 `buyer_uid`，保留成交历史。
  - `competition`：该玩家创建的竞赛连同其成员/成绩整场删除；其他玩家竞赛中的该玩家成员/成绩行删除。
  - `named_fish`：世界纪录不删除；仅当角色名在 `profile` 中唯一时清空 `owner`，同名角色存在时跳过，避免误改他人纪录。
  - `cafe_order`：全服共享的咖啡馆订单菜单，保留。
  - `audit_log`：保留，用于追溯删除动作本身。
- 运行时数据：
  - `gw_token` / `gw_handoff`：按 `info_json` 中的 `userid` 删除，避免删除后旧凭据仍可接入。
  - `request_receipts`：按删除事务中从 `gw_token` 收集到的 token 的 `sha256(token)` 清理；已过期、不在 `gw_token` 里的历史回执无法映射回 uid，保留。
  - `admin_queue`：删除目标 `uid` 的待执行指令，避免删除后被队列写回玩家数据。
  - `kv`：按 `%:<uid>` 与 `%:<uid>:%` 两种 uid 形态清理玩家级键，`userid_seq` 等全局键保留；
    按物品 GUID 存的行（如 `lure_hook_positions:<guid>`）不含 uid，随 `item` 行删除后不再被读取，视为自然失效。
  - `kv` 墓碑：删除事务写入 `player-deleted/<uid>` 键（用 `/` 分隔，避开玩家键清理规则）；在途请求的 `ensureProfileTx` / 位置回写 / 市场建号 / 普通 `EnsureProfile` 路径看到墓碑即拒绝，避免删除提交后又被 UPSERT 建出档案。重新登录走 `EnsureLoginProfile` 时先清墓碑再建全新档案。
- 会话：先关闭该玩家全部在线会话，再执行删除事务。`Session.Close` 会回写欢乐时光、酒兴、钓鱼游等玩家行，顺序反过来会把已删数据写回。

### 执行链路

1. 管理后台 `POST /api/players/delete` 校验 JWT 与参数，读取目标 `profile`。
2. 在同一事务里写一条 `delete_player` 审计和一条 `admin_queue` 指令 `{"op":"delete_profile","uid":N,"admin":"<管理员>"}`。
3. 管理后台受理时记下 `profile.created_ts`，随后轮询「受理时的原档案」是否消失（150ms 一次，最多等待 6 秒）：`profile` 不存在，或 `created_ts` 已变化（删除后玩家立刻重登建号），都算确认完成。
4. gameserver 每 2 秒轮询队列；`QueuePop` 先删除队列行再交给 `execAdminCmd`。
5. `execAdminCmd` 关闭该玩家全部会话后调用 `store.DeletePlayerProfile`，单事务完成全部删除（先取写锁，避免 DEFERRED 事务读后升级失败）。
6. gameserver 删除成功后写 `delete_player_done` 完成态审计并清理进程内 per-UID 缓存；执行失败会重新入队重试一次（`attempt`），再次失败才丢失。管理后台确认 `profile` 已消失后返回 200，并兜底补写同一条完成审计（按受理数去重）。超时返回 504：指令可能稍后执行，也可能重试后仍失败丢失，先刷新核对。

## 接口定义

### `POST /api/players/delete`

- 鉴权：`Authorization: Bearer <JWT>`，未登录返回 401。
- 请求体：

```json
{"uid": 1000001}
```

- 成功响应：

```json
{"ok": true}
```

- 状态码：

| 状态码 | 含义 | 触发条件 |
|---|---|---|
| 200 | 删除已确认 | 轮询确认受理时的原档案已消失（`profile` 不存在，或 `created_ts` 已变化） |
| 400 | 参数错误 | JSON 解析失败，或 `uid` 为 0 |
| 401 | 未登录 | 缺少或无效 JWT |
| 404 | 玩家不存在 | `profile` 查询返回 `sql.ErrNoRows` |
| 500 | 读取或投递失败 | 读取档案出错、审计/队列指令写入失败（后者整笔回滚），或等待确认期间轮询数据库出错 |
| 504 | 服务器尚未确认 | gameserver 未在等待窗口内处理完成；指令可能稍后执行，也可能重试一次后仍失败丢失 |

- 504 的响应文案为「删除指令已提交，但服务器尚未确认完成；请稍后刷新列表核对，避免重复提交」。

### 队列指令

```json
{"op": "delete_profile", "uid": 1000001, "admin": "admin"}
```

由 gameserver 的 `execAdminCmd` 消费；`QueuePop` 保证同一行只被消费一次。

## 使用示例

### 管理后台操作

1. 登录管理后台，进入「玩家管理」。
2. 按 UID 或昵称打开目标玩家详情页。
3. 点击操作栏「删除玩家档案」。
4. 在确认弹窗中点击「确认删除」。
5. 页面回到玩家列表并提示「删除成功」；若提示「服务器尚未确认完成」，稍后刷新列表核对，不要重复提交。

### curl

```bash
TOKEN='<登录后获得的 JWT>'
curl -sS -X POST 'http://127.0.0.1:9500/admin/api/players/delete' \
  -H "Authorization: Bearer $TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"uid":1000001}'
```

## Implementation Decisions

- 前端 `internal/admin/web/app/pages/players.js`：详情页 `actRow` 末尾增加危险样式按钮；请求期间禁用并显示「删除中…」；成功后 `replaceHash('#players')` + `render()` 回到列表并 `toast('删除成功')`，失败保留页面并 `toast(errText(e), 'bad')`。
- 后端接口 `POST /api/players/delete`，请求体 `{"uid":N}`；接口挂在现有 JWT 鉴权之后。当前部署只有 `config.yaml` 里的管理员账号，本次不实现普通操作角色的权限分层与按钮隐藏。
- 删除走现有 `admin_queue`：审计与队列指令在同一事务写入，任一失败整笔回滚并返回 5xx，避免「审计记了、指令没入队」。
- 管理后台受理时记下 `profile.created_ts`，轮询「受理时的原档案」是否消失（profile 不存在或 created_ts 变化）来确认结果，最多等待 6 秒（`deleteWait`）；投递与等待使用独立超时上下文，避免 commit 慢吃掉等待窗口。gameserver 删除成功后先写一条 `delete_player_done`，管理后台确认后再兜底写同一条。两者共用 store 的计数去重：每个受理的 `delete_player` 最多一条完成记录，因此 504/延迟完成不会漏审，UID 复用后重登再删也能留下第二条。gameserver 轮询间隔为 2 秒，留出数倍余量。超时可能是指令尚未执行，也可能是重试后仍失败丢失，错误文案要求刷新核对、避免重复提交。
- `execAdminCmd` 删除失败（`ErrPlayerNotFound` 除外）会带 `attempt=1` 重新入队一次，避免瞬时锁冲突/超时让已出队的指令彻底丢失；第二次仍失败只记日志，管理后台 504 后按「刷新核对、避免重复提交」处理。
- `internal/store` 新增 `DeletePlayerProfile`：单事务按 `PlayerTables` 清空玩家数据；`cafe_order` 保留；间接表按父表 GUID 删除；先删该玩家的 `market_offer` 挂单，避免鱼护删除触发器拦截；竞赛、`named_fish`、`gw_token` / `gw_handoff`、按 token 哈希关联的 `request_receipts`、`admin_queue`、`kv` 按上面的共享数据语义处理。事务第一条语句是 `UPDATE profile SET uid=uid` 取写锁（同时用于存在性检查），避免 DEFERRED 事务读快照后升级写锁触发 SQLITE_BUSY_SNAPSHOT。
- 删除事务同事务写入 `kv` 墓碑键 `player-deleted/<uid>`；新增 `EnsureLoginProfile` 作为登录建号唯一入口，清墓碑后建档案；普通 `EnsureProfile` 在看到墓碑时返回 `ErrPlayerDeleted`，在途请求走的 `ensureProfileTx` / 位置回写 / 市场建号路径同样拒绝，不再把已删除档案 UPSERT 回来。
- 新增迁移 `00075_runtime_uid_indexes.sql`：为 `gw_token` / `admin_queue` 的 JSON uid 过滤建立部分表达式索引（`WHERE json_valid(...)`），把清理过滤下推到 SQLite；不改列与数据，回滚代码后索引保留也无害。
- 复审补充（第三轮）：`WritePlayerDeleteDoneAudit` 不再用单条 `INSERT ... SELECT` 做去重。该语句会先读受理/完成计数再写，和删除事务同属「DEFERRED 事务读快照后升级写锁」，并发进程提交后会以 `SQLITE_BUSY_SNAPSHOT(517)` 失败、完成审计静默丢失。改为显式事务：首条 `UPDATE audit_log SET id=id WHERE 0` 取写锁（沿用 `repos_drink_bonus.go` 的空更新写法），再读两个计数，满足条件才 `INSERT`，最后提交。
- 复审补充（第三轮）：`waitPlayerDeleted` 返回的数据库错误不再统一按 504 返回。仅 `errPlayerDeleteUnconfirmed` 与超时按 504（指令可能稍后执行）；轮询期间数据库报错按 500「等待服务器确认删除失败」返回，避免把存储故障说成网关超时。
- 复审补充（第三轮）：`internal/admin/api.go` 中描述管理员权限模型的注释原先挂在 `errPlayerDeleteUnconfirmed` 上方，移到 `handlePlayerDelete` 上方，避免注释与代码不对应。
- 不改游戏协议；回滚只需回退代码。已删除的数据无法恢复，这是功能本身的语义。

## 测试用例说明

### 存储层（真实 SQLite）

- `internal/store/repos_player_delete_test.go`
  - `TestDeletePlayerProfileClearsPlayerTables`：同时存在目标玩家与对照玩家，断言直接表目标行归零、对照行保留；间接表（`rig_component` / `rod_setting` / `rod_pod_alarm` / `groundbait_recipe`）清理正确；`market_offer` 卖家删除、买家清空；竞赛与成员/成绩语义；`named_fish` 清名；`gw_token` / `gw_handoff` / `kv` / `admin_queue` 清理且不误伤对照玩家与 `userid_seq`；`cafe_order` 与 `audit_log` 保留；重复删除返回 `ErrPlayerNotFound`。
  - `TestDeletePlayerProfileKeepsNamedFishWhenNameDuplicated`：同名角色存在时不清空 `named_fish.owner`。
  - `TestDeletePlayerProfileTombstoneBlocksInFlightRecreate`：删除后墓碑存在，普通 `EnsureProfile`、在途市场建号与位置回写均返回 `ErrPlayerDeleted`；重新登录 `EnsureLoginProfile` 清墓碑并建全新档案。
  - `TestDeletePlayerProfileWaitsForConcurrentWriter`：另一个连接持有写事务时，删除先等写锁，锁释放后成功；防止退回「读快照后升级」。
  - `TestWritePlayerDeleteDoneAuditPerAcceptedRequest`：两次受理删除写两条完成审计；第三次无新增，验证按受理数而非按 target 永久去重。
  - `TestWritePlayerDeleteDoneAuditWaitsForConcurrentWriter`：另一个连接持有写事务时，完成审计写入先等写锁，锁释放后成功且只写一条，防止退回「先读计数再升级写锁」。
  - `TestPlayerDeleteCoversPlayerTables`：静态覆盖校验，`PlayerTables` 新增表未登记到删除清单时直接失败。

### 管理接口层

- `internal/admin/player_delete_test.go`
  - `TestPlayerDeleteRequiresLoginAndEnqueues`：未登录返回 401 且不入队、不影响档案；登录后投递 `delete_profile`，无 gameserver 消费时按真实语义返回 504。测试把 `deleteWait` 设为 0，不依赖 gameserver 进程。
  - `TestPlayerDeleteRejectsBadArgsAndMissingProfile`：`uid<=0` 与非法 JSON 返回 400，档案不存在返回 404，三种失败都不入队。
  - `TestPlayerDeleteReloginIsConfirmed`：模拟删除后立刻重登建号（并错开 `created_ts`），接口仍返回 200，不把「原档案已删」误报成 504。
  - `TestPlayerDeletePollingDBErrorReturns500`：指令入队后把 `profile` 表改名让轮询失败，接口返回 500 而非 504。
  - `TestPlayerDeleteWritesCompletionAudit`：模拟 gameserver 消费删除后，接口返回 200，并留下「受理」与「完成」两条审计。

### gameserver 指令层

- `internal/gameserver/admin_panel_test.go`
  - `TestAdminDeleteProfileCommand`：注册在线会话后执行 `delete_profile`，断言会话先被关闭、档案随后被删除，墓碑与完成审计写入，`fishStates` / `heldFishingRods` / 地图缓存全部清理；预置 `happy_hour_state` / `drink_bonus_clock` / `drink_bonus_effect` / `trip_state` / `trip_grant` 行后断言删除完成为 0，锁定「先关会话再删」的顺序（对调后 Close 的回写会让断言变红）。
  - `TestAdminDeleteProfileRetriesOnce`：用触发器让首次删除失败，断言指令带 `attempt=1` 重新入队；移除触发器后重试成功并写完成审计。
  - `TestOpenSessionReconnectRebuildsDeletedProfile`：删除档案后以「重连」接入，断言旧钓鱼/地图缓存未残留、`EnsurePlayer` 建立全新档案。
  - `TestOpenSessionNewLoginAfterDeleteClearsCaches`：删除后拿到新 token 走新连接分支，同样先清旧缓存再建全新档案。

### UI（Playwright）

- `internal/admin/player_delete_ui_test.cjs`
  - `登录后的玩家详情页确认删除、显示加载态并回到列表`：确认文案、加载态、成功后回列表与 toast。
  - `删除失败保留当前玩家页并恢复按钮`：失败不跳转、按钮恢复可点。
  - `窄屏下删除按钮仍在视口内可点击`：窄屏操作栏布局。

### 手工验证

- 在线玩家删除：先断开连接再删除，删除后客户端需重新登录并生成新档案。
- gameserver 未运行时删除：管理后台返回 504；启动 gameserver 后队列中的删除指令仍会执行，刷新列表可看到档案消失。

## 注意事项

- 删除不可恢复，操作前先备份玩家库；确认目标 UID 正确。
- 仅登录的管理员会话可调用；当前没有普通操作角色与按钮级权限。
- 删除依赖 gameserver 消费队列：管理后台只负责投递与等待确认。超时（504）时先刷新列表核对；原档案消失或 `created_ts` 已变化才算确认，重登建号属确认成功，不要重复提交。
- 审计分两条：`delete_player` 在指令投递时写入，表示「删除请求已受理」；`delete_player_done` 在删除成功后由 gameserver 写入、管理后台确认后兜底写，表示「已完成」。去重维度是每个受理请求最多一条，UID 复用后重登再删会新增；504 时后者可能随 gameserver 稍后执行而补上。
- 部署假设只有一个 gameserver 消费共享队列；多实例同时消费会破坏 `admin_queue` 的单次消费语义。
- 删除瞬间已经在执行的游戏请求不受管理后台控制：档案本身由 `kv` 墓碑键阻止重建，其他表仍可能留下少量孤儿行。
- `named_fish` 只按角色名匹配且仅在同名角色不存在时清空 `owner`；角色改名前的旧纪录不会被追溯。
- 不回收或重排网关的 `userid_seq`；删除后重新登录按正常流程分配新的 UID。
- 删除后重新登录时，由 gameserver 的 `EnsurePlayer` 自动创建全新档案与初始物品：本机固定 UID（默认 1000001）与按 IP 映射的玩家沿用原 UID 的新档案，其他来源按 `userid_seq` 分配新 UID；封禁状态随旧档案一起清除。

## Out of Scope

- 不删除 `audit_log`：管理操作审计必须保留。
- 不回收或重排 gateway 的 `userid_seq`；删除后重新登录仍按正常流程分配 UID。
- 不提供管理账号角色管理 UI，也不实现普通操作角色的删除权限分层；当前部署只有配置里的管理员账号，后续引入角色时再补。
- 不处理删除瞬间已经在执行、尚未提交的其他游戏请求；这些请求可能失败或留下少量孤儿行，但 `kv` 墓碑键会阻止其把档案重新建出来。

## Further Notes

- `[事实]` 管理后台与 gameserver 只通过共享 SQLite 通信；踢人/封禁/删除档案都走 `admin_queue`，见 `specs/capabilities/admin-and-tunables.md`。
- `[事实]` 会话关闭会写欢乐时光、酒兴、钓鱼游等玩家行，因此必须先关闭会话再删除，不能在 admin 进程中直接删完再补踢。
- `[事实]` `PlayerTables` 是仓库对玩家可写表的唯一清单，删除覆盖测试以它为真源。
- `[事实]` `gw_token.info_json` 由 gateway 的 `TokenInfo` 序列化，`userid` 是唯一的玩家身份字段；`admin_queue.payload.uid` 由管理端写入，用于定位目标玩家。
- `[事实]` `player-deleted/<uid>` 是运行时墓碑键，不属于玩家存档；`EnsureLoginProfile` 是唯一允许清墓碑重新建号的入口，普通 `EnsureProfile`、在途请求的 `ensureProfileTx` / 位置回写 / 市场建号路径只读墓碑并拒绝。
