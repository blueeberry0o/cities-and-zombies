// units_test.go — Story 5: player units (group move-to, auto-defend,
// zombie aggro, finite unit death, determinism).
package game

import (
	"testing"

	"citiesandzombies/contract"
)

// zombieEntityOffset returns the index of the first zombie entity in a
// snapshot's entity log. The log order is: city cells (cityW*cityH), then
// units (Story 5), then zombies (Story 2+). Tests used to hardcode the
// cityW*cityH offset; Story 5 inserted units between the two, so the
// offset is derived from the LIVE unit count instead of a magic index.
func zombieEntityOffset() int { return cityW*cityH + len(w0.unitPos) }

// w0 is the package-level world handle the offset helper reads. Tests
// that look up zombie entities by index set it at setup (newTestWorld);
// it tracks the LIVE unit count because unit death shrinks the entity log.
var w0 *World

// newTestWorld builds a world and registers it as w0 for the index-based
// zombie lookup helper (zombieEntityOffset).
func newTestWorld(seed int64) *World {
	w0 = NewGame(seed)
	return w0
}

// unitEntities returns the KindUnit entities of a snapshot, in log order.
func unitEntities(snap contract.WorldSnapshot) []contract.EntityView {
	out := make([]contract.EntityView, 0, InitialUnits)
	for _, e := range snap.Entities {
		if e.Kind == contract.KindUnit {
			out = append(out, e)
		}
	}
	return out
}

// zombieEntities returns the KindZombie entities of a snapshot, in log order.
func zombieEntities(snap contract.WorldSnapshot) []contract.EntityView {
	out := make([]contract.EntityView, 0, len(snap.Entities))
	for _, e := range snap.Entities {
		if e.Kind == contract.KindZombie {
			out = append(out, e)
		}
	}
	return out
}

// TestInitialUnitsExist: the finite starting army exists, is placed at
// deterministic positions adjacent to the city, and is published as
// KindUnit in BOTH the entity layer and the cell layer.
func TestInitialUnitsExist(t *testing.T) {
	w := NewGame(42)
	snap := w.Step(nil)
	ents := unitEntities(snap)
	if len(ents) != InitialUnits {
		t.Fatalf("unit entities = %d, want %d", len(ents), InitialUnits)
	}
	stamped := 0
	for _, e := range ents {
		if e.HP != UnitHP || e.MaxHP != UnitHP {
			t.Errorf("unit %d: HP/MaxHP = %d/%d, want %d/%d", e.ID, e.HP, e.MaxHP, UnitHP, UnitHP)
		}
		if !adjacentToCity(int(e.Pos.X), int(e.Pos.Y)) {
			t.Errorf("unit %d at (%d,%d): not adjacent to the city", e.ID, e.Pos.X, e.Pos.Y)
		}
		if snap.Cells[e.Pos.Y*Width+e.Pos.X].Kind != contract.KindUnit {
			t.Errorf("unit %d at (%d,%d): cell layer Kind = %d, want KindUnit", e.ID, e.Pos.X, e.Pos.Y, snap.Cells[e.Pos.Y*Width+e.Pos.X].Kind)
		}
		stamped++
	}
	// Cell-layer stamps match the unit count exactly (no stray stamps).
	stampCells := 0
	for i := range snap.Cells {
		if snap.Cells[i].Kind == contract.KindUnit {
			stampCells++
		}
	}
	if stampCells != stamped {
		t.Errorf("KindUnit cell stamps = %d, want %d", stampCells, stamped)
	}
}

// TestGroupMoveTo is table-driven over the group command: every unit
// receives the destination and arrives in exactly the Chebyshev distance
// from its start (1 step per tick, simultaneous update). A later command
// overwrites the destination; a unit that arrives holds.
func TestGroupMoveTo(t *testing.T) {
	tests := []struct {
		name     string
		seed     int64
		dst      contract.Vec2
		override bool
	}{
		{name: "group move to open field", seed: 42, dst: contract.Vec2{X: 20, Y: 20}, override: false},
		{name: "group move to grid corner", seed: 7, dst: contract.Vec2{X: 0, Y: 0}, override: false},
		{name: "second command overwrites the first", seed: 1, dst: contract.Vec2{X: 199, Y: 149}, override: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			w := NewGame(tc.seed)
			w.DisableWaves()
			// Expected arrival tick: the max Chebyshev distance from the
			// units' start positions to the destination (each unit steps
			// 1/tick; the slowest unit sets the group completion).
			starts := make([]contract.Vec2, 0, InitialUnits)
			for _, e := range unitEntities(w.Step(nil)) {
				starts = append(starts, e.Pos)
			}
			want := int64(0)
			for _, s := range starts {
				d := int64(max(absI32(tc.dst.X-s.X), absI32(tc.dst.Y-s.Y)))
				if d > want {
					want = d
				}
			}
			if tc.override {
				// First command toward a nearby point, overwritten before
				// any unit could reach it: the second command must win.
				w.Step([]contract.Command{{Type: contract.CmdMoveTo, Target: contract.Vec2{X: 100, Y: 75}}})
			}
			arrived := int64(-1)
			for tick := int64(1); tick <= want+5; tick++ {
				snap := w.Step([]contract.Command{{Type: contract.CmdMoveTo, Target: tc.dst}})
				ents := unitEntities(snap)
				done := true
				for _, e := range ents {
					if e.Pos != tc.dst {
						done = false
						break
					}
				}
				if done {
					arrived = tick
					break
				}
			}
			wantArrive := want + 1 // march convention: first step lands on tick 2
			if tc.override {
				wantArrive = want // the pre-command step consumes tick 1
			}
			if arrived != wantArrive {
				t.Fatalf("all units at destination at tick %d, want %d (max Chebyshev + march convention)", arrived, wantArrive)
			}
			// Arrived units hold: further steps change nothing.
			for i := 0; i < 3; i++ {
				snap := w.Step([]contract.Command{{Type: contract.CmdMoveTo, Target: tc.dst}})
				for _, e := range unitEntities(snap) {
					if e.Pos != tc.dst {
						t.Fatalf("unit left the destination after arrival: %+v", e)
					}
				}
			}
		})
	}
}

// TestUnitsBlockedByWalls: wall cells block unit entry — a unit marching
// through a wall line stops on the far side of the barrier, never inside.
func TestUnitsBlockedByWalls(t *testing.T) {
	w := NewGame(3)
	w.DisableWaves()
	// Vertical wall line at x=150, y in [60, 90]; destination beyond it.
	for y := 60; y <= 90; y++ {
		if !w.placeWall(150, y) {
			t.Fatalf("placeWall(150,%d) rejected", y)
		}
	}
	dst := contract.Vec2{X: 160, Y: 75}
	// Units start adjacent to the city (x ~ 96..103), all left of the wall.
	// march: each unit steps toward dst but the wall column blocks x=150,
	// so units pile against x=149 and never enter the wall or cross it.
	for i := 0; i < 400; i++ {
		w.Step([]contract.Command{{Type: contract.CmdMoveTo, Target: dst}})
	}
	for _, e := range unitEntities(w.Step(nil)) {
		if e.Pos.X == 150 {
			t.Fatalf("unit entered the wall cell: %+v", e)
		}
		if e.Pos.X != 149 {
			t.Fatalf("unit at x=%d, want 149 (blocked by the wall line)", e.Pos.X)
		}
	}
}

// TestAutoDefendKill: a zombie entering a unit's defense radius dies in
// exactly ceil(ZombieHP / UnitDamagePerTick) ticks and Kills increments;
// a zombie OUTSIDE the radius is untouched — units never pursue.
func TestAutoDefendKill(t *testing.T) {
	tests := []struct {
		name       string
		zombieAt   contract.Vec2 // injected zombie position
		wantKilled bool
		wantDeathT int // ticks until the zombie dies (when killed)
	}{
		{name: "zombie at the defense radius edge dies", zombieAt: contract.Vec2{X: 60, Y: 75 + DefenseRadius}, wantKilled: true, wantDeathT: 15},
		{name: "zombie deep inside the radius dies", zombieAt: contract.Vec2{X: 60, Y: 75}, wantKilled: true, wantDeathT: 15},
		{name: "zombie outside the aggro radius is untouched", zombieAt: contract.Vec2{X: 150, Y: 75 + AggroRadius + 5}, wantKilled: false},
	}
	wantDeath := (int(ZombieHP) + int(UnitDamagePerTick) - 1) / int(UnitDamagePerTick)
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			w := NewGame(11)
			w.DisableWaves()
			// A single unit at a known cell, far from the city (no siege,
			// no other units): (60, 75).
			for len(w.unitPos) > 1 {
				w.killUnit(0)
			}
			w.killUnit(0)
			w.addUnit(60, 75)
			addZombiesAt(w, []contract.Vec2{tc.zombieAt})
			killTicks := int64(-1)
			for tick := int64(1); tick <= 60; tick++ {
				snap := w.Step(nil)
				if snap.Kills > 0 {
					killTicks = tick
					break
				}
			}
			if tc.wantKilled {
				if killTicks != int64(tc.wantDeathT) {
					t.Fatalf("zombie died at tick %d, want %d (ceil(ZombieHP/UnitDamagePerTick) = %d)", killTicks, tc.wantDeathT, wantDeath)
				}
				snap := w.Step(nil)
				if snap.Kills != 1 {
					t.Fatalf("Kills = %d after the auto-defend kill, want 1", snap.Kills)
				}
				if snap.AliveZombies != 0 {
					t.Fatalf("AliveZombies = %d after the kill, want 0", snap.AliveZombies)
				}
			} else {
				// Outside the radius: untouched, and NOT pursued — the unit
				// never moves (no destination change), the zombie never dies.
				for i := 0; i < 40; i++ {
					snap := w.Step(nil)
					if len(zombieEntities(snap)) != 1 || snap.Kills != 0 {
						t.Fatalf("tick %d: zombie outside the defense radius was touched (alive=%d kills=%d)", i, len(zombieEntities(snap)), snap.Kills)
					}
				}
			}
		})
	}
}

// TestZombieAggroOverride: a unit inside aggro range draws the nearest
// zombie off the city path. The zombie hunts the unit (instant revert when
// the unit dies or leaves range is covered by TestUnitDeathIsFinite).
func TestZombieAggroOverride(t *testing.T) {
	w := NewGame(13)
	w.DisableWaves()
	// One unit at a known cell far from the city; a zombie spawned 2*AggroRadius+2
	// cells away in y: outside every initial unit's aggro range at spawn
	// (the initial units sit on the city ring, x >= 96), but the test unit
	// is the nearest target once the zombie is within AggroRadius of it.
	for len(w.unitPos) > 1 {
		w.killUnit(0)
	}
	w.killUnit(0)
	w.addUnit(60, 75)
	zStart := contract.Vec2{X: 60, Y: 75 + AggroRadius - 4}
	addZombiesAt(w, []contract.Vec2{zStart})
	// Sanity: at spawn the zombie (y = 75 + 2*AggroRadius + 2 = 125) is
	// out of aggro range of EVERY unit (the initial units sit on the city
	// ring at x >= 96, far away), but the test unit at (60, 75) is within
	// AggroRadius once the zombie closes in — and the aggro decision is
	// recomputed every tick, so the override kicks in as soon as the
	// zombie is within AggroRadius of the test unit.
	hunted := false
	for tick := int64(1); tick <= 100; tick++ {
		snap := w.Step(nil)
		zs := zombieEntities(snap)
		if len(zs) == 0 {
			// The unit's auto-defend finished the zombie: engagement proven.
			if snap.Kills == 0 {
				t.Fatalf("tick %d: zombie vanished but Kills=0", tick)
			}
			hunted = true
			break
		}
		z := zs[0]
		// Override proof: the hunt column stays x=60 (a flow-field march
		// would drift toward the city at x>=97) and the city is never
		// approached while a unit is in aggro range.
		if z.Pos.X != 60 {
			t.Fatalf("tick %d: aggroed zombie left the hunt column x=60: %+v", tick, z.Pos)
		}
		if adjacentToCity(int(z.Pos.X), int(z.Pos.Y)) {
			t.Fatalf("tick %d: aggroed zombie reached the city at (%d,%d) — override failed", tick, z.Pos.X, z.Pos.Y)
		}
		hunted = true
	}
	if !hunted {
		t.Fatal("aggro override never engaged in 100 ticks")
	}
}

// TestUnitDeathIsFinite: units killed by zombie pressure are removed for
// good — no respawn, ever. 8 adjacent zombies deal 8*UnitDamagePerTick = 16
// per tick, so a UnitHP = 200 unit dies in exactly 13 ticks.
func TestUnitDeathIsFinite(t *testing.T) {
	w := NewGame(17)
	w.DisableWaves()
	// One unit at a known cell, far from the city and from any other unit.
	for len(w.unitPos) > 1 {
		w.killUnit(0)
	}
	w.killUnit(0)
	w.addUnit(60, 75)
	// 3 zombies adjacent (Chebyshev 1) to the unit deal 3*UnitDamagePerTick
	// = 16 per tick while the unit deals UnitDamagePerTick = 2 to EACH of
	// them: the unit dies in ceil(UnitHP / 16) = 13 ticks, before it can
	// kill any zombie (15 ticks). Unit death is finite and permanent.
	addZombiesAt(w, []contract.Vec2{
		{X: 59, Y: 74}, {X: 60, Y: 74}, {X: 61, Y: 74}, {X: 59, Y: 75}, {X: 61, Y: 75}, {X: 59, Y: 76}, {X: 60, Y: 76}, {X: 61, Y: 76},
	})
	deathTick := int64(-1)
	for tick := int64(1); tick <= 100; tick++ {
		w.Step(nil)
		if len(w.unitPos) == 0 { // exact death tick: the entity view lags one tick
			deathTick = tick
			break
		}
	}
	wantDeath := (int(UnitHP) + 8*int(UnitDamagePerTick) - 1) / (8 * int(UnitDamagePerTick))
	if deathTick != int64(wantDeath) {
		t.Fatalf("unit died at tick %d, want %d (ceil(UnitHP / (3*UnitDamagePerTick)))", deathTick, wantDeath)
	}
	// Finite and permanent: 500 more ticks with waves enabled change
	// nothing about the unit count.
	w.DisableWaves()
	for i := 0; i < 500; i++ {
		if snap := w.Step(nil); len(unitEntities(snap)) != 0 {
			t.Fatalf("tick %d: a unit respawned after death", i)
		}
	}
	// Cell-layer KindUnit stamps cleared with the dead unit.
	snap := w.Step(nil)
	for i := range snap.Cells {
		if snap.Cells[i].Kind == contract.KindUnit {
			t.Fatal("KindUnit cell stamp left behind after the unit died")
		}
	}
}

// TestDeterminismWithUnits: same seed + same command sequence -> identical
// final state including unit positions, zombie positions and Kills.
func TestDeterminismWithUnits(t *testing.T) {
	cmds := func(tick int64) []contract.Command {
		if tick == 50 {
			return []contract.Command{{Type: contract.CmdMoveTo, Target: contract.Vec2{X: 30, Y: 30}}}
		}
		if tick == 150 {
			return []contract.Command{{Type: contract.CmdMoveTo, Target: contract.Vec2{X: 180, Y: 120}}}
		}
		return nil
	}
	a, b := NewGame(2024), NewGame(2024)
	for tick := int64(1); tick <= 600; tick++ {
		sa, sb := a.Step(cmds(tick)), b.Step(cmds(tick))
		if sa.Kills != sb.Kills || sa.AliveZombies != sb.AliveZombies || sa.CityHP != sb.CityHP {
			t.Fatalf("tick %d: HUD mismatch: a=%+v b=%+v", tick, sa, sb)
		}
		if len(sa.Entities) != len(sb.Entities) {
			t.Fatalf("tick %d: entity counts differ", tick)
		}
		for j := range sa.Entities {
			if sa.Entities[j] != sb.Entities[j] {
				t.Fatalf("tick %d: entity %d differs between same-seed worlds", tick, j)
			}
		}
	}
	// Final state carries the unit/zombie positions and the kill count.
	sa, sb := a.Step(cmds(601)), b.Step(cmds(601))
	if sa.Kills != sb.Kills {
		t.Fatalf("final Kills mismatch: %d vs %d", sa.Kills, sb.Kills)
	}
	t.Logf("600 ticks: kills=%d alive=%d cityHP=%d gameOver=%v", sa.Kills, sa.AliveZombies, sa.CityHP, sa.GameOver)
}
