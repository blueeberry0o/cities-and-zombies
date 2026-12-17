// units.go — Story 5: player units (movable, auto-defend) and the
// asymmetric-aggression zombie targeting rule (DESIGN.md: "Asymmetric
// Aggression").
//
// Rules implemented here:
//   - Units are FINITE: InitialUnits start adjacent to the city; a killed
//     unit never respawns (until an economy story says otherwise).
//   - Group move-to: CmdMoveTo with Entity == 0 is a group command — every
//     unit gets the destination and steps 1 cell per tick toward it
//     (8-directional Chebyshev stepping, simultaneous update). Wall cells
//     block unit entry. A unit that reaches its destination holds. Later
//     CmdMoveTo commands overwrite earlier destinations.
//   - Auto-defend (asymmetric aggression): a unit attacks EVERY zombie
//     within DefenseRadius (Chebyshev) of its CURRENT position, in place,
//     every tick. Units never move to attack, never pursue.
//   - Zombie targeting (asymmetric aggression): a zombie within AggroRadius
//     (Chebyshev) of ANY unit abandons the city siege and hunts the NEAREST
//     such unit (ties break by unit index). On adjacency (Chebyshev 1) it
//     deals damage per tick to that unit. With no unit in aggro range the
//     zombie besieges the city as in Story 4. Instant revert: the decision
//     is recomputed every tick (Aggro-Memory-Readiness rule: the decision
//     lives in ONE pure function per entity, decide-vs-act are separated,
//     target state is plain data — a future memory feature is a field on
//     zombieTargetState, never a redesign).
//
// Determinism: units process in index order; zombie aggro decisions in
// zombie index order; no map iteration; no allocations in the per-tick
// paths here (the tombstone scans in killUnit/killZombie are O(n) over
// the append-only entity log, same shape as the existing Story 4 hook).
package game

import "citiesandzombies/contract"

// Story 5 tunables — one named constant each, by design.
const (
	// InitialUnits is the finite starting army: it is placed at
	// deterministic positions adjacent to the city and never respawns.
	InitialUnits = 4

	// DefenseRadius is the Chebyshev radius in which a unit attacks
	// zombies from its CURRENT position. Units engage in place and never
	// pursue (DESIGN.md asymmetric aggression).
	DefenseRadius = 10

	// AggroRadius is the Chebyshev radius around a unit at which a
	// zombie abandons the city siege and hunts that unit instead.
	// DESIGN.md suggests 20-30; 24 keeps the hunt range well outside
	// the auto-defend range, so positioned units get first shot.
	AggroRadius = 24

	// ZombieHP is the hit points of a v1 zombie. It is plain data today
	// (zombie HP is 0 in EntityViews, Story 4 shape); the variety story
	// gives zombies real HP fields.
	ZombieHP int32 = 30

	// UnitDamagePerTick is the damage ONE unit deals per tick to its claimed
	// target. It equals ZombieHP so a unit kills exactly ONE zombie per tick
	// (user request 2026-12-16: "they do not kill 1 zombie per unit and
	// tick" — throughput cap is 1 kill per unit per tick; claim-based target
	// spread keeps units on distinct targets so no shot is wasted).
	UnitDamagePerTick int32 = ZombieHP

	// ZombieDamagePerTick is the damage ONE adjacent zombie deals per tick
	// to its target unit (asymmetric aggression: zombies chew units, units
	// kill zombies one-per-tick).
	ZombieDamagePerTick int32 = 2

	// UnitHP is the hit points of one unit. With ZombieDamagePerTick = 2,
	// 3 adjacent zombies deal 6 per tick; exactly ceil(UnitHP / (3*ZombieDamagePerTick)) zombies
	// adjacent to a unit kill it in 34 ticks (UnitHP 200, playtest-tuned). Units are hammers the
	// player must position, not immovable walls.
	UnitHP int32 = 200
)

// walkRing walks the besieger ring (Chebyshev distance 1 from a city
// cell: north edge, then east, south, west — clockwise from due north),
// calling emit for each ring cell. emit returning true stops the walk.
func (w *World) walkRing(emit func(x, y int) bool) {
	x0 := Width/2 - cityW/2
	y0 := Height/2 - cityH/2
	x1 := x0 + cityW - 1
	y1 := y0 + cityH - 1
	// North edge, then east, south, west — clockwise from due north.
	for x := x0; x <= x1; x++ {
		if emit(x, y0-1) {
			return
		}
	}
	for y := y0; y <= y1; y++ {
		if emit(x1+1, y) {
			return
		}
	}
	for x := x1; x >= x0; x-- {
		if emit(x, y1+1) {
			return
		}
	}
	for y := y1; y >= y0; y-- {
		if emit(x0-1, y) {
			return
		}
	}
}

// placeNextRingUnit places ONE unit at the first free ring cell in the
// fixed ring order. Returns false when the ring is exhausted (every ring
// cell occupied or non-ground) — a deterministic cap on army growth.
func (w *World) placeNextRingUnit() bool {
	placed := false
	w.walkRing(func(x, y int) bool {
		if placed {
			return true
		}
		if !w.unitSpotFree(x, y) {
			return false
		}
		w.addUnit(x, y)
		placed = true
		return true
	})
	return placed
}

// placeInitialUnits places the finite starting army (w.numUnits, default
// InitialUnits) at deterministic positions adjacent to the city (the
// besieger ring: Chebyshev distance 1 from a city cell). Order: the four
// edge midpoints of the ring first (north, east, south, west — the
// InitialUnits = 4 default), then the remaining ring cells clockwise from
// due north. A position is used only when the cell is empty ground, so a
// future wall story cannot corrupt placement. Index order of the units
// slice IS the deterministic processing order (acceptance criterion 5).
func (w *World) placeInitialUnits() {
	for i := 0; i < w.numUnits; i++ {
		if !w.placeNextRingUnit() {
			break
		}
	}
}

// SetNumUnits overrides this World's starting-army size (curriculum knob,
// DESIGN row 69; request CNZ-TRAINER-001 APPROVED 2026-12-17 — mirrors
// the SetWaveGrowth/SetWaveInterval per-World knob pattern). Values < 0
// clamp to 0 (a zero starting army is a legitimate hard-curriculum
// setting). Resizing is deterministic given the call sequence: shrink
// sheds units from the TAIL of the index-ordered army (killUnit cleanup,
// index order of survivors preserved); grow places additional units at
// the next free ring cells in the fixed ring order, stopping when the
// ring is exhausted (deterministic cap, silent no-op discipline). The
// training path applies it per episode via EpisodeParams.Configure; the
// interactive -numunits client flag is DEFERRED (not needed for v1).
func (w *World) SetNumUnits(n int) {
	if n < 0 {
		n = 0
	}
	w.numUnits = n
	for len(w.unitPos) > n {
		w.killUnit(len(w.unitPos) - 1)
	}
	for len(w.unitPos) < n {
		if !w.placeNextRingUnit() {
			break
		}
	}
}

// unitSpotFree reports whether (x, y) is empty ground a unit may stand on.
func (w *World) unitSpotFree(x, y int) bool {
	if x < 0 || x >= Width || y < 0 || y >= Height {
		return false
	}
	c := &w.cells[y*Width+x]
	return c.Kind == contract.KindEmpty && !c.IsCity
}

// addUnit records a new unit: position, HP and destination in parallel
// slices, plus the entity view and the cell-layer KindUnit stamp. The
// cell stamp is maintained by moveUnits each tick (same pattern as
// zombie stamps in moveZombies).
func (w *World) addUnit(x, y int) {
	w.unitPos = append(w.unitPos, contract.Vec2{X: int32(x), Y: int32(y)})
	w.unitHP = append(w.unitHP, UnitHP)
	// Destination defaults to the spawn position: an uncommanded unit
	// holds its post (auto-defend only, never pursuit).
	w.unitDest = append(w.unitDest, contract.Vec2{X: int32(x), Y: int32(y)})
	w.nextID++
	w.unitIDs = append(w.unitIDs, w.nextID)
	w.entLog = append(w.entLog, contract.EntityView{
		ID:    w.nextID,
		Kind:  contract.KindUnit,
		Pos:   contract.Vec2{X: int32(x), Y: int32(y)},
		HP:    UnitHP,
		MaxHP: UnitHP,
	})
	w.stampUnitCell(x, y, 1)
}

// debugAddUnit injects a unit at an exact cell for tests (same shape as
// the addZombie test hook; deterministic, no rng involvement).
func (w *World) debugAddUnit(x, y int) {
	w.addUnit(x, y)
}

// stampUnitCell maintains the cell-layer KindUnit stamp: +1 when a unit
// arrives, -1 when one leaves; the stamp clears only when the last unit
// leaves the cell (stacked units share a cell, same rule as zombie
// stamps).
func (w *World) stampUnitCell(x, y int, d int32) {
	i := y*Width + x
	w.unitOcc[i] += d
	if w.unitOcc[i] == 1 && w.cells[i].Kind == contract.KindEmpty && !w.cells[i].IsCity {
		w.cells[i].Kind = contract.KindUnit
	}
	if w.unitOcc[i] == 0 && w.cells[i].Kind == contract.KindUnit {
		w.cells[i].Kind = contract.KindEmpty
	}
}

// setUnitDestination implements the single-unit move-to command:
// contract.CmdMoveTo with Entity = the unit's stable ID moves only that
// unit (user request: per-unit placement). Unknown IDs (dead units) are
// ignored; the unit holds its previous destination until the next command.
func (w *World) setUnitDestination(id int64, dst contract.Vec2) {
	for i := range w.unitIDs {
		if w.unitIDs[i] == id {
			w.unitDest[i] = dst
			return
		}
	}
}

// setUnitDestinations implements the group move-to command: CmdMoveTo
// with Entity == 0 gives EVERY unit the destination, overwriting any
// earlier destination (acceptance criterion 2). Units not commanded keep
// their previous destination.
func (w *World) setUnitDestinations(dst contract.Vec2) {
	for i := range w.unitDest {
		w.unitDest[i] = dst
	}
}

// stepToward returns the 8-directional Chebyshev step from cur toward dst,
// or cur when the step is blocked (out of bounds, wall or tower cell —
// Story 6 structures block movement like walls — or — when
// cityBlocks — a city cell) or when the stop distance is reached. Blocking
// structure cells always block; city cells block only for zombies (the
// Story 3 siege invariant), never for units (their own city is their
// marching ground).
func (w *World) stepToward(cur, dst contract.Vec2, stopChebyshev int32, cityBlocks bool) contract.Vec2 {
	dx := int32(dst.X) - cur.X
	dy := int32(dst.Y) - cur.Y
	cheb := max(absI32(dx), absI32(dy))
	if cheb <= stopChebyshev {
		return cur
	}
	sx := int32(0)
	if dx > 0 {
		sx = 1
	} else if dx < 0 {
		sx = -1
	}
	sy := int32(0)
	if dy > 0 {
		sy = 1
	} else if dy < 0 {
		sy = -1
	}
	nx, ny := int(cur.X)+int(sx), int(cur.Y)+int(sy)
	if nx < 0 || nx >= Width || ny < 0 || ny >= Height {
		return cur
	}
	i := ny*Width + nx
	if k := w.cells[i].Kind; k == contract.KindWall || k == contract.KindTower {
		return cur
	}
	if cityBlocks && w.cells[i].IsCity {
		return cur
	}
	return contract.Vec2{X: int32(nx), Y: int32(ny)}
}

func absI32(v int32) int32 {
	if v < 0 {
		return -v
	}
	return v
}

// moveUnits applies one Chebyshev step per unit toward its destination, in
// unit index order (deterministic processing order). Units are not blocked
// by each other when marching into open cells, but the UNIT CAP holds:
// one unit per cell (user change request 2026-12-16) — a cell already
// occupied by another unit blocks entry, so group move-to forms a queue/
// cluster of one-per-cell instead of stacking. Zombies are exempt by
// design (they stack via maxStack). Zero allocations per tick.
func (w *World) moveUnits() {
	for i := range w.unitPos {
		o := w.unitPos[i]
		w.stampUnitCell(int(o.X), int(o.Y), -1)
		n := w.stepToward(o, w.unitDest[i], 0, false)
		// Unit cap: never enter a cell another unit already holds.
		ni := int(n.Y)*Width + int(n.X)
		if ni != int(o.Y)*Width+int(o.X) && w.unitOcc[ni] > 0 {
			n = o
		}
		w.unitPos[i] = n
		w.stampUnitCell(int(n.X), int(n.Y), 1)
	}
}

// killUnit removes the unit at index i: finite, permanent (no respawn until
// an economy story says otherwise). Mirrors killZombie's cleanup: parallel
// slices shed the entry in index order, the entity log is tombstoned, and
// the cell-layer stamp clears when the last unit leaves the cell.
func (w *World) killUnit(i int) {
	x, y := int(w.unitPos[i].X), int(w.unitPos[i].Y)
	w.stampUnitCell(x, y, -1)
	w.unitPos = append(w.unitPos[:i], w.unitPos[i+1:]...)
	w.unitHP = append(w.unitHP[:i], w.unitHP[i+1:]...)
	w.unitDest = append(w.unitDest[:i], w.unitDest[i+1:]...)
	for j := range w.entLog {
		if w.entLog[j].ID == w.unitIDs[i] {
			w.entLog = append(w.entLog[:j], w.entLog[j+1:]...)
			break
		}
	}
	w.unitIDs = append(w.unitIDs[:i], w.unitIDs[i+1:]...)
	// Aggro target states referencing units by index are NOT repaired
	// here: every decision is recomputed from live state at the start of
	// the next tick's aggro phase (instant revert by design), so a stale
	// index can never leak past one tick.
}

// decideZombieTarget is THE targeting decision, isolated in one pure
// function per entity (Aggro-Memory-Readiness rule 1): the nearest unit
// within AggroRadius (Chebyshev) of the zombie's position, ties broken by
// unit index. Returns -1 when no unit is in aggro range — the zombie then
// besieges the city as in Story 4. The decision is recomputed every tick
// (instant revert, DESIGN.md decision 4c); target state lives in the plain
// w.zombieTarget data slice, so a future memory feature is a field added
// there, never a caller change.
func (w *World) decideZombieTarget(zi int) int {
	z := w.pos[zi]
	best := -1
	bestD := int32(AggroRadius) + 1
	for u := range w.unitPos {
		ux, uy := int(w.unitPos[u].X), int(w.unitPos[u].Y)
		d := max(absI32(z.X-int32(ux)), absI32(z.Y-int32(uy)))
		if d <= AggroRadius && d < bestD {
			bestD = d
			best = u
		}
	}
	return best
}

// aggroPhase recomputes every zombie's target decision (index order) and
// stores it in the plain-data w.zombieTarget slice. Decide-vs-act are
// separated (rule 2): movement phases below only consume the stored
// target; they never compute why a target was chosen.
func (w *World) aggroPhase() {
	if len(w.zombieTarget) != len(w.pos) {
		w.zombieTarget = make([]int, len(w.pos))
	}
	for zi := range w.pos {
		w.zombieTarget[zi] = w.decideZombieTarget(zi)
	}
}

// chaseAggroedZombies moves each aggroed zombie one Chebyshev step toward
// its target unit, stopping on adjacency (Chebyshev 1): on adjacency the
// zombie deals damage to the unit in the combat phase. Zombies are not
// blocked by each other when marching, but the OCCUPANCY CAP still holds:
// a chase step into a cell already at maxStack is refused (the zombie
// stays put), so aggro piles can never exceed the cap (user change request
// 2026-12-16: "set the field cap to 9"; playtest log showed depth 13 on a
// ring cell before this fix). City cells and walls block them (stepToward),
// so the siege invariant survives the override. Zero allocations per tick.
func (w *World) chaseAggroedZombies() {
	for zi := range w.pos {
		u := w.zombieTarget[zi]
		if u < 0 || u >= len(w.unitPos) {
			continue
		}
		o := w.pos[zi]
		oi := int(o.Y)*Width + int(o.X)
		w.occ[oi]--
		if w.occ[oi] == 0 && w.cells[oi].Kind == contract.KindZombie && !w.cells[oi].IsCity {
			w.cells[oi].Kind = contract.KindEmpty
		}
		n := w.stepToward(o, w.unitPos[u], 1, true)
		ni := int(n.Y)*Width + int(n.X)
		if ni != oi && w.occ[ni] >= maxStack {
			// Cap holds in chase too: refuse entry into a full cell.
			n = o
			ni = oi
		}
		w.pos[zi] = n
		w.occ[ni]++
		if !w.cells[ni].IsCity {
			w.cells[ni].Kind = contract.KindZombie
		}
	}
}

// applyUnitCombat resolves Story 5 combat AFTER all movement, so damage
// reflects post-move positions (same ordering discipline as Story 4's
// city siege):
//  1. Each aggroed zombie adjacent (Chebyshev 1) to its target unit deals
//     UnitDamagePerTick damage to that unit's HP.
//  2. Each unit deals UnitDamagePerTick to EVERY zombie within DefenseRadius
//     of its current position (auto-defend, in place).
//  3. Deaths resolve in one pass: zombies first (existing killZombie hook,
//     Kills increments), then units (finite, permanent).
//
// Zombie target indices stay valid through step 1 because killZombie only
// touches zombie slices, never the units slice. Unit deaths happen after
// all zombie damage, so a unit killed this tick still dealt its damage
// (simultaneous resolution). Zero allocations per tick.
func (w *World) applyUnitCombat() {
	// 1. Zombie -> unit damage (ZombieDamagePerTick per adjacent zombie).
	for zi := range w.pos {
		u := w.zombieTarget[zi]
		if u < 0 || u >= len(w.unitPos) {
			continue
		}
		z, un := w.pos[zi], w.unitPos[u]
		if max(absI32(z.X-un.X), absI32(z.Y-un.Y)) <= 1 {
			w.unitHP[u] -= ZombieDamagePerTick
		}
	}
	// 2. Unit -> zombie damage (auto-defend, throughput-limited AND
	// target-spread: each unit attacks ONLY its nearest in-radius zombie
	// per tick, and units take DIFFERENT targets when the pile allows
	// (user request 2026-12-16: "make sure that my units take different
	// targets, so that the max number of kills per tick is reached").
	// Focus-all-on-one wastes nothing but idles the other units' damage;
	// distinct targets apply every unit's full damage stream with no
	// overkill overlap, maximising kills per tick. Nearest = Chebyshev;
	// ties break by lowest zombie index; claim order = unit index order.
	if len(w.combatClaim) < len(w.pos) {
		w.combatClaim = make([]bool, len(w.pos))
	}
	for i := range w.combatClaim {
		w.combatClaim[i] = false
	}
	for u := range w.unitPos {
		un := w.unitPos[u]
		best := -1
		bestD := int32(DefenseRadius) + 1
		for zi := range w.pos {
			if w.combatClaim[zi] {
				continue
			}
			z := w.pos[zi]
			d := max(absI32(z.X-un.X), absI32(z.Y-un.Y))
			if d <= DefenseRadius && d < bestD {
				bestD = d
				best = zi
			}
		}
		if best >= 0 {
			w.combatClaim[best] = true
			w.zombieHP[best] -= UnitDamagePerTick
		}
	}
	// 3. Deaths: zombies first (index order), then units (index order).
	for zi := 0; zi < len(w.pos); {
		if w.zombieHP[zi] <= 0 {
			w.killZombie(zi)
			continue
		}
		zi++
	}
	// killZombie shed zombie-state entries; keep the parallel target-state
	// slice in sync so the next tick's aggroPhase sees matching lengths.
	w.zombieTarget = w.zombieTarget[:len(w.pos)]
	for u := 0; u < len(w.unitPos); {
		if w.unitHP[u] <= 0 {
			w.killUnit(u)
			continue
		}
		u++
	}
}
