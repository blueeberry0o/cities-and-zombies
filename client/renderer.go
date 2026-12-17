// Package client is the presentation layer: it consumes contract.
// WorldSnapshot values and draws them. It contains zero simulation
// logic — no grid math beyond mapping snapshot cells to screen, no
// entity decisions. The Renderer interface is the swap seam: a GUI
// renderer later is a new implementation, never a redesign (DESIGN.md §2).
package client

import (
	"bytes"
	"fmt"
	"io"
	"strings"

	"citiesandzombies/contract"
)

// Renderer draws one world snapshot. Implementations own their output
// strategy (ANSI full redraw now; a GUI window later). Render is called
// once per simulation tick by the caller's frame loop.
type Renderer interface {
	Render(snapshot contract.WorldSnapshot) error
}

// TerminalSize is the drawable area of the terminal in cells.
// Zero values mean "unknown" and the ANSI renderer then draws the full
// snapshot grid unclipped.
type TerminalSize struct {
	Columns, Rows int32
}

// ANSI is the terminal Renderer: it writes VT100/ANSI escape codes to an
// injected io.Writer (never os.Stdout directly, so tests can capture
// frames). Escape codes used: hide/show cursor (CSI ?25l/h), clear screen
// (CSI 2J), cursor home (CSI H), foreground color (CSI 38;5;N m). All are
// plain escape sequences — stdlib only, no terminal library.
//
// Color modes: when Color is true, cells are distinguished by 256-color
// SGR foreground codes (unchanged palette): city is blue (38;5;33),
// zombie is green (38;5;46), unit is cyan (38;5;51), empty ground is
// near-black (38;5;16). When Color is false (see DetectColorEnabled:
// NO_COLOR, TERM unset/"dumb", or non-TTY stdout), cells are drawn by
// SHAPE instead of color: city cells are '#', zombie cells are 'z',
// unit cells are '+', empty ground is a space. Walls and unknown kinds
// render as a space in no-color mode (neutral, consistent with the color
// mode's neutral fallback for unknown kinds).
// Frame structure (hide cursor, clear, draw, reset) is identical in both
// modes. After the grid, every frame carries a plain-text STATUS LINE
// ("tick %d | wave %d | alive %d | city H/M | res R | score S") so wave
// pressure, city health and the kill-bounty resource pool (Story 7) are
// visible even when zombies spawn off-screen on the grid borders (Story 2)
// or chew the city (Story 4). The status line is deliberately UNCOLORED in
// both modes: the frame's trailing reset makes it plain in color mode and
// stays free of SGR in no-color mode, and it is extra output below the
// grid, never part of it (1 cell = 1 char holds for the grid). A short
// hint ("keys: ...") trails the status line — also plain text, also extra
// output, never part of the grid. In a Story 6 build mode the hint carries
// the mode suffix, and in a Story 7 build mode (when BuildCosts carries the
// mode's cost) the suffix also carries the pending-placement cost; when the
// snapshot's resources are below that cost, the hint carries an
// INSUFFICIENT warning. Both suffixes are plain text, identical in both
// modes.
//
// Move-to cursor (Story 5): Cursor is the client-side cursor position in
// GRID coordinates (it lives in the client package only — the simulation
// never sees it; confirming it builds a contract.CmdMoveTo command in
// cmd/client). When Cursor is non-nil, the cell at that grid position is
// drawn as '+' with SGR reverse video on top of whatever the simulation
// put there (1 cell still = 1 char; the overlay never changes frame
// geometry). The cursor is clamped to the grid while drawing, so a stale
// or out-of-range value can never panic the renderer. The same overlay
// covers Story 6 build-mode placement feedback (no new overlay: the
// inverted cell IS the placement cursor in every mode).
//
// Game-over screen (Story 4 + Story 8): when snapshot.GameOver is true,
// extra plain-text lines trail the status line — a "GAME OVER" banner, a
// prominent "FINAL SCORE: %d" line (the run's score, faithfully rendered
// from the snapshot, never recomputed client-side), the run's summary
// (waves survived, kills), an optional "run history (newest first): ..."
// line carrying the session's last N scores (Story 8; plain data injected
// via History, empty renders nothing), and a "press any key to restart"
// prompt. The frozen world stays visible BEHIND the banner (the banner is
// appended after the grid, not drawn over it), so the final board state
// remains readable; the renderer never mutates or hides the grid.
//
// Graceful degradation: if Size is smaller than the snapshot grid, the
// grid is CLIPPED to a Size-sized window CENTERED ON THE GRID MIDDLE
// (clamped to grid bounds, no scaling). The city cluster lives at the
// grid center (game/world.go: Width/2, Height/2), so a center-anchored
// window keeps it visible on typical terminals instead of showing only
// empty ground. Scaling a 1-cell-per-pixel grid onto character cells
// would break the "1 cell = 1 pixel" identity; clipping keeps every
// drawn cell exactly one cell. If Size is zero ("unknown", e.g. piped
// output) or larger than the grid, the full grid is drawn.
type ANSI struct {
	w io.Writer
	// Color enables 256-color SGR output. NewANSI auto-detects it from
	// the environment and writer (see DetectColorEnabled); callers may
	// override the field after construction.
	Color bool
	// Size is the drawable terminal area in cells; zero means "unknown".
	Size TerminalSize
	// Cursor is the client-side move-to cursor in GRID coordinates, or nil
	// when move-to mode is off (Story 5). It is presentation state owned by
	// the client package only; the simulation never sees it. cmd/client builds
	// a contract.CmdMoveTo group command when the user confirms the cursor.
	Cursor *contract.Vec2
	// Selected is the cycle-selected unit's grid position, or nil when no
	// unit is selected (TAB cycles; cmd/client mirrors it each frame).
	Selected *contract.Vec2
	// Debug toggles the verification line (the 'g' hotkey): a plain-text
	// line trailing the hint with the zombie stack-depth histogram and
	// the cursor cell's depth, so stack semantics can be checked against
	// the glyphs during playtesting.
	Debug bool
	// BuildMode is the active Story 6 placement mode (none/wall/tower/
	// demolish). When set, the hint line carries a " [build:wall]" /
	// " [build:tower]" / " [demolish]" suffix so the player knows the
	// mode. Plain text, one line, like the rest of the hint. cmd/client
	// mirrors InputState.BuildMode() each frame.
	BuildMode BuildMode
	// BuildCosts maps a build mode to the cost of the pending placement
	// (the Story 7 economy's build constants, as plain data — the client
	// package deliberately does not import game/; cmd/client injects the
	// values). A mode with no entry shows no cost suffix (unknown cost).
	// Demolish mode never carries a cost: removal is not a paid build.
	// Render reads snapshot.Resources to pre-warn when the pool cannot
	// cover the cost — the client warns, the simulation stays
	// authoritative on whether the placement is accepted.
	BuildCosts map[BuildMode]int64
	// History is the session's run history (Story 8): the newest scores of
	// finished runs, newest first, as plain data injected by cmd/client
	// from the client.RunHistory. It is rendered ONLY on the game-over
	// screen, as a plain-text "run history (newest first): ..." line, and
	// is empty (renders nothing) when no runs have finished yet. Plain
	// text, identical in both color modes — the hint line is unchanged.
	History []int64
	// buf is the per-frame scratch buffer; frames are composed in it and
	// written to w in a single Write (one syscall per frame, DESIGN.md §4).
	buf bytes.Buffer
}

// NewANSI returns a renderer writing to w, with Color auto-detected from
// the environment and writer (NO_COLOR / TERM / TTY check — see
// DetectColorEnabled). Set Size after construction to clip rendering to a
// smaller terminal; set Color explicitly to override detection.
func NewANSI(w io.Writer) *ANSI {
	return &ANSI{w: w, Color: DetectColorEnabled(w)}
}

// Foreground color per cell kind. The zero Kind value is empty ground,
// drawn in a near-black color so the full grid extent is visible. Unknown
// kinds render as neutral (colEmpty) and never crash the client
// (contract.Kind doc).
const (
	colEmpty   = "\x1b[38;5;16m"  // near-black: empty ground
	colCity    = "\x1b[38;5;33m"  // blue: city cells
	colZombie  = "\x1b[38;5;46m"  // green: zombie cells (DESIGN.md: green = zombie)
	colUnit    = "\x1b[38;5;51m"  // cyan: player unit cells (Story 5)
	colUnitSel = "\x1b[38;5;226m" // bright yellow: cycle-selected unit cell
	colWall    = "\x1b[38;5;245m" // grey: walls (present-day placeholder)
)

// cellColor returns the ANSI foreground sequence for a grid cell.
func cellColor(c contract.CellState) string {
	switch {
	case c.IsCity || c.Kind == contract.KindCity:
		return colCity
	case c.Kind == contract.KindZombie:
		return colZombie
	case c.Kind == contract.KindUnit:
		return colUnit
	case c.Kind == contract.KindWall:
		return colWall
	case c.Kind == contract.KindTower:
		return colTower // bright magenta: towers (Story 6; see color.go)
	default:
		return colEmpty
	}
}

// cellGlyph returns the monochrome shape for a grid cell: '#' for city
// cells, 'z' for zombie cells, '+' for player unit cells (Story 5), 'T'
// for tower cells (Story 6), a space for empty ground, walls, and
// unknown kinds. In no-color mode cells are visible by SHAPE, not color;
// '+'/'T' are distinct from '#' (city), 'z' (zombie) and ' ' (empty),
// keeping 1 cell = 1 character.
//
// Zombie cells additionally carry their STACK DEPTH in no-color mode
// (user change request 2026-12-16, option "fully graduated"): see
// zombieStackGlyph — the glyph alphabet z/Z/w/W encodes 1..4 stacked
// zombies so occupancy pressure is visible at a glance.
func cellGlyph(c contract.CellState) byte {
	if c.IsCity || c.Kind == contract.KindCity {
		return '#'
	}
	switch c.Kind {
	case contract.KindZombie:
		return 'z'
	case contract.KindUnit:
		return '+'
	case contract.KindTower:
		return 'T'
	case contract.KindWall:
		// Walls get an ASCII glyph in the NO_COLOR path (user report
		// 2026-12-16: "the walls have no ASCII representation"): 'W'
		// reads as wall and collides with no other glyph (zombies are
		// depth digits, units '+', city '#', towers 'T').
		return 'W'
	}
	return ' '
}

// monoGlyph returns the no-color glyph for one cell as the NON-CURSOR path
// would draw it: 'U' for the digit-selected unit cell, the stack-depth digit
// alphabet for zombie cells, else the cell's base shape. The cursor overlay
// uses the SAME selection so "the cursor inverts the cell's own content" is
// literally true in every cell class (lead ruling, Story 10 S10-CLI-003).
func monoGlyph(c contract.CellState, selected bool, depth int) byte {
	switch {
	case selected:
		return 'U'
	case c.Kind == contract.KindZombie:
		return zombieStackGlyph(depth)
	default:
		return cellGlyph(c)
	}
}

// zombieStackGlyph maps a zombie stack depth (number of zombie entities
// on one cell) to its no-color glyph: the DECIMAL DIGIT of the depth
// ('1'..'9'), clamped at the occupancy cap (maxStack=9). Digits read
// stack depth exactly and make pressure visible without color
// (user change request 2026-12-16).
func zombieStackGlyph(depth int) byte {
	if depth < 1 {
		return '1'
	}
	if depth > 9 {
		return '9'
	}
	return byte('0' + depth)
}

// Render writes one full frame: hide cursor, home + clear, draw every
// visible cell, draw the plain-text status line (tick | wave | alive | city
// HP | res | score) — plus the GAME OVER banner when the snapshot says the
// game is over — then reset color and show the cursor. Visible cells are the intersection of the
// snapshot grid and the renderer's Size; the status line sits BELOW the
// grid as extra output and is not a grid row.
func (a *ANSI) Render(snapshot contract.WorldSnapshot) error {
	b := &a.buf
	b.Reset()

	// Hide cursor for the frame draw; restore at the end.
	b.WriteString("\x1b[?25l")
	// Home + clear, then draw from the top-left.
	b.WriteString("\x1b[H\x1b[2J")

	// Clip window: intersection of grid and configured terminal size;
	// zero Size means "unknown, draw the whole grid".
	w, h := snapshot.Width, snapshot.Height
	if a.Size.Columns > 0 && a.Size.Columns < w {
		w = a.Size.Columns
	}
	if a.Size.Rows > 0 && a.Size.Rows < h {
		h = a.Size.Rows
	}
	// Window origin: top-left of the grid when the terminal fits the
	// grid; otherwise centered on the grid middle so the centered city
	// cluster stays visible on small terminals.
	origX, origY := clipOrigin(snapshot, w, h)

	// Zombie stack depth per cell (user change request 2026-12-16):
	// no-color mode encodes 1..4 stacked zombies as z/Z/w/W. Built once
	// per frame from the entity log (the cell layer carries Kind only).
	zDepth := make(map[int]int)
	for _, e := range snapshot.Entities {
		if e.Kind == contract.KindZombie {
			zDepth[int(e.Pos.Y)*int(snapshot.Width)+int(e.Pos.X)]++
		}
	}

	for y := int32(0); y < h; y++ {
		rowStart := (y + origY) * snapshot.Width
		cur := ""
		for x := int32(0); x < w; x++ {
			cell := snapshot.Cells[rowStart+origX+x]
			selMatch := a.Selected != nil &&
				x+origX == a.Selected.X && y+origY == a.Selected.Y &&
				cell.Kind == contract.KindUnit
			if a.Cursor != nil &&
				x+origX == a.Cursor.X && y+origY == a.Cursor.Y {
				// Target cursor overlay (user change request
				// 2026-12-16): INVERT the cell's own content —
				// reverse-video glyph in no-color mode, reverse-video
				// color block in color mode — instead of stamping a
				// marker character on top. The cursor reads as "this
				// cell is highlighted" without hiding what is there and
				// without a stray '+'. Still exactly one character:
				// 1 cell = 1 char holds. A cursor outside the grid
				// simply never matches (safe).
				b.WriteString("\x1b[7m")
				if a.Color {
					b.WriteString(cellColor(cell))
					b.WriteByte(' ')
				} else {
					b.WriteByte(monoGlyph(cell, selMatch, zDepth[int(y+origY)*int(snapshot.Width)+int(x+origX)]))
				}
				b.WriteString("\x1b[0m")
				// The overlay's trailing reset leaves no active color: record
				// this cell's color so the run-length state stays exact.
				cur = cellColor(cell)
				continue
			}
			if a.Color {
				// Color mode: one space per cell, SGR code only at
				// color-change boundaries (run-length).
				sgr := cellColor(cell)
				if selMatch {
					sgr = colUnitSel
				}
				if sgr != cur {
					b.WriteString(sgr)
					cur = sgr
				}
				b.WriteByte(' ')
			} else {
				// No-color mode: shape carries the information.
				b.WriteByte(monoGlyph(cell, selMatch, zDepth[int(y+origY)*int(snapshot.Width)+int(x+origX)]))
			}
		}
		if y < h-1 {
			b.WriteByte('\n')
		}
	}

	// Status line: plain text in BOTH color and no-color modes (see the
	// ANSI type doc). It trails the grid, so it is extra output below it
	// and never counts as a cell; the grid's last row has no trailing
	// newline, so add one here.
	b.WriteString("\n")
	fmt.Fprintf(b, "tick %d | wave %d | alive %d | city %d/%d | res %d | score %d",
		snapshot.Tick, snapshot.Wave, snapshot.AliveZombies,
		snapshot.CityHP, snapshot.CityMaxHP, snapshot.Resources, snapshot.Score)
	// Keymap hint (user-directed key flow): plain text, extra output below
	// the grid — never part of it. Always shown: the key map never changes.
	// In a Story 6 build mode the hint carries the mode suffix (e.g.
	// " [build:wall]") so the placement mode is visible in one line; in
	// demolish mode it carries " [demolish]". In a Story 7 build mode the
	// suffix also carries the pending-placement cost when BuildCosts
	// carries the mode's value, and an INSUFFICIENT warning when the
	// snapshot's resource pool cannot cover it (the client warns; the
	// simulation stays authoritative on whether the placement is accepted).
	b.WriteString("\nkeys: 0-4 select | WASD/arrows target | Enter send | Esc clear | b/t build | x demolish")
	if mode := a.BuildMode.String(); mode != "" {
		if a.BuildMode == BuildDemolish {
			b.WriteString(" [demolish]")
		} else {
			if cost, ok := a.BuildCosts[a.BuildMode]; ok {
				fmt.Fprintf(b, " [build:%s cost=%d]", mode, cost)
				if snapshot.Resources < cost {
					fmt.Fprintf(b, " INSUFFICIENT (have %d)", snapshot.Resources)
				}
			} else {
				b.WriteString(" [build:" + mode + "]")
			}
		}
	}
	if a.Debug {
		// Verification line (user request 2026-12-16): stack-depth
		// histogram over the visible zombie cells plus the cursor cell's
		// own depth, so a playtester can check sim truth against glyphs.
		hist := map[int]int{}
		for _, d := range zDepth {
			hist[d]++
		}
		b.WriteString("\ndebug: hist")
		for depth := 1; depth <= 9; depth++ {
			if n := hist[depth]; n > 0 {
				fmt.Fprintf(b, " %d:%d", depth, n)
			}
		}
		cursorDepth := 0
		if a.Cursor != nil {
			cursorDepth = zDepth[int(a.Cursor.Y)*int(snapshot.Width)+int(a.Cursor.X)]
		}
		fmt.Fprintf(b, " | cursor cell depth %d", cursorDepth)
	}

	// Game-over screen (Story 4 + Story 8): plain-text banner trailing the
	// status line, same uncolored treatment. The frozen world stays visible
	// above it; the banner is extra output, never part of the grid. The
	// score is rendered faithfully from the snapshot — the client never
	// recomputes the formula — and is presented prominently as a final
	// score line (Story 4 convention: plain-text lines, no SGR, identical
	// in both color modes). History, when present, lists the session's
	// last N scores (newest first) right above the restart prompt.
	if snapshot.GameOver {
		b.WriteString("\n\nGAME OVER\n")
		fmt.Fprintf(b, "FINAL SCORE: %d\n", snapshot.Score)
		fmt.Fprintf(b, "waves survived: %d | kills: %d\n",
			snapshot.Wave, snapshot.Kills)
		if len(a.History) > 0 {
			fmt.Fprintf(b, "run history (newest first): %s\n",
				historyLine(a.History))
		}
		b.WriteString("press any key to restart")
	}

	// Reset color and show the cursor.
	b.WriteString("\x1b[0m\x1b[?25h")

	_, err := a.w.Write(b.Bytes())
	return err
}

// historyLine renders the run-history line payload: the scores, newest
// first, joined by " | ". A nil or empty slice renders an empty string;
// the caller only writes the line when the slice is non-empty.
func historyLine(scores []int64) string {
	var b strings.Builder
	for i, s := range scores {
		if i > 0 {
			b.WriteString(" | ")
		}
		fmt.Fprintf(&b, "%d", s)
	}
	return b.String()
}

// clipOrigin returns the top-left (gridX, gridY) of the rendered window.
// The window is w x h cells taken from the snapshot grid. When the window
// fits the whole grid, the origin is (0, 0). Otherwise the origin is
// CENTERED on the grid middle — the city cluster sits at the grid center
// (Width/2, Height/2, see game/world.go), so a centered window keeps it
// on screen — clamped so the window stays fully inside the grid.
func clipOrigin(s contract.WorldSnapshot, w, h int32) (origX, origY int32) {
	if w >= s.Width {
		origX = 0
	} else {
		origX = (s.Width - w) / 2
	}
	if h >= s.Height {
		origY = 0
	} else {
		origY = (s.Height - h) / 2
	}
	return origX, origY
}

var _ Renderer = (*ANSI)(nil)
