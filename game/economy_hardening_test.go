// economy_hardening_test.go — Story 10: economy invariants beyond the
// existing economy_test.go. Pinned here:
//
//  1. Rejection precedence for OOB cells: a placement at an out-of-bounds
//     cell rejects even with a funded pool — same silent shape as
//     insufficient funds and occupied cells (return false, pool untouched,
//     cell untouched, dirty flag untouched), on BOTH build paths.
//  2. Occupied + funded rejection (the existing test drains the pool to 0;
//     this pins the funded-but-taken case — funds never force an
//     acceptance).
//  3. Tower demolish: the demolish-no-refund invariant applies to towers
//     (the existing test only covers walls).
//  4. End-to-end bounty → spend: a fresh world (pool starts at 0) earns
//     bounties through the unit kill path and spends them on a wall — the
//     full economy loop stays hermetic, not just the fragments.
//
// Every test constructs its world via NewGame (never newTestWorld, which
// sets 1,000,000 funds) so the zero-start pool is the honest baseline.
package game

import (
	"testing"

	"citiesandzombies/contract"
)

// TestBuildRejectionPrecedenceTable: a placement at an out-of-bounds cell
// rejects silently — same contract as occupied/insufficient-funds. Covers
// both build paths. The existing TestInsufficientFundsRejected and
// TestOccupiedCellRejectsEvenWithFunds cover short-pool and taken cells;
// this table covers the missing dimension (out of bounds).
func TestBuildRejectionPrecedenceTable(t *testing.T) {
	cells := []struct {
		name string
		x, y int
	}{
		{"x = -1", int(-1), 30},
		{"y = -1", 30, int(-1)},
		{"x = Width", Width, 30},
		{"y = Height", 30, Height},
	}
	for _, tc := range cells {
		t.Run("wall "+tc.name, func(t *testing.T) {
			w := NewGame(42)
			w.resources = 1000
			w.dirty = false
			if got := w.placeWall(tc.x, tc.y); got {
				t.Errorf("placeWall(%d,%d) accepted out-of-bounds cell, want reject", tc.x, tc.y)
			}
			if w.resources != 1000 {
				t.Errorf("pool mutated by OOB rejection: %d, want 1000", w.resources)
			}
			if w.dirty {
				t.Error("OOB rejection marked the flow field dirty")
			}
		})
		t.Run("tower "+tc.name, func(t *testing.T) {
			w := NewGame(42)
			w.resources = 1000
			w.dirty = false
			if got := w.placeTower(tc.x, tc.y); got {
				t.Errorf("placeTower(%d,%d) accepted out-of-bounds cell, want reject", tc.x, tc.y)
			}
			if w.resources != 1000 {
				t.Errorf("pool mutated by OOB rejection: %d, want 1000", w.resources)
			}
			if w.dirty {
				t.Error("OOB rejection marked the flow field dirty")
			}
		})
	}
}

// TestOccupiedCellFundedRejection pins the funded-but-taken case:
// funds never force an acceptance of an occupied cell (the existing
// TestOccupiedCellRejectsEvenWithFunds drains the pool to 0).
func TestOccupiedCellFundedRejection(t *testing.T) {
	w := NewGame(42)
	w.resources = 1000
	if !w.placeWall(30, 30) {
		t.Fatal("setup: placeWall rejected")
	}
	w.dirty = false // the successful setup placement marks dirty; reset
	// Pool unchanged by the placement above: 1000 - WallCost = 950.
	poolAfterPlace := w.resources
	if got := w.placeWall(30, 30); got {
		t.Error("placeWall on occupied cell accepted, want reject")
	}
	if w.resources != poolAfterPlace {
		t.Errorf("pool mutated by rejected placement: %d, want %d", w.resources, poolAfterPlace)
	}
	if w.dirty {
		t.Error("occupied rejection marked the flow field dirty")
	}
	// Same via the command path (CmdBuild): silent rejection, pool held.
	qty := w.resources
	snap := w.Step([]contract.Command{{Type: contract.CmdBuild, Target: contract.Vec2{X: 30, Y: 30}}})
	if snap.Resources != qty {
		t.Errorf("command path: resources = %d, want %d (pool held by occupied rejection)", snap.Resources, qty)
	}
	// A tower build is also rejected on the same cell.
	if got := w.placeTower(30, 30); got {
		t.Error("placeTower on occupied cell accepted, want reject")
	}
}

// TestInsufficientFundsShortByOneCommandPath: short-by-one rejection
// through the command path (wall + tower) — the snapshot must show the
// pool unmoved and the cell empty.
func TestInsufficientFundsShortByOneCommandPath(t *testing.T) {
	t.Run("wall", func(t *testing.T) {
		w := NewGame(42)
		w.resources = contract.WallCost - 1 // one short
		snap := w.Step([]contract.Command{{Type: contract.CmdBuild, Target: contract.Vec2{X: 30, Y: 30}}})
		if c := snap.Cells[30*Width+30]; c.Kind != contract.KindEmpty {
			t.Errorf("cell after rejected CmdBuild = %+v, want KindEmpty", c)
		}
		if snap.Resources != contract.WallCost-1 {
			t.Errorf("resources = %d, want %d", snap.Resources, contract.WallCost-1)
		}
	})
	t.Run("tower", func(t *testing.T) {
		w := NewGame(42)
		w.resources = contract.TowerCost - 1 // one short
		snap := w.Step([]contract.Command{{Type: contract.CmdBuildTower, Target: contract.Vec2{X: 30, Y: 30}}})
		if c := snap.Cells[30*Width+30]; c.Kind != contract.KindEmpty {
			t.Errorf("cell after rejected CmdBuildTower = %+v, want KindEmpty", c)
		}
		if snap.Resources != contract.TowerCost-1 {
			t.Errorf("resources = %d, want %d", snap.Resources, contract.TowerCost-1)
		}
	})
}

// TestDemolishTowerNoRefund: the demolish-no-refund invariant is pinned
// for towers too (the existing test only covers walls) — the spend stays
// spent, the cell is emptied, the flow field is re-planned.
func TestDemolishTowerNoRefund(t *testing.T) {
	w := NewGame(42)
	w.resources = 1000
	if !w.placeTower(30, 30) {
		t.Fatal("setup: placeTower rejected")
	}
	spent := w.resources
	if !w.removeStructure(30, 30) {
		t.Fatal("removeStructure rejected the tower")
	}
	if w.resources != spent {
		t.Errorf("resources = %d, want %d (no refund — the spend stays spent)", w.resources, spent)
	}
	if c := w.cells[30*Width+30]; c.Kind != contract.KindEmpty {
		t.Errorf("cell after demolish = %+v, want KindEmpty", c)
	}
	if !w.dirty {
		t.Error("tower demolish did not mark the flow field dirty")
	}
}

// TestBuildFromAccruedBounties: the economy loop end-to-end — a fresh
// world (zero pool) accrues bounties through the unit kill path and
// spends them on a wall. Pins that the full flow — bounty -> pool -> build
// — stays hermetic (pool/cell/dirty agree, and the published snapshot
// reflects it).
func TestBuildFromAccruedBounties(t *testing.T) {
	w := NewGame(42)
	w.DisableWaves()
	w.DisableUnits()
	const kills = 6
	// One unit + one zombie per padded spot, each unit claims and kills its
	// paired zombie in the same tick (unit damage 30 = zombie HP 30).
	for i := 0; i < kills; i++ {
		w.debugAddUnit(30+i, 75)
		w.addZombie(30+i, 80) // within DefenseRadius (10) of its unit
	}
	snap := w.Step(nil)
	if got := snap.Kills; got != kills {
		t.Fatalf("Kills = %d, want %d", got, kills)
	}
	if got := w.resources; got != kills*KillBounty {
		t.Fatalf("resources after kills = %d, want %d (%d x KillBounty)", got, kills*KillBounty, kills)
	}
	// Zero-start pool is spent on the wall: 60 - 50 = 10.
	poolBefore := w.resources
	if !w.placeWall(50, 30) {
		t.Error("placeWall rejected even though the accrued pool covers the cost")
	}
	if w.resources != poolBefore-contract.WallCost {
		t.Errorf("resources after build = %d, want %d", w.resources, poolBefore-contract.WallCost)
	}
	if c := w.cells[30*Width+50]; c.Kind != contract.KindWall || c.WallHP != WallHP {
		t.Errorf("cell = %+v, want KindWall with WallHP=%d", c, WallHP)
	}
	snap = w.Step(nil)
	if snap.Resources != w.resources {
		t.Errorf("snapshot Resources = %d, want %d", snap.Resources, w.resources)
	}
	if snap.AliveZombies != 0 {
		t.Errorf("AliveZombies = %d, want 0 (all zombies killed)", snap.AliveZombies)
	}
}
