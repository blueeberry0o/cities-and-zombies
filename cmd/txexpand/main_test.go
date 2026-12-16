package main

import (
	"fmt"
	"strings"
	"testing"

	"citiesandzombies/client"
	"citiesandzombies/contract"
	"citiesandzombies/game"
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

// TestExpandEndLineValidation: the end line's state hash validates the
// expansion: a correct hash passes, a tampered hash fails with a mismatch
// error, and a tampered HUD field fails the cross-check.
func TestExpandEndLineValidation(t *testing.T) {
	// Replay the fixture run to compute the true chain digest.
	w := game.NewGame(42)
	w.SetWaveGrowth(2.0)
	sh := game.NewStateHasher(game.Width, game.Height)
	input := client.NewInputState(game.Width, game.Height)
	var last contract.WorldSnapshot
	for tick := int64(1); tick <= 100; tick++ {
		var cmds []contract.Command
		if tick == 100 {
			c, _ := input.Feed([]byte("w"))
			cmds = c
		}
		snap := w.Step(cmds)
		sh.Add(snap.Tick, snap)
		last = snap
	}
	endLine := fmt.Sprintf("# end seed=42 growth=2 tick=%d cityHP=%d cityMaxHP=%d alive=%d kills=%d score=%d wave=%d units=%d hash=%s reason=ctrl-c",
		last.Tick, last.CityHP, last.CityMaxHP, last.AliveZombies, last.Kills, last.Score, last.Wave, 4, sh.Hex())
	in := "# seed=42 growth=2 grid=200x150 city=97,73,7,5\n" +
		"input tick=100 keys=\"w\" cmds=- restart=false\n" + endLine + "\n"

	var out strings.Builder
	if err := Expand(strings.NewReader(in), &out); err != nil {
		t.Fatalf("Expand with valid end line: %v", out.String())
	}
	if !strings.Contains(out.String(), "+40:z@") {
		t.Fatalf("expanded trace missing wave-1 spawns: %q", out.String())
	}
	// Tamper the hash: expansion must refuse.
	bad := strings.Replace(in, sh.Hex(), strings.Repeat("0", 64), 1)
	if err := Expand(strings.NewReader(bad), &strings.Builder{}); err == nil {
		t.Fatal("Expand with tampered hash must error")
	}
	// Tamper a HUD field: expansion must refuse.
	bad2 := strings.Replace(in, "cityHP="+fmt.Sprint(last.CityHP), "cityHP=1", 1)
	if err := Expand(strings.NewReader(bad2), &strings.Builder{}); err == nil {
		t.Fatal("Expand with tampered cityHP must error")
	}
}

// TestParseInputLineNewFormat: the structured input-line format
// (cmd=/source=/target=/entity=) parses into commands; the legacy
// keys=/cmds= format still parses for old logs.
func TestParseInputLineNewFormat(t *testing.T) {
	ev, ok := parseInputLine("input tick=5 cmd=move source=(0,0) target=(1,0)")
	if !ok || len(ev.cmds) != 1 || ev.cmds[0].Type != contract.CmdMoveTo ||
		ev.cmds[0].Target != (contract.Vec2{X: 1, Y: 0}) {
		t.Fatalf("new-format move line did not parse: %+v", ev)
	}
	ev, ok = parseInputLine("input tick=6 cmd=tower target=(2,3) entity=7")
	if !ok || len(ev.cmds) != 1 || ev.cmds[0].Type != contract.CmdBuildTower ||
		ev.cmds[0].Entity != 7 || ev.cmds[0].Target != (contract.Vec2{X: 2, Y: 3}) {
		t.Fatalf("new-format tower line did not parse: %+v", ev)
	}
	ev, ok = parseInputLine("input tick=7 restart=true")
	if !ok || !ev.restart {
		t.Fatalf("restart line did not parse: %+v", ev)
	}
	ev, ok = parseInputLine("input tick=9 cmd=demolish target=(4,2)")
	if !ok || len(ev.cmds) != 1 || ev.cmds[0].Type != contract.CmdDemolish ||
		ev.cmds[0].Target != (contract.Vec2{X: 4, Y: 2}) {
		t.Fatalf("new-format demolish line did not parse: %+v", ev)
	}
	ev, ok = parseInputLine("input tick=8 keys=\"w\" cmds=- restart=false")
	if !ok || string(ev.keys) != "w" || len(ev.cmds) != 0 {
		t.Fatalf("legacy keys line did not parse: %+v", ev)
	}
}

// TestExpandCoversToEndTick: the replay must cover every tick up to the end
// line's tick, not just ticks that carry input (user log 20261216-223742:
// input stops at tick 481, the run ends at 1605 — the old range stopped at
// the last input tick and mismatched the state hash).
func TestExpandCoversToEndTick(t *testing.T) {
	// Replay the fixture run (input at tick 100, run ends at 300) to compute
	// the true chain digest.
	w := game.NewGame(42)
	w.SetWaveGrowth(2.0)
	sh := game.NewStateHasher(game.Width, game.Height)
	var last contract.WorldSnapshot
	for tick := int64(1); tick <= 300; tick++ {
		var cmds []contract.Command
		if tick == 100 {
			cmds = []contract.Command{{Type: contract.CmdMoveTo, Target: contract.Vec2{X: 1, Y: 0}}}
		}
		snap := w.Step(cmds)
		sh.Add(snap.Tick, snap)
		last = snap
	}
	endLine := fmt.Sprintf("# end seed=42 growth=2 tick=%d cityHP=%d cityMaxHP=%d alive=%d kills=%d score=%d wave=%d units=%d hash=%s reason=ctrl-c",
		last.Tick, last.CityHP, last.CityMaxHP, last.AliveZombies, last.Kills, last.Score, last.Wave, 4, sh.Hex())
	in := "# start seed=42 growth=2 grid=200x150 city=97,73,7,5\n" +
		"input tick=100 cmd=move source=(0,0) target=(1,0)\n" + endLine + "\n"

	var out strings.Builder
	if err := Expand(strings.NewReader(in), &out); err != nil {
		t.Fatalf("Expand: %v", out.String())
	}
	// Waves 2 and 3 fire at ticks 200 and 300: past the last input tick.
	if !strings.Contains(out.String(), "wave 2") || !strings.Contains(out.String(), "wave 3") {
		t.Fatalf("expanded trace missing waves 2/3 past the input tick: %q", out.String())
	}
}
