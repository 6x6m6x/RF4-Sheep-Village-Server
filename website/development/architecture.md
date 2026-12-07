---
title: 架构
description: 网关、游戏服务器、数据库和管理端的组件关系
---

# 架构

标准运行环境由 OFCL launcher 统一监督 `seed`、`gameserver`、`gateway` 和 `admin`。客户端通过 HTTPS 登录，通过 TCP realtime 连接进入网关。

## 组件关系

```text
游戏客户端
   │ HTTPS :443 登录
   │ TCP :9341 realtime
   ▼
gateway
   │ 登录与 token
   │ 帧编解码 / RC4 / ACK / 保活
   │ 内部隧道 :9401
   ▼
gameserver
   │ 命令分发 / 推送守卫
   │ 玩法 / 经济 / 结算
   ▼
SQLite 玩家库
   +
只读静态数据库

OFCL launcher :9500
   │ 进程监督 / 日志 / 健康检查
   └─ 代理管理后台 /admin/
```

## 边界

- **gateway** 负责传输、会话、加密顺序和客户端连接。
- **gameserver** 负责玩法规则、经济事务、持久化和响应契约。
- **store** 负责数据库访问、迁移、只读静态库隔离和事务。
- **admin** 负责管理 API 和内嵌界面。
- **OFCL** 负责客户端入口、进程监督、联机连接和诊断。

## 可靠性约束

- 世界时钟使用真实 UTC，登录与 realtime 侧保持一致。
- 响应发送前必须通过契约检查，数组字段必须发送空数组而不是 `null`。
- 发奖、结算、购买和扣费必须使用事务与幂等回执。
- 玩家库和静态库必须隔离，运行时不得写入静态库。
- 钓组装配、搏鱼和结算必须引用同一鱼竿与同一尾鱼。

## 相关文档

- [完整架构说明](https://github.com/OpenFisherCommunity/rf4_server_simulator/blob/main/docs/architecture.md)
- [协议能力契约](https://github.com/OpenFisherCommunity/rf4_server_simulator/blob/main/specs/capabilities/protocol-contract.md)
- [存储与幂等契约](https://github.com/OpenFisherCommunity/rf4_server_simulator/blob/main/specs/capabilities/store-and-idempotency.md)
