//go:build linux

package client

import (
	"io"
	"os"
	"syscall"
	"unsafe"
)

// winsize mirrors the C struct winsize for the TIOCGWINSZ ioctl.
// syscall.Winsize is not exported on all Go platforms, so define it here.
type winsize struct {
	Row, Col, Xpixel, Ypixel uint16
}

// ProbeTerminalSize returns the size of the terminal attached to w, or
// TerminalSize{} ("unknown") if it cannot be determined (not a terminal,
// no permission, non-Linux). It uses the TIOCGWINSZ ioctl through the
// stdlib syscall package only — no external dependencies. When the result
// is "unknown", the ANSI renderer draws the full grid unclipped, which
// is safe for any terminal that honors the clear-screen sequence.
func ProbeTerminalSize(w io.Writer) TerminalSize {
	f, ok := w.(*os.File)
	if !ok {
		return TerminalSize{}
	}
	var ws winsize
	_, _, errno := syscall.Syscall(
		syscall.SYS_IOCTL,
		f.Fd(),
		syscall.TIOCGWINSZ,
		uintptr(unsafe.Pointer(&ws)),
	)
	if errno != 0 || ws.Col == 0 || ws.Row == 0 {
		return TerminalSize{}
	}
	return TerminalSize{Columns: int32(ws.Col), Rows: int32(ws.Row)}
}
