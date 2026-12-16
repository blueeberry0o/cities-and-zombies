// path.go — Story 3: BFS/Dijkstra flow-field for zombie pathing.
//
// The flow-field is a multi-source Dijkstra over the 200x150 grid with an
// 8-directional neighborhood. City cells are sources (distance 0). Stepping
// into an empty or city cell costs 1; stepping into a blocking structure
// cell (wall, or tower since Story 6) costs
// wallStepCost, so zombies path AROUND structures when a cheaper non-wall
// route exists and chew through when enclosed (chew rule lives in world.go).
//
// Recompute policy: the field is recomputed only when the grid mutates in a
// way that changes distances (structure placed/destroyed). That is a rare
// event (player-driven), so allocations inside recompute are acceptable and
// documented; the per-tick hot loop (zombie movement) only READS the field
// and allocates nothing.
package game

import (
	"math"

	"citiesandzombies/contract"
)

// wallStepCost is the flow-field cost of entering a wall or tower cell
// (Story 6: towers block zombie movement exactly like walls). High enough
// that zombies prefer any non-wall detour, low enough that Dijkstra still
// routes through walls when enclosed (they chew instead of walking).
const wallStepCost int32 = 100

// flowINF marks cells with no known distance (unreachable).
const flowINF int32 = math.MaxInt32

// dirOrder is the fixed 8-directional neighborhood order used for both
// relaxation and zombie tie-breaking, so behavior is deterministic.
var dirOrder = [8][2]int{
	{0, -1}, {1, -1}, {1, 0}, {1, 1},
	{0, 1}, {-1, 1}, {-1, 0}, {-1, -1},
}

// flowField holds the distance-per-cell layer and the Dijkstra heap.
type flowField struct {
	dist []int32
	// heap holds encoded (dist<<32 | cell) uint64 keys, binary-heap ordered,
	// with lazy deletion (stale entries skipped on pop).
	heap []uint64
}

func newFlowField() flowField {
	f := flowField{
		dist: make([]int32, Width*Height),
		heap: make([]uint64, 0, Width*Height),
	}
	for i := range f.dist {
		f.dist[i] = flowINF
	}
	return f
}

// distAt returns the flow distance of cell i (flowINF when unreachable).
func (f *flowField) distAt(i int) int32 { return f.dist[i] }

// push maintains the binary heap (min-heap on encoded key).
func (f *flowField) push(key uint64) {
	f.heap = append(f.heap, key)
	i := len(f.heap) - 1
	for i > 0 {
		parent := (i - 1) / 2
		if f.heap[parent] <= f.heap[i] {
			break
		}
		f.heap[parent], f.heap[i] = f.heap[i], f.heap[parent]
		i = parent
	}
}

func (f *flowField) pop() uint64 {
	top := f.heap[0]
	last := len(f.heap) - 1
	f.heap[0] = f.heap[last]
	f.heap = f.heap[:last]
	i := 0
	for {
		l, r := 2*i+1, 2*i+2
		smallest := i
		if l < len(f.heap) && f.heap[l] < f.heap[smallest] {
			smallest = l
		}
		if r < len(f.heap) && f.heap[r] < f.heap[smallest] {
			smallest = r
		}
		if smallest == i {
			break
		}
		f.heap[smallest], f.heap[i] = f.heap[i], f.heap[smallest]
		i = smallest
	}
	return top
}

// recompute rebuilds the whole field from the city sources. Called only when
// the grid mutates (wall placed/destroyed), never per tick.
func (f *flowField) recompute(cells []contract.CellState) {
	for i := range f.dist {
		f.dist[i] = flowINF
	}
	f.heap = f.heap[:0]
	for i := range cells {
		if cells[i].IsCity {
			f.dist[i] = 0
			f.push(0<<32 | uint64(i))
		}
	}
	for len(f.heap) > 0 {
		key := f.pop()
		d := int32(key >> 32)
		i := int(key & 0xFFFFFFFF)
		if d != f.dist[i] {
			continue // stale heap entry (lazy deletion)
		}
		x, y := i%Width, i/Width
		for _, dir := range dirOrder {
			nx, ny := x+dir[0], y+dir[1]
			if nx < 0 || nx >= Width || ny < 0 || ny >= Height {
				continue
			}
			ni := ny*Width + nx
			cost := int32(1)
			if k := cells[ni].Kind; k == contract.KindWall || k == contract.KindTower {
				cost = wallStepCost
			}
			nd := d + cost
			if nd < f.dist[ni] {
				f.dist[ni] = nd
				f.push(uint64(nd)<<32 | uint64(ni))
			}
		}
	}
}
