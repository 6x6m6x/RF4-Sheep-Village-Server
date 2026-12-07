---
title: Quick start
description: Run the RF4 standalone simulator from the Windows bundle
---

# Quick start

The Windows bundle does not require Go or a local build. It includes the server binaries, OFCL client tools, and local connection configuration.

## 1. Download and extract

Open [Releases](https://github.com/OpenFisherCommunity/rf4_server_simulator/releases/latest) and download the ZIP ending in `windows-amd64.zip`. Extract the whole archive before running it.

::: warning Do not download the source archive
Choose the built Windows ZIP, not `Source code`.
:::

## 2. Prepare the client

Prepare client version **4.0.25034** and read the included `快速开始.txt`.

The bundle contains a local test certificate at `certs/server.crt`. Follow the bundle instructions to install the public certificate under Trusted Root Certification Authorities. Do not share the private key.

## 3. Configure local hostnames

Edit `%SystemRoot%\System32\drivers\etc\hosts` as administrator and point the login hostnames to the local machine:

```text
127.0.0.1 api.rf4game.ru
127.0.0.1 api.rf4game.com
```

The launcher can also switch these hosts entries. Automatic switching normally requires administrator privileges.

## 4. Start the services

Run `启动服务器.cmd` or:

```powershell
bin\launcher.exe
```

Open `http://127.0.0.1:9500/` and wait for `seed`, `gameserver`, `gateway`, and `admin` to become ready. The first run initializes the local database automatically.

## 5. Launch the game

Save the absolute path to `rf4_x64.exe` in the control center, then select **Start game**.

The Windows bundle uses `admin` / `admin123` as the default administrator. Change it in the configuration before using the service beyond a local machine.

## Troubleshooting

### The client cannot log in

Check the hosts entries, trusted root certificate, and ports 443 and 9341.

### Services do not become ready

Review the control-center logs and the `logs/` directory. Check `/api/status` for the running build and source directory.

### Data breaks after a preview update

Stop all services and restore `data/`, `config.yaml`, and `certs/` from backup. Do not replace an existing save with an empty database.

## Next steps

- [Deployment](./deployment.md)
- [Admin console](../gameplay/admin.md)
- [Full deployment guide](https://github.com/OpenFisherCommunity/rf4_server_simulator/blob/main/docs/deploy.md)
