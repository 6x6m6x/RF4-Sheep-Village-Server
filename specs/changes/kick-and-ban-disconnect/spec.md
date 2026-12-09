# 修复管理后台踢下线与封号未强制断开及重登卡死

Status: done

## Problem Statement

管理后台执行「踢下线」与「封号」存在三类玩家与运维可见问题：

1. **踢下线没有真正把客户端踢回登录页**：主服只关闭本地会话，未通知网关断开客户端连接，也未吊销网关令牌与重连承接状态；即使 TCP 断开，客户端也会按普通掉线自动重连，无法被踢下线。
2. **封号未强制在线玩家下线**：后台封禁写入 `profile.banned=1` 后，入队的 `kick` 同样只关主服本地会话，不通知网关，在线玩家仍可停留在游戏内。
3. **被封玩家退出后重新登录会无限卡在「载入个人资料」**：网关登录接口与 realtime 认证未校验 `profile.banned`，照常放行到主服；主服 `openSession` 以异步 goroutine 执行 `CheckBanned`，与新连接立即下发的 `0/1` 引导包竞态，客户端收到 `0/1` 进入个人资料加载流程后主服才本地关闭会话且不断开网关连接，导致客户端一直卡在「载入个人资料」。

## Solution

打通「管理后台 → SQLite → gameserver → gateway → 客户端」的强制下线与封禁拦截链路，按 `4.0.25034` 客户端协议语义完成断开与登录拒绝：

- 踢下线/封禁时在管理事务内吊销目标玩家的 `gw_token` 与 `gw_handoff`，并向 `admin_queue` 投递带原因（`admin_kick` / `banned`）的 `kick` 指令；
- gameserver 收到踢出或封禁时通过内部隧道向网关下发 `TypeClose`，且会话开启阶段同步校验封禁（发 `0/1` 与启保活前拦截），保活循环同步增加封禁兜底；
- 网关收到强制断开原因（`admin_kick` / `banned`）时清理该会话的 `gw_handoff`、写出 5 字节明文 Hermes `CLOSE` 帧并半关闭写端，使 `4.0.25034` 客户端停用自动重连并退回登录页；对已吊销凭据的重连握手（`reconnect=true`）返回 36 字节拒绝问候 UUID 立即终止重试；
- 网关登录入口（HTTPS、明文兼容口与启动器 `/api/join-login`）以及 `SQLiteStore` 的令牌/承接状态读写均校验 `profile.banned`，游戏客户端登录直接返回 `4.0.25034` 封禁 XML（`error=7` 且带 `<region>`），避免进入主服卡死。

## User Stories

1. 作为管理员，我希望点击「踢下线」后在线玩家立即断开并退回登录页（不自动重连），且允许玩家稍后手动重新登录。
2. 作为管理员，我希望点击「封禁」后在线玩家立即被强制踢回登录页；再次尝试登录时客户端直接提示账号被封禁，不再卡在「载入个人资料」。
3. 作为管理员，我希望解封后玩家能够立即正常重新登录，且踢人/封禁操作不会影响其他在线玩家，审计写入失败时整笔操作完整回滚。
4. 边界：非强制断开（隧道波动、网关停机、同 token 重连接管）仍保留 `gw_handoff` 承接能力，不影响正常断线无感重连。

## Implementation Decisions

- **协议原语（`internal/proto/frame.go`）**：
  - 新增 `BuildCloseFrame()`：构造 5 字节明文帧 `[01 00 00 00 02]`（`body_len=1, frame_type=2`），不消耗 RC4 密钥流；`4.0.25034` 客户端收到后立即关闭连接并停用自动重连，弹出断线提示并退回登录页。
  - 新增 `RejectGreetingUUID`（`0A095A11-0F24-4EE9-A8D5-197D02754614`）：`4.0.25034` 客户端在重连握手收到该 36 字节值后会立即结束重连循环，不再持续重试至超时。
- **存储层（`internal/store/repos3.go`）**：
  - 新增 `RevokePlayerTokensTx`：复用既有 `playerTokens`（命中 `idx_gw_token_userid`）与 `gw_handoff` 属主匹配，在事务内删除目标玩家的 `gw_token` 与 `gw_handoff`（含前缀键与孤儿快照）。
  - 新增 `SetBannedTx` 并重构 `SetBanned`：同事务更新 `profile.banned`，封禁时同步调用 `RevokePlayerTokensTx`。
  - 不新增数据表、不新增数据库迁移，完全基于现有 `profile.banned`、`gw_token`、`gw_handoff`、`admin_queue` 结构。
- **管理端（`internal/admin/admin_write.go`、`internal/admin/api.go`）**：
  - `adminWrite` 增加同事务前置写入 `exec(...)`，使业务表更新/凭据吊销与审计行、队列指令同提交同回滚。
  - `handleKick` 同事务吊销目标玩家令牌与重连状态并入队 `{"op":"kick","uid":N,"reason":"admin_kick","revoked_token_hashes":[...]}`；`handleBan` 同事务执行 `SetBannedTx`，封禁时入队 `{"op":"kick","uid":N,"reason":"banned","revoked_token_hashes":[...]}`。队列只携带 SHA-256 摘要，不额外扩散原始 token。
- **主服侧（`internal/gameserver/session.go`、`mailbox.go`、`server.go`）**：
  - `Session` 拆分本地关闭 `closeLocal` 与主动断连 `disconnect(reason)`：仅主动踢出/封禁通过隧道写 `tunnel.TypeClose` 通知网关，保留 `Close` 的纯本地语义（供 `gateway_close` / `superseded` 使用）。
  - `AdminCommand` 增加 `Reason` 与 `RevokedTokenHashes` 字段；`StartAdminSubscriber` 轮询间隔缩短至 `500ms`；`execAdminCmd("kick")` 先登记短时 token 摘要墓碑，再调用 `sess.disconnect(reason)`。若队列先于迟到 OPEN 被消费，`openSession` 仍会按摘要拒绝旧 token；新登录签发的新 token 不受影响。
  - `CheckBanned` 改为同步返回 `bool` 并调用 `sess.disconnect("banned")`；`openSession` 在 `EnsurePlayer`、发送 `0/1` 引导包和启动保活之前同步调用 `CheckBanned`。
  - `startKeepalive` 每拍增加 `IsBanned` 兜底检查，防止队列通知丢失或直接改库封禁后会话长期存活。
- **网关侧（`internal/gateway/store.go`、`sqlitestore.go`、`login.go`、`realtime.go`）**：
  - `Handoff` 新增向后兼容字段 `userid`（`json:"userid,omitempty"`）。
  - `SQLiteStore.SaveToken` / `SaveHandoff` 在 SQL 侧过滤已封禁玩家；`LookupToken` 与前缀查询经 `verifyActiveToken` 校验 `IsBanned`（首次建号尚无 `profile` 行时 `sql.ErrNoRows` 按未封禁处理）。
  - `LoginServer.handleLogin` 在签发令牌前及并发写令牌冲突时校验 `IsBanned`，按 `clientPlainHTTP(r)` 返回 `4.0.25034` 封禁 XML（HTTPS 返回 `<logon success="false"><error>7</error><region>...</region></logon>`，明文兼容口返回 `<response success="false"><error>7</error><region>...</region></response>`）；`handleJoinLogin` 对封禁玩家返回 HTTP 403，`handleJoinSession` 依托 `LookupToken` 返回 HTTP 401。
  - `RealtimeServer` 对 `admin_kick` / `banned` 终态关闭走写者协程独占的 `sendTerminalClose()`：删除当前会话持有的 `gw_handoff`、发送 5 字节 Hermes `CLOSE` 帧、调用 `CloseWrite()` 正常半关闭并收紧读超时为 `250ms`；读循环不覆盖终态超时；对 `reconnect=true` 的失效凭据握手返回 36 字节 `RejectGreetingUUID`（首连未知凭据保持直接关闭，维持现有防伪造测试行为）。
- **兼容与回滚**：仅修改服务端代码与内存/SQLite 运行态逻辑，无表结构变更，直接回退代码即可回滚。

## Testing Decisions

- **协议层（`internal/proto/frame_test.go`）**：
  - `TestBuildCloseFrameRoundTrip`：校验 `BuildCloseFrame()` 精确输出已知良好字节 `[01 00 00 00 02]` 并可被 `ParseFrame` 还原为 `BodyLen=1, FrameType=2`。
- **管理端 + 真实 SQLite（`internal/admin/kick_ban_test.go`）**：
  - `TestHandleKickAndBanRevokeTokensAndQueueReason`：覆盖踢人吊销 `gw_token`/`gw_handoff`（含孤儿 handoff）且不误伤对照玩家、队列带 `reason=admin_kick`；封禁置 `banned=1` + 吊销凭据 + 队列带 `reason=banned`；解封清 `banned=0` 且不入队；审计失败整笔回滚。
- **主服层（`internal/gameserver/kick_ban_test.go`）**：
  - `TestAdminKickDisconnectsGatewaySession`：验证默认 `kick` 与 `reason=banned` 均经隧道发出对应 `tunnel.TypeClose`。
  - `TestAdminKickRejectsLateOpenByRevokedToken`：验证踢人队列先被消费、OPEN 后到时，旧 token 仍收到 `TypeClose`，不会重新建立会话。
  - `TestOpenSessionRejectsBannedSynchronouslyWithoutBootPush`：验证封禁玩家接入首条隧道记录即为 `TypeClose("banned")`，绝不下发 `0/1` 引导包或后续保活。
  - `TestKeepaliveDisconnectsBannedPlayer`：验证直接改库封禁后，保活兜底在首拍即发送 `TypeClose("banned")` 并关闭会话。
- **网关端到端（`internal/gateway/kick_ban_test.go`）**：
  - `TestGatewayTerminalCloseSendsHermesCloseFrameAndDropsHandoff`：真实 TCP + 隧道 + SQLite，验证 `admin_kick` 与 `banned` 均写出精确 5 字节 Hermes `CLOSE` 帧、干净半关闭且清除 `gw_handoff`。
  - `TestGatewayBannedLoginAndRealtimeRejection`：覆盖 HTTPS `<logon><error>7</error><region>...</region></logon>`、明文兼容口 `/lv54/` `<response><error>7</error><region>...</region></response>`、`/api/join-login` 403、`/api/join-session` 401、`SQLiteStore` 令牌与 handoff 拦截以及 realtime `reconnect=true` 返回 36 字节 `RejectGreetingUUID`。
- **回滚失效性**：回滚任一环节（去掉 `disconnect` 的隧道 `TypeClose`、改回异步 `go s.CheckBanned`、去掉网关 `BuildCloseFrame` / `RejectGreetingUUID` 或登录 `IsBanned` 拦截）均会直接导致对应新增测试变红。

## Out of Scope

- 不修改删除档案（`delete_profile`）链路与既有删除测试语义。
- 不新增封禁原因字段或管理后台前端新表单项（游戏登录响应不传 `<block_reason>`，由 `4.0.25034` 客户端按 `error=7` 展示本地化封禁提示）。
- 不调整非强制断线（隧道中断、网关重启、同 token 重连接管）的 handoff 恢复流程。

## Further Notes

- `[事实]` 客户端版本基线为 `4.0.25034`：Hermes `CLOSE` 帧为 5 字节明文 `[01 00 00 00 02]`（`body_len=1, frame_type=2`），收到后永久停用自动重连并回到登录页；重连握手收到 `0A095A11-0F24-4EE9-A8D5-197D02754614` 会立刻退出重连循环；登录响应 `success="false"` 且 `<error>7</error>` 对应账号封禁提示，且客户端解析该错误码时要求存在 `<region>` 元素。
- `[事实]` 本次修改未进行实机游戏客户端人工连线回归，已通过完整单元、SQLite 存储与真实 TCP/TLS/隧道端到端自动化测试验证。
- 同步更新能力契约：`specs/capabilities/admin-and-tunables.md`。
