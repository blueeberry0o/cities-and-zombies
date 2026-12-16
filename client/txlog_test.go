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
	tl.Input(1, `"w"`, "move-to(1,0)", false)
	tl.Input(2, "-", "-", true)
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
	if lines[0] != "# seed=42 growth=2 grid=10x5 city=0,0,1,1" {
		t.Errorf("header line = %q, want the seed/grid/city header", lines[0])
	}
	if lines[1] != `input tick=1 keys="w" cmds=move-to(1,0) restart=false` {
		t.Errorf("input line 1 = %q", lines[1])
	}
	if lines[2] != "input tick=2 keys=- cmds=- restart=true" {
		t.Errorf("input line 2 = %q", lines[2])
	}
	// Disabled logger is a safe no-op.
	off, err := NewTxLogger("off")
	if err != nil {
		t.Fatalf("NewTxLogger(off): %v", err)
	}
	off.Header(42, 2.0, snap)
	off.Input(1, "-", "-", false)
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
	if got := strings.TrimSpace(string(data)); got != "# seed=7 growth=2 grid=4x4 city=-" {
		t.Errorf("header = %q, want city rect '-'", got)
	}
}
