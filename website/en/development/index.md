---
title: Development
description: Technology stack, repository structure, builds, and contribution entry points
---

# Development

The project is primarily written in Go, stores local data in SQLite, and provides a web admin console plus OFCL client tools.

## Technology

| Layer | Implementation |
| --- | --- |
| Server | Go 1.27.3+, pure-Go SQLite driver |
| Protocol | HTTPS login, realtime TCP, framing, RC4, ACK, and response contracts |
| Data | SQLite WAL; writable player data and read-only static data |
| Admin | Go API with an embedded web interface |
| Client tools | OFCL launcher, join tool, control center, and diagnostics |
| Documentation | VitePress |

## Local checks

```powershell
go test ./...
go vet ./...
go build ./...
```

Behavioral changes should include tests at the appropriate layer and a clear rollback rationale.

## Repository map

```text
cmd/gateway          Login, realtime, and protocol entry point
cmd/gameserver       Gameplay, economy, and player data
cmd/seed             Database initialization and static import
cmd/admin            Standalone admin process
internal/proto       Protocol byte layer
internal/gateway     Sessions, encryption, keepalive, and connection management
internal/gameserver  Command handlers and gameplay flows
internal/store       SQLite storage and migrations
internal/admin       Admin API and embedded interface
docs/                Repository documentation
website/             VitePress documentation site
```

## Contributing

1. Read the [contribution guide](https://github.com/OpenFisherCommunity/rf4_server_simulator/blob/main/CONTRIBUTING.md).
2. Read the [repository constraints](https://github.com/OpenFisherCommunity/rf4_server_simulator/blob/main/CLAUDE.md).
3. Start with an issue, a documentation correction, or a focused regression test.
4. Keep the diff minimal and never commit runtime configuration, databases, certificates, or captured data.

## Continue reading

- [Architecture](./architecture.md)
- [Debugging](./debugging.md)
- [Mechanism map](https://github.com/OpenFisherCommunity/rf4_server_simulator/blob/main/docs/mechanism-map.md)
