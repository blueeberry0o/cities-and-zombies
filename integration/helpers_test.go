// Package integration holds the Story 10 full-game integration scenarios:
// end-to-end runs through the contract seam (game.NewGame + Step) and the
// txlog/txexpand + bench round-trips. Test-only: no production code lives here.
package integration

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"citiesandzombies/contract"
	"citiesandzombies/game"
)

// TestMain builds the two external tools once (cmd/txexpand and cmd/bench)
// into a shared temp dir, because they are package main and cannot be
// imported by this test package. The binaries are exec'd by the relevant
// tests. The dir is removed at exit.
var (
	txexpandBin string
	benchBin    string
)

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "cnz-s10-int-bin")
	if err != nil {
		fmt.Fprintln(os.Stderr, "TestMain: MkdirTemp:", err)
		os.Exit(1)
	}
	for _, tool := range []struct{ bin, pkg string }{
		{"txexpand", "./cmd/txexpand"},
		{"bench", "./cmd/bench"},
	} {
		out := filepath.Join(dir, tool.bin)
		cmd := exec.Command("go", "build", "-o", out, tool.pkg)
		cmd.Dir = ".." // repo root (this package runs from <repo>/integration)
		cmd.Stderr = os.Stderr
		cmd.Stdout = os.Stdout
		if err := cmd.Run(); err != nil {
			fmt.Fprintf(os.Stderr, "TestMain: go build %s: %v\n", tool.pkg, err)
			os.RemoveAll(dir)
			os.Exit(1)
		}
	}
	txexpandBin = filepath.Join(dir, "txexpand")
	benchBin = filepath.Join(dir, "bench")
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

// runNoInput steps world w for maxTicks ticks with no commands, stopping
// early once the game-over latch flips. It returns the final snapshot and
// the tick on which the latch flipped (0 when it never latched).
func runNoInput(w *game.World, maxTicks int64) (contract.WorldSnapshot, int64) {
	var snap contract.WorldSnapshot
	for tick := int64(1); tick <= maxTicks; tick++ {
		snap = w.Step(nil)
		if snap.GameOver {
			return snap, snap.Tick
		}
	}
	return snap, 0
}

// firstEmptyCell returns the first empty (KindEmpty, never stamped) cell in
// the given row band, scanning row by row then column by column — the
// deterministic choice a scripted build needs when the target must be free.
func firstEmptyCell(snap contract.WorldSnapshot, rows []int, cols []int) (int32, int32, bool) {
	for _, y := range rows {
		for _, x := range cols {
			if snap.Cells[y*snapshotWidth(snap)+x].Kind == contract.KindEmpty {
				return int32(x), int32(y), true
			}
		}
	}
	return 0, 0, false
}

// snapshotWidth reads the authoritative width off the snapshot (never
// hardcode 200).
func snapshotWidth(snap contract.WorldSnapshot) int { return int(snap.Width) }

// countZombies counts zombie entities in the snapshot.
func countZombies(snap contract.WorldSnapshot) int {
	n := 0
	for _, e := range snap.Entities {
		if e.Kind == contract.KindZombie {
			n++
		}
	}
	return n
}

// cellAt reads one cell's state from the snapshot.
func cellAt(snap contract.WorldSnapshot, x, y int32) contract.CellState {
	i := int(y)*snapshotWidth(snap) + int(x)
	if i < 0 || i >= len(snap.Cells) {
		return contract.CellState{}
	}
	return snap.Cells[i]
}

// digestFor folds one world's tick-by-tick snapshots into a StateHasher.
func digestFor(w *game.World, cmdFn func(tick int64) []contract.Command, ticks int64) string {
	sh := game.NewStateHasher(game.Width, game.Height)
	for tick := int64(1); tick <= ticks; tick++ {
		snap := w.Step(cmdFn(tick))
		sh.Add(snap.Tick, snap)
	}
	return sh.Hex()
}
