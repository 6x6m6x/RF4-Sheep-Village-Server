# Location-scoped chat and player notifications

Status: done

## Problem Statement

Players in different zones of the same map shared public messages and the Players list. Connected clients did not immediately see players arrive or depart. Qualified catches and attained levels were missing from location chat. An incorrect social/move response also prevented the client from installing its current channel.

## Solution

Separate chat and real players by zone within each map, retaining both virtual assistants. Update the Players tab on arrival and departure without requiring chat activity. Announce qualified catches in their bite-time zone and attained levels in the player's current zone, using the existing client protocol without changing the client.

## User Stories

1. Players see only players in their zone, plus both assistants; another zone on the same map has a separate chat.
2. An open Players list updates when another player enters, leaves, travels or disconnects.
3. Repeated reports of the same zone and replacement connections do not cause duplicate membership changes. A UID remains present while another connection occupies that zone.
4. Qualified catches retain their bite-time zone across movement, additional hooks and pending-fish restoration.
5. A catch batch announces its final attained level once. Replaying settled fish repeats neither rewards nor announcements, while a newly settled additional fish still refreshes progress.

## Implementation Decisions

- Route by authoritative map plus the session channel reported through 24/1. Snapshot the session registry under its mutex, then resolve locations and enqueue outside that mutex. Counts use unique real-player UIDs.
- Keep 24/4 implemented as the existing u32 member array, with both assistants. Share the existing 402 channel builder between 24/1, 24/2 and 24/3. As confirmed by tools/proto.ps1 and native code, social/move must return a non-null 402 with f0 matching the channel ID and f1 matching the requested location.
- Send 24/28 on entry and 24/29 on departure: args(524)[u32 UID, string channel ID]. Only explicit nonempty 24/1 reports establish membership; login defaults are not active zones. Serialize registration, replacement, zone reports, travel and removal with the membership mutex. Copy known channel state on same-token replacement without another join. Cross-map travel clears all of the UID's active zones, sends only old-map departures and waits for the destination 24/1 before joining.
- Follow a consecutive batch of delivered membership deltas with one 24/31 args(524)[string same channel ID]. Flush before ordinary messages and after at most 64 items. This supported notification reselects the public channel through 24/2 and replaces the separate cached 24/4 model. Membership deltas alone do not refresh that cache.
- Use one bounded FIFO per recipient, with 64 pending items, plus one separate coalesced refresh slot. Drop excess 24/27 messages without disconnecting the recipient. If a membership delta cannot be queued, retain a full-snapshot refresh in the separate slot. Reject queued events for a different current map or zone. All socket writes and socket-failure teardown run on the recipient worker, never on a broadcaster. Contract rejection drops only the rejected message; keep protocol guards enabled. Limit each session to eight public-chat requests per second and trim/limit channel names to 128 bytes.
- Use 24/27 args(524)[401 message, empty string location, u32 zone-player count] for public chat, catch alerts and level-up alerts. Retain the empty location after the two-client compatibility check. Recipient selection and queue metadata use the real map and zone, and stale queued events are rejected before delivery. This bypasses the client's nonempty-location filter; already-sent messages cannot be filtered by zone on the client. Keep 24/28, 24/29 and 24/31 channel IDs unchanged. Preserve author UID and catch kinds 3/26/25 for Grade 2/3/4+, including the plain-text fallback.
- Level-up SAY text contains only the attained-level phrase: the client supplies the author prefix from the UID. Guard unattached sessions and retain self-delivery when the sender is not registered. Text follows the existing server chat language; no per-client language negotiation is added.
- Snapshot LocChannel with LocLevel at bite time, copy it to additional fish, and persist it in pending-fish JSON. No schema migration is required. Old JSON remains readable and falls back to the current zone, without broadcasting across the map.
- Announce only newly settled catches. Aggregate progress notifications across primary and additional fish, ignoring replayed receipts independently. Emit one final-level chat message and level push if any fresh result raises the level; refresh the profile when any result is fresh. Preserve reward calculations and transaction/receipt protection. Remove the superseded extra-fish maximum-level helper.
- Keep focused location diagnostics at Debug level, without tokens or message contents. Remove the temporary per-session diagnostic flag. Add no runtime dependencies.

## Testing Decisions

- Protocol tests decode real tunnel envelopes and exercise social handlers. Expectations use literal command IDs and argument types; all three 24/27 message types require an empty string location while membership updates retain their channel IDs. Zone-isolation and stale-queue tests verify routing separately from the wire location.
- TestLocationMemberNotificationsAfterChannelMove exercises the handshake, second-player arrival and departure. Its simulated public-list cache changes only through the literal 24/31 -> 24/2 -> 24/4 path. Assert both assistants remain, the entering UID appears and the departing UID disappears. Validate delta-before-refresh ordering and both wire shapes.
- Cover separate zones on one map, another map, unique counts, multiple connections per UID, same-token replacement, travel, public messages, level announcements with UID and no duplicated name, and bite-time catch routing. Catch announcements intentionally remain in the bite-time zone: an angler who has moved away does not receive a second announcement in the new zone.
- Exercise actual Session.Close, slow gateways, failed-tunnel cleanup, FIFO ordering, old-zone rejection and queue overflow. Use one reader per fixture and FIFO markers rather than sleeps to assert absence.
- Regression cases verify no default-zone login joins or unknown-zone departures, one join after concurrent duplicate zone reports, realistic nav4 destination zones with an old-zone decoy on the new map, bounded chat overload without disconnection, membership repair despite a full chat queue, one refresh for a prequeued 32-member burst, invalid-message rejection without teardown, channel input limits and chat rate-limit recovery.
- The real SQLite restart test verifies pending LocChannel and fish identity survive restoration. Progress tests cover level boundaries, multi-level advancement, normal catches, additional hooks and receipt replay. TestProgressNotificationsReplayPrimaryWithFreshExtra reproduced a missing announcement before the review fix and passes afterwards, also checking that a subsequent replay emits no progress notifications or extra XP.
- Previously executed Go-overlay mutations for zone filtering, channel acknowledgement and catch snapshots failed their designated assertions. Four refresh mutations (join-only, absent refresh, wrong channel, wrong argument type) each failed the membership regression.
- Validation of the empty-location implementation: go test ./... -count=1 -parallel=2 -timeout 10m passed (gameserver: 168.680s); go vet ./... and go build ./... passed. go run ./tools/doccheck reported 0 issues; git diff --check passed. Rebuilt bin/gameserver.exe for the user to test.
- go test -race was attempted, then retried with CGO_ENABLED=1; the retry could not build runtime/cgo because gcc is not installed. No race-detector result is claimed.

## Real-client validation

On 2026-12-07, the user confirmed that the requested scenarios also passed with two real clients using the rebuilt empty-location implementation. Client compatibility baseline: 4.0.25034. These are user-reported results, not independently observed by the agent.

| Scenario | User-reported result |
| --- | --- |
| Same map and zone: A sends public chat | Both clients see the message. |
| Same map and zone: catch alert | The other client sees the alert. |
| Same map and zone: level-up alert | The other client sees the alert; the player name is not duplicated. |
| Different zone or map | The other client does not see public chat, catch alerts or level-up alerts from the source zone. |

The user had also confirmed immediate arrival and departure visibility earlier on the same date. No screenshots, recordings or correlated protocol traces were supplied for the empty-location check. The implementation therefore retains the established empty-string 24/27 behavior and does not rely on equality between a nonempty wire location and the client's selected channel. Chat history, input and open-tab preservation were not independently verified.

## Out of Scope

Offline history, persistent notification delivery, private channels, geographical validation of client zone reports, client binary/plugin changes, and catch reward changes.

## Further Notes

- [Fact] RE and native cross-references establish that 24/28 and 24/29 change a membership UID set, while the public Players widget uses a separate 24/4 snapshot. Its 60-second cache lifetime does not guarantee a periodic reload.
- [Fact] Read-only inspection of both running clients found the second UID in the first client's membership set but absent from its public-list cache.
- [Fact] Native handlers for 24/30 and 24/31 accept a string room ID, compare it with the current channel ID, and reselect the public channel through 24/2. The implementation uses 24/31. This is channel reselection, not a direct cache-invalidation command.
- [Fact] The initial join-only experiment refreshed entry but left departure stale. Server 24/4 responses already correctly excluded departed players. Sending the refresh after both delta types resolved the reproduced UI issue, as confirmed by the user.
- [Fact] Null-message 24/27 is unsafe because the native filter dereferences the message. No fake messages, relaxed guards, forced reconnects or client patches are used as the normal refresh mechanism.
