# Cities and Zombies — Game Design

*Expandable design: starts as a simple single-player game, grows into multiplayer once the single-player core is playable.*

## Core Concept

- Player builds and protects one or multiple cities.
- Every 10 seconds a new zombie wave spawns, each wave slightly bigger than the last.
- Zombies run towards the nearest target and start attacking it.
- Simple pixel representation: **green pixel = zombie**, **blue pixel = player/city**.

## Why Go

- Goroutines and channels handle thousands of entities cheaply (flat slices of structs, not per-entity goroutines).
- Single static binary — easy distribution for single-player, no runtime needed.
- One language, one module for client + server + simulation when multiplayer arrives.
- Pixel-grid rendering is trivial and fast enough for large maps.

## Architecture (built for expansion from day one)

```
/game      pure simulation: world state, waves, pathing, combat
           — no I/O, no networking, deterministic fixed tick
/server    hosts the simulation (in-process for MVP, socket later)
/client    renders state: green/blue pixel grid
```

Because the simulation has zero I/O, "multiplayer later" means running the same
sim on a server, sending views to clients, and accepting commands. No rewrite.

## Core Mechanics

- **World**: 2D grid, 1 cell = 1 pixel. Cities are clusters of cells with HP.
- **Waves**: timer-based (10s). Wave size grows, e.g. `N = wave` or `N = wave * 1.1`. Spawn at random edge cells.
- **Targeting**: zombies run toward nearest target.
  - v1: scan city cells directly (fine for a handful of cities).
  - Later: spatial hash or BFS flow-field from cities (handles walls/obstacles for free).
- **Rendering**: blit the grid directly. Green = zombie, blue = player, red = attack frame.
- **Multiplayer path**: server-authoritative sim at fixed tick; clients send intents
  (build, move, attack), server broadcasts visible state. Later: co-op, sharding, leaderboards.

## First Version (MVP) Scope

1. Window/terminal showing the grid, one blue city in the middle.
2. Wave timer: every 10s, growing count of green dots.
3. Zombies move toward the city and damage it on arrival.
4. Basic player action: build/place defenses (walls redirect, towers kill).
5. Lose condition: city HP reaches 0. Win condition: survive N waves (tunable).

## Missing Info Analysis — what we still don't know

Legend: **[ASK]** = only the designer can decide · **[ASSUME]** = safe default proposed, confirm or override

### A. Gameplay rules (blocks the simulation design)

- **[DECIDED] Player actions**: **RTS approach** — movable player units + buildable towers/structures. Player issues commands (move, attack, build); simulation resolves them.
- **[DECIDED] Economy**: **A. Kill bounty for v1** — killing zombies grants resources, auto-collected. **B. Gathering nodes as first expansion** (depleting nodes force expansion → makes multiple cities a gameplay decision).
- **[DECIDED] Win condition**: **Endless + score.** Loss = all cities destroyed. Score drives run history and, later, leaderboards.
- **[ASSUME] Difficulty curve**: wave size `1 + floor(wave * 1.2)` (mildly superlinear, capped growth). Affects fun at minute 10 — tune by playtesting.
- **[DECIDED] Zombie variety**: **interface from v1, one implementation for v1.** Define the zombie behavior interface now (e.g. `decideTarget()` / movement contract); ship exactly one concrete type. Later variety = new implementations of the same interface, zero redesign. Same discipline as the Aggro-Memory-Readiness rule: seams exist, behavior stays minimal.
- **[DECIDED] Fog of war**: **not in v1 — expansion material.** No vision tracking in the simulation; the client renders the full grid.
- **[ASSUME] Movement**: 8-directional grid movement, 1 step per tick per zombie; staggered so thousands don't move in lockstep.
- **[DECIDED] Targeting priority**: zombies **hunt player units first**; when no unit is within aggro range, they fall back to structures/cities via the flow-field. Implemented as a per-zombie distance check: nearest unit within `aggroRadius` (tunable, e.g. 20–30 cells) → chase it; otherwise follow the structure flow-field. The "too far away" weight = aggroRadius itself, so it's one tunable number rather than a weight formula.
- **[DECIDED] Combat resolution**: zombies attack and destroy walls (and towers — same rule: any defensive structure is chewable). Attack = adjacent-cell damage per tick. Flow-field treats walls as high-cost cells, so "zombies attack walls" falls out of pathing almost for free.
- **[ASSUME] "Nearest target"**: nearest *city cluster* by flow-field distance (Manhattan for v1, upgraded to BFS with obstacle avoidance). Cities share one zombie pool — every zombie globally targets the nearest city, which naturally makes multiple cities a late-game expansion.

### B. Technical facts (mostly decidable now)

- **[DECIDED] Rendering v1**: **Option A — terminal via ANSI escape codes.** Option B (GUI window) is added when necessity arises; rendering sits behind the client interface, so the swap is an implementation, never a redesign. Consequence for v1 input: keyboard/hotkey commands only (mouse comes with Option B).
- **[ASSUME] Tick rate**: 10 ticks/sec (100 ms). Wave clock = every 100 ticks. Keeps sim decoupled from render framerate.
- **[ASSUME] Map**: 200x150 cells (fits any terminal window; 30k cells). Spawn: all four edges, random cells.
- **[DECIDED] Go version/tooling**: **Go 1.26** (user's local version; server toolchain is 1.27.5, backward compatible — `go.mod` declares `go 1.26`). Single module `citiesandzombies`, stdlib only for v1 (no dependencies until rendering needs them).
- **[ASSUME] Save/load**: not in v1. Session = process lifetime. Design the state as plain structs so gob/JSON serialization is trivial later.
- **[OPEN] Where does the code live?** Local folder for now; push to GitHub later (credentials for blueeberry0o are on file). Repo name suggestion: `cities-and-zombies`.
- **[OPEN] Testing/CI**: unit tests for wave scheduling + pathing are cheap and worth it; CI (GitHub Actions) optional for v1.

### C. Product/scope facts (need the owner)

- **[ASK] Target platform for v1**: this Linux box only, or also Windows/macOS players? (Go cross-compiles trivially, but terminal rendering looks different per OS — another argument for GUI sooner rather than later.)
- **[ASK] Definition of "playable point"**: what signal triggers starting the multiplayer work? Suggest: "I play a 10-minute session and would play a second one."
- **[ASK] Art direction ceiling**: confirmed pixels-only forever (fits the aesthetic and the renderer), or will sprites/tiles ever be needed? Affects how abstract the client interface must be.

### Decision summary

1. ~~Player actions~~ → **DECIDED: RTS** (movable units + towers)
2. ~~Economy~~ → **DECIDED: kill bounty (A) for v1, gathering nodes (B) as expansion**
3. ~~Win condition~~ → **DECIDED: endless + score**
4. Terminal vs. GUI for v1 → sets first milestone size (and OS support story)

### Decisions log

| # | Decision | Status |
|---|----------|--------|
| 1 | Player actions = RTS (movable units + towers + walls) | DECIDED |
| 2 | Economy = kill bounty v1; gathering nodes (B) as expansion | DECIDED |
| 3 | Win condition = endless + score; loss = all cities destroyed | DECIDED |
| 4 | Zombies attack/destroy walls (structures are chewable) | DECIDED |
| 4b | Zombie targeting: hunt units first, structures when units out of aggro range | DECIDED |
| 4c | Aggro memory: instant revert in v1, but code shaped so memory can be added later without redesign (see Aggro-Memory-Readiness rule) | DECIDED (deferred by design) |
| 5 | Rendering v1 | DECIDED: Option A (terminal, ANSI) for v1; GUI window (Option B) added when necessity arises |
| 6 | Fog of war | DECIDED: not in v1, expansion material |
| 7 | Zombie variety | DECIDED: interface from v1, one implementation for v1 |
| 8 | Target platforms | OPEN (Go cross-compiles; terminal v1 runs on Linux/macOS/Windows Terminal — no code impact) |
| 9 | "Playable point" trigger for multiplayer work | DECIDED: human gusto — unpredictable by design, no formal trigger |
| 10 | Save/load, repo, tests | DECIDED: no save in v1; GitHub repo later; unit tests for waves/pathing |
| 11 | Color fallback: NO_COLOR set (any non-empty value), TERM unset/"dumb", or non-TTY stdout ⇒ monochrome mode (city = `#` glyphs, empty = space); color mode unchanged (256-color) | DECIDED (Story 1 fix, client-only, detection rule in client/color.go) |
| 12 | Clip window shows grid CENTER (city); zombie spawns live on grid BORDERS, so on terminals smaller than 200x150 zombies are off-screen by design — the status line (`tick | wave | alive`) is the pressure signal there. Zoom/scale/minimap views queued as expansion material | DECIDED (Story 2, user-confirmed playtest observation 2026-12-15) |
| 13 | Wave growth rate default 1.2 → 2.0, exposed as single tunable constant game.WaveGrowth (playtest feedback: alive climbed too slowly; user chose 2.0) | DECIDED (Story 2 playtest tuning 2026-12-15) |
| 14 | Snapshot buffers are ping-ponged on a 2-tick cycle with an append-only entity log as source of truth; contract doc states clients render the newest snapshot immediately and do not retain older ones across ticks | DECIDED (Story 3, lead implementation; contract.go doc amended) |
| 15 | Siege spreading: occupancy cap per cell (maxStack=4), rotation tie-break per zombie index, lateral shuffle when stacked — stacked groups spread over multiple fields; lone besiegers hold | DECIDED (user change request 2026-12-15) |
| 16 | UnitHP 60 → 200 (playtest 2026-12-15: clustered units focus-fired in seconds; longer HP gives reaction time and makes retreat-out-of-aggro-range a viable tactic) | DECIDED (Story 5 playtest tuning) |
| 17 | Unit cap: one unit per cell (zombies exempt, they stack via maxStack) — group move-to forms a one-per-cell queue — user change request 2026-12-16 | DECIDED (Story 5 playtest request) |
| 18 | Per-unit selection: TAB cycles the selected unit (client highlight); contract.CmdMoveTo carries Entity=<id> for per-unit move-to; Entity 0 stays the group command — user change request 2026-12-16 | DECIDED (Story 5 playtest request) |
| 19 | Selection hotkeys: digits 0-4 replace TAB cycling (0 = group command, 1-4 = n-th unit in simulation order; out-of-range digits ignored) — user change request 2026-12-16 | DECIDED (Story 5 playtest request) |
| 20 | Command flow is modeless and keyboard-only: digits 0-4 pick the selection, WASD/arrows move the target cursor at all times, Enter sends the move-to for the selection, Esc clears; the old 'm'-gated move-to mode and any mouse inclusion are removed — user change request 2026-12-16 | DECIDED (Story 5 playtest request) |
| 21 | Target cursor overlay inverts the cell's own content (reverse-video glyph / color block) instead of stamping a marker character; no stray '+'"'" under the cursor — user change request 2026-12-16 | DECIDED (Story 5 playtest request) |
| 22 | Zombie stack depth in no-color mode: graduated glyph alphabet z/Z/w/W for depths 1-4 (occupancy cap 4), derived from the entity log per frame — user change request 2026-12-16 | DECIDED (Story 5 playtest request) |
| 23 | Zombie stack depth in no-color mode reads as decimal digits 1-9 (occupancy cap maxStack raised 4 -> 9 so the digits cover every stack) — user change request 2026-12-16 | DECIDED (Story 5 playtest request) |
| 24 | Lateral shuffle fires only when a cell holds >= stackShuffleThreshold (4) zombies as seen pre-decrement: stacks <= 4 persist and read as depth digits on the siege ring; deeper piles still smear (Story 3 spreading preserved for big piles) — user change request 2026-12-16 | DECIDED (Story 5 playtest request) |
| 25 | Debug verification line toggled by g: zombie stack-depth histogram over visible cells + the cursor cell's own depth, so stack semantics can be checked against glyphs during playtesting — user change request 2026-12-16 | DECIDED (Story 5 playtest request) |
| 26 | Transaction log (client-side, append-only): one change line per tick (spawns/deaths/moves/hp, city HP, wave, over) + one-time baseline header (seed-less grid+city rect) + restart marker; -txlog flag picks the path, "off" disables; screenshots of a tick add info by pointing at its tick line — user change request 2026-12-16 | DECIDED (Story 5 playtest request) |
| 27 | Debug is an application flag (-debug), not an in-game switch: the transaction log and verification line exist only when the flag is set, decided once at startup so debug mode has zero per-tick cost when off; the g' hotkey and its in-game toggle are removed — user change request 2026-12-16 | DECIDED (Story 5 playtest request) |
| 23 | Chase phase respects maxStack occupancy cap (aggro piles never exceed the field cap; playtest log showed depth 13 before fix) | DECIDED 2026-12-16 |
| 37 | Towers are cell structures (KindTower; structure HP reuses the CellState.WallHP field): block zombie movement, chewed 1 HP/tick per adjacent zombie, auto-attack nearest zombie in TowerRadius at TowerDamagePerTick=6 (TowerHP=40); chew tension accepted: a lone zombie can never chew a tower down (the tower kills it first) — only a horde (~16+ enclosed) breaches one — user decision 2026-12-16 | DECIDED (Story 6) |
| 38 | Build modes: 'b'/'t' toggle wall/tower build mode; Enter places at the cursor and keeps the mode; Esc cancels; game-over restart rule wins; hint-line suffix [build:wall]/[build:tower]; tower glyph 'T' monochrome / bright magenta color — user decision 2026-12-16 | DECIDED (Story 6) |
| 41 | Wave-size growth is exponential: Wave N spawns 1+floor(b^(N-1)) zombies with b the -wavegrowth base (default 1.2, per-user choice); replaces the linear 1+floor(N*b); absurd bases clamp instead of overflowing — user change request 2026-12-16 | DECIDED (Story 2/8 tuning) |
| 40 | Input trace lines are structured and play-affecting only: cursor moves are not logged; build/tower events carry target=(x,y); move commands carry source=(x,y) (commanded unit cell, or floored unit centroid for group commands) and target=(x,y); entity= when non-zero; arrow keys (ESC [ A-D) move the cursor — user change request 2026-12-16 | DECIDED (Story 5/6 playtest request) |
| 39 | Building is free for v1; the kill-bounty economy and build costs arrive with Story 7 — user decision 2026-12-16 | DECIDED (Story 6) |
| 36 | End-line field order: hash= is the LAST field (validation digest closes the line) — user change request 2026-12-16 | DECIDED (Story 5 playtest request) |
| 35 | Minimal-log header line starts with '# start ' (legacy '# seed=' still parses); end marker reason names a defeat as 'lost' (game-over latch) instead of a quit cause — user change request 2026-12-16 | DECIDED (Story 5 playtest request) |
| 34 | Unit auto-defend throughput is 1 kill per unit per tick (UnitDamagePerTick = ZombieHP) with claim-based distinct targets; zombie→unit damage split out as ZombieDamagePerTick = 2 — user change request 2026-12-16 | DECIDED (Story 5 playtest request) |
| 33 | Ticks-between-waves is a startup argument (-waveinterval, default 100): per-World waveInterval field + SetWaveInterval; Wave N lands at tick N*interval; <=0 clamps to 1 — user change request 2026-12-16 | DECIDED (Story 5 playtest request) |
| 32 | Minimal-log terminal end marker: a '# end' line written once on clean exit (reason=ctrl-c|render-error|size) carrying final tick + HUD fields + a sha256 state-hash chain over every tick (entities+HUD+cell layer); txexpand validates the chain and HUD fields against its replay and ignores trailing garbage; SetMaxBytes caps log growth if a bug floods lines — user change request 2026-12-16 | DECIDED (Story 5 playtest request) |
| 31 | cmd/txexpand: headless log-expansion tool — reads a minimal transaction log (header + input trace) and replays it through the pure key→command state machine + deterministic sim at full speed (no UI layer, no fps gate) to regenerate the full per-tick transaction trace; restart markers split segments into fresh worlds — user change request 2026-12-16 | DECIDED (Story 5 playtest request) |
| 30 | Wave-size growth is a float argument (-wavegrowth, default 2.0): per-World waveGrowth field + SetWaveGrowth; Wave N spawns 1+floor(N*growth); <=0 clamps to a tiny positive — user change request 2026-12-16 | DECIDED (Story 5 playtest request) |
| 29 | Unit auto-defend is throughput-limited: each unit attacks ONLY its nearest in-radius zombie per tick (1 target/tick), so groups die as visible attrition instead of one simultaneous wipe tick; side effect: zombies now cross the unit kill-box and can reach the city, restoring stakes (no-input loss at ~wave 8, seed 42) — user decision 2026-12-16 | DECIDED (Story 5 playtest request) |
| 28 | Transaction log is minimal and reproducible: one-time header (seed, grid, city rect) + one input-trace line per input event (tick, keys, cmds, restart); per-tick diff lines removed because the sim is deterministic given (seed, input) — reproducible on demand — user change request 2026-12-16 | DECIDED (Story 5 playtest request) |
| 42 | Demolish: 'x' toggles a demolish mode in the Story 6 build-mode state machine (same shape as 'b'/'t', one Enter-confirms-the-cursor pattern): Enter emits contract.CmdDemolish at the cursor and KEEPS the mode (rapid removal); Esc cancels back to the move-to flow; digits 0-4 keep working inside the mode; arrows/WASD move the cursor; game-over restart rule wins; hint line lists 'x' in the always-visible base text plus a " [demolish]" suffix in the mode; removal is a pure cell-layer change — only player-built walls/towers are removable (city cluster, units, zombies, empty ground and anything else are untouched no-ops); removal marks the flow field dirty so the next tick re-paths; contract gains contract.CmdDemolish (append-only); the minimal log carries the "demolish" cmd= vocabulary so txexpand replays it — user change request 2026-12-16 | DECIDED (Story 6 demolish) |
| 43 | Build costs are contract constants (contract.WallCost=50, contract.TowerCost=150): the single source of truth for spend validation (sim) and cost display/pre-warn (client reads them live); values are lead-approved first guesses derived from the sim's own numbers (wall = 5 kills, tower = 15 kills at KillBounty=10; full-efficiency wave-10 income ~320 sits just over two towers) and are tuning material after user playtest; tuning happens via the request cycle, never by unilateral edits — request cycle S7-CLI-001 / S7-SIM-001, lead ruling 2026-12-17 | DECIDED (Story 7, lead ruling) |
| 44 | KillBounty=10 is a game-local sim constant (not contract-exposed: the client shows the pool via snapshot.Resources, it does not need the bounty); demolish refunds nothing — spend stays spent (one-time purchase semantics) — lead ruling 2026-12-17 | DECIDED (Story 7, lead ruling) |
| 45 | WorldSnapshot.Resources joins the sha256 state-hash chain as the 8th HUD field (replay validation must cover the economy; a resources desync now changes the digest). MIGRATION: pre-Story-7 logs recorded end-line hashes under the old 7-field encoding and can no longer be validated by current code (one-time, accepted) — lead ruling 2026-12-17 | DECIDED (Story 7, lead ruling) |
| 46 | Score formula (Story 8, game/score.go): Score = floor(ScoreWeight * (ScorePerWave*waves + ScorePerKill*kills + ScoreAliveBonus*cities-alive)) with ScorePerWave=100, ScorePerKill=10 (mirrors KillBounty), ScoreAliveBonus=250; cities-alive is a live 0/1 term in v1 (one city), so a fresh run publishes the 250 floor and the score drops by 250 exactly when the city falls — lead ruling: accept the literal semantics (honest, test-pinned; the alternative needs a terminal-state concept the snapshot does not carry). ScoreWeight (default 1.0) is the single tunable scale, per-World SetScoreWeight + -scoreweight CLI flag (parity with -wavegrowth); component weights are named constants, tuning material after user playtest — lead ruling 2026-12-17 | DECIDED (Story 8, lead ruling) |
| 47 | Run history (Story 8, client/history.go): in-memory, no save, cap 10, newest-first; a run is recorded once on the game-over rising edge (latch frame), never reset by restarts, displayed only on the game-over screen (FINAL SCORE line + history line; the summary line's redundant score segment was dropped) — lead ruling 2026-12-17 | DECIDED (Story 8, lead ruling) |
| 48 | Determinism guarantee + bench harness (Story 9): the sim tick path has no map iteration, no clock reads, no goroutines (statically scanned by game/determinism_test.go TestDeterminismSourceScan); randomness is per-World (rand.New(rand.NewSource(seed)) in NewGame). game.CommandGen (game/bench.go) is the single source of truth for the bench command stream — same seed + same stream + same max-ticks ⇒ identical StateHasher digest across processes; truncation (max-ticks) changes the digest, documented. cmd/bench prints a stable machine-readable bench-summary line (games/seed/tps/digest) so a future CI regression check (>10% ticks/sec drop) is trivial; no CI built yet — lead ruling 2026-12-17 | DECIDED (Story 9, lead ruling) |
| 49 | Story 10 client rulings (S10-CLI-001/002/003, lead applied 935e384): digits ARE the Story 4 restart signal on the game-over screen (docs + "any key" win; digit case guarded with !s.gameOver); the cursor overlay inverts the cell's OWN content — new monoGlyph() helper shared by cursor and non-cursor paths (zombie cells read their stack-depth digit under the cursor in NO_COLOR); cmd/client flag defaults extracted to package-level constants for testability; dead commandName removed (c5d2154) | DECIDED (Story 10, lead ruling) |
| 51 | Bench state-hash fold is opt-in (user request 2026-12-17): cmd/bench -statehash defaults OFF so the bench measures raw sim speed (matching a non-debug interactive session); -statehash enables per-tick sha256 folding + the DETERMINISM check (summary line carries determinism=off when disabled, exit stays 0). Measured on the 2-core cgroup: single game 6826 tps off vs 538 tps on (~12.6x — the per-tick fold dominated); 8-game aggregate 12,940 vs 1,059 tps. Interactive client unchanged: -debug still gates its txlog chain | DECIDED (2026-12-17, user request) |
| 50 | Story 10 sim rulings (S10-SIM-001, lead applied 935e384): SetScoreWeight neutralizes NaN/±Inf (→ 0) so the "score never goes negative" invariant holds for ANY input; score() uses a SATURATING float→int64 conversion — published Score ∈ [0, MaxInt64] for any weight (huge finite weights saturate, never wrap). TestMovementBudget1k stabilized (lead accepted agent's shape): best-of-3 fresh-world sampling, 2ms/tick ceiling (~50× inside the 10 tps budget), timing half skipped under -short, zero-alloc guard retained unconditional; measurement shape (1023 zombies, 80 ticks) unchanged so real regressions still fail | DECIDED (Story 10, lead ruling) |
| 52 | ML objective = play well (max score) via self-play RL: the policy learns from outcome reward only, not hand-written rules; human txlog plays serve as an eval baseline ("can the model beat blueeberry0o?"), not as a training target — user decision 2026-12-17 | DECIDED (ML brainstorm) |
| 53 | Training compute: RTX Pro 6000 Blackwell workstation available for the trainer; environment generation runs on this box (cmd/bench-style farm); the observation/action data format must be exportable so env-gen and training can be split across machines — user decision 2026-12-17 | DECIDED (ML brainstorm) |
| 54 | Episode shape: both small-grid curriculum episodes (volume) and full-size 200x150 episodes (validation/eval); the sim already takes grid size as parameters, so curriculum is a config change, not a redesign — user decision 2026-12-17 | DECIDED (ML brainstorm) |
| 55 | Action vocabulary: self-play removes the need for hand-written RULES, not the need to define the MOVE SET. Actions = the contract command set (move-to, build wall/tower, demolish, skip) with per-cell targeting as a conditioned output plane (AlphaZero-style policy head over grid planes). Observation = multi-channel plane encoding (zombie/unit/wall/tower/city-HP channels + scalars) — user decision 2026-12-17 | DECIDED (ML brainstorm) |
| 56 | Episode horizon: N=1000 ticks (100s real-time at 10 tps). With -wavegrowth 2.0, wave 10 hits tick 1000. Balances enough pressure to learn from with short enough episodes for volume — user decision 2026-12-17 | DECIDED (ML brainstorm) |
| 57 | Act-every-K-ticks: K=5. Policy acts every 5 ticks (2 Hz decision rate vs. 10 tps sim). Calmer problem, higher throughput, units/buildings settle between decisions — user decision 2026-12-17 | DECIDED (ML brainstorm) |
| 58 | Algorithm: PPO to start (policy gradient, learns stochastic policy, optimizes advantage). DQN deferred as potential comparison baseline later — user decision 2026-12-17 | DECIDED (ML brainstorm) |
| 59 | Headless wall-clock correction: N=1000, K=5, waveinterval=100 are TICK-based and invariant — the game clock is ticks, not real time, so training dynamics are identical headless or interactive (determinism row 48). What headless changes is cost: measured on this box (DESIGN row 51) a single headless game runs 6826 tps and an 8-game aggregate 12,940 tps vs 10 tps interactive (~700-1300x, not 15k — the 15k figure likely conflates tps with the speedup factor or reflects the uncapped host). Consequence: a 1000-tick episode costs ~0.15s of wall clock, so env throughput (~4-10k episodes/min across cores) far outstrips PPO GPU consumption — the farm is never the bottleneck; the data format and GPU batch pipeline are. Also caps useful N: exponential wave growth (b=2.0) means wave 20 spawns ~500k zombies; N=1000 (wave 10, 513 zombies) stays sane — lead ruling 2026-12-17 | DECIDED (ML brainstorm) |
| 60 | Initial batch size: 64 parallel envs. Small enough to iterate fast, large enough to see learning signal. Scale up if GPU utilization is low and VRAM headroom exists (96GB available, 20M-param model leaves ample room) — user decision 2026-12-17 | DECIDED (ML brainstorm) |
| 61 | Model size: ~20M-param medium CNN. Comfortable fit for 200x150 grid + 5 command types + spatial targeting plane, standard PPO territory, good capacity without overfitting risk on small-grid curriculum — user decision 2026-12-17 | DECIDED (ML brainstorm) |
| 62 | Training loop: start synchronous (farm generates batch → GPU trains → farm gets new policy → repeat) to prove the wiring, then switch to asynchronous (farm feeds replay buffer while GPU trains in parallel) once PPO converges on small-grid curriculum. Synchronous is simpler and predictable; asynchronous maximizes GPU utilization but introduces policy lag — user decision 2026-12-17 | DECIDED (ML brainstorm) |
| 63 | PCIe 5.0 x16 (~64GB/s theoretical, ~50GB/s practical) doubles the bandwidth budget vs PCIe 4.0. The batch=64 update (~15GB observations fp32) moves in ~0.3s instead of ~0.6s; batch=512 fits in ~2.4s; batch=2048 in ~10s. The farm (4-10k episodes/min across cores) still outstrips the GPU pipeline, but the ceiling is higher: batch=1024-2048 becomes practical without PCIe saturation, and the 96GB VRAM can absorb it (1024 obs × 1.2MB ≈ 1.2GB, leaving room for model + optimizer + activations). Scaling path: start batch=64, measure GPU utilization and PCIe saturation, scale to 256/512/1024 as long as utilization improves — lead ruling 2026-12-17 | DECIDED (ML brainstorm) |
| 64 | Training precision: fp32 from scratch. Stable gradients, standard PPO implementations work out-of-box, best-documented path. NVFP4 quantization deferred to inference (farm rollout generation). Safest path, proven tooling — user decision 2026-12-17 | DECIDED (ML brainstorm) |
| 65 | Quantization timing: once at convergence. Train in fp32 on small-grid curriculum until PPO stabilizes, then quantize to NVFP4 and deploy for full-size 200x150 episodes. The farm runs a stale policy during training (acceptable — the policy is improving monotonically), but the quantized inference path is validated before committing to full-size episodes — user decision 2026-12-17 | DECIDED (ML brainstorm) |
| 66 | Precision progression: fp32 → fp16 → NVFP4. Start fp32 (safest, row 64), migrate to fp16 if training is stable and throughput is a bottleneck, attempt NVFP4 training as an experiment once fp16 is proven. Incremental risk-taking: each step is a controlled experiment with a known fallback. If NVFP4 training proves unstable, fall back to fp16 train + NVFP4 inference (row 65) — user decision 2026-12-17 | DECIDED (ML brainstorm) |
| 67 | Colocation: env farm runs on the Blackwell box itself — AMD Ryzen 5 7600 (6C/12T) + 64GB RAM hosts both the Go farm and the Python trainer. Consequences: (a) observation/action movement is in-machine (shared memory / pinned buffers), the cross-machine export format downgrades from requirement to archival/versioning; (b) farm competes with trainer for CPU cores but 6C/12T covers a 64-env synchronous loop with headroom (measured floor 6826 tps single game on a 2-core cgroup, row 51); (c) the full rollout buffer fits in RAM (batch=64 x ~1.2MB fp32 planes x rollout length is low-hundreds of MB against 64GB) — user decision 2026-12-17 | DECIDED (ML brainstorm) |
| 68 | Headless framing + freeze backpressure: training is headless — no renderer, no real-time clock. "10 tps"/"2 Hz" in rows 56-57 are sim-tick semantics only (wave/chew/movement clocks advance by ticks); the real decision rate is throughput-bound, not real-time. K=5 means the policy acts every 5 GAME ticks. New mechanism — freeze command at the policy boundary: when the trainer buffer is full the farm halts episode generation; lossless by construction because the sim is pure and tick-driven (row 48): frozen = no game time elapses, no state is lost, learning latency is intercepted without losing the game — user decision 2026-12-17 | DECIDED (ML brainstorm) |
| 69 | Curriculum approach: PARAM curriculum, no grid change. Width/Height are compile-time constants (game/world.go:62) with stride math (i%Width) throughout — the draft's "small-grid curriculum is a config change" assumption was wrong. Curriculum instead uses per-World params that already exist (-wavegrowth, -waveinterval, unit counts); grid stays 200x150 fixed. True small-grid (per-World dims) deferred as expansion material. Supersedes the small-grid half of row 54 — user decision 2026-12-17 | DECIDED (ML brainstorm) |
| 70 | Reward semantics: terminal-only — reward = final score at episode end (horizon-reached or city-destroyed). Shaping deferred until the farm proves learning is too slow — user decision 2026-12-17 | DECIDED (ML brainstorm) |
| 71 | Encoding home: Go encodes state -> fixed-shape plane tensors (pure function of state, table-driven tests, compact wire format); Python consumes tensors only. Schema is versioned; checkpoints record the schema version — user decision 2026-12-17 | DECIDED (ML brainstorm) |
| 72 | Eval protocol deferred to backlog. Persisting scores/run history for eval is not v1 — the goal is to train the SLM, not to build a leaderboard. Eval protocol (seed suite, N episodes, p50/p95, baselines) is expansion material once the pipeline works — user decision 2026-12-17 | DECIDED (ML brainstorm) |
| 73 | Action masking: YES — mask illegal actions (insufficient resources, occupied cell) in the trainer to accelerate learning. Contra accepted: the masked action space during training differs from the full space at play time; the model may attempt actions that were masked during training once it plays unmasked. Mitigation: the sim is the sole authority (silent no-op stays); the policy learns the masked distribution first, then fine-tunes/extends to the full space if needed. Masking is a trainer-side optimization, not a sim change — user decision 2026-12-17 | DECIDED (ML brainstorm) |
| 74 | Txlog hash cost: the sha256 state-hash chain (row 32) is ~6x slower when enabled (measured: 6826 tps off vs 538 tps on, row 51). For training throughput, the hash is OFF by default (cmd/bench -statehash defaults OFF, row 51). Determinism is still verified by the digest check in cmd/bench (same seed + same commands = identical digest across processes); the per-tick chain is a validation tool, not a training requirement — user decision 2026-12-17 | DECIDED (ML brainstorm) |
| 75 | Txlog hash chain role: the sha256 chain (row 32) hashes the INPUT LINE per command, not the full state (that is the per-tick -statehash fold, row 51). It functions as a primary key for the log, which is unnecessary for training (determinism is verified by the digest check in cmd/bench, not the chain). The chain stays OFF for training throughput. For divergence analysis: the model needs the input command sequence + state snapshots at decision points, not the hash chain. The chain is a validation tool for interactive play, not a training artifact — user decision 2026-12-17 | DECIDED (ML brainstorm) |
| 76 | Divergence analysis artifact: command sequence + state snapshots at decision points. The training artifact is (a) the full input command sequence (every command the policy issued, with tick numbers), and (b) state snapshots at each decision point (every K=5 ticks). The model/trainer can replay the command sequence in a fresh sim and diff the snapshots to find where play diverged from expected. This is richer than the txlog hash chain (which is a validation tool for interactive play) and cheaper than the full per-tick transaction trace (txexpand output). Snapshots are fixed-shape plane tensors (same schema as observations), so the diff is a tensor comparison — user decision 2026-12-17 | DECIDED (ML brainstorm) |
| 77 | -statehash OFF for training: skip the per-tick state-hash fold entirely. If the necessity arises (e.g. need to validate determinism at scale, or debug a divergence that the command-sequence + snapshots artifact cannot explain), turn it back on — it is a flag, not an architectural choice. Training throughput first — user decision 2026-12-17 | DECIDED (ML brainstorm) |

## RTS Consequences (design fallout from the RTS decision)

### Command model
- Player commands are **intents**, not direct manipulation: move-to, attack-move, build-at, gather.
- This is exactly the right shape for future multiplayer: client sends intents, server-authoritative sim resolves them. The single-player MVP is just "server with a local keyboard."
- Selection: click/drag box to select units (v1 can be crude: click = select nearest, or select-all hotkey).

### Unit types (proposed minimal set for v1)
- **Worker/Builder** (optional in v1): builds towers, maybe gathers.
- **Fighter units**: movable, attack zombies in range. Command: move-to / attack-move.
- **Towers**: static, auto-attack in radius, cost resources, can be destroyed by zombies.
- **Walls**: cheap static blockers — meaningful only with flow-field pathing (zombies path around or chew through).

### Pathing pressure
RTS + walls means pathing must handle obstacles from v1, or walls are decorative.
→ **BFS flow-field per target type** becomes the v1 pathing model (not optional anymore). One shared flow-field per city cluster; zombies follow the gradient; walls are high-cost cells zombies can attack through.

### Economy models — DECIDED: A for v1, B as first expansion
- **A. Kill bounty** ✅ v1: each zombie killed grants resources, auto-collected. Simplest, self-balancing, works endless.
- **B. RTS classic** → first expansion: workers gather from map nodes; nodes deplete → forces expansion → natural multi-city pressure.

### New questions opened by RTS
- **[DECIDED] Fog of war / vision**: cut from v1, expansion material (see decisions log #6).
- **[DECIDED — deferred by design] Aggro memory**: v1 behavior = instant revert when a unit leaves aggro range. Memory (2–3s hunt timer) may arrive later — possibly as a major change — but must never force a redesign. See Aggro-Memory-Readiness rule below.
- **[DECIDED] Threat response**: idle units **auto-defend** — they attack zombies that come within their defense radius, but they **never hunt**: no chase, no leaving their post. Zombie aggro is asymmetric (zombies hunt units, units only react).
- **[ASSUME] Unit control**: no per-unit micro in v1; group-level commands only (select all / select by type hotkeys).
- **[ASSUME] Towers need to be buildable anywhere legal, not grid-locked to cities.

### Asymmetric Aggression (unit auto-defend rule)

Zombie→unit aggression is one-directional by design: zombies hunt units (aggroRadius), units only react when zombies come to *them*. Idle units hold position and attack anything within their defense radius; they never pursue. This keeps unit AI trivial (no pathing for units in v1 — they engage in place or snap back to post) and creates the intended pressure: your army is a hammer you must position, not a second zombie horde.

### Aggro-Memory-Readiness rule (architectural promise)

Aggro memory is deferred, but the *shape* of the code must not paint us into a corner. Rules to follow while coding, so a future memory feature is an addition, never a redesign:

1. **Targeting decision is isolated.** Each zombie carries a small target-state struct (target ID, mode, and whatever metadata future rules need). The "who is my target" decision lives in one pure function per entity — not smeared through movement code.
2. **Decide vs. act are separated.** Movement code consumes "a target exists"; it never computes *why* a target was chosen. Adding memory changes only the decision function.
3. **No hardcoded assumptions about target persistence.** The zombie struct doesn't assume "target cleared the instant it's out of range"; clearing goes through the same decision function, so a timer field can be added to the state struct without touching callers.
4. **State stays plain data.** Target state is data, not behavior — so memory (e.g. a timestamp field) is a one-line struct change when the day comes.

This is a discipline rule, not an implementation: v1 stays instant-revert, but the seams for memory exist from line one.

### Unit-hunting performance note
Naive "nearest unit" scan per zombie per tick is O(zombies × units). Fine up to ~100 units; beyond that, bucket the map into a coarse grid (e.g. 16×16 cell buckets), find the nearest non-empty bucket, scan only its neighbors. Same flow-field machinery, reused for units instead of cities — one system, two uses.**

---

## Implementation Guardrails

*Working agreements for the build phase. Tight, scannable, enforced by review.*

### 1. Scope

- **v1 feature freeze**: the MVP scope in this doc is the contract. New ideas go to the expansion list below, never into v1.
- **Expansion list** (queued, not v1): gathering nodes (economy B), fog of war, zombie variety (beyond the interface seam), GUI window (Option B), aggro memory, auto-defend radius tuning, multiple cities, save/load, multiplayer.
- **One feature at a time**: finish and playtest before starting the next. No parallel features.

### 2. Code

- **Simulation purity**: the `game` package has zero I/O, zero networking, zero time-of-day. It takes a tick number and a command queue, returns a new state. Deterministic given the same inputs — this is what makes replays, tests, and future lockstep multiplayer free.
- **Renderer isolation**: the client interface is the only thing the simulation exposes to the outside world. Terminal now, GUI later — the sim never knows which.
- **No premature abstraction**: interfaces only where a second implementation is *named* in this doc (zombie behavior, renderer). Everything else is concrete structs and functions until proven otherwise.
- **Flat data over clever pointers**: entity slices, not maps-of-pointers. Cache locality is the difference between 10k and 100k zombies on screen.
- **Tests for the heart, not the edges**: wave scheduling and flow-field pathing get table-driven tests from day one. Rendering and input are verified by playing, not testing.
- **Verify the environment before building on it**: Story 1 starts with an FPS/render-capability check of this terminal environment (over SSH, raw input mode, frame rate). If the terminal can't hit the budget, the renderer design changes — verify first, build second.

### 3. Process

- **Git from the start**: initialize the repository at project start, not after the first commit. Every feature lands as a small, coherent commit.
- **Small coherent commits**: each commit is one logical change that belongs together. If a change touches two unrelated concerns, it's two commits. History should read like a changelog of decisions.
- **ask_user over assumption**: if a question arises during implementation that the doc doesn't answer, ask — don't assume. The doc is the source of truth; anything not in it is a question, not a guess.
- **Decisions log is append-only**: the table in this doc is the source of truth. Changing a decision = new row, never edit a past row.
- **Playtest cadence**: every committed feature gets at least one play session before the next feature starts. No feature lands untested-by-play.
- **"One more session" test**: after each session, ask — do I want to play again? If yes, the build is on track. If no, diagnose: missing (under) or tedious (over).
- **Time-box the search**: if a feature isn't playable within its allotted session, ship what exists and iterate. Perfectionism is over-development in disguise.

### 4. Performance

- **Budget**: 10 ticks/sec, 200×150 grid, target 1,000 zombies on screen at 60fps render / 10tps sim. If a design choice blows this, it's wrong — redesign, don't optimize around it.
- **No allocations in the hot loop**: zombie movement, flow-field updates, and combat resolution allocate zero per-tick. Pre-allocated slices, reused buffers.
- **Profile before optimizing**: `pprof` or a simple benchmark, never guesswork. A slow-but-clear implementation beats a fast-but-obscure one until the budget is actually at risk.

### 4b. AI-speed (headless simulation)

The simulation must be fast enough for an AI to play thousands of games in a short time. This is a design constraint, not an optimization afterthought.

- **Headless mode is a first-class target**: the sim runs with no renderer, no input, no real-time clock. A game is just: initial state → N ticks → final state. The renderer and input are plugins, not dependencies.
- **Deterministic simulation**: given the same seed and the same command sequence, the sim produces identical results. This is what makes replay, verification, and batch testing possible. No map iteration, no goroutine scheduling order in the hot path.
- **Tick budget, not wall-clock budget**: the sim advances by ticks, not by real time. A "game" is a sequence of ticks. An AI can run 10,000 ticks per second if the sim is allocation-free and cache-friendly.
- **Batch execution**: multiple game instances run in parallel (one goroutine per game, or a worker pool). Each game is independent — no shared state between games. This is trivially parallelizable.
- **No side effects in the sim**: the simulation never writes to disk, never opens a socket, never reads the clock. It takes inputs, produces outputs. Everything else (logging, rendering, save/load) is external and optional.
- **Benchmark harness from day one**: a `bench` command that runs N games with a fixed seed and reports ticks/sec. If the harness exists, speed regressions are caught immediately.

**Options to speed up gameplay without side effects:**

| Option | What it does | Cost | When to use |
|--------|-------------|------|-------------|
| Headless mode | Skip renderer + input entirely | ~0 (just don't call them) | Always, for AI training |
| Deterministic sim | Fixed seed, no map iteration, ordered entity processing | Slight code discipline | Always |
| Tick batching | Run multiple games in parallel goroutines | Memory (one state per game) | AI training |
| Allocation-free hot loop | Pre-allocated slices, reused buffers, no GC pressure | Upfront design | Always |
| Spatial partitioning | Bucket grid for O(1) neighbor queries instead of O(n) scans | Minor complexity | When zombie count > 100 |
| Flow-field caching | Recompute pathing every K ticks, not every tick | Stale paths for K ticks | When flow-field update is the bottleneck |
| Reduced tick rate for AI | AI plays at 1 tick per frame instead of 10 ticks/sec | None (AI doesn't feel time) | Always, for AI |
| Snapshot/restore | Save state at tick N, restore for variant testing | Memory | Strategy comparison |

**The key insight**: the simulation is already designed to be pure and deterministic. The AI-speed constraint doesn't require new architecture — it requires *discipline* in maintaining that purity. Every guardrail in section 2 (Code) serves double duty here: simulation purity, flat data, no premature abstraction, and profile-before-optimizing all make the sim faster for AI.

### 5. Meta-rule

- **The design serves the feeling, not the other way around.** Every guardrail here exists to keep the path from "idea" to "I want to play again" as short as possible. If a rule ever slows that path down, the rule is wrong — change the rule, not the game.

| 78 | 2026-12-17 | CNZ-TRAINER-001 APPROVED (lead ruling): per-World starting-army knob SetNumUnits (game/units.go), mirroring the SetWaveGrowth/SetWaveInterval pattern. Semantics: negatives clamp to 0; shrink sheds the army tail (killUnit cleanup, index order preserved); grow fills the next free ring cells in fixed ring order; ring exhaustion is a deterministic cap. Default unchanged (InitialUnits=4) so all existing tests hold. Applied per episode via EpisodeParams.Configure (the curriculum path); the interactive -numunits client flag is DEFERRED (not needed for v1 training). Commit 888f6c4. — lead ruling (TRAINER flag, request cycle) | DECIDED (lead ruling) |
| 79 | 2026-12-17 | WaveGrowth default clarification: code default 1.2 is AUTHORITATIVE for the current EXPONENTIAL formula (waves.go const; client flag help; row 41 "per-user choice"). Row 13's 2.0 belonged to the superseded LINEAR formula (1+floor(N*b)) — historical record, not a live knob. Stale comment fixed in game/world.go (888f6c4). Data-plane layout FROZEN as protocol §3a (ratifies ml/protocol.py assumed layout: magic CNZ-PDR1, 24-byte LE header, slot = 150005 float32; Go writer must match byte-for-byte). — lead ruling (TRAINER flags) | DECIDED (lead ruling) |
| 80 | 2026-12-17 | Actions envelope FROZEN (protocol §3b): trainer's flat shape {type,actions:[{env_id,cmd,target_x,target_y}]} is canonical — ml/protocol.py is the reference implementation (same principle as §3a). The farm's batch_seq expectation is unsatisfiable under frozen §3a (obs_batch_ready carries no seq), so the farm must conform; staleness is handled by lockstep + freeze, not a wire seq. Farm-side parser conformance + stderr diagnostics recorded in the resume backlog. — lead ruling (FARM escalation) | DECIDED (lead ruling) |