---
title: Deployment
description: Windows, Docker, and source deployment
---

# Deployment

Choose the Windows bundle for normal play, Docker for an isolated runtime, or a source build for development and customization.

## Windows bundle

1. Download the Windows ZIP from [Releases](https://github.com/OpenFisherCommunity/rf4_server_simulator/releases/latest).
2. Extract the full archive.
3. Follow the included `快速开始.txt` to configure the certificate and hosts.
4. Run `启动服务器.cmd` or `bin\launcher.exe`.
5. Open `http://127.0.0.1:9500/` and configure the game path.

## Docker Compose

From the repository root:

```sh
docker compose -f docker/compose.yaml up -d --build --wait
```

The Docker admin interface defaults to `http://127.0.0.1:8080/`. Configure and start the client separately.

See the [Docker Compose guide](https://github.com/OpenFisherCommunity/rf4_server_simulator/blob/main/docker/README.md).

## Build from source

Source builds require Go **1.27.3** or newer:

```powershell
powershell -ExecutionPolicy Bypass -File .\build.ps1
Copy-Item config.example.yaml config.yaml
bin\seed.exe -config config.yaml
```

Start the server processes:

```powershell
bin\gameserver.exe -config config.yaml
bin\gateway.exe -config config.yaml
bin\admin.exe -config config.yaml
```

The source build creates the `gateway`, `gameserver`, `admin`, and `seed` commands. To use the admin console, run `bin\admin.exe` in another terminal; it defaults to `http://127.0.0.1:8080/`. The launcher, join tool, and client diagnostics come from [OFCL](https://github.com/OpenFisherCommunity/OFCL).

## Default ports

| Process | Port | Purpose |
| --- | ---: | --- |
| `gateway` | 443/TCP | HTTPS login |
| `admin` | 8080/TCP | Standalone admin console for source or Docker deployments |
| `gateway` | 9341/TCP | Realtime game connection |
| `gameserver` | 9401/TCP | Internal gateway tunnel |
| `launcher` | 9500/TCP | Control center and `/admin/` proxy |
| `gateway` | 9501/TCP | Health, metrics, and profiling |
| `gameserver` | 9502/TCP | Health, metrics, and profiling |

## Required configuration

- `gateway.advertise_host`: address the client can reach for realtime traffic.
- `gateway.login_domain`: primary login hostname.
- `gateway.tunnel.psk` and `game.tunnel.psk`: set the same non-empty value.
- `admin.jwt_secret` and `admin.password`: replace before exposing the service.
- `sqlite.static_path`: keep it pointed at the supplied read-only static database.

`config.yaml` is ignored by Git. Do not commit runtime configuration or secrets.

## Data and backups

- `data/rf4server.db`: player data.
- `config.yaml`: local configuration.
- `certs/`: local certificate and private key.

Stop the server before an upgrade and back up all three. Never upload databases, private keys, tokens, or personal paths.

See the [full deployment guide](https://github.com/OpenFisherCommunity/rf4_server_simulator/blob/main/docs/deploy.md).
