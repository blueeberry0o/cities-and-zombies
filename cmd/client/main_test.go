package main

import (
	"path/filepath"
	"regexp"
	"testing"

	"citiesandzombies/contract"
)

// TestTxLogNamePrefix: the transaction log base name gains a
// YYYYMMDD-hhmmss- prefix per run (user request 2026-12-16); "off"/""
// pass through; directories are preserved around the stamped base.
func TestTxLogNamePrefix(t *testing.T) {
	stamp := regexp.MustCompile(`^\d{8}-\d{6}-`)
	if got := txLogName("cnz-tx.log"); !stamp.MatchString(got) || filepath.Base(got) != got {
		t.Fatalf("txLogName(cnz-tx.log) = %q, want stamped base only", got)
	}
	if got := txLogName("off"); got != "off" {
		t.Fatalf("txLogName(off) = %q, want off", got)
	}
	if got := txLogName(""); got != "" {
		t.Fatalf("txLogName(\"\") = %q, want empty", got)
	}
	custom := regexp.MustCompile(`^\d{8}-\d{6}-my-cnz-tx\.log$`)
	got := txLogName("logs/my-cnz-tx.log")
	if !custom.MatchString(filepath.Base(got)) || filepath.Dir(got) != "logs" {
		t.Fatalf("txLogName(logs/my-cnz-tx.log) = %q, want logs/<stamp>-my-cnz-tx.log", got)
	}
}

// TestExitReason: the log's end marker names a defeat as "lost" (the run
// ended because the city fell), not as a quit (user report 2026-12-16).
func TestExitReason(t *testing.T) {
	if got := exitReason(contract.WorldSnapshot{GameOver: true}, "ctrl-c"); got != "lost" {
		t.Fatalf("exitReason(game over, ctrl-c) = %q, want lost", got)
	}
	if got := exitReason(contract.WorldSnapshot{}, "ctrl-c"); got != "ctrl-c" {
		t.Fatalf("exitReason(alive, ctrl-c) = %q, want ctrl-c", got)
	}
	if got := exitReason(contract.WorldSnapshot{}, "pipe-closed"); got != "pipe-closed" {
		t.Fatalf("exitReason(alive, pipe-closed) = %q, want pipe-closed", got)
	}
}
