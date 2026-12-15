// path_test.go — Story 3: flow-field pathing, zombie movement, wall chewing.
package game

import (
	"testing"
	"time"

	"citiesandzombies/contract"
)

// cityRect bounds of the initial city cluster (centered rectangle).
var cityRect = struct{ x0, y0, x1, y1 int }{
	Width/2 - cityW/2, Height/2 - cityH/2,
	Width/2 - cityW/2 + cityW - 1, Height/2 - cityH/2 + cityH - 1,
}

// chebyshevToCity returns the 8-directional step distance from (x, y) to the
// nearest city cell: the Chebyshev distance to the city rectangle.
func chebyshevToCity(x, y int) int {
	dx := 0
	if x < cityRect.x0 {
		dx = cityRect.x0 - x
	} else if x > cityRect.x1 {
		dx = x - cityRect.x1
	}
	dy := 0
	if y < cityRect.y0 {
		dy = cityRect.y0 - y
	} else if y > cityRect.y1 {
		dy = y - cityRect.y1
	}
	if dx > dy {
		return dx
	}
	return dy
}

func inCity(x, y int) bool {
	return x >= cityRect.x0 && x <= cityRect.x1 && y >= cityRect.y0 && y <= cityRect.y1
}

// adjacentToCity reports Chebyshev distance 1: the siege ring where zombies
// stop (playtest 2026-12-15: city cells are the target, not the footing).
func adjacentToCity(x, y int) bool {
	return chebyshevToCity(x, y) == 1
}

// TestOpenFieldConvergence: a lone zombie spawned at a known cell reaches the
// city in exactly the Chebyshev step distance (1 step per tick, 8-directional).
func TestOpenFieldConvergence(t *testing.T) {
	for _, seed := range []int64{1, 42, 7} {
		w := NewGame(seed)
		// Spawn one zombie at a fixed interior-empty cell far from the city.
		w.addZombie(5, 5)
		start := int64(chebyshevToCity(5, 5))
		if start == 0 {
			t.Fatal("test setup: spawn cell inside city?")
		}
		var snap contract.WorldSnapshot
		arrived := int64(-1)
		for tick := int64(1); tick <= start+10; tick++ {
			snap = w.Step(nil)
			if adjacentToCity(int(snap.Entities[cityW*cityH].Pos.X), int(snap.Entities[cityW*cityH].Pos.Y)) {
				arrived = tick
				break
			}
		}
		if arrived != start-1 {
			t.Errorf("seed %d: zombie reached the siege ring at tick %d, want %d (Chebyshev distance - 1)", seed, arrived, start-1)
		}
		// Once besieging, the zombie stays adjacent.
		for i := int64(0); i < 5; i++ {
			snap = w.Step(nil)
		}
		if !adjacentToCity(int(snap.Entities[cityW*cityH].Pos.X), int(snap.Entities[cityW*cityH].Pos.Y)) {
			t.Errorf("seed %d: zombie left the siege ring", seed)
		}
	}
}

// TestWallChew: a zombie enclosed by a wall box chews through at exactly
// 1 HP per tick (one zombie), then paths in over the open field.
func TestWallChew(t *testing.T) {
	w := NewGame(3)
	// 3x3 wall box around (50,75); zombie inside at the center.
	for y := 74; y <= 76; y++ {
		for x := 49; x <= 51; x++ {
			if x == 50 && y == 75 {
				continue
			}
			if !w.placeWall(x, y) {
				t.Fatalf("placeWall(%d,%d) rejected", x, y)
			}
		}
	}
	w.addZombie(50, 75)
	// Chew rule: 1 HP per tick per adjacent zombie; WallHP=10 → box breached
	// at tick 10; zombie steps through at tick 11 (flow recomputed that tick).
	var snap contract.WorldSnapshot
	for tick := int64(1); tick <= 10; tick++ {
		snap = w.Step(nil)
	}
	// Exactly one wall cell should be gone (the one being chewed); the rest
	// of the box still stands.
	gone := 0
	for y := 74; y <= 76; y++ {
		for x := 49; x <= 51; x++ {
			if snap.Cells[y*Width+x].Kind == contract.KindEmpty {
				gone++
			}
		}
	}
	if gone != 1 {
		t.Errorf("after 10 chew ticks: %d wall cells gone, want 1", gone)
	}
	// The zombie escapes and reaches the city within the Chebyshev distance
	// from the breach plus slack for routing around the remaining box.
	arrived := int64(-1)
	for tick := int64(11); tick <= 300; tick++ {
		snap = w.Step(nil)
		if adjacentToCity(int(snap.Entities[cityW*cityH].Pos.X), int(snap.Entities[cityW*cityH].Pos.Y)) {
			arrived = tick
			break
		}
	}
	if arrived == -1 {
		t.Fatal("zombie never reached the city after chewing the box")
	}
	t.Logf("zombie breached the box and reached the city at tick %d", arrived)
}

// TestSiegeSpreading: zombies spawned stacked on one cell spread across
// many cells once besieging (user change request 2026-12-15: "not 1 zombie
// per field but multiple fields"). Occupancy-aware movement shuffles stuck
// zombies laterally toward emptier same-distance cells.
func TestSiegeSpreading(t *testing.T) {
	w := NewGame(9)
	const n = 40
	for i := 0; i < n; i++ {
		w.addZombie(5, 5)
	}
	for i := int64(1); i <= 200; i++ {
		w.Step(nil)
	}
	counts := make(map[contract.Vec2]int)
	for _, e := range w.entities[cityW*cityH:] {
		counts[e.Pos]++
	}
	distinct, maxPer := 0, 0
	for _, c := range counts {
		distinct++
		if c > maxPer {
			maxPer = c
		}
	}
	t.Logf("siege spread: %d zombies over %d cells (max %d per cell)", n, distinct, maxPer)
	if distinct < 10 {
		t.Errorf("siege did not spread: %d zombies on %d cells (want >= 10)", n, distinct)
	}
	if maxPer > 4 {
		t.Errorf("siege piled: max %d zombies on one cell (want <= 4)", maxPer)
	}
}

// TestMovementBudget1k: with 1,000+ zombies moving, a tick must stay far
// inside the 10 tps budget, and steady (non-wave) ticks must not allocate.
func TestMovementBudget1k(t *testing.T) {
	w := NewGame(5)
	// Wave growth 2.0: cumulative zombies after N waves = N^2 + 2N; N=31
	// gives 1,023 >= 1,000 at tick 3,100.
	for i := int64(1); i <= 3100; i++ {
		w.Step(nil)
	}
	if w.waves.aliveZombies < 1000 {
		t.Fatalf("setup: aliveZombies = %d, want >= 1000", w.waves.aliveZombies)
	}
	// Time 500 consecutive ticks (includes wave ticks; still must be fast).
	start := time.Now()
	for i := 0; i < 500; i++ {
		w.Step(nil)
	}
	elapsed := time.Since(start)
	nsPerTick := elapsed.Nanoseconds() / 500
	tps := 500.0 / elapsed.Seconds()
	t.Logf("1k+ zombies: %d ns/tick (%.0f ticks/sec)", nsPerTick, tps)
	if nsPerTick > 500_000 { // 0.5 ms/tick => 2,000 tps, 200x the budget
		t.Fatalf("movement budget blown: %d ns/tick", nsPerTick)
	}
	// Steady ticks allocate nothing: measure in a window between wave ticks.
	w2 := NewGame(5)
	for i := int64(1); i <= 3101; i++ {
		w2.Step(nil)
	}
	allocs := testing.AllocsPerRun(98, func() { w2.Step(nil) })
	if allocs != 0 {
		t.Fatalf("steady ticks allocate: %v allocs/op, want 0", allocs)
	}
}

// BenchmarkMovement1k reports per-tick cost with 1k+ zombies (Story 3 bench
// harness; the [CLIENT] cmd/bench harness in Story 9 reuses this measurement).
func BenchmarkMovement1k(b *testing.B) {
	w := NewGame(5)
	for i := int64(1); i <= 3100; i++ {
		w.Step(nil)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		w.Step(nil)
	}
}

// TestDeterminismMovement: same seed → identical zombie positions for 500
// ticks; different seeds diverge.
func TestDeterminismMovement(t *testing.T) {
	a, b := NewGame(2024), NewGame(2024)
	c := NewGame(2025)
	for i := int64(1); i <= 500; i++ {
		sa := a.Step(nil)
		sb := b.Step(nil)
		if len(sa.Entities) != len(sb.Entities) {
			t.Fatalf("tick %d: entity counts differ", i)
		}
		for j := range sa.Entities {
			if sa.Entities[j] != sb.Entities[j] {
				t.Fatalf("tick %d: entity %d differs between same-seed worlds", i, j)
			}
		}
	}
	diverged := false
	a2 := NewGame(2024)
	for i := int64(1); i <= 500 && !diverged; i++ {
		sa := a2.Step(nil)
		sc := c.Step(nil)
		for j := range sa.Entities {
			if sa.Entities[j].Pos != sc.Entities[j].Pos {
				diverged = true
				break
			}
		}
	}
	if !diverged {
		t.Fatal("different seeds produced identical zombie positions; movement rng not wired")
	}
}
