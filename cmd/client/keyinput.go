package main

import "os"

// keysCh carries raw stdin chunks (Story 5: the frame loop feeds them to
// client.InputState, the pure key→command state machine). The stdin reader
// (startKeyReader) drains it continuously and NON-BLOCKINGLY, so the frame
// loop never waits on input: keys are polled once per frame and typed-ahead
// chunks are coalesced away when the channel is full (input at 10 fps only
// ever needs the newest bytes; a lost byte changes nothing a player can
// feel — the hotkeys are 'm', WASD/arrows, Enter, Esc).
var keysCh = make(chan []byte, 16)

// startKeyReader reads stdin in the background; every chunk is delivered to
// the frame loop through keysCh. Plain os.File reads (not a line scanner):
// in raw mode a bare keypress must surface immediately, without waiting for
// Enter. EOF (closed stdin) simply ends the reader: the game keeps running
// until Ctrl-C.
func startKeyReader() {
	if os.Stdin == nil {
		return
	}
	go func() {
		buf := make([]byte, 64)
		for {
			n, err := os.Stdin.Read(buf)
			if n > 0 {
				chunk := make([]byte, n)
				copy(chunk, buf[:n])
				select {
				case keysCh <- chunk:
				default: // channel full: drop the chunk (coalesce)
				}
			}
			if err != nil {
				return // EOF or closed: stop draining
			}
		}
	}()
}

// pollKeys drains every pending key chunk (non-blocking) and returns their
// concatenation. The frame loop calls it once per tick; it never waits.
func pollKeys() []byte {
	var all []byte
	for {
		select {
		case chunk := <-keysCh:
			all = append(all, chunk...)
		default:
			return all
		}
	}
}
