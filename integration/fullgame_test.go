// fullgame_test.go — Story 10 scenario 1: full-game scenarios driven through
// the contract seam (game.NewGame + Step), asserting game-level outcomes.
//
// (1a) No-input: zombies converge, the city HP falls, the game-over latch
//
//	latches, the world freezes afterwards.
//
// (1b) Defense: a scripted attack-move stream drives the army; kills accrue
//
//	resources (KillBounty per kill) and the score reflects them.
//
// (1c) Build: wall/tower placement spends the pool, rejection when short,
//
//	demolish works, the flow field re-paths after removal.
//
// (1d) Restart after game over: a fresh same-seed world is the endless loop.
package integration

import (
	"testing"

	"citiesandzombies/contract"
	"citiesandzombies/game"
)

func TestNoInputFullGame(t *testing.T) {
	w := game.NewGame(42)

	// Tick 1: fresh world — no waves yet, score is the alive-city floor.
	snap := w.Step(nil)
	if snap.Wave != 0 {
		t.Errorf("tick 1: Wave = %d, want 0 (Wave 1 lands at tick 100)", snap.Wave)
	}
	if snap.Score != game.ScoreAliveBonus {
		t.Errorf("tick 1: Score = %d, want %d (alive-city floor)", snap.Score, game.ScoreAliveBonus)
	}
	if snap.CityHP != game.CityMaxHP0 {
		t.Errorf("tick 1: CityHP = %d, want %d (fresh city)", snap.CityHP, game.CityMaxHP0)
	}
	if snap.AliveZombies != 0 {
		t.Errorf("tick 1: AliveZombies = %d, want 0", snap.AliveZombies)
	}
	if snap.GameOver {
		t.Errorf("tick 1: GameOver = true, want false")
	}

	// Zombies converge (the horde is inbound) and the city HP falls.
	converged := false
	firstSiegeTick := int64(0)
	var final contract.WorldSnapshot
	latchTick := int64(0)
	for tick := int64(2); tick <= 4000; tick++ {
		snap = w.Step(nil)
		if snap.Wave >= 1 && snap.AliveZombies > 0 {
			converged = true
		}
		if snap.CityHP < game.CityMaxHP0 && firstSiegeTick == 0 {
			firstSiegeTick = tick
		}
		if snap.GameOver {
			final = snap
			latchTick = tick
			break
		}
	}
	if !converged {
		t.Error("no zombie converged by tick 4000 (alive==0 throughout?)")
	}
	if firstSiegeTick == 0 {
		t.Error("never saw CityHP fall below 500 before the latch")
	}
	if latchTick == 0 {
		t.Fatal("no-input run did not latch game over within 4000 ticks")
	}
	t.Logf("game over latched at tick %d (wave %d, kills %d, alive %d, first siege at tick %d)",
		latchTick, final.Wave, final.Kills, final.AliveZombies, firstSiegeTick)
	if final.CityHP != 0 {
		t.Errorf("game-over CityHP = %d, want 0 (clamped)", final.CityHP)
	}
	if !final.GameOver {
		t.Errorf("GameOver = false at latch tick %d", latchTick)
	}
	if final.AliveZombies <= 0 {
		t.Errorf("game-over AliveZombies = %d, want > 0 (frozen horde)", final.AliveZombies)
	}
	if final.Score <= 0 {
		t.Errorf("game-over Score = %d, want > 0", final.Score)
	}

	// The world is frozen: further Steps return the same state.
	frozen := w.Step(nil)
	if frozen.Tick != final.Tick || frozen.CityHP != final.CityHP || frozen.Score != final.Score || !frozen.GameOver {
		t.Errorf("post-latch Step not frozen: got tick=%d hp=%d score=%d over=%v, want tick=%d hp=%d score=%d over=true",
			frozen.Tick, frozen.CityHP, frozen.Score, frozen.GameOver, final.Tick, final.CityHP, final.Score)
	}
}

func TestDefenseRunKillsAccrue(t *testing.T) {
	w := game.NewGame(42)

	// Hand-built scripted stream: every 250 ticks, the whole army
	// attack-moves toward the city center — the defense — so kills accrue
	// resources and the score reflects them. No commands spend resources,
	// so the pool must equal KillBounty exactly per kill.
	var snap contract.WorldSnapshot
	for tick := int64(1); tick <= 1500; tick++ {
		var cmds []contract.Command
		if tick%250 == 0 {
			cmds = []contract.Command{{Type: contract.CmdAttackMove, Target: contract.Vec2{X: 100, Y: 75}}}
		}
		snap = w.Step(cmds)
		if snap.GameOver {
			t.Fatalf("game ended early at tick %d — scenario assumes the defense holds at 1500", tick)
		}
	}

	if snap.Kills <= 0 {
		t.Error("no kills accrued in the defense run")
	}
	if snap.Resources != game.KillBounty*snap.Kills {
		t.Errorf("Resources = %d, want %d (KillBounty x kills)", snap.Resources, game.KillBounty*snap.Kills)
	}
	if snap.Score <= game.ScoreAliveBonus {
		t.Errorf("Score = %d, want > %d (alive-city floor)", snap.Score, game.ScoreAliveBonus)
	}
	if snap.Wave < 1 {
		t.Errorf("Wave = %d, want >= 1 (Wave 1 lands at tick 100)", snap.Wave)
	}
	if snap.CityHP != game.CityMaxHP0 {
		t.Errorf("CityHP = %d, want %d (the defense holds until 1500)", snap.CityHP, game.CityMaxHP0)
	}
	t.Logf("defense run: kills=%d resources=%d score=%d wave=%d", snap.Kills, snap.Resources, snap.Score, snap.Wave)
}

func TestBuildRunScenarios(t *testing.T) {
	// Fresh world: the pool starts at 0 — a paid build must be rejected and
	// leave the pool and the cell untouched.
	w := game.NewGame(42)
	snap := w.Step(nil)
	if snap.Resources != 0 {
		t.Fatalf("fresh world Resources = %d, want 0", snap.Resources)
	}
	wallX, wallY, ok := firstEmptyCell(snap, []int{78, 79, 80}, []int{97, 98, 99, 100, 101, 102, 103})
	if !ok {
		t.Fatal("no empty cell south of the city to build in")
	}
	before := snap.Resources
	snap = w.Step([]contract.Command{{Type: contract.CmdBuild, Target: contract.Vec2{X: wallX, Y: wallY}}})
	if got := cellAt(snap, wallX, wallY); got.Kind != contract.KindEmpty {
		t.Errorf("wall placement with 0 pool: cell Kind = %v, want Empty (rejected)", got.Kind)
	}
	if snap.Resources != before {
		t.Errorf("wall placement with 0 pool: Resources = %d, want %d (no spend)", snap.Resources, before)
	}

	// Run until the pool covers wall + tower (the most expensive builds).
	needed := contract.WallCost + contract.TowerCost
	for tick := int64(2); tick <= 2500; tick++ {
		snap = w.Step(nil)
		if snap.GameOver {
			t.Fatal("world game-over before the pool covered the builds")
		}
		if snap.Resources >= needed {
			break
		}
	}
	if snap.Resources < needed {
		t.Fatalf("pool never covered %d — scenario needs a funded pool", needed)
	}

	// Place a wall (spends WallCost) and a tower (spends TowerCost) on empty
	// cells south of the city.
	respW := snap.Resources
	snap = w.Step([]contract.Command{{Type: contract.CmdBuild, Target: contract.Vec2{X: wallX, Y: wallY}}})
	if got := cellAt(snap, wallX, wallY); got.Kind != contract.KindWall || got.WallHP != game.WallHP {
		t.Errorf("wall cell = %+v, want KindWall with WallHP=%d", got, game.WallHP)
	}
	if snap.Resources != respW-contract.WallCost {
		t.Errorf("wall placement: Resources = %d, want %d (spent WallCost=%d)",
			snap.Resources, respW-contract.WallCost, contract.WallCost)
	}

	towerX, towerY, ok := firstEmptyCell(snap, []int{78, 79, 80, 81, 82}, []int{97, 98, 99, 100, 101, 102, 103})
	if !ok {
		t.Fatal("no empty cell for the tower south of the city")
	}
	respT := snap.Resources
	snap = w.Step([]contract.Command{{Type: contract.CmdBuildTower, Target: contract.Vec2{X: towerX, Y: towerY}}})
	if got := cellAt(snap, towerX, towerY); got.Kind != contract.KindTower || got.WallHP != game.TowerHP {
		t.Errorf("tower cell = %+v, want KindTower with WallHP=%d", got, game.TowerHP)
	}
	if snap.Resources != respT-contract.TowerCost {
		t.Errorf("tower placement: Resources = %d, want %d (spent TowerCost=%d)",
			snap.Resources, respT-contract.TowerCost, contract.TowerCost)
	}

	// Re-build on an occupied cell: rejected, no spend.
	resp := snap.Resources
	snap = w.Step([]contract.Command{{Type: contract.CmdBuild, Target: contract.Vec2{X: wallX, Y: wallY}}})
	if got := cellAt(snap, wallX, wallY); got.Kind != contract.KindWall {
		t.Errorf("re-build on wall cell: Kind = %v, want KindWall (rejected)", got.Kind)
	}
	if snap.Resources != resp {
		t.Errorf("re-build on occupied cell: Resources = %d, want %d (no spend)", snap.Resources, resp)
	}

	// Demolish both: cells return to empty ground; demolish refunds nothing
	// (it never spends either). Resources may accrue from kills — only the
	// "no spend" invariant is asserted.
	beforeDemolish := snap.Resources
	snap = w.Step([]contract.Command{{Type: contract.CmdDemolish, Target: contract.Vec2{X: wallX, Y: wallY}}})
	if got := cellAt(snap, wallX, wallY); got.Kind != contract.KindEmpty || got.WallHP != 0 {
		t.Errorf("wall cell after demolish = %+v, want empty ground", got)
	}
	if snap.Resources < beforeDemolish {
		t.Errorf("demolish spent %d (Resources %d -> %d), demolish never spends",
			beforeDemolish-snap.Resources, beforeDemolish, snap.Resources)
	}
	beforeDemolish = snap.Resources
	snap = w.Step([]contract.Command{{Type: contract.CmdDemolish, Target: contract.Vec2{X: towerX, Y: towerY}}})
	if got := cellAt(snap, towerX, towerY); got.Kind != contract.KindEmpty || got.WallHP != 0 {
		t.Errorf("tower cell after demolish = %+v, want empty ground", got)
	}
	if snap.Resources < beforeDemolish {
		t.Errorf("demolish spent %d (Resources %d -> %d), demolish never spends",
			beforeDemolish-snap.Resources, beforeDemolish, snap.Resources)
	}

	// The sim keeps advancing after removal (no freeze, no crash).
	snap = w.Step(nil)
	if snap.Tick < 1 {
		t.Errorf("post-demolish tick = %d, want > 0", snap.Tick)
	}

	// Flow re-path: placement + demolish mark the flow field dirty and
	// change the deterministic trajectory — the twin world without the
	// lifecycle must diverge.
	only := digestFor(game.NewGame(42), func(int64) []contract.Command { return nil }, 500)
	withLifecycle := digestFor(game.NewGame(42), func(tick int64) []contract.Command {
		if tick == 362 {
			return []contract.Command{{Type: contract.CmdBuild, Target: contract.Vec2{X: 100, Y: 78}}}
		}
		if tick == 372 {
			return []contract.Command{{Type: contract.CmdDemolish, Target: contract.Vec2{X: 100, Y: 78}}}
		}
		return nil
	}, 500)
	if only == withLifecycle {
		t.Error("wall placement + removal did not change the run (flow field not re-pathed)")
	}
}

// A fresh world per restart (Story 10 scenario 1d): the game-over world
// freezes; a fresh same-seed world starts over with its own tick numbering,
// the alive-city floor score and zero history.
func TestRestartAfterGameOver(t *testing.T) {
	final, _ := runNoInput(game.NewGame(42), 4000)
	if !final.GameOver || final.CityHP != 0 {
		t.Fatalf("run did not reach game over (hp=%d over=%v)", final.CityHP, final.GameOver)
	}

	// The restart (fresh world, same seed, same defaults) starts over.
	fresh := game.NewGame(42)
	snap := fresh.Step(nil)
	if snap.Tick != 1 {
		t.Errorf("fresh world tick 1: Tick = %d, want 1", snap.Tick)
	}
	if snap.Wave != 0 || snap.AliveZombies != 0 || snap.Kills != 0 || snap.Resources != 0 {
		t.Errorf("fresh world tick 1: wave=%d alive=%d kills=%d resources=%d, want 0s",
			snap.Wave, snap.AliveZombies, snap.Kills, snap.Resources)
	}
	if snap.CityHP != game.CityMaxHP0 {
		t.Errorf("fresh world tick 1: CityHP = %d, want %d", snap.CityHP, game.CityMaxHP0)
	}
	if snap.Score != game.ScoreAliveBonus {
		t.Errorf("fresh world tick 1: Score = %d, want %d (alive-city floor)", snap.Score, game.ScoreAliveBonus)
	}
	if snap.GameOver {
		t.Errorf("fresh world tick 1: GameOver = true, want false")
	}

	// The score climbs again from the floor (endless loop).
	var snap150 contract.WorldSnapshot
	for tick := int64(2); tick <= 150; tick++ {
		snap150 = fresh.Step(nil)
	}
	if snap150.Score <= game.ScoreAliveBonus {
		t.Errorf("fresh world at tick 150: Score = %d, want > floor %d", snap150.Score, game.ScoreAliveBonus)
	}
}
