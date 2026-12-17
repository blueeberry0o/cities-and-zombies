> Archived 2026-12-17 from note 899e0640-be81-44e5-afbb-4d735df1aee6 (note emptied after archiving). delegate_task_id: 6b115947-a1cd-414d-8df2-7187a9258f44.

# S8-SIM activity log — delegate_task_id 6b115947-a1cd-414d-8df2-7187a9258f44

Task: Story 8 sim-half — score formula + endless loop.
Working dir: /home/user/cnz-s8-sim (branch s8/sim, base ddfea34).
Ownership: game/** only. contract/, STORIES.md, DESIGN.md, cmd/txexpand/, cmd/headless/ frozen. client/ + cmd/client/ owned by S8-CLI.

## 2025-12-17 02:13 — start
- Clone verified: s8/sim at ddfea34 (Story 7 merged, working tree clean).
- Read AGENT.md, STORIES.md, DESIGN.md, all game/ code, contract, cmd/client restart path.
- Baseline: gofmt clean, go vet clean, go test ./... -count=1 green (game 3.864s, client ok).
- Restart path (Story 4, client-side, frozen): fresh game = game.NewGame(seed) + SetWaveGrowth + SetWaveInterval; score resets via fresh World. sim-side restart work = verification only (test).
- State-hash: Score already an int64 field in the chain — no hash change (per task note).
- Score design (documented, tuning material): Score = floor(ScoreWeight * (100*waves + 10*kills + 250*citiesAlive)); alive = cityHP>0 (v1, 0/1); ScoreWeight default 1.0, per-World SetScoreWeight, <=0 clamps to 0. Alive bonus is live: fresh run floors at 250, lapses the death tick (flag to lead).
## 2025-12-17 02:23 — decisions
- Score formula: Score = floor(ScoreWeight * (100*waves + 10*kills + 250*citiesAlive)); citiesAlive = 1 while cityHP>0 (v1: single city, 0/1). Constants derived from sim numbers (cumulative spawns: wave 10 = 32, wave 20 = 197 at growth 1.2); documented in game/score.go; tuning material, not playtest-validated (user away).
- Single tunable: ScoreWeight (default 1.0, per-World SetScoreWeight, mirroring SetWaveGrowth; <=0 clamps to 0 — never negative, 0 disables). CLI flag belongs to the client half (-scoreweight) — reported, NOT added (cmd/client frozen).
- Known semantics: alive bonus is LIVE — fresh run floors at 250; bonus lapses on the game-over tick (score drops by 250 at death). Honest literal reading of 'cities alive'; flagged to lead for a ruling.
- Endless loop: no sim-side change needed — restart is the client's mechanic (fresh NewGame(seed), same seed); verified by tests (injected state + real unit-kill path). NOT building run history (client half's job).

## 2025-12-17 02:37 — completion
- game/score.go (new): formula + constants + derivation doc + SetScoreWeight + score().
- game/world.go: scoreWeight field + NewGame init + snapshot() Score: w.score(); comment updates.
- game/combat.go: stale Score doc line updated (formula lives in score.go).
- game/score_test.go (new): TestScoreFormula (exact components), TestScoreMonotonicity (waves/kills/alive), TestScoreWeightTunable, TestScoreDeterminism, TestRestartResetsScore (injected + real kill path).
- Checks: gofmt clean, go vet ./... clean, go test ./... -count=1 ALL GREEN (game 4.175s; client/cmd/txexpand/contract ok). Two formula-expectation arithmetic errors fixed during test iteration.
- Commit: b0e487f (s8/sim) — "story/8: score formula — weighted sum (waves*100 + kills*10 + cities-alive*250), single ScoreWeight multiplier". Only game/ files. Working tree clean.
- No requests submitted (nothing needed a lead ruling; hash encoding untouched per task note).
- Open flags: (1) alive-bonus cliff + 250 floor semantics — lead ruling; (2) DESIGN.md row for the formula — needs lead commit (frozen); (3) -scoreweight CLI flag — client half (S8-CLI); (4) run history (last N scores) — client half (S8-CLI); (5) playtest PENDING-USER.
