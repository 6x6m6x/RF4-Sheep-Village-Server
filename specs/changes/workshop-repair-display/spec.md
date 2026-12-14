# Workshop repair display fixes

Status: done

## Problem Statement

Reel damage, part icons, and workshop repair quotes do not consistently reflect installed part condition or repair operations.

## Solution

Workshop list, diagnostics, and repair settlement use consistent part identity, durability, and server-side pricing.

## User Stories

1. Players can see the real condition of a damaged reel and worn parts.
2. Each part displays its matching icon and a quote consistent with order confirmation.
3. Full-condition parts quote zero; client quotes cannot alter server charges; body and part repair are not double-charged.

## Implementation Decisions

- Update workshop list, diagnostics, pricing, and repair logic in internal/gameserver; preserve protocol object shapes.
- Protocol reference: docs/official-protocol-workshop.md; 21/1 f2 is fixed at 4 and f3 contains part categories.
- No schema or static database changes; no migration.
- Unify server-side price calculation across 21/2, preview, and settlement.
- Use fixed replacement prices for guides, bearings and spools per [the user guide](https://rf4game.jp/userguide/). Scale other repairs by wear. Model prices are simulator estimates.
- Record lock overload on the installed gear in the existing damage transaction. For old zero-condition reels with no exhausted component, attribute the break to the gear if present. Keep a body-only option for missing mechanisms.
- Advertise worn categories in 21/1 and retain all installed parts in 21/2. Keep slot identity across changes and reject mismatched categories.
- There is no migration. Reverting the code does not undo wear or payments already saved by players.

## Testing Decisions

- SQLite behavior tests cover broken reel body, part wear, and repaired state.
- Decode 21/1 and 21/2 to verify fields, part identity, condition, and quote.
- Use static part definitions and hand-calculated prices to verify quote and charge agreement.
- These regression tests should fail after rollback.
- 2026-12-13 verification passed. The focused workshop, reel break and snapshot tests took 14.537s. `go test ./...` passed (gameserver 340.915s), as did `go vet ./...`, `go build ./...` and `git diff --check`.

## Out of Scope

- No changes to fishing wear, break decisions, protocol types, or unrelated shop prices.

## Further Notes

- [Fact] The original list sent the part count as f2. The updated list uses 4 and retains the ordinary U32 array required by docs/debugging-workflow.md for f3.
- [Fact] The old formula applied wear times 500 to every part. The new calculation uses the installed model's estimated replacement price, with the previous 500-cent basis retained for oil service and standalone body repairs. Proportional repairs retain the 100-cent minimum. No trade-in credit is offered or deducted.
- [Unverified] Tests cover the server's slot GUID and model data. Actual icon rendering and exact official prices still need client samples.
