// txlog_test.go — Story 10 scenario 3: txlog → txexpand replay round-trip.
//
// A minimal transaction log is produced from a scripted run (same discipline
// as cmd/client: Header once, AddState per tick, one input line per input
// event, a restart marker, End once), then the real cmd/txexpand binary is
// exec'd against it: the replay must re-derive the exact final state
// (hash-chain validation) and exit 0. A tampered hash must be refused.
package integration

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"citiesandzombies/client"
	"citiesandzombies/contract"
	"citiesandzombies/game"
)

func TestTxlogReplayRoundTrip(t *testing.T) {
	tmp := t.TempDir()
	logPath := filepath.Join(tmp, "cnz-tx.log")

	const (
		seed       = 42
		maxTicks   = 400 // run 1: bounded horizon, well before the game-over latch
		restartLen = 30  // the fresh world runs this many ticks before End
	)

	w := game.NewGame(seed)
	tx, err := client.NewTxLogger(logPath)
	if err != nil {
		t.Fatalf("NewTxLogger: %v", err)
	}

	// Scripted run, mirroring cmd/client: the first step happens inside the
	// loop so AddState covers every tick including tick 1. A single build
	// at the first tick the pool covers WallCost (a wall on a south-of-city
	// cell), then a restart marker — the exact restart flow cmd/client logs.
	var snap contract.WorldSnapshot
	for tick := int64(1); tick <= maxTicks; tick++ {
		var cmds []contract.Command
		i := 78*snapshotWidth(snap) + 100
		if snap.Resources >= contract.WallCost && snap.Cells[i].Kind == contract.KindEmpty {
			cmds = []contract.Command{{Type: contract.CmdBuild, Target: contract.Vec2{X: 100, Y: 78}}}
		}
		snap = w.Step(cmds)
		tx.Header(seed, game.WaveGrowth, snap)
		tx.AddState(snap.Tick, snap)
		if len(cmds) > 0 {
			tx.Input(snap.Tick, cmds, false, snap)
		}
	}

	// Restart: the marker, then a fresh world's few ticks before End.
	tx.Input(snap.Tick, nil, true, snap)
	fresh := game.NewGame(seed)
	for tick := int64(1); tick <= restartLen; tick++ {
		snap = fresh.Step(nil)
		tx.AddState(snap.Tick, snap)
	}

	tx.End("ctrl-c", snap)
	if err := tx.Close(); err != nil {
		t.Fatalf("TxLogger.Close: %v", err)
	}

	// The minimal log file must exist and carry the expected markers.
	raw, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("read log: %v", err)
	}
	log := string(raw)
	if !strings.Contains(log, "# start seed=42") {
		t.Errorf("log missing header: %q", log)
	}
	if !strings.Contains(log, "# end seed=42") {
		t.Errorf("log missing end marker: %q", log)
	}
	if !strings.Contains(log, "restart=true") {
		t.Errorf("log missing restart marker: %q", log)
	}
	if !strings.Contains(log, "cmd=build") {
		t.Errorf("log missing the build command: %q", log)
	}

	// Replay via the real binary. Exit 0 iff the hash chain + end-line HUD
	// cross-check pass; any mismatch → non-zero exit + a hash message.
	cmd := exec.Command(txexpandBin, "-in", logPath)
	var outBuf, errBuf strings.Builder
	cmd.Stdout = &outBuf
	cmd.Stderr = &errBuf
	err = cmd.Run()
	if err != nil {
		t.Errorf("txexpand exited non-zero: %v\nstderr: %s", err, errBuf.String())
	}
	if !strings.Contains(outBuf.String(), "wave 1") {
		t.Errorf("expanded trace missing the wave-1 line:\n%s", firstLines(outBuf.String(), 10))
	}

	// Negative control: tamper the digest in the end line and confirm the
	// replay refuses the log.
	tampered := regexp.MustCompile(`hash=[0-9a-f]{64}`).ReplaceAllString(log, "hash="+strings.Repeat("0", 64))
	if tampered == log {
		t.Fatal("failed to tamper the hash (no 64-char digest found in the end line?)")
	}
	tamperedPath := filepath.Join(tmp, "tampered.log")
	if err := os.WriteFile(tamperedPath, []byte(tampered), 0o644); err != nil {
		t.Fatalf("write tampered log: %v", err)
	}
	bad := exec.Command(txexpandBin, "-in", tamperedPath)
	var badErr strings.Builder
	bad.Stderr = &badErr
	err = bad.Run()
	if err == nil {
		t.Error("txexpand accepted a tampered log (hash mismatch must be refused)")
	}
	if !strings.Contains(badErr.String(), "hash mismatch") {
		t.Errorf("tampered-log failure did not report the hash mismatch: %s", badErr.String())
	}
}

func firstLines(s string, n int) string {
	lines := strings.Split(s, "\n")
	if len(lines) > n {
		lines = lines[:n]
	}
	return strings.Join(lines, "\n")
}
