// input.go — Story 5/6 keyboard command state machine: unit selection,
// target placement, and build modes. It is PURE: no I/O, no goroutines,
// no clock. The caller (cmd/client) owns the raw stdin reader
// (cmd/client/keyinput.go) and feeds it raw byte chunks here; Feed
// consumes them and returns the resulting commands plus whether a restart
// was requested.
//
// Key map (user-directed, 2026-12-16):
//   - '0'                clear the selection (group command: every unit)
//   - '1'..'4'           select the n-th unit (simulation order)
//   - WASD / arrows      move the target cursor (always; clamped to grid)
//   - Enter (CR or LF)   send the move-to command at the cursor for the
//     selection (group when nothing is selected); in a build mode, send
//     the matching build command at the cursor and KEEP the mode (rapid
//     placement)
//   - Esc (0x1b alone)   clear the selection; in a build mode, cancel the
//     build mode (back to the normal move-to flow)
//   - 'b'                toggle wall-build mode (Story 6; Enter emits
//     contract.CmdBuild at the cursor). Digits keep working in every
//     mode: unit selection is unaffected by the build mode.
//   - 't'                toggle tower-build mode (Story 6; Enter emits
//     contract.CmdBuildTower at the cursor)
//   - 'x'                toggle demolish mode (Story 6 demolish; Enter
//     emits contract.CmdDemolish at the cursor). Digits keep working in
//     every mode: unit selection is unaffected by the mode.
//   - game over screen: any printable byte or Enter restarts the run
//     (Story 4 behavior, preserved; it wins over build modes)
//
// Selection, targeting and confirmation are plain key classes, and the
// cursor is client-side planning state the simulation never sees. The
// Story 6 build mode is the one bit of stateful mode: 'b'/'t' enter it, Esc
// cancels it. Confirming without a build mode produces
// contract.Command{Type: CmdMoveTo, Entity: <selected>}: Entity 0 is the
// group command (game/world.go:Step applies it to every unit), a non-zero
// Entity moves only that unit. SetUnits mirrors the live unit list each
// frame and prunes a selection whose unit died.
package client

import "citiesandzombies/contract"

// BuildMode selects what Enter builds in build mode (Story 6). BuildNone
// is the zero value: the normal move-to flow.
type BuildMode int

const (
	// BuildNone: no build mode; Enter sends the move-to command.
	BuildNone BuildMode = iota
	// BuildWall: Enter sends contract.CmdBuild at the cursor (wall).
	BuildWall
	// BuildTower: Enter sends contract.CmdBuildTower at the cursor.
	BuildTower
	// BuildDemolish: Enter sends contract.CmdDemolish at the cursor
	// (Story 6 demolish).
	BuildDemolish
)

// String names the mode for the renderer hint line: "", "wall",
// "tower", "demolish".
func (m BuildMode) String() string {
	switch m {
	case BuildWall:
		return "wall"
	case BuildTower:
		return "tower"
	case BuildDemolish:
		return "demolish"
	}
	return ""
}

// Key byte constants: the raw-mode byte values the state machine reacts to.
const (
	keyEsc     = 0x1b // ESC: clears the selection; starts arrow sequences
	keyEnterCR = '\r' // Enter in raw mode (ICRNL cleared: CR, not LF)
	keyEnterLF = '\n' // Enter when the line-buffered fallback applies
)

// InputState is the client input state machine. It is the single place the
// Story 5 hotkeys are interpreted; everything downstream (cmd/client's frame
// loop) just renders and passes commands through.
type InputState struct {
	// Cursor is the target cursor in GRID coordinates: the cell WASD/arrows
	// point at and Enter confirms. Client-side only: the simulation never
	// sees it.
	Cursor contract.Vec2
	// bounds is the grid size the cursor is clamped to (game.Width x
	// game.Height). Zero bounds disables clamping (defensive; cmd/client
	// always sets it).
	boundsX, boundsY int32
	// escPending is true when a lone ESC byte has been consumed and the
	// next byte decides: '[' means an arrow sequence follows (the next
	// byte is consumed as its direction), anything else means Esc clears
	// the selection.
	escPending bool
	// gameOver mirrors the latest snapshot's GameOver flag: on the game
	// over screen, any printable byte or Enter requests a restart (Story 4
	// behavior). cmd/client sets it each frame.
	gameOver bool
	// units is the live unit-ID list in simulation order; selected is the
	// digit-selected unit ID, or 0 for "no selection / group command".
	// Both are client-side planning state the simulation never sees.
	units    []int64
	selected int64
	// buildMode is the Story 6 placement mode (none/wall/tower/demolish):
	// client-side planning state the simulation never sees. 'b'/'t' enter
	// the matching build mode, 'x' enters demolish mode, Esc cancels,
	// Enter emits the matching command at the cursor while keeping the
	// mode.
	buildMode BuildMode
}

// NewInputState returns an input state machine clamped to a w×h grid, with
// the cursor centered on the grid (the city cluster and the starting units
// live at the grid center — game/world.go places both there).
func NewInputState(w, h int32) *InputState {
	return &InputState{
		Cursor:  contract.Vec2{X: w / 2, Y: h / 2},
		boundsX: w,
		boundsY: h,
	}
}

// CursorPos returns the target cursor in grid coordinates.
func (s *InputState) CursorPos() contract.Vec2 { return s.Cursor }

// ResetCursor re-centers the cursor on the grid (the city/starting-army
// position) and clears the selection: the frame loop calls it after a
// restart so a fresh run begins with a fresh cursor.
func (s *InputState) ResetCursor() {
	s.Cursor = contract.Vec2{X: s.boundsX / 2, Y: s.boundsY / 2}
	s.escPending = false
	s.selected = 0
	s.buildMode = BuildNone
}

// SetGameOver mirrors the latest snapshot's GameOver flag into the state
// machine: on the game-over screen, any printable byte or Enter reports
// RestartRequested (the Story 4 restart rule, preserved). cmd/client calls
// it once per frame.
func (s *InputState) SetGameOver(gameOver bool) {
	s.gameOver = gameOver
}

// SetUnits mirrors the live unit-ID list (simulation order) into the state
// machine each frame. A selected unit that left the list (died) clears the
// selection; the list is copied so callers may reuse their buffer.
func (s *InputState) SetUnits(ids []int64) {
	s.units = append(s.units[:0], ids...)
	if s.selected != 0 && !s.hasUnit(s.selected) {
		s.selected = 0
	}
}

// SelectedID returns the digit-selected unit ID, or 0 for "no selection"
// (group command). cmd/client reads it each frame to highlight the unit and
// tag the move-to command.
func (s *InputState) SelectedID() int64 { return s.selected }

// BuildMode returns the active placement mode (Story 6): BuildNone, or the
// wall/tower mode entered with 'b'/'t' or the demolish mode entered with
// 'x'. cmd/client reads it each frame for the renderer hint line.
func (s *InputState) BuildMode() BuildMode { return s.buildMode }

// hasUnit reports whether id is in the live unit list.
func (s *InputState) hasUnit(id int64) bool {
	for _, u := range s.units {
		if u == id {
			return true
		}
	}
	return false
}

// selectDigit applies the digit hotkeys: '0' clears the selection (group
// command); '1'-'4' select the n-th live unit in simulation order. A digit
// beyond the live unit count is ignored.
func (s *InputState) selectDigit(b byte) {
	if b == '0' {
		s.selected = 0
		return
	}
	if idx := int(b - '1'); idx < len(s.units) {
		s.selected = s.units[idx]
	}
}

// Feed consumes a raw input chunk (one stdin read) and returns the commands
// it produced plus whether a restart was requested. It is the entire hotkey
// logic, pure and table-testable:
//
//   - digits '0'-'4' pick the selection (0 = group, n = n-th unit); they
//     keep working inside build modes (unit selection is independent). On
//     the game-over screen they are the Story 4 restart signal like any
//     other printable byte (lead ruling, Story 10 S10-CLI-002).
//   - WASD / arrows move the target cursor (clamped to the grid).
//   - 'b' / 't' toggle wall- / tower-build mode (pressing the same key
//     again cancels back to none; the other key switches modes).
//   - 'x' toggles the demolish mode (Story 6 demolish; pressing 'x' again
//     cancels back to none; 'b'/'t' switch into a build mode).
//   - Enter sends the move-to command at the cursor for the selection, or
//     the matching command when a mode is active (the mode is KEPT: rapid
//     placement/removal); on the game-over screen it requests a restart
//     instead (the Story 4 rule wins over modes).
//   - a lone Esc cancels the build mode when one is active, otherwise
//     clears the selection.
//   - arrow sequences (ESC [ A-D) move the cursor (user request
//     2026-12-16); other control bytes are ignored.
//   - on the game-over screen any printable byte or Enter requests a
//     restart (Story 4 rule).
func (s *InputState) Feed(chunk []byte) (cmds []contract.Command, restart bool) {
	for i := 0; i < len(chunk); {
		b := chunk[i]
		i++
		switch {
		case s.escPending:
			// The byte right after ESC: '[' starts an arrow
			// sequence (consume the direction byte, no action);
			// anything else means the ESC was a lone press.
			s.escPending = false
			if b == '[' {
				if i < len(chunk) {
					// Arrow direction byte: move the cursor
					// (user request 2026-12-16: arrow keys work).
					s.moveCursor(arrowVec(chunk[i]))
					i++
				}
				// (A sequence split across chunks degrades to
				// Esc-clear-then-ignore; raw mode delivers
				// them atomically, so this never happens in
				// practice.)
				continue
			}
			// A real lone Esc: cancel the build mode when one is
			// active (back to the normal move-to flow), otherwise
			// clear the selection.
			if s.buildMode != BuildNone {
				s.buildMode = BuildNone
			} else {
				s.selected = 0
			}
			continue
		case b == keyEsc:
			s.escPending = true
			continue
		}
		switch {
		case b >= '0' && b <= '4' && !s.gameOver:
			s.selectDigit(b)
		case b == 'b' && !s.gameOver:
			s.toggleBuildMode(BuildWall)
		case b == 't' && !s.gameOver:
			s.toggleBuildMode(BuildTower)
		case b == 'x' && !s.gameOver:
			s.toggleBuildMode(BuildDemolish)
		case b == 'b', b == 't', b == 'x':
			// Game-over screen: every printable byte is the Story 4
			// restart signal, modes included.
			restart = true
		case b == 'w', b == 'a', b == 's', b == 'd':
			s.moveCursor(keyVec(b))
		case b == 'A', b == 'B', b == 'C', b == 'D':
			// Arrow final byte: the ESC [ prefix was consumed
			// above, so this is a complete sequence.
			s.moveCursor(arrowVec(b))
		case b == keyEnterCR || b == keyEnterLF:
			if s.gameOver {
				// Story 4 restart rule wins over build modes.
				restart = true
			} else if s.buildMode != BuildNone {
				// Story 6: place the structure at the cursor (or demolish
				// it, demolish mode) and KEEP the mode (rapid
				// placement/removal).
				var cmdType contract.CommandType
				switch s.buildMode {
				case BuildTower:
					cmdType = contract.CmdBuildTower
				case BuildDemolish:
					cmdType = contract.CmdDemolish
				default:
					cmdType = contract.CmdBuild
				}
				cmds = append(cmds, contract.Command{
					Type:   cmdType,
					Target: s.Cursor,
				})
			} else {
				// Send the move-to at the cursor for the selection.
				cmds = append(cmds, contract.Command{
					Type:   contract.CmdMoveTo,
					Target: s.Cursor,
					Entity: s.selected,
				})
			}
		case b == keyEnterCR || b == keyEnterLF || b >= 0x20:
			// Unreachable: the Enter case above catches CR/LF first;
			// other printable bytes are the Story 4 restart signal on
			// the game-over screen, ignored during play.
			restart = s.gameOver
		}
		// Control bytes (other than ESC, handled above) are ignored.
	}
	return cmds, restart
}

// toggleBuildMode applies the 'b'/'t'/'x' hotkeys: pressing the mode's own key
// again cancels back to BuildNone (the normal move-to flow); pressing the
// other key switches modes directly.
func (s *InputState) toggleBuildMode(m BuildMode) {
	if s.buildMode == m {
		s.buildMode = BuildNone
		return
	}
	s.buildMode = m
}

// moveCursor applies a signed step to the cursor, clamped to the grid.
func (s *InputState) moveCursor(d contract.Vec2) {
	x, y := s.Cursor.X+d.X, s.Cursor.Y+d.Y
	if s.boundsX > 0 {
		x = clampI32(x, 0, s.boundsX-1)
	}
	if s.boundsY > 0 {
		y = clampI32(y, 0, s.boundsY-1)
	}
	s.Cursor = contract.Vec2{X: x, Y: y}
}

// arrowVec maps an arrow-sequence final byte (A=up, B=down, C=right,
// D=left) to a cursor step.
func arrowVec(b byte) contract.Vec2 {
	switch b {
	case 'A':
		return contract.Vec2{Y: -1} // up
	case 'B':
		return contract.Vec2{Y: 1} // down
	case 'C':
		return contract.Vec2{X: 1} // right
	case 'D':
		return contract.Vec2{X: -1} // left
	}
	return contract.Vec2{}
}

// keyVec maps a WASD byte to a cursor step.
func keyVec(b byte) contract.Vec2 {
	switch b {
	case 'w':
		return contract.Vec2{Y: -1}
	case 's':
		return contract.Vec2{Y: 1}
	case 'a':
		return contract.Vec2{X: -1}
	case 'd':
		return contract.Vec2{X: 1}
	}
	return contract.Vec2{}
}

func clampI32(v, lo, hi int32) int32 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
