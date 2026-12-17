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

// freshRunFixture builds the post-restart snapshot: the same grid shape,
// zeroed run fields (score 0, wave 0, no kills, no zombies, city at full
// HP) — mirroring what the frame loop renders after the restart block.
// The fresh score is whatever the sim publishes for the first tick; the
// client renders it verbatim (the new formula's base is sim-side).
func freshRunFixture(s contract.WorldSnapshot) contract.WorldSnapshot {
	s.Tick = 0
	s.Wave = 0
	s.AliveZombies = 0
	s.CityHP = s.CityMaxHP
	s.Resources = 0
	s.Score = 0
	s.Kills = 0
	s.GameOver = false
	return s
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

// TestGameOverBannerRenders asserts the Story 4/8 game-over screen, in
// BOTH color modes (the banner is plain text in both, pinned byte-for-byte):
// when snapshot.GameOver is true, the frame trails the status line with a
// blank line, a "GAME OVER" banner, a prominent "FINAL SCORE: %d" line
// (the run's score, faithfully rendered), the run's summary (waves
// survived, kills), the session's run-history line (newest first), and a
// restart prompt. The frozen world stays visible above the banner
// (renderer choice: append, never hide), so every grid cell is still
// drawn.
func TestGameOverBannerRenders(t *testing.T) {
	for _, color := range []bool{true, false} {
		name := fmt.Sprintf("color=%v", color)
		t.Run(name, func(t *testing.T) {
			t.Setenv("NO_COLOR", map[bool]string{true: "", false: "1"}[color])
			var out bytes.Buffer
			r := NewANSI(&out)
			r.Color = color
			s, h := gameOverFixture(t)
			r.History = []int64{h.score} // at the latch, this run is the newest entry
			if err := r.Render(s); err != nil {
				t.Fatalf("Render: %v", err)
			}
			frame := stripEscapes(out.String())
			// Banner lines, in order, after the status line: blank line,
			// banner, final score line, summary, history line, prompt.
			wantLines := []string{
				wantStatusLine(h),
				"keys: 0-4 select | WASD/arrows target | Enter send | Esc clear | b/t build | x demolish",
				"",
				"GAME OVER",
				fmt.Sprintf("FINAL SCORE: %d", h.score),
				fmt.Sprintf("waves survived: %d | kills: %d", h.wave, h.kills),
				fmt.Sprintf("run history (newest first): %s", historyLine([]int64{h.score})),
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
			// The frozen world stays visible: the full grid is still drawn.
			// The frame is <grid rows> + the wantLines tail above; the grid
			// is the fixture's 5 rows, every cell accounted for.
			grid := lines[:len(lines)-len(wantLines)]
			if len(grid) != 5 {
				t.Fatalf("grid rows = %d, want 5 (lines: %q)", len(grid), grid)
			}
			if color {
				// Color mode: every cell is a space; the city is
				// distinguished by the blue SGR (one run), not a '#'.
				if n := strings.Count(strings.Join(grid, "\n"), " "); n != 50 {
					t.Errorf("grid spaces = %d, want %d (frozen world must stay visible)", n, 50)
				}
				if n := strings.Count(out.String(), colCity); n != 1 {
					t.Errorf("city color emitted %d times, want 1 (frozen city)", n)
				}
			} else {
				if n := strings.Count(strings.Join(grid, "\n"), " "); n != 50-1 {
					t.Errorf("grid spaces = %d, want %d (frozen world must stay visible)", n, 50-1)
				}
				if n := strings.Count(strings.Join(grid, "\n"), "#"); n != 1 {
					t.Errorf("grid '#' = %d, want 1 (city cell)", n)
				}
			}
		})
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

// TestGameOverHistoryLineRenders pins the Story 8 run-history line: when
// the session has finished runs, the game-over screen lists the newest
// scores (newest first) in one plain-text line, in BOTH color modes (the
// banner is plain text, identical in both, pinned byte-for-byte).
func TestGameOverHistoryLineRenders(t *testing.T) {
	for _, color := range []bool{true, false} {
		t.Run(fmt.Sprintf("color=%v", color), func(t *testing.T) {
			t.Setenv("NO_COLOR", map[bool]string{true: "", false: "1"}[color])
			var out bytes.Buffer
			r := NewANSI(&out)
			r.Color = color
			s, h := gameOverFixture(t)
			r.History = []int64{h.score, 38, 17} // newest first, 3-run session
			if err := r.Render(s); err != nil {
				t.Fatalf("Render: %v", err)
			}
			frame := stripEscapes(out.String())
			want := "run history (newest first): 2 | 38 | 17"
			if !strings.Contains(frame, want) {
				t.Errorf("frame does not contain %q\nlines: %q", want, strings.Split(frame, "\n"))
			}
			// The history line trails the summary line and precedes the
			// restart prompt (banner order, like the Story 4 prompt).
			lines := strings.Split(frame, "\n")
			hi := len(lines) - 1 // restart prompt is the last line
			if lines[hi-1] != want {
				t.Errorf("history line is line %d = %q, want %q", hi-1, lines[hi-1], want)
			}
			if lines[hi] != "press any key to restart" {
				t.Errorf("prompt line = %q, want restart prompt", lines[hi])
			}
		})
	}
}

// TestGameOverHistoryLineOmittedWhenEmpty pins the defensive case: no
// recorded runs (e.g. the renderer is driven directly with a nil History)
// -> no history line, and the banner ends at the summary line.
func TestGameOverHistoryLineOmittedWhenEmpty(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	var out bytes.Buffer
	r := NewANSI(&out)
	s, h := gameOverFixture(t)
	// No History assigned (nil).
	if err := r.Render(s); err != nil {
		t.Fatalf("Render: %v", err)
	}
	frame := stripEscapes(out.String())
	if strings.Contains(frame, "run history") {
		t.Errorf("frame contains a history line with no recorded runs: %q", frame)
	}
	lines := strings.Split(frame, "\n")
	wantSummary := fmt.Sprintf("waves survived: %d | kills: %d", h.wave, h.kills)
	if lines[len(lines)-2] != wantSummary {
		t.Errorf("line before prompt = %q, want summary %q", lines[len(lines)-2], wantSummary)
	}
	if lines[len(lines)-1] != "press any key to restart" {
		t.Errorf("last line = %q, want restart prompt", lines[len(lines)-1])
	}
}

// TestFinalScoreLineProminent pins the prominent final score: it stands on
// its own line, immediately under the "GAME OVER" banner, is plain text in
// both color modes (no SGR, byte-identical), and renders the snapshot's
// score verbatim — the client never recomputes the formula.
func TestFinalScoreLineProminent(t *testing.T) {
	for _, color := range []bool{true, false} {
		t.Run(fmt.Sprintf("color=%v", color), func(t *testing.T) {
			t.Setenv("NO_COLOR", map[bool]string{true: "", false: "1"}[color])
			var out bytes.Buffer
			r := NewANSI(&out)
			r.Color = color
			s, _ := gameOverFixture(t)
			s.Score = 12345 // arbitrary large score: no recompute, no clamp
			s.GameOver = true
			if err := r.Render(s); err != nil {
				t.Fatalf("Render: %v", err)
			}
			frame := stripEscapes(out.String())
			lines := strings.Split(frame, "\n")
			// Banner, then final score, then summary: find the FINAL SCORE line.
			idx := -1
			for i, line := range lines {
				if line == "GAME OVER" {
					idx = i
					break
				}
			}
			if idx < 0 {
				t.Fatalf("frame has no GAME OVER banner: %q", frame)
			}
			if idx+1 >= len(lines) || lines[idx+1] != "FINAL SCORE: 12345" {
				t.Errorf("line after banner = %q, want %q", lines[idx+1], "FINAL SCORE: 12345")
			}
		})
	}
}

// TestRestartDisplaysFreshFrame pins the endless-loop reset: after the
// restart block, the frame loop renders a fresh snapshot — the score is
// whatever the new world publishes (0 here), the game-over screen and
// its prompt are GONE, and the recorded run history must NOT bleed onto
// the fresh frame (it stays recorded in the history — it is shown only on
// the game-over screen).
func TestRestartDisplaysFreshFrame(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	var out bytes.Buffer
	r := NewANSI(&out)
	s, h := gameOverFixture(t)
	r.History = []int64{h.score}
	if err := r.Render(s); err != nil {
		t.Fatalf("Render game-over frame: %v", err)
	}
	gameOverFrame := stripEscapes(out.String())
	if !strings.Contains(gameOverFrame, "GAME OVER") {
		t.Fatalf("setup: game-over frame missing banner: %q", gameOverFrame)
	}

	// The restart block: render the fresh snapshot through the same
	// renderer (the loop mirrors History, Cursor and BuildMode per frame;
	// the renderer holds no per-run state, so the fresh frame is what the
	// player sees on the first frame of the new run).
	fresh := freshRunFixture(statusFor(snapshot(10, 5, 0, 0, 1, 1), hudSnapshot{
		tick: 0, wave: 0, alive: 0, cityHP: 500, cityMaxHP: 500,
		res: 0, score: 0, kills: 0, gameOver: false,
	}))
	// Keep the renderer's History as the loop would (persisted across the
	// restart): a fresh frame must still not display it.
	r.History = []int64{h.score}
	out.Reset()
	if err := r.Render(fresh); err != nil {
		t.Fatalf("Render fresh frame: %v", err)
	}
	frame := stripEscapes(out.String())
	for _, unwanted := range []string{"GAME OVER", "FINAL SCORE", "waves survived", "press any key to restart", "run history"} {
		if strings.Contains(frame, unwanted) {
			t.Errorf("fresh frame contains %q (stale run data must not bleed across)", unwanted)
		}
	}
	_, status := gridAndStatusLines(out.String())
	if want := wantStatusLine(hudSnapshot{tick: 0, wave: 0, alive: 0, cityHP: 500, cityMaxHP: 500, res: 0, score: 0}); status != want {
		t.Errorf("fresh status line = %q, want %q", status, want)
	}
	// The status line still carries the fresh score verbatim (0 here — the
	// sim publishes the new formula's base; the client renders it as-is).
	if !strings.Contains(status, "score 0") {
		t.Errorf("fresh status line must carry the fresh score, got %q", status)
	}
}

// --- Story 10 hardening: game-over banner invariants ---

// TestGameOverBannerTailIdenticalAcrossModes pins the color-vs-NO_COLOR
// invariant for the banner: the plain-text tail (blank line, GAME OVER
// banner, FINAL SCORE, summary, history line, restart prompt) is
// BYTE-IDENTICAL in both modes — only the grid treatment differs. With
// the same fixture and the same History, the two frames' banner tails
// must agree exactly.
func TestGameOverBannerTailIdenticalAcrossModes(t *testing.T) {
	tails := make([]string, 2)
	for i, color := range []bool{true, false} {
		t.Run(fmt.Sprintf("color=%v", color), func(t *testing.T) {
			t.Setenv("NO_COLOR", map[bool]string{true: "", false: "1"}[color])
			var out bytes.Buffer
			r := NewANSI(&out)
			r.Color = color
			s, h := gameOverFixture(t)
			r.History = []int64{h.score, 11, 5}
			if err := r.Render(s); err != nil {
				t.Fatalf("Render: %v", err)
			}
			lines := strings.Split(stripEscapes(out.String()), "\n")
			idx := -1
			for j, line := range lines {
				if line == "GAME OVER" {
					idx = j
					break
				}
			}
			if idx < 0 {
				t.Fatalf("frame has no GAME OVER banner: %q", lines)
			}
			// The tail from the blank line before the banner (the first
			// empty line at/before the banner joins with the banner).
			start := idx
			if start > 0 && lines[start-1] == "" {
				start--
			}
			tails[i] = strings.Join(lines[start:], "\n")
		})
	}
	if tails[0] != tails[1] {
		t.Errorf("banner tails differ across modes:\ncolor:    %q\nno-color: %q", tails[0], tails[1])
	}
}

// TestGameOverHistoryLineOmittedWhenEmptyColorMode: the no-history case is
// pinned in no-color mode by the existing test; pin the identical tail in
// color mode (plain text, identical treatment).
func TestGameOverHistoryLineOmittedWhenEmptyColorMode(t *testing.T) {
	t.Setenv("NO_COLOR", "")
	var out bytes.Buffer
	r := newColorRenderer(&out)
	s, h := gameOverFixture(t)
	if err := r.Render(s); err != nil {
		t.Fatalf("Render: %v", err)
	}
	frame := stripEscapes(out.String())
	if strings.Contains(frame, "run history") {
		t.Errorf("frame contains a history line with no recorded runs: %q", frame)
	}
	lines := strings.Split(frame, "\n")
	wantSummary := fmt.Sprintf("waves survived: %d | kills: %d", h.wave, h.kills)
	if lines[len(lines)-2] != wantSummary {
		t.Errorf("line before prompt = %q, want summary %q", lines[len(lines)-2], wantSummary)
	}
	if lines[len(lines)-1] != "press any key to restart" {
		t.Errorf("last line = %q, want restart prompt", lines[len(lines)-1])
	}
}

// TestGameOverBannerFrozenGridLineCount: the frozen world stays visible
// under the banner — the grid section holds exactly the fixture's grid
// rows (5 for a 10x5 fixture) with every cell accounted for, before the
// status line, in both modes.
func TestGameOverBannerFrozenGridLineCount(t *testing.T) {
	for _, color := range []bool{true, false} {
		t.Run(fmt.Sprintf("color=%v", color), func(t *testing.T) {
			t.Setenv("NO_COLOR", map[bool]string{true: "", false: "1"}[color])
			var out bytes.Buffer
			r := NewANSI(&out)
			r.Color = color
			s, _ := gameOverFixture(t) // 10x5 grid, one city cell
			if err := r.Render(s); err != nil {
				t.Fatalf("Render: %v", err)
			}
			lines := strings.Split(stripEscapes(out.String()), "\n")
			// The grid is the first 5 lines; the status line follows.
			if len(lines) < 6 {
				t.Fatalf("frame lines = %d, want at least 6 (5 grid + status): %q", len(lines), lines)
			}
			grid := lines[:5]
			for i, row := range grid {
				if len(row) != 10 {
					t.Errorf("grid row %d has %d cells, want 10: %q", i, len(row), row)
				}
			}
		})
	}
}
