---
title: 管理后台
description: Control Deck、玩家管理与运行参数
---

# 管理后台

管理后台用于维护本地角色、物品和玩法参数。标准 Windows 发布包通过 OFCL launcher 的 `/admin/` 代理提供后台，不需要单独开放 8080 端口。

## 入口

启动服务器后打开：

```text
http://127.0.0.1:9500/
```

进入控制中心的管理后台。Docker 部署默认使用：

```text
http://127.0.0.1:8080/
```

## 主要功能

- 角色资料、等级、余额与状态管理。
- 背包、钓具、技能和成就调整。
- 商店目录、库存、价格与可发属性。
- 鱼口、饵料规则、天气和玩法参数。
- 邮件、附件、竞赛与活动配置。
- 踢人、封禁、删除角色和操作审计。
- 服务进程启停、日志和健康状态。

## 默认凭据

Windows 发布包的默认管理员为：

```text
用户名：admin
密码：admin123
```

::: danger 本机专用
默认密码和默认 `admin.jwt_secret` 只适用于本机开发环境。在可信局域网部署前必须替换。
:::

## 网络边界

- 独立管理后台默认绑定 `127.0.0.1:8080`。
- 需要局域网访问时，必须同时配置防火墙、强密码和可信网络边界。
- 不要把管理后台、隧道端口或观测端口直接暴露到公网。

## 相关文档

- [管理控制台说明](https://github.com/OpenFisherCommunity/rf4_server_simulator/blob/main/docs/admin-console.md)
- [部署与安全约束](https://github.com/OpenFisherCommunity/rf4_server_simulator/blob/main/docs/deploy.md)
- [配置模板](https://github.com/OpenFisherCommunity/rf4_server_simulator/blob/main/config.example.yaml)
