// obs_test.go — Story 11 T1: table-driven tests for the observation encoder
// (game/obs.go). Covers: schema pin, fixed shape, per-channel encoding,
// scalar normalization and clamping, determinism (same snapshot -> same
// bytes), batch layout, and the degenerate-snapshot contract.
package game

import (
	"testing"

	"citiesandzombies/contract"
)

// obsCellIndex is the row-major cell index for (x, y). Width/Height are the
// package-wide grid constants.
func obsCellIndex(x, y int32) int {
	return int(y)*Width + int(x)
}

// obsSnapshot builds a well-formed snapshot with explicit HUD fields and an
// explicit cells slice. Cells are expected to be exactly Width*Height long.
func obsSnapshot(tick, wave, aliveZombies, score, resources, cityHP, cityMaxHP int64, cells []contract.CellState, entities []contract.EntityView) contract.WorldSnapshot {
	return contract.WorldSnapshot{
		Tick:         tick,
		Width:        Width,
		Height:       Height,
		Cells:        cells,
		Entities:     entities,
		Resources:    resources,
		Score:        score,
		Wave:         wave,
		AliveZombies: aliveZombies,
		CityHP:       cityHP,
		CityMaxHP:    cityMaxHP,
	}
}

func emptyCells() []contract.CellState {
	return make([]contract.CellState, Width*Height)
}

func obsZombie(x, y int32) contract.EntityView {
	return contract.EntityView{ID: 1, Kind: contract.KindZombie, Pos: contract.Vec2{X: x, Y: y}}
}

func obsUnit(x, y int32) contract.EntityView {
	return contract.EntityView{ID: 2, Kind: contract.KindUnit, Pos: contract.Vec2{X: x, Y: y}}
}

// TestObsSchemaVersionPinned pins the frozen schema contract: version 1 and
// the frozen channel/scalar order. A change here is a schema change and must
// bump ObsSchemaVersion with the protocol.
func TestObsSchemaVersionPinned(t *testing.T) {
	if ObsSchemaVersion != 1 {
		t.Fatalf("ObsSchemaVersion = %d, want 1 (frozen)", ObsSchemaVersion)
	}
	if ObsChannelZombieDepth != 0 || ObsChannelUnit != 1 || ObsChannelWall != 2 || ObsChannelTower != 3 || ObsChannelCity != 4 {
		t.Fatalf("spatial channels not frozen: %d/%d/%d/%d/%d", ObsChannelZombieDepth, ObsChannelUnit, ObsChannelWall, ObsChannelTower, ObsChannelCity)
	}
	if ObsPlaneCount != 5 {
		t.Fatalf("ObsPlaneCount = %d, want 5", ObsPlaneCount)
	}
	if ObsScalarTick != 0 || ObsScalarWave != 1 || ObsScalarAlive != 2 || ObsScalarScore != 3 || ObsScalarResources != 4 {
		t.Fatalf("scalar channels not frozen: %d/%d/%d/%d/%d", ObsScalarTick, ObsScalarWave, ObsScalarAlive, ObsScalarScore, ObsScalarResources)
	}
	if ObsScalarCount != 5 {
		t.Fatalf("ObsScalarCount = %d, want 5", ObsScalarCount)
	}
}

// TestObsFixedShape pins the fixed tensor shape: 5 planes of Height*Width
// floats plus 5 scalars.
func TestObsFixedShape(t *testing.T) {
	snap := obsSnapshot(0, 0, 0, 0, 0, 0, 0, emptyCells(), nil)
	obs := EncodeObservation(snap)
	if obs.Width != Width || obs.Height != Height {
		t.Fatalf("echoed dims %dx%d, want %dx%d", obs.Width, obs.Height, Width, Height)
	}
	if len(obs.Planes) != ObsPlaneCount*Width*Height {
		t.Fatalf("planes len = %d, want %d", len(obs.Planes), ObsPlaneCount*Width*Height)
	}
	if len(obs.Scalars) != ObsScalarCount {
		t.Fatalf("scalars len = %d, want %d", len(obs.Scalars), ObsScalarCount)
	}
}

// TestObsChannelEncoding exercises each frozen spatial channel at a known
// cell and pins its frozen normalization.
func TestObsChannelEncoding(t *testing.T) {
	t.Run("zombie stack depth", func(t *testing.T) {
		cells := emptyCells()
		entities := []contract.EntityView{
			obsZombie(10, 10), obsZombie(10, 10), obsZombie(10, 10),
		}
		snap := obsSnapshot(0, 0, 3, 0, 0, 0, 0, cells, entities)
		obs := EncodeObservation(snap)
		i := obsCellIndex(10, 10)
		want := float32(3) / float32(maxStack)
		if got := obs.Planes[ObsChannelZombieDepth*len(cells)+i]; got != want {
			t.Fatalf("zombie channel at cell (10,10) = %v, want %v (3 zombies / maxStack %d)", got, want, maxStack)
		}
	})

	t.Run("zombie stack depth clamped to maxStack", func(t *testing.T) {
		cells := emptyCells()
		entities := make([]contract.EntityView, 0, 12)
		for i := 0; i < 12; i++ {
			entities = append(entities, obsZombie(10, 10))
		}
		snap := obsSnapshot(0, 0, 12, 0, 0, 0, 0, cells, entities)
		obs := EncodeObservation(snap)
		i := obsCellIndex(10, 10)
		if got := obs.Planes[ObsChannelZombieDepth*len(cells)+i]; got != 1.0 {
			t.Fatalf("zombie channel over-stack = %v, want 1.0 (clamped)", got)
		}
	})

	t.Run("unit occupancy", func(t *testing.T) {
		cells := emptyCells()
		entities := []contract.EntityView{obsUnit(20, 20)}
		snap := obsSnapshot(0, 0, 0, 0, 0, 0, 0, cells, entities)
		obs := EncodeObservation(snap)
		i := obsCellIndex(20, 20)
		if got := obs.Planes[ObsChannelUnit*len(cells)+i]; got != 1.0 {
			t.Fatalf("unit channel at (20,20) = %v, want 1.0", got)
		}
		if obs.Planes[ObsChannelUnit*len(cells)+obsCellIndex(1, 1)] != 0.0 {
			t.Fatalf("unit channel elsewhere = %v, want 0.0", obs.Planes[ObsChannelUnit*len(cells)+obsCellIndex(1, 1)])
		}
	})

	t.Run("wall occupancy", func(t *testing.T) {
		cells := emptyCells()
		cells[obsCellIndex(30, 30)] = contract.CellState{Kind: contract.KindWall}
		snap := obsSnapshot(0, 0, 0, 0, 0, 0, 0, cells, nil)
		obs := EncodeObservation(snap)
		if got := obs.Planes[ObsChannelWall*len(cells)+obsCellIndex(30, 30)]; got != 1.0 {
			t.Fatalf("wall channel at (30,30) = %v, want 1.0", got)
		}
	})

	t.Run("tower occupancy", func(t *testing.T) {
		cells := emptyCells()
		cells[obsCellIndex(40, 40)] = contract.CellState{Kind: contract.KindTower}
		snap := obsSnapshot(0, 0, 0, 0, 0, 0, 0, cells, nil)
		obs := EncodeObservation(snap)
		if got := obs.Planes[ObsChannelTower*len(cells)+obsCellIndex(40, 40)]; got != 1.0 {
			t.Fatalf("tower channel at (40,40) = %v, want 1.0", got)
		}
	})

	t.Run("city HP fraction at city cells, zero elsewhere", func(t *testing.T) {
		cells := emptyCells()
		cells[obsCellIndex(50, 50)] = contract.CellState{Kind: contract.KindCity, IsCity: true}
		cells[obsCellIndex(60, 60)] = contract.CellState{Kind: contract.KindCity, IsCity: true}
		snap := obsSnapshot(0, 0, 0, 0, 0, 250, 500, cells, nil)
		obs := EncodeObservation(snap)
		if got := obs.Planes[ObsChannelCity*len(cells)+obsCellIndex(50, 50)]; got != 0.5 {
			t.Fatalf("city channel at (50,50) = %v, want 0.5", got)
		}
		if got := obs.Planes[ObsChannelCity*len(cells)+obsCellIndex(60, 60)]; got != 0.5 {
			t.Fatalf("city channel at (60,60) = %v, want 0.5", got)
		}
		if got := obs.Planes[ObsChannelCity*len(cells)+obsCellIndex(1, 1)]; got != 0.0 {
			t.Fatalf("city channel elsewhere = %v, want 0.0", got)
		}
	})

	t.Run("city HP fraction zero at zero pool", func(t *testing.T) {
		cells := emptyCells()
		cells[obsCellIndex(50, 50)] = contract.CellState{Kind: contract.KindCity, IsCity: true}
		snap := obsSnapshot(0, 0, 0, 0, 0, 0, 500, cells, nil)
		obs := EncodeObservation(snap)
		if got := obs.Planes[ObsChannelCity*len(cells)+obsCellIndex(50, 50)]; got != 0.0 {
			t.Fatalf("city channel at zero pool = %v, want 0.0", got)
		}
	})

	t.Run("wall and tower channels stay zero when a city cell is stamped", func(t *testing.T) {
		cells := emptyCells()
		cells[obsCellIndex(70, 70)] = contract.CellState{Kind: contract.KindCity, IsCity: true}
		snap := obsSnapshot(0, 0, 0, 0, 0, 500, 500, cells, nil)
		obs := EncodeObservation(snap)
		if got := obs.Planes[ObsChannelWall*len(cells)+obsCellIndex(70, 70)]; got != 0.0 {
			t.Fatalf("wall channel at city cell = %v, want 0.0", got)
		}
		if got := obs.Planes[ObsChannelTower*len(cells)+obsCellIndex(70, 70)]; got != 0.0 {
			t.Fatalf("tower channel at city cell = %v, want 0.0", got)
		}
	})
}

// TestObsScalarEncoding is table-driven over frozen scalar channels.
func TestObsScalarEncoding(t *testing.T) {
	cases := []struct {
		name   string
		snap   contract.WorldSnapshot
		scalar int
		want   float32
	}{
		{"tick below horizon", obsSnapshot(500, 0, 0, 0, 0, 0, 0, emptyCells(), nil), ObsScalarTick, 0.5},
		{"tick at horizon", obsSnapshot(1000, 0, 0, 0, 0, 0, 0, emptyCells(), nil), ObsScalarTick, 1.0},
		{"tick past horizon clamps", obsSnapshot(3000, 0, 0, 0, 0, 0, 0, emptyCells(), nil), ObsScalarTick, 1.0},
		{"wave half expected max", obsSnapshot(0, 5, 0, 0, 0, 0, 0, emptyCells(), nil), ObsScalarWave, 0.5},
		{"wave past expected max clamps", obsSnapshot(0, 20, 0, 0, 0, 0, 0, emptyCells(), nil), ObsScalarWave, 1.0},
		{"alive half cap", obsSnapshot(0, 0, 512, 0, 0, 0, 0, emptyCells(), nil), ObsScalarAlive, 0.5},
		{"alive past cap clamps", obsSnapshot(0, 0, 4096, 0, 0, 0, 0, emptyCells(), nil), ObsScalarAlive, 1.0},
		{"score half cap", obsSnapshot(0, 0, 0, 12500, 0, 0, 0, emptyCells(), nil), ObsScalarScore, 0.5},
		{"resources half cap", obsSnapshot(0, 0, 0, 0, 12500, 0, 0, emptyCells(), nil), ObsScalarResources, 0.5},
		{"zero tick zero scalars", obsSnapshot(0, 0, 0, 0, 0, 0, 0, emptyCells(), nil), ObsScalarTick, 0.0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			obs := EncodeObservation(tc.snap)
			if got := obs.Scalars[tc.scalar]; got != tc.want {
				t.Fatalf("scalar %d = %v, want %v", tc.scalar, got, tc.want)
			}
		})
	}
}

// TestObsDeterministicEncoding pins that the same snapshot encodes to
// identical bytes (planes and scalars) across calls.
func TestObsDeterministicEncoding(t *testing.T) {
	cells := emptyCells()
	cells[obsCellIndex(30, 30)] = contract.CellState{Kind: contract.KindWall}
	entities := []contract.EntityView{
		obsZombie(10, 10), obsZombie(10, 10), obsZombie(11, 11),
		obsUnit(20, 20), obsZombie(30, 30),
	}
	snap := obsSnapshot(100, 3, 3, 500, 400, 400, 500, cells, entities)
	a := EncodeObservation(snap)
	b := EncodeObservation(snap)
	if len(a.Planes) != len(b.Planes) || len(a.Scalars) != len(b.Scalars) {
		t.Fatal("encoded slice lengths differ between identical snapshots")
	}
	for i := range a.Planes {
		if a.Planes[i] != b.Planes[i] {
			t.Fatalf("planes differ at %d: %v vs %v", i, a.Planes[i], b.Planes[i])
		}
	}
	for i := range a.Scalars {
		if a.Scalars[i] != b.Scalars[i] {
			t.Fatalf("scalars differ at %d: %v vs %v", i, a.Scalars[i], b.Scalars[i])
		}
	}
}

// TestObsBatchLayout pins the batch dim: Env(i) views match individual
// encodings and the outer buffer is correctly laid out.
func TestObsBatchLayout(t *testing.T) {
	aCells := emptyCells()
	aCells[obsCellIndex(10, 10)] = contract.CellState{Kind: contract.KindWall}
	a := obsSnapshot(100, 3, 2, 500, 400, 400, 500, aCells, []contract.EntityView{obsZombie(10, 10), obsZombie(10, 10)})
	bCells := emptyCells()
	bCells[obsCellIndex(80, 80)] = contract.CellState{Kind: contract.KindTower}
	b := obsSnapshot(200, 5, 0, 900, 700, 250, 500, bCells, []contract.EntityView{obsUnit(5, 5)})

	batch := EncodeObservations([]contract.WorldSnapshot{a, b})
	if batch.Count != 2 {
		t.Fatalf("batch count = %d, want 2", batch.Count)
	}
	if len(batch.Planes) != 2*ObsPlaneCount*Width*Height {
		t.Fatalf("batch planes len = %d, want %d", len(batch.Planes), 2*ObsPlaneCount*Width*Height)
	}
	if len(batch.Scalars) != 2*ObsScalarCount {
		t.Fatalf("batch scalars len = %d, want %d", len(batch.Scalars), 2*ObsScalarCount)
	}

	singleA := EncodeObservation(a)
	viewA := batch.Env(0)
	if len(viewA.Planes) != len(singleA.Planes) || len(viewA.Scalars) != len(singleA.Scalars) {
		t.Fatalf("Env(0) shape %dx%dx%d vs %dx%dx%d", len(viewA.Planes), len(viewA.Scalars), viewA.Width, len(singleA.Planes), len(singleA.Scalars), singleA.Width)
	}
	for i := range viewA.Planes {
		if viewA.Planes[i] != singleA.Planes[i] {
			t.Fatalf("Env(0) planes differ at %d: %v vs %v", i, viewA.Planes[i], singleA.Planes[i])
		}
	}
	for i := range viewA.Scalars {
		if viewA.Scalars[i] != singleA.Scalars[i] {
			t.Fatalf("Env(0) scalars differ at %d: %v vs %v", i, viewA.Scalars[i], singleA.Scalars[i])
		}
	}
	singleB := EncodeObservation(b)
	viewB := batch.Env(1)
	for i := range viewB.Planes {
		if viewB.Planes[i] != singleB.Planes[i] {
			t.Fatalf("Env(1) planes differ at %d: %v vs %v", i, viewB.Planes[i], singleB.Planes[i])
		}
	}
}

// TestObsDegenerateSnapshot pins the defensive contract: a mismatched Cells
// slice never panics; the planes stay full-size and all-zero while scalars
// still render.
func TestObsDegenerateSnapshot(t *testing.T) {
	snap := obsSnapshot(100, 2, 5, 300, 100, 250, 500, make([]contract.CellState, 10), nil)
	obs := EncodeObservation(snap)
	wantPlanes := ObsPlaneCount * Width * Height
	if len(obs.Planes) != wantPlanes {
		t.Fatalf("planes len = %d, want %d (full-size, zeroed)", len(obs.Planes), wantPlanes)
	}
	for i, v := range obs.Planes {
		if v != 0.0 {
			t.Fatalf("planes[%d] = %v, want 0.0", i, v)
		}
	}
	if len(obs.Scalars) != ObsScalarCount {
		t.Fatalf("scalars len = %d, want %d", len(obs.Scalars), ObsScalarCount)
	}
	if got := obs.Scalars[ObsScalarTick]; got != 0.1 {
		t.Fatalf("tick scalar = %v, want 0.1 (100/1000)", got)
	}
}

// TestObsDegenerateZeroDims pins the degenerate zero-dimension contract:
// planes are empty, scalars still render.
func TestObsDegenerateZeroDims(t *testing.T) {
	snap := obsSnapshot(5, 1, 0, 0, 0, 0, 0, nil, nil)
	snap.Width = 0
	snap.Height = 0
	obs := EncodeObservation(snap)
	if len(obs.Planes) != 0 {
		t.Fatalf("planes len = %d, want 0 for zero-dimension snapshot", len(obs.Planes))
	}
	if len(obs.Scalars) != ObsScalarCount {
		t.Fatalf("scalars len = %d, want %d", len(obs.Scalars), ObsScalarCount)
	}
	if got := obs.Scalars[ObsScalarTick]; got != 0.005 {
		t.Fatalf("tick scalar = %v, want 0.005 (5/1000)", got)
	}
}

// TestObsEntityOutOfBounds pins that out-of-range entity views are ignored.
func TestObsEntityOutOfBounds(t *testing.T) {
	cells := emptyCells()
	entities := []contract.EntityView{
		{ID: 1, Kind: contract.KindZombie, Pos: contract.Vec2{X: -5, Y: 0}},
		{ID: 2, Kind: contract.KindUnit, Pos: contract.Vec2{X: 0, Y: 9999}},
	}
	snap := obsSnapshot(0, 0, 0, 0, 0, 0, 0, cells, entities)
	obs := EncodeObservation(snap)
	for i := range obs.Planes {
		if obs.Planes[i] != 0.0 {
			t.Fatalf("plane %d has value %v, want 0.0", i, obs.Planes[i])
		}
	}
}

// TestObsBatchEmpty pins the empty batch contract.
func TestObsBatchEmpty(t *testing.T) {
	batch := EncodeObservations(nil)
	if batch.Count != 0 {
		t.Fatalf("empty batch count = %d, want 0", batch.Count)
	}
	if len(batch.Planes) != 0 || len(batch.Scalars) != 0 {
		t.Fatalf("empty batch planes/scalars = %d/%d, want 0/0", len(batch.Planes), len(batch.Scalars))
	}
}

// TestObsEnvOutOfRange pins the view contract for out-of-range views.
func TestObsEnvOutOfRange(t *testing.T) {
	snap := obsSnapshot(0, 0, 0, 0, 0, 0, 0, emptyCells(), nil)
	batch := EncodeObservations([]contract.WorldSnapshot{snap})
	view := batch.Env(7)
	if len(view.Planes) != 0 || len(view.Scalars) != 0 {
		t.Fatalf("out-of-range view should be empty, got planes %d scalars %d", len(view.Planes), len(view.Scalars))
	}
}
