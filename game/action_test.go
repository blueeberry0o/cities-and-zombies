// action_test.go — Story 11 T2: table-driven tests for the action decoder
// (game/action.go). Covers: the frozen cmd enum pin, command translation,
// policy-head encode/decode round-trips, decode tie-breaks and skip
// handling, shape-mismatch errors, and the categorical/cell legality masks.
package game

import (
	"strings"
	"testing"

	"citiesandzombies/contract"
)

// TestActionEnumPinned pins the frozen cmd enum order: 0=skip, 1=move-to,
// 2=build-wall, 3=build-tower, 4=demolish.
func TestActionEnumPinned(t *testing.T) {
	if ActionSkip != 0 || ActionMoveTo != 1 || ActionBuildWall != 2 || ActionBuildTower != 3 || ActionDemolish != 4 {
		t.Fatalf("cmd enum not frozen: skip=%d move-to=%d build-wall=%d build-tower=%d demolish=%d",
			ActionSkip, ActionMoveTo, ActionBuildWall, ActionBuildTower, ActionDemolish)
	}
	if ActionCount != 5 {
		t.Fatalf("ActionCount = %d, want 5", ActionCount)
	}
}

// TestActionCommands is table-driven over the five actions.
func TestActionCommands(t *testing.T) {
	cases := []struct {
		name string
		act  Action
		want []contract.Command
	}{
		{"skip yields no commands", Action{Cmd: ActionSkip}, nil},
		{"move-to group", Action{Cmd: ActionMoveTo, Target: contract.Vec2{X: 10, Y: 20}},
			[]contract.Command{{Type: contract.CmdMoveTo, Target: contract.Vec2{X: 10, Y: 20}}}},
		{"build-wall", Action{Cmd: ActionBuildWall, Target: contract.Vec2{X: 5, Y: 6}},
			[]contract.Command{{Type: contract.CmdBuild, Target: contract.Vec2{X: 5, Y: 6}}}},
		{"build-tower", Action{Cmd: ActionBuildTower, Target: contract.Vec2{X: 7, Y: 8}},
			[]contract.Command{{Type: contract.CmdBuildTower, Target: contract.Vec2{X: 7, Y: 8}}}},
		{"demolish", Action{Cmd: ActionDemolish, Target: contract.Vec2{X: 3, Y: 4}},
			[]contract.Command{{Type: contract.CmdDemolish, Target: contract.Vec2{X: 3, Y: 4}}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := tc.act.Commands()
			if len(got) != len(tc.want) {
				t.Fatalf("Commands() len = %d, want %d", len(got), len(tc.want))
			}
			for i := range got {
				if got[i].Type != tc.want[i].Type || got[i].Target != tc.want[i].Target || got[i].Entity != tc.want[i].Entity {
					t.Fatalf("Commands()[%d] = {%v, %v, %v}, want {%v, %v, %v}", i, got[i].Type, got[i].Target, got[i].Entity, tc.want[i].Type, tc.want[i].Target, tc.want[i].Entity)
				}
			}
			// move-to is a group command: Entity must be 0.
			if tc.act.Cmd == ActionMoveTo && got[0].Entity != 0 {
				t.Fatalf("move-to Entity = %d, want 0 (group)", got[0].Entity)
			}
		})
	}
}

// TestActionEncodeDecodeRoundTrip pins the encode/decode boundary for every
// cmd type (skip carries no target).
func TestActionEncodeDecodeRoundTrip(t *testing.T) {
	cases := []struct {
		name string
		act  Action
	}{
		{"skip", Action{Cmd: ActionSkip}},
		{"move-to", Action{Cmd: ActionMoveTo, Target: contract.Vec2{X: 10, Y: 20}}},
		{"build-wall", Action{Cmd: ActionBuildWall, Target: contract.Vec2{X: 5, Y: 6}}},
		{"build-tower", Action{Cmd: ActionBuildTower, Target: contract.Vec2{X: 7, Y: 8}}},
		{"demolish", Action{Cmd: ActionDemolish, Target: contract.Vec2{X: 100, Y: 50}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cat, plane := EncodeAction(tc.act)
			if len(cat) != ActionCount {
				t.Fatalf("categorical len = %d, want %d", len(cat), ActionCount)
			}
			if len(plane) != Width*Height {
				t.Fatalf("plane len = %d, want %d", len(plane), Width*Height)
			}
			if tc.act.Cmd == ActionSkip {
				if cat[ActionSkip] != 1.0 {
					t.Fatalf("skip categorical = %v, want one-hot at 0", cat)
				}
				for i, v := range plane {
					if v != 0.0 {
						t.Fatalf("skip plane[%d] = %v, want 0.0", i, v)
					}
				}
			} else {
				if int(tc.act.Cmd) < 0 || tc.act.Cmd >= ActionCount || cat[tc.act.Cmd] != 1.0 {
					t.Fatalf("non-skip categorical = %v, want one-hot at cmd %d", cat, tc.act.Cmd)
				}
				i := tc.act.Target.Y*Width + tc.act.Target.X
				if plane[i] != 1.0 {
					t.Fatalf("plane[%d] = %v, want 1.0", i, plane[i])
				}
			}
			got, err := DecodeAction(cat, plane)
			if err != nil {
				t.Fatalf("DecodeAction(%v, %v) error: %v", cat, plane, err)
			}
			if got.Cmd != tc.act.Cmd {
				t.Fatalf("decoded cmd = %d, want %d", got.Cmd, tc.act.Cmd)
			}
			if tc.act.Cmd != ActionSkip && got.Target != tc.act.Target {
				t.Fatalf("decoded target = %v, want %v", got.Target, tc.act.Target)
			}
		})
	}
}

// TestActionDecodeShapeMismatch pins the decode error contract.
func TestActionDecodeShapeMismatch(t *testing.T) {
	plane := make([]float32, Width*Height)
	if _, err := DecodeAction([]float32{1.0}, plane); err == nil {
		t.Fatal("expected error for wrong categorical length")
	}
	if _, err := DecodeAction(make([]float32, ActionCount), make([]float32, 100)); err == nil {
		t.Fatal("expected error for wrong plane length")
	}
}

// TestActionDecodeTieBreaks pins the lowest-index tie-break semantics.
func TestActionDecodeTieBreaks(t *testing.T) {
	t.Run("categorical tie keeps lowest cmd index", func(t *testing.T) {
		cat := []float32{0.0, 0.9, 0.9, 0.0, 0.0} // tie between move-to and build-wall
		plane := make([]float32, Width*Height)
		plane[obsCellIndex(5, 5)] = 1.0
		got, err := DecodeAction(cat, plane)
		if err != nil {
			t.Fatalf("decode error: %v", err)
		}
		if got.Cmd != ActionMoveTo {
			t.Fatalf("tie decoded cmd = %d, want %d (lowest index)", got.Cmd, ActionMoveTo)
		}
	})

	t.Run("plane tie keeps lowest cell index", func(t *testing.T) {
		cat := []float32{0.0, 1.0, 0.0, 0.0, 0.0}
		plane := make([]float32, Width*Height)
		plane[obsCellIndex(4, 4)] = 0.7
		plane[obsCellIndex(9, 9)] = 0.7
		got, err := DecodeAction(cat, plane)
		if err != nil {
			t.Fatalf("decode error: %v", err)
		}
		if got.Target != (contract.Vec2{X: 4, Y: 4}) {
			t.Fatalf("plane tie decoded target = %v, want (4,4)", got.Target)
		}
	})
}

// TestActionDecodeSkipIgnoresPlane pins the skip semantics: a peaked plane
// cannot leak a target into a skip action.
func TestActionDecodeSkipIgnoresPlane(t *testing.T) {
	cat := make([]float32, ActionCount)
	cat[ActionSkip] = 1.0
	plane := make([]float32, Width*Height)
	plane[obsCellIndex(10, 10)] = 1.0
	got, err := DecodeAction(cat, plane)
	if err != nil {
		t.Fatalf("decode error: %v", err)
	}
	if got.Cmd != ActionSkip {
		t.Fatalf("decoded cmd = %d, want skip", got.Cmd)
	}
	if got.Target != (contract.Vec2{X: 0, Y: 0}) {
		t.Fatalf("skip target = %v, want zero", got.Target)
	}
}

// TestActionDecodeAllZeros pins the empty-plane contract: a move-to decodes
// to (0,0) deterministically.
func TestActionDecodeAllZeros(t *testing.T) {
	cat := make([]float32, ActionCount)
	cat[ActionMoveTo] = 0.5
	plane := make([]float32, Width*Height)
	got, err := DecodeAction(cat, plane)
	if err != nil {
		t.Fatalf("decode error: %v", err)
	}
	if got.Cmd != ActionMoveTo {
		t.Fatalf("cmd = %d, want move-to", got.Cmd)
	}
	if got.Target != (contract.Vec2{X: 0, Y: 0}) {
		t.Fatalf("target = %v, want (0,0)", got.Target)
	}
}

// TestCategoricalLegal is table-driven over world setups.
func TestCategoricalLegal(t *testing.T) {
	cases := []struct {
		name      string
		cells     []contract.CellState
		resources int64
		want      [ActionCount]bool
	}{
		{
			name:      "no resources, no structures",
			cells:     emptyCells(),
			resources: 0,
			want:      [ActionCount]bool{true, true, false, false, false},
		},
		{
			name:      "resources cover wall only",
			cells:     emptyCells(),
			resources: contract.WallCost,
			want:      [ActionCount]bool{true, true, true, false, false},
		},
		{
			name:      "resources cover tower but no structures for demolish",
			cells:     emptyCells(),
			resources: contract.TowerCost,
			want:      [ActionCount]bool{true, true, true, true, false},
		},
		{
			name: "resources cover everything plus wall present",
			cells: func() []contract.CellState {
				cells := emptyCells()
				cells[obsCellIndex(10, 10)] = contract.CellState{Kind: contract.KindWall}
				return cells
			}(),
			resources: contract.TowerCost,
			want:      [ActionCount]bool{true, true, true, true, true},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			snap := obsSnapshot(0, 0, 0, 0, tc.resources, 0, 0, tc.cells, nil)
			got := CategoricalLegal(snap)
			for i := 0; i < ActionCount; i++ {
				if got[i] != tc.want[i] {
					t.Fatalf("legal[%d] = %v, want %v (full mask %v)", i, got[i], tc.want[i], got)
				}
			}
		})
	}
}

// TestCellLegal is table-driven over cmd + cell setup + resources.
func TestCellLegal(t *testing.T) {
	cases := []struct {
		name      string
		setup     func() []contract.CellState
		resources int64
		cmd       ActionType
		x, y      int32
		want      bool
	}{
		{"move-to in bounds", emptyCells, 0, ActionMoveTo, 0, 0, true},
		{"move-to out of bounds x", emptyCells, 0, ActionMoveTo, -1, 0, false},
		{"move-to out of bounds y", emptyCells, 0, ActionMoveTo, 0, 9999, false},
		{"build-wall empty cell with funds", emptyCells, contract.WallCost, ActionBuildWall, 10, 10, true},
		{"build-wall empty cell short of funds", emptyCells, contract.WallCost - 1, ActionBuildWall, 10, 10, false},
		{"build-wall occupied cell", func() []contract.CellState {
			cells := emptyCells()
			cells[obsCellIndex(10, 10)] = contract.CellState{Kind: contract.KindWall}
			return cells
		}, contract.WallCost, ActionBuildWall, 10, 10, false},
		{"build-tower empty cell with funds", emptyCells, contract.TowerCost, ActionBuildTower, 10, 10, true},
		{"build-tower empty cell short of funds", emptyCells, contract.TowerCost - 1, ActionBuildTower, 10, 10, false},
		{"build-tower on city cell", func() []contract.CellState {
			cells := emptyCells()
			cells[obsCellIndex(10, 10)] = contract.CellState{Kind: contract.KindCity, IsCity: true}
			return cells
		}, contract.TowerCost, ActionBuildTower, 10, 10, false},
		{"demolish wall cell", func() []contract.CellState {
			cells := emptyCells()
			cells[obsCellIndex(10, 10)] = contract.CellState{Kind: contract.KindWall}
			return cells
		}, 0, ActionDemolish, 10, 10, true},
		{"demolish tower cell", func() []contract.CellState {
			cells := emptyCells()
			cells[obsCellIndex(10, 10)] = contract.CellState{Kind: contract.KindTower}
			return cells
		}, 0, ActionDemolish, 10, 10, true},
		{"demolish empty cell", emptyCells, 0, ActionDemolish, 10, 10, false},
		{"demolish city cell", func() []contract.CellState {
			cells := emptyCells()
			cells[obsCellIndex(10, 10)] = contract.CellState{Kind: contract.KindCity, IsCity: true}
			return cells
		}, 0, ActionDemolish, 10, 10, false},
		{"skip never legal for a target", emptyCells, 0, ActionSkip, 10, 10, false},
		{"mismatched cells never legal", func() []contract.CellState {
			return make([]contract.CellState, 5)
		}, 0, ActionMoveTo, 0, 0, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			snap := obsSnapshot(0, 0, 0, 0, tc.resources, 0, 0, tc.setup(), nil)
			if got := CellLegal(snap, tc.cmd, tc.x, tc.y); got != tc.want {
				t.Fatalf("CellLegal(%d, %d, %d) = %v, want %v", tc.cmd, tc.x, tc.y, got, tc.want)
			}
		})
	}
}

// TestActionCommandsSkipCarriesNoTarget pins that a skip action encodes to a
// no-op regardless of any set target.
func TestActionCommandsSkipCarriesNoTarget(t *testing.T) {
	act := Action{Cmd: ActionSkip, Target: contract.Vec2{X: 10, Y: 10}}
	cmds := act.Commands()
	if len(cmds) != 0 {
		t.Fatalf("skip Commands() = %d cmds, want 0", len(cmds))
	}
}

// TestErrActionShapeError pins the error message shape.
func TestErrActionShapeError(t *testing.T) {
	err := errActionShape("plane", 10, 20)
	if err == nil || !strings.Contains(err.Error(), "plane") || !strings.Contains(err.Error(), "10") || !strings.Contains(err.Error(), "20") {
		t.Fatalf("error message = %v, want it to name the field and both lengths", err)
	}
}
