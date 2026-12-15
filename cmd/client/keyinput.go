package main

import (
	"os"
)

// restartCh receives a token whenever keyboard input arrives on stdin. The
// stdin reader (startKeyReader) drains it continuously, so WaitAnyKey never
// blocks the frame loop and typed-ahead keys during normal play cannot queue
// up restarts — input only matters on the game-over screen (Story 4).
// Story 5 replaces this whole seam with the real input system.
var restartCh = make(chan struct{}, 1)

// startKeyReader reads stdin in the background; every chunk of input
// signals at most one pending restart. Plain os.File reads (not a
// line scanner): in raw mode a bare keypress must surface immediately,
// without waiting for Enter. EOF (closed stdin) simply ends the reader:
// the game keeps running until Ctrl-C.
func startKeyReader() {
	if os.Stdin == nil {
		return
	}
	go func() {
		buf := make([]byte, 64)
		for {
			n, err := os.Stdin.Read(buf)
			if n > 0 {
				select {
				case restartCh <- struct{}{}:
				default: // already pending: coalesce
				}
			}
			if err != nil {
				return // EOF or closed: stop draining
			}
		}
	}()
}
