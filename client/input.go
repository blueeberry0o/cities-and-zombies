// input.go — Story 5 keyboard command state machine: select all / move-to
// cursor. It is PURE: no I/O, no goroutines, no clock. The caller (cmd/client)
// owns the raw stdin reader (cmd/client/keyinput.go) and feeds it raw byte
// chunks here; Feed consumes them and returns the resulting mode change plus
// the contract commands to pass to the simulation's Step.
//
// The move-to CURSOR lives here, client-side only: InputState.Cursor is
// presentation/planning state the simulation never sees. Confirming the cursor
// produces a contract.Command{Type: CmdMoveTo, Entity: 0} — the group command
// game/world.go:Step applies to every unit. No selection state exists: the v1
// selection model is "select all" (DESIGN.md RTS consequences: group-level
// commands only, no unit types to select among yet), and there is nothing to
// remember between modes — move-to mode is entered fresh from the cursor's
// last position.
//
// Key map (Story 5):
//   - 'm'                enter move-to mode (from normal play)
//   - TAB (0x09)         cycle the selected unit (normal play; wraps)
//   - arrows / WASD      move the cursor (move-to mode), clamped to the grid
//   - Enter (CR or LF)   confirm: CmdMoveTo at the cursor; Entity 0 = group,
//     Entity <id> moves only the cycle-selected unit
//   - Esc (0x1b alone)   cancel move-to mode; in normal play clear selection; also starts an escape
//     sequence (arrow keys are ESC [ A/B/C/D). A lone Esc that arrives as
//     its own chunk cancels; arrow sequences arrive atomically under raw
//     mode (one stdin read), so no cross-chunk sequence state is needed.
//   - game over, in NORMAL mode: any printable byte or Enter restarts the
//     run (Story 4 behavior, preserved); Esc, arrow sequences, and control
//     bytes are ignored.
package client

import "citiesandzombies/contract"

// Key byte constants: the raw-mode byte values the state machine reacts to.
const (
	keyEsc     = 0x1b // ESC: cancels move-to mode; starts arrow sequences
	keyEnterCR = '\r' // Enter in raw mode (ICRNL cleared: CR, not LF)
	keyEnterLF = '\n' // Enter when the line-buffered fallback applies
)

// inputMode is the client input mode: normal play, or move-to cursor
// placement.
type inputMode uint8

const (
	modeNormal inputMode = iota
	modeMoveTo
)

// InputState is the client input state machine. It is the single place the
// Story 5 hotkeys are interpreted; everything downstream (cmd/client's frame
// loop) just renders and passes commands through.
type InputState struct {
	Mode inputMode
	// Cursor is the move-to cursor in GRID coordinates; valid while
	// Mode == modeMoveTo, but kept after cancel so re-entering move-to
	// mode resumes where the user left it. Client-side only: the
	// simulation never sees it.
	Cursor contract.Vec2
	// bounds is the grid size the cursor is clamped to (game.Width x
	// game.Height). Zero bounds disables clamping (defensive; cmd/client
	// always sets it).
	boundsX, boundsY int32
	// escPending is true when a lone ESC byte has been consumed and the
	// next byte decides: '[' means an arrow sequence follows (the next
	// byte is consumed as its direction), anything else means Esc cancels.
	escPending bool
	// gameOver mirrors the latest snapshot's GameOver flag: on the game
	// over screen, any printable byte or Enter in NORMAL mode requests a
	// restart (Story 4 behavior). cmd/client sets it each frame.
	gameOver bool
	// units is the live unit-ID list in simulation order; selected is the
	// cycle-selected unit ID, or 0 for "no selection / group command".
	// Both are client-side planning state the simulation never sees.
	units    []int64
	selected int64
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

// InMoveMode reports whether move-to mode is active: the frame loop shows
// the cursor overlay and the move-to hint while it is true.
func (s *InputState) InMoveMode() bool { return s.Mode == modeMoveTo }

// CursorPos returns the move-to cursor in grid coordinates (meaningful
// only while InMoveMode is true).
func (s *InputState) CursorPos() contract.Vec2 { return s.Cursor }

// ResetCursor re-centers the cursor on the grid (the city/starting-army
// position) and returns to normal mode: the frame loop calls it after a
// restart so a fresh run begins with a fresh cursor.
func (s *InputState) ResetCursor() {
	s.Mode = modeNormal
	s.Cursor = contract.Vec2{X: s.boundsX / 2, Y: s.boundsY / 2}
	s.escPending = false
	s.selected = 0
}

// SetGameOver mirrors the latest snapshot's GameOver flag into the state
// machine: on the game-over screen, any printable byte or Enter in NORMAL
// mode reports RestartRequested (the Story 4 restart rule, preserved).
// cmd/client calls it once per frame; it is the only field the frame loop
// feeds in.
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

// SelectedID returns the cycle-selected unit ID, or 0 for "no selection"
// (group command). cmd/client reads it each frame to highlight the unit and
// tag the move-to command.
func (s *InputState) SelectedID() int64 { return s.selected }

// hasUnit reports whether id is in the live unit list.
func (s *InputState) hasUnit(id int64) bool {
	for _, u := range s.units {
		if u == id {
			return true
		}
	}
	return false
}

// cycleSelection advances the selection through the live unit list (wrap;
// the TAB hotkey). With no live units the selection stays clear.
func (s *InputState) cycleSelection() {
	if len(s.units) == 0 {
		s.selected = 0
		return
	}
	if s.selected == 0 {
		s.selected = s.units[0]
		return
	}
	for i, u := range s.units {
		if u == s.selected {
			s.selected = s.units[(i+1)%len(s.units)]
			return
		}
	}
	s.selected = s.units[0]
}

// Feed consumes a raw input chunk (one stdin read) and returns the commands
// it produced plus whether a restart was requested. It is the entire hotkey
// logic, pure and table-testable:
//
//   - modeMoveTo: arrows/WASD move the cursor (clamped to the grid),
//     Enter confirms → one group CmdMoveTo at the cursor, Esc cancels.
//     Any other byte is ignored (no accidental mode changes).
//   - modeNormal: 'm' enters move-to mode. When gameOver is set, any
//     printable byte or Enter reports RestartRequested; Esc, arrow
//     sequences, and control bytes are ignored. During play, input is
//     ignored (selection is "all": there is nothing else to command in v1).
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
					// Arrow direction byte: consume it.
					i++
				}
				// (A sequence split across chunks degrades to
				// cancel-then-ignore; raw mode delivers them
				// atomically, so this never happens in practice.)
				continue
			}
			// A real lone Esc: cancel move-to mode.
			if s.Mode == modeMoveTo {
				s.Mode = modeNormal
			} else {
				s.selected = 0 // lone Esc in normal play clears selection
			}
			continue
		case b == keyEsc:
			s.escPending = true
			continue
		}
		if s.Mode == modeMoveTo {
			switch b {
			case 'w', 'a', 's', 'd':
				s.moveCursor(keyVec(b))
			case 'A', 'B', 'C', 'D':
				// Arrow final byte: the ESC [ prefix was consumed
				// above, so this is a complete sequence.
				s.moveCursor(arrowVec(b))
			case keyEnterCR, keyEnterLF:
				// Confirm: the group move-to command (Entity == 0
				// means "every unit" — game/world.go:Step).
				cmds = append(cmds, contract.Command{
					Type:   contract.CmdMoveTo,
					Target: s.Cursor,
					Entity: s.selected,
				})
			}
			// Any other byte is ignored while placing a destination.
			continue
		}
		// modeNormal.
		switch {
		case b == 'm':
			s.Mode = modeMoveTo
		case b == '\t':
			s.cycleSelection()
		case b == keyEnterCR || b == keyEnterLF || b >= 0x20:
			// Printable byte or Enter: the Story 4 restart signal
			// on the game-over screen; ignored during play.
			restart = s.gameOver
		}
		// Control bytes (other than ESC, handled above) are ignored.
	}
	return cmds, restart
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
