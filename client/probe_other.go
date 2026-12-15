//go:build !linux

package client

import "io"

// ProbeTerminalSize returns TerminalSize{} ("unknown") on non-Linux: the
// winsize ioctl is Linux-specific (probe_linux.go). The renderer then draws
// the full grid unclipped, which is safe for any terminal that honors the
// clear-screen sequence — the same graceful degradation as a non-TTY stdout.
func ProbeTerminalSize(w io.Writer) TerminalSize { return TerminalSize{} }
