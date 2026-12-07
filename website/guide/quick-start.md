---
title: 快速开始
description: 使用 Windows 完整包运行 RF4 单机模拟器
---

# 快速开始

Windows 完整包不需要安装 Go，也不需要自行编译。它已经包含服务端二进制、OFCL 客户端工具和本地联机配置。

## 1. 下载并解压

前往 [Releases](https://github.com/OpenFisherCommunity/rf4_server_simulator/releases/latest)，下载文件名以 `windows-amd64.zip` 结尾的发布包，并完整解压。

::: warning 不要下载源码包
请选择构建好的 Windows ZIP，不要选择 `Source code`。
:::

## 2. 准备客户端

准备版本为 **4.0.25034** 的客户端，并阅读发布包内的 `快速开始.txt`。

发布包包含本地测试证书 `certs/server.crt`。按照说明将公钥证书安装到本机“受信任的根证书颁发机构”。该证书仅用于本地测试。

## 3. 配置本地域名

以管理员权限编辑 `%SystemRoot%\System32\drivers\etc\hosts`，将登录域名指向本机：

```text
127.0.0.1 api.rf4game.ru
127.0.0.1 api.rf4game.com
```

也可以在 launcher 控制中心切换 hosts 指向。使用自动切换时，launcher 通常需要以管理员权限运行。

## 4. 启动服务

双击 `启动服务器.cmd`，或运行：

```powershell
bin\launcher.exe
```

打开 `http://127.0.0.1:9500/`，等待 `seed`、`gameserver`、`gateway` 和 `admin` 就绪。首次运行会自动初始化本地数据库。

## 5. 启动游戏

在控制中心保存 `rf4_x64.exe` 的绝对路径，然后点击“启动游戏”。

默认管理后台也通过控制中心的 `/admin/` 地址提供。Windows 发布包的默认管理员为 `admin` / `admin123`，应在配置中及时修改。

## 常见问题

### 客户端无法登录

检查 hosts 是否指向正确地址、证书是否已安装到受信任根证书、443 和 9341 端口是否被占用。

### 服务没有就绪

查看控制中心日志和仓库根目录下的 `logs/`。如果启动器被其他进程覆盖，可以在 `/api/status` 中检查运行中的构建版本和检出路径。

### 预览版升级后数据异常

先停止所有服务，再从备份恢复 `data/`、`config.yaml` 和 `certs/`。不要用空数据库覆盖已有存档。

## 下一步

- [部署方式](./deployment.md)
- [管理后台](../gameplay/admin.md)
- [完整部署文档](https://github.com/OpenFisherCommunity/rf4_server_simulator/blob/main/docs/deploy.md)
