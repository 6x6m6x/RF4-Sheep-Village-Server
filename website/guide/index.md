---
title: 指南概览
description: RF4 单机模拟器的安装、部署与客户端接入入口
---

# 指南概览

本指南面向准备运行 `rf4_server_simulator` 的玩家和小型可信局域网维护者。第一次使用建议先从 Windows 完整包开始。

## 选择运行方式

| 场景 | 推荐方式 | 入口 |
| --- | --- | --- |
| 只想在本机游玩 | Windows 完整包 | [快速开始](./quick-start.md) |
| 使用容器或 NAS | Docker Compose | [部署方式](./deployment.md) |
| 需要自行编译和定制 | 源码构建 | [部署方式](./deployment.md) |
| 在可信局域网中联机 | 完整包或容器，并完成证书和地址配置 | [部署方式](./deployment.md) |

## 启动前确认

- 客户端版本为 **4.0.25034**。
- 登录域名已正确指向网关，且只在你控制的设备上修改 hosts。
- 本地开发证书只用于自签名测试，不要分享私钥。
- 管理后台默认凭据和密钥只适合本机环境；开放到局域网前必须替换。
- 更新前备份 `data/`、`config.yaml` 和 `certs/`。

## 运行链

标准 Windows 发布包会通过 OFCL launcher 启动和监管以下进程：

1. `seed`：初始化数据库、静态数据和默认管理员。
2. `gameserver`：处理玩法、经济事务和玩家数据。
3. `gateway`：处理登录、realtime 连接、帧编解码和保活。
4. `admin`：提供管理 API 和内嵌管理界面。

默认控制中心地址为 `http://127.0.0.1:9500/`。

## 继续阅读

- [快速开始](./quick-start.md)
- [部署方式](./deployment.md)
- [管理后台](../gameplay/admin.md)
- [调试与排查](../development/debugging.md)
