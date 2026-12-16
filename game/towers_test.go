// towers_test.go — Story 6: tower structures (placement validation,
// movement blocking, chewing, auto-attack, CmdBuildTower wiring).
package game

import (
	"testing"

	"citiesandzombies/contract"
)

// towerCellKindAt reads the cell-layer Kind at (x, y) from a snapshot.
func towerCellKindAt(snap contract.WorldSnapshot, x, y int) contract.Kind {
	return snap.Cells[y*Width+x].Kind
}

// TestTowerPlacementValidation covers placeTower's rejection rules and the
// happy path: only empty ground in bounds accepts a tower; walls, towers,
// zombies and the city all count as occupied.
func TestTowerPlacementValidation(t *testing.T) {
	tests := []struct {
		name string
		x, y int
		want bool
	}{
		{name: "empty ground accepts", x: 20, y: 20, want: true},
		{name: "negative x rejects", x: -1, y: 20, want: false},
		{name: "negative y rejects", x: 20, y: -1, want: false},
		{name: "x past width rejects", x: Width, y: 20, want: false},
		{name: "y past height rejects", x: 20, y: Height, want: false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			w := newTestWorld(1)
			if got := w.placeTower(tc.x, tc.y); got != tc.want {
				t.Fatalf("placeTower(%d,%d) = %v, want %v", tc.x, tc.y, got, tc.want)
			}
			// Rejected placements must leave the cell untouched; accepted
			// ones must stamp KindTower with structure HP.
			if tc.x < 0 || tc.x >= Width || tc.y < 0 || tc.y >= Height {
				return
			}
			c := w.cells[tc.y*Width+tc.x]
			if tc.want {
				if c.Kind != contract.KindTower || c.WallHP != TowerHP {
					t.Errorf("cell = %+v, want KindTower with WallHP=%d", c, TowerHP)
				}
			} else if c.Kind != contract.KindEmpty {
				t.Errorf("rejected placement mutated cell: %+v", c)
			}
		})
	}

	// Occupied cells reject: wall, tower, zombie and city cell.
	w := newTestWorld(1)
	if !w.placeWall(30, 30) {
		t.Fatal("setup: placeWall rejected")
	}
	if !w.placeTower(40, 40) {
		t.Fatal("setup: placeTower rejected")
	}
	w.addZombie(50, 50)
	// The KindZombie stamp lands on the cell during movement, not at
	// spawn; step once so the cell layer reflects the zombie. The zombie
	// marches during that step, so its stamp sits on its NEW cell — read
	// the live position rather than the spawn cell (which is empty again).
	w.Step(nil)
	zpos := w.pos[0]
	occ := []struct {
		name string
		x, y int
	}{
		{name: "wall cell", x: 30, y: 30},
		{name: "tower cell", x: 40, y: 40},
		{name: "zombie cell", x: int(zpos.X), y: int(zpos.Y)},
		{name: "city cell", x: Width / 2, y: Height / 2}, // inside the centered cluster
	}
	for _, tc := range occ {
		if w.cells[tc.y*Width+tc.x].Kind == contract.KindEmpty {
			t.Fatalf("%s setup failed: cell (%d,%d) is still empty ground", tc.name, tc.x, tc.y)
		}
		if w.placeTower(tc.x, tc.y) {
			t.Errorf("placeTower on %s (%d,%d) accepted, want reject", tc.name, tc.x, tc.y)
		}
	}
}

// TestCmdBuildTowerCommandPath: contract.CmdBuildTower places a tower cell
// with structure HP through the Step command switch; an occupied cell and
// out-of-bounds targets are silently rejected (commands carry no reject
// channel, same shape as CmdBuild).
func TestCmdBuildTowerCommandPath(t *testing.T) {
	w := newTestWorld(2)
	cmds := []contract.Command{
		{Type: contract.CmdBuildTower, Target: contract.Vec2{X: 20, Y: 25}},
		{Type: contract.CmdBuildTower, Target: contract.Vec2{X: 20, Y: 25}}, // occupied: rejected
		{Type: contract.CmdBuildTower, Target: contract.Vec2{X: -1, Y: 25}}, // out of bounds: rejected
	}
	snap := w.Step(cmds)
	if c := snap.Cells[25*Width+20]; c.Kind != contract.KindTower || c.WallHP != TowerHP {
		t.Fatalf("cell after CmdBuildTower = %+v, want KindTower with WallHP=%d", c, TowerHP)
	}
	if c := snap.Cells[25*Width+21]; c.Kind != contract.KindEmpty {
		t.Fatalf("cell beside tower = %+v, want empty ground", c)
	}
}

// TestTowerBlocksMovementAndIsChewed verifies a tower behaves exactly like
// a wall for zombie movement (task Story 6 items 3-4):
//  1. chew: enclosed zombies whose best improving step is a tower remove
//     1 HP per tick each; once enough of them pile on, a tower hits 0 HP,
//     becomes empty ground, the flow field marks dirty, and the survivors
//     re-path through the gap. NOTE: a LONE zombie can never chew through a
//     tower — the tower's auto-attack (6 dmg/tick) kills it (30 HP) in 5
//     ticks, long before it removes TowerHP=40 at 1 HP/tick. Only a horde
//     chews fast enough to breach the box, so this subtest uses one.
//  2. block: a tower far from the march line (out of TowerRadius) is never
//     entered and never fires — the zombie routes around its flow cost
//     and reaches the besieger ring with the tower standing.
func TestTowerBlocksMovementAndIsChewed(t *testing.T) {
	t.Run("horde chews through a tower box and re-paths through the gap", func(t *testing.T) {
		w := newTestWorld(3)
		w.DisableUnits() // isolate the tower interaction from unit combat
		w.DisableWaves()
		// Chew geometry (same shape as the Story 3 wall box): a 3x3 tower
		// box around the spawn cell. Each enclosed zombie whose best step is
		// a tower removes 1 HP/tick, so a large enough horde out-chews the
		// box's kill rate, breaches it, and re-paths through the gap. The
		// horde size must exceed the point where chewing outpaces the towers'
		// concentrated fire (a lone zombie or small pair is killed first).
		const boxN = 64
		for y := 74; y <= 76; y++ {
			for x := 49; x <= 51; x++ {
				if x == 50 && y == 75 {
					continue
				}
				if !w.placeTower(x, y) {
					t.Fatalf("setup: placeTower(%d,%d) rejected", x, y)
				}
			}
		}
		for i := 0; i < boxN; i++ {
			w.addZombie(50, 75)
		}
		// Run the box long enough for the chew to breach it; track whether any
		// box tower cell is ever destroyed (Kind no longer KindTower).
		breached := false
		for tick := int64(1); tick <= 120 && !breached; tick++ {
			w.Step(nil)
			for y := 74; y <= 76 && !breached; y++ {
				for x := 49; x <= 51; x++ {
					if x == 50 && y == 75 {
						continue
					}
					if w.cells[y*Width+x].Kind != contract.KindTower {
						breached = true
						break
					}
				}
			}
		}
		if !breached {
			t.Fatalf("tower box never breached by %d chewing zombies", boxN)
		}
		// The breach opens a gap and the flow field recomputes, so the horde
		// is not wiped out: survivors re-path through the gap toward the city.
		if len(w.pos) == 0 {
			t.Fatal("horde wiped out: no zombie survived to re-path through the gap")
		}
	})

	t.Run("tower on the march line blocks entry; zombie routes around", func(t *testing.T) {
		w := newTestWorld(3)
		w.DisableUnits()
		w.DisableWaves()
		// A tower placed FAR from the march line (Chebyshev > TowerRadius
		// from every cell the zombie occupies): it must never be entered
		// and never fire; the zombie routes around its flow cost and
		// reaches the besieger ring alive with the tower standing.
		const tx, ty = 5, 5
		if !w.placeTower(tx, ty) {
			t.Fatal("setup: placeTower rejected")
		}
		w.addZombie(50, 75)
		var snapped bool
		for tick := int64(1); tick <= 120; tick++ {
			snap := w.Step(nil)
			snapped = true
			if towerCellKindAt(snap, tx, ty) == contract.KindEmpty {
				t.Fatalf("tick %d: tower cell vanished; a zombie entered a blocking structure", tick)
			}
			if len(w.pos) == 0 {
				t.Fatalf("tick %d: zombie vanished", tick)
			}
			for i := range w.pos {
				if w.pos[i] == (contract.Vec2{X: tx, Y: ty}) {
					t.Fatalf("tick %d: zombie occupies the tower cell at (%d,%d)", tick, tx, ty)
				}
			}
			// The lone zombie reached the besieger ring and holds.
			if adjacentToCity(int(w.pos[0].X), int(w.pos[0].Y)) {
				for i := int64(0); i < 3; i++ {
					w.Step(nil)
				}
				if len(w.pos) == 0 || !adjacentToCity(int(w.pos[0].X), int(w.pos[0].Y)) {
					t.Fatal("zombie left the siege ring")
				}
				break
			}
		}
		if !snapped {
			t.Fatal("no snapshot produced")
		}
		if len(w.pos) != 1 || w.kills != 0 {
			t.Errorf("end state: pos=%v kills=%d, want one live zombie and no kills", w.pos, w.kills)
		}
	})
}

// TestTowerKillsNearestInRadius: a tower damages its NEAREST in-radius
// zombie (Chebyshev TowerRadius), one target per tick; a lone tower kills
// a zombie in exactly ceil(ZombieHP / TowerDamagePerTick) ticks. Zombies
// beyond the radius survive.
func TestTowerKillsNearestInRadius(t *testing.T) {
	const tx, ty = 20, 20
	const killTicks = int((ZombieHP + TowerDamagePerTick - 1) / TowerDamagePerTick) // ceil
	tests := []struct {
		name      string
		zombieAt  contract.Vec2
		wantDead  bool
		wantKills int64
		wantTicks int
	}{
		{name: "in range dies", zombieAt: contract.Vec2{X: 25, Y: 20}, wantDead: true, wantKills: 1, wantTicks: killTicks},
		// The edge zombie sits on the FAR side of the tower from the city
		// (Chebyshev exactly TowerRadius), so its march on the city carries
		// it toward/through the tower — it stays in radius and dies. A
		// zombie starting at the radius on the city side would march OUT of
		// radius and survive, so the boundary case must use this geometry.
		{name: "edge of radius dies", zombieAt: contract.Vec2{X: 20 - TowerRadius, Y: 20}, wantDead: true, wantKills: 1, wantTicks: killTicks},
		{name: "just outside radius survives", zombieAt: contract.Vec2{X: 20 + TowerRadius + 1, Y: 20}, wantDead: false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			w := newTestWorld(4)
			w.DisableUnits() // isolate tower damage: unit auto-defend would steal kills
			w.DisableWaves()
			if !w.placeTower(tx, ty) {
				t.Fatal("setup: placeTower rejected")
			}
			w.addZombie(int(tc.zombieAt.X), int(tc.zombieAt.Y))
			var snap contract.WorldSnapshot
			var deadTick int64
			for tick := int64(1); tick <= int64(killTicks)+5; tick++ {
				snap = w.Step(nil)
				if deadTick == 0 && snap.Kills > 0 {
					deadTick = tick
				}
			}
			if tc.wantDead {
				if deadTick != int64(tc.wantTicks) {
					t.Errorf("zombie died at tick %d, want %d", deadTick, tc.wantTicks)
				}
				if snap.Kills != tc.wantKills {
					t.Errorf("Kills = %d, want %d", snap.Kills, tc.wantKills)
				}
				if snap.AliveZombies != 0 {
					t.Errorf("AliveZombies = %d, want 0", snap.AliveZombies)
				}
			} else {
				if snap.Kills != 0 {
					t.Errorf("Kills = %d, want 0 (zombie out of TowerRadius)", snap.Kills)
				}
				if snap.AliveZombies != 1 {
					t.Errorf("AliveZombies = %d, want 1", snap.AliveZombies)
				}
			}
		})
	}
}

// TestTowerFireAllocGuard: with towers firing at a horde, ticks must not
// allocate once the reusable towerBest buffer has grown (same discipline
// as TestMovementBudget1k).
func TestTowerFireAllocGuard(t *testing.T) {
	w := newTestWorld(5)
	w.DisableUnits()
	w.DisableWaves()
	if !w.placeTower(50, 75) {
		t.Fatal("setup: placeTower rejected")
	}
	for i := 0; i < 64; i++ {
		w.addZombie(60, 75)
	}
	// Warm-up ticks grow the reusable buffers; the measured window must
	// then run allocation-free.
	for i := 0; i < 20; i++ {
		w.Step(nil)
	}
	allocs := testing.AllocsPerRun(20, func() { w.Step(nil) })
	if allocs != 0 {
		t.Fatalf("tower-firing ticks allocate: %v allocs/op, want 0", allocs)
	}
}
