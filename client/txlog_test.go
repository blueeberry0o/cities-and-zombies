package client

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"citiesandzombies/contract"
)

// TestTxLoggerMinimalFile: the minimal log holds the one-time reproducibility
// header and one input-trace line per input event (user request 2026-12-16:
// "minimal: seed + input trace only"). Per-tick diffs are gone: the sim is
// deterministic given (seed, input), so moves/spawns/deaths stay out of the
// file and are reproducible by re-running.
func TestTxLoggerMinimalFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cnz-tx.log")
	tl, err := NewTxLogger(path)
	if err != nil {
		t.Fatalf("NewTxLogger: %v", err)
	}
	snap := contract.WorldSnapshot{
		Width:  10,
		Height: 5,
		Tick:   1,
		Cells: []contract.CellState{
			{Kind: contract.KindCity, IsCity: true},
		},
	}
	tl.Header(42, 2.0, snap)
	tl.Header(42, 2.0, snap) // idempotent: a second call writes nothing
	tl.Input(1, []contract.Command{{Type: contract.CmdMoveTo, Target: contract.Vec2{X: 1, Y: 0}}}, false, snap)
	tl.Input(2, nil, true, snap)
	if err := tl.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read log: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	if len(lines) != 3 {
		t.Fatalf("log lines = %d, want 3 (header + two input events): %q", len(lines), lines)
	}
	if lines[0] != "# start seed=42 growth=2 grid=10x5 city=0,0,1,1" {
		t.Errorf("header line = %q, want the seed/grid/city header", lines[0])
	}
	if lines[1] != "input tick=1 cmd=move source=(-1,-1) target=(1,0)" {
		t.Errorf("input line 1 = %q", lines[1])
	}
	if lines[2] != "input tick=2 restart=true" {
		t.Errorf("input line 2 = %q", lines[2])
	}
	// Disabled logger is a safe no-op.
	off, err := NewTxLogger("off")
	if err != nil {
		t.Fatalf("NewTxLogger(off): %v", err)
	}
	off.Header(42, 2.0, snap)
	off.Input(1, nil, false, contract.WorldSnapshot{})
	if err := off.Close(); err != nil {
		t.Fatalf("off Close: %v", err)
	}
}

// TestTxLoggerNoCityHeader: the header renders "-" for the city rect when
// the snapshot has no city cell, so the header never lies about the world.
func TestTxLoggerNoCityHeader(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cnz-tx.log")
	tl, err := NewTxLogger(path)
	if err != nil {
		t.Fatalf("NewTxLogger: %v", err)
	}
	tl.Header(7, 2.0, contract.WorldSnapshot{Width: 4, Height: 4, Tick: 0})
	if err := tl.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read log: %v", err)
	}
	if got := strings.TrimSpace(string(data)); got != "# start seed=7 growth=2 grid=4x4 city=-" {
		t.Errorf("header = %q, want city rect '-'", got)
	}
}

// TestTxLoggerEndLine: the terminal "# end" line is written exactly once,
// carries the run's final stats + state-hash chain, and is idempotent.
func TestTxLoggerEndLine(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cnz-tx.log")
	tl, err := NewTxLogger(path)
	if err != nil {
		t.Fatalf("NewTxLogger: %v", err)
	}
	snap := contract.WorldSnapshot{
		Width: 10, Height: 5, Tick: 7,
		CityHP: 400, CityMaxHP: 500, AliveZombies: 3,
		Kills: 1, Score: 2, Wave: 1,
		Entities: []contract.EntityView{
			{ID: 1, Kind: contract.KindUnit, Pos: contract.Vec2{X: 0, Y: 0}},
			{ID: 2, Kind: contract.KindUnit, Pos: contract.Vec2{X: 1, Y: 0}},
		},
	}
	tl.Header(42, 2.0, snap)
	tl.AddState(7, snap)
	tl.End("ctrl-c", snap)
	tl.End("ctrl-c", snap) // idempotent: second call writes nothing
	if err := tl.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	if len(lines) != 2 {
		t.Fatalf("lines = %d, want 2 (header + one end line): %q", len(lines), lines)
	}
	if !strings.HasPrefix(lines[1], "# end seed=42 growth=2 tick=7 ") {
		t.Errorf("end line prefix wrong: %q", lines[1])
	}
	for _, want := range []string{"cityHP=400", "cityMaxHP=500", "alive=3", "kills=1", "score=2", "wave=1", "units=2", "reason=ctrl-c"} {
		if !strings.Contains(lines[1], want) {
			t.Errorf("end line missing %q: %q", want, lines[1])
		}
	}
	// hash= is a 64-hex sha256 digest.
	fields := strings.Fields(lines[1])
	var hashField string
	for _, f := range fields {
		if strings.HasPrefix(f, "hash=") {
			hashField = strings.TrimPrefix(f, "hash=")
		}
	}
	if len(hashField) != 64 {
		t.Errorf("hash field length = %d, want 64: %q", len(hashField), hashField)
	}
}

// TestTxLoggerInflationGuard: SetMaxBytes caps growth: once the cap is hit,
// further input lines are dropped and the end marker records reason=size.
func TestTxLoggerInflationGuard(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cnz-tx.log")
	tl, err := NewTxLogger(path)
	if err != nil {
		t.Fatalf("NewTxLogger: %v", err)
	}
	tl.Header(42, 2.0, contract.WorldSnapshot{Width: 10, Height: 5})
	tl.SetMaxBytes(40)
	for i := int64(1); i <= 10; i++ {
		tl.Input(i, []contract.Command{{Type: contract.CmdMoveTo, Target: contract.Vec2{X: int32(i), Y: 0}}}, false, contract.WorldSnapshot{Width: 10, Height: 5})
	}
	if err := tl.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if !strings.Contains(string(data), "reason=size") {
		t.Errorf("end marker with reason=size missing: %q", data)
	}
}

// TestTxLoggerDemolishCommand: the demolish mode's command renders as a
// structured input line (cmd=demolish target=(x,y)); no source/entity
// (removal carries neither), so the line is stable and replayable.
func TestTxLoggerDemolishCommand(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cnz-tx.log")
	tl, err := NewTxLogger(path)
	if err != nil {
		t.Fatalf("NewTxLogger: %v", err)
	}
	snap := contract.WorldSnapshot{Width: 10, Height: 5, Tick: 3}
	tl.Header(42, 2.0, snap)
	tl.Input(3, []contract.Command{{Type: contract.CmdDemolish, Target: contract.Vec2{X: 4, Y: 2}}}, false, snap)
	if err := tl.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read log: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	if len(lines) != 2 {
		t.Fatalf("log lines = %d, want 2 (header + one input event): %q", len(lines), lines)
	}
	if lines[1] != "input tick=3 cmd=demolish target=(4,2)" {
		t.Errorf("demolish input line = %q", lines[1])
	}
}

// TestTxLoggerInputNoCursorLines: cursor movement produces no input line —
// only play-affecting events are logged (user request 2026-12-16).
func TestTxLoggerInputNoCursorLines(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cnz-tx.log")
	tl, err := NewTxLogger(path)
	if err != nil {
		t.Fatalf("NewTxLogger: %v", err)
	}
	tl.Header(42, 2.0, contract.WorldSnapshot{Width: 10, Height: 5})
	tl.Input(1, nil, false, contract.WorldSnapshot{Width: 10, Height: 5}) // cursor move: nothing
	if err := tl.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if lines := strings.Split(strings.TrimSpace(string(data)), "\n"); len(lines) != 1 {
		t.Fatalf("lines = %d, want 1 (header only): %q", len(lines), lines)
	}
}
