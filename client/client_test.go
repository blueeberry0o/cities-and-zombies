package client

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"citiesandzombies/contract"
)

// snapshot builds a synthetic world snapshot: w*h empty cells with a
// filled rC x rH city block starting at (cX, cY). This is test fixture
// data, not simulation logic.
func snapshot(w, h int32, cX, cY, cW, cH int32) contract.WorldSnapshot {
	s := contract.WorldSnapshot{
		Tick:   1,
		Width:  w,
		Height: h,
		Cells:  make([]contract.CellState, w*h),
	}
	for y := cY; y < cY+cH; y++ {
		for x := cX; x < cX+cW; x++ {
			s.Cells[y*w+x] = contract.CellState{Kind: contract.KindCity, IsCity: true}
		}
	}
	return s
}

// stripEscapes removes every ANSI escape sequence (CSI ... final byte)
// from a frame, leaving only the glyph stream the user would see. CSI
// grammar (ECMA-48): after ESC[, parameter bytes 0x30..0x3F and
// intermediate bytes 0x20..0x2F may follow; the sequence ends at the first
// FINAL byte 0x40..0x7E. ('[' itself is 0x5B, a valid final byte, so the
// opening bracket must be consumed before any range check.)
func stripEscapes(frame string) string {
	var b strings.Builder
	inEscape := false
	afterESC := false
	for _, r := range frame {
		if inEscape {
			if afterESC {
				// The byte right after ESC: for CSI it is '['. It lies in
				// the FINAL-byte range too, so consume it explicitly
				// before any range check.
				afterESC = false
				continue
			}
			// Parameter bytes 0x30..0x3F ('0'-'9', ':', ';', '<', '=',
			// '>', '?') and intermediates 0x20..0x2F continue the
			// sequence; the first byte in 0x40..0x7E terminates it.
			if (r >= 0x30 && r <= 0x3f) || (r >= 0x20 && r <= 0x2f) {
				continue
			}
			if r >= 0x40 && r <= 0x7e {
				inEscape = false
			}
			continue
		}
		if r == 0x1b {
			inEscape = true
			afterESC = true
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

// countNonEscapedCells returns the number of ' ' (cell) glyphs in a frame's
// GRID SECTION (the status line trails the frame and is not a grid row).
func countNonEscapedCells(frame string) int {
	// Strip every escape sequence (CSI ... final byte), then count spaces
	// in the grid lines only.
	grid, _ := gridAndStatusLines(frame)
	return strings.Count(strings.Join(grid, "\n"), " ")
}

// gridAndStatusLines splits a frame into its GRID lines and its STATUS
// line. Frames are hide → clear/home → grid rows (one per line, no trailing
// newline on the last grid row) → newline → plain status line → keymap hint
// line → reset/show. After stripping escapes, the status line is second-to-
// last and the hint line is last; the hint trails the status line and is
// never part of the grid.
func gridAndStatusLines(frame string) (grid []string, status string) {
	lines := strings.Split(stripEscapes(frame), "\n")
	if len(lines) < 3 {
		return lines, ""
	}
	return lines[:len(lines)-2], lines[len(lines)-2]
}

// hudSnapshot carries the Story 4 HUD fields plus the Story 7 resource
// pool in fixture form: tick, wave, alive zombies, city HP/max, resource
// pool, score, kills, and the GameOver flag.
type hudSnapshot struct {
	tick, wave, alive int64
	cityHP, cityMaxHP int64
	res               int64
	score, kills      int64
	gameOver          bool
}

// statusFor returns a snapshot carrying the given HUD fields on top of the
// fixture grid. Fixture data.
func statusFor(s contract.WorldSnapshot, h hudSnapshot) contract.WorldSnapshot {
	s.Tick = h.tick
	s.Wave = h.wave
	s.AliveZombies = h.alive
	s.CityHP = h.cityHP
	s.CityMaxHP = h.cityMaxHP
	s.Resources = h.res
	s.Score = h.score
	s.Kills = h.kills
	s.GameOver = h.gameOver
	return s
}

// wantStatusLine is the Story 4/7 status line for a HUD fixture: plain text
// trailing the grid, identical in both color modes.
func wantStatusLine(h hudSnapshot) string {
	return fmt.Sprintf("tick %d | wave %d | alive %d | city %d/%d | res %d | score %d",
		h.tick, h.wave, h.alive, h.cityHP, h.cityMaxHP, h.res, h.score)
}

// newColorRenderer returns a renderer in forced color mode. Detection is
// deterministic per test: a bytes.Buffer writer is never a character
// device, so NewANSI would auto-select no-color; color-mode tests force
// the field on explicitly.
func newColorRenderer(buf *bytes.Buffer) *ANSI {
	r := NewANSI(buf)
	r.Color = true
	return r
}

func TestANSIRendersFullGrid(t *testing.T) {
	var out bytes.Buffer
	r := newColorRenderer(&out) // forced color mode; Size unknown -> full grid
	s := snapshot(200, 150, 96, 72, 7, 5)
	if err := r.Render(s); err != nil {
		t.Fatalf("Render: %v", err)
	}
	frame := out.String()
	if n := countNonEscapedCells(frame); n != 200*150 {
		t.Errorf("cell glyphs = %d, want %d", n, 200*150)
	}
	if !strings.HasPrefix(frame, "\x1b[?25l") {
		t.Error("frame must start by hiding the cursor")
	}
	if !strings.HasSuffix(frame, "\x1b[0m\x1b[?25h") {
		t.Error("frame must end with color reset + cursor show")
	}
	if !strings.Contains(frame, colCity) {
		t.Error("frame must contain the city color sequence")
	}
	if !strings.Contains(frame, colEmpty) {
		t.Error("frame must contain the empty-ground color sequence")
	}
}

func TestANSICityBlockIsBlue(t *testing.T) {
	var out bytes.Buffer
	r := newColorRenderer(&out)
	s := snapshot(200, 150, 96, 72, 7, 5)
	if err := r.Render(s); err != nil {
		t.Fatalf("Render: %v", err)
	}
	frame := out.String()
	// The renderer emits the color code once per contiguous run of same-
	// colored cells. The 7x5 city block produces one blue run per city
	// row (5 rows), and no blue anywhere else.
	if n := strings.Count(frame, colCity); n != 5 {
		t.Errorf("city color emitted %d times, want 5 (one run per city row)", n)
	}
}

func TestANSIClipsToTerminalSize(t *testing.T) {
	var out bytes.Buffer
	r := newColorRenderer(&out) // forced color mode, deterministic
	r.Size = TerminalSize{Columns: 100, Rows: 50}
	s := snapshot(200, 150, 96, 72, 7, 5)
	if err := r.Render(s); err != nil {
		t.Fatalf("Render: %v", err)
	}
	frame := out.String()
	// The clip window is centered on the grid middle, so the city block
	// at (96..102, 72..76) stays visible even in the small window.
	if n := strings.Count(frame, colCity); n != 5 {
		t.Errorf("city color emitted %d times, want 5 (one run per city row)", n)
	}
	if n := countNonEscapedCells(frame); n != 100*50 {
		t.Errorf("cell glyphs = %d, want %d", n, 100*50)
	}
}

// TestANSIClipShowsCityOnSmallTerminal asserts the visibility fix: with a
// small fake terminal the rendered frame must still CONTAIN the city
// glyph block (in no-color mode, '#' carries the shape). The old
// top-left clip showed only empty ground; the centered clip must show the
// city near the middle of the window, as one contiguous block per row.
func TestANSIClipShowsCityOnSmallTerminal(t *testing.T) {
	cases := []struct {
		name             string
		size             TerminalSize
		wantCityRows     int32
		wantCityRowWidth int32
	}{
		// Typical terminal: the 7x5 city block must be fully visible.
		{"80x24 terminal", TerminalSize{Columns: 80, Rows: 24}, 5, 7},
		// Wider-but-still-shorter terminal: same, block fully visible.
		{"120x30 terminal", TerminalSize{Columns: 120, Rows: 30}, 5, 7},
		// Narrow terminal, window full-width: block still fully visible.
		{"40x60 terminal", TerminalSize{Columns: 40, Rows: 60}, 5, 7},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("NO_COLOR", "1") // monochrome: city renders as '#'
			var out bytes.Buffer
			r := NewANSI(&out)
			r.Size = tc.size
			s := snapshot(200, 150, 96, 72, 7, 5)
			if err := r.Render(s); err != nil {
				t.Fatalf("Render: %v", err)
			}
			// The visible window must contain exactly the block's '#' glyphs.
			wantHashes := tc.wantCityRows * tc.wantCityRowWidth
			if n := strings.Count(out.String(), "#"); n != int(wantHashes) {
				t.Errorf("'#' glyphs in frame = %d, want %d", n, wantHashes)
			}
			// Each city row must be one contiguous block of exactly
			// wantCityRowWidth '#' glyphs.
			for _, line := range strings.Split(stripEscapes(out.String()), "\n") {
				if strings.Count(line, "#") == 0 {
					continue
				}
				first := strings.Index(line, "#")
				last := strings.LastIndex(line, "#")
				if got := last - first + 1; got != int(tc.wantCityRowWidth) {
					t.Errorf("city row is %d wide, want %d (line %q)", got, tc.wantCityRowWidth, line)
				}
			}
		})
	}
}

// TestANSIClipCentering asserts the clip window origin rule directly:
// smaller than the grid -> window centered on the grid middle; fits the
// grid -> origin (0, 0) (whole grid drawn).
func TestANSIClipCentering(t *testing.T) {
	s := snapshot(200, 150, 96, 72, 7, 5)
	cases := []struct {
		name                 string
		cols, rows           int32
		wantOrigX, wantOrigY int32
	}{
		{"80x24 window centered", 80, 24, 60, 63},
		{"120x30 window centered", 120, 30, 40, 60},
		{"odd window size floors toward origin", 81, 25, 59, 62},
		{"window fits grid -> origin 0,0", 200, 150, 0, 0},
		{"window larger than grid -> origin 0,0", 400, 300, 0, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w, h := tc.cols, tc.rows
			if w > s.Width {
				w = s.Width
			}
			if h > s.Height {
				h = s.Height
			}
			origX, origY := clipOrigin(s, w, h)
			if origX != tc.wantOrigX || origY != tc.wantOrigY {
				t.Errorf("clipOrigin = (%d, %d), want (%d, %d)", origX, origY, tc.wantOrigX, tc.wantOrigY)
			}
		})
	}
}

// TestANSIFullGridWhenTerminalFits asserts a terminal >= grid size still
// renders the whole grid (unchanged behavior): every cell is drawn and
// the city block is fully visible.
func TestANSIFullGridWhenTerminalFits(t *testing.T) {
	cases := []struct {
		name string
		size TerminalSize
	}{
		{"terminal exactly grid size", TerminalSize{Columns: 200, Rows: 150}},
		{"terminal larger than grid", TerminalSize{Columns: 250, Rows: 200}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("NO_COLOR", "1")
			var out bytes.Buffer
			r := NewANSI(&out)
			r.Size = tc.size
			s := snapshot(200, 150, 96, 72, 7, 5)
			if err := r.Render(s); err != nil {
				t.Fatalf("Render: %v", err)
			}
			frame := stripEscapes(out.String())
			if n := strings.Count(frame, "#"); n != 7*5 {
				t.Errorf("'#' glyphs = %d, want %d", n, 7*5)
			}
			grid, _ := gridAndStatusLines(out.String())
			if n := strings.Count(strings.Join(grid, "\n"), " "); n != 200*150-7*5 {
				t.Errorf("space glyphs = %d, want %d", n, 200*150-7*5)
			}
		})
	}
}

func TestANSISurvivesUnknownKinds(t *testing.T) {
	var out bytes.Buffer
	r := NewANSI(&out)
	s := snapshot(10, 5, 0, 0, 1, 1)
	// Inject an out-of-vocabulary Kind; contract says unknown kinds must
	// render neutrally and never crash.
	s.Cells[0] = contract.CellState{Kind: contract.Kind(200), IsCity: false}
	if err := r.Render(s); err != nil {
		t.Fatalf("Render: %v", err)
	}
	if n := countNonEscapedCells(out.String()); n != 50 {
		t.Errorf("cell glyphs = %d, want 50", n)
	}
}

func TestProbeTerminalSizeOnNonTerminal(t *testing.T) {
	// A bytes.Buffer is not an *os.File: probe must degrade to "unknown"
	// rather than fail or block.
	if got := ProbeTerminalSize(&bytes.Buffer{}); got != (TerminalSize{}) {
		t.Errorf("ProbeTerminalSize(buffer) = %+v, want zero value", got)
	}
}

func TestEnvAllowsColor(t *testing.T) {
	cases := []struct {
		name    string
		noColor string
		term    string
		want    bool
	}{
		{"TERM set, no NO_COLOR", "", "xterm-256color", true},
		{"TERM unset", "", "", false},
		{"TERM dumb", "", "dumb", false},
		{"NO_COLOR set", "1", "xterm-256color", false},
		{"NO_COLOR set to 0 (any non-empty value disables)", "0", "xterm-256color", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("NO_COLOR", tc.noColor)
			t.Setenv("TERM", tc.term)
			if got := envAllowsColor(); got != tc.want {
				t.Errorf("envAllowsColor() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestDetectColorEnabledNonTTY(t *testing.T) {
	// Even with a color-friendly environment, a non-character-device
	// writer (pipe/redirect/buffer) must resolve to no-color.
	t.Setenv("NO_COLOR", "")
	t.Setenv("TERM", "xterm-256color")
	if DetectColorEnabled(&bytes.Buffer{}) {
		t.Error("DetectColorEnabled(buffer) = true, want false (not a TTY)")
	}
}

func TestNoColorModeCityIsShapeNotColor(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	var out bytes.Buffer
	r := NewANSI(&out) // detection must see NO_COLOR -> no-color mode
	if r.Color {
		t.Fatal("NewANSI must detect no-color when NO_COLOR is set")
	}
	s := snapshot(200, 150, 96, 72, 7, 5)
	if err := r.Render(s); err != nil {
		t.Fatalf("Render: %v", err)
	}
	frame := out.String()
	// No SGR color codes may be emitted at all in no-color mode.
	if strings.Contains(frame, "38;5;") {
		t.Error("no-color frame must not contain SGR color codes")
	}
	// The city cluster must be identifiable as a block of '#': exactly
	// 7*5 hash glyphs, and every GRID glyph accounted for (35 '#' +
	// spaces; the status line is extra output below the grid).
	if n := strings.Count(frame, "#"); n != 7*5 {
		t.Errorf("'#' glyphs = %d, want %d", n, 7*5)
	}
	grid, _ := gridAndStatusLines(out.String())
	if n := strings.Count(strings.Join(grid, "\n"), " "); n != 200*150-7*5 {
		t.Errorf("space glyphs = %d, want %d", n, 200*150-7*5)
	}
	// Frame structure is unchanged: hide cursor first, reset+show last.
	if !strings.HasPrefix(frame, "\x1b[?25l") {
		t.Error("no-color frame must still start by hiding the cursor")
	}
	if !strings.HasSuffix(frame, "\x1b[0m\x1b[?25h") {
		t.Error("no-color frame must still end with reset + cursor show")
	}
}

// snapshotWithZombies builds a synthetic snapshot: w*h empty ground, a
// filled city block at (cX, cY, cW, cH), plus zombie cells at the given
// grid positions, each with Kind == contract.KindZombie. Fixture data,
// not simulation logic.
func snapshotWithZombies(w, h int32, cX, cY, cW, cH int32, zombies []contract.Vec2) contract.WorldSnapshot {
	s := snapshot(w, h, cX, cY, cW, cH)
	for _, z := range zombies {
		s.Cells[z.Y*w+z.X] = contract.CellState{Kind: contract.KindZombie}
	}
	return s
}

// TestANSIZombieCellsAreGreen: in color mode, the zombie green SGR is
// emitted for zombie cells only. Fixture: 10x5 grid, no city block, one
// contiguous 5-cell zombie row on row 2 -> exactly one green run, zero
// city color anywhere.
func TestANSIZombieCellsAreGreen(t *testing.T) {
	var out bytes.Buffer
	r := newColorRenderer(&out) // forced color mode; Size unknown -> full grid
	s := snapshotWithZombies(10, 5, 0, 0, 0, 0, []contract.Vec2{
		{X: 2, Y: 2}, {X: 3, Y: 2}, {X: 4, Y: 2}, {X: 5, Y: 2}, {X: 6, Y: 2},
	})
	if err := r.Render(s); err != nil {
		t.Fatalf("Render: %v", err)
	}
	frame := out.String()
	if n := strings.Count(frame, colZombie); n != 1 {
		t.Errorf("zombie green emitted %d times, want 1 (one run for the zombie row)", n)
	}
	if n := strings.Count(frame, colCity); n != 0 {
		t.Errorf("city color emitted %d times for a zombie-only grid, want 0", n)
	}
	if n := countNonEscapedCells(frame); n != 50 {
		t.Errorf("cell glyphs = %d, want 50", n)
	}
}

// TestANSIZombieGreenDistinctFromCityAndEmpty: green must be its own
// 256-color SGR sequence, distinct from the city blue and the empty
// near-black, so zombies are distinguishable at a glance.
func TestANSIZombieGreenDistinctFromCityAndEmpty(t *testing.T) {
	if colZombie == colCity || colZombie == colEmpty {
		t.Fatalf("zombie color must be distinct: zombie=%q city=%q empty=%q", colZombie, colCity, colEmpty)
	}
	if !strings.Contains(colZombie, "38;5;") {
		t.Errorf("colZombie %q is not a 256-color SGR foreground sequence", colZombie)
	}
}

// TestNoColorModeZombiesAreGlyphZ: in no-color mode the zombie is
// visible by SHAPE: exactly one 'z' glyph per zombie cell (ground truth
// count from the fixture) and every other cell is a space or '#'.
func TestNoColorModeZombiesAreGlyphZ(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	var out bytes.Buffer
	r := NewANSI(&out) // detection must see NO_COLOR -> no-color mode
	if r.Color {
		t.Fatal("NewANSI must detect no-color when NO_COLOR is set")
	}
	// Known fixture: 10x5 grid, a 3x2 city block, and 4 zombie cells at
	// known positions — the 'z' count must equal the zombie count.
	zombies := []contract.Vec2{{X: 0, Y: 0}, {X: 9, Y: 4}, {X: 1, Y: 4}, {X: 2, Y: 0}}
	s := snapshotWithZombies(10, 5, 3, 1, 3, 2, zombies)
	if err := r.Render(s); err != nil {
		t.Fatalf("Render: %v", err)
	}
	frame := out.String()
	if strings.Contains(frame, "38;5;") {
		t.Error("no-color frame must not contain SGR color codes")
	}
	gridLines, _ := gridAndStatusLines(frame)
	if n := strings.Count(strings.Join(gridLines, "\n"), "1"); n != len(zombies) {
		t.Errorf("zombie stack-digit glyphs = %d, want %d (each lone zombie reads '1')", n, len(zombies))
	}
	if n := strings.Count(frame, "#"); n != 6 {
		t.Errorf("'#' glyphs = %d, want 6", n)
	}
	// Every GRID cell is accounted for: 50 cells = len(zombies) 'z' +
	// 6 '#' + spaces (the status line is extra output, not a grid row).
	grid, _ := gridAndStatusLines(out.String())
	if n := strings.Count(strings.Join(grid, "\n"), " "); n != 50-len(zombies)-6 {
		t.Errorf("space glyphs = %d, want %d", n, 50-len(zombies)-6)
	}
}

// TestZombieGlyphDistinctFromCityAndEmpty: in no-color mode 'z' must be
// distinct from '#' (city) and ' ' (empty), keeping 1 cell = 1 character
// and the three states visually separable.
func TestZombieGlyphDistinctFromCityAndEmpty(t *testing.T) {
	z := cellGlyph(contract.CellState{Kind: contract.KindZombie})
	city := cellGlyph(contract.CellState{Kind: contract.KindCity, IsCity: true})
	empty := cellGlyph(contract.CellState{Kind: contract.KindEmpty})
	if z == city || z == empty || city == empty {
		t.Errorf("glyphs not distinct: zombie=%q city=%q empty=%q", z, city, empty)
	}
}

// TestUnknownKindNotRenderedAsZombieSafety: an out-of-vocabulary Kind
// renders as a space (never as 'z') and never crashes, in no-color mode.
func TestUnknownKindNotRenderedAsZombieSafety(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	var out bytes.Buffer
	r := NewANSI(&out)
	s := snapshot(10, 5, 0, 0, 1, 1)
	s.Cells[0] = contract.CellState{Kind: contract.Kind(200), IsCity: false}
	if err := r.Render(s); err != nil {
		t.Fatalf("Render: %v", err)
	}
	if n := strings.Count(out.String(), "z"); n != 0 {
		t.Errorf("unknown kind rendered as 'z' %d times, want 0", n)
	}
	if n := countNonEscapedCells(out.String()); n != 50 {
		t.Errorf("cell glyphs = %d, want 50", n)
	}
}

func TestNoColorModeHonorsNoColorEnv(t *testing.T) {
	// End-to-end env rule: with a color-friendly TERM, NO_COLOR alone
	// must disable color at the env level, and the frame carries no SGR.
	t.Setenv("TERM", "xterm-256color")
	t.Setenv("NO_COLOR", "1")
	if envAllowsColor() {
		t.Error("envAllowsColor() = true with NO_COLOR set, want false")
	}
	var out bytes.Buffer
	r := NewANSI(&out)
	s := snapshot(10, 5, 0, 0, 3, 2)
	if err := r.Render(s); err != nil {
		t.Fatalf("Render: %v", err)
	}
	if strings.Contains(out.String(), "38;5;") {
		t.Error("NO_COLOR=1 must suppress SGR codes")
	}
	if n := strings.Count(out.String(), "#"); n != 6 {
		t.Errorf("'#' glyphs = %d, want 6", n)
	}
}

// TestStatusLineBothModes asserts the Story 4/7 status line ("tick %d |
// wave %d | alive %d | city %d/%d | res %d | score %d") is present, plain text,
// with the exact numbers from the snapshot, in BOTH color and no-color
// modes, and that it is the frame's last HUD line (extra output below the
// grid, not a grid row).
func TestStatusLineBothModes(t *testing.T) {
	cases := []struct {
		name  string
		color bool
	}{
		{"color mode", true},
		{"no-color mode", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("NO_COLOR", map[bool]string{true: "", false: "1"}[tc.color])
			var out bytes.Buffer
			r := NewANSI(&out)
			r.Color = tc.color
			h := hudSnapshot{tick: 250, wave: 2, alive: 5, cityHP: 480, cityMaxHP: 500, score: 2}
			s := statusFor(snapshot(200, 150, 96, 72, 7, 5), h)
			if err := r.Render(s); err != nil {
				t.Fatalf("Render: %v", err)
			}
			_, status := gridAndStatusLines(out.String())
			want := wantStatusLine(h)
			if status != want {
				t.Errorf("status line = %q, want %q", status, want)
			}
			if n := strings.Count(out.String(), want); n != 1 {
				t.Errorf("status line appears %d times in frame, want 1", n)
			}
			// The status line must survive as extra output after the
			// grid (the keymap hint trails it), not part of it.
			wantHint := "keys: 0-4 select | WASD/arrows target | Enter send | Esc clear | b/t build | x demolish"
			if !strings.HasSuffix(out.String(), wantHint+"\x1b[0m\x1b[?25h") {
				t.Error("frame must end with keymap hint, reset + cursor show")
			}
		})
	}
}

// TestStatusLineSurvivesClipWindows: the status line is independent of
// the clip window — it must carry the exact snapshot numbers at every
// tested terminal size, in no-color mode.
func TestStatusLineSurvivesClipWindows(t *testing.T) {
	sizes := []TerminalSize{
		{Columns: 80, Rows: 24},
		{Columns: 120, Rows: 30},
		{Columns: 40, Rows: 60},
		{Columns: 200, Rows: 150}, // exactly grid size
		{Columns: 250, Rows: 200}, // larger than grid
	}
	for _, size := range sizes {
		name := fmt.Sprintf("%dx%d", size.Columns, size.Rows)
		t.Run(name, func(t *testing.T) {
			t.Setenv("NO_COLOR", "1")
			var out bytes.Buffer
			r := NewANSI(&out)
			r.Size = size
			h := hudSnapshot{tick: 250, wave: 2, alive: 5, cityHP: 480, cityMaxHP: 500, score: 2}
			s := statusFor(snapshot(200, 150, 96, 72, 7, 5), h)
			if err := r.Render(s); err != nil {
				t.Fatalf("Render: %v", err)
			}
			_, status := gridAndStatusLines(out.String())
			want := wantStatusLine(h)
			if status != want {
				t.Errorf("status line = %q, want %q", status, want)
			}
		})
	}
}

// TestStatusLineUnknownKindSafety: unknown-kind safety is unchanged by
// the status line — the frame renders neutrally, every grid cell is
// drawn, and the status line still carries the exact numbers.
func TestStatusLineUnknownKindSafety(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	var out bytes.Buffer
	r := NewANSI(&out)
	h := hudSnapshot{tick: 250, wave: 2, alive: 5, cityHP: 480, cityMaxHP: 500, score: 2}
	s := statusFor(snapshot(10, 5, 0, 0, 1, 1), h)
	s.Cells[0] = contract.CellState{Kind: contract.Kind(200), IsCity: false}
	if err := r.Render(s); err != nil {
		t.Fatalf("Render: %v", err)
	}
	if n := strings.Count(out.String(), "z"); n != 0 {
		t.Errorf("unknown kind rendered as 'z' %d times, want 0", n)
	}
	if n := countNonEscapedCells(out.String()); n != 50 {
		t.Errorf("cell glyphs = %d, want 50", n)
	}
	_, status := gridAndStatusLines(out.String())
	if want := wantStatusLine(h); status != want {
		t.Errorf("status line = %q, want %q", status, want)
	}
}

// TestWallGlyphNoColor: walls render as 'W' in the NO_COLOR monochrome path
// (user report 2026-12-16: walls had no ASCII representation).
func TestWallGlyphNoColor(t *testing.T) {
	snap := contract.WorldSnapshot{
		Width:  4,
		Height: 1,
		Cells: []contract.CellState{
			{Kind: contract.KindWall},
			{Kind: contract.KindEmpty},
			{Kind: contract.KindTower},
			{Kind: contract.KindCity, IsCity: true},
		},
	}
	var out bytes.Buffer
	r := NewANSI(&out)
	r.Size = TerminalSize{Columns: 4, Rows: 1}
	r.Color = false
	if err := r.Render(snap); err != nil {
		t.Fatalf("Render: %v", err)
	}
	frame := out.String()
	if !strings.Contains(frame, "W") {
		t.Errorf("wall glyph 'W' missing from frame: %q", frame)
	}
}

// --- Story 10 hardening: renderer invariants ---

// TestCellColorByKind pins every cell-color mapping directly (the renderer's
// cellColor is a total function: unknown kinds render neutrally).
func TestCellColorByKind(t *testing.T) {
	cases := []struct {
		name string
		cell contract.CellState
		want string
	}{
		{"city kind", contract.CellState{Kind: contract.KindCity, IsCity: false}, colCity},
		{"city via IsCity short-circuit", contract.CellState{Kind: contract.KindEmpty, IsCity: true}, colCity},
		{"zombie", contract.CellState{Kind: contract.KindZombie}, colZombie},
		{"unit", contract.CellState{Kind: contract.KindUnit}, colUnit},
		{"wall", contract.CellState{Kind: contract.KindWall}, colWall},
		{"tower", contract.CellState{Kind: contract.KindTower}, colTower},
		{"empty", contract.CellState{Kind: contract.KindEmpty}, colEmpty},
		{"unknown kind", contract.CellState{Kind: contract.Kind(200)}, colEmpty},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := cellColor(tc.cell); got != tc.want {
				t.Errorf("cellColor(%s) = %q, want %q", tc.name, got, tc.want)
			}
		})
	}
}

// TestCellGlyphByKind pins the monochrome shape mapping directly: every
// known kind has a distinct single glyph, unknown kinds render as a space.
func TestCellGlyphByKind(t *testing.T) {
	cases := []struct {
		name string
		cell contract.CellState
		want byte
	}{
		{"city", contract.CellState{Kind: contract.KindCity, IsCity: true}, '#'},
		{"zombie", contract.CellState{Kind: contract.KindZombie}, 'z'},
		{"unit", contract.CellState{Kind: contract.KindUnit}, '+'},
		{"wall", contract.CellState{Kind: contract.KindWall}, 'W'},
		{"tower", contract.CellState{Kind: contract.KindTower}, 'T'},
		{"empty", contract.CellState{Kind: contract.KindEmpty}, ' '},
		{"unknown", contract.CellState{Kind: contract.Kind(200)}, ' '},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := cellGlyph(tc.cell); got != tc.want {
				t.Errorf("cellGlyph(%s) = %q, want %q", tc.name, got, tc.want)
			}
		})
	}
}

// TestZombieStackGlyphClamps pins the no-color depth-digit mapping: below
// 1 reads as 1 (a single zombie on the cell), 1..9 reads the digit, and
// anything deeper than the occupancy cap reads 9.
func TestZombieStackGlyphClamps(t *testing.T) {
	cases := []struct {
		depth int
		want  byte
	}{
		{-3, '1'},
		{0, '1'},
		{1, '1'},
		{5, '5'},
		{9, '9'},
		{10, '9'},
		{42, '9'},
	}
	for _, tc := range cases {
		if got := zombieStackGlyph(tc.depth); got != tc.want {
			t.Errorf("zombieStackGlyph(%d) = %q, want %q", tc.depth, got, tc.want)
		}
	}
}

// TestClampI32Bounds pins the direct clamp rule (below lo, above hi, in
// range) — the cursor clamps to the grid through this helper.
func TestClampI32Bounds(t *testing.T) {
	if got := clampI32(-5, 0, 9); got != 0 {
		t.Errorf("clampI32(-5,0,9) = %d, want 0", got)
	}
	if got := clampI32(10, 0, 9); got != 9 {
		t.Errorf("clampI32(10,0,9) = %d, want 9", got)
	}
	if got := clampI32(5, 0, 9); got != 5 {
		t.Errorf("clampI32(5,0,9) = %d, want 5", got)
	}
}

// TestRenderPropagatesWriterError: a failing writer must surface the error
// (and not panic on partial output); the frame loop's exit path relies on
// this.
func TestRenderPropagatesWriterError(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	var fail writerError
	r := NewANSI(&fail)
	r.Color = true
	s := snapshot(10, 5, 0, 0, 1, 1)
	if err := r.Render(s); err == nil {
		t.Error("Render must propagate the writer error")
	}
}

// writerError is a writer that always fails; used to pin the renderer's
// error path.
type writerError struct{}

func (w *writerError) Write([]byte) (int, error) { return 0, errWrite }

var errWrite = errFailed{}

type errFailed struct{}

func (e errFailed) Error() string { return "write failed (test)" }

// TestCursorOverlayEmptyCellColorMode: in color mode, the cursor overlay on
// an empty cell is reverse-video + the empty-ground color code + a space.
func TestCursorOverlayEmptyCellColorMode(t *testing.T) {
	var out bytes.Buffer
	r := newColorRenderer(&out)
	cur := contract.Vec2{X: 8, Y: 0} // empty cell, outside the city block
	r.Cursor = &cur
	s := snapshot(10, 5, 3, 1, 3, 2)
	if err := r.Render(s); err != nil {
		t.Fatalf("Render: %v", err)
	}
	frame := out.String()
	want := "\x1b[7m" + colEmpty + " "
	if !strings.Contains(frame, want) {
		t.Errorf("frame must contain the reverse-video empty-cell overlay %q", want)
	}
}

// TestCursorOverlayOnZombieCellNoColor: the cursor on a zombie cell
// renders a reverse-video overlay of the cell's base glyph (the
// stack-depth digit path is exercised separately by the no-color
// stack-depth fixture).
func TestCursorOverlayOnZombieCellNoColor(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	s := snapshotWithZombies(10, 5, 0, 0, 0, 0, []contract.Vec2{{X: 2, Y: 2}})
	s.Entities = append(s.Entities, contract.EntityView{
		ID: 1, Kind: contract.KindZombie, Pos: contract.Vec2{X: 2, Y: 2},
	})
	var out bytes.Buffer
	r := NewANSI(&out) // detection -> no-color
	cur := contract.Vec2{X: 2, Y: 2}
	r.Cursor = &cur
	if err := r.Render(s); err != nil {
		t.Fatalf("Render: %v", err)
	}
	frame := out.String()
	// OBSERVED BEHAVIOR (pinned): the cursor on a zombie cell inverts the
	// base glyph 'z' — the stack-depth digit ('1'..) applies only to the
	// non-cursor path, NOT the cursor path. This pins the current behavior
	// pending the lead's ruling on whether the overlay should invert the
	// stack digit instead (request S10-CLI-003).
	if !strings.Contains(frame, "\x1b[7mz\x1b[0m") {
		t.Errorf("zombie cursor overlay must be reverse-video of the base glyph 'z' (observed): %q", frame)
	}
	if n := strings.Count(frame, "+"); n != 0 {
		t.Errorf("stray '+' glyphs = %d, want 0", n)
	}
}

// TestCursorOverlayOnZombieCellColorMode: the cursor on a zombie cell in
// color mode inverts the cell's own color block.
func TestCursorOverlayOnZombieCellColorMode(t *testing.T) {
	var out bytes.Buffer
	r := newColorRenderer(&out)
	s := snapshotWithZombies(10, 5, 0, 0, 0, 0, []contract.Vec2{{X: 2, Y: 2}})
	cur := contract.Vec2{X: 2, Y: 2}
	r.Cursor = &cur
	if err := r.Render(s); err != nil {
		t.Fatalf("Render: %v", err)
	}
	frame := out.String()
	want := "\x1b[7m" + colZombie + " "
	if !strings.Contains(frame, want) {
		t.Errorf("zombie cursor overlay must be reverse-video of the zombie color: %q", frame)
	}
}

// TestCursorOverlaySelectedUnitCellWins: when the cursor and the selected
// unit share a cell, the cursor branch wins — the cell carries reverse-video
// + the unit's own color (not the selected-unit yellow), and no yellow is
// emitted anywhere else for that unit.
func TestCursorOverlaySelectedUnitCellWins(t *testing.T) {
	var out bytes.Buffer
	r := newColorRenderer(&out)
	p := contract.Vec2{X: 2, Y: 2}
	s := snapshotWithUnits(10, 5, 0, 0, 0, 0, []contract.Vec2{{X: 2, Y: 2}})
	r.Cursor = &p
	r.Selected = &p
	if err := r.Render(s); err != nil {
		t.Fatalf("Render: %v", err)
	}
	frame := out.String()
	want := "\x1b[7m" + colUnit + " "
	if !strings.Contains(frame, want) {
		t.Errorf("selected-unit cursor overlay must be reverse-video of the unit color: %q", frame)
	}
	if n := strings.Count(frame, colUnitSel); n != 0 {
		t.Errorf("selected-unit yellow emitted %d times, want 0 (cursor branch wins)", n)
	}
}

// TestCursorOverlaySelectedUnitOtherCellKeepsYellow: with the cursor on one
// cell and the selected unit on another, the shared cell's content keeps
// its own treatment: the selected unit cell carries the yellow selected
// color while the cursor cell carries reverse-video of its own cell.
func TestCursorOverlaySelectedUnitOtherCellKeepsYellow(t *testing.T) {
	var out bytes.Buffer
	r := newColorRenderer(&out)
	sel := contract.Vec2{X: 2, Y: 2}
	cur := contract.Vec2{X: 8, Y: 0}
	s := snapshotWithUnits(10, 5, 0, 0, 0, 0, []contract.Vec2{{X: 2, Y: 2}})
	r.Cursor = &cur
	r.Selected = &sel
	if err := r.Render(s); err != nil {
		t.Fatalf("Render: %v", err)
	}
	frame := out.String()
	if n := strings.Count(frame, colUnitSel); n != 1 {
		t.Errorf("selected yellow emitted %d times, want 1", n)
	}
	if !strings.Contains(frame, "\x1b[7m"+colEmpty+" ") {
		t.Errorf("cursor cell must carry reverse-video of empty-cell color: %q", frame)
	}
}

// TestStatusLineCityZero: the status line renders zero city HP exactly
// (post-game-over state), in both color modes.
func TestStatusLineCityZero(t *testing.T) {
	for _, color := range []bool{true, false} {
		t.Run(map[bool]string{true: "color", false: "no-color"}[color], func(t *testing.T) {
			t.Setenv("NO_COLOR", map[bool]string{true: "", false: "1"}[color])
			var out bytes.Buffer
			r := NewANSI(&out)
			r.Color = color
			h := hudSnapshot{tick: 900, wave: 3, alive: 2, cityHP: 0, cityMaxHP: 500, res: 7, score: 99}
			s := statusFor(snapshot(10, 5, 0, 0, 1, 1), h)
			if err := r.Render(s); err != nil {
				t.Fatalf("Render: %v", err)
			}
			_, status := gridAndStatusLines(out.String())
			if want := wantStatusLine(h); status != want {
				t.Errorf("status line = %q, want %q", status, want)
			}
		})
	}
}

// TestFrameGeometryTinyGrid: a degenerate 1x1 grid renders without panic,
// emits one cell glyph per row, and still carries the status/hint tail.
func TestFrameGeometryTinyGrid(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	var out bytes.Buffer
	r := NewANSI(&out)
	s := snapshot(1, 1, 0, 0, 0, 0)
	if err := r.Render(s); err != nil {
		t.Fatalf("Render: %v", err)
	}
	frame := stripEscapes(out.String())
	lines := strings.Split(frame, "\n")
	if len(lines) < 3 {
		t.Fatalf("tiny frame lines = %d, want >= 3 (1 grid + status + hint)", len(lines))
	}
	if !strings.Contains(frame, "tick 1") {
		t.Errorf("status line missing tick: %q", frame)
	}
}

// TestFrameGeometryZeroGridNoPanic: a zero-sized snapshot (grid with no
// cells) renders without panic; the status line still carries the numbers.
func TestFrameGeometryZeroGridNoPanic(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	var out bytes.Buffer
	r := NewANSI(&out)
	s := snapshot(0, 0, 0, 0, 0, 0)
	if err := r.Render(s); err != nil {
		t.Fatalf("Render: %v", err)
	}
	frame := stripEscapes(out.String())
	if !strings.Contains(frame, "tick") {
		t.Errorf("zero-size frame lost the status line: %q", frame)
	}
}

// --- Story 10 hardening: color-detection and probe file-kind paths ---

// TestDetectColorEnabledCharDevice: a real character device (/dev/null)
// with a color-friendly environment resolves to color-enabled — exercises
// the file-half of DetectColorEnabled (the env half is pinned by the
// env-table tests).
func TestDetectColorEnabledCharDevice(t *testing.T) {
	t.Setenv("NO_COLOR", "")
	t.Setenv("TERM", "xterm-256color")
	f, err := os.Open("/dev/null")
	if err != nil {
		t.Skipf("/dev/null unavailable: %v", err)
	}
	defer f.Close()
	if !DetectColorEnabled(f) {
		t.Error("DetectColorEnabled(/dev/null) = false, want true (character device + color env)")
	}
}

// TestDetectColorEnabledRegularFile: a regular file is not a character
// device, so color is disabled — even with envAllowsColor() == true.
func TestDetectColorEnabledRegularFile(t *testing.T) {
	t.Setenv("NO_COLOR", "")
	t.Setenv("TERM", "xterm-256color")
	// A regular file is the file kind most likely to be probed (redirect):
	// no terminal behind it, so color is disabled.
	p := filepath.Join(t.TempDir(), "regular.txt")
	if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
		t.Fatalf("create regular file: %v", err)
	}
	f, err := os.Open(p)
	if err != nil {
		t.Fatalf("open regular file: %v", err)
	}
	defer f.Close()
	if DetectColorEnabled(f) {
		t.Error("DetectColorEnabled(regular file) = true, want false (not a character device)")
	}
}

// TestProbeTerminalSizeRegularFile: the ioctl fails on a regular file —
// the probe returns the zero ("unknown") size and the renderer falls back
// to drawing the full grid.
func TestProbeTerminalSizeRegularFile(t *testing.T) {
	p := filepath.Join(t.TempDir(), "regular.txt")
	if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
		t.Fatalf("create regular file: %v", err)
	}
	f, err := os.Open(p)
	if err != nil {
		t.Fatalf("open regular file: %v", err)
	}
	defer f.Close()
	if size := ProbeTerminalSize(f); size != (TerminalSize{}) {
		t.Errorf("ProbeTerminalSize(regular file) = %+v, want zero size", size)
	}
}

// TestProbeTerminalSizeNonFileWriter: a non-*os.File writer has no
// terminal — the probe returns the zero size without touching the writer.
func TestProbeTerminalSizeNonFileWriter(t *testing.T) {
	var out bytes.Buffer
	if size := ProbeTerminalSize(&out); size != (TerminalSize{}) {
		t.Errorf("ProbeTerminalSize(buffer) = %+v, want zero size", size)
	}
}
