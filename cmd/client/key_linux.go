//go:build linux

package main

import (
	"os"
	"syscall"
	"unsafe"
)

// rawMode holds the terminal state of stdin while the game runs, so a bare
// keypress (not just Enter) is visible immediately: Story 5 hotkeys ('m',
// WASD/arrows, Enter, Esc) arrive as raw bytes for client.InputState, and
// any key still restarts the game on the game-over screen (Story 4).
// Enabled once at startup when stdin is a TTY; restored by RestoreTerminal
// on the Ctrl-C exit path.
var rawMode func() // restore-to-original; nil while raw mode is off

// initTerminal installs raw mode on stdin (Linux TTY only). Any keypress
// then lands immediately in the drain goroutine — no echo, no line
// buffering, no Enter needed. If stdin is not a TTY or the ioctls fail, the
// line-buffered fallback applies silently (one Enter restarts).
func initTerminal() {
	if os.Stdin == nil || !isTerminal(os.Stdin) {
		return
	}
	restore, err := enableRawMode(os.Stdin.Fd())
	if err != nil {
		return
	}
	rawMode = restore
}

// RestoreTerminal puts stdin's termios back the way it was. Safe to call
// when raw mode was never enabled.
func RestoreTerminal() {
	if rawMode != nil {
		rawMode()
		rawMode = nil
	}
}

// enableRawMode puts fd into raw mode (no echo, no canonical buffering) via
// the TCGETS/TCSETS ioctls and returns a function restoring the previous
// settings. Stdlib only — no terminal library (DESIGN.md).
func enableRawMode(fd uintptr) (func(), error) {
	var orig syscall.Termios
	_, _, errno := syscall.Syscall(
		syscall.SYS_IOCTL, fd, syscall.TCGETS,
		uintptr(unsafe.Pointer(&orig)),
	)
	if errno != 0 {
		return nil, errno
	}
	raw := orig
	raw.Lflag &^= syscall.ICANON | syscall.ECHO
	raw.Iflag &^= syscall.IGNBRK | syscall.BRKINT | syscall.PARMRK |
		syscall.ISTRIP | syscall.INLCR | syscall.IGNCR | syscall.ICRNL | syscall.IXON
	_, _, errno = syscall.Syscall(
		syscall.SYS_IOCTL, fd, syscall.TCSETS,
		uintptr(unsafe.Pointer(&raw)),
	)
	if errno != 0 {
		return nil, errno
	}
	return func() {
		// Restore on every exit path; ignore failure (terminal may be gone).
		_, _, _ = syscall.Syscall(
			syscall.SYS_IOCTL, fd, syscall.TCSETS,
			uintptr(unsafe.Pointer(&orig)),
		)
	}, nil
}

// isTerminal reports whether f is a character device (a TTY).
func isTerminal(f *os.File) bool {
	if f == nil {
		return false
	}
	fi, err := f.Stat()
	if err != nil {
		return false
	}
	return fi.Mode()&os.ModeCharDevice != 0
}
