// restart_test.go — Story 10 scenario 5: restart/endless semantics.
//
// A fresh World per restart; the alive-city floor score (ScoreAliveBonus,
// 250 at the default weight); and client.RunHistory recording exactly one
// entry per finished run (rising-edge detection on GameOver).
package integration

import (
	"testing"

	"citiesandzombies/client"
	"citiesandzombies/contract"
	"citiesandzombies/game"
)

// TestRestartFreshWorldSemantics pins the fresh-world snapshot shape:
// own tick numbering, zero HUD, the 250 alive-city floor, CityHP full.
func TestRestartFreshWorldSemantics(t *testing.T) {
	// Fresh world, start of run.
	w := game.NewGame(42)
	snap := w.Step(nil)
	if snap.Tick != 1 {
		t.Errorf("fresh world tick 1: Tick = %d, want 1", snap.Tick)
	}
	if snap.Wave != 0 || snap.AliveZombies != 0 || snap.Kills != 0 || snap.Resources != 0 {
		t.Errorf("fresh world tick 1: wave=%d alive=%d kills=%d resources=%d, want 0s",
			snap.Wave, snap.AliveZombies, snap.Kills, snap.Resources)
	}
	if snap.CityHP != game.CityMaxHP0 || snap.CityMaxHP != game.CityMaxHP0 {
		t.Errorf("fresh world tick 1: CityHP=%d CityMaxHP=%d, want %d/%d",
			snap.CityHP, snap.CityMaxHP, game.CityMaxHP0, game.CityMaxHP0)
	}
	if snap.Score != game.ScoreAliveBonus {
		t.Errorf("fresh world tick 1: Score = %d, want %d (alive-city floor)", snap.Score, game.ScoreAliveBonus)
	}
	if snap.GameOver {
		t.Error("fresh world tick 1: GameOver = true, want false")
	}

	// Full run to the latch, then the restart: a fresh same-seed world —
	// the endless loop — resets the score by construction.
	final, latchTick := runNoInput(game.NewGame(42), 4000)
	if latchTick == 0 {
		t.Fatal("run did not reach game over within 4000 ticks")
	}
	t.Logf("run 1 latched at tick %d, final score %d", latchTick, final.Score)

	fresh := game.NewGame(42)
	snap = fresh.Step(nil)
	if snap.Score != game.ScoreAliveBonus {
		t.Errorf("restart fresh world tick 1: Score = %d, want floor %d (reset)", snap.Score, game.ScoreAliveBonus)
	}
	if snap.Score == final.Score {
		t.Errorf("restart world published the same score %d as the finished run — the score was not reset", snap.Score)
	}

	// The score then climbs again from the floor (endless loop).
	var end contract.WorldSnapshot
	for tick := int64(2); tick <= 400; tick++ {
		end = fresh.Step(nil)
	}
	if end.Score <= game.ScoreAliveBonus {
		t.Errorf("fresh world at tick 400: Score = %d, want > floor %d", end.Score, game.ScoreAliveBonus)
	}
	if end.Wave < 1 {
		t.Errorf("fresh world at tick 400: Wave = %d, want >= 1", end.Wave)
	}

}

// TestRunHistoryEdgeOncePerRun records one entry per finished run, on the
// rising game-over edge only — a steady game-over screen records nothing,
// and the history persists across the restart.
func TestRunHistoryEdgeOncePerRun(t *testing.T) {
	history := client.NewRunHistory(10)

	// Run 1: run to the latch, feeding every snapshot to the history.
	w := game.NewGame(42)
	var snap contract.WorldSnapshot
	var latchTick int64
	for tick := int64(1); tick <= 4000; tick++ {
		snap = w.Step(nil)
		history.Observe(snap)
		if snap.GameOver {
			latchTick = snap.Tick
			break
		}
	}
	if latchTick == 0 {
		t.Fatal("run 1 did not latch within 4000 ticks")
	}
	if history.Len() != 1 {
		t.Fatalf("history has %d entries after one finished run, want 1", history.Len())
	}
	scores := history.Scores()
	if len(scores) != 1 || scores[0] != snap.Score {
		t.Errorf("history scores = %v, want [%d] (the run's final score)", scores, snap.Score)
	}
	scoreRun1 := snap.Score

	// The steady game-over screen records nothing more.
	snap2 := w.Step(nil)
	history.Observe(snap2)
	if history.Len() != 1 {
		t.Errorf("history has %d entries after a steady game-over snapshot, want 1", history.Len())
	}

	// Restart: a fresh world starts and records nothing until ITS latch.
	w2 := game.NewGame(42)
	snap2 = w2.Step(nil)
	history.Observe(snap2)
	if history.Len() != 1 {
		t.Errorf("history has %d entries right after restart, want 1 (no record yet)", history.Len())
	}

	// Run 2 to the latch: the history records exactly one more entry,
	// newest first.
	var snap3 contract.WorldSnapshot
	var latchTick2 int64
	for tick := int64(1); tick <= 4000; tick++ {
		snap3 = w2.Step(nil)
		history.Observe(snap3)
		if snap3.GameOver {
			latchTick2 = snap3.Tick
			break
		}
	}
	if latchTick2 == 0 {
		t.Fatal("run 2 did not latch within 4000 ticks")
	}
	if history.Len() != 2 {
		t.Fatalf("history has %d entries after two runs, want 2", history.Len())
	}
	scores = history.Scores()
	if len(scores) != 2 || scores[1] != scoreRun1 {
		t.Errorf("history scores = %v, want [%d, %d] (newest first)", scores, snap3.Score, scoreRun1)
	}
	if scores[0] != snap3.Score {
		t.Errorf("history score[0] = %d, want the second run's final score %d", scores[0], snap3.Score)
	}
	t.Logf("run 1 latched at %d (score %d), run 2 latched at %d (score %d)",
		latchTick, scoreRun1, latchTick2, snap3.Score)
}
