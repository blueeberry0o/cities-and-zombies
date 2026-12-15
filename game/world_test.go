package game

import (
	"testing"

	"citiesandzombies/contract"
)

// TestWorld is table-driven: each case builds a world and asserts one
// property of its state or of Step's snapshots.
func TestWorld(t *testing.T) {
	tests := []struct {
		name   string
		seed   int64
		assert func(t *testing.T, w *World)
	}{
		{
			name: "grid dimensions",
			seed: 42,
			assert: func(t *testing.T, w *World) {
				snap := w.Step(nil)
				if snap.Width != Width || snap.Height != Height {
					t.Errorf("snapshot dimensions = %dx%d, want %dx%d",
						snap.Width, snap.Height, Width, Height)
				}
				if want := Width * Height; len(snap.Cells) != want {
					t.Errorf("len(Cells) = %d, want %d", len(snap.Cells), want)
				}
			},
		},
		{
			name: "city cluster cells flagged IsCity",
			seed: 7,
			assert: func(t *testing.T, w *World) {
				snap := w.Step(nil)
				// Expected rectangle: centered on the grid.
				x0 := Width/2 - cityW/2
				y0 := Height/2 - cityH/2
				want := cityW * cityH
				inCluster := func(x, y int) bool {
					return x >= x0 && x < x0+cityW && y >= y0 && y < y0+cityH
				}
				cityCells, flagged := 0, 0
				for y := 0; y < Height; y++ {
					for x := 0; x < Width; x++ {
						c := snap.Cells[y*Width+x]
						if c.IsCity {
							flagged++
						}
						if c.Kind == contract.KindCity {
							cityCells++
							if !c.IsCity {
								t.Errorf("cell (%d,%d): KindCity but IsCity=false", x, y)
							}
							if !inCluster(x, y) {
								t.Errorf("cell (%d,%d): city cell outside expected cluster", x, y)
							}
						} else if inCluster(x, y) {
							t.Errorf("cell (%d,%d): expected city cell inside cluster", x, y)
						}
					}
				}
				if flagged != want {
					t.Errorf("cells flagged IsCity = %d, want %d", flagged, want)
				}
				if cityCells != want {
					t.Errorf("cells with KindCity = %d, want %d", cityCells, want)
				}
				// One EntityView per city-cluster cell (documented choice).
				if len(snap.Entities) != want+InitialUnits { // Story 5: city cells + finite starting army
					t.Errorf("len(Entities) = %d, want %d", len(snap.Entities), want+InitialUnits)
				}
			},
		},
		{
			name: "snapshot Tick advances by exactly 1 per Step",
			seed: 1,
			assert: func(t *testing.T, w *World) {
				for i := 1; i <= 10; i++ {
					if got := w.Step(nil).Tick; got != int64(i) {
						t.Fatalf("Step %d: Tick = %d, want %d", i, got, i)
					}
				}
			},
		},
		{
			name: "commands are accepted and ignored",
			seed: 1,
			assert: func(t *testing.T, w *World) {
				cmds := []contract.Command{
					{Type: contract.CmdMoveTo, Target: contract.Vec2{X: 1, Y: 2}},
					{Type: contract.CmdBuild, Target: contract.Vec2{X: 5, Y: 5}, Entity: 3},
				}
				before := w.Step(cmds)
				after := w.Step(cmds)
				if after.Tick != before.Tick+1 {
					t.Errorf("Tick = %d after command Step, want %d", after.Tick, before.Tick+1)
				}
			},
		},
		{
			name: "determinism: same seed produces identical snapshots",
			seed: 1234,
			assert: func(t *testing.T, w *World) {
				other := NewGame(1234)
				for i := 0; i < 5; i++ {
					a := w.Step(nil)
					b := other.Step(nil)
					if a.Tick != b.Tick {
						t.Fatalf("tick %d: Tick mismatch %d vs %d", i, a.Tick, b.Tick)
					}
					if len(a.Cells) != len(b.Cells) {
						t.Fatalf("tick %d: Cells length mismatch", i)
					}
					for j := range a.Cells {
						if a.Cells[j] != b.Cells[j] {
							t.Fatalf("tick %d: Cells[%d] mismatch: %+v vs %+v", i, j, a.Cells[j], b.Cells[j])
						}
					}
					if len(a.Entities) != len(b.Entities) {
						t.Fatalf("tick %d: Entities length mismatch", i)
					}
					for j := range a.Entities {
						if a.Entities[j] != b.Entities[j] {
							t.Fatalf("tick %d: Entities[%d] mismatch: %+v vs %+v", i, j, a.Entities[j], b.Entities[j])
						}
					}
				}
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			tc.assert(t, NewGame(tc.seed))
		})
	}
}
