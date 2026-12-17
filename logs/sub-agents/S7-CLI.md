> Archived 2026-12-17 from note 521b22c6-7d23-415b-b64c-b43926517e60 (note emptied after archiving). delegate_task_id: ad397786-4132-48d0-8a65-0f9f6d91aa91.

# S7-CLI activity log — delegate_task_id ad397786-4132-48d0-8a65-0f9f6d91aa91

Task: client half of Story 7 (kill-bounty economy) for Cities and Zombies Go terminal RTS.
Working dir: /home/user/cnz-s7-client (branch s7/client, started at e2be42a).
Ownership: client/** and cmd/client/** only. contract/, STORIES.md, DESIGN.md, cmd/txexpand/, cmd/headless/ frozen. game/ belongs to S7-SIM.

## 2026-12-18 — start
- Task received from lead (chat a8801bde-3114-4220-83ba-dc811784c429).
- Repo docs read (AGENT.md, STORIES.md, DESIGN.md grep) + client/ renderer.go, input.go, txlog.go, color.go, client_test.go, gameover_test.go, input_test.go, cmd/client/main.go, contract/contract.go, game/ layout.
- Baseline: go test ./... green; branch s7/client at e2be42a clean.

## 2026-12-18 — decisions / actions
- client/ presentation layer stays game-free (only txlog.go imports game/ today); injected plain-data design for costs.
- HUD: status line extended to "tick | wave | alive | city H/M | res R | score S" (res inserted before score).
- Cost display (renderer side, no sim dependency): ANSI gains BuildCosts map[BuildMode]int64; wall/tower hint suffix gains " [build:MODE cost=N]" when cost known, plus " INSUFFICIENT (have R)" when snapshot.Resources < cost; demolish never shows a cost; unknown cost = bare mode suffix (unchanged Story 6 behavior).
- INSUFFICIENT warning is pre-warn only: client never blocks Enter (sim stays authoritative); input.go unchanged.
- REQUEST-ID S7-CLI-001 sent to lead (STATE: PROPOSED — BLOCKING).
- Existing tests updated: hudSnapshot gains res; wantStatusLine/statusFor include res; doc comments updated.
- New tests (client/resources_test.go): TestStatusLineShowsResources (both modes), TestBuildCostHintWall (sufficient/short/zero, both modes), TestBuildCostHintTower (insufficient), TestDemolishModeShowsNoCost, TestUnknownCostShowsNoSuffix, TestBuildModeSuffixIdenticalAcrossModes.

## 2026-12-18 — completion batch 1
- COMMIT 4e5ba96 on s7/client: "story/7: HUD resource pool + build-cost hint display (renderer-side, seam-unwired)". 5 files changed, +250/-24.
- git diff --name-only e2be42a..HEAD (batch 1): client/client_test.go, client/gameover_test.go, client/renderer.go, client/resources_test.go, cmd/client/main.go — all within client/** and cmd/client/**.
- Checks: gofmt -l . empty; go vet ./... clean; go test ./... -count=1 green.

## 2026-12-18 — lead ruling + completion batch 2
- S7-CLI-001 APPROVED: cost constants live in the contract as single source of truth — contract/contract.go on main (commit 4233591) now has `contract.WallCost int64 = 10` and `contract.TowerCost int64 = 25` (lead-set provisional values; balance pass may propose adjustments via fresh request; read constants live, never hardcode).
- git fetch /home/user/cities-and-zombies main:refs/remotes/origin/main + git merge origin/main into s7/client (merge commit 2779ad9). Contract constants merged in; contract/ stays frozen for me.
- cmd/client wiring: buildCosts() helper (read live from contract constants) injected into ANSI.BuildCosts; demolish cost-free; extraction to a helper for unit-testing.
- New test (cmd/client/main_test.go): TestBuildCostsReadsContractConstants — exactly 2 entries (wall/tower), values read from contract constants, no demolish/none entries.
- COMMIT e6ad0b0 on s7/client: "story/7: wire build costs into renderer from contract constants (S7-CLI-001 approved)". 2 files changed, +45/-6.
- Checks: gofmt -l . empty; go vet ./... clean; go test ./... -count=1 green (client 0.080s, cmd/client 0.002s, cmd/txexpand 2.693s, contract, game 3.932s).
- Smoke test: piped 'b'/'t'/'x' — hints render live constants ([build:wall cost=10], [build:tower cost=25], [demolish]) with INSUFFICIENT (have 0) (Resources=0 until S7-SIM wires the pool; sim stays authoritative).
- Ownership verified: my two commits touch only client/** and cmd/client/**; contract/contract.go diff in cumulative view is the lead's merged commit, not an edit.

## 2026-12-18 — lead status notice: values re-ruled, report ACCEPTED
- Lead notice: contract build-cost values ruled WallCost 10→50, TowerCost 25→150 (main commit 28564b0, S7-SIM-001 approved). Lead owns main; my branch is ready for the lead to pull s7/client in.
- No code change needed on my side: the client reads the constants live (buildCosts()/ANSI.BuildCosts + tests read contract values live, never hardcoded), so the new numbers will appear automatically.
- Report ACCEPTED by lead: ownership respected, tests green, INSUFFICIENT pre-warn behaving as designed against the unwired sim. Nothing further required from me.
- No action taken: no fetch/merge beyond lead instruction; no contract edits; no S7-SIM contact; no pushing.
- Values are provisional — any future tuning must arrive via a fresh lead-approved request (do not retune constants here).

## Pending / open
- NONE blocking. Client half complete and accepted by lead. Await: S7-SIM's economy work (resource pool, kill bounty, spend validation) and the user playtest.

## Next safe step
- Await lead actions. Do NOT touch S7-SIM's game/ half or lead-owned files.
