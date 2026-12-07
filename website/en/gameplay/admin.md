---
title: Admin console
description: Control Deck, player management, and runtime configuration
---

# Admin console

The admin console manages local characters, items, and gameplay settings. The Windows bundle exposes it through the OFCL control center at `/admin/`.

## Entry points

After starting the server, open:

```text
http://127.0.0.1:9500/
```

Docker deployment defaults to:

```text
http://127.0.0.1:8080/
```

## Main features

- Character profiles, levels, balances, and state.
- Inventory, tackle, skills, and achievements.
- Shop catalog, stock, pricing, and issue controls.
- Bite rules, bait rules, weather, and gameplay parameters.
- Mail, attachments, competitions, and events.
- Kick, ban, character deletion, and audit history.
- Process control, logs, and health checks.

## Default credentials

The Windows bundle defaults to:

```text
Username: admin
Password: admin123
```

::: danger Local use only
The default password and `admin.jwt_secret` are only suitable for a local development environment. Replace them before any trusted-LAN deployment.
:::

## Network boundary

- The standalone admin interface defaults to `127.0.0.1:8080`.
- LAN access requires firewall rules, a strong password, and a trusted network.
- Do not expose admin, tunnel, or profiling ports directly to the internet.

## Related documentation

- [Admin console reference](https://github.com/OpenFisherCommunity/rf4_server_simulator/blob/main/docs/admin-console.md)
- [Deployment and security](https://github.com/OpenFisherCommunity/rf4_server_simulator/blob/main/docs/deploy.md)
- [Configuration template](https://github.com/OpenFisherCommunity/rf4_server_simulator/blob/main/config.example.yaml)
