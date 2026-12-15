package main

import (
	"bytes"
	"os"
	"testing"
)

// TestPollKeysHeadless exercises the Story 5 input seam headlessly: stdin
// is replaced by an empty pipe (EOF: the drain reader stops, nothing is
// ever queued), so pollKeys must return no bytes without blocking. The
// Linux raw-mode path itself needs a real TTY (ioctl TCGETS/TCSETS) and
// is playtest-verified, not unit-testable here.
func TestPollKeysHeadless(t *testing.T) {
	orig := os.Stdin
	t.Cleanup(func() { os.Stdin = orig })

	// Drain any chunks left in keysCh by earlier tests in this package.
	pollKeys()

	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("pipe: %v", err)
	}
	t.Cleanup(func() { r.Close() })
	os.Stdin = r
	w.Close() // EOF on stdin: never a key

	if got := pollKeys(); len(got) != 0 {
		t.Errorf("pollKeys() = %q with no input pending, want empty", got)
	}
}

// TestPollKeysDeliversQueuedChunks proves the non-blocking poll returns
// queued chunks verbatim (the frame loop's feed path).
func TestPollKeysDeliversQueuedChunks(t *testing.T) {
	keysCh <- []byte("mw")
	keysCh <- []byte("\r")
	got := pollKeys()
	if want := "mw\r"; !bytes.Equal(got, []byte(want)) {
		t.Errorf("pollKeys() = %q, want %q", got, want)
	}
	// The channel must be empty again.
	if got := pollKeys(); len(got) != 0 {
		t.Errorf("pollKeys() = %q after drain, want empty", got)
	}
}
