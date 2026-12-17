package client

import (
	"bytes"
	"strconv"
	"strings"
	"testing"
)

// newCostRenderer returns a renderer in the requested color mode with the
// Story 7 build-cost map injected, forcing color detection deterministically
// (a bytes.Buffer is never a character device, so NewANSI would auto-select
// no-color; tests force the field explicitly, same as the other render
// tests).
func newCostRenderer(buf *bytes.Buffer, color bool, costs map[BuildMode]int64) *ANSI {
	r := NewANSI(buf)
	r.Color = color
	r.BuildCosts = costs
	return r
}

// statusAndHint returns the status line and the hint line of a frame.
func statusAndHint(t *testing.T, frame string) (status, hint string) {
	t.Helper()
	lines := strings.Split(stripEscapes(frame), "\n")
	if len(lines) < 3 {
		t.Fatalf("frame has %d lines, want at least 3 (grid + status + hint): %q", len(lines), lines)
	}
	return lines[len(lines)-2], lines[len(lines)-1]
}

// TestStatusLineShowsResources pins the Story 7 HUD field: the resource
// pool from WorldSnapshot.Resources appears in the status line in BOTH
// color and no-color modes (the status line is plain text in both, so the
// two frames agree exactly), and the frame ends with reset + cursor show.
func TestStatusLineShowsResources(t *testing.T) {
	for _, color := range []bool{true, false} {
		name := map[bool]string{true: "color mode", false: "no-color mode"}[color]
		t.Run(name, func(t *testing.T) {
			t.Setenv("NO_COLOR", map[bool]string{true: "", false: "1"}[color])
			var out bytes.Buffer
			r := NewANSI(&out)
			r.Color = color
			h := hudSnapshot{tick: 250, wave: 2, alive: 5, cityHP: 480, cityMaxHP: 500, res: 123, score: 2}
			s := statusFor(snapshot(200, 150, 96, 72, 7, 5), h)
			if err := r.Render(s); err != nil {
				t.Fatalf("Render: %v", err)
			}
			status, _ := statusAndHint(t, out.String())
			want := wantStatusLine(h)
			if status != want {
				t.Errorf("status line = %q, want %q", status, want)
			}
			if !strings.Contains(status, "res 123") {
				t.Errorf("status line %q is missing the resource pool", status)
			}
			if !strings.HasSuffix(out.String(), "\x1b[0m\x1b[?25h") {
				t.Error("frame must end with color reset + cursor show")
			}
			if !color && strings.Contains(out.String(), "38;5;") {
				t.Error("no-color mode must emit no SGR sequences")
			}
		})
	}
}

// TestBuildCostHintWall is the Story 7 build-cost display in wall mode:
// the hint carries the pending-placement cost when the renderer is given
// the cost; with a sufficient pool it carries no warning; with a short
// pool it carries the INSUFFICIENT warning with the actual amount. The
// SAME plain-text hint is produced in color and no-color modes.
func TestBuildCostHintWall(t *testing.T) {
	cases := []struct {
		name string
		res  int64
		want string
	}{
		{"sufficient pool", 50, "[build:wall cost=50]"},
		{"short pool", 20, "[build:wall cost=50] INSUFFICIENT (have 20)"},
		{"zero pool", 0, "[build:wall cost=50] INSUFFICIENT (have 0)"},
	}
	for _, color := range []bool{true, false} {
		t.Run(map[bool]string{true: "color", false: "no-color"}[color], func(t *testing.T) {
			t.Setenv("NO_COLOR", map[bool]string{true: "", false: "1"}[color])
			for _, tc := range cases {
				t.Run(tc.name, func(t *testing.T) {
					var out bytes.Buffer
					r := newCostRenderer(&out, color, map[BuildMode]int64{BuildWall: 50})
					r.BuildMode = BuildWall
					s := statusFor(snapshot(10, 5, 0, 0, 1, 1), hudSnapshot{res: tc.res})
					if err := r.Render(s); err != nil {
						t.Fatalf("Render: %v", err)
					}
					status, hint := statusAndHint(t, out.String())
					wantHint := "keys: 0-4 select | WASD/arrows target | Enter send | Esc clear | b/t build | x demolish " + tc.want
					if hint != wantHint {
						t.Errorf("hint = %q, want %q", hint, wantHint)
					}
					if tc.res >= 50 && strings.Contains(hint, "INSUFFICIENT") {
						t.Errorf("hint %q must not warn on a sufficient pool", hint)
					}
					if !strings.Contains(status, "res "+strconv.Itoa(int(tc.res))) {
						t.Errorf("status line %q missing resource pool", status)
					}
				})
			}
		})
	}
}

// TestBuildCostHintTower: tower mode carries its own cost, and a short
// pool warns with the exact amount (same suffix shape as wall mode).
func TestBuildCostHintTower(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	var out bytes.Buffer
	r := newCostRenderer(&out, false, map[BuildMode]int64{BuildWall: 50, BuildTower: 200})
	r.BuildMode = BuildTower
	s := statusFor(snapshot(10, 5, 0, 0, 1, 1), hudSnapshot{res: 5})
	if err := r.Render(s); err != nil {
		t.Fatalf("Render: %v", err)
	}
	_, hint := statusAndHint(t, out.String())
	want := "keys: 0-4 select | WASD/arrows target | Enter send | Esc clear | b/t build | x demolish [build:tower cost=200] INSUFFICIENT (have 5)"
	if hint != want {
		t.Errorf("hint = %q, want %q", hint, want)
	}
}

// TestDemolishModeShowsNoCost: demolish is a removal, not a paid build — the
// hint carries the mode suffix and no cost, even with a cost map injected.
func TestDemolishModeShowsNoCost(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	var out bytes.Buffer
	r := newCostRenderer(&out, false, map[BuildMode]int64{BuildWall: 50, BuildTower: 200})
	r.BuildMode = BuildDemolish
	s := statusFor(snapshot(10, 5, 0, 0, 1, 1), hudSnapshot{res: 0})
	if err := r.Render(s); err != nil {
		t.Fatalf("Render: %v", err)
	}
	_, hint := statusAndHint(t, out.String())
	want := "keys: 0-4 select | WASD/arrows target | Enter send | Esc clear | b/t build | x demolish [demolish]"
	if hint != want {
		t.Errorf("hint = %q, want %q", hint, want)
	}
	if strings.Contains(hint, "cost=") || strings.Contains(hint, "INSUFFICIENT") {
		t.Errorf("demolish hint must carry no cost/warning: %q", hint)
	}
}

// TestUnknownCostShowsNoSuffix: a mode with no cost entry in BuildCosts
// shows the bare mode suffix (unchanged Story 6 behavior) — the renderer
// never guesses a cost it was not given.
func TestUnknownCostShowsNoSuffix(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	var out bytes.Buffer
	r := newCostRenderer(&out, false, nil)
	r.BuildMode = BuildWall
	s := statusFor(snapshot(10, 5, 0, 0, 1, 1), hudSnapshot{res: 20})
	if err := r.Render(s); err != nil {
		t.Fatalf("Render: %v", err)
	}
	_, hint := statusAndHint(t, out.String())
	want := "keys: 0-4 select | WASD/arrows target | Enter send | Esc clear | b/t build | x demolish [build:wall]"
	if hint != want {
		t.Errorf("hint = %q, want %q", hint, want)
	}
	if strings.Contains(hint, "cost=") || strings.Contains(hint, "INSUFFICIENT") {
		t.Errorf("unknown cost must not fabricate a suffix: %q", hint)
	}
}

// TestBuildModeSuffixIdenticalAcrossModes asserts the color/no-color
// consistency rule for the Story 7 suffix: the SAME plain-text tail
// (status + hint) is produced in both modes — the suffix is plain text in
// both, in the same order, with nothing color-dependent.
func TestBuildModeSuffixIdenticalAcrossModes(t *testing.T) {
	tails := make([]string, 2)
	for i, color := range []bool{true, false} {
		var out bytes.Buffer
		r := newCostRenderer(&out, color, map[BuildMode]int64{BuildWall: 50})
		r.BuildMode = BuildWall
		s := statusFor(snapshot(10, 5, 0, 0, 1, 1), hudSnapshot{res: 20, tick: 7, wave: 1})
		if err := r.Render(s); err != nil {
			t.Fatalf("Render: %v", err)
		}
		status, hint := statusAndHint(t, out.String())
		tails[i] = status + "\n" + hint
	}
	if tails[0] != tails[1] {
		t.Errorf("color and no-color status/hint tails differ:\ncolor:    %q\nno-color: %q", tails[0], tails[1])
	}
}

// --- Story 10 hardening: hint-suffix invariants ---

// TestBuildCostHintZeroCost: a 0-cost build mode shows the bare
// "[build:wall cost=0]" suffix — a zero pool is NOT below a zero cost.
func TestBuildCostHintZeroCost(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	var out bytes.Buffer
	r := newCostRenderer(&out, false, map[BuildMode]int64{BuildWall: 0})
	r.BuildMode = BuildWall
	s := statusFor(snapshot(10, 5, 0, 0, 1, 1), hudSnapshot{res: 0})
	if err := r.Render(s); err != nil {
		t.Fatalf("Render: %v", err)
	}
	_, hint := statusAndHint(t, out.String())
	want := "keys: 0-4 select | WASD/arrows target | Enter send | Esc clear | b/t build | x demolish [build:wall cost=0]"
	if hint != want {
		t.Errorf("hint = %q, want %q", hint, want)
	}
	if strings.Contains(hint, "INSUFFICIENT") {
		t.Errorf("zero cost/zero pool must not warn: %q", hint)
	}
}

// TestBuildCostHintInsufficientExactAmount: a 1-resource short pool warns
// with the exact amount — boundary case just below the cost.
func TestBuildCostHintInsufficientExactAmount(t *testing.T) {
	for _, color := range []bool{true, false} {
		t.Run(map[bool]string{true: "color", false: "no-color"}[color], func(t *testing.T) {
			t.Setenv("NO_COLOR", map[bool]string{true: "", false: "1"}[color])
			var out bytes.Buffer
			r := newCostRenderer(&out, color, map[BuildMode]int64{BuildTower: 100})
			r.BuildMode = BuildTower
			s := statusFor(snapshot(10, 5, 0, 0, 1, 1), hudSnapshot{res: 1})
			if err := r.Render(s); err != nil {
				t.Fatalf("Render: %v", err)
			}
			_, hint := statusAndHint(t, out.String())
			want := "keys: 0-4 select | WASD/arrows target | Enter send | Esc clear | b/t build | x demolish [build:tower cost=100] INSUFFICIENT (have 1)"
			if hint != want {
				t.Errorf("hint = %q, want %q", hint, want)
			}
		})
	}
}

// TestBuildCostHintSufficientAtExactCost: res == cost is NOT short — no
// warning, but the cost suffix still shows.
func TestBuildCostHintSufficientAtExactCost(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	var out bytes.Buffer
	r := newCostRenderer(&out, false, map[BuildMode]int64{BuildWall: 50})
	r.BuildMode = BuildWall
	s := statusFor(snapshot(10, 5, 0, 0, 1, 1), hudSnapshot{res: 50})
	if err := r.Render(s); err != nil {
		t.Fatalf("Render: %v", err)
	}
	_, hint := statusAndHint(t, out.String())
	want := "keys: 0-4 select | WASD/arrows target | Enter send | Esc clear | b/t build | x demolish [build:wall cost=50]"
	if hint != want {
		t.Errorf("hint = %q, want %q", hint, want)
	}
}

// TestUnknownBuildModeShowsNoSuffix: an out-of-vocabulary BuildMode
// (String() == "") shows NO suffix at all — the renderer never guesses a
// mode it does not recognize.
func TestUnknownBuildModeShowsNoSuffix(t *testing.T) {
	if got := BuildMode(5).String(); got != "" {
		t.Fatalf("unknown BuildMode String() = %q, want empty", got)
	}
	t.Setenv("NO_COLOR", "1")
	var out bytes.Buffer
	r := newCostRenderer(&out, false, map[BuildMode]int64{BuildWall: 50})
	r.BuildMode = BuildMode(5)
	s := statusFor(snapshot(10, 5, 0, 0, 1, 1), hudSnapshot{res: 20})
	if err := r.Render(s); err != nil {
		t.Fatalf("Render: %v", err)
	}
	_, hint := statusAndHint(t, out.String())
	baseHint := "keys: 0-4 select | WASD/arrows target | Enter send | Esc clear | b/t build | x demolish"
	if hint != baseHint {
		t.Errorf("hint = %q, want bare %q", hint, baseHint)
	}
}
