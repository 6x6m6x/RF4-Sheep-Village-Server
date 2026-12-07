---
title: 开发概览
description: 技术栈、目录结构、构建与贡献入口
---

# 开发概览

项目以 Go 为主，使用 SQLite 保存本地数据，并通过 Web 管理后台和 OFCL 控制中心提供操作界面。

## 技术栈

| 层 | 实现 |
| --- | --- |
| 服务端 | Go 1.27.3+，纯 Go SQLite 驱动 |
| 协议 | HTTPS 登录、TCP realtime、帧编解码、RC4、ACK 与响应契约 |
| 数据 | SQLite WAL；玩家库可写，静态库运行时只读 |
| 管理端 | Go API + 内嵌 Web 管理界面 |
| 客户端工具 | OFCL launcher、join、控制中心和诊断 |
| 文档 | VitePress |

## 本地检查

```powershell
go test ./...
go vet ./...
go build ./...
```

也可以使用仓库提供的 `make test` 或相关目标。提交行为改动时，应同时补充对应层级的测试，并说明回滚后测试是否会变红。

## 目录速览

```text
cmd/gateway          登录、realtime 与协议入口
cmd/gameserver       玩法、经济与玩家数据
cmd/seed             数据库初始化和静态数据导入
cmd/admin            独立管理进程
internal/proto       协议字节层
internal/gateway     会话、加密、保活与连接管理
internal/gameserver  命令处理器与玩法主链路
internal/store       SQLite 存储和迁移
internal/admin       管理 API 与内嵌界面
docs/                仓库文档
website/             VitePress 文档站
```

## 开始贡献

1. 阅读 [贡献指南](https://github.com/OpenFisherCommunity/rf4_server_simulator/blob/main/CONTRIBUTING.md)。
2. 阅读 [仓库入口与硬约束](https://github.com/OpenFisherCommunity/rf4_server_simulator/blob/main/CLAUDE.md)。
3. 从 Issue、文档修正或小型回归测试开始。
4. 保持最小 diff，不提交运行配置、数据库、证书或抓包资料。

## 继续阅读

- [架构](./architecture.md)
- [调试与排查](./debugging.md)
- [机制代码索引](https://github.com/OpenFisherCommunity/rf4_server_simulator/blob/main/docs/mechanism-map.md)
