// action.go — Story 11 T2: the action decoder (Go side, schema v1).
//
// Per STORY_11_PROTOCOL.md (frozen seam, commit 991e869) §2:
//
//   - cmd enum, FROZEN order: 0=skip, 1=move-to, 2=build-wall, 3=build-tower,
//     4=demolish.
//   - target: (x, y) cell for move-to/build/demolish; nil for skip. In Go the
//     skip action carries no target — the Action zero value is the skip
//     action and Target is ignored for it.
//
// The protocol separates two jobs, both implemented here as PURE helpers:
//
//   - Go translates actions into contract.Cmd* commands (see Action.Commands).
//     The sim remains the sole authority on legality (silent no-op stays).
//     Action masking is trainer-side only — the trainer may zero illegal
//     actions using the legality info this file exposes (occupancy and
//     resources); it never changes sim behavior.
//   - Encode/decode helpers: the policy head emits a 5-dim categorical (one
//     per cmd, frozen order) plus a spatial plane over the 200x150 grid
//     (1.0 at the target cell for move-to/build/demolish, zeros for skip).
//     EncodeAction produces that pair from an Action; DecodeAction turns it
//     back into an Action. Argmax ties resolve to the lowest index — the same
//     tie-break semantics everywhere in the encoder/decoder so the trainer,
//     the Go side and the tests agree.
package game

import "citiesandzombies/contract"

// ActionType enumerates the frozen cmd enum (STORY_11_PROTOCOL.md §2).
type ActionType uint8

const (
	// ActionSkip is cmd 0 — no cell target; the action is a no-op.
	ActionSkip ActionType = iota
	// ActionMoveTo is cmd 1 — move the whole unit group to the target cell.
	ActionMoveTo
	// ActionBuildWall is cmd 2 — build a wall at the target cell.
	ActionBuildWall
	// ActionBuildTower is cmd 3 — build a tower at the target cell.
	ActionBuildTower
	// ActionDemolish is cmd 4 — remove the player-built wall/tower at the
	// target cell.
	ActionDemolish
)

// ActionCount is the number of cmd types (frozen at 5). Untyped, usable as
// an array length and in integer comparisons.
const ActionCount = 5

// Action is the cmd + target encoding of one decision point. The zero value
// is the skip action (no target); Target is honored only for move-to,
// build-wall, build-tower and demolish.
type Action struct {
	Cmd    ActionType
	Target contract.Vec2
}

// SkipAction returns the zero Action (cmd 0, no target).
func SkipAction() Action {
	return Action{Cmd: ActionSkip}
}

// Commands translates the action into contract.Commands for the sim. Skip
// yields no commands (the sim must not receive anything — a skip is a
// no-op by construction). Move-to uses the group form (Entity == 0), the
// headless default; build/demolish carry the target cell. The sim remains the
// sole authority on legality — these commands are sent unconditionally and a
// silent no-op stays.
func (a Action) Commands() []contract.Command {
	switch a.Cmd {
	case ActionMoveTo:
		return []contract.Command{{Type: contract.CmdMoveTo, Target: a.Target}}
	case ActionBuildWall:
		return []contract.Command{{Type: contract.CmdBuild, Target: a.Target}}
	case ActionBuildTower:
		return []contract.Command{{Type: contract.CmdBuildTower, Target: a.Target}}
	case ActionDemolish:
		return []contract.Command{{Type: contract.CmdDemolish, Target: a.Target}}
	}
	return nil
}

// EncodeAction renders the action into the policy head's tensors: a 5-wide
// categorical (one-hot at the cmd's frozen index) and a spatial plane of
// Width*Height floats (1.0 at the target cell for move-to/build/demolish,
// all zero for skip). Pure function; the plane is freshly allocated.
func EncodeAction(a Action) (categorical []float32, plane []float32) {
	categorical = make([]float32, ActionCount)
	if a.Cmd < ActionCount {
		categorical[a.Cmd] = 1.0
	}
	plane = make([]float32, Width*Height)
	if a.Cmd != ActionSkip && a.Target.X >= 0 && a.Target.X < Width && a.Target.Y >= 0 && a.Target.Y < Height {
		plane[a.Target.Y*Width+a.Target.X] = 1.0
	}
	return categorical, plane
}

// DecodeAction turns policy head outputs back into an Action. The categorical
// is 5 wide; the plane is Width*Height floats. Argmax ties resolve to the
// lowest index (lowest cmd index for the categorical, lowest cell index for
// the plane). A skip cmd is forced by the categorical argmax and the plane is
// ignored. A target is decoded for move-to/build/demolish (highest plane
// value, ties lowest cell index; an empty plane decodes to (0,0)). Shape
// mismatch is an error.
func DecodeAction(categorical []float32, plane []float32) (Action, error) {
	if len(categorical) != ActionCount {
		return Action{}, errActionShape("categorical", len(categorical), ActionCount)
	}
	if len(plane) != Width*Height {
		return Action{}, errActionShape("plane", len(plane), Width*Height)
	}

	bestCmd := 0
	bestCmdVal := categorical[0]
	for i := 1; i < ActionCount; i++ {
		if categorical[i] > bestCmdVal { // strict >: ties keep the earlier index
			bestCmd = i
			bestCmdVal = categorical[i]
		}
	}
	cmd := ActionType(bestCmd)

	if cmd == ActionSkip {
		return Action{Cmd: ActionSkip}, nil
	}

	bestCell := 0
	bestVal := plane[0]
	for i := 1; i < len(plane); i++ {
		if plane[i] > bestVal {
			bestCell = i
			bestVal = plane[i]
		}
	}
	return Action{
		Cmd:    cmd,
		Target: contract.Vec2{X: int32(bestCell % Width), Y: int32(bestCell / Width)},
	}, nil
}

// errActionShape is the decode shape-violation error (plain fmt-free error).
func errActionShape(name string, got, want int) error {
	return errorString("action decode: " + name + " length " + itoa(got) + ", want " + itoa(want))
}

// CategoricalLegal is the aggregate per-cmd legality mask: skip and move-to
// are always legal; build-wall/build-tower require the resources to cover
// the cost; demolish requires at least one player-built structure in the
// world. Pure function of the snapshot; the trainer may zero illegal cmd
// indices with this mask without changing sim behavior.
func CategoricalLegal(snap contract.WorldSnapshot) [ActionCount]bool {
	legal := [ActionCount]bool{false, true, false, false, false}
	legal[ActionSkip] = true
	legal[ActionBuildWall] = snap.Resources >= contract.WallCost
	legal[ActionBuildTower] = snap.Resources >= contract.TowerCost
	if len(snap.Cells) == Width*Height {
		for _, c := range snap.Cells {
			if c.Kind == contract.KindWall || c.Kind == contract.KindTower {
				legal[ActionDemolish] = true
				break
			}
		}
	}
	return legal
}

// CellLegal is the per-cell legality mask for one cmd: move-to requires an
// in-bounds cell; build-wall requires an empty cell and Resources >= WallCost;
// build-tower requires an empty cell and Resources >= TowerCost; demolish
// requires a player-built wall/tower cell; skip has no cell and is never
// legal for a target. Pure function of the snapshot.
func CellLegal(snap contract.WorldSnapshot, cmd ActionType, x, y int32) bool {
	if x < 0 || x >= Width || y < 0 || y >= Height {
		return false
	}
	if len(snap.Cells) != Width*Height {
		return false
	}
	cell := snap.Cells[y*Width+x]
	switch cmd {
	case ActionMoveTo:
		return true // any in-bounds cell; the sim resolves obstruction
	case ActionBuildWall:
		return cell.Kind == contract.KindEmpty && snap.Resources >= contract.WallCost
	case ActionBuildTower:
		return cell.Kind == contract.KindEmpty && snap.Resources >= contract.TowerCost
	case ActionDemolish:
		return cell.Kind == contract.KindWall || cell.Kind == contract.KindTower
	}
	return false
}

// itoa converts a non-negative int to a decimal string (fmt-free, so the
// determinism scan stays clean).
func itoa(n int) string {
	if n < 0 {
		return "-" + itoa(-n)
	}
	if n == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}

// errorString is the deterministic error type used by DecodeAction.
type errorString string

func (e errorString) Error() string { return string(e) }
