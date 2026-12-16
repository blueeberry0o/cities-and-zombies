package client

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"citiesandzombies/contract"
)

// TestDiffLineTransactions: the transaction line records CHANGES between
// consecutive snapshots (user request 2026-12-16): spawns, deaths, moves,
// city HP movement, wave, game-over latch.
func TestDiffLineTransactions(t *testing.T) {
	prev := contract.WorldSnapshot{
		Width: 10, Height: 5, Tick: 4,
		CityHP: 500, Wave: 1,
		Entities: []contract.EntityView{
			{ID: 1, Kind: contract.KindZombie, Pos: contract.Vec2{X: 0, Y: 0}},
		},
	}
	cur := contract.WorldSnapshot{
		Width: 10, Height: 5, Tick: 5,
		CityHP: 498, Wave: 2,
		Entities: []contract.EntityView{
			{ID: 1, Kind: contract.KindZombie, Pos: contract.Vec2{X: 1, Y: 0}},
			{ID: 2, Kind: contract.KindZombie, Pos: contract.Vec2{X: 2, Y: 0}},
		},
	}
	line := DiffLine(prev, cur)
	for _, want := range []string{"tick 5:", "+2:z@(2,0)", "~1(0,0)->(1,0)", "city 500->498", "wave 2"} {
		if !strings.Contains(line, want) {
			t.Errorf("transaction line %q missing %q", line, want)
		}
	}
	// No changes besides the tick → empty line.
	if got := DiffLine(cur, cur); got != "" {
		t.Errorf("identical snapshots must produce no line, got %q", got)
	}
}

// TestTxLoggerFileRoundTrip: the logger appends a baseline header once and
// one change line per tick to the file (user request 2026-12-16).
func TestTxLoggerFileRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cnz-tx.log")
	tl, err := NewTxLogger(path)
	if err != nil {
		t.Fatalf("NewTxLogger: %v", err)
	}
	s1 := contract.WorldSnapshot{Width: 10, Height: 5, Tick: 1,
		Entities: []contract.EntityView{{ID: 1, Kind: contract.KindZombie, Pos: contract.Vec2{X: 0, Y: 0}}}}
	s2 := contract.WorldSnapshot{Width: 10, Height: 5, Tick: 2,
		Entities: []contract.EntityView{
			{ID: 1, Kind: contract.KindZombie, Pos: contract.Vec2{X: 1, Y: 0}},
			{ID: 2, Kind: contract.KindZombie, Pos: contract.Vec2{X: 2, Y: 0}},
		}}
	tl.Log(contract.WorldSnapshot{}, s1)
	tl.Log(s1, s2)
	if err := tl.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read log: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	// Baseline header + one transaction line per logged tick (tick 1 and
	// tick 2 here): the first Log also records the tick-1 changes.
	if len(lines) != 3 {
		t.Fatalf("log lines = %d, want 3 (baseline + two ticks): %q", len(lines), lines)
	}
	if !strings.HasPrefix(lines[0], "# baseline") {
		t.Errorf("first line must be the baseline header: %q", lines[0])
	}
	if !strings.HasPrefix(lines[1], "tick 1:") || !strings.HasPrefix(lines[2], "tick 2:") {
		t.Errorf("transaction lines missing: %q", lines)
	}
	// Disabled logger is a safe no-op.
	off, err := NewTxLogger("off")
	if err != nil {
		t.Fatalf("NewTxLogger(off): %v", err)
	}
	off.Log(s1, s2)
	if err := off.Close(); err != nil {
		t.Fatalf("off Close: %v", err)
	}
}
