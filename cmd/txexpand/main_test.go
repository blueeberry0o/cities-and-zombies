package main

import (
	"strings"
	"testing"
)

// TestExpandReplaysMinimalLog: the headless expander turns a minimal log
// (header + input trace) back into the full per-tick transaction trace
// (user request 2026-12-16: log expansion without the UI layer).
func TestExpandReplaysMinimalLog(t *testing.T) {
	in := "# seed=42 growth=2 grid=200x150 city=97,73,7,5\n" +
		"input tick=100 keys=\"w\" cmds=- restart=false\n" +
		"input tick=200 keys=- cmds=- restart=false\n"
	var out strings.Builder
	if err := Expand(strings.NewReader(in), &out); err != nil {
		t.Fatalf("Expand: %v", err)
	}
	got := out.String()
	// Wave 1 fires at tick 100 with 1+floor(1*2)=3 zombies (ids 40-42 at
	// seed 42); wave 2 at tick 200 adds 5 more.
	for _, want := range []string{"tick 100:", "+40:z@", "+41:z@", "+42:z@", "wave 1", "tick 200:", "wave 2"} {
		if !strings.Contains(got, want) {
			t.Errorf("expanded trace missing %q; got:\n%s", want, got)
		}
	}
}

// TestExpandRestartSegments: a restart=true marker starts a new segment; the
// new world replays its own tick numbering, so the wave-1 spawn line appears
// once per segment.
func TestExpandRestartSegments(t *testing.T) {
	in := "# seed=42 growth=2 grid=200x150 city=97,73,7,5\n" +
		"input tick=100 keys=\"x\" cmds=- restart=true\n" +
		"input tick=100 keys=\"w\" cmds=- restart=false\n"
	var out strings.Builder
	if err := Expand(strings.NewReader(in), &out); err != nil {
		t.Fatalf("Expand: %v", err)
	}
	n := strings.Count(out.String(), "\ntick 100:") + boolCount(strings.HasPrefix(out.String(), "tick 100:"))
	if n != 2 {
		t.Errorf("want 2 tick-100 lines (one per segment), got %d:\n%s", n, out.String())
	}
}

// TestExpandMissingHeader: a log without the seed/growth header cannot be
// replayed; Expand must fail rather than guess.
func TestExpandMissingHeader(t *testing.T) {
	var out strings.Builder
	if err := Expand(strings.NewReader("input tick=100 keys=\"w\" cmds=- restart=false\n"), &out); err == nil {
		t.Fatal("Expand without header must error")
	}
}

func boolCount(b bool) int {
	if b {
		return 1
	}
	return 0
}
