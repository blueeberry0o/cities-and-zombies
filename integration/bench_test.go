// bench_test.go — Story 10 scenario 4: bench smoke.
//
// The real cmd/bench binary (package main — built once in TestMain) is
// exec'd with a small games/ticks config. Assert DETERMINISM PASS and an
// exit code of 0 — the same contract the CI regression hook keys on. The
// determinism check requires -statehash (OFF by default since the bench
// measured raw sim speed), so it is passed explicitly here.
package integration

import (
	"os/exec"
	"strings"
	"testing"
)

func TestBenchSmoke(t *testing.T) {
	if benchBin == "" {
		t.Fatal("bench binary missing — TestMain failed to build it")
	}

	cmd := exec.Command(benchBin, "-games", "2", "-seed", "42", "-max-ticks", "200", "-statehash")
	var out, errBuf strings.Builder
	cmd.Stdout = &out
	cmd.Stderr = &errBuf
	err := cmd.Run()

	if exit, ok := err.(*exec.ExitError); ok {
		t.Errorf("bench exited %d (stderr: %s) — want exit 0", exit.ExitCode(), errBuf.String())
		t.Logf("stdout:\n%s", out.String())
		return
	} else if err != nil {
		t.Fatalf("bench exec: %v", err)
	}

	stdout := out.String()
	if !strings.Contains(stdout, "DETERMINISM: PASS") {
		t.Errorf("bench output missing DETERMINISM: PASS:\n%s", stdout)
	}
	if !strings.Contains(stdout, "bench-summary") {
		t.Errorf("bench output missing the stable machine-readable summary line:\n%s", stdout)
	}
	if !strings.Contains(stdout, "determinism=pass") {
		t.Errorf("bench summary line missing determinism=pass:\n%s", stdout)
	}
}
