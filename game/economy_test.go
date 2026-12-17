// economy_test.go — Story 7: the kill-bounty economy.
//
// Covers: bounty accrual on both kill paths (unit auto-defend, tower
// fire), spend accounting on both build paths (wall/tower), silent
// rejection when the pool is short, demolish-no-refund, and the
// snapshot Resources field reflecting the pool.
//
// Every test constructs its world via NewGame directly (NOT newTestWorld)
// so the pool starts at exactly 0; tests that need funds set w.resources
// explicitly. Exact pool accounting is asserted around every mutation.
package game

import (
	"testing"

	"citiesandzombies/contract"
)

// TestPoolStartsAtZero: the starting pool is empty — no launch capital,
// so a run with zero kills can never build anything.
func TestPoolStartsAtZero(t *testing.T) {
	w := NewGame(42)
	snap := w.Step(nil)
	if snap.Resources != 0 {
		t.Errorf("fresh world resources = %d, want 0", snap.Resources)
	}
}

// TestKillBountyUnitKill: a zombie killed by unit auto-defend credits
// exactly one KillBounty (and only once) to the pool.
func TestKillBountyUnitKill(t *testing.T) {
	w := NewGame(42)
	w.DisableWaves()
	w.DisableUnits()
	w.debugAddUnit(50, 75)
	w.addZombie(52, 75) // within DefenseRadius of the unit
	snap := w.Step(nil)
	if snap.Kills != 1 {
		t.Fatalf("Kills = %d, want 1", snap.Kills)
	}
	if snap.AliveZombies != 0 {
		t.Fatalf("AliveZombies = %d, want 0", snap.AliveZombies)
	}
	if w.resources != KillBounty {
		t.Errorf("resources = %d, want %d (one bounty)", w.resources, KillBounty)
	}
	if snap.Resources != KillBounty {
		t.Errorf("snapshot Resources = %d, want %d", snap.Resources, KillBounty)
	}
}

// TestKillBountyTowerKill: a zombie killed by tower auto-fire credits
// exactly one KillBounty (same seam as the unit path — both go through
// killZombie). The pool is also exactly the spent tower cost, spent at
// placement.
func TestKillBountyTowerKill(t *testing.T) {
	w := NewGame(42)
	w.DisableWaves()
	w.DisableUnits()
	w.resources = contract.TowerCost
	if !w.placeTower(20, 20) {
		t.Fatal("setup: placeTower rejected")
	}
	if w.resources != 0 {
		t.Fatalf("pool after tower placement = %d, want 0", w.resources)
	}
	w.addZombie(25, 20) // within TowerRadius of the tower
	var killTick int64
	var snap contract.WorldSnapshot
	for tick := int64(1); tick <= 30; tick++ {
		snap = w.Step(nil)
		if killTick == 0 && snap.Kills > 0 {
			killTick = tick
		}
	}
	if killTick == 0 {
		t.Fatal("tower never killed the in-radius zombie")
	}
	if snap.Kills != 1 {
		t.Errorf("Kills = %d, want 1", snap.Kills)
	}
	if w.resources != KillBounty {
		t.Errorf("resources = %d, want %d (spent %d (contract.TowerCost), earned one bounty)", w.resources, KillBounty, contract.TowerCost)
	}
	if snap.Resources != KillBounty {
		t.Errorf("snapshot Resources = %d, want %d", snap.Resources, KillBounty)
	}
}

// TestKillBountyPerKill: two zombies killed in one tick credit two
// bounties — the bounty is per-kill, never a capped/batched amount.
func TestKillBountyPerKill(t *testing.T) {
	w := NewGame(42)
	w.DisableWaves()
	w.DisableUnits()
	w.debugAddUnit(50, 75) // claims the nearer zombie
	w.debugAddUnit(62, 75) // claims the other
	w.addZombie(52, 75)
	w.addZombie(60, 75)
	snap := w.Step(nil)
	if kills := snap.Kills; kills != 2 {
		t.Fatalf("Kills = %d, want 2", kills)
	}
	if w.resources != 2*KillBounty {
		t.Errorf("resources = %d, want %d (two bounties)", w.resources, 2*KillBounty)
	}
}

// TestBuildSpendsCost: placeWall/placeTower spend their cost immediately
// and stamp the structure; the cell and the pool agree on what happened.
func TestBuildSpendsCost(t *testing.T) {
	t.Run("wall", func(t *testing.T) {
		w := NewGame(42)
		w.resources = 1000
		if !w.placeWall(30, 30) {
			t.Fatal("placeWall rejected with funded pool")
		}
		if w.resources != 1000-contract.WallCost {
			t.Errorf("resources = %d, want %d", w.resources, 1000-contract.WallCost)
		}
		c := w.cells[30*Width+30]
		if c.Kind != contract.KindWall || c.WallHP != WallHP {
			t.Errorf("cell = %+v, want KindWall with WallHP=%d", c, WallHP)
		}
	})
	t.Run("tower", func(t *testing.T) {
		w := NewGame(42)
		w.resources = 1000
		if !w.placeTower(45, 45) {
			t.Fatal("placeTower rejected with funded pool")
		}
		if w.resources != 1000-contract.TowerCost {
			t.Errorf("resources = %d, want %d", w.resources, 1000-contract.TowerCost)
		}
		c := w.cells[45*Width+45]
		if c.Kind != contract.KindTower || c.WallHP != TowerHP {
			t.Errorf("cell = %+v, want KindTower with WallHP=%d", c, TowerHP)
		}
	})
	t.Run("command path", func(t *testing.T) {
		w := NewGame(42)
		w.resources = 1000
		snap := w.Step([]contract.Command{{Type: contract.CmdBuild, Target: contract.Vec2{X: 60, Y: 60}}})
		if snap.Resources != 1000-contract.WallCost {
			t.Errorf("resources after CmdBuild = %d, want %d", snap.Resources, 1000-contract.WallCost)
		}
		if c := snap.Cells[60*Width+60]; c.Kind != contract.KindWall {
			t.Errorf("cell after CmdBuild = %+v, want KindWall", c)
		}
	})
}

// TestInsufficientFundsRejected: when the pool cannot cover the cost, the
// placement is a silent no-op — return false, cell untouched, dirty flag
// untouched, pool untouched (same pattern as removeStructure/demolish).
// Table-driven over wall/tower × zero funds × short-by-one.
func TestInsufficientFundsRejected(t *testing.T) {
	tests := []struct {
		name string
		kind string // "wall" or "tower"
		pool int64
	}{
		{"wall empty pool", "wall", 0},
		{"wall one short", "wall", contract.WallCost - 1},
		{"tower empty pool", "tower", 0},
		{"tower one short", "tower", contract.TowerCost - 1},
		{"tower wall-price short", "tower", contract.WallCost}, // walls are affordable, towers are not
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			w := NewGame(42)
			w.resources = tc.pool
			w.dirty = false
			place := func() bool { return w.placeWall(30, 30) }
			if tc.kind == "tower" {
				place = func() bool { return w.placeTower(30, 30) }
			}
			if got := place(); got {
				t.Errorf("placement accepted with pool %d (cost %d)", tc.pool, costOf(tc.kind))
			}
			if w.resources != tc.pool {
				t.Errorf("pool mutated by rejected placement: %d -> %d", tc.pool, w.resources)
			}
			c := w.cells[30*Width+30]
			if c.Kind != contract.KindEmpty || c.WallHP != 0 {
				t.Errorf("cell mutated by rejected placement = %+v", c)
			}
			if w.dirty {
				t.Error("rejected placement marked the flow field dirty")
			}
		})
	}
}

// TestInsufficientFundsCommandPath: the same rejection through the Step
// command switch (CmdBuild / CmdBuildTower) — both reject silently.
func TestInsufficientFundsCommandPath(t *testing.T) {
	t.Run("wall", func(t *testing.T) {
		w := NewGame(42)
		w.resources = 0
		snap := w.Step([]contract.Command{{Type: contract.CmdBuild, Target: contract.Vec2{X: 30, Y: 30}}})
		if c := snap.Cells[30*Width+30]; c.Kind != contract.KindEmpty {
			t.Errorf("cell after rejected CmdBuild = %+v, want KindEmpty", c)
		}
		if snap.Resources != 0 {
			t.Errorf("resources = %d, want 0", snap.Resources)
		}
	})
	t.Run("tower", func(t *testing.T) {
		w := NewGame(42)
		w.resources = 0
		snap := w.Step([]contract.Command{{Type: contract.CmdBuildTower, Target: contract.Vec2{X: 30, Y: 30}}})
		if c := snap.Cells[30*Width+30]; c.Kind != contract.KindEmpty {
			t.Errorf("cell after rejected CmdBuildTower = %+v, want KindEmpty", c)
		}
		if snap.Resources != 0 {
			t.Errorf("resources = %d, want 0", snap.Resources)
		}
	})
}

// TestOccupiedCellRejectsEvenWithFunds: occupancy validation still wins
// over funds — a cell taken by a structure rejects regardless of the pool.
func TestOccupiedCellRejectsEvenWithFunds(t *testing.T) {
	w := NewGame(42)
	w.resources = 1000
	if !w.placeWall(30, 30) {
		t.Fatal("setup: placeWall rejected")
	}
	w.resources = 0 // drain the pool; the cell is still occupied
	if w.placeWall(30, 30) {
		t.Error("placeWall on occupied cell accepted, want reject")
	}
	if w.resources != 0 {
		t.Errorf("pool mutated by rejected placement: %d, want 0", w.resources)
	}
}

// TestDemolishNoRefund: demolishing a structure refunds nothing — the
// spend stays spent (Documented choice; see removeStructure).
func TestDemolishNoRefund(t *testing.T) {
	w := NewGame(42)
	w.resources = 1000
	if !w.placeWall(30, 30) {
		t.Fatal("setup: placeWall rejected")
	}
	spent := w.resources
	if !w.removeStructure(30, 30) {
		t.Fatal("removeStructure rejected the wall")
	}
	if w.resources != spent {
		t.Errorf("resources = %d, want %d (no refund — the spend stays spent)", w.resources, spent)
	}
	if c := w.cells[30*Width+30]; c.Kind != contract.KindEmpty {
		t.Errorf("cell after demolish = %+v, want KindEmpty", c)
	}
}

// costOf maps a build kind to its contract price (keeps assertions readable).
func costOf(kind string) int64 {
	if kind == "tower" {
		return contract.TowerCost
	}
	return contract.WallCost
}
