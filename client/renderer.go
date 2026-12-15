// Package client is the presentation layer: it consumes contract.
// WorldSnapshot values and draws them. It contains zero simulation
// logic — no grid math beyond mapping snapshot cells to screen, no
// entity decisions. The Renderer interface is the swap seam: a GUI
// renderer later is a new implementation, never a redesign (DESIGN.md §2).
package client

import (
	"bytes"
	"io"

	"citiesandzombies/contract"
)

// Renderer draws one world snapshot. Implementations own their output
// strategy (ANSI full redraw now; a GUI window later). Render is called
// once per simulation tick by the caller's frame loop.
type Renderer interface {
	Render(snapshot contract.WorldSnapshot) error
}

// TerminalSize is the drawable area of the terminal in cells.
// Zero values mean "unknown" and the ANSI renderer then draws the full
// snapshot grid unclipped.
type TerminalSize struct {
	Columns, Rows int32
}

// ANSI is the terminal Renderer: it writes VT100/ANSI escape codes to an
// injected io.Writer (never os.Stdout directly, so tests can capture
// frames). Escape codes used: hide/show cursor (CSI ?25l/h), clear screen
// (CSI 2J), cursor home (CSI H), foreground color (CSI 38;5;N m). All are
// plain escape sequences — stdlib only, no terminal library.
//
// Graceful degradation: if Size is smaller than the snapshot grid, the
// grid is CLIPPED to the top-left Size region (no scaling). Scaling a
// 1-cell-per-pixel grid onto character cells would break the "1 cell =
// 1 pixel" identity; clipping keeps every drawn cell exactly one cell.
// If Size is zero ("unknown", e.g. piped output), the full grid is drawn.
type ANSI struct {
	w io.Writer
	// Size is the drawable terminal area in cells; zero means "unknown".
	Size TerminalSize
	// buf is the per-frame scratch buffer; frames are composed in it and
	// written to w in a single Write (one syscall per frame, DESIGN.md §4).
	buf bytes.Buffer
}

// NewANSI returns a renderer writing to w. Set Size after construction
// to clip rendering to a smaller terminal.
func NewANSI(w io.Writer) *ANSI {
	return &ANSI{w: w}
}

// Foreground color per cell kind. The zero Kind value is empty ground,
// drawn in a near-black color so the full grid extent is visible. Unknown
// kinds render as neutral (colEmpty) and never crash the client
// (contract.Kind doc).
const (
	colEmpty = "\x1b[38;5;16m"  // near-black: empty ground
	colCity  = "\x1b[38;5;33m"  // blue: city cells
	colWall  = "\x1b[38;5;245m" // grey: walls (present-day placeholder)
)

// cellColor returns the ANSI foreground sequence for a grid cell.
func cellColor(c contract.CellState) string {
	switch {
	case c.IsCity || c.Kind == contract.KindCity:
		return colCity
	case c.Kind == contract.KindWall:
		return colWall
	default:
		return colEmpty
	}
}

// Render writes one full frame: hide cursor, home + clear, draw every
// visible cell, reset color, show the cursor at the end. Visible cells
// are the intersection of the snapshot grid and the renderer's Size.
func (a *ANSI) Render(snapshot contract.WorldSnapshot) error {
	b := &a.buf
	b.Reset()

	// Hide cursor for the frame draw; restore at the end.
	b.WriteString("\x1b[?25l")
	// Home + clear, then draw from the top-left.
	b.WriteString("\x1b[H\x1b[2J")

	// Clip window: intersection of grid and configured terminal size;
	// zero Size means "unknown, draw the whole grid".
	w, h := snapshot.Width, snapshot.Height
	if a.Size.Columns > 0 && a.Size.Columns < w {
		w = a.Size.Columns
	}
	if a.Size.Rows > 0 && a.Size.Rows < h {
		h = a.Size.Rows
	}

	for y := int32(0); y < h; y++ {
		rowStart := y * snapshot.Width
		cur := ""
		for x := int32(0); x < w; x++ {
			c := cellColor(snapshot.Cells[rowStart+x])
			if c != cur {
				b.WriteString(c)
				cur = c
			}
			b.WriteByte(' ')
		}
		if y < h-1 {
			b.WriteByte('\n')
		}
	}

	// Reset color and show the cursor.
	b.WriteString("\x1b[0m\x1b[?25h")

	_, err := a.w.Write(b.Bytes())
	return err
}

var _ Renderer = (*ANSI)(nil)
