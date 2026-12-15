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
package game

import (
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
)

// World holds the simulation state. All mutable state lives in flat,
// pre-allocated slices; nothing in this package may hold I/O resources.
type World struct {
	// cells is the static grid layer, row-major (y*Width + x).
	cells []contract.CellState
	// entities is the read-only entity projection published in every
	// snapshot. Story 1 publishes one EntityView per city-cluster cell;
	// later stories append/mutate this buffer in place.
	entities []contract.EntityView
	// rng is the simulation's only randomness source, seeded by NewGame.
	// Story 1 does not consume it; Story 2 (waves) will.
	rng  *rand.Rand
	tick int64
}

// NewGame constructs the initial world deterministically from seed.
// The seed drives all future randomness (wave spawn placement); the
// city cluster itself is fixed near the grid center for now.
func NewGame(seed int64) *World {
	w := &World{
		cells: make([]contract.CellState, Width*Height),
		rng:   rand.New(rand.NewSource(seed)),
	}
	w.placeCityCluster()
	w.buildEntities()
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
	w.entities = make([]contract.EntityView, 0, cityW*cityH)
	id := int64(1)
	for y := Height/2 - cityH/2; y < Height/2-cityH/2+cityH; y++ {
		for x := Width/2 - cityW/2; x < Width/2-cityW/2+cityW; x++ {
			w.entities = append(w.entities, contract.EntityView{
				ID:    id,
				Kind:  contract.KindCity,
				Pos:   contract.Vec2{X: int32(x), Y: int32(y)},
				HP:    1,
				MaxHP: 1,
			})
			id++
		}
	}
}

// Step advances the simulation exactly one tick and returns the resulting
// snapshot. Story 1 has no simulation dynamics and no input: commands are
// accepted and ignored. The snapshot aliases World's internal buffers
// (zero per-tick allocation); consumers must treat it as read-only and
// must not hold it across ticks once the grid starts changing (Story 2+).
func (w *World) Step(_ []contract.Command) contract.WorldSnapshot {
	w.tick++
	return contract.WorldSnapshot{
		Tick:     w.tick,
		Width:    Width,
		Height:   Height,
		Cells:    w.cells,
		Entities: w.entities,
	}
}
