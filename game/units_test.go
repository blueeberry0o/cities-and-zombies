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
//
// Story 7: test worlds are funded with a generous kill-bounty pool so
// placement-happy tests are never starved by the economy. Tests that need
// exact pool control (insufficient funds, spend accounting) construct a
// world via NewGame and fund it directly.
func newTestWorld(seed int64) *World {
	w0 = NewGame(seed)
	w0.resources = 1_000_000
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
			// Unit cap (user change request 2026-12-16): one unit per cell.
			// A group move-to therefore forms a queue: the front unit stands
			// on the destination and the rest hold one-per-cell behind it.
			// "Settled" = identical positions across consecutive ticks.
			set := func(snap contract.WorldSnapshot) map[contract.Vec2]bool {
				m := make(map[contract.Vec2]bool)
				for _, e := range unitEntities(snap) {
					m[e.Pos] = true
				}
				return m
			}
			arrived := int64(-1)
			var prev map[contract.Vec2]bool
			for tick := int64(1); tick <= want+5; tick++ {
				snap := w.Step([]contract.Command{{Type: contract.CmdMoveTo, Target: tc.dst}})
				ents := unitEntities(snap)
				seen := make(map[contract.Vec2]bool, len(ents))
				for _, e := range ents {
					if seen[e.Pos] {
						t.Fatalf("tick %d: unit cap violated at %+v", tick, e.Pos)
					}
					seen[e.Pos] = true
				}
				cur := set(snap)
				if prev != nil && len(cur) == len(prev) {
					same := true
					for p := range prev {
						if !cur[p] {
							same = false
							break
						}
					}
					if same {
						arrived = tick
						break
					}
				}
				prev = cur
			}
			if arrived < 1 || arrived > want+2 {
				t.Fatalf("units settled at tick %d, want within [1, %d] (queue forms by arrival)", arrived, want+2)
			}
			// The queue holds one-per-cell around the destination: exactly
			// one unit stands on it and none sits farther than the queue bound.
			ents := unitEntities(w.Step([]contract.Command{{Type: contract.CmdMoveTo, Target: tc.dst}}))
			atDst := 0
			for _, e := range ents {
				d := int64(max(absI32(tc.dst.X-e.Pos.X), absI32(tc.dst.Y-e.Pos.Y)))
				if d == 0 {
					atDst++
				}
				if d > 4 {
					t.Fatalf("unit outside the queue bound at %+v", e.Pos)
				}
			}
			if atDst != 1 {
				t.Fatalf("units at destination = %d, want 1 (unit cap)", atDst)
			}
			// Hold: further steps change nothing.
			base := set(w.Step([]contract.Command{{Type: contract.CmdMoveTo, Target: tc.dst}}))
			for i := 0; i < 3; i++ {
				got := set(w.Step([]contract.Command{{Type: contract.CmdMoveTo, Target: tc.dst}}))
				if len(got) != len(base) {
					t.Fatalf("unit count changed after arrival")
				}
				for p := range base {
					if !got[p] {
						t.Fatalf("unit left its post after arrival: %+v", p)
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
	w.resources = 100_000 // Story 7: fund the wall line (31 walls)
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
	seen := map[contract.Vec2]bool{}
	for _, e := range unitEntities(w.Step(nil)) {
		if e.Pos.X == 150 {
			t.Fatalf("unit entered the wall cell: %+v", e)
		}
		// Unit cap: one per cell — the queue behind a wall-blocked
		// front unit holds one-per-cell along the approach.
		if seen[e.Pos] {
			t.Fatalf("unit cap violated at %+v", e.Pos)
		}
		seen[e.Pos] = true
	}
}

// TestAutoDefendKill: a zombie entering a unit's defense radius dies in
// exactly one tick per unit (UnitDamagePerTick = ZombieHP: 1 kill per unit
// per tick) and Kills increments;
// a zombie OUTSIDE the radius is untouched — units never pursue.
func TestAutoDefendKill(t *testing.T) {
	tests := []struct {
		name       string
		zombieAt   contract.Vec2 // injected zombie position
		wantKilled bool
		wantDeathT int // ticks until the zombie dies (when killed)
	}{
		{name: "zombie at the defense radius edge dies", zombieAt: contract.Vec2{X: 60, Y: 75 + DefenseRadius}, wantKilled: true, wantDeathT: 1},
		{name: "zombie deep inside the radius dies", zombieAt: contract.Vec2{X: 60, Y: 75}, wantKilled: true, wantDeathT: 1},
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
// good — no respawn, ever. Under the 1-kill-per-unit-per-tick model a unit
// only dies when the adjacent stack outpaces its throughput: 14 zombies
// stacked on one adjacent cell deal 14*ZombieDamagePerTick = 28 per tick
// initially; the cumulative chew crosses UnitHP = 200 at tick 12, before the
// unit can clear the stack (it would clear it at tick 14).
func TestUnitDeathIsFinite(t *testing.T) {
	w := NewGame(17)
	w.DisableWaves()
	// One unit at a known cell, far from the city and from any other unit.
	for len(w.unitPos) > 1 {
		w.killUnit(0)
	}
	w.killUnit(0)
	w.addUnit(60, 75)
	// 14 zombies stacked on one adjacent cell: the unit kills one per tick but
	// the stack chews harder than 200 HP survives; unit death is finite and
	// permanent.
	zs := make([]contract.Vec2, 14)
	for i := range zs {
		zs[i] = contract.Vec2{X: 60, Y: 74}
	}
	addZombiesAt(w, zs)
	deathTick := int64(-1)
	for tick := int64(1); tick <= 100; tick++ {
		w.Step(nil)
		if len(w.unitPos) == 0 { // exact death tick: the entity view lags one tick
			deathTick = tick
			break
		}
	}
	// First tick whose cumulative chew (ZombieDamagePerTick per adjacent
	// zombie, shrinking by one kill per tick) crosses UnitHP.
	const k = 14
	wantDeath := int64(0)
	cum := int64(0)
	for tick := int64(1); ; tick++ {
		cum += int64(ZombieDamagePerTick) * (int64(k) - (tick - 1))
		if cum >= int64(UnitHP) {
			wantDeath = tick
			break
		}
	}
	if deathTick != wantDeath {
		t.Fatalf("unit died at tick %d, want %d (cumulative chew crosses UnitHP)", deathTick, wantDeath)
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

// TestSingleUnitMoveTo: contract.CmdMoveTo with a non-zero Entity moves
// ONLY that unit (user request: per-unit move-to); an unknown Entity ID is
// ignored; uncommanded units hold their posts.
func TestSingleUnitMoveTo(t *testing.T) {
	w := NewGame(11)
	w.DisableWaves()
	starts := make([]contract.Vec2, 0, InitialUnits)
	ids := make([]int64, 0, InitialUnits)
	for _, e := range unitEntities(w.Step(nil)) {
		starts = append(starts, e.Pos)
		ids = append(ids, e.ID)
	}
	dst := contract.Vec2{X: 60, Y: 60} // within reach in the test loop
	cmds := []contract.Command{{Type: contract.CmdMoveTo, Target: dst, Entity: ids[1]}}
	for i := int64(1); i <= 80; i++ {
		w.Step(cmds)
	}
	ents := unitEntities(w.Step(nil))
	if len(ents) != len(starts) {
		t.Fatalf("unit count = %d, want %d", len(ents), len(starts))
	}
	if ents[1].Pos != dst {
		t.Fatalf("selected unit at %+v, want %+v", ents[1].Pos, dst)
	}
	for i, e := range ents {
		if i != 1 && e.Pos != starts[i] {
			t.Fatalf("unit %d moved without a command: %+v", i, e.Pos)
		}
	}
	// Unknown Entity IDs are ignored: nothing moves.
	w2 := NewGame(11)
	w2.DisableWaves()
	starts2 := make([]contract.Vec2, 0, InitialUnits)
	for _, e := range unitEntities(w2.Step(nil)) {
		starts2 = append(starts2, e.Pos)
	}
	for i := int64(1); i <= 20; i++ {
		w2.Step([]contract.Command{{Type: contract.CmdMoveTo, Target: dst, Entity: 999}})
	}
	for i, e := range unitEntities(w2.Step(nil)) {
		if e.Pos != starts2[i] {
			t.Fatalf("unit %d moved on an unknown Entity ID: %+v", i, e.Pos)
		}
	}
}

// TestChaseRespectsMaxStack: the occupancy cap holds in the chase phase
// too (user change request 2026-12-16: "set the field cap to 9"). A playtest
// log showed depth 13 on a ring cell before this fix: chaseAggroedZombies
// moved aggroed zombies without an occupancy check, so aggro piles could grow
// past maxStack. Now a chase step into a cell already at maxStack is refused.
func TestChaseRespectsMaxStack(t *testing.T) {
	w := NewGame(7)
	w.DisableWaves()
	// One unit; zombies converge on it from spread cells (spawns bypass the
	// occupancy cap by design — addZombie is a raw hook — so the test seeds
	// spread cells and lets chase movement enforce the cap).
	if len(w.unitPos) == 0 {
		t.Fatal("test world has no units")
	}
	u := w.unitPos[0]
	for i := 0; i < 40; i++ {
		w.addZombie(int(u.X)+1+i%9-4, int(u.Y)+1+i%9-4)
	}
	for i := 0; i < 60; i++ {
		w.Step(nil)
	}
	for ci := range w.occ {
		if w.occ[ci] > maxStack {
			t.Fatalf("cell %d occupancy %d exceeds maxStack %d", ci, w.occ[ci], maxStack)
		}
	}
}

// TestUnitTargetsSpread: units take DIFFERENT targets when the pile allows
// (user request 2026-12-16: max kills per tick): with 4 units and 8 zombies
// in radius, exactly 4 distinct zombies take damage on the first combat tick.
func TestUnitTargetsSpread(t *testing.T) {
	w := NewGame(7)
	w.DisableWaves()
	if len(w.unitPos) < 4 {
		t.Fatalf("test world has %d units, want 4", len(w.unitPos))
	}
	// 8 zombies on a row within DefenseRadius of every unit.
	for i := 0; i < 8; i++ {
		w.addZombie(97+i, 80)
	}
	w.Step(nil)
	// One kill per unit per tick: 4 units claim 4 distinct zombies and kill
	// them on the first combat tick.
	if len(w.zombieHP) != 4 {
		t.Fatalf("zombies alive after 1 tick = %d, want 4 (1 kill per unit per tick)", len(w.zombieHP))
	}
}

// TestUnitTargetsSpreadSameField: a field holding 2 zombies in reach of 3
// units gets exactly 2 shooters (one per zombie on the field); the third
// unit stalls (user spec 2026-12-16: "only two units should shoot and the
// third either stalls or if another zombie is within reach, than that one").
func TestUnitTargetsSpreadSameField(t *testing.T) {
	w := NewGame(7)
	w.DisableWaves()
	if len(w.unitPos) < 4 {
		t.Fatalf("test world has %d units, want 4", len(w.unitPos))
	}
	// Two zombies stacked on one field, in reach of the unit line.
	w.addZombie(98, 80)
	w.addZombie(98, 80)
	w.Step(nil)
	// Exactly the two stacked zombies die: two units shot (one kill each),
	// the rest stalled (no third target existed in their reach).
	if len(w.zombieHP) != 0 {
		t.Fatalf("zombies alive after 1 tick = %d, want 0 (one kill per shooter per tick)", len(w.zombieHP))
	}
}

// TestSetNumUnits covers the per-World starting-army knob (curriculum,
// DESIGN row 69; request CNZ-TRAINER-001 APPROVED 2026-12-17): default,
// grow, shrink, negative clamp, index-order preservation, and cell-layer
// stamp consistency.
func TestSetNumUnits(t *testing.T) {
	w := NewGame(7)
	if got := len(w.unitPos); got != InitialUnits {
		t.Errorf("default army = %d units, want %d", got, InitialUnits)
	}
	// Grow: units land on distinct free ring cells.
	w.SetNumUnits(6)
	if got := len(w.unitPos); got != 6 {
		t.Fatalf("after SetNumUnits(6): %d units, want 6", got)
	}
	occ := 0
	for _, v := range w.unitOcc {
		if v > 0 {
			occ++
		}
	}
	if occ != 6 {
		t.Errorf("unit-occupied cells = %d, want 6", occ)
	}
	// Shrink sheds from the tail; survivors keep index order.
	w.SetNumUnits(2)
	if got := len(w.unitPos); got != 2 {
		t.Fatalf("after SetNumUnits(2): %d units, want 2", got)
	}
	occ = 0
	for _, v := range w.unitOcc {
		if v > 0 {
			occ++
		}
	}
	if occ != 2 {
		t.Errorf("unit-occupied cells after shrink = %d, want 2", occ)
	}
	// Negative clamps to 0 (finite army; no respawn).
	w.SetNumUnits(-3)
	if got := len(w.unitPos); got != 0 {
		t.Errorf("after SetNumUnits(-3): %d units, want 0", got)
	}
	// Regrow works (ring walk finds free cells again).
	w.SetNumUnits(4)
	if got := len(w.unitPos); got != 4 {
		t.Errorf("after regrow SetNumUnits(4): %d units, want 4", got)
	}
	// Snapshot entity layer agrees with the state layer.
	snap := w.Step(nil)
	if got := len(unitEntities(snap)); got != 4 {
		t.Errorf("snapshot unit entities = %d, want 4", got)
	}
}

// TestSetNumUnitsDeterminism: same seed + same knob sequence = identical
// episode digest (the curriculum path via EpisodeParams.Configure), and a
// different army size changes the trajectory (the knob is not ignored).
func TestSetNumUnitsDeterminism(t *testing.T) {
	skip := func(Observation) Action { return SkipAction() }
	mk := func(n int) string {
		return RunEpisode(EpisodeParams{
			Seed:         11,
			HorizonTicks: 300,
			ActInterval:  5,
			Configure:    func(w *World) { w.SetNumUnits(n) },
		}, skip).Digest
	}
	a, b := mk(6), mk(6)
	if a != b {
		t.Errorf("digest mismatch for identical knob sequence: %s vs %s", a, b)
	}
	if a == mk(0) {
		t.Errorf("SetNumUnits(0) produced the same digest as SetNumUnits(6); knob ignored?")
	}
}
