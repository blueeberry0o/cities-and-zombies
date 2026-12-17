// score_test.go — Story 8: the score formula (table-driven), score
// tunability, restart-resets-score and score determinism.
//
// The formula (see score.go for the documented derivation) is:
//
//	Score = floor(ScoreWeight * (ScorePerWave*waves + ScorePerKill*kills + ScoreAliveBonus*citiesAlive))
//
// with citiesAlive = 1 while the city has HP > 0 else 0 (v1: one city, a
// 0/1 term). Tests stay white-box (package game): they inject waves/kills/
// cityHP directly, then assert the published snapshot matches the formula.
package game

import (
	"testing"
)

// scoreWorld returns a fresh world with the given run state injected, so a
// test can pin the formula to exact inputs. A single Step is NOT run — the
// injected state is asserted through the same snapshot() the client reads.
func scoreWorld(seed int64, waves, kills, cityHP int64) *World {
	w := NewGame(seed)
	w.waves.wave = waves
	w.kills = kills
	w.cityHP = cityHP
	return w
}

// TestScoreFormula: the published snapshot's Score equals the formula,
// with exact components. Table-driven over (waves, kills, cityHP).
func TestScoreFormula(t *testing.T) {
	tests := []struct {
		name   string
		waves  int64
		kills  int64
		cityHP int64
		want   int64
	}{
		{"fresh run: alive floor", 0, 0, 500, 250},
		{"one wave only", 1, 0, 500, 350},
		{"one kill only", 0, 1, 500, 260},
		{"two waves, three kills, city alive", 2, 3, 500, 200 + 30 + 250},
		{"two waves, three kills, city dead", 2, 3, 0, 230},
		{"zero run at death: no components", 0, 0, 0, 0},
		{"full composition, alive", 7, 42, 500, 700 + 420 + 250},
		{"full composition, dead", 7, 42, 0, 700 + 420},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			w := scoreWorld(42, tc.waves, tc.kills, tc.cityHP)
			snap := w.Step(nil) // snapshot() wiring: the published Score is the formula
			if snap.Score != tc.want {
				t.Errorf("snapshot Score = %d, want %d (waves=%d kills=%d cityHP=%d)", snap.Score, tc.want, tc.waves, tc.kills, tc.cityHP)
			}
			if w.score() != tc.want {
				t.Errorf("w.score() = %d, want %d", w.score(), tc.want)
			}
		})
	}
}

// TestScoreMonotonicity: with the city alive and one component injected,
// a strictly larger component yields a strictly larger score. The
// alive term is bounded and lapses at death by design (documented) —
// asserted here so the cliff is pinned as accepted behavior, not an
// accident.
func TestScoreMonotonicity(t *testing.T) {
	alive := scoreWorld(42, 5, 10, 500)
	dead := scoreWorld(42, 5, 10, 0)
	if dead.score() >= alive.score() {
		t.Errorf("city-dead score %d should be strictly below the alive score %d (alive bonus lapses)", dead.score(), alive.score())
	}
	moreWaves := scoreWorld(42, 6, 10, 500)
	if moreWaves.score() <= alive.score() {
		t.Errorf("more waves: score %d should be strictly above %d", moreWaves.score(), alive.score())
	}
	moreKills := scoreWorld(42, 5, 11, 500)
	if moreKills.score() <= alive.score() {
		t.Errorf("more kills: score %d should be strictly above %d", moreKills.score(), alive.score())
	}
	// Monotonicity must survive a non-unit weight too.
	for _, weight := range []float64{0.5, 2.0} {
		w := scoreWorld(42, 5, 10, 500)
		w.SetScoreWeight(weight)
		base := w.score()
		w2 := scoreWorld(42, 6, 10, 500)
		w2.SetScoreWeight(weight)
		if w2.score() <= base {
			t.Errorf("weight %.1f: more waves must strictly increase score (%d vs %d)", weight, w2.score(), base)
		}
	}
}

// TestScoreWeightTunable: the single multiplier tunes the whole formula
// (parity with SetWaveGrowth); <= 0 clamps to 0 (score disabled, never
// negative).
func TestScoreWeightTunable(t *testing.T) {
	tests := []struct {
		name   string
		weight float64
		want   int64
	}{
		{"double the whole formula", 2.0, 1560},
		{"half the whole formula", 0.5, 390},
		{"zero disables it", 0, 0},
		{"negative clamps to zero", -3, 0},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			w := scoreWorld(42, 5, 3, 500) // sum = 500 + 30 + 250 = 780
			w.SetScoreWeight(tc.weight)
			if got := w.score(); got != tc.want {
				t.Errorf("score = %d, want %d (weight=%.2f, sum=780)", got, tc.want, tc.weight)
			}
			snap := w.Step(nil)
			if snap.Score != tc.want {
				t.Errorf("snapshot Score = %d, want %d", snap.Score, tc.want)
			}
		})
	}
}

// TestScoreDeterminism: identical fresh worlds produce identical scores
// at every tick (wave 1 fires at tick 100, so the loop crosses it), and
// the formula is a pure function of the state — two injected-identical
// worlds agree.
func TestScoreDeterminism(t *testing.T) {
	a, b := NewGame(42), NewGame(42)
	for i := 1; i <= 150; i++ {
		sa, sb := a.Step(nil), b.Step(nil)
		if sa.Score != sb.Score {
			t.Fatalf("tick %d: Score diverged: %d vs %d", i, sa.Score, sb.Score)
		}
	}
	w1 := scoreWorld(99, 4, 2, 500)
	w2 := scoreWorld(99, 4, 2, 500)
	if w1.score() != w2.score() {
		t.Errorf("identical injected states diverged: %d vs %d", w1.score(), w2.score())
	}
}

// TestRestartResetsScore: the Story 4 restart path (client creates a fresh
// game.NewGame(seed) on any keypress on the game-over screen) resets the
// score to the fresh-run floor — no waves, no kills, city alive.
func TestRestartResetsScore(t *testing.T) {
	// Mid-run state, then the restart: a fresh World must publish the
	// fresh-run baseline, never the previous run's score.
	w := scoreWorld(42, 7, 9, 350)
	if got := w.Step(nil).Score; got != 700+90+250 {
		t.Fatalf("pre-restart Score = %d, want %d", got, 700+90+250)
	}
	fresh := NewGame(42) // the client's restart path: same seed, new world
	snap := fresh.Step(nil)
	if snap.Score != 250 {
		t.Errorf("post-restart Score = %d, want %d (fresh-run floor)", snap.Score, 250)
	}
	if snap.Kills != 0 || snap.Wave != 0 || snap.CityHP != CityMaxHP0 || snap.Resources != 0 {
		t.Errorf("post-restart state not clean: Kills=%d Wave=%d CityHP=%d Resources=%d", snap.Kills, snap.Wave, snap.CityHP, snap.Resources)
	}

	// Same through a REAL kill path (not just injected state): the
	// post-restart baseline must hold after actual combat.
	w2 := NewGame(7)
	w2.DisableWaves()
	w2.DisableUnits()
	w2.debugAddUnit(50, 75)
	w2.addZombie(52, 75) // within DefenseRadius of the debug unit
	snap2 := w2.Step(nil)
	if snap2.Kills != 1 {
		t.Fatalf("Kills = %d, want 1 (setup)", snap2.Kills)
	}
	wantScore := int64(10 + 250) // one kill, city alive, zero waves, default weight
	if snap2.Score != wantScore {
		t.Errorf("mid-run Score = %d, want %d", snap2.Score, wantScore)
	}
	fresh2 := NewGame(7)
	snap3 := fresh2.Step(nil)
	if snap3.Score != 250 || snap3.Kills != 0 || snap3.Wave != 0 {
		t.Errorf("post-restart Score = %d (kills=%d, waves=%d), want 250 (kills=0, waves=0)",
			snap3.Score, snap3.Kills, snap3.Wave)
	}
}
