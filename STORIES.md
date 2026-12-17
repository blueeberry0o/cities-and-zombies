# Cities and Zombies — User Stories

*Format: each story is a playtest checkpoint. Tasks are the technical decomposition an agent implements and commits. Expansion boundaries name what is explicitly NOT in the story.*

**Ownership key:** `[SIM]` = Agent A (simulation) · `[CLIENT]` = Agent B (terminal + input + harness) · `[OVERVIEW]` = human (design, playtest, scope)

---

## Story 0: Define the sim↔client contract

**As a** developer
**I want** a single shared contract between simulation and client
**So that** both agents can work in parallel without drift

**Acceptance criteria:**
- [x] The state shape the client reads is defined (grid cells, entity lists, HP, resources, score, tick number)
- [x] The command shape the client writes is defined (move, attack, build, select)
- [x] The contract is committed as a Go interface/type file that both sides import
- [x] A compile-time check exists: client code that doesn't satisfy the interface fails to build

**Dependencies:** none (this is the first story)
**Expansion boundary:** no rendering, no input handling, no simulation logic — just the contract types

**Owner:** [OVERVIEW] defines, both agents review

---

## Story 1: Grid + terminal renderer

**As a** player
**I want** to see a 200×150 grid in my terminal with a blue city in the center
**So that** I can see the world exists

**Acceptance criteria:**
- [x] Terminal renders the grid at a visible frame rate (≥10 fps) — mechanically verified (20 frames/2.1s piped run) and playtest-confirmed by user
- [x] Blue cells mark the city cluster
- [x] Resize/graceful degradation if terminal is too small (clip-to-terminal, documented)
- [x] No simulation logic in the renderer — it only reads state

**Dependencies:** Story 0
**Expansion boundary:** no zombies, no input, no simulation — just the visual grid

**Owner:** [CLIENT]

### Tasks
- [x] [CLIENT] ANSI escape-code renderer (clear screen, color cells, frame loop)
- [x] [CLIENT] Grid state reader (consumes sim state, renders cells)
- [x] [SIM] Minimal world state (grid array, city cluster placement)
- [x] [OVERVIEW] Playtest: "can I see the city?" — CONFIRMED 2026-12-15 (user: "I can see the city!")

---

## Story 2: Wave scheduler

**As a** player
**I want** zombies to spawn in growing waves every 10 seconds
**So that** I feel increasing pressure

**Acceptance criteria:**
- [x] Wave N spawns `1 + floor(b^(N-1))` zombies at random edge cells (exponential base b, default 1.2; user change request 2026-12-16) — integer-exact formula, table-driven test
- [x] Wave interval is exactly 100 ticks (10 seconds at 10 tps) — wave N at tick 100*N, tested
- [x] Table-driven test proves the wave curve for N = 1, 10, 50, 100 (plus 2, 99, 299, 300)
- [x] Zombies are visible as green cells on the grid — green (38;5;46) in color mode; 'z' glyph in NO_COLOR mode (user terminal strips color)

**Dependencies:** Story 1
**Expansion boundary:** no movement, no combat, no pathing — zombies just appear

**Owner:** [SIM] + [CLIENT]

### Tasks
- [x] [SIM] Wave scheduler (tick counter, spawn formula, edge placement)
- [x] [SIM] Table-driven test for wave curve
- [x] [CLIENT] Render green cells for zombies
- [x] [CLIENT] Status line (tick | wave | alive) so wave pressure is felt on small terminals — overviewer addition 2026-12-15: clip window shows grid center, zombie spawns live on borders, invisible at 80x24; merged 9497bfb, e2e-verified alive 0→2 at tick 100
- [x] [OVERVIEW] Playtest: "do I feel pressure?" — CONFIRMED 2026-12-15 after growth tuned 1.2 → 2.0 (game.WaveGrowth): "first starts slow and goes faster and faster"

---

## Story 3: Flow-field pathing

**As a** player
**I want** zombies to move toward my city along the shortest path
**So that** the threat is real and directional

**Acceptance criteria:**
- [x] BFS flow-field computed from city cluster(s) — multi-source Dijkstra, 8-dir, wall cost 100
- [x] Zombies follow the gradient, 8-directional movement, 1 step per tick — simultaneous update via scratch buffer
- [x] Walls are high-cost cells; zombies path around if possible, chew through if not — chew rule: 1 HP per adjacent zombie per tick, WallHP=10
- [x] Table-driven test: given a wall configuration, zombies reach the city in expected ticks
- [x] 1,000 zombies move without frame drops (bench harness proves ticks/sec) — BenchmarkMovement1k: ~52 µs/tick on the N5095 box (~19k tps); cmd/bench CLI arrives with Story 9

**Dependencies:** Story 2
**Expansion boundary:** no combat resolution yet — zombies reach the city but don't damage it

**Owner:** [SIM]

### Tasks
- [x] [SIM] BFS flow-field from city cells (multi-source, wall cost)
- [x] [SIM] Zombie movement (follow gradient, staggered, 8-dir) — all zombies step 1/tick (acceptance criteria over staggered-lockstep)
- [x] [SIM] Table-driven test: pathing correctness + wall chewing
- [x] [CLIENT] Bench harness: ticks/sec with 1k zombies — landed as go test -bench in game/ (lead, while the SIM sub-agent was interrupted); cmd/bench CLI is Story 9
- [x] [SIM] Siege semantics: zombies stop ADJACENT to the city (visible ring), never on top of it — playtest feedback 2026-12-15: zombies entering city cells vanished into the city stamp
- [x] [SIM] Siege spreading: stacked groups spread over multiple fields (occupancy cap maxStack=4, rotation tie-break, lateral shuffle) — user change request 2026-12-15
- [x] [OVERVIEW] Playtest: "do zombies converge correctly?" — CONFIRMED 2026-12-15 (user: "that is good enough for now, seems to work as expected")

---

## Story 4: Combat + city HP + game over

**As a** player
**I want** zombies to damage my city when they arrive, and the game to end when it's destroyed
**So that** there are stakes

**Acceptance criteria:**
- [x] Adjacent zombies deal damage per tick to city HP — 1 per besieger per tick, pool clamped at 0, GameOver latches + freezes
- [x] City HP is visible (color shift or HUD line) — HUD line: `tick | wave | alive | city H/M | score`
- [x] Game over when all city HP = 0; score displayed (waves survived, kills) — GAME OVER banner shows waves/kills/score
- [x] Restart on keypress — raw-mode TTY (any key), line-buffered fallback (Enter)

**Dependencies:** Story 3
**Expansion boundary:** no player units, no towers, no walls yet — only city damage

**Owner:** [SIM] + [CLIENT] (split: sim owns damage logic, client owns HUD/game-over screen)

### Tasks
- [x] [SIM] Combat resolution (adjacent damage, city HP, death check)
- [x] [SIM] Score tracking (waves survived, kill count) — Score=waves survived; Kills hook exists, stays 0 until Story 5+
- [x] [CLIENT] HUD line (HP, score, wave number) — merged a5ff7fd
- [x] [CLIENT] Game-over screen + restart — merged a5ff7fd
- [x] [OVERVIEW] Playtest: "do I feel stakes? Do I want to play again?" — CONFIRMED 2026-12-15 (user: "nice to watch how the city falls, functional it worked like a charm"; proceed to Story 5)

---

## Story 5: Player units (movable, auto-defend)

**As a** player
**I want** movable units that auto-defend in place but never hunt
**So that** I have an army to position, not a second horde

**Acceptance criteria:**
- [x] Units are visible (distinct color, e.g. cyan) — SIM layer done (KindUnit cells+entities); CLIENT rendering pending
- [x] Player commands: move-to (group command, keyboard hotkey) — SIM group command done; hotkey is CLIENT pending
- [x] Auto-defend: units attack zombies within defense radius, never pursue — DefenseRadius=10, engage in place
- [x] Zombies hunt units first (aggroRadius), then structures (asymmetric aggression) — AggroRadius=24, instant revert
- [x] Unit count is finite; killed units don't respawn (until economy story)
- [x] [SIM] Chase-phase occupancy cap: aggro piles never exceed maxStack — fixed 2026-12-16 (user log showed depth 13)

**Dependencies:** Story 4
**Expansion boundary:** no unit types beyond "fighter", no unit pathing around walls (units engage in place)

**Owner:** [SIM] (targeting + combat) + [CLIENT] (input + rendering)

### Tasks
- [x] [SIM] Unit entity + movement (move-to command, group) — merged dc08925
- [x] [SIM] Auto-defend logic (defense radius, engage in place, no pursuit) — merged dc08925
- [x] [SIM] Zombie targeting: hunt units first (aggroRadius), instant revert — merged dc08925
- [x] [SIM] Unit cap: one unit per cell, zombies exempt — user change request 2026-12-16
- [x] [CLIENT]+[SIM] Per-unit selection: digits 0-4 pick (0 = group, 1-4 = n-th unit; highlight yellow / 'U'); per-unit CmdMoveTo (Entity=id) moves only it — user change request 2026-12-16
- [x] [CLIENT] Keyboard input: select all, move-to cursor, unit rendering — merged 01800d3 ('m' move-to mode, arrows/WASD cursor, Enter sends group CmdMoveTo, Esc cancels; units cyan/'+' glyph)
- [x] [OVERVIEW] Playtest: "is positioning meaningful?" — CONFIRMED 2026-12-17 (user: "I tested the game in detail and I am happy with everything")

---

## Story 6: Towers + walls

**As a** player
**I want** to build towers and walls that affect pathing and combat
**So that** I can shape the battlefield

**Acceptance criteria:**
- [x] Walls are buildable (hotkey + cursor placement), block/zombie-chew
- [x] Towers are buildable, auto-attack in radius, destroyable by zombies
- [x] Flow-field updates when walls change (zombies re-path)
- [x] Building costs resources (from Story 7 economy, or temporary free for v1 if economy not ready)

**Dependencies:** Story 5 (units exist to defend builders), Story 3 (pathing handles walls)
**Expansion boundary:** no tower types beyond "auto-attack", no wall types beyond "chewable"

**Owner:** [SIM] (structure logic + pathing update) + [CLIENT] (placement input)

### Tasks
- [x] [SIM] Structure entity (wall, tower), HP, placement validation
- [x] [SIM] Flow-field recompute on structure change
- [x] [SIM] Tower auto-attack (radius, DPS, target selection)
- [x] [CLIENT] Build mode (cursor, hotkey, placement feedback)
- [x] [SIM]+[CLIENT] Demolish mode ('x' hotkey, removal of player-built wall/tower at cursor) — mechanics unit-tested (removal, no-op cases, command path); user playtest CONFIRMED 2026-12-17
- [x] [OVERVIEW] Playtest: "does shaping the battlefield feel meaningful?" — CONFIRMED 2026-12-17 (user: "I tested the game in detail and I am happy with everything")

---

## Story 7: Economy (kill bounty)

**As a** player
**I want** killing zombies to grant resources I can spend on builds
**So that** combat has material reward and decisions have cost

**Acceptance criteria:**
- [x] Each zombie kill grants resources (auto-collected, no pickup mechanic) — mechanically verified (game/economy_test.go: unit-kill, tower-kill, batch accrual)
- [x] Builds cost resources; insufficient resources = placement rejected — mechanically verified (spend accounting + rejection table incl. command path)
- [x] Resource count visible in HUD — client status line `res R` pinned in color + NO_COLOR (client/resources_test.go)
- [ ] Balance: early waves affordable, late waves require kill efficiency — PENDING-USER playtest (initial constants WallCost=50/TowerCost=150/KillBounty=10 derived from sim numbers; DESIGN.md rows 43-44)

**Dependencies:** Story 6 (builds exist to spend on)
**Expansion boundary:** no gathering nodes (that's expansion B), no resource types beyond one

**Owner:** [SIM] (economy logic) + [CLIENT] (HUD)

### Tasks
- [x] [SIM] Resource pool, kill bounty, spend validation — merged to main (s7/sim: economy wiring, KillBounty=10 game-local, silent no-op rejection, demolish-no-refund)
- [x] [SIM] Balance pass: wave difficulty vs. resource income — initial derivation done (DESIGN rows 43-44); playtest tuning PENDING-USER
- [x] [CLIENT] Resource HUD — res segment + build-cost hint suffix + INSUFFICIENT pre-warn (s7/client, reads contract constants live)
- [ ] [OVERVIEW] Playtest: "do I feel the economy pressure?" — PENDING-USER (user away; not blocking)

---

## Story 8: Score + endless loop polish

**As a** player
**I want** a score that rewards survival and efficiency, and an endless loop that invites "one more run"
**So that** I keep playing

**Acceptance criteria:**
- [x] Score = f(waves survived, kills, cities alive) — formula documented — game/score.go: Score = floor(ScoreWeight * (100*waves + 10*kills + 250*cities-alive)); DESIGN row 46
- [x] Endless: game restarts immediately on keypress, score resets — verified by tests (fresh world per restart; TestRestartResetsScore)
- [x] Run history: last N scores displayed (in-memory, no save) — last 10, newest-first, game-over screen only (client/history.go)
- [x] Difficulty curve is tunable via a single constant (wave growth rate) — -wavegrowth (existing) + -scoreweight for the score formula (lead closeout)

**Dependencies:** Story 7
**Expansion boundary:** no leaderboards, no save, no achievements — score is per-session only

**Owner:** [SIM] (score formula) + [CLIENT] (display)

### Tasks
- [x] [SIM] Score formula + constants — game/score.go (ScorePerWave=100, ScorePerKill=10, ScoreAliveBonus=250, ScoreWeight=1.0 tunable; derivation in code + DESIGN row 46)
- [x] [CLIENT] Score display + run history (last 10) — FINAL SCORE banner line + history line on game-over screen (client/history.go)
- [x] [OVERVIEW] Playtest: "do you want to play again?" ← THE SWEET SPOT TEST — CONFIRMED 2026-12-17 (user tested the v0.8.0 state: "alright story 8 is fine")

---

## Story 9: Headless/bench harness

**As a** AI/developer
**I want** to run N games headlessly with a fixed seed and report ticks/sec
**So that** I can verify performance and simulate many games quickly

**Acceptance criteria:**
- [x] `go run ./cmd/bench -games 100 -seed 42` runs 100 games headlessly and reports average ticks/sec — cmd/bench (S9-CLI run verified: 100 games, exit 0; lead re-run in progress at merge time)
- [x] Deterministic: same seed + same commands = identical final state — game/determinism_test.go + cmd/bench digest checks (identical across in-process games AND separate invocations; diverges across seeds)
- [x] No renderer, no input, no real-time clock — pure simulation — TestDeterminismSourceScan statically enforces (no maps/clocks/goroutines/fmt in tick path)
- [ ] Benchmarks catch regressions: if ticks/sec drops >10%, CI fails (when CI exists) — machine-readable bench-summary line ready for a future CI check; no CI yet (PENDING)

**Dependencies:** Stories 2–4 (sim must exist to bench)
**Expansion boundary:** no AI player strategy yet — bench uses random/simple commands; AI player is expansion material

**Owner:** [CLIENT] (harness) + [SIM] (determinism guarantees)

### Tasks
- [x] [SIM] Determinism audit: no map iteration, no time-of-day, ordered entity processing — clean (S9-SIM, s9/sim 9ebfda5): no maps/clocks/goroutines in tick path, per-World RNG, ordered processing verified; game/bench.go CommandGen export
- [x] [CLIENT] Bench command (parallel games, seed control, ticks/sec report) — cmd/bench (S9-CLI, s9/client 5ff7e9f+81cee28): -games/-seed/-wavegrowth/-waveinterval/-scoreweight/-max-ticks, avg/min/max/p50/p95 tps, DETERMINISM PASS/FAIL + exit codes
- [ ] [OVERVIEW] Verify: 100 games, same seed, identical results — PENDING-USER (user tests against tag v0.9.0)

---

## Story 10: Test scenario hardening (unit → integration)

**As a** maintainer
**I want** the test suite to cover the game's invariants from unit level up to full-game integration scenarios
**So that** future changes (expansions, balance tuning, AI player) can be made with confidence

**Acceptance criteria:**
- [x] Sim invariants covered at unit level (pathing/siege/occupancy, wave curve, economy, score, determinism) — S10-SIM: 5 new game/*_hardening_test.go files + path_test.go rewrite, all green
- [x] Client invariants covered at unit level (input state machine, renderer color/NO_COLOR paths, run history, txlog) — S10-CLI: 63 new/extended tests, client/ coverage 98.3%
- [x] Full-game integration scenarios drive the contract seam end-to-end (scripted commands → expected outcomes, incl. game-over + restart) — S10-INT: integration/ package, 12 tests (no-input/defense/build/restart scenarios)
- [x] Txlog → txexpand replay round-trip covered end-to-end — S10-INT: build+exec round-trip with tamper negative control
- [x] Pre-existing flake TestMovementBudget1k stabilized or its threshold documented with rationale — stabilized: best-of-3 fresh-world sampling, 2ms/tick ceiling, -short skip, alloc guard retained (DESIGN row 50)
- [x] gofmt/vet/test green; TEST-ONLY by default — production behavior changes require a request-cycle ruling — 4 requests (S10-CLI-001/002/003, S10-SIM-001) ruled via cycle on main 935e384/c5d2154

**Dependencies:** Stories 0–9 (all complete at tag v0.9.0)
**Expansion boundary:** no new production features; no AI-player scenarios (expansion material)

**Owner:** [SIM] game/** tests · [CLI] client/ + cmd/client/ tests · [INT] integration/** (new directory)

---

## Story 11: ML training pipeline — self-play RL for AI player

**As a** developer/researcher  
**I want** to train a policy network to play Cities and Zombies via self-play RL  
**So that** the AI learns optimal strategy from outcome reward alone, not hand-written rules

**Acceptance criteria:**
- [x] Observation encoder: multi-channel plane encoding (zombie/unit/wall/tower/city-HP channels + scalars) — fixed-shape tensors, batch dim = env count; encoded in Go (row 71), schema versioned — Wave 1 merged fc8c173 (game/obs.go, 369-line test)
- [x] Action decoder: contract command set (move-to, build wall/tower, demolish, skip) + per-cell targeting plane — policy outputs categorical over commands + spatial probability plane; action masking in trainer (row 73) — Go side merged fc8c173 (game/action.go); trainer-side masking pending Wave 3
- [x] Episode loop: HEADLESS (no renderer, no real-time clock), N=1000 ticks horizon, policy acts every K=5 GAME ticks, deterministic given (seed, params) — decision rate is throughput-bound, not real-time (row 68) — Wave 1 merged fc8c173 (game/episode.go + determinism tests)
- [ ] Freeze backpressure: freeze command halts the farm when the trainer buffer is full — lossless by construction (sim is pure and tick-driven: frozen = no game time elapses, nothing is lost) (row 68)
- [ ] Policy boundary: v1 stdio/JSON-lines (farm ↔ trainer process), transport-agnostic message format (observation in, action out, episode terminates with outcome); farm and trainer colocated on Blackwell box (row 67)
- [ ] Environment farm: cmd/farm generalized from cmd/bench — worker pool of (seed, params) worlds, batched observations (batch=64 initial), synchronous loop (farm generates batch → GPU trains → farm gets new policy → repeat)
- [ ] PPO trainer: fp32 training, ~20M-param medium CNN, standard PPO implementation (policy gradient, learns stochastic policy, optimizes advantage); terminal-only reward (row 70)
- [ ] Curriculum: PARAM-based via existing per-World knobs (-wavegrowth, -waveinterval, unit counts); grid stays fixed 200×150 (row 69) — Width/Height are compile-time constants, so true small-grid is deferred expansion material
- [ ] Export format: observation/action tensors exportable (npz/safetensors/arrow) for archival and schema versioning only — farm and trainer are colocated on the Blackwell box (row 67), so cross-machine transfer is not a v1 requirement
- [ ] Quantization path: fp32 train → validate convergence → quantize to NVFP4 → deploy for full-size episodes (rows 65-66)
- [ ] Divergence artifact: command sequence + state snapshots at decision points (row 76) — richer than txlog hash chain, cheaper than full transaction trace; snapshots are fixed-shape plane tensors (same schema as observations)

**Dependencies:** Stories 0-10 (all complete at tag v0.9.0)  
**Expansion boundary:** no multiplayer, no leaderboards, no persistent score history, no eval protocol (row 72) — score is per-episode only; no MCTS (PPO first, MCTS as upgrade path); no DQN (deferred as comparison baseline); action masking is trainer-side, sim stays silent no-op (row 73); txlog hash and -statehash OFF by default for training throughput (rows 74-75, 77)

**Owner:** [ML] (observation encoder, action decoder, episode loop, farm) + [TRAINER] (PPO integration, quantization) — or single [ML] owner if one person wears both hats

---

## Dependency graph

```
Story 0 (contract)
  └─► Story 1 (grid + renderer)
        └─► Story 2 (waves)
              └─► Story 3 (pathing)
                    └─► Story 4 (combat + game over) ← FIRST PLAYTEST MILESTONE
                          └─► Story 5 (units)
                                └─► Story 6 (towers + walls)
                                      └─► Story 7 (economy)
                                            └─► Story 8 (score + endless) ← SWEET SPOT MILESTONE
  Story 9 (bench) depends on 2–4, runs in parallel with 5–8
Story 11 (ML training) depends on 0–10 (all complete at v0.9.0)
```

## Expansion list (NOT in v1, queued)

- Gathering nodes (economy B) → forces multi-city expansion
- Fog of war / vision
- Zombie variety (beyond the interface seam)
- GUI window (Option B renderer)
- Aggro memory (deferred by design)
- Multiple cities
- Save/load
- Multiplayer
- AI player strategy (bench uses simple commands)
- ML training pipeline: self-play RL policy learning — now Story 11 (see above). DESIGN.md decisions 52-77 logged.
- Leaderboards / persistent score history
- Terminal zoom/scale/minimap view (make borders + zombie waves visible on small terminals; Story 2 decision #12)
