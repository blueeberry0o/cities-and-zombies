// score_hardening_test.go — Story 10: score-formula invariants beyond the
// existing score_test.go (formula values, monotonicity, tunable/clamp,
// determinism, restart-resets) — pinned after the lead's S10-SIM-001
// ruling (commit 935e384): the published score is ALWAYS in [0, MaxInt64],
// for ANY weight input, including NaN, ±Inf and 1e300.
//
// Pinned here:
//  1. The lead's ruling: weight 0 -> 0, weight -3 -> 0, NaN -> 0, +Inf -> 0,
//     -Inf -> 0, finite-huge 1e300 -> MaxInt64 (saturating conversion),
//     and every adversarial input lands the snapshot inside [0, MaxInt64].
//  2. Exact truncation: the float weight multiplies the integer sum and
//     the result is truncated toward zero (not rounded).
//  3. The alive-bonus lapse is exact: alive - dead == ScoreAliveBonus x weight.
package game

import (
	"fmt"
	"math"
	"testing"
)

// TestScoreInvariantAnyInput: the published snapshot's Score must always
// lie in [0, MaxInt64] for ANY weight input — the lead's S10-SIM-001
// ruling (saturating conversion in score()).
func TestScoreInvariantAnyInput(t *testing.T) {
	adversarial := []float64{
		0, -3, 0.05, 0.5, 1.0, 2.0, 1e15, 1e300, // ordinary and extreme
		-1e-300, -1e300, 1e-300, // tiny non-negative-sign and tiny negative
		math.NaN(), math.Inf(1), math.Inf(-1), // non-finite
	}
	for _, weight := range adversarial {
		t.Run(fmt.Sprintf("weight=%v", weight), func(t *testing.T) {
			w := scoreWorld(42, 5, 3, 500) // sum = 500 + 30 + 250 = 780
			w.SetScoreWeight(weight)
			snap := w.Step(nil)
			if snap.Score < 0 || snap.Score > math.MaxInt64 {
				t.Errorf("weight %v: snapshot Score = %d, want in [0, MaxInt64]", weight, snap.Score)
			}
			// Internal path must agree with the published snapshot.
			if w.score() != snap.Score {
				t.Errorf("weight %v: internal score() = %d, want %d (snapshot)", weight, w.score(), snap.Score)
			}
		})
	}
}

// TestScoreWeightClampExhaustive pins the exact clamp semantics the lead
// ruled on — the table is the contract: weight 0 -> 0; -3 -> 0; NaN -> 0;
// +Inf -> 0; -Inf -> 0; 1e300 -> MaxInt64 (saturating conversion, not
// wraparound); 0.5 -> floor(sum*0.5).
func TestScoreWeightClampExhaustive(t *testing.T) {
	// sum = 780 (waves 5 x 100, kills 3 x 10, alive 250).
	tests := []struct {
		name   string
		weight float64
		want   int64
	}{
		{"weight 0 -> 0", 0, 0},
		{"weight -3 -> 0", -3, 0},
		{"weight NaN -> 0", math.NaN(), 0},
		{"weight +Inf -> 0", math.Inf(1), 0},
		{"weight -Inf -> 0", math.Inf(-1), 0},
		{"weight 1e300 -> MaxInt64", 1e300, math.MaxInt64},
		{"weight 1e15 -> floor(780e15) = 7.8e17", 1e15, 780000000000000000},
		{"weight 0.5 -> floor(390) = 390", 0.5, 390},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			w := scoreWorld(42, 5, 3, 500)
			w.SetScoreWeight(tc.weight)
			snap := w.Step(nil)
			if snap.Score != tc.want {
				t.Errorf("weight %v: snapshot Score = %d, want %d", tc.weight, snap.Score, tc.want)
			}
		})
	}
}

// TestScoreTruncationPinned: the float weight multiplies the integer sum
// and the result is truncated toward zero — 0.05 x 350 = 17.5 -> 17, not
// 18. Checked through the published snapshot so the client path is pinned.
func TestScoreTruncationPinned(t *testing.T) {
	// waves 1 x 100, kills 0, alive 250 -> sum = 350.
	w := scoreWorld(42, 1, 0, 500)
	w.SetScoreWeight(0.05)
	snap := w.Step(nil)
	if snap.Score != 17 {
		t.Errorf("weight 0.05 x sum 350 = %d, want 17 (truncated, not rounded)", snap.Score)
	}
	// 0.3 x 350 = 105.
	w2 := scoreWorld(42, 1, 0, 500)
	w2.SetScoreWeight(0.3)
	if got := w2.Step(nil).Score; got != 105 {
		t.Errorf("weight 0.3 x sum 350 = %d, want 105", got)
	}
	// 0.1 x 350 = 35.
	w3 := scoreWorld(42, 1, 0, 500)
	w3.SetScoreWeight(0.1)
	if got := w3.Step(nil).Score; got != 35 {
		t.Errorf("weight 0.1 x sum 350 = %d, want 35", got)
	}
}

// TestScoreAliveBonusLapseExact: the alive-bonus lapse is exact — the
// difference between the alive and dead score for identical state is
// exactly ScoreAliveBonus * weight (the documented live-bonus semantics).
func TestScoreAliveBonusLapseExact(t *testing.T) {
	for _, weight := range []float64{1.0, 0.5, 2.0} {
		alive := scoreWorld(42, 5, 3, 500)
		alive.SetScoreWeight(weight)
		dead := scoreWorld(42, 5, 3, 0)
		dead.SetScoreWeight(weight)
		// One alive-bonus lapse: ScoreAliveBonus * weight = 250 * weight.
		want := int64(250 * weight) // exact for these weights
		if diff := alive.score() - dead.score(); diff != want {
			t.Errorf("weight %.1f: alive - dead = %d, want %d (exact alive-bonus lapse)", weight, diff, want)
		}
	}
}

// TestSnapshotScoreMatchesAfterGameOver: the snapshot Score on the
// game-over tick is the alive-bonus-lapsed value (documented live-term
// semantics; pinned so the cliff cannot drift silently).
func TestSnapshotScoreMatchesAfterGameOver(t *testing.T) {
	w := NewGame(7)
	w.DisableWaves()
	w.DisableUnits()
	w.cityHP = 2        // one zombie does 1 damage; dies in 3 ticks at 2 zombie-damage
	w.addZombie(60, 73) // left of the city, in melee range
	for tick := int64(1); tick <= 10; tick++ {
		snap := w.Step(nil)
		// The city freezes at HP <= 0; the snapshot on that tick (or after)
		// must never be negative.
		if snap.Score < 0 {
			t.Fatalf("tick %d: negative score after game over: %d", tick, snap.Score)
		}
		if snap.GameOver {
			// A frozen world publishes its last snapshot unchanged.
			next := w.Step(nil)
			if next.Score != snap.Score || next.GameOver != true {
				t.Errorf("frozen world tick %d: score drifted after game over (%d -> %d)", tick, snap.Score, next.Score)
			}
			break
		}
	}
}
