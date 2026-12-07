---
title: Fishing mechanics
description: Rigging, bait, casting, bites, fights, and settlement
---

# Fishing mechanics

The main fishing loop starts with rig assembly and continues through casting, landing, bites, hook sets, fights, line retrieval, and settlement.

## Core flow

1. **Assemble** a rod, reel, line, hook, float, or lure.
2. **Choose bait** based on species, water, depth, weather, and time.
3. **Cast** and let the server validate the fishing method and tackle state.
4. **Receive a bite** when bait preference, environment, and fish distribution conditions match.
5. **Fight the fish** while the client presents pull and the server tracks load, durability, and the authoritative catch.
6. **Settle** the same fish in a transaction that updates the keepnet, records, and economy.

## Finding fish

The current implementation includes bait preferences, weather and day/night conditions, depth and spot environments, regional fish distribution, groundbait and PVA, and selected sonar fish groups.

Some rules must be enabled or adjusted in the admin console. Confirm the release and map before changing live bite rules.

## Tackle and rigs

- The rod instance and its `rig_component` projection are the source of truth.
- Load, strength, durability, and repairs affect usable state.
- Leaders, groundbait, recipe templates, and lure hook changes are supported.
- Fights, line breaks, and settlement must reference the same fish.

## State recovery

Fishing state is persisted. After a disconnect or reconnect, the server restores the active rod and fishing phase and resumes unfinished settlement work.

## Important limits

Mechanics documentation describes the current implementation, not a complete reproduction of the original game. Use captured traffic, code, and regression tests as the source of truth for protocol or probability changes.

## Full documentation

- [Gameplay mechanics](https://github.com/OpenFisherCommunity/rf4_server_simulator/blob/main/docs/gameplay.md)
- [Mechanism map](https://github.com/OpenFisherCommunity/rf4_server_simulator/blob/main/docs/mechanism-map.md)
- [Engineering capabilities](https://github.com/OpenFisherCommunity/rf4_server_simulator/tree/main/specs/capabilities)
