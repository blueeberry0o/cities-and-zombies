// Package game is the pure simulation: world state, waves, pathing,
// combat. It is the "server with a local keyboard" shape (DESIGN.md):
// it takes a tick's commands and returns the world.
//
// Guardrails (DESIGN.md §2, §4, §4b):
//   - Zero I/O: no printing, no files, no clock, no randomness source
//     other than the seeded math/rand owned by World.
//   - Deterministic: same seed + same command sequence -> same outputs.
//     No map iteration, no goroutine scheduling order in the hot path.
//   - No allocations in the hot loop: Step reuses pre-allocated buffers.
//     Zombie movement, cell sync and snapshot publishing allocate nothing
//     per tick; the flow-field Dijkstra allocates only on recompute, which
//     happens only when the grid mutates (wall placed/destroyed).
//
// Snapshot buffer strategy (ping-pong): cells and entities live in two
// alternating buffers. Tick t writes buffer t%2; the buffer written at t-1
// (referenced by the previous snapshot) is untouched during tick t and is
// rewritten at t+1. A published snapshot's buffers are therefore stable
// while it is newest and for one tick after; clients render the newest
// snapshot immediately and do not retain older ones across ticks (contract
// documents this reuse).
//
// Determinism audit (Story 9): clean. See game/determinism_test.go for the
// table-driven proof and this summary for the findings:
//   - No map iteration anywhere in non-test code (maps appear only in test
//     helpers); no clock reads, no time import (the sim advances by ticks
//     only); no goroutines, channels, mutexes or sort helpers anywhere
//     in package game.
//   - Randomness: one source, seeded per World in NewGame
//     (rand.New(rand.NewSource(seed))), consumed only by the wave
//     scheduler's edgeCell; never global, never seeded from the clock.
//   - Ordered processing: wave spawns (fire loop, spawn index order),
//     zombie movement (pos index order, fixed dirOrder tie-break rotated
//     by index), aggro decisions (pos index order), chase, unit movement
//     and placement (unit index order), tower fire (cell index order;
//     target scans in pos index order with strict-< ties -> lowest zombie
//     index), unit combat (zombie damage pass in index order; unit
//     targeting in unit index order with claim-based distinct targets;
//     deaths resolve in index order, zombies before units) — all
//     index/sequence based. The flow field is a binary Dijkstra heap keyed
//     on (dist<<32|cell): a total, deterministic order with lazy deletion.
//     The entity log is append-only and mirrored by per-kind cursors in
//     syncEntityViews; killZombie removes entries in place, preserving
//     survivor order.
//   - The mechanical half of this audit lives in
//     TestDeterminismSourceScan (static grep), TestDeterminismAudit +
//     TestSnapshotIdentityEveryTick + TestPerWorldRNGIsolated +
//     TestDifferentSeedsDiverge + TestCommandGenDeterminism (behavioral).
package game

import (
	"math"
	"math/rand"

	"citiesandzombies/contract"
)

// Compile-time assertion: *World satisfies the sim<->client contract.
var _ contract.Game = (*World)(nil)

// Grid dimensions (DESIGN.md: 200x150 cells, 1 cell = 1 pixel).
const (
	Width  = 200
	Height = 150

	// cityW, cityH size the initial city cluster rectangle.
	cityW = 7
	cityH = 5

	// WallHP is the hit points of a placed wall. Story 3 chew rule: each
	// zombie adjacent to a blocking wall removes 1 HP per tick, so a lone
	// zombie chews through in WallHP ticks. The same field carries tower
	// structure HP (Story 6) via CellState.WallHP.
	WallHP int32 = 10

	// TowerHP is the structure hit points of a placed tower. Same chew rule
	// as walls: each zombie chewing a tower removes 1 HP per tick, so a lone
	// zombie destroys it in TowerHP ticks. Tuned well above WallHP: towers
	// are durable firepower anchors, walls are cheap chewable screens.
	TowerHP int32 = 40

	// TowerRadius is the Chebyshev auto-attack radius of a tower: the
	// nearest in-radius zombie (ties break by lowest zombie index) takes
	// TowerDamagePerTick damage per tick.
	TowerRadius int32 = 12

	// TowerDamagePerTick is the damage ONE tower deals per tick to its single
	// nearest in-radius target (throughput-limited: one target per tower per
	// tick, same discipline as units). At ZombieHP = 30 a lone tower kills
	// exactly one zombie per ceil(30/6) = 5 ticks.
	TowerDamagePerTick int32 = 6

	// maxStack is the occupancy cap per cell for siege spreading: a stuck
	// zombie shuffles laterally toward a same-distance cell below the cap,
	// so a piled group spreads over many fields instead of one
	// (user change request 2026-12-15: "not 1 zombie per field but
	// multiple fields"). Raised 4 -> 9 (user change request 2026-12-16:
	// digits 1-9 read stack depth exactly).
	maxStack = 9

	// stackShuffleThreshold: lateral shuffle (the Story 3 spreading) fires
	// only when a cell holds at least this many (as seen pre-decrement), so
	// small stacks persist and read as depth digits on the ring while big
	// piles still smear along it (user change request 2026-12-16: "shuffle
	// only above a threshold").
	stackShuffleThreshold = 4
)

// World holds the simulation state. All mutable state lives in flat,
// pre-allocated slices; nothing in this package may hold I/O resources.
type World struct {
	// waveGrowth is the per-World wave-size growth factor (user request
	// 2026-12-16: float argument; default WaveGrowth = 1.2 for the current
	// EXPONENTIAL formula — waves.go; the 2.0 in DESIGN row 13 belonged to
	// the superseded linear formula; override via SetWaveGrowth).
	waveGrowth float64
	// numUnits is the per-World starting-army size (Story 5 finite army;
	// default InitialUnits = 4; override via SetNumUnits — curriculum
	// knob, DESIGN row 69, request CNZ-TRAINER-001 APPROVED 2026-12-17).
	numUnits int
	// waveInterval is the per-World tick interval between waves (user request
	// 2026-12-16: a startup argument, default WaveInterval = 100; override
	// via SetWaveInterval).
	waveInterval int64
	// scoreWeight is the per-World score-formula scale (Story 8: default
	// ScoreWeight = 1.0; override via SetScoreWeight, mirroring the
	// waveGrowth pattern — one tunable constant per curve). Values <= 0
	// clamp to 0 (handled in SetScoreWeight, so the score can never go
	// negative).
	scoreWeight float64
	// combatClaim marks zombies already claimed as a unit's target this
	// tick so units take DIFFERENT targets when the pile allows (user
	// request 2026-12-16: max kills per tick). Reused in place, no per-tick
	// allocation once grown.
	combatClaim []bool
	// towerBest accumulates per-zombie damage from towers this tick
	// (Story 6): every tower adds TowerDamagePerTick to its single
	// nearest in-radius target, so several towers may focus one zombie.
	// Reused in place, no per-tick allocation once grown (same shape as
	// combatClaim).
	towerBest []int32
	// cellBufs/entBufs are the ping-pong snapshot buffers (see package doc).
	// entLog is the append-only entity source of truth; each tick copies it
	// into the working buffer so published snapshots stay stable per contract.
	entLog   []contract.EntityView
	cellBufs [2][]contract.CellState
	entBufs  [2][]contract.EntityView
	// cells/entities point at the buffer written by the current tick.
	cells    []contract.CellState
	entities []contract.EntityView
	// pos holds zombie grid positions in spawn order (index order = the
	// deterministic processing order for movement).
	pos []contract.Vec2
	// occ counts zombies per cell (row-major). Movement tie-breaks toward
	// less-crowded cells and stuck zombies shuffle laterally toward emptier
	// ones, so a siege spreads over many cells instead of piling on one
	// (user change request 2026-12-15). Flat slice: no maps in the hot path.
	occ []int32
	// rng is the simulation's only randomness source, seeded by NewGame.
	rng *rand.Rand
	// waves is the Story 2 wave clock (count, timing, HUD fields).
	waves waveScheduler
	// nextID hands out stable entity IDs; the city cluster primes it and
	// zombie waves continue the sequence.
	nextID int64
	// flow is the Story 3 distance field from the city cluster.
	flow flowField
	// dirty marks that the grid mutated and the flow field must be rebuilt
	// at the next Step.
	dirty bool
	tick  int64
	// cityHP is the Story 4 single city HP pool (see combat.go). It starts
	// at CityMaxHP0, is drained by besieging zombies, clamped at 0, and
	// latches gameOver once it hits 0.
	cityHP int64
	// gameOver freezes the simulation once latched: no waves, no movement,
	// Step returns the frozen state.
	gameOver bool
	// kills counts zombie deaths. Story 5 increments it via World.killZombie
	// (combat.go hook) when auto-defend damage drops a zombie to 0 HP.
	kills int64
	// resources is the Story 7 kill-bounty pool: it starts at 0 (no launch
	// capital — the pool is earned exclusively by kills) and is credited
	// by killZombie via KillBounty. Exposed as WorldSnapshot.Resources.
	resources int64
	// zombieIDs[i] is the entity ID of the zombie at pos[i] (parallel
	// slices). killZombie keeps them in sync; Story 5 reads them when
	// auto-defend kills zombies.
	zombieIDs []int64
	// zombieHP[i] is the hit points of the zombie at pos[i] (parallel
	// slice). Story 5: auto-defend damage accumulates here; a zombie at
	// <= 0 dies via killZombie in the same tick.
	zombieHP []int32
	// zombieTarget[i] is the Story 5 aggro target state for the zombie at
	// pos[i]: index of the hunted unit in unitPos, or -1 when the zombie
	// besieges the city. Plain data, recomputed every tick by aggroPhase
	// (Aggro-Memory-Readiness: target state is data, decision is one pure
	// function; a future memory feature adds a field here, not a redesign).
	zombieTarget []int
	// Story 5 unit state: parallel slices in unit index order, which IS
	// the deterministic processing order (acceptance criterion 5). Units
	// are finite: killUnit removes the entry permanently (no respawn until
	// an economy story says otherwise).
	unitPos  []contract.Vec2
	unitHP   []int32
	unitDest []contract.Vec2
	unitIDs  []int64
	unitOcc  []int32 // KindUnit cell stamps (row-major), same rule as occ
}

// NewGame constructs the initial world deterministically from seed.
// The seed drives all future randomness (wave spawn placement); the
// city cluster itself is fixed near the grid center for now.
func NewGame(seed int64) *World {
	w := &World{
		cellBufs: [2][]contract.CellState{
			make([]contract.CellState, Width*Height),
			make([]contract.CellState, Width*Height),
		},
		waveGrowth:   WaveGrowth,
		numUnits:     InitialUnits,
		waveInterval: WaveInterval,
		scoreWeight:  ScoreWeight,
		entBufs: [2][]contract.EntityView{
			make([]contract.EntityView, 0, cityW*cityH),
			make([]contract.EntityView, 0, cityW*cityH),
		},
		pos:       make([]contract.Vec2, 0, 1024),
		zombieIDs: make([]int64, 0, 1024),
		zombieHP:  make([]int32, 0, 1024),
		unitPos:   make([]contract.Vec2, 0, InitialUnits),
		unitHP:    make([]int32, 0, InitialUnits),
		unitDest:  make([]contract.Vec2, 0, InitialUnits),
		unitIDs:   make([]int64, 0, InitialUnits),
		unitOcc:   make([]int32, Width*Height),
		occ:       make([]int32, Width*Height),
		entLog:    make([]contract.EntityView, 0, cityW*cityH),
		rng:       rand.New(rand.NewSource(seed)),
		flow:      newFlowField(),
	}
	w.cells = w.cellBufs[0]
	w.entities = w.entBufs[0]
	w.waves.nextWaveTick = w.waveInterval // Wave 1 lands at tick waveInterval.
	w.cityHP = CityMaxHP0                 // Story 4: the city pool starts full.
	w.dirty = true                        // first Step rebuilds the flow field from the city.
	w.placeCityCluster()
	w.buildEntities()
	w.placeInitialUnits() // Story 5: the finite starting army, adjacent to the city.
	return w
}

// placeCityCluster stamps one filled cityW x cityH rectangle of
// KindCity cells centered on the grid.
func (w *World) placeCityCluster() {
	x0 := Width/2 - cityW/2
	y0 := Height/2 - cityH/2
	for y := y0; y < y0+cityH; y++ {
		for x := x0; x < x0+cityW; x++ {
			c := &w.cells[y*Width+x]
			c.Kind = contract.KindCity
			c.IsCity = true
		}
	}
}

// buildEntities produces the snapshot's entity projection. Story 1
// publishes one EntityView per city-cluster cell, row-major within the
// cluster, with stable IDs starting at 1. HP/MaxHP are placeholders
// (1/1); real city HP belongs to Story 4.
func (w *World) buildEntities() {
	for y := Height/2 - cityH/2; y < Height/2-cityH/2+cityH; y++ {
		for x := Width/2 - cityW/2; x < Width/2-cityW/2+cityW; x++ {
			w.nextID++
			w.entLog = append(w.entLog, contract.EntityView{
				ID:    w.nextID,
				Kind:  contract.KindCity,
				Pos:   contract.Vec2{X: int32(x), Y: int32(y)},
				HP:    1,
				MaxHP: 1,
			})
		}
	}
}

// addZombie records a new zombie at (x, y): position entry plus entity
// view. The cell-layer KindZombie stamp is maintained by the movement
// phase each tick, not here.
func (w *World) addZombie(x, y int) {
	w.pos = append(w.pos, contract.Vec2{X: int32(x), Y: int32(y)})
	w.occ[y*Width+x]++
	// Story 5: zombies have HP; auto-defend damage accumulates in the
	// parallel zombieHP slice and a zombie at <= 0 dies via killZombie.
	w.zombieHP = append(w.zombieHP, ZombieHP)
	// aliveZombies counts live zombies: every spawn adds one (waves and
	// test hooks alike); killZombie removes one.
	w.waves.aliveZombies++
	w.nextID++
	w.zombieIDs = append(w.zombieIDs, w.nextID)
	w.entLog = append(w.entLog, contract.EntityView{
		ID:    w.nextID,
		Kind:  contract.KindZombie,
		Pos:   contract.Vec2{X: int32(x), Y: int32(y)},
		HP:    0,
		MaxHP: 0,
	})
}

// placeWall implements the CmdBuild command: a wall cell may only replace
// empty ground. Returns false when the placement is rejected (out of bounds,
// occupied, or the kill-bounty pool is short of contract.WallCost — Story 7).
// Placement spends contract.WallCost immediately, marks the flow field
// dirty, and is a silent no-op when rejected (same pattern as removeStructure).
func (w *World) placeWall(x, y int) bool {
	if x < 0 || x >= Width || y < 0 || y >= Height {
		return false
	}
	i := y*Width + x
	if w.cells[i].Kind != contract.KindEmpty {
		return false
	}
	if w.resources < contract.WallCost {
		return false
	}
	w.resources -= contract.WallCost
	w.cells[i].Kind = contract.KindWall
	w.cells[i].WallHP = WallHP
	w.dirty = true
	return true
}

// placeTower implements the CmdBuildTower command: a tower cell may only
// replace empty ground (same validation as placeWall). Returns false when
// the placement is rejected (out of bounds, occupied, or the kill-bounty
// pool is short of contract.TowerCost — Story 7). The structure HP lives in
// the CellState.WallHP field (shared with walls); placement marks the flow
// field dirty so the next tick's pathing treats the tower as blocking.
// Placement spends contract.TowerCost immediately and is a silent no-op
// when rejected (same pattern as removeStructure).
func (w *World) placeTower(x, y int) bool {
	if x < 0 || x >= Width || y < 0 || y >= Height {
		return false
	}
	i := y*Width + x
	if w.cells[i].Kind != contract.KindEmpty {
		return false
	}
	if w.resources < contract.TowerCost {
		return false
	}
	w.resources -= contract.TowerCost
	w.cells[i].Kind = contract.KindTower
	w.cells[i].WallHP = TowerHP
	w.dirty = true
	return true
}

// isBlocking reports whether cell i holds a structure zombies cannot enter
// (wall or tower) and must therefore chew through when it is the best step.
func (w *World) isBlocking(i int) bool {
	k := w.cells[i].Kind
	return k == contract.KindWall || k == contract.KindTower
}

// removeStructure implements the CmdDemolish command (Story 6 demolish):
// it removes a PLAYER-built structure — a wall or a tower — at (x, y),
// resetting the cell to empty ground and marking the flow field dirty so
// the next tick re-paths (same rule as a structure being chewed away).
// Only wall/tower cells are removable: city cells (and any other cell —
// empty ground, zombies, units, unknown kinds) are untouched no-ops.
// Demolish REFUNDS NOTHING (Story 7, documented choice): a structure is a
// one-time purchase, so the spend stays spent and the pool is untouched.
// Returns true when a structure was actually removed.
func (w *World) removeStructure(x, y int) bool {
	if x < 0 || x >= Width || y < 0 || y >= Height {
		return false
	}
	i := y*Width + x
	if w.cells[i].Kind != contract.KindWall && w.cells[i].Kind != contract.KindTower {
		return false
	}
	w.cells[i] = contract.CellState{}
	w.dirty = true
	return true
}

// chew applies the Story 3 chew rule (extended by Story 6 to towers): a
// zombie whose best step is a blocking structure removes 1 HP from that
// structure per tick; at 0 the structure becomes empty ground and the flow
// field is marked dirty for the next tick, so the horde re-paths through
// the gap.
func (w *World) chew(v contract.Vec2) {
	i := int(v.Y)*Width + int(v.X)
	c := &w.cells[i]
	if c.Kind != contract.KindWall && c.Kind != contract.KindTower {
		return
	}
	c.WallHP--
	if c.WallHP <= 0 {
		*c = contract.CellState{}
		w.dirty = true
	}
}

// stepOne returns where the zombie at cur moves this tick. Two rules:
//  1. Improving step: the 8-directional neighbor with the lowest flow
//     distance, when that distance improves on cur. Ties break toward the
//     less-crowded cell (fixed dirOrder order after occupancy), so marching
//     columns also spread a little. A wall as best neighbor is chewed, not
//     entered.
//  2. Stuck shuffle: when no neighbor improves (the zombie is besieging),
//     move laterally to a same-distance, less-crowded cell so sieges spread
//     over many cells instead of piling on one. No shuffle when cur is
//     already as empty as its same-distance neighbors (equilibrium: even
//     ring coverage, no oscillation).
func (w *World) stepOne(cur contract.Vec2, rot int) contract.Vec2 {
	d := w.flow.distAt(int(cur.Y)*Width + int(cur.X))
	if d == flowINF || d == 0 {
		return cur
	}
	// Two deterministic rules, both occupancy-aware so stacked groups
	// spread over multiple fields (change request 2026-12-15):
	//  1. Improving step: neighbor with lowest flow distance AND occupancy
	//     below maxStack. Ties break by rotation order (rot), so each
	//     zombie in a group prefers a different direction.
	//  2. Lateral shuffle when no improving step is available below the
	//     cap (the zombie is stuck besieging or its path is capped):
	//     move to a same-distance, below-cap, least-occupied neighbor
	//     (rotation tie-break). This spreads sieges over many fields.
	best := cur
	bestD := d
	bestWall := false
	improved := false
	shBest := cur
	shOcc := int32(maxStack)
	shFound := false
	for k := 0; k < len(dirOrder); k++ {
		dir := dirOrder[(rot+k)%len(dirOrder)]
		nx, ny := int(cur.X)+dir[0], int(cur.Y)+dir[1]
		if nx < 0 || nx >= Width || ny < 0 || ny >= Height {
			continue
		}
		// Siege semantics (playtest 2026-12-15): zombies stop ADJACENT to
		// the city, never on top of it. City cells are the target, not the
		// footing: entering them made zombies vanish into the city stamp.
		if w.cells[ny*Width+nx].IsCity {
			continue
		}
		ni := ny*Width + nx
		nd := w.flow.distAt(ni)
		isWall := w.isBlocking(ni)
		if nd < bestD && w.occ[ni] < maxStack {
			bestD = nd
			best = contract.Vec2{X: int32(nx), Y: int32(ny)}
			bestWall = isWall
			improved = true
		}
		if nd == d && !isWall && w.occ[ni] < maxStack && w.occ[ni] < shOcc && w.occ[int(cur.Y)*Width+int(cur.X)] >= stackShuffleThreshold {
			shBest = contract.Vec2{X: int32(nx), Y: int32(ny)}
			shOcc = w.occ[ni]
			shFound = true
		}
	}
	if improved {
		if bestWall {
			w.chew(best)
			return cur
		}
		return best
	}
	if shFound {
		return shBest
	}
	return cur
}

// moveZombies applies one step per zombie in index order, keeping the
// cell-layer KindZombie stamps and the occupancy counts in sync inline:
// occupancy is updated as each zombie moves, so later zombies in the same
// tick see the true running occupancy and a stacked group spreads instead
// of oscillating. Zero allocations per tick.
func (w *World) moveZombies() {
	if len(w.pos) == 0 {
		return
	}
	for i := range w.pos {
		if i < len(w.zombieTarget) && w.zombieTarget[i] >= 0 {
			// Aggroed zombies hunt their target unit (chase phase); they do
			// not march on the city while a unit is in aggro range.
			continue
		}
		o := w.pos[i]
		oi := int(o.Y)*Width + int(o.X)
		w.occ[oi]--
		// Only clear the stamp when the last zombie leaves the cell: with
		// stacking, a later zombie's stale old-position must not wipe a
		// stamp another zombie just placed on the same cell.
		if w.occ[oi] == 0 && w.cells[oi].Kind == contract.KindZombie && !w.cells[oi].IsCity {
			w.cells[oi].Kind = contract.KindEmpty
		}
		n := w.stepOne(o, i%len(dirOrder))
		w.pos[i] = n
		ni := int(n.Y)*Width + int(n.X)
		w.occ[ni]++
		// Only stamp empty ground: structure cells (wall, tower) keep their
		// Kind while a zombie occupies them, so the structure survives a
		// zombie standing on (or marching through) its cell. Story 6.
		if w.cells[ni].Kind == contract.KindEmpty {
			w.cells[ni].Kind = contract.KindZombie
		}
	}
}

// Step advances the simulation exactly one tick and returns the resulting
// snapshot. Order within a tick: freeze check -> commands (walls, towers,
// demolish, group move-to) -> flow-field rebuild when dirty -> wave
// spawns -> zombie movement (flow-field march) -> aggro decisions -> aggro
// chase -> unit movement -> city siege + unit combat -> entity-view sync ->
// snapshot publish. Commands other than CmdBuild/CmdBuildTower/CmdDemolish/
// CmdMoveTo are ignored (Story 6 wires tower placement, Story 6 demolish
// wires structure removal).
func (w *World) Step(cmds []contract.Command) contract.WorldSnapshot {
	// Story 4 game-over freeze: once the city pool hits 0 the simulation
	// stops — no waves, no movement, no damage. Step keeps returning the
	// frozen state (Tick included) for the rest of the session.
	if w.gameOver {
		return w.snapshot()
	}
	w.tick++
	p := w.tick % 2
	// Ping-pong: the working buffer starts as an exact copy of last tick's
	// published state, so the buffer a previous snapshot references is never
	// written during this tick (contract's one-tick stability guarantee).
	copy(w.cellBufs[p], w.cellBufs[1-p])
	w.cells = w.cellBufs[p]

	for _, c := range cmds {
		switch {
		case c.Type == contract.CmdBuild:
			w.placeWall(int(c.Target.X), int(c.Target.Y))
		case c.Type == contract.CmdBuildTower:
			w.placeTower(int(c.Target.X), int(c.Target.Y))
		case c.Type == contract.CmdDemolish:
			w.removeStructure(int(c.Target.X), int(c.Target.Y))
		case c.Type == contract.CmdMoveTo && c.Entity == 0:
			// Story 5 group command: every unit receives the destination.
			w.setUnitDestinations(c.Target)
		case c.Type == contract.CmdMoveTo && c.Entity != 0:
			// Story 5 per-unit command (user request): only the unit
			// with this stable ID moves.
			w.setUnitDestination(c.Entity, c.Target)
		}
	}
	if w.dirty {
		w.flow.recompute(w.cells)
		w.dirty = false
	}
	w.waves.fire(w.tick, w)
	// Entity view is rebuilt from the append-only log AFTER this tick's
	// spawns: the log is the source of truth, the ping-pong buffers are
	// published projections of it.
	if cap(w.entBufs[p]) < len(w.entLog) {
		w.entBufs[p] = make([]contract.EntityView, 0, len(w.entLog)*2+cityW*cityH)
	}
	w.entBufs[p] = w.entBufs[p][:len(w.entLog)]
	copy(w.entBufs[p], w.entLog)
	w.entities = w.entBufs[p]
	// Story 5 phases: aggro decisions are computed FIRST (tick-start state,
	// decide-vs-act separation); the flow march then skips aggroed zombies
	// (they hunt units, they do not march on the city), and the chase, unit
	// movement and combat phases follow in index order.
	w.aggroPhase()
	w.moveZombies()
	w.chaseAggroedZombies()
	w.moveUnits()
	w.applyCitySiege()
	w.applyTowerFire()
	w.applyUnitCombat()
	w.syncEntityViews()
	return w.snapshot()
}

// syncEntityViews refreshes the live positions/HP of moving entities in the
// append-only entity log (the source of truth the ping-pong buffers are
// published projections of). Log order is city cells, then units, then
// zombies (construction order), so a single pass with per-kind cursors
// maps log entries onto the parallel state slices. Zero allocations.
func (w *World) syncEntityViews() {
	ui, zi := 0, 0
	for j := range w.entLog {
		switch w.entLog[j].Kind {
		case contract.KindUnit:
			if ui < len(w.unitPos) {
				w.entLog[j].Pos = w.unitPos[ui]
				w.entLog[j].HP = w.unitHP[ui]
				ui++
			}
		case contract.KindZombie:
			if zi < len(w.pos) {
				w.entLog[j].Pos = w.pos[zi]
				zi++
			}
		}
	}
}

// snapshot assembles the WorldSnapshot for the current tick. Score is the
// Story 8 formula (see score.go): floor(ScoreWeight * (ScorePerWave*waves +
// ScorePerKill*kills + ScoreAliveBonus*citiesAlive)) — a pure function of
// ordered sim state, deterministic per run. Kills is the zombie-death
// counter, incremented by killZombie (combat.go) when Story 5+ combat
// kills zombies. Resources is the Story 7 kill-bounty pool.
func (w *World) snapshot() contract.WorldSnapshot {
	return contract.WorldSnapshot{
		Tick:         w.tick,
		Width:        Width,
		Height:       Height,
		Cells:        w.cells,
		Entities:     w.entities,
		Resources:    w.resources,
		Score:        w.score(),
		Wave:         w.waves.wave,
		AliveZombies: w.waves.aliveZombies,
		CityHP:       w.cityHP,
		CityMaxHP:    CityMaxHP0,
		Kills:        w.kills,
		GameOver:     w.gameOver,
	}
}

// Snapshot returns the current tick's published WorldSnapshot, the same
// value a Step call hands back. The snapshot aliases the internal ping-pong
// buffers: it is stable while it is the newest and for one tick after, so
// consumers must not retain it across ticks (see package doc). This export
// exists for the Story 11 episode loop (game/episode.go) and the farm seam.
func (w *World) Snapshot() contract.WorldSnapshot {
	return w.snapshot()
}

// DisableWaves stops the wave clock permanently (test hook: combat-rate
// tests need a closed world where only injected zombies deal damage).
func (w *World) DisableWaves() { w.waves.nextWaveTick = math.MaxInt64 }

// DisableUnits removes the player units permanently (test hook: Story 4
// semantics tests — exact siege damage rates, "Kills stays 0" — need a
// world where nothing kills zombies). Mirrors DisableWaves; not used by
// the simulation itself.
func (w *World) DisableUnits() {
	for i := range w.unitPos {
		w.stampUnitCell(int(w.unitPos[i].X), int(w.unitPos[i].Y), -1)
	}
	w.unitPos = w.unitPos[:0]
	w.unitHP = w.unitHP[:0]
	w.unitDest = w.unitDest[:0]
	w.unitIDs = w.unitIDs[:0]
	// Tombstone the unit entity views from the append-only log.
	for j := 0; j < len(w.entLog); {
		if w.entLog[j].Kind == contract.KindUnit {
			w.entLog = append(w.entLog[:j], w.entLog[j+1:]...)
			continue
		}
		j++
	}
}
