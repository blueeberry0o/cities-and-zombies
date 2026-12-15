//go:build !linux

package main

import "os"

// initTerminal is a no-op off Linux: there is no stdlib raw-mode ioctl, so
// the line-buffered fallback applies everywhere — one Enter on stdin
// restarts the game.
func initTerminal() {}

// RestoreTerminal is a no-op off Linux (no termios state to restore).
func RestoreTerminal() {}
