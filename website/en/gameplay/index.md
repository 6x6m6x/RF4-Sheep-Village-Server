---
title: Gameplay overview
description: Main gameplay currently implemented by the RF4 standalone simulator
---

# Gameplay overview

The current `main` branch connects login, maps, tackle, fishing, progression, trading, collections, and administration. Check each release note for the exact stable or Preview scope.

| Area | Current content |
| --- | --- |
| Fishing and exploration | Float, bottom, lure, and sea-fishing flows; travel, boat rental, multiple rods, and multi-hook rigs. |
| Finding fish | Bait preferences, weather and time, depth and spot conditions, fish distribution, groundbait, and PVA. |
| Tackle and crafting | Rig assembly, hook changes, leaders, recipe templates, load, durability, diagnostics, and repairs. |
| Progression | Experience, skills, equipment bonuses, level gifts, achievements, qualification quests, and happy hours. |
| Collections | Catch records, rare fish, water trophies, milestones, cards, and albums. |
| Daily life and trade | Shops, fish market, café orders, food and drink, campfires, mail, storage, and loot boxes. |
| Administration | Characters, inventory, skills, shops, bite rules, bait rules, mail, and runtime state. |

## Current boundaries

- Some mechanics use local simulation and do not fully reproduce original probabilities, ecology, economy, or every event.
- A protocol response does not mean the corresponding gameplay is complete.
- Other client versions have not been verified.
- Fishing styles, equipment combinations, and long-session stability are still being refined.

## Continue reading

- [Fishing mechanics](./fishing.md)
- [Admin console](./admin.md)
- [Full gameplay documentation](https://github.com/OpenFisherCommunity/rf4_server_simulator/blob/main/docs/gameplay.md)
