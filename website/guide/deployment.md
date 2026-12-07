---
title: 部署方式
description: Windows、Docker 与源码部署
---

# 部署方式

项目提供三种常见运行方式。个人游玩优先选择 Windows 完整包；需要隔离环境时使用 Docker；参与开发时使用源码构建。

## Windows 完整包

适合大多数玩家，包含服务端和对应通道的 OFCL 客户端工具。

1. 从 [Releases](https://github.com/OpenFisherCommunity/rf4_server_simulator/releases/latest) 下载 Windows ZIP。
2. 完整解压，不要直接在压缩包内运行。
3. 阅读包内 `快速开始.txt`，完成证书和 hosts 配置。
4. 运行 `启动服务器.cmd` 或 `bin\launcher.exe`。
5. 打开 `http://127.0.0.1:9500/` 完成游戏路径设置。

## Docker Compose

在仓库根目录启动多服务容器：

```sh
docker compose -f docker/compose.yaml up -d --build --wait
```

Docker 模式的管理后台默认为 `http://127.0.0.1:8080/`。客户端需要单独配置并启动。

详细说明见 [Docker Compose 指南](https://github.com/OpenFisherCommunity/rf4_server_simulator/blob/main/docker/README.md)。

## 源码构建

源码构建要求 Go **1.27.3** 或更高版本：

```powershell
powershell -ExecutionPolicy Bypass -File .\build.ps1
Copy-Item config.example.yaml config.yaml
bin\seed.exe -config config.yaml
```

随后分别启动：

```powershell
bin\gameserver.exe -config config.yaml
bin\gateway.exe -config config.yaml
bin\admin.exe -config config.yaml
```

源码构建会生成 `gateway`、`gameserver`、`admin` 和 `seed` 命令。需要管理后台时，另开终端运行 `bin\admin.exe`，默认地址为 `http://127.0.0.1:8080/`。完整发布包中的 launcher、join 和客户端诊断工具来自 [OFCL](https://github.com/OpenFisherCommunity/OFCL)。

## 默认端口

| 进程 | 端口 | 用途 |
| --- | ---: | --- |
| `gateway` | 443/TCP | HTTPS 登录 |
| `admin` | 8080/TCP | 源码或 Docker 部署的独立管理后台 |
| `gateway` | 9341/TCP | 游戏客户端 realtime 连接 |
| `gameserver` | 9401/TCP | 网关到游戏服务器的内部隧道 |
| `launcher` | 9500/TCP | 本地控制中心与 `/admin/` 代理 |
| `gateway` | 9501/TCP | 健康检查、指标和性能分析 |
| `gameserver` | 9502/TCP | 健康检查、指标和性能分析 |

## 必要配置

- `gateway.advertise_host`：客户端可访问的 realtime 地址。
- `gateway.login_domain`：主登录域名。
- `gateway.tunnel.psk` 与 `game.tunnel.psk`：必须设置为相同的非空值。
- `admin.jwt_secret`、`admin.password`：在开放到任何网络前必须替换。
- `sqlite.static_path`：应指向随项目提供的只读静态数据库。

`config.yaml` 已被 `.gitignore` 排除，不应提交运行配置或密钥。

## 数据与备份

主要运行数据包括：

- `data/rf4server.db`：玩家数据。
- `config.yaml`：本地配置。
- `certs/`：本地证书和私钥。

升级前先停止服务，再完整备份以上内容。不要上传或分享数据库、证书私钥、token 或个人路径。

完整说明见 [部署指南](https://github.com/OpenFisherCommunity/rf4_server_simulator/blob/main/docs/deploy.md)。
