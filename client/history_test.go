package client

import (
	"testing"

	"citiesandzombies/contract"
)

// gameOverSnap builds a minimal snapshot whose GameOver flag and Score are
// what the fixture wants. Every other field is irrelevant to recording.
func gameOverSnap(score int64) contract.WorldSnapshot {
	return contract.WorldSnapshot{GameOver: true, Score: score}
}

func runningSnap(score int64) contract.WorldSnapshot {
	return contract.WorldSnapshot{GameOver: false, Score: score}
}

// TestRunHistoryRecordsOnLatch: a run records its final score exactly once,
// at the GameOver rising edge — a steady game-over screen must not record
// again, and the record carries the snapshot's score verbatim (the client
// never recomputes the formula).
func TestRunHistoryRecordsOnLatch(t *testing.T) {
	h := NewRunHistory(10)
	if got := h.Observe(runningSnap(0)); got {
		t.Error("Observe(running) = true, want false")
	}
	if h.Len() != 0 {
		t.Fatalf("Len() = %d after running snapshot, want 0", h.Len())
	}
	if got := h.Observe(gameOverSnap(42)); !got {
		t.Error("Observe(game-over latch) = false, want true")
	}
	// The same frozen world held across frames records nothing more.
	for i := 0; i < 3; i++ {
		if got := h.Observe(gameOverSnap(42)); got {
			t.Errorf("Observe(steady game-over) = true on iteration %d, want false", i)
		}
	}
	if h.Len() != 1 {
		t.Fatalf("Len() = %d after steady game-over, want 1", h.Len())
	}
	if got := h.Scores(); len(got) != 1 || got[0] != 42 {
		t.Errorf("Scores() = %v, want [42]", got)
	}
}

// TestRunHistoryOverflow pins the cap: the history keeps the newest Max
// scores, newest first, and drops the oldest when the cap is exceeded.
func TestRunHistoryOverflow(t *testing.T) {
	h := NewRunHistory(3)
	// Five finished runs, each latching once (fresh snapshot between runs
	// re-arms the edge, exactly as the frame loop drives it).
	for _, score := range []int64{10, 20, 30, 40, 50} {
		if !h.Observe(gameOverSnap(score)) {
			t.Errorf("Observe(game-over, score %d) = false, want true", score)
		}
		h.Observe(runningSnap(0)) // fresh run: re-arm the edge
	}
	want := []int64{50, 40, 30} // newest first, cap 3
	if got := h.Scores(); len(got) != len(want) || got[0] != want[0] || got[1] != want[1] || got[2] != want[2] {
		t.Errorf("Scores() = %v, want %v", got, want)
	}
	if h.Len() != 3 {
		t.Errorf("Len() = %d, want 3", h.Len())
	}
}

// TestRunHistoryPersistsAcrossRestart: the history is the session's record —
// a restart (fresh snapshot, GameOver false) must NOT clear it, and the
// next run's latch must prepend the new score on top of the old ones.
func TestRunHistoryPersistsAcrossRestart(t *testing.T) {
	h := NewRunHistory(10)
	h.Observe(gameOverSnap(11)) // run 1 ends
	h.Observe(runningSnap(0))   // restart: fresh run begins
	h.Observe(gameOverSnap(22)) // run 2 ends
	h.Observe(runningSnap(0))   // restart: fresh run begins again
	h.Observe(gameOverSnap(33)) // run 3 ends
	want := []int64{33, 22, 11} // newest first, nothing cleared
	if got := h.Scores(); len(got) != len(want) || got[0] != want[0] || got[1] != want[1] || got[2] != want[2] {
		t.Errorf("Scores() = %v, want %v", got, want)
	}
}

// TestRunHistoryMaxZero: a cap of 0 is a disabled history — Observe never
// records and Scores is nil (the renderer's nil-check skips the line).
func TestRunHistoryMaxZero(t *testing.T) {
	h := NewRunHistory(0)
	if got := h.Observe(gameOverSnap(42)); got {
		t.Error("Observe = true on a disabled history, want false")
	}
	if h.Len() != 0 {
		t.Errorf("Len() = %d on a disabled history, want 0", h.Len())
	}
	if got := h.Scores(); got != nil {
		t.Errorf("Scores() = %v, want nil", got)
	}
}

// TestRunHistoryScoresReturnsCopy pins the contract: callers may retain the
// returned slice past the frame (the renderer hands it to the output buffer
// and the caller must not alias the internal state). Mutating the returned
// slice must not corrupt subsequent reads.
func TestRunHistoryScoresReturnsCopy(t *testing.T) {
	h := NewRunHistory(10)
	h.Observe(gameOverSnap(7))
	first := h.Scores()
	first[0] = -999
	second := h.Scores()
	if len(second) != 1 || second[0] != 7 {
		t.Errorf("second read = %v after mutating first, want [7]", second)
	}
}

// --- Story 10 hardening: run-history invariants ---

// TestRunHistoryNegativeMaxDisables: a NEGATIVE max is clamped to 0 — the
// history is disabled (Observe never records; Len/Scores stay empty).
func TestRunHistoryNegativeMaxDisables(t *testing.T) {
	h := NewRunHistory(-3)
	if got := h.Observe(gameOverSnap(9)); got {
		t.Error("Observe = true on a negative-max history, want false")
	}
	if h.Len() != 0 {
		t.Errorf("Len() = %d, want 0", h.Len())
	}
	if got := h.Scores(); got != nil {
		t.Errorf("Scores() = %v, want nil", got)
	}
}

// TestRunHistoryEmptyReturnsNilScores: a freshly constructed history (no
// observations yet) reports Len 0 and a nil slice — the caller's nil-check
// skips the history line without any nil handling.
func TestRunHistoryEmptyReturnsNilScores(t *testing.T) {
	h := NewRunHistory(10)
	if h.Len() != 0 {
		t.Errorf("Len() = %d on a fresh history, want 0", h.Len())
	}
	if got := h.Scores(); got != nil {
		t.Errorf("Scores() = %v, want nil", got)
	}
}

// TestRunHistoryCapOne: a cap of 1 keeps only the newest score — every
// later latch drops the prior record.
func TestRunHistoryCapOne(t *testing.T) {
	h := NewRunHistory(1)
	for _, score := range []int64{5, 9, 14} {
		if !h.Observe(gameOverSnap(score)) {
			t.Errorf("Observe(game-over, score %d) = false, want true", score)
		}
		h.Observe(runningSnap(0)) // fresh run: re-arm
	}
	if got := h.Scores(); len(got) != 1 || got[0] != 14 {
		t.Errorf("Scores() = %v, want [14] (cap 1)", got)
	}
	if h.Len() != 1 {
		t.Errorf("Len() = %d, want 1", h.Len())
	}
}

// TestRunHistoryCapTenNewestFirst: the shipped cap (10, pinned by the
// cmd/client wiring) keeps the 10 newest scores — 12 finished runs drop
// the two oldest.
func TestRunHistoryCapTenNewestFirst(t *testing.T) {
	h := NewRunHistory(10)
	for i := int64(1); i <= 12; i++ {
		score := i * 100
		if !h.Observe(gameOverSnap(score)) {
			t.Fatalf("Observe(game-over, score %d) = false, want true", score)
		}
		h.Observe(runningSnap(0)) // fresh run: re-arm
	}
	want := []int64{1200, 1100, 1000, 900, 800, 700, 600, 500, 400, 300}
	got := h.Scores()
	if len(got) != len(want) {
		t.Fatalf("Scores() = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("Scores()[%d] = %d, want %d", i, got[i], want[i])
		}
	}
	if h.Len() != 10 {
		t.Errorf("Len() = %d, want 10 (cap)", h.Len())
	}
}

// TestRunHistoryScoresCopyAfterGrowth: a returned slice stays a copy even
// across later growth — mutating an early read must not corrupt later
// reads (the caller retains slices across frames by contract).
func TestRunHistoryScoresCopyAfterGrowth(t *testing.T) {
	h := NewRunHistory(10)
	h.Observe(gameOverSnap(7))
	first := h.Scores()
	first[0] = -999
	h.Observe(runningSnap(0))  // fresh run: re-arm the edge
	h.Observe(gameOverSnap(8)) // prepend new score (history grows to 2)
	second := h.Scores()
	if len(second) != 2 || second[0] != 8 || second[1] != 7 {
		t.Errorf("Scores() = %v after mutating the early read, want [8 7]", second)
	}
}
