// economy.go — Story 7: the kill-bounty economy.
//
// Rules implemented here (and wired in world.go/combat.go):
//
//   - Pool: World.resources is the player's single kill-bounty pool,
//     published as WorldSnapshot.Resources (the contract field, declared
//     from day one, is finally wired). It starts at 0 — no launch capital —
//     so a run with zero kills can never build anything.
//   - Bounty: killZombie — the single death hook both combat paths share
//     (unit auto-defend and tower auto-attack) — credits KillBounty to the
//     pool. A unit kill and a tower kill are the same event at this seam,
//     so both pay.
//   - Spend: placeWall / placeTower check the pool BEFORE touching any
//     state and reject silently when it is short — same no-op pattern as
//     removeStructure/demolish (no cell change, no dirty mark, pool
//     untouched, return false; commands carry no reject channel). The
//     costs come from the contract (contract.WallCost / contract.TowerCost —
//     the single source of truth the sim and client share). The sim
//     spends no undocumented prices.
//   - Demolish refunds NOTHING (documented choice): a wall/tower is a
//     one-time purchase. Removal (removeStructure) is pure cell-layer
//     work — the cost stays spent, so misplaced structures are not free
//     money. Matches the Story 6 demolish rule (removal re-paths only).
//
// Balance notes (documented derivation, user to tune after playtest):
//
//   - Wave N spawns 1 + floor(1.2^(N-1)) zombies at the default
//     WaveGrowth = 1.2: Wave 1 = 2, Wave 5 = 3, Wave 10 = 6, Wave 20 = 32,
//     Wave 30 = 198 (defaults per game/waves.go; the epsilon guards float
//     error). Cumulative spawns through wave 5 = 11, through wave 10 = 32,
//     through wave 20 = 197.
//   - Throughput: 4 initial units kill <= 1 zombie/unit/tick (claim-based
//     distinct targets, unitDamagePerTick = ZombieHP); a tower kills 1
//     zombie per ceil(ZombieHP/TowerDamagePerTick) = 5 ticks (6 dmg vs
//     30 HP, one target per tower per tick).
//   - KillBounty = 10 with the ruled contract costs (WallCost = 50,
//     TowerCost = 150, lead-approved S7-SIM-001): a wall = 5 kills (early-
//     wave affordable — ~5 kills of efficient play covers it, around
//     wave 2–3), a tower = 15 kills (late-game requires kill efficiency —
//     cumulative full-efficiency income through wave 10 = 32 kills × 10 =
//     320, so two towers at 300 sit just under that umbrella). Income
//     scales linearly with actual kills, so idle play accrues 0 no matter
//     how large the wave — the only route to a late-game build is kill
//     efficiency. Wall/tower ratio = 3:1, consistent with HP (10 vs 40)
//     and tower DPS vs 0. A fuller derivation is in the S7-SIM-001
//     request and the story/7 commit message; values are provisional —
//     the user tunes after playtest.
package game

// KillBounty is the resource pool credited per zombie killed — auto-
// collected, no pickup mechanic (DESIGN.md "A. Kill bounty"). The build
// costs themselves live in the contract package (single source of truth);
// this constant is intentionally not duplicated there yet.
const KillBounty int64 = 10
