---
title: Architecture
description: Gateway, game server, storage, and admin relationships
---

# Architecture

The standard runtime uses the OFCL launcher to supervise `seed`, `gameserver`, `gateway`, and `admin`. The game client logs in over HTTPS and connects to the gateway over realtime TCP.

## Component relationships

```text
Game client
   │ HTTPS :443 login
   │ TCP :9341 realtime
   ▼
gateway
   │ Login and token
   │ Framing / RC4 / ACK / keepalive
   │ Internal tunnel :9401
   ▼
gameserver
   │ Command dispatch / push guards
   │ Gameplay / economy / settlement
   ▼
SQLite player database
   +
Read-only static database

OFCL launcher :9500
   │ Process supervision / logs / health
   └─ Admin proxy /admin/
```

## Responsibility boundaries

- **gateway** owns transport, sessions, encryption order, and client connections.
- **gameserver** owns gameplay rules, economic transactions, persistence, and response contracts.
- **store** owns database access, migrations, static-library isolation, and transactions.
- **admin** owns the management API and embedded interface.
- **OFCL** owns the client entry point, process supervision, LAN connection, and diagnostics.

## Reliability rules

- World time uses real UTC on both login and realtime paths.
- Responses pass contract checks, and list fields use empty arrays instead of `null`.
- Rewards, settlement, purchases, and charges use transactions and idempotent receipts.
- Runtime code never writes to the read-only static database.
- Rig assembly, fights, and settlement reference the same rod and fish.

## Related documentation

- [Full architecture](https://github.com/OpenFisherCommunity/rf4_server_simulator/blob/main/docs/architecture.md)
- [Protocol contract](https://github.com/OpenFisherCommunity/rf4_server_simulator/blob/main/specs/capabilities/protocol-contract.md)
- [Storage and idempotency](https://github.com/OpenFisherCommunity/rf4_server_simulator/blob/main/specs/capabilities/store-and-idempotency.md)
