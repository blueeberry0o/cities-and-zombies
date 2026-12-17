package client

import (
	"bytes"
	"fmt"
	"strings"
	"testing"

	"citiesandzombies/contract"
)

// gameOverFixture builds a fake snapshot carrying non-zero values for every
// Story 4 HUD field, so tests assert the exact numbers rather than zeros.
func gameOverFixture(t *testing.T) (contract.WorldSnapshot, hudSnapshot) {
	t.Helper()
	h := hudSnapshot{
		tick: 900, wave: 3, alive: 4,
		cityHP: 0, cityMaxHP: 500,
		score: 2, kills: 7,
		gameOver: true,
	}
	return statusFor(snapshot(10, 5, 0, 0, 1, 1), h), h
}

// TestStatusLineCarriesStory4Fields asserts the Story 4/7 status line
// carries CityHP/CityMaxHP/Score/Wave (and tick/alive/resources) from a fake
// snapshot, in both color modes — the HUD requirement, headless.
func TestStatusLineCarriesStory4Fields(t *testing.T) {
	for _, color := range []bool{true, false} {
		name := fmt.Sprintf("color=%v", color)
		t.Run(name, func(t *testing.T) {
			t.Setenv("NO_COLOR", map[bool]string{true: "", false: "1"}[color])
			var out bytes.Buffer
			r := NewANSI(&out)
			r.Color = color
			h := hudSnapshot{
				tick: 900, wave: 3, alive: 4,
				cityHP: 123, cityMaxHP: 500,
				score: 3, kills: 7,
			}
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

// TestGameOverBannerRenders asserts the Story 4 game-over screen: when
// snapshot.GameOver is true, the frame trails the status line with a
// GAME OVER banner carrying the run's summary (waves survived, kills,
// score) and a restart prompt. The frozen world stays visible above the
// banner (renderer choice: append, never hide), so every grid cell is
// still drawn.
func TestGameOverBannerRenders(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	var out bytes.Buffer
	r := NewANSI(&out)
	s, h := gameOverFixture(t)
	if err := r.Render(s); err != nil {
		t.Fatalf("Render: %v", err)
	}
	frame := stripEscapes(out.String())
	// Banner lines, in order, after the status line: blank line, banner,
	// summary, prompt (the renderer writes "\n\nGAME OVER\n...\n...").
	wantLines := []string{
		wantStatusLine(h),
		"keys: 0-4 select | WASD/arrows target | Enter send | Esc clear | b/t build | x demolish",
		"",
		"GAME OVER",
		fmt.Sprintf("waves survived: %d | kills: %d | score: %d", h.wave, h.kills, h.score),
		"press any key to restart",
	}
	lines := strings.Split(frame, "\n")
	if len(lines) < len(wantLines) {
		t.Fatalf("frame has %d lines, want at least %d", len(lines), len(wantLines))
	}
	tail := lines[len(lines)-len(wantLines):]
	for i, want := range wantLines {
		if tail[i] != want {
			t.Errorf("tail line %d = %q, want %q", i, tail[i], want)
		}
	}
	// The frozen world stays visible: the full grid is still drawn. The
	// frame is <grid rows> + the wantLines tail above; the grid is the
	// fixture's 5 rows, every cell accounted for.
	grid := lines[:len(lines)-len(wantLines)]
	if len(grid) != 5 {
		t.Fatalf("grid rows = %d, want 5 (lines: %q)", len(grid), grid)
	}
	if n := strings.Count(strings.Join(grid, "\n"), " "); n != 50-1 {
		t.Errorf("grid spaces = %d, want %d (frozen world must stay visible)", n, 50-1)
	}
	if n := strings.Count(strings.Join(grid, "\n"), "#"); n != 1 {
		t.Errorf("grid '#' = %d, want 1 (city cell)", n)
	}
}

// TestNoGameOverBanner asserts the banner is absent while the game is
// running: GameOver=false frames end at the status line.
func TestNoGameOverBanner(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	var out bytes.Buffer
	r := NewANSI(&out)
	s, _ := gameOverFixture(t)
	s.GameOver = false
	if err := r.Render(s); err != nil {
		t.Fatalf("Render: %v", err)
	}
	frame := out.String()
	for _, unwanted := range []string{"GAME OVER", "waves survived", "press any key to restart"} {
		if strings.Contains(frame, unwanted) {
			t.Errorf("frame contains %q while GameOver=false", unwanted)
		}
	}
	if !strings.HasSuffix(frame, "keys: 0-4 select | WASD/arrows target | Enter send | Esc clear | b/t build | x demolish"+"\x1b[0m\x1b[?25h") {
		t.Error("frame must end with keymap hint, reset + cursor show")
	}
}

// TestGameOverBannerUnknownKindSafety: the banner does not disturb
// unknown-kind safety — an out-of-vocabulary Kind still renders as a
// neutral glyph, every grid cell is drawn, and the frame still ends with
// reset + cursor show.
func TestGameOverBannerUnknownKindSafety(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	var out bytes.Buffer
	r := NewANSI(&out)
	s, _ := gameOverFixture(t)
	s.GameOver = true
	s.Cells[0] = contract.CellState{Kind: contract.Kind(200), IsCity: false}
	if err := r.Render(s); err != nil {
		t.Fatalf("Render: %v", err)
	}
	frame := out.String()
	if n := strings.Count(frame, "z"); n != 0 {
		t.Errorf("unknown kind rendered as 'z' %d times, want 0", n)
	}
	// Grid section only: the banner adds extra (non-grid) output below it,
	// so count the grid rows alone (5 fixture rows, every cell drawn).
	grid := strings.Split(frame, "\n")[:5]
	if n := strings.Count(strings.Join(grid, "\n"), " "); n != 50 {
		t.Errorf("grid spaces = %d, want 50", n)
	}
	if !strings.HasSuffix(frame, "\x1b[0m\x1b[?25h") {
		t.Error("frame must end with reset + cursor show")
	}
}
