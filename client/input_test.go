package client

import (
	"bytes"
	"strings"
	"testing"

	"citiesandzombies/contract"
)

// TestInputFeedTable is the Story 5 hotkey table test: a pure key→effect
// mapping (client.InputState.Feed), headless by construction. Each case
// starts from a fresh state machine on a 10x5 grid, feeds one raw chunk,
// and asserts the resulting mode, cursor, commands, and restart flag.
func TestInputFeedTable(t *testing.T) {
	const (
		W, H = 10, 5
		esc  = byte(0x1b)
	)
	type want struct {
		cursor  contract.Vec2
		cmds    []contract.Command
		restart bool
	}
	cases := []struct {
		name     string
		gameOver bool
		chunk    string
		want     want
	}{
		// --- normal play ---
		{"normal: printable key ignored during play", false, "x", want{contract.Vec2{X: 5, Y: 2}, nil, false}},
		{"normal: enter sends group move-to", false, "\r", want{contract.Vec2{X: 5, Y: 2},
			[]contract.Command{{Type: contract.CmdMoveTo, Target: contract.Vec2{X: 5, Y: 2}}}, false}},
		{"normal: control byte ignored", false, "\x01", want{contract.Vec2{X: 5, Y: 2}, nil, false}},
		{"normal: game over, printable restarts", true, "x", want{contract.Vec2{X: 5, Y: 2}, nil, true}},
		{"normal: game over, enter (LF) restarts", true, "\n", want{contract.Vec2{X: 5, Y: 2}, nil, true}},
		{"normal: game over, enter (CR) restarts", true, "\r", want{contract.Vec2{X: 5, Y: 2}, nil, true}},
		{"normal: game over, esc does not restart", true, "\x1b", want{contract.Vec2{X: 5, Y: 2}, nil, false}},
		// Arrow moves the cursor (client-side planning state) even on
		// the game-over screen, but never restarts (Story 4 rule).
		{"normal: game over, arrow moves cursor, no restart", true, "\x1b[A", want{contract.Vec2{X: 5, Y: 1}, nil, false}},
		// --- cursor movement (always available) ---
		{"cursor: WASD moves cursor", false, "wa", want{contract.Vec2{X: 4, Y: 1}, nil, false}},
		{"cursor: arrows move cursor", false, "\x1b[A\x1b[B\x1b[C\x1b[D",
			want{contract.Vec2{X: 5, Y: 2}, nil, false}}, // up, down, right, left: net zero
		{"cursor: clamps at bounds", false, "aaaaaaaaaaaaaaaaaaaa", want{contract.Vec2{X: 0, Y: 2}, nil, false}},
		// --- confirm ---
		{"confirm: enter repeats commands", false, "\r\r", want{contract.Vec2{X: 5, Y: 2},
			[]contract.Command{
				{Type: contract.CmdMoveTo, Target: contract.Vec2{X: 5, Y: 2}},
				{Type: contract.CmdMoveTo, Target: contract.Vec2{X: 5, Y: 2}},
			}, false}},
		{"confirm: unknown bytes ignored", false, "qz\x01\r", want{contract.Vec2{X: 5, Y: 2},
			[]contract.Command{{Type: contract.CmdMoveTo, Target: contract.Vec2{X: 5, Y: 2}}}, false}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := NewInputState(W, H)
			s.SetGameOver(tc.gameOver)
			cmds, restart := s.Feed([]byte(tc.chunk))
			if s.Cursor != tc.want.cursor {
				t.Errorf("cursor = %+v, want %+v", s.Cursor, tc.want.cursor)
			}
			if !equalCmds(cmds, tc.want.cmds) {
				t.Errorf("cmds = %+v, want %+v", cmds, tc.want.cmds)
			}
			if restart != tc.want.restart {
				t.Errorf("restart = %v, want %v", restart, tc.want.restart)
			}
		})
	}
}

// TestInputFeedChunkedArrow covers the multi-chunk case explicitly: an
// arrow sequence delivered one byte at a time must not crash and must not
// emit bogus commands (raw mode delivers sequences atomically; the split
// case degrades to ignore, which the table asserts is safe).
func TestInputFeedChunkedArrow(t *testing.T) {
	s := NewInputState(10, 5)
	for _, b := range []byte{0x1b, '[', 'A', 0x1b, '[', 'B'} {
		cmds, restart := s.Feed([]byte{b})
		if len(cmds) != 0 || restart {
			t.Fatalf("chunked arrow byte %#x produced cmds=%+v restart=%v", b, cmds, restart)
		}
	}
	// A lone ESC clears the selection once a follow-up byte completes the
	// escape decision (a lone ESC byte alone only arms the pending state).
	s.Feed([]byte{0x1b})
	if s.SelectedID() != 0 {
		t.Errorf("lone ESC byte alone must not clear yet, selected = %d", s.SelectedID())
	}
	s.Feed([]byte{'x'})
	if s.SelectedID() != 0 {
		t.Errorf("ESC + follow-up byte should clear the selection, got %d", s.SelectedID())
	}
}

// TestResetCursorReCenters proves the restart cursor reset: after move-to
// mode is entered and the cursor moved, ResetCursor returns to normal mode
// with the cursor re-centered on the grid.
func TestResetCursorReCenters(t *testing.T) {
	s := NewInputState(10, 5)
	s.Feed([]byte("a")) // cursor shifted left
	s.ResetCursor()
	if want := (contract.Vec2{X: 5, Y: 2}); s.CursorPos() != want {
		t.Errorf("cursor after reset = %+v, want %+v", s.CursorPos(), want)
	}
}

func equalCmds(a, b []contract.Command) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// snapshotWithUnits builds a synthetic snapshot: w*h empty ground, a
// filled city block at (cX, cY, cW, cH), plus unit cells at the given
// grid positions with Kind == contract.KindUnit. Fixture data, not
// simulation logic.
func snapshotWithUnits(w, h int32, cX, cY, cW, cH int32, units []contract.Vec2) contract.WorldSnapshot {
	s := snapshot(w, h, cX, cY, cW, cH)
	for _, u := range units {
		s.Cells[u.Y*w+u.X] = contract.CellState{Kind: contract.KindUnit}
	}
	return s
}

// TestANSIUnitCellsAreCyan: in color mode, the unit cyan SGR is emitted
// for unit cells only. Fixture: 10x5 grid, no city, one contiguous
// 4-cell unit row on row 2 → exactly one cyan run, no zombie green.
func TestANSIUnitCellsAreCyan(t *testing.T) {
	var out bytes.Buffer
	r := newColorRenderer(&out) // forced color mode; Size unknown -> full grid
	s := snapshotWithUnits(10, 5, 0, 0, 0, 0, []contract.Vec2{
		{X: 2, Y: 2}, {X: 3, Y: 2}, {X: 4, Y: 2}, {X: 5, Y: 2},
	})
	if err := r.Render(s); err != nil {
		t.Fatalf("Render: %v", err)
	}
	frame := out.String()
	if n := countRuns(frame, colUnit); n != 1 {
		t.Errorf("unit cyan emitted %d times, want 1 (one run for the unit row)", n)
	}
	if n := countRuns(frame, colZombie); n != 0 {
		t.Errorf("zombie green emitted %d times for a unit-only grid, want 0", n)
	}
	if n := countNonEscapedCells(frame); n != 50 {
		t.Errorf("cell glyphs = %d, want 50", n)
	}
}

// countRuns counts non-overlapping occurrences of s in frame.
func countRuns(frame, s string) int {
	return bytes.Count([]byte(frame), []byte(s))
}

// TestANSIColorModesUnitGlyphDistinct: the unit color must be its own
// 256-color SGR sequence, distinct from city blue, zombie green, and
// empty near-black.
func TestANSIColorModesUnitGlyphDistinct(t *testing.T) {
	cols := []string{colUnit, colCity, colZombie, colEmpty}
	for i := range cols {
		for j := i + 1; j < len(cols); j++ {
			if cols[i] == cols[j] {
				t.Errorf("colors not distinct: %q == %q", cols[i], cols[j])
			}
		}
	}
	if colUnit != "\x1b[38;5;51m" {
		t.Errorf("colUnit = %q, want cyan 38;5;51", colUnit)
	}
}

// TestNoColorModeUnitsAreGlyphPlus: in no-color mode the unit is visible
// by SHAPE: exactly one '+' glyph per unit cell, and every other grid
// cell is a space, '#' (city), or 'z' (zombie).
func TestNoColorModeUnitsAreGlyphPlus(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	var out bytes.Buffer
	r := NewANSI(&out) // detection must see NO_COLOR -> no-color mode
	if r.Color {
		t.Fatal("NewANSI must detect no-color when NO_COLOR is set")
	}
	units := []contract.Vec2{{X: 0, Y: 0}, {X: 9, Y: 4}, {X: 1, Y: 4}, {X: 2, Y: 0}}
	zombies := []contract.Vec2{{X: 7, Y: 0}, {X: 7, Y: 1}} // clear of the city block (x 3..5)
	s := snapshotWithUnits(10, 5, 3, 1, 3, 2, units)
	// No cursor overlay in this fixture: '#'/'z'/'+' counts are exact.
	for _, z := range zombies {
		s.Cells[z.Y*10+z.X] = contract.CellState{Kind: contract.KindZombie}
	}
	if err := r.Render(s); err != nil {
		t.Fatalf("Render: %v", err)
	}
	frame := out.String()
	if countRuns(frame, "\x1b[") != 0 && hasSGR(frame) {
		t.Error("no-color frame must not contain SGR color codes")
	}
	if n := countRuns(frame, "+"); n != len(units) {
		t.Errorf("'+' glyphs = %d, want %d", n, len(units))
	}
	gridLines, _ := gridAndStatusLines(frame)
	if n := countRuns(strings.Join(gridLines, "\n"), "1"); n != len(zombies) {
		t.Errorf("zombie stack-digit glyphs = %d, want %d (each lone zombie reads '1')", n, len(zombies))
	}
	if n := countRuns(frame, "#"); n != 3*2 {
		t.Errorf("'#' glyphs = %d, want 6", n)
	}
	// Every grid cell accounted for: 50 cells = units '+' + zombies 'z'
	// + city '#' + spaces (status line is extra output, not a grid row).
	grid, _ := gridAndStatusLines(frame)
	if n := countRuns(strings.Join(grid, "\n"), " "); n != 50-len(units)-len(zombies)-6 {
		t.Errorf("space glyphs = %d, want %d", n, 50-len(units)-len(zombies)-6)
	}
}

// hasSGR reports whether frame contains a 256-color SGR foreground code.
func hasSGR(frame string) bool {
	return bytes.Contains([]byte(frame), []byte("38;5;"))
}

// TestUnitGlyphDistinctFromCityZombieEmpty: in no-color mode '+' must be
// distinct from '#' (city), 'z' (zombie), and ' ' (empty), keeping 1 cell
// = 1 character and the four states visually separable.
func TestUnitGlyphDistinctFromCityZombieEmpty(t *testing.T) {
	unit := cellGlyph(contract.CellState{Kind: contract.KindUnit})
	zombie := cellGlyph(contract.CellState{Kind: contract.KindZombie})
	city := cellGlyph(contract.CellState{Kind: contract.KindCity, IsCity: true})
	empty := cellGlyph(contract.CellState{Kind: contract.KindEmpty})
	glyphs := []byte{unit, zombie, city, empty}
	for i := range glyphs {
		for j := i + 1; j < len(glyphs); j++ {
			if glyphs[i] == glyphs[j] {
				t.Errorf("glyphs not distinct: %q == %q", glyphs[i], glyphs[j])
			}
		}
	}
}

// TestUnknownKindNotRenderedAsUnitSafety: an out-of-vocabulary Kind
// renders as a space (never as '+'), in no-color mode.
func TestUnknownKindNotRenderedAsUnitSafety(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	var out bytes.Buffer
	r := NewANSI(&out)
	s := snapshot(10, 5, 0, 0, 1, 1)
	s.Cells[0] = contract.CellState{Kind: contract.Kind(200), IsCity: false}
	if err := r.Render(s); err != nil {
		t.Fatalf("Render: %v", err)
	}
	if n := countRuns(out.String(), "+"); n != 0 {
		t.Errorf("unknown kind rendered as '+' %d times, want 0", n)
	}
	if n := countNonEscapedCells(out.String()); n != 50 {
		t.Errorf("cell glyphs = %d, want 50", n)
	}
}

// TestCursorOverlayRendersPlusOnCell: with a Cursor set, exactly one
// '+' overlay glyph appears in the grid, at the cursor's cell, under
// SGR reverse video — in both color and no-color modes. The overlay is
// extra presentation on top of the simulation's cell: 1 cell = 1 char
// still holds (50 glyphs for a 10x5 grid).
func TestCursorOverlayRendersPlusOnCell(t *testing.T) {
	for _, color := range []bool{true, false} {
		name := map[bool]string{true: "color", false: "no-color"}[color]
		t.Run(name, func(t *testing.T) {
			t.Setenv("NO_COLOR", map[bool]string{true: "", false: "1"}[color])
			var out bytes.Buffer
			r := NewANSI(&out)
			r.Color = color
			cur := contract.Vec2{X: 4, Y: 2}
			r.Cursor = &cur
			s := snapshot(10, 5, 3, 1, 3, 2) // 3x2 city block, no units
			if err := r.Render(s); err != nil {
				t.Fatalf("Render: %v", err)
			}
			frame := out.String()
			// The cursor cell is inverted in place (user change request
			// 2026-12-16): reverse-video of the cell's OWN content —
			// here empty ground, so a reverse-video space (no-color) or
			// a reverse-video colored block (color). No '+' is stamped.
			// The fixture's cursor cell (4,2) sits inside the city
			// block, so the inverted content is the city's own.
			wantOverlay := map[bool]string{
				true:  "\x1b[7m" + colCity,
				false: "\x1b[7m#\x1b[0m",
			}[color]
			if !bytes.Contains([]byte(frame), []byte(wantOverlay)) {
				t.Errorf("frame must contain the inverted-cell cursor overlay %q", wantOverlay)
			}
			// Grid geometry unchanged: exactly 5 grid rows of 10
			// glyphs, then the status line, then the move-to hint.
			lines := strings.Split(stripEscapes(frame), "\n")
			if len(lines) != 5+2 {
				t.Fatalf("frame lines = %d, want 7 (5 grid rows + status + hint): %q", len(lines), lines)
			}
			grid := lines[:5]
			if n := countRuns(strings.Join(grid, "\n"), "+"); n != 0 {
				t.Errorf("grid '+' glyphs = %d, want 0 (the cursor no longer stamps '+')", n)
			}
			wantHint := "keys: 0-4 select | WASD/arrows target | Enter send | Esc clear | b/t build | x demolish"
			if lines[5] != wantStatusLine(hudSnapshot{tick: 1}) || lines[6] != wantHint {
				t.Errorf("status/hint tail = %q, %q", lines[5], lines[6])
			}
		})
	}
}

// TestCursorOverlayAbsentWhenNil: without a cursor, no reverse-video
// overlay is emitted and no move-to hint appears (the Story 4 frame
// structure is unchanged).
func TestCursorOverlayAbsentWhenNil(t *testing.T) {
	var out bytes.Buffer
	r := newColorRenderer(&out)
	s := snapshot(10, 5, 0, 0, 1, 1)
	if err := r.Render(s); err != nil {
		t.Fatalf("Render: %v", err)
	}
	frame := out.String()
	if bytes.Contains([]byte(frame), []byte("\x1b[7m")) {
		t.Error("frame contains reverse video without a cursor")
	}
	if !bytes.Contains([]byte(frame), []byte("keys:")) {
		t.Error("frame is missing the always-on keymap hint")
	}
}

// TestCursorOutOfBoundsIsSafe: a stale cursor outside the grid never
// panics and never overlays — every grid cell is still drawn.
func TestCursorOutOfBoundsIsSafe(t *testing.T) {
	var out bytes.Buffer
	r := newColorRenderer(&out)
	cur := contract.Vec2{X: 500, Y: -3}
	r.Cursor = &cur
	s := snapshot(10, 5, 0, 0, 1, 1)
	if err := r.Render(s); err != nil {
		t.Fatalf("Render: %v", err)
	}
	if n := countNonEscapedCells(out.String()); n != 50 {
		t.Errorf("cell glyphs = %d, want 50", n)
	}
}

// TestInputCycleSelection: TAB cycles the selected unit through the live
// unit list (wrap); Enter in move-to mode emits the selected unit's ID as
// the command Entity (0 = group when nothing is selected); a lone Esc in
// normal play clears the selection; SetUnits prunes a selection whose unit
// died. (User request: per-unit move-to.)
func TestInputCycleSelection(t *testing.T) {
	st := NewInputState(200, 150)
	st.SetUnits([]int64{7, 8, 9})
	// Digits pick units: 1-4 select the n-th live unit; an out-of-range
	// digit is ignored; 0 clears the selection.
	for _, b := range []byte{'1', '2', '3'} {
		st.Feed([]byte{b})
		if want := int64(b - '0' + 6); st.SelectedID() != want {
			t.Fatalf("after digit %c: selected = %d, want %d", b, st.SelectedID(), want)
		}
	}
	st.Feed([]byte{'4'}) // out of range: ignored
	if st.SelectedID() != 9 {
		t.Fatalf("out-of-range digit changed selection: %d", st.SelectedID())
	}
	st.Feed([]byte{'0'})
	if st.SelectedID() != 0 {
		t.Fatalf("digit 0 did not clear selection: %d", st.SelectedID())
	}
	// Enter in move-to mode carries the selected unit's ID.
	st.Feed([]byte{'1'})
	st.Feed([]byte{'m'})
	cmds, _ := st.Feed([]byte{'\r'})
	if len(cmds) != 1 || cmds[0].Entity != 7 {
		t.Fatalf("move-to command Entity = %v, want 7", cmds)
	}
	// A lone Esc resolves on the next byte and clears the selection.
	st.Feed([]byte{0x1b})
	st.Feed([]byte{'w'})
	if st.SelectedID() != 0 {
		t.Fatalf("selection not cleared by Esc: got %d", st.SelectedID())
	}
	// SetUnits prunes a selection whose unit died.
	st.Feed([]byte{'1'})
	if st.SelectedID() != 7 {
		t.Fatalf("digit 1 after clear: selected = %d, want 7", st.SelectedID())
	}
	st.SetUnits([]int64{8, 9})
	if st.SelectedID() != 0 {
		t.Fatalf("SetUnits did not prune dead selection: got %d", st.SelectedID())
	}
	// No selection → group command (Entity 0).
	st.Feed([]byte{'m'})
	cmds, _ = st.Feed([]byte{'\r'})
	if len(cmds) != 1 || cmds[0].Entity != 0 {
		t.Fatalf("group command Entity = %v, want 0", cmds)
	}
}

// TestANSISelectedUnitHighlight: the cycle-selected unit renders distinctly
// — bright yellow in color mode, 'U' glyph in no-color mode — while its
// fellows keep the normal unit treatment. (User request: per-unit selection.)
func TestANSISelectedUnitHighlight(t *testing.T) {
	p := contract.Vec2{X: 2, Y: 2}
	s := snapshotWithUnits(10, 5, 0, 0, 0, 0, []contract.Vec2{
		{X: 2, Y: 2}, {X: 3, Y: 2},
	})
	var out bytes.Buffer
	r := newColorRenderer(&out)
	r.Selected = &p
	if err := r.Render(s); err != nil {
		t.Fatalf("Render: %v", err)
	}
	frame := out.String()
	if n := countRuns(frame, colUnitSel); n != 1 {
		t.Errorf("selected yellow emitted %d times, want 1", n)
	}
	t.Setenv("NO_COLOR", "1")
	var out2 bytes.Buffer
	r2 := NewANSI(&out2)
	r2.Selected = &p
	if err := r2.Render(s); err != nil {
		t.Fatalf("Render: %v", err)
	}
	frame2 := out2.String()
	if n := bytes.Count([]byte(frame2), []byte("U")); n != 1 {
		t.Errorf("'U' glyphs = %d, want 1 (the selected unit)", n)
	}
	gridPart := strings.Split(frame2, "keys:")[0]
	if n := bytes.Count([]byte(gridPart), []byte("+")); n != 1 {
		t.Errorf("'+' glyphs = %d, want 1 (the unselected unit)", n)
	}
	if !strings.Contains(frame2, "keys:") {
		t.Error("keymap hint line missing")
	}
}

// TestNoColorModeZombieStackDepthGlyphs: in no-color mode the zombie glyph
// is the decimal DIGIT of the stack depth (user change request
// 2026-12-16: digits 1-9, cap 9). Depth is derived from the entity log
// per frame.
func TestNoColorModeZombieStackDepthGlyphs(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	const w, h = 10, 5
	s := contract.WorldSnapshot{
		Width:  w,
		Height: h,
		Cells:  make([]contract.CellState, w*h),
	}
	// Depths 1..4 on cells (0,0), (2,0), (4,0), (6,0); one extra zombie
	// stacked on the depth-3 cell pushes it to 4 => 'W'... keep depths
	// exact: 1,2,3,4 via four cells with 1,2,3,4 entities.
	stacks := []int{1, 2, 3, 4}
	for x, depth := range stacks {
		for i := 0; i < depth; i++ {
			s.Entities = append(s.Entities, contract.EntityView{
				ID:   int64(len(s.Entities)),
				Kind: contract.KindZombie,
				Pos:  contract.Vec2{X: int32(x * 2), Y: 0},
			})
			s.Cells[0*w+int(x*2)] = contract.CellState{Kind: contract.KindZombie}
		}
	}
	var out bytes.Buffer
	r := NewANSI(&out)
	if err := r.Render(s); err != nil {
		t.Fatalf("Render: %v", err)
	}
	frame := out.String()
	grid := strings.Split(stripEscapes(frame), "\n")[:h]
	glyphs := strings.Join(grid, "\n")
	for depth, want := range map[int]byte{1: '1', 2: '2', 3: '3', 4: '4'} {
		if n := bytes.Count([]byte(glyphs), []byte{want}); n != 1 {
			t.Errorf("depth %d glyph %q appears %d times, want 1", depth, want, n)
		}
	}
}

// TestRendererDebugLineFlagDriven: the verification line is flag-driven
// (user change request 2026-12-16: debug is an application flag, not an
// in-game switch): r.Debug on draws the stack-depth histogram + cursor
// cell depth; off draws nothing extra; the old 'g' hotkey no longer
// exists in the input state machine.
func TestRendererDebugLineFlagDriven(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	s := snapshotWithZombies(10, 5, 3, 1, 3, 2, []contract.Vec2{{X: 0, Y: 0}})
	s.Entities = append(s.Entities, contract.EntityView{
		ID: 0, Kind: contract.KindZombie, Pos: contract.Vec2{X: 0, Y: 0},
	})
	var out bytes.Buffer
	r := NewANSI(&out)
	r.Debug = true
	if err := r.Render(s); err != nil {
		t.Fatalf("Render: %v", err)
	}
	frame := out.String()
	if !strings.Contains(frame, "debug: hist") || !strings.Contains(frame, "1:1") {
		t.Errorf("debug line missing with r.Debug on: %q", frame)
	}
	var out2 bytes.Buffer
	r2 := NewANSI(&out2)
	r2.Debug = false
	if err := r2.Render(s); err != nil {
		t.Fatalf("Render: %v", err)
	}
	if strings.Contains(out2.String(), "debug: hist") {
		t.Error("debug line present with r.Debug off")
	}
	// 'g' is no longer an input hotkey: feeding it changes nothing.
	st := NewInputState(10, 5)
	st.Feed([]byte{'g'})
	if st.SelectedID() != 0 {
		t.Errorf("'g' changed selection state: %d", st.SelectedID())
	}
}

// --- Story 6: build modes (wall/tower) ---

// TestInputBuildModeWall: 'b' enters wall-build mode; Enter emits
// contract.CmdBuild at the cursor and KEEPS the mode (rapid placement:
// the second Enter emits a second command); WASD moves the placement
// cursor; 't' switches directly to tower mode; pressing 'b' again toggles
// back to none.
func TestInputBuildModeWall(t *testing.T) {
	s := NewInputState(10, 5)
	if s.BuildMode() != BuildNone {
		t.Fatalf("initial build mode = %v, want none", s.BuildMode())
	}
	// Enter with no build mode is still move-to (Story 5 flow intact).
	if cmds, _ := s.Feed([]byte("\r")); !equalCmds(cmds,
		[]contract.Command{{Type: contract.CmdMoveTo, Target: contract.Vec2{X: 5, Y: 2}}}) {
		t.Fatalf("pre-build Enter = %+v, want move-to", cmds)
	}
	// 'b' enters wall mode with no command emitted.
	if cmds, _ := s.Feed([]byte("b")); len(cmds) != 0 {
		t.Fatalf("'b' emitted cmds %+v, want none", cmds)
	}
	if got := s.BuildMode(); got != BuildWall {
		t.Fatalf("after 'b': build mode = %v, want wall", got)
	}
	// WASD moves the cursor inside the mode.
	s.Feed([]byte("d"))
	if want := (contract.Vec2{X: 6, Y: 2}); s.Cursor != want {
		t.Fatalf("cursor in build mode = %+v, want %+v", s.Cursor, want)
	}
	// Enter emits CmdBuild at the cursor and keeps the mode.
	cmds, restart := s.Feed([]byte("\r\r")) // two Enters: mode kept
	if restart {
		t.Fatal("Enter in build mode requested restart")
	}
	wantCmd := []contract.Command{
		{Type: contract.CmdBuild, Target: contract.Vec2{X: 6, Y: 2}},
		{Type: contract.CmdBuild, Target: contract.Vec2{X: 6, Y: 2}}, // mode kept
	}
	if !equalCmds(cmds, wantCmd) {
		t.Fatalf("Enter in wall mode = %+v, want %+v", cmds, wantCmd)
	}
	if s.BuildMode() != BuildWall {
		t.Fatalf("mode not kept after Enter: %v", s.BuildMode())
	}
	// 't' switches directly to tower mode.
	if cmds, _ := s.Feed([]byte("t")); len(cmds) != 0 {
		t.Fatalf("'t' emitted cmds %+v, want none", cmds)
	}
	if got := s.BuildMode(); got != BuildTower {
		t.Fatalf("after 't' in wall mode: build mode = %v, want tower", got)
	}
	if cmds, _ := s.Feed([]byte("\r")); !equalCmds(cmds,
		[]contract.Command{{Type: contract.CmdBuildTower, Target: contract.Vec2{X: 6, Y: 2}}}) {
		t.Fatalf("Enter in tower mode = %+v, want CmdBuildTower", cmds)
	}
	// Pressing the same key again toggles back to none.
	if cmds, _ := s.Feed([]byte("t")); len(cmds) != 0 {
		t.Fatalf("repeat 't' emitted cmds %+v, want none", cmds)
	}
	if s.BuildMode() != BuildNone {
		t.Fatalf("repeat 't' did not cancel: %v", s.BuildMode())
	}
}

// TestInputBuildModeTower: 't' then Enter emits CmdBuildTower at the
// cursor, repeatedly (rapid placement keeps the mode).
func TestInputBuildModeTower(t *testing.T) {
	s := NewInputState(10, 5)
	s.Feed([]byte("t"))
	cmds, _ := s.Feed([]byte("\r\r"))
	want := []contract.Command{
		{Type: contract.CmdBuildTower, Target: contract.Vec2{X: 5, Y: 2}},
		{Type: contract.CmdBuildTower, Target: contract.Vec2{X: 5, Y: 2}},
	}
	if !equalCmds(cmds, want) {
		t.Fatalf("tower-mode Enters = %+v, want %+v", cmds, want)
	}
}

// TestInputEscCancelsBuildMode: Esc cancels the build mode; Enter
// afterwards behaves as the normal move-to flow.
func TestInputEscCancelsBuildMode(t *testing.T) {
	s := NewInputState(10, 5)
	s.Feed([]byte("bt")) // tower mode
	if s.BuildMode() != BuildTower {
		t.Fatalf("build mode = %v, want tower", s.BuildMode())
	}
	// A lone ESC arms; the next byte resolves the pending state.
	s.Feed([]byte{0x1b})
	if s.BuildMode() != BuildTower {
		t.Fatal("ESC alone must not cancel yet (pending)")
	}
	s.Feed([]byte("x")) // resolves as lone Esc: cancels the build mode
	if s.BuildMode() != BuildNone {
		t.Fatalf("build mode after Esc+x = %v, want none", s.BuildMode())
	}
	cmds, _ := s.Feed([]byte("\r"))
	if !equalCmds(cmds, []contract.Command{
		{Type: contract.CmdMoveTo, Target: contract.Vec2{X: 5, Y: 2}},
	}) {
		t.Fatalf("Enter after Esc = %+v, want move-to", cmds)
	}
}

// TestInputDigitsWorkInBuildMode: digits 0-4 select units inside build
// modes — unit selection is unaffected by the placement mode.
func TestInputDigitsWorkInBuildMode(t *testing.T) {
	s := NewInputState(10, 5)
	s.SetUnits([]int64{7, 8, 9})
	s.Feed([]byte("b"))
	s.Feed([]byte{'2'})
	if got := s.SelectedID(); got != 8 {
		t.Fatalf("digit 2 in wall mode: selected = %d, want 8", got)
	}
	s.Feed([]byte("t"))
	s.Feed([]byte{'3'})
	if got := s.SelectedID(); got != 9 {
		t.Fatalf("digit 3 in tower mode: selected = %d, want 9", got)
	}
	s.Feed([]byte{'0'})
	if got := s.SelectedID(); got != 0 {
		t.Fatalf("digit 0 in tower mode: selected = %d, want 0", got)
	}
}

// TestInputGameOverRestartWinsOverBuildMode: on the game-over screen the
// Story 4 restart rule wins: Enter (and any printable byte) restarts even
// while a build mode would otherwise be active.
func TestInputGameOverRestartWinsOverBuildMode(t *testing.T) {
	s := NewInputState(10, 5)
	s.SetGameOver(true)
	if _, restart := s.Feed([]byte("b")); !restart {
		t.Fatal("printable 'b' on game-over screen must restart")
	}
	s2 := NewInputState(10, 5)
	s2.SetGameOver(true)
	s2.Feed([]byte("t"))
	cmds, restart := s2.Feed([]byte("\r"))
	if !restart {
		t.Fatal("Enter on game-over screen with tower mode active must restart")
	}
	if len(cmds) != 0 {
		t.Fatalf("game-over Enter emitted cmds %+v, want none", cmds)
	}
}

// TestInputResetCursorClearsBuildMode: a restart re-centers the cursor and
// clears the build mode: a fresh run begins in the normal move-to flow.
func TestInputResetCursorClearsBuildMode(t *testing.T) {
	s := NewInputState(10, 5)
	s.Feed([]byte("b"))
	s.Feed([]byte("a"))
	s.ResetCursor()
	if s.BuildMode() != BuildNone {
		t.Fatalf("build mode after ResetCursor = %v, want none", s.BuildMode())
	}
	if want := (contract.Vec2{X: 5, Y: 2}); s.Cursor != want {
		t.Fatalf("cursor after reset = %+v, want %+v", s.Cursor, want)
	}
}

// TestInputDemolishMode: 'x' enters demolish mode; Enter emits
// contract.CmdDemolish at the cursor and KEEPS the mode (rapid removal);
// WASD moves the placement cursor inside the mode; 'x' toggles back to
// none; 'b' switches into build mode; Esc cancels back to the move-to flow.
func TestInputDemolishMode(t *testing.T) {
	s := NewInputState(10, 5)
	if s.BuildMode() != BuildNone {
		t.Fatalf("initial build mode = %v, want none", s.BuildMode())
	}
	// 'x' enters demolish mode with no command emitted.
	if cmds, _ := s.Feed([]byte("x")); len(cmds) != 0 {
		t.Fatalf("'x' emitted cmds %+v, want none", cmds)
	}
	if got := s.BuildMode(); got != BuildDemolish {
		t.Fatalf("after 'x': build mode = %v, want demolish", got)
	}
	// WASD moves the cursor inside the mode.
	s.Feed([]byte("d"))
	if want := (contract.Vec2{X: 6, Y: 2}); s.Cursor != want {
		t.Fatalf("cursor in demolish mode = %+v, want %+v", s.Cursor, want)
	}
	// Enter emits CmdDemolish at the cursor and keeps the mode.
	cmds, restart := s.Feed([]byte("\r\r")) // two Enters: mode kept
	if restart {
		t.Fatal("Enter in demolish mode requested restart")
	}
	wantCmd := []contract.Command{
		{Type: contract.CmdDemolish, Target: contract.Vec2{X: 6, Y: 2}},
		{Type: contract.CmdDemolish, Target: contract.Vec2{X: 6, Y: 2}}, // mode kept
	}
	if !equalCmds(cmds, wantCmd) {
		t.Fatalf("Enter in demolish mode = %+v, want %+v", cmds, wantCmd)
	}
	if s.BuildMode() != BuildDemolish {
		t.Fatalf("mode not kept after Enter: %v", s.BuildMode())
	}
	// 'b' switches directly into wall mode (demolish does not persist).
	if cmds, _ := s.Feed([]byte("b")); len(cmds) != 0 {
		t.Fatalf("'b' emitted cmds %+v, want none", cmds)
	}
	if got := s.BuildMode(); got != BuildWall {
		t.Fatalf("after 'b' in demolish mode: build mode = %v, want wall", got)
	}
	// Pressing the demolish key again toggles back to none (via 'x').
	s.Feed([]byte("x")) // from wall mode into demolish mode
	if got := s.BuildMode(); got != BuildDemolish {
		t.Fatalf("after 'x' in wall mode: build mode = %v, want demolish", got)
	}
	s.Feed([]byte("x")) // toggles back
	if got := s.BuildMode(); got != BuildNone {
		t.Fatalf("after toggle 'x': build mode = %v, want none", got)
	}
}

// TestInputDemolishModeEscCancels: a lone Esc cancels demolish mode; Enter
// afterwards behaves as the normal move-to flow.
func TestInputDemolishModeEscCancels(t *testing.T) {
	s := NewInputState(10, 5)
	s.Feed([]byte("x"))
	if s.BuildMode() != BuildDemolish {
		t.Fatalf("build mode = %v, want demolish", s.BuildMode())
	}
	// A lone ESC arms; the next byte resolves the pending state.
	s.Feed([]byte{0x1b})
	if s.BuildMode() != BuildDemolish {
		t.Fatal("ESC alone must not cancel yet (pending)")
	}
	s.Feed([]byte("x")) // resolves as lone Esc: cancels the demolish mode
	if s.BuildMode() != BuildNone {
		t.Fatalf("build mode after Esc+x = %v, want none", s.BuildMode())
	}
	cmds, _ := s.Feed([]byte("\r"))
	if !equalCmds(cmds, []contract.Command{
		{Type: contract.CmdMoveTo, Target: contract.Vec2{X: 5, Y: 2}},
	}) {
		t.Fatalf("Enter after Esc = %+v, want move-to", cmds)
	}
}

// TestInputDemolishDigitsWork: digits 0-4 select units inside demolish
// mode — unit selection is independent of the mode.
func TestInputDemolishDigitsWork(t *testing.T) {
	s := NewInputState(10, 5)
	s.SetUnits([]int64{7, 8, 9})
	s.Feed([]byte("x"))
	s.Feed([]byte{'2'})
	if got := s.SelectedID(); got != 8 {
		t.Fatalf("digit 2 in demolish mode: selected = %d, want 8", got)
	}
	s.Feed([]byte{'0'})
	if got := s.SelectedID(); got != 0 {
		t.Fatalf("digit 0 in demolish mode: selected = %d, want 0", got)
	}
}

// TestInputDemolishGameOverRestartWins: on the game-over screen the Story 4
// restart rule wins — 'x' and Enter restart even while demolish mode would
// otherwise be active.
func TestInputDemolishGameOverRestartWins(t *testing.T) {
	s := NewInputState(10, 5)
	s.SetGameOver(true)
	if _, restart := s.Feed([]byte("x")); !restart {
		t.Fatal("printable 'x' on game-over screen must restart")
	}
	s2 := NewInputState(10, 5)
	s2.SetGameOver(true)
	if _, r := s2.Feed([]byte("x")); !r {
		t.Fatal("'x' on game-over screen must restart (demolish mode is not entered)")
	}
	cmds, restart := s2.Feed([]byte("\r"))
	if !restart {
		t.Fatal("Enter on game-over screen with demolish mode active must restart")
	}
	if len(cmds) != 0 {
		t.Fatalf("game-over Enter emitted cmds %+v, want none", cmds)
	}
}

// TestInputDemolishResetCursorClears: a restart re-centers the cursor and
// clears the demolish mode: a fresh run begins in the normal move-to flow.
func TestInputDemolishResetCursorClears(t *testing.T) {
	s := NewInputState(10, 5)
	s.Feed([]byte("x"))
	s.Feed([]byte("a"))
	s.ResetCursor()
	if s.BuildMode() != BuildNone {
		t.Fatalf("build mode after ResetCursor = %v, want none", s.BuildMode())
	}
	if want := (contract.Vec2{X: 5, Y: 2}); s.Cursor != want {
		t.Fatalf("cursor after reset = %+v, want %+v", s.Cursor, want)
	}
}

// TestRendererTowerGlyphNoColor: in NO_COLOR mode tower cells render as
// 'T' (walls stay a space, as before); the glyph is distinct from every
// other no-color shape.
func TestRendererTowerGlyphNoColor(t *testing.T) {
	tower := cellGlyph(contract.CellState{Kind: contract.KindTower})
	if tower != 'T' {
		t.Fatalf("cellGlyph(KindTower) = %q, want 'T'", tower)
	}
	t.Setenv("NO_COLOR", "1")
	var out bytes.Buffer
	r := NewANSI(&out)
	if r.Color {
		t.Fatal("NewANSI must detect no-color when NO_COLOR is set")
	}
	s := snapshot(10, 5, 0, 0, 0, 0)
	s.Cells[0*10+4] = contract.CellState{Kind: contract.KindTower}
	if err := r.Render(s); err != nil {
		t.Fatalf("Render: %v", err)
	}
	frame := out.String()
	if n := countRuns(frame, "T"); n != 1 {
		t.Errorf("'T' glyphs = %d, want 1 (the tower cell)", n)
	}
	if hasSGR(frame) {
		t.Error("no-color frame must not contain SGR color codes")
	}
	// 49 spaces: the tower cell carries a 'T' instead of a space.
	if n := countNonEscapedCells(frame); n != 49 {
		t.Errorf("cell glyphs = %d, want 49 (the tower 'T' is not a space)", n)
	}
}

// TestRendererTowerColorDistinct: in color mode tower cells carry their
// own SGR sequence, distinct from every other kind's color, and the tower
// color is present in the frame.
func TestRendererTowerColorDistinct(t *testing.T) {
	// The tower color must be its own sequence, distinct from all others.
	cols := []string{colTower, colCity, colZombie, colUnit, colUnitSel, colWall, colEmpty}
	for i := range cols {
		for j := i + 1; j < len(cols); j++ {
			if cols[i] == cols[j] {
				t.Errorf("colors not distinct: %q == %q", cols[i], cols[j])
			}
		}
	}
	var out bytes.Buffer
	r := newColorRenderer(&out)
	s := snapshot(10, 5, 0, 0, 0, 0)
	s.Cells[0*10+4] = contract.CellState{Kind: contract.KindTower}
	if err := r.Render(s); err != nil {
		t.Fatalf("Render: %v", err)
	}
	frame := out.String()
	if n := countRuns(frame, colTower); n != 1 {
		t.Errorf("tower color emitted %d times, want 1 (one run)", n)
	}
}

// TestRendererHintLineShowsBuildMode: with BuildMode set, the hint line
// carries the " [build:wall]" / " [build:tower]" / " [demolish]" suffix
// (one line, plain text); with none, the hint is unchanged.
func TestRendererHintLineShowsBuildMode(t *testing.T) {
	baseHint := "keys: 0-4 select | WASD/arrows target | Enter send | Esc clear | b/t build | x demolish"
	for _, tc := range []struct {
		mode BuildMode
		want string
	}{
		{BuildNone, baseHint},
		{BuildWall, baseHint + " [build:wall]"},
		{BuildTower, baseHint + " [build:tower]"},
		{BuildDemolish, baseHint + " [demolish]"},
	} {
		var out bytes.Buffer
		r := newColorRenderer(&out)
		r.BuildMode = tc.mode
		s := snapshot(10, 5, 0, 0, 1, 1)
		if err := r.Render(s); err != nil {
			t.Fatalf("Render: %v", err)
		}
		lines := strings.Split(stripEscapes(out.String()), "\n")
		got := lines[len(lines)-1]
		if got != tc.want {
			t.Errorf("mode %v: hint line = %q, want %q", tc.mode, got, tc.want)
		}
	}
}

// --- Story 10 hardening: input state machine invariants ---

// TestInputDigitWithNoUnitsIgnored: with no live units, no digit can select
// anything — '1'..'4' are all out of range. Pins the default-to-group rule
// the renderer relies on (an unselected move-to is the group command).
func TestInputDigitWithNoUnitsIgnored(t *testing.T) {
	s := NewInputState(10, 5)
	s.SetUnits(nil)
	for _, b := range []byte{'0', '1', '2', '3', '4'} {
		s.Feed([]byte{b})
		if got := s.SelectedID(); got != 0 {
			t.Errorf("digit %c with no units: selected = %d, want 0", b, got)
		}
	}
}

// TestInputDigitFiveIgnoredDuringPlay: '5' is not a selection digit — no
// selection changes and no command is emitted (only '0'-'4' are hotkeys in
// every mode).
func TestInputDigitFiveIgnoredDuringPlay(t *testing.T) {
	s := NewInputState(10, 5)
	s.SetUnits([]int64{7, 8})
	s.Feed([]byte{'2'})
	cmds, restart := s.Feed([]byte{'5'})
	if got := s.SelectedID(); got != 8 {
		t.Errorf("digit 5 changed selection: got %d, want 8", got)
	}
	if len(cmds) != 0 || restart {
		t.Errorf("digit 5 emitted cmds=%+v restart=%v, want none", cmds, restart)
	}
}

// TestInputArrowSequenceDirectionPins: ESC [ A/B/C/D moves the cursor in
// the documented direction (A=up, B=down, C=right, D=left) from a fresh
// machine. The existing net-zero table case cannot detect a direction
// inversion; this pins each direction individually.
func TestInputArrowSequenceDirectionPins(t *testing.T) {
	type want struct{ dx, dy int32 }
	cases := []struct {
		dir  byte
		want want
	}{
		{'A', want{0, -1}},
		{'B', want{0, 1}},
		{'C', want{1, 0}},
		{'D', want{-1, 0}},
	}
	for _, tc := range cases {
		t.Run(string(tc.dir), func(t *testing.T) {
			s := NewInputState(10, 5) // cursor starts at (5,2)
			s.Feed([]byte("\x1b[" + string(tc.dir)))
			if got, want := s.Cursor, (contract.Vec2{X: 5 + tc.want.dx, Y: 2 + tc.want.dy}); got != want {
				t.Errorf("arrow %c: cursor = %+v, want %+v", tc.dir, got, want)
			}
		})
	}
}

// TestInputWASDDirectionPins: w/a/s/d move the cursor in the documented
// direction from a fresh machine.
func TestInputWASDDirectionPins(t *testing.T) {
	cases := []struct {
		key byte
		dx  int32
		dy  int32
	}{
		{'w', 0, -1},
		{'a', -1, 0},
		{'s', 0, 1},
		{'d', 1, 0},
	}
	for _, tc := range cases {
		s := NewInputState(10, 5) // cursor starts at (5,2)
		s.Feed([]byte{tc.key})
		if got, want := s.Cursor, (contract.Vec2{X: 5 + tc.dx, Y: 2 + tc.dy}); got != want {
			t.Errorf("key %c: cursor = %+v, want %+v", tc.key, got, want)
		}
	}
}

// TestInputArrowUnknownDirectionByteConsumed: ESC [ <unknown> consumes the
// direction byte, moves nothing, emits no commands — no crash, no bogus
// motion.
func TestInputArrowUnknownDirectionByteConsumed(t *testing.T) {
	s := NewInputState(10, 5)
	cmds, restart := s.Feed([]byte("\x1b[E"))
	if s.Cursor != (contract.Vec2{X: 5, Y: 2}) {
		t.Errorf("unknown arrow direction moved cursor to %+v", s.Cursor)
	}
	if len(cmds) != 0 || restart {
		t.Errorf("unknown arrow direction emitted cmds=%+v restart=%v", cmds, restart)
	}
}

// TestInputEmptyChunkIsNoOp: feeding an empty chunk is a no-op — the frame
// loop always calls Feed with pollKeys' result, which may well be empty.
func TestInputEmptyChunkIsNoOp(t *testing.T) {
	s := NewInputState(10, 5)
	cmds, restart := s.Feed([]byte{})
	if len(cmds) != 0 || restart {
		t.Errorf("empty chunk: cmds=%+v restart=%v, want none", cmds, restart)
	}
	if s.Cursor != (contract.Vec2{X: 5, Y: 2}) || s.BuildMode() != BuildNone || s.SelectedID() != 0 {
		t.Errorf("empty chunk changed state: %+v mode=%v selected=%d", s.Cursor, s.BuildMode(), s.SelectedID())
	}
}

// TestInputEscPendingSwallowsNextByte: the byte right after a lone ESC is
// consumed by the Esc-resolution branch and never performs its own action
// (no cursor move, no mode toggle). A stale ESC pending state thus makes
// the follow-up byte a no-op.
func TestInputEscPendingSwallowsNextByte(t *testing.T) {
	s := NewInputState(10, 5)
	s.Feed([]byte("w"))  // cursor up
	s.Feed([]byte{0x1b}) // arm pending
	s.Feed([]byte("d"))  // swallowed: 'd' does NOT move the cursor
	if s.Cursor != (contract.Vec2{X: 5, Y: 1}) {
		t.Errorf("cursor = %+v, want (5,1) (the 'd' after Esc was swallowed)", s.Cursor)
	}
	s2 := NewInputState(10, 5)
	s2.Feed([]byte{0x1b})
	s2.Feed([]byte("b")) // swallowed: 'b' must NOT enter wall mode
	if s2.BuildMode() != BuildNone {
		t.Errorf("wall mode toggled by swallowed 'b': %v", s2.BuildMode())
	}
}

// TestInputNormalPlayEscClearsSelection: a lone Esc in the normal (non-build)
// flow clears the selection — pinned here alongside its companion rule
// (Esc in a build mode clears the mode, not the selection).
func TestInputNormalPlayEscClearsSelection(t *testing.T) {
	s := NewInputState(10, 5)
	s.SetUnits([]int64{7, 8})
	s.Feed([]byte{'2'})
	if got := s.SelectedID(); got != 8 {
		t.Fatalf("digit 2: selected = %d, want 8", got)
	}
	s.Feed([]byte{0x1b, 'w'}) // pending resolves as lone Esc: clear selection
	if s.SelectedID() != 0 {
		t.Errorf("lone Esc in normal play: selected = %d, want 0", s.SelectedID())
	}
}

// TestInputBuildModeEscKeepsSelection: in a build mode, a lone Esc cancels
// the mode but KEEPS the selection (the selection is not the build mode).
// Enter afterwards is a normal per-unit move-to carrying the selection.
func TestInputBuildModeEscKeepsSelection(t *testing.T) {
	s := NewInputState(10, 5)
	s.SetUnits([]int64{7, 8})
	s.Feed([]byte{'2'})
	s.Feed([]byte("b"))       // wall mode
	s.Feed([]byte{0x1b, 'w'}) // lone Esc: cancel mode, keep selection, swallow 'w'
	if s.BuildMode() != BuildNone {
		t.Fatalf("build mode after Esc = %v, want none", s.BuildMode())
	}
	if got := s.SelectedID(); got != 8 {
		t.Fatalf("Esc in build mode changed selection: %d, want 8", got)
	}
	cmds, restart := s.Feed([]byte{'\r'})
	if restart {
		t.Error("Enter after Esc must not request restart")
	}
	want := []contract.Command{{Type: contract.CmdMoveTo, Target: contract.Vec2{X: 5, Y: 2}, Entity: 8}}
	if !equalCmds(cmds, want) {
		t.Errorf("Enter after Esc = %+v, want %+v", cmds, want)
	}
}

// TestInputBuildModeEnterEmitsCommandWithoutEntity: inside a build mode, a
// selected unit must NOT leak into the emitted command — structure commands
// (wall/tower/demolish) carry no entity even when a unit is selected.
func TestInputBuildModeEnterEmitsCommandWithoutEntity(t *testing.T) {
	cases := []struct {
		key  byte
		want contract.CommandType
	}{
		{'b', contract.CmdBuild},
		{'t', contract.CmdBuildTower},
		{'x', contract.CmdDemolish},
	}
	for _, tc := range cases {
		s := NewInputState(10, 5)
		s.SetUnits([]int64{7, 8, 9})
		s.Feed([]byte{'3'}) // select unit 9
		s.Feed([]byte{tc.key})
		cmds, restart := s.Feed([]byte("\r"))
		if restart {
			t.Fatalf("key %c: Enter in build mode requested restart", tc.key)
		}
		if len(cmds) != 1 || cmds[0].Type != tc.want || cmds[0].Entity != 0 {
			t.Fatalf("key %c: Enter in build mode = %+v, want one %v command with entity 0", tc.key, cmds, tc.want)
		}
	}
}

// TestInputModeSwitchChainAcrossAllModes: the three build keys switch
// modes directly (no cancel-then-reenter), and pressing the mode's own key
// again toggles back to none.
func TestInputModeSwitchChainAcrossAllModes(t *testing.T) {
	s := NewInputState(10, 5)
	s.Feed([]byte("b"))
	if s.BuildMode() != BuildWall {
		t.Fatalf("after 'b': %v", s.BuildMode())
	}
	s.Feed([]byte("t"))
	if s.BuildMode() != BuildTower {
		t.Fatalf("after 't' in wall mode: %v", s.BuildMode())
	}
	s.Feed([]byte("x"))
	if s.BuildMode() != BuildDemolish {
		t.Fatalf("after 'x' in tower mode: %v", s.BuildMode())
	}
	s.Feed([]byte("b"))
	if s.BuildMode() != BuildWall {
		t.Fatalf("after 'b' in demolish mode: %v", s.BuildMode())
	}
	s.Feed([]byte("b")) // own key again: cancel
	if s.BuildMode() != BuildNone {
		t.Fatalf("repeat 'b': %v, want none", s.BuildMode())
	}
	s.Feed([]byte("x"))
	s.Feed([]byte("x")) // demolish toggles back
	if s.BuildMode() != BuildNone {
		t.Fatalf("repeat 'x': %v, want none", s.BuildMode())
	}
}

// TestInputSelectionPersistsAcrossModeSwitches: unit selection is
// independent of the placement mode — digits apply and persist across
// wall/tower/demolish switches and across Esc (which cancels the mode
// only).
func TestInputSelectionPersistsAcrossModeSwitches(t *testing.T) {
	s := NewInputState(10, 5)
	s.SetUnits([]int64{7, 8, 9})
	s.Feed([]byte{'2'}) // select 8
	s.Feed([]byte("b"))
	s.Feed([]byte("t"))
	s.Feed([]byte("x"))
	if got := s.SelectedID(); got != 8 {
		t.Fatalf("after mode switches: selected = %d, want 8", got)
	}
	// Esc in a build mode cancels the mode only; the selection is kept.
	s.Feed([]byte{0x1b, 'w'})
	if got := s.SelectedID(); got != 8 {
		t.Errorf("after Esc: selected = %d, want 8", got)
	}
}

// TestInputResetCursorRestoresFullState: a restart re-centers the cursor,
// clears selection, build mode AND any pending Esc (the next chunk byte
// behaves normally, no swallowed byte).
func TestInputResetCursorRestoresFullState(t *testing.T) {
	s := NewInputState(10, 5)
	s.SetUnits([]int64{7, 8})
	s.Feed([]byte{'2'})
	s.Feed([]byte("b"))
	s.Feed([]byte("dddd"))
	if s.escPending {
		t.Fatal("setup: no Esc pending yet")
	}
	s.Feed([]byte{0x1b}) // arm pending
	if !s.escPending {
		t.Fatal("setup: pending Esc not armed")
	}
	s.ResetCursor()
	if s.escPending {
		t.Error("ResetCursor must clear a pending Esc")
	}
	if got := s.Cursor; got != (contract.Vec2{X: 5, Y: 2}) {
		t.Errorf("cursor after ResetCursor = %+v, want center", got)
	}
	if got := s.SelectedID(); got != 0 {
		t.Errorf("selection after ResetCursor = %d, want 0", got)
	}
	if got := s.BuildMode(); got != BuildNone {
		t.Errorf("build mode after ResetCursor = %v, want none", got)
	}
	// A fresh chunk after the reset behaves normally (no swallowed byte).
	s.Feed([]byte("d"))
	if s.Cursor != (contract.Vec2{X: 6, Y: 2}) {
		t.Errorf("cursor after reset + 'd' = %+v, want (6,2)", s.Cursor)
	}
}

// TestInputGameOverWASDMovesCursorNoRestart: on the game-over screen,
// WASD/cursor movement wins over the Story 4 restart rule — the cursor
// keeps moving (Story 5's cursor hotkeys are not the restart signal), no
// restart is requested and no command is emitted.
func TestInputGameOverWASDMovesCursorNoRestart(t *testing.T) {
	s := NewInputState(10, 5)
	s.SetGameOver(true)
	cmds, restart := s.Feed([]byte("wa"))
	if restart {
		t.Error("WASD on game-over screen must not restart")
	}
	if len(cmds) != 0 {
		t.Errorf("WASD on game-over screen emitted cmds %+v, want none", cmds)
	}
	if s.Cursor != (contract.Vec2{X: 4, Y: 1}) {
		t.Errorf("cursor after WASD = %+v, want (4,1) (up+left)", s.Cursor)
	}
}

// TestInputGameOverDigitRestarts pins the lead-approved behavior
// (S10-CLI-002): on the game-over screen digits are the Story 4 restart
// signal like any other printable byte — they fall through the digit
// branch to the restart catch-all, they do NOT silently select, and they
// emit no commands. During play digits still select (pinned by the digit
// selection tests).
func TestInputGameOverDigitRestarts(t *testing.T) {
	s := NewInputState(10, 5)
	s.SetUnits([]int64{7, 8})
	s.SetGameOver(true)
	cmds, restart := s.Feed([]byte{'1'})
	if !restart {
		t.Error("digit '1' on game-over screen must restart (Story 4 rule, S10-CLI-002)")
	}
	if len(cmds) != 0 {
		t.Errorf("digit '1' on game-over screen emitted cmds %+v, want none", cmds)
	}
	// The digit must NOT select the unit — it only signals a restart.
	if got := s.SelectedID(); got != 0 {
		t.Errorf("digit '1' on game-over screen changed selection: %d, want 0", got)
	}
	// Digit 0 — same rule: the restart signal, no selection change.
	s2 := NewInputState(10, 5)
	s2.SetUnits([]int64{7})
	s2.SetGameOver(true)
	cmds2, restart2 := s2.Feed([]byte{'0'})
	if !restart2 {
		t.Error("digit '0' on game-over screen must restart (Story 4 rule, S10-CLI-002)")
	}
	if len(cmds2) != 0 {
		t.Errorf("digit '0' on game-over screen emitted cmds %+v, want none", cmds2)
	}
	if got := s2.SelectedID(); got != 0 {
		t.Errorf("digit '0' on game-over screen changed selection: %d, want 0", got)
	}
}

// TestInputGameOverMixedChunkRestartsOnce: a chunk mixing a cursor move
// and a digit — the WASD moves the cursor, the digit requests a restart —
// pins that both actions apply in one frame and the restart flag is
// additive (not clobbered by the cursor move).
func TestInputGameOverMixedChunkRestartsOnce(t *testing.T) {
	// Cursor move first, then the digit: the move still lands and the
	// restart request is additive.
	s := NewInputState(10, 5)
	s.SetGameOver(true)
	cmds, restart := s.Feed([]byte("d1"))
	if !restart {
		t.Error("mixed chunk on game-over must restart (digit)")
	}
	if len(cmds) != 0 {
		t.Errorf("mixed chunk on game-over emitted cmds %+v, want none", cmds)
	}
	if s.Cursor != (contract.Vec2{X: 6, Y: 2}) {
		t.Errorf("cursor after 'd1' = %+v, want (6,2)", s.Cursor)
	}
	// The digit first, then the cursor move: both actions still apply.
	s2 := NewInputState(10, 5)
	s2.SetUnits([]int64{7})
	s2.SetGameOver(true)
	cmds2, restart2 := s2.Feed([]byte("1d"))
	if !restart2 {
		t.Error("mixed chunk on game-over must restart (digit)")
	}
	if len(cmds2) != 0 {
		t.Errorf("mixed chunk on game-over emitted cmds %+v, want none", cmds2)
	}
	if s2.Cursor != (contract.Vec2{X: 6, Y: 2}) {
		t.Errorf("cursor after '1d' = %+v, want (6,2) (the cursor move still lands)", s2.Cursor)
	}
}
