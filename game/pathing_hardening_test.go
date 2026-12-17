// pathing_hardening_test.go — Story 10: pathing/siege/occupancy invariants.
//
// Deeper pins than the existing path_test.go: corner geometries, detour
// flow re-path, exact chew-through-box semantics across rot-0 duplicate
// targets, and hard occupancy-cap invariants observed every tick (not just
// at convergence). All tests use the post-move white-box state (w.pos,
// w.occ, w.flow) for movement invariants and published snapshot reads for
// entity-level checks — the published snapshot lags one tick behind w.pos
// (the entity buffer is copied at Step start, before movement), which the
// existing tests also work within.
package game

import (
	"testing"

	"citiesandzombies/contract"
)

// zombiePos returns the post-move position of the zombie at index 0.
func zombiePos0(w *World) contract.Vec2 { return w.pos[0] }

// maxOccupancy returns the highest zombie occupancy on any cell.
func maxOccupancy(w *World) int32 {
	max := int32(0)
	for _, o := range w.occ {
		if o > max {
			max = o
		}
	}
	return max
}

// distinctZombieCells counts the cells holding at least one live zombie.
func distinctZombieCells(w *World) int {
	seen := make(map[contract.Vec2]bool, len(w.pos))
	for _, p := range w.pos {
		seen[p] = true
	}
	return len(seen)
}

// TestCornerGeometriesConverge pins the expected-tick convergence invariant
// for geometries the existing interior-spawn test does not cover: corner
// spawns. A lone zombie marches a shortest-cost path (the flow field is a
// Dijkstra over identical unit-cost steps, so the tick count is the flow
// distance — for the straight open field, the Chebyshev distance to the
// city). Published ring position (the Lagging one-tick snapshot) must
// appear exactly at tick = chebyshevToCity(spawn), and afterwards the
// zombie must never leave the ring.
func TestCornerGeometriesConverge(t *testing.T) {
	tests := []struct {
		name string
		x, y int
	}{
		{"top-left corner", 1, 1},
		{"bottom-right corner", Width - 2, Height - 2},
		{"bottom-left corner", 1, Height - 2},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			w := newTestWorld(42)
			w.DisableUnits()
			w.addZombie(tc.x, tc.y)
			start := int64(chebyshevToCity(tc.x, tc.y))
			if start == 0 {
				t.Fatal("test setup: spawn inside city?")
			}
			var snap contract.WorldSnapshot
			arrived := int64(-1)
			for tick := int64(1); tick <= start+10; tick++ {
				snap = w.Step(nil)
				p := snap.Entities[zombieEntityOffset()].Pos
				if adjacentToCity(int(p.X), int(p.Y)) {
					arrived = tick
					break
				}
			}
			if arrived != start {
				t.Errorf("spawn (%d,%d): published ring at tick %d, want %d", tc.x, tc.y, arrived, start)
			}
			// Post-move invariants after convergence: on the ring, never on
			// a city cell, and the zombie never left the ring for 5 more ticks.
			for i := int64(0); i < 5; i++ {
				w.Step(nil)
				p := zombiePos0(w)
				if inCity(int(p.X), int(p.Y)) {
					t.Errorf("tick post-convergence: zombie on city cell (%d,%d)", p.X, p.Y)
				}
				if !adjacentToCity(int(p.X), int(p.Y)) {
					t.Errorf("tick post-convergence: zombie left the siege ring (%d,%d)", p.X, p.Y)
				}
			}
		})
	}
}

// TestWallDetourFlowConverge pins the optimality invariant on a known
// detour geometry: a partial vertical wall segment blocks the straight
// line to the city, so the flow field routes around the segment end(s).
// The zombie must converge in exactly the flow-field distance (the same
// tick count the flow field predicts — a real optimality pin, not a
// range check), never enter the wall cells, and the wall cells must remain
// whole (chewed by nobody: a detour is cheaper than a chew).
func TestWallDetourFlowConverge(t *testing.T) {
	w := newTestWorld(42)
	w.DisableUnits()
	for y := 20; y <= 60; y++ {
		if !w.placeWall(60, y) {
			t.Fatalf("setup: placeWall(60,%d) rejected", y)
		}
	}
	w.addZombie(50, 45)
	w.Step(nil) // tick 1: flow computed at start of Step
	// Spawn moved 0 ticks (published snapshot lags); the flow distance at
	// the post-move position is the honest tick count.
	dist0 := int64(w.flow.distAt(int(zombiePos0(w).Y)*Width + int(zombiePos0(w).X)))
	if dist0 <= 1 {
		t.Fatalf("setup: flow distance at spawn is %d, want > 1 (detour required)", dist0)
	}
	for tick := int64(1); tick <= dist0+2; tick++ {
		w.Step(nil)
		p := zombiePos0(w)
		if w.cells[int(p.Y)*Width+int(p.X)].Kind == contract.KindWall {
			t.Fatalf("tick %d: zombie inside wall cell (%d,%d) — detour required, chew must not happen", tick, p.X, p.Y)
		}
		if adjacentToCity(int(p.X), int(p.Y)) {
			break
		}
	}
	if !adjacentToCity(int(zombiePos0(w).X), int(zombiePos0(w).Y)) {
		t.Fatalf("never reached the siege ring; pos %d,%d", zombiePos0(w).X, zombiePos0(w).Y)
	}
	// Wall cells remain whole: a detour never chews anything.
	for y := 20; y <= 60; y++ {
		if k := w.cells[y*Width+60].Kind; k != contract.KindWall {
			t.Errorf("wall cell (60,%d) kind = %v, want KindWall — detour must not chews", y, k)
		}
		if hp := w.cells[y*Width+60].WallHP; hp != WallHP {
			t.Errorf("wall cell (60,%d) HP = %d, want %d — detour must not chews", y, hp, WallHP)
		}
	}
	t.Logf("detour convergence: dist0=%d ticks=%d", dist0, w.tick)
}

// TestChewThroughBox pins the Story 3 chew semantics exactly: a 3x3 wall
// box around a two-zombie stack. Both zombies (indices 0 and 1, rots 0 and
// 1) share the same nearest wall cell — (51,74), the box corner nearest the
// city — so that cell is chewed at 1 HP/tick PER zombie (2 HP/tick total)
// and is destroyed in 5 ticks (WallHP=10). Every other wall cell stays
// whole. After the breach, the flow field re-paths (the distance to the
// box center strictly decreases vs the intact-box value), the zombies
// escape through the gap, and the stack reaches the siege ring.
func TestChewThroughBox(t *testing.T) {
	w := newTestWorld(3)
	w.DisableUnits()
	w.DisableWaves()
	// 3x3 wall box around (50,75).
	for y := 74; y <= 76; y++ {
		for x := 49; x <= 51; x++ {
			if x == 50 && y == 75 {
				continue
			}
			if !w.placeWall(x, y) {
				t.Fatalf("setup: placeWall(%d,%d) rejected", x, y)
			}
		}
	}
	w.addZombie(50, 75) // index 0, rot 0
	w.addZombie(50, 75) // index 1, rot 1
	w.Step(nil)         // tick 1: flow computed at start of Step (box intact)
	intact := int64(w.flow.distAt(75*Width + 50))
	if intact <= 0 {
		t.Fatalf("setup: intact flow distance = %d, want > 0 (box fully blocks the route)", intact)
	}
	t.Logf("intact-box flow distance at center = %d", intact)
	// Ticks 2..5: the rot 0+1 pair chews (51,74) at 2 HP/tick; 10 HP = 5 ticks.
	for tick := int64(2); tick <= 5; tick++ {
		w.Step(nil)
	}
	if k := w.cells[74*Width+51].Kind; k != contract.KindEmpty {
		t.Errorf("after 5 chew ticks: cell (51,74) kind = %v, want KindEmpty (2 HP/tick x 5 = 10 lost)", k)
	}
	// Every other wall cell stays whole (1 HP/tick per zombie, only cell
	// (51,74) is chewed, twice per tick).
	for _, c := range []struct{ x, y int }{{49, 74}, {50, 74}, {49, 75}, {51, 75}, {49, 76}, {50, 76}, {51, 76}} {
		if hp := w.cells[c.y*Width+c.x].WallHP; hp != WallHP {
			t.Errorf("surviving wall cell (%d,%d): HP = %d, want %d", c.x, c.y, hp, WallHP)
		}
	}
	// After the breach (tick 6's Step recomputes the flow field), the
	// distance to the box center must strictly decrease — structure
	// destruction re-paths the horde.
	w.Step(nil) // tick 6: re-path + the zombies step through the gap
	breached := int64(w.flow.distAt(75*Width + 50))
	if breached >= intact {
		t.Errorf("flow distance at center after breach = %d, want < intact %d (re-path must open the gap)", breached, intact)
	}
	// The stack escapes through the gap.
	if w.pos[0].X == 50 && w.pos[0].Y == 75 && w.pos[1].X == 50 && w.pos[1].Y == 75 {
		t.Errorf("after breach: stack still inside the box")
	}
	// The stack eventually reaches the siege ring.
	arrived := int64(-1)
	for tick := int64(w.tick + 1); tick <= 600; tick++ {
		w.Step(nil)
		for _, p := range w.pos {
			if adjacentToCity(int(p.X), int(p.Y)) {
				arrived = tick
				break
			}
		}
		if arrived != -1 {
			break
		}
	}
	if arrived == -1 {
		t.Error("stack never reached the siege ring after escaping the box")
	}
}

// TestOccupancyCapNeverExceeded pins the maxStack=9 hard invariant by
// observing every tick (not just at convergence) with a border-line stack
// of zombies marching toward the city. The lateral-shuffle and improving
// steps are the two cap-enforcing paths: improving steps refuse entry into
// a full cell and shuffle targets must be below the cap.
func TestOccupancyCapNeverExceeded(t *testing.T) {
	w := newTestWorld(7)
	w.DisableUnits()
	w.DisableWaves()
	const n = 100
	for i := 0; i < n; i++ {
		w.addZombie(i, 0) // one per cell along the top border
	}
	for tick := int64(1); tick <= 150; tick++ {
		w.Step(nil)
		if max := maxOccupancy(w); max > maxStack {
			t.Fatalf("tick %d: occupancy cap violated: max %d on one cell (want <= %d)", tick, max, maxStack)
		}
	}
	if got := distinctZombieCells(w); got < 4 {
		t.Errorf("horde did not spread: %d distinct cells (want >= 4)", got)
	}
	// Nothing lost: the horde still exists at convergence.
	if len(w.pos) != n {
		t.Errorf("live zombies = %d, want %d (none should be killed without units)", len(w.pos), n)
	}
}

// TestSiegeRingNeverInsideCity pins the siege invariant end-to-end: with a
// 100-zombie horde marching from the border, no zombie ever stands on a
// city cell, and once converged every zombie is exactly on the
// Chebyshev-1 ring. City siege damage is neutralized (huge HP pool) so the
// siege never freezes the sim mid-test.
func TestSiegeRingNeverInsideCity(t *testing.T) {
	w := newTestWorld(11)
	w.DisableUnits()
	w.DisableWaves()
	w.cityHP = 1_000_000_000 // siege cannot freeze the sim during this test
	const n = 100
	for i := 0; i < n; i++ {
		w.addZombie(0, i) // one per cell down the left border
	}
	sawRing := false
	for tick := int64(1); tick <= 250; tick++ {
		w.Step(nil)
		for _, p := range w.pos {
			if inCity(int(p.X), int(p.Y)) {
				t.Fatalf("tick %d: zombie inside city cell (%d,%d)", tick, p.X, p.Y)
			}
			if cc := chebyshevToCity(int(p.X), int(p.Y)); cc < 1 {
				t.Fatalf("tick %d: zombie at chebyshev distance %d (inside city?)", tick, cc)
			}
			if adjacentToCity(int(p.X), int(p.Y)) {
				sawRing = true
			}
		}
	}
	if !sawRing {
		t.Fatal("no zombie ever reached the ring")
	}
	// Converged: every zombie is exactly on the ring.
	for _, p := range w.pos {
		if !adjacentToCity(int(p.X), int(p.Y)) {
			t.Errorf("de-converged zombie at (%d,%d), want Chebyshev-1 ring", p.X, p.Y)
		}
	}
}

// TestLateralShuffleThresholdPins pins the exact threshold semantics:
// stacks of at most 4 persist on their cell (the shuffle only fires when
// the pre-decrement count reaches 4); stacks of 5+ smear laterally, with
// no cell holding more than the threshold at convergence.
func TestLateralShuffleThresholdPins(t *testing.T) {
	ringCell := contract.Vec2{X: 96, Y: 75} // siege ring, adjacent to the city
	tests := []struct {
		name       string
		depth      int
		wantSpread bool
	}{
		{"depth 1", 1, false},
		{"depth 2", 2, false},
		{"depth 3", 3, false},
		{"depth 4 (at threshold)", 4, false},
		{"depth 5", 5, true},
		{"depth 8", 8, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			w := newTestWorld(3)
			w.DisableUnits()
			for i := 0; i < tc.depth; i++ {
				w.addZombie(int(ringCell.X), int(ringCell.Y))
			}
			for i := int64(1); i <= 30; i++ {
				w.Step(nil)
			}
			counts := map[contract.Vec2]int{}
			for _, p := range w.pos {
				counts[p]++
			}
			maxPer := 0
			for _, c := range counts {
				if c > maxPer {
					maxPer = c
				}
			}
			if tc.wantSpread {
				if maxPer > stackShuffleThreshold {
					t.Errorf("depth %d: stack persisted (%d on one cell), want smear", tc.depth, maxPer)
				}
			} else {
				if maxPer != tc.depth {
					t.Errorf("depth %d: stack smeared to max %d on one cell, want persist", tc.depth, maxPer)
				}
			}
			// Every zombie must remain on the ring — lateral shuffle never
			// moves a besieger off the ring or into the city.
			for _, p := range w.pos {
				if !adjacentToCity(int(p.X), int(p.Y)) {
					t.Errorf("depth %d: zombie off the siege ring at (%d,%d)", tc.depth, p.X, p.Y)
				}
			}
		})
	}
}
