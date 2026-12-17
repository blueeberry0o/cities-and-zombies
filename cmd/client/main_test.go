package main

import (
	"path/filepath"
	"regexp"
	"testing"
	"time"

	"citiesandzombies/client"
	"citiesandzombies/contract"
	"citiesandzombies/game"
)

// TestTxLogNamePrefix: the transaction log base name gains a
// YYYYMMDD-hhmmss- prefix per run (user request 2026-12-16); "off"/""
// pass through; directories are preserved around the stamped base.
func TestTxLogNamePrefix(t *testing.T) {
	stamp := regexp.MustCompile(`^\d{8}-\d{6}-`)
	if got := txLogName("cnz-tx.log"); !stamp.MatchString(got) || filepath.Base(got) != got {
		t.Fatalf("txLogName(cnz-tx.log) = %q, want stamped base only", got)
	}
	if got := txLogName("off"); got != "off" {
		t.Fatalf("txLogName(off) = %q, want off", got)
	}
	if got := txLogName(""); got != "" {
		t.Fatalf("txLogName(\"\") = %q, want empty", got)
	}
	custom := regexp.MustCompile(`^\d{8}-\d{6}-my-cnz-tx\.log$`)
	got := txLogName("logs/my-cnz-tx.log")
	if !custom.MatchString(filepath.Base(got)) || filepath.Dir(got) != "logs" {
		t.Fatalf("txLogName(logs/my-cnz-tx.log) = %q, want logs/<stamp>-my-cnz-tx.log", got)
	}
}

// TestExitReason: the log's end marker names a defeat as "lost" (the run
// ended because the city fell), not as a quit (user report 2026-12-16).
func TestExitReason(t *testing.T) {
	if got := exitReason(contract.WorldSnapshot{GameOver: true}, "ctrl-c"); got != "lost" {
		t.Fatalf("exitReason(game over, ctrl-c) = %q, want lost", got)
	}
	if got := exitReason(contract.WorldSnapshot{}, "ctrl-c"); got != "ctrl-c" {
		t.Fatalf("exitReason(alive, ctrl-c) = %q, want ctrl-c", got)
	}
	if got := exitReason(contract.WorldSnapshot{}, "pipe-closed"); got != "pipe-closed" {
		t.Fatalf("exitReason(alive, pipe-closed) = %q, want pipe-closed", got)
	}
}

// TestBuildCostsReadsContractConstants pins the Story 7 wiring: the
// injected cost map carries exactly the contract's build constants (read
// live — no hardcoded values, so balance tuning in the contract flows
// through without code changes), for the two paid build modes, and
// nothing for demolish (not a paid build).
func TestBuildCostsReadsContractConstants(t *testing.T) {
	got := buildCosts()
	if len(got) != 2 {
		t.Fatalf("buildCosts() carries %d entries, want exactly 2 (wall, tower): %#v", len(got), got)
	}
	if cost, ok := got[client.BuildWall]; !ok || cost != contract.WallCost {
		t.Errorf("buildCosts()[BuildWall] = %d, ok=%v, want %d", cost, ok, contract.WallCost)
	}
	if cost, ok := got[client.BuildTower]; !ok || cost != contract.TowerCost {
		t.Errorf("buildCosts()[BuildTower] = %d, ok=%v, want %d", cost, ok, contract.TowerCost)
	}
	if _, ok := got[client.BuildDemolish]; ok {
		t.Error("buildCosts() carries a demolish entry; demolish is not a paid build")
	}
	if _, ok := got[client.BuildNone]; ok {
		t.Error("buildCosts() carries a none entry; there is no build-mode-less cost")
	}
}

// TestRunHistoryMaxPinned: the session keeps the last 10 run scores
// (Story 8, "Run history: last N (N=10) scores"). Pinned as a constant so a
// drive-by change can't silently alter the shipped display without a
// test failing.
func TestRunHistoryMaxPinned(t *testing.T) {
	if runHistoryMax != 10 {
		t.Fatalf("runHistoryMax = %d, want 10 (Story 8 run-history cap)", runHistoryMax)
	}
}

// --- Story 10 hardening: wiring invariants ---

// TestDefaultSeedPinned: the shipped default seed (the fallback when no
// positional arg is given) is pinned so a drive-by change re-rolls the
// shipped session rather than silently reseeding every replay.
func TestDefaultSeedPinned(t *testing.T) {
	if defaultSeed != 42 {
		t.Errorf("defaultSeed = %d, want 42 (the shipped default)", defaultSeed)
	}
}

// TestFrameIntervalPinned: the frame interval is pinned at 100ms (10 fps),
// matching the sim's 10 tps — a drive-by change would drift the wall-clock
// speed of every replay.
func TestFrameIntervalPinned(t *testing.T) {
	if frameInterval != (100 * time.Millisecond) {
		t.Errorf("frameInterval = %v, want 100ms (10 fps)", frameInterval)
	}
}

// TestFlagDefaultsPinned pins the package-level flag defaults (S10-CLI-001:
// extracted so the values are testable without executing main()). The
// game-curve defaults are pinned against the game package's constants —
// the single source of truth — while the txlog/debug defaults are pinned
// as shipped literals.
func TestFlagDefaultsPinned(t *testing.T) {
	if defaultTxlogPath != "cnz-tx.log" {
		t.Errorf("defaultTxlogPath = %q, want cnz-tx.log", defaultTxlogPath)
	}
	if defaultDebug != false {
		t.Errorf("defaultDebug = %v, want false", defaultDebug)
	}
	if defaultWaveGrowth != game.WaveGrowth {
		t.Errorf("defaultWaveGrowth = %v, want game.WaveGrowth (%v)", defaultWaveGrowth, game.WaveGrowth)
	}
	if defaultWaveInterval != game.WaveInterval {
		t.Errorf("defaultWaveInterval = %v, want game.WaveInterval (%v)", defaultWaveInterval, game.WaveInterval)
	}
	if defaultScoreWeight != game.ScoreWeight {
		t.Errorf("defaultScoreWeight = %v, want game.ScoreWeight (%v)", defaultScoreWeight, game.ScoreWeight)
	}
}

// TestUnitIDsInOrder: the unit list is simulation-order-stable — zombies
// and other kinds are skipped, IDs keep their snapshot order, and the
// result is a fresh slice (caller-retained, not the snapshot's).
func TestUnitIDsInOrder(t *testing.T) {
	snap := contract.WorldSnapshot{
		Entities: []contract.EntityView{
			{ID: 10, Kind: contract.KindUnit, Pos: contract.Vec2{X: 0, Y: 0}},
			{ID: 20, Kind: contract.KindZombie, Pos: contract.Vec2{X: 1, Y: 1}},
			{ID: 30, Kind: contract.KindUnit, Pos: contract.Vec2{X: 2, Y: 2}},
			{ID: 40, Kind: contract.KindWall, Pos: contract.Vec2{X: 3, Y: 3}},
			{ID: 50, Kind: contract.KindTower, Pos: contract.Vec2{X: 4, Y: 4}},
			{ID: 60, Kind: contract.KindUnit, Pos: contract.Vec2{X: 5, Y: 5}},
		},
	}
	ids := unitIDsInOrder(snap)
	want := []int64{10, 30, 60}
	if len(ids) != len(want) {
		t.Fatalf("unitIDsInOrder() = %v, want %v", ids, want)
	}
	for i := range want {
		if ids[i] != want[i] {
			t.Errorf("unitIDsInOrder()[%d] = %d, want %d", i, ids[i], want[i])
		}
	}
	// A fresh slice: mutating it must not reach the snapshot.
	ids[0] = -1
	if snap.Entities[0].ID != 10 {
		t.Error("unitIDsInOrder() aliases the snapshot entities")
	}
}

// TestUnitIDsInOrderEmpty: with no live units, the result is empty (not
// nil) — callers range over it and treat nil as "empty".
func TestUnitIDsInOrderEmpty(t *testing.T) {
	snap := contract.WorldSnapshot{
		Entities: []contract.EntityView{
			{ID: 20, Kind: contract.KindZombie, Pos: contract.Vec2{X: 1, Y: 1}},
		},
	}
	ids := unitIDsInOrder(snap)
	if ids == nil {
		t.Error("unitIDsInOrder() = nil with zero units, want a (non-nil) empty slice")
	}
	if len(ids) != 0 {
		t.Errorf("unitIDsInOrder() = %v, want empty", ids)
	}
}

// TestFindUnitPos: the lookup returns the commanded unit's cell, misses
// unknown IDs, and does not confuse a non-unit entity carrying the same
// ID with the unit (the kind filter is load-bearing).
func TestFindUnitPos(t *testing.T) {
	pos := contract.Vec2{X: 7, Y: 2}
	snap := contract.WorldSnapshot{
		Entities: []contract.EntityView{
			{ID: 42, Kind: contract.KindZombie, Pos: contract.Vec2{X: 0, Y: 0}},
			{ID: 43, Kind: contract.KindUnit, Pos: pos},
		},
	}
	got, ok := findUnitPos(snap, 43)
	if !ok || got != pos {
		t.Errorf("findUnitPos(43) = (%+v, %v), want (%+v, true)", got, ok, pos)
	}
	// An unknown ID misses.
	if _, miss := findUnitPos(snap, 99); miss {
		t.Error("findUnitPos(99) must miss")
	}
	// A non-unit entity carrying the target ID must NOT be returned
	// (the kind filter is load-bearing).
	got, ok = findUnitPos(snap, 42)
	if ok {
		t.Errorf("findUnitPos(42) = (%+v, true), want a miss (42 is a zombie)", got)
	}
}
