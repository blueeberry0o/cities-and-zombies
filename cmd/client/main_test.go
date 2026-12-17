package main

import (
	"path/filepath"
	"regexp"
	"testing"

	"citiesandzombies/client"
	"citiesandzombies/contract"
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
