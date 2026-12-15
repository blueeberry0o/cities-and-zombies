package game

import (
	"testing"

	"citiesandzombies/contract"
)

// besiegerCells returns N distinct non-city cells adjacent (Chebyshev 1)
// to the city cluster: the left column, right column, top row, then the
// bottom row of the besieger ring. Each is adjacent to at least one city
// cell, each holds exactly one zombie, and the Story 3 lateral shuffle
// (which needs occ > 1 on the zombie's cell) never fires, so positions
// stay put and the damage rate is exact. The ring has cityH + cityH +
// cityW + cityW = 24 distinct cells, so N must be <= 24.
func besiegerCells(n int) []contract.Vec2 {
	x0 := Width/2 - cityW/2
	y0 := Height/2 - cityH/2
	out := make([]contract.Vec2, 0, n)
	for i := 0; i < n; i++ {
		switch i {
		case 0, 1, 2, 3, 4: // left column (cityH cells)
			out = append(out, contract.Vec2{X: int32(x0 - 1), Y: int32(y0 + i)})
		case 5, 6, 7, 8, 9: // right column
			out = append(out, contract.Vec2{X: int32(x0 + cityW), Y: int32(y0 + i - 5)})
		case 10, 11, 12, 13, 14, 15, 16: // top row (cityW cells)
			out = append(out, contract.Vec2{X: int32(x0 + i - 10), Y: int32(y0 - 1)})
		default: // bottom row
			out = append(out, contract.Vec2{X: int32(x0 + i - 17), Y: int32(y0 + cityH)})
		}
	}
	return out
}

// addZombiesAt injects zombies for tests (same helper the wave spawner
// uses; deterministic, no rng involvement).
func addZombiesAt(w *World, cells []contract.Vec2) {
	for _, c := range cells {
		w.addZombie(int(c.X), int(c.Y))
	}
}

// TestCitySiegeDamage is table-driven over the Story 4 damage rule: N
// zombies adjacent to the city deal exactly N * CityDamagePerZombieTick
// per tick (the exact rate), the pool clamps at 0, and GameOver latches
// exactly when the pool crosses 0.
func TestCitySiegeDamage(t *testing.T) {
	// ticksToFall: the first tick at which the pool crosses 0. CityHP is
	// drained by siege AFTER movement; zombies injected before tick 1
	// besiege from tick 1 onward (each deals its damage exactly once per
	// tick — no move into the city, no shuffle at occ == 1).
	ticksToFall := func(n int) int { return int((CityMaxHP0 + int64(n) - 1) / int64(n)) }

	tests := []struct {
		name         string
		numZombies   int
		wantDamage   int64 // damage per tick while besieging
		wantGameOver bool
	}{
		{name: "1 besieger deals exactly 1 per tick", numZombies: 1, wantDamage: 1, wantGameOver: true},
		{name: "3 besiegers deal exactly 3 per tick", numZombies: 3, wantDamage: 3, wantGameOver: true},
		{name: "7 besiegers deal exactly 7 per tick", numZombies: 7, wantDamage: 7, wantGameOver: true},
		{name: "24 besiegers (full ring) deal 24 per tick", numZombies: 24, wantDamage: 24, wantGameOver: true},
		{name: "no zombies: no damage, no game over", numZombies: 0, wantDamage: 0, wantGameOver: false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Story 5 changes the world under Story 4's exact-rate
			// assertions: player units auto-defend and KILL besiegers,
			// so the siege rate is no longer constant. These tests pin
			// Story 4 semantics, so they run in a unit-free world
			// (test hook, mirrors DisableWaves).
			w := newTestWorld(42)
			w.DisableUnits()
			w.DisableWaves()
			addZombiesAt(w, besiegerCells(tc.numZombies))

			// Exact rate over several ticks.
			for i := 1; i <= 3; i++ {
				snap := w.Step(nil)
				if tc.numZombies == 0 {
					if snap.CityHP != CityMaxHP0 {
						t.Fatalf("tick %d: CityHP = %d, want %d", i, snap.CityHP, CityMaxHP0)
					}
					continue
				}
				want := CityMaxHP0 - int64(i)*tc.wantDamage
				if want < 0 {
					want = 0 // clamp: published HP is never negative
				}
				if snap.CityHP != want {
					t.Fatalf("tick %d: CityHP = %d, want %d (rate %d/tick)", i, snap.CityHP, want, tc.wantDamage)
				}
			}

			// Game over latches exactly when the pool crosses 0, then
			// freezes: no waves, no movement, Tick stops advancing.
			if tc.numZombies > 0 {
				fallTick := ticksToFall(tc.numZombies)
				for i := 3; i+1 < fallTick; i++ {
					if snap := w.Step(nil); snap.GameOver {
						t.Fatalf("tick %d: GameOver before the pool crossed 0 (CityHP=%d)", i+1, snap.CityHP)
					}
				}
				snap := w.Step(nil) // tick == fallTick
				if snap.Tick != int64(fallTick) {
					t.Fatalf("Tick = %d, want %d", snap.Tick, fallTick)
				}
				if !snap.GameOver {
					t.Fatalf("tick %d: GameOver = false, want true (CityHP=%d)", fallTick, snap.CityHP)
				}
				if snap.CityHP != 0 {
					t.Fatalf("CityHP = %d at game over, want 0 (clamped)", snap.CityHP)
				}
				// Frozen forever: identical CityHP/Kills/Wave/Tick/Cells.
				for i := 0; i < 5; i++ {
					next := w.Step(nil)
					if next.Tick != snap.Tick || next.CityHP != 0 || !next.GameOver ||
						next.Kills != 0 || next.Wave != snap.Wave || next.AliveZombies != snap.AliveZombies {
						t.Fatalf("post-game-over step changed state: %+v vs %+v", next, snap)
					}
				}
			}
		})
	}
}

// TestCityHPNeverNegative runs long games (waves spawning, zombies
// besieging) and asserts the invariant on EVERY published snapshot:
// 0 <= CityHP <= CityMaxHP, and GameOver implies CityHP == 0.
func TestCityHPNeverNegative(t *testing.T) {
	for _, seed := range []int64{1, 2, 3} {
		w := NewGame(seed)
		for i := 0; i < 3000; i++ {
			snap := w.Step(nil)
			if snap.CityHP < 0 || snap.CityHP > CityMaxHP0 {
				t.Fatalf("seed %d tick %d: CityHP = %d out of [0, %d]", seed, i, snap.CityHP, CityMaxHP0)
			}
			if snap.CityMaxHP != CityMaxHP0 {
				t.Fatalf("seed %d tick %d: CityMaxHP = %d, want %d", seed, i, snap.CityMaxHP, CityMaxHP0)
			}
			if snap.GameOver && snap.CityHP != 0 {
				t.Fatalf("seed %d tick %d: GameOver with CityHP = %d", seed, i, snap.CityHP)
			}
			if snap.CityHP == 0 && !snap.GameOver {
				t.Fatalf("seed %d tick %d: CityHP = 0 but GameOver = false", seed, i)
			}
		}
	}
}

// TestSiegeGameOverDeterminism: same seed -> identical CityHP/GameOver/
// Score/Kills trajectory, and zombies never enter city cells (siege
// semantics stay adjacent-only).
func TestSiegeGameOverDeterminism(t *testing.T) {
	compare := func(a, b contract.WorldSnapshot, i int) {
		t.Helper()
		if a.CityHP != b.CityHP || a.GameOver != b.GameOver || a.Score != b.Score ||
			a.Kills != b.Kills || a.Wave != b.Wave || a.AliveZombies != b.AliveZombies ||
			a.Tick != b.Tick {
			t.Fatalf("tick %d: HUD mismatch: a=%+v b=%+v", i, a, b)
		}
		if len(a.Entities) != len(b.Entities) {
			t.Fatalf("tick %d: Entities length %d vs %d", i, len(a.Entities), len(b.Entities))
		}
		for j := range a.Entities {
			if a.Entities[j] != b.Entities[j] {
				t.Fatalf("tick %d: Entities[%d] mismatch: %+v vs %+v", i, j, a.Entities[j], b.Entities[j])
			}
		}
	}

	for _, seed := range []int64{7, 99} {
		a, b := NewGame(seed), NewGame(seed)
		gameOverTick := int64(-1)
		for i := 1; i <= 3000; i++ {
			sa, sb := a.Step(nil), b.Step(nil)
			compare(sa, sb, i)
			// Siege semantics: no zombie entity ever sits on a city cell.
			for _, e := range sa.Entities {
				if e.Kind == contract.KindZombie && sa.Cells[e.Pos.Y*Width+e.Pos.X].IsCity {
					t.Fatalf("seed %d tick %d: zombie inside the city", seed, i)
				}
			}
			if sa.GameOver && gameOverTick < 0 {
				gameOverTick = sa.Tick
			}
			if sa.GameOver {
				break
			}
		}
		if gameOverTick < 0 {
			t.Logf("seed %d: city survived 3000 ticks (no game over in window)", seed)
		} else {
			t.Logf("seed %d: game over at tick %d", seed, gameOverTick)
		}
	}
}

// TestKillZombieHook exercises the Story 4 kill hook: it is the only
// place Kills increments, and Story 4 never calls it through Step, so
// Kills stays 0 in normal play.
func TestKillZombieHook(t *testing.T) {
	w := NewGame(5)
	addZombiesAt(w, besiegerCells(3))
	// Hook works when called: pos/occupancy/entity log all shed the zombie.
	if w.waves.aliveZombies != 3 {
		t.Fatalf("aliveZombies = %d before kill, want 3", w.waves.aliveZombies)
	}
	w.killZombie(0)
	if w.kills != 1 {
		t.Errorf("kills = %d after killZombie, want 1", w.kills)
	}
	if len(w.pos) != 2 || len(w.zombieIDs) != 2 || len(w.entLog) != cityW*cityH+InitialUnits+2 {
		t.Errorf("after kill: len(pos)=%d len(zombieIDs)=%d len(entLog)=%d, want 2/2/%d",
			len(w.pos), len(w.zombieIDs), len(w.entLog), cityW*cityH+InitialUnits+2)
	}
	if w.occ[int(besiegerCells(1)[0].Y)*Width+int(besiegerCells(1)[0].X)] != 0 {
		t.Error("occupancy not cleared for the killed zombie's cell")
	}
	// And in normal play (no killZombie calls) Kills stays 0 — with
	// units disabled, so Story 4 semantics are pinned (Story 5's
	// auto-defend makes Zombies killable by design).
	w2 := newTestWorld(5)
	w2.DisableUnits()
	for i := 0; i < 250; i++ {
		if snap := w2.Step(nil); snap.Kills != 0 {
			t.Fatalf("tick %d: Kills = %d, want 0 (zombies never die in Story 4)", i, snap.Kills)
		}
	}
}
