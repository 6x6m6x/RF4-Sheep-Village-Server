# RF4 Sheep Village Server

[中文](README.zh.md) · [Français](README.fr.md)

**An independently maintained LAN server simulator for the fishing game client 4.0.25034.**

Play a fishing life on your own computer, from rigging, bait selection, casting, and fighting fish to progression, crafting, quests, and collecting. The project is intended for LAN play, learning, research, and trusted-LAN deployment, and is maintained independently from any upstream release cycle.

> This project derives from the open-source project `rf4_server_simulator` (MIT); subsequent modifications are released under **GPLv3**, and the upstream copyright notice is retained in [NOTICE](NOTICE) as required by the MIT license. The project is free and open source; no server, bundle, or installation service is sold.
>
> This is a server simulator and does not include the game client. The current compatibility target is **4.0.25034**.

## Versioning and upgrades

Version format: `RF4YC-YYYYMMDD-N` (date plus the Nth build of that day). Current version: **RF4YC-20261211-2**. Upgrades are performed by **overwriting the server package**; the project does not phone home for update checks, does not offer automatic downloads, and does not bundle any third-party launcher.

## What you can play today

| Area | Features |
| --- | --- |
| **Fishing and exploration** | Float, bottom, lure, and marine fishing; map travel, boat rental, multi-rod and multi-hook rigs; casting, bites, hooking, fighting, landing, and release. |
| **Finding and attracting fish** | Bait preferences, weather and diel bite windows, water layers and spot environment, fish distribution, groundbait and PVA, big-game hunting, marine sonar schools. Some rules require admin tuning. |
| **Tackle and crafting** | Rig assembly and disassembly, lure hook swaps, handmade leaders and groundbait, recipe templates; gear load, durability and fight wear, workshop diagnostics and repair. |
| **Progression and challenges** | Levels, experience, skill and gear bonuses, level-up gifts, achievements, qualification quests and selected events, happy hour. |
| **Collection** | Catch records, rare fish encyclopedia, water trophies, species milestones, card drops and albums, card selling and sealing rewards. |
| **Daily life and trade** | Shop purchases and returns, fish market, cafe orders, food and drinks, campfire, crafting, mail attachments, house storage and loot boxes. |
| **In-game assistants** | Fish query assistant for species, bait and area advice; gear assistant for no-break protection or stamina reporting. |
| **Local management** | Launcher for service control, logs and game start; web admin for roles, inventory, skills, shop, bite rules, bait rules and mail. |

For mechanisms, switches, and scope, see [Fishing mechanics](docs/gameplay.md), [Admin console](docs/admin-console.md), and the [Documentation index](docs/README.md).

## Quick start

### Windows: overwrite-install the server package

**No Go installation or manual build required.**

1. Obtain the packaged `*_含补丁_4exe.zip` from this project's releases and extract it fully into the server directory.
2. Prepare the **4.0.25034** client and follow the in-package instructions for local certificate trust and hosts setup. Details: [Windows package and client setup](docs/deploy.md).
3. Run `start-server.cmd` or `bin\launcher.exe`. Open the [local control center](http://127.0.0.1:9500/) and wait for the game services to be ready; local data is initialized on first run.
4. Save the `rf4_x64.exe` path in the control center, then click "Start Game". Characters and gameplay parameters can be adjusted in the same admin console.

An overwrite package updates only `bin/`, `server_data/static.sqlite3`, and `ref/`; `certs/` and `config.yaml` are left untouched. Back up player saves before updating; see [Data and backups](docs/deploy.md).

### Docker or source

From the repository root:

```sh
docker compose -f docker/compose.yaml up -d --build --wait
```

The Docker admin console is at `http://127.0.0.1:8080/`; the client needs separate configuration. See the [Docker Compose guide](docker/README.md) or [single-container guide](DOCKER.md).

For manual build, configuration, and startup, read the [Deployment guide](docs/deploy.md) and [build.ps1](build.ps1).

## Current status

- **Working**: local login, maps and characters, gear assembly, fishing settlement, progression and collection, trade and crafting, admin console; details are refined continuously.
- **Improving**: feel, balance and compatibility of gear/bait combinations, coverage of events and non-core systems, long-session stability.
- **Known limits**: some rules are locally simulated and do not fully replicate the original probabilities, ecology, economy, or all events; a protocol response does not mean the corresponding gameplay is complete. Other client versions are unverified.

Report issues and discuss in this repository's Issues. Contributions to mechanism research and regression tests are welcome.

## Documentation

- **Play and deploy**: [Deployment guide](docs/deploy.md) · [Docker Compose](docker/README.md) · [Docker single container](DOCKER.md)
- **Gameplay and admin**: [Fishing mechanics](docs/gameplay.md) · [Admin console](docs/admin-console.md) · [Cafe orders](docs/cafe_orders.md)
- **Development and debugging**: [Architecture](docs/architecture.md) · [Mechanism index](docs/mechanism-map.md) · [Debugging workflow](docs/debugging-workflow.md)
- **Full index**: [Documentation index](docs/README.md)

## License and scope

This project is licensed under the [GNU GPL v3.0](LICENSE). It derives from an MIT-licensed open-source project, and the upstream copyright and permission notice is preserved in full in [NOTICE](NOTICE) as required by the MIT license. Links to the upstream repository in technical documents are evidence references only and do not imply any dependency on or binding to upstream.

This project is for LAN play, learning, research, and trusted-LAN use. It is not a private-server operation or commercial service, and does not include the game client or unauthorized client assets. Please comply with applicable laws, game terms of service, and the rights of relevant copyright holders.
