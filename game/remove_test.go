// remove_test.go — Story 6 demolish: removal of player-built structures
// (walls and towers) at the cursor cell, and the no-op cases. Removal is
// a pure cell-layer operation: city cells, units, zombies, empty ground
// and anything else are never removed.
package game

import (
	"testing"

	"citiesandzombies/contract"
)

// TestRemoveStructureRemovesWall: a placed wall cell becomes empty ground
// (Kind empty, structure HP cleared), the removal is reported, and the
// flow field is marked dirty for the next tick.
func TestRemoveStructureRemovesWall(t *testing.T) {
	w := newTestWorld(42)
	if !w.placeWall(30, 30) {
		t.Fatal("setup: placeWall rejected")
	}
	w.dirty = false // isolate the dirty flag: placement sets it, removal must set it again
	if got := w.removeStructure(30, 30); !got {
		t.Fatal("removeStructure returned false for a placed wall")
	}
	if !w.dirty {
		t.Fatal("removeStructure did not mark the flow field dirty")
	}
	c := w.cells[30*Width+30]
	if c.Kind != contract.KindEmpty || c.WallHP != 0 || c.IsCity {
		t.Fatalf("cell after removal = %+v, want empty ground", c)
	}
}

// TestRemoveStructureRemovesTower: same rule for a tower — the cell becomes
// empty ground (Kind empty, structure HP cleared) and the removal is
// reported.
func TestRemoveStructureRemovesTower(t *testing.T) {
	w := newTestWorld(42)
	if !w.placeTower(30, 30) {
		t.Fatal("setup: placeTower rejected")
	}
	if got := w.removeStructure(30, 30); !got {
		t.Fatal("removeStructure returned false for a placed tower")
	}
	c := w.cells[30*Width+30]
	if c.Kind != contract.KindEmpty || c.WallHP != 0 || c.IsCity {
		t.Fatalf("cell after removal = %+v, want empty ground", c)
	}
}

// TestRemoveStructureNoOpCases: removing anything that is NOT a player-built
// structure is a no-op — no mutation, no dirty mark, no removal reported:
// out-of-bounds targets, empty ground, the city cluster, a live zombie
// cell and a live unit cell.
func TestRemoveStructureNoOpCases(t *testing.T) {
	w := newTestWorld(42)
	// Zombie target: add one and step once so the cell layer reflects it.
	w.addZombie(80, 40)
	w.Step(nil)
	zpos := w.pos[0]
	// Unit target: the starting army plants KindUnit cell stamps.
	upos := w.unitPos[0]

	cases := []struct {
		name string
		x, y int
		kind contract.Kind // expected pre-state cell kind (empty for bounds cases)
	}{
		{name: "out of bounds (negative x)", x: -1, y: 30, kind: contract.KindEmpty},
		{name: "out of bounds (negative y)", x: 30, y: -1, kind: contract.KindEmpty},
		{name: "out of bounds (x past width)", x: Width, y: 30, kind: contract.KindEmpty},
		{name: "out of bounds (y past height)", x: 30, y: Height, kind: contract.KindEmpty},
		{name: "empty ground", x: 20, y: 20, kind: contract.KindEmpty},
		{name: "city cluster cell", x: Width / 2, y: Height / 2, kind: contract.KindCity},
		{name: "zombie cell", x: int(zpos.X), y: int(zpos.Y), kind: contract.KindZombie},
		{name: "unit cell", x: int(upos.X), y: int(upos.Y), kind: contract.KindUnit},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			inBounds := tc.x >= 0 && tc.x < Width && tc.y >= 0 && tc.y < Height
			if inBounds {
				idx := tc.y*Width + tc.x
				before := w.cells[idx]
				if before.Kind != tc.kind {
					t.Fatalf("setup: cell (%d,%d) kind = %v, want %v", tc.x, tc.y, before.Kind, tc.kind)
				}
				w.dirty = false
				if got := w.removeStructure(tc.x, tc.y); got {
					t.Errorf("removeStructure(%d,%d) = true, want a no-op", tc.x, tc.y)
				}
				if w.cells[idx] != before {
					t.Errorf("cell mutated: before %+v after %+v", before, w.cells[idx])
				}
				if w.dirty {
					t.Error("no-op marked the flow field dirty")
				}
				return
			}
			// Out-of-bounds: no cell exists; the call must still be a safe no-op.
			w.dirty = false
			if got := w.removeStructure(tc.x, tc.y); got {
				t.Errorf("removeStructure(%d,%d) = true, want a no-op", tc.x, tc.y)
			}
			if w.dirty {
				t.Error("out-of-bounds no-op marked the flow field dirty")
			}
		})
	}
}

// TestCmdDemolishCommandPath: contract.CmdDemolish removes the structure at
// the target through the Step command switch; rejections (occupied, city,
// out of bounds) are silently ignored — commands carry no reject channel,
// same shape as CmdBuild.
func TestCmdDemolishCommandPath(t *testing.T) {
	w := newTestWorld(43)
	cmds := []contract.Command{
		{Type: contract.CmdBuild, Target: contract.Vec2{X: 30, Y: 30}},
		{Type: contract.CmdBuildTower, Target: contract.Vec2{X: 35, Y: 35}},
		{Type: contract.CmdDemolish, Target: contract.Vec2{X: 30, Y: 30}},                // wall removed
		{Type: contract.CmdDemolish, Target: contract.Vec2{X: 35, Y: 35}},                // tower removed
		{Type: contract.CmdDemolish, Target: contract.Vec2{X: 30, Y: 30}},                // already gone: no-op
		{Type: contract.CmdDemolish, Target: contract.Vec2{X: Width / 2, Y: Height / 2}}, // city: no-op
		{Type: contract.CmdDemolish, Target: contract.Vec2{X: -1, Y: 30}},                // out of bounds: no-op
	}
	snap := w.Step(cmds)
	if c := snap.Cells[30*Width+30]; c.Kind != contract.KindEmpty || c.WallHP != 0 {
		t.Errorf("wall cell after demolish = %+v, want empty ground", c)
	}
	if c := snap.Cells[35*Width+35]; c.Kind != contract.KindEmpty || c.WallHP != 0 {
		t.Errorf("tower cell after demolish = %+v, want empty ground", c)
	}
	if c := snap.Cells[Height/2*Width+Width/2]; !c.IsCity || c.Kind != contract.KindCity {
		t.Errorf("city cell after demolish = %+v, want the city intact", c)
	}
}

// TestRemoveStructureReplacesCleanly: a removed cell may immediately be
// re-built (the common misplaced-structure flow); placement after removal
// succeeds and stamps the structure fresh.
func TestRemoveStructureReplacesCleanly(t *testing.T) {
	w := newTestWorld(44)
	if !w.placeWall(30, 30) {
		t.Fatal("setup: placeWall rejected")
	}
	if !w.removeStructure(30, 30) {
		t.Fatal("removeStructure rejected the wall")
	}
	if !w.placeTower(30, 30) {
		t.Fatal("re-placement after demolish rejected")
	}
	c := w.cells[30*Width+30]
	if c.Kind != contract.KindTower || c.WallHP != TowerHP {
		t.Fatalf("cell after re-placement = %+v, want KindTower with WallHP=%d", c, TowerHP)
	}
}
