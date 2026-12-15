package main

import (
	"os"
	"testing"
)

func TestShouldRestart(t *testing.T) {
	cases := []struct {
		name     string
		gameOver bool
		key      bool
		want     bool
	}{
		{"no game over, no key", false, false, false},
		{"playing, key pressed (ignored)", false, true, false},
		{"game over, no key yet", true, false, false},
		{"game over, key pressed -> restart", true, true, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := shouldRestart(tc.gameOver, tc.key); got != tc.want {
				t.Errorf("shouldRestart(%v, %v) = %v, want %v", tc.gameOver, tc.key, got, tc.want)
			}
		})
	}
}

// TestWaitAnyKeyHeadless exercises the key seam headlessly: stdin is
// replaced by an empty pipe, so nothing is pending and WaitAnyKey must
// report false without blocking. The Linux raw-mode path itself needs a
// real TTY (ioctl TCGETS/TCSETS/FIONREAD) and is playtest-verified, not
// unit-testable here.
func TestWaitAnyKeyHeadless(t *testing.T) {
	orig := os.Stdin
	t.Cleanup(func() { os.Stdin = orig })

	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("pipe: %v", err)
	}
	t.Cleanup(func() { r.Close() })
	os.Stdin = r
	w.Close() // EOF on stdin: never a keypress

	if WaitAnyKey() {
		t.Error("WaitAnyKey() = true with no input pending")
	}
}
