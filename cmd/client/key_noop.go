//go:build !linux

package main

// initTerminal is a no-op off Linux: there is no stdlib raw-mode ioctl, so
// the line-buffered fallback applies everywhere — Enter on stdin surfaces
// as a line (the move-to hotkeys stay unavailable; 'm'/Enter still work
// once per line, Esc does not).
func initTerminal() {}

// RestoreTerminal is a no-op off Linux (no termios state to restore).
func RestoreTerminal() {}
