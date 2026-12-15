// combat.go — Story 4: combat resolution. Owns the city HP pool, the
// siege damage rule, the kill counter and its hook, the Score (waves
// survived), and the GameOver freeze.
//
// Damage rule (Story 4): each zombie whose cell is adjacent (Chebyshev
// distance 1) to ANY city cell deals CityDamagePerZombieTick (1) damage
// per tick to the single CityHP pool. Siege semantics stay as in Story 3:
// zombies only ever besiege the ring adjacent to the city, they never
// enter it, so adjacency == being on the besieger ring. No player units,
// no towers, no zombie deaths in Story 4 (expansion boundary).
package game

import "citiesandzombies/contract"

// CityMaxHP0 is the starting size of the single city HP pool. Tunable:
// it is one named constant by design (Story 8 tunes the difficulty curve).
// At CityDamagePerZombieTick = 1, a lone besieger removes the whole pool
// in CityMaxHP0 ticks (500 s at 10 tps); the ring caps concurrent
// besiegers far below that, so the pool drains slowly unless waves pile up.
const CityMaxHP0 int64 = 500

// CityDamagePerZombieTick is the damage ONE zombie adjacent to a city
// cell deals per tick. The published CityHP is clamped at 0 (never
// negative in snapshots).
const CityDamagePerZombieTick int64 = 1

// cityIsAdjacentToCity reports whether cell i (row-major index into the
// cell layer) is adjacent — Chebyshev distance 1, 8-directional — to any
// city cell. Cells on the grid border are treated as having no neighbours
// outside the grid, so a besieger in a corner has at most 3 neighbours.
func (w *World) cityIsAdjacentToCity(i int) bool {
	x, y := i%Width, i/Width
	for _, dir := range dirOrder {
		nx, ny := x+dir[0], y+dir[1]
		if nx < 0 || nx >= Width || ny < 0 || ny >= Height {
			continue
		}
		if w.cells[ny*Width+nx].IsCity {
			return true
		}
	}
	return false
}

// applyCitySiege runs the Story 4 damage rule once per tick: every zombie
// adjacent to a city cell deals CityDamagePerZombieTick damage. Runs AFTER
// movement in Step, so damage reflects post-move positions: a zombie that
// arrives on the ring this tick deals its first damage next tick. Zero
// allocations per tick.
func (w *World) applyCitySiege() {
	for i := range w.pos {
		if w.cityIsAdjacentToCity(int(w.pos[i].Y)*Width + int(w.pos[i].X)) {
			w.cityHP -= CityDamagePerZombieTick
		}
	}
	if w.cityHP <= 0 {
		// Clamp at 0: published snapshots never show negative HP. GameOver
		// is latched here and checked at the top of Step, so the sim freezes
		// on the NEXT tick: no waves fire, zombies stop moving.
		w.cityHP = 0
		if !w.gameOver {
			w.gameOver = true
		}
	}
}

// killZombie removes the zombie at index i from the world and records the
// kill. Story 5 calls it from applyUnitCombat (units.go) when auto-defend
// damage drops a zombie to 0 HP; Story 6+ (towers) will call it the same
// way. The counter, the occupancy/stamp cleanup, the parallel zombieHP
// slice and the entity-log tombstone all live here so new death sources
// only have to decide WHEN something dies.
func (w *World) killZombie(i int) {
	x, y := int(w.pos[i].X), int(w.pos[i].Y)
	oi := y*Width + x
	w.occ[oi]--
	// Only clear the cell stamp when the last zombie leaves the cell (same
	// rule as moveZombies: stacked zombies share a cell).
	if w.occ[oi] == 0 && w.cells[oi].Kind == contract.KindZombie && !w.cells[oi].IsCity {
		w.cells[oi].Kind = contract.KindEmpty
	}
	// Remove the position entry, preserving the deterministic order of the
	// survivors (swap-with-last would be O(1) but reorders the processing
	// sequence; append-only logs stay ordered).
	w.pos = append(w.pos[:i], w.pos[i+1:]...)
	// Tombstone the entity view in the append-only log so published
	// projections stop showing the dead zombie.
	for j := range w.entLog {
		if w.entLog[j].ID == w.zombieIDs[i] {
			w.entLog = append(w.entLog[:j], w.entLog[j+1:]...)
			break
		}
	}
	w.zombieIDs = append(w.zombieIDs[:i], w.zombieIDs[i+1:]...)
	w.zombieHP = append(w.zombieHP[:i], w.zombieHP[i+1:]...)
	w.waves.aliveZombies--
	w.kills++
}
