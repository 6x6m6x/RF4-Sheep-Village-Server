---
title: Guide overview
description: Install, deploy, and connect the RF4 standalone simulator
---

# Guide overview

This guide is for players and trusted-LAN administrators who want to run `rf4_server_simulator`. Start with the Windows bundle unless you specifically need containers or a source build.

## Choose a deployment

| Scenario | Recommended option | Entry |
| --- | --- | --- |
| Local play | Windows bundle | [Quick start](./quick-start.md) |
| Container or NAS | Docker Compose | [Deployment](./deployment.md) |
| Custom build | Build from source | [Deployment](./deployment.md) |
| Trusted LAN | Bundle or container with client network configuration | [Deployment](./deployment.md) |

## Before starting

- Use client version **4.0.25034**.
- Point the login hostnames to your gateway and only edit hosts on devices you control.
- Treat the generated certificate as local test material and never share the private key.
- Replace default admin credentials and secrets before exposing the service to a LAN.
- Back up `data/`, `config.yaml`, and `certs/` before updating.

## Runtime chain

The standard Windows bundle starts and supervises:

1. `seed` initializes migrations, static data, and the default admin.
2. `gameserver` handles gameplay, economic transactions, and player data.
3. `gateway` handles login, realtime sessions, frames, encryption, and keepalive.
4. `admin` provides the administration API and embedded interface.

The local control center defaults to `http://127.0.0.1:9500/`.

## Continue reading

- [Quick start](./quick-start.md)
- [Deployment](./deployment.md)
- [Admin console](../gameplay/admin.md)
- [Debugging](../development/debugging.md)
