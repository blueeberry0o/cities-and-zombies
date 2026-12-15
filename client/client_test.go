package client

import (
	"bytes"
	"strings"
	"testing"

	"citiesandzombies/contract"
)

// snapshot builds a synthetic world snapshot: w*h empty cells with a
// filled rC x rH city block starting at (cX, cY). This is test fixture
// data, not simulation logic.
func snapshot(w, h int32, cX, cY, cW, cH int32) contract.WorldSnapshot {
	s := contract.WorldSnapshot{
		Tick:   1,
		Width:  w,
		Height: h,
		Cells:  make([]contract.CellState, w*h),
	}
	for y := cY; y < cY+cH; y++ {
		for x := cX; x < cX+cW; x++ {
			s.Cells[y*w+x] = contract.CellState{Kind: contract.KindCity, IsCity: true}
		}
	}
	return s
}

// countNonEscapedCells returns the number of ' ' (cell) glyphs in a frame,
// i.e. glyphs that survive as visible cells rather than escape sequences.
func countNonEscapedCells(frame string) int {
	// Strip every escape sequence (CSI ... final byte), then count spaces.
	var b strings.Builder
	inEscape := false
	for _, r := range frame {
		if inEscape {
			// CSI sequences end with a byte in @..~ (0x40-0x7E).
			if r >= 0x40 && r <= 0x7E {
				inEscape = false
			}
			continue
		}
		if r == 0x1b {
			inEscape = true
			continue
		}
		b.WriteRune(r)
	}
	return strings.Count(b.String(), " ")
}

func TestANSIRendersFullGrid(t *testing.T) {
	var out bytes.Buffer
	r := NewANSI(&out) // Size unknown -> full grid
	s := snapshot(200, 150, 96, 72, 7, 5)
	if err := r.Render(s); err != nil {
		t.Fatalf("Render: %v", err)
	}
	frame := out.String()
	if n := countNonEscapedCells(frame); n != 200*150 {
		t.Errorf("cell glyphs = %d, want %d", n, 200*150)
	}
	if !strings.HasPrefix(frame, "\x1b[?25l") {
		t.Error("frame must start by hiding the cursor")
	}
	if !strings.HasSuffix(frame, "\x1b[0m\x1b[?25h") {
		t.Error("frame must end with color reset + cursor show")
	}
	if !strings.Contains(frame, colCity) {
		t.Error("frame must contain the city color sequence")
	}
	if !strings.Contains(frame, colEmpty) {
		t.Error("frame must contain the empty-ground color sequence")
	}
}

func TestANSICityBlockIsBlue(t *testing.T) {
	var out bytes.Buffer
	r := NewANSI(&out)
	s := snapshot(200, 150, 96, 72, 7, 5)
	if err := r.Render(s); err != nil {
		t.Fatalf("Render: %v", err)
	}
	frame := out.String()
	// The renderer emits the color code once per contiguous run of same-
	// colored cells. The 7x5 city block produces one blue run per city
	// row (5 rows), and no blue anywhere else.
	if n := strings.Count(frame, colCity); n != 5 {
		t.Errorf("city color emitted %d times, want 5 (one run per city row)", n)
	}
}

func TestANSIClipsToTerminalSize(t *testing.T) {
	var out bytes.Buffer
	r := NewANSI(&out)
	r.Size = TerminalSize{Columns: 100, Rows: 50}
	s := snapshot(200, 150, 96, 72, 7, 5)
	if err := r.Render(s); err != nil {
		t.Fatalf("Render: %v", err)
	}
	frame := out.String()
	// Clipped window excludes the city block at (96..102, 72..76),
	// so no blue may appear.
	if strings.Contains(frame, colCity) {
		t.Error("clipped frame must not contain off-window city cells")
	}
	if n := countNonEscapedCells(frame); n != 100*50 {
		t.Errorf("cell glyphs = %d, want %d", n, 100*50)
	}
}

func TestANSISurvivesUnknownKinds(t *testing.T) {
	var out bytes.Buffer
	r := NewANSI(&out)
	s := snapshot(10, 5, 0, 0, 1, 1)
	// Inject an out-of-vocabulary Kind; contract says unknown kinds must
	// render neutrally and never crash.
	s.Cells[0] = contract.CellState{Kind: contract.Kind(200), IsCity: false}
	if err := r.Render(s); err != nil {
		t.Fatalf("Render: %v", err)
	}
	if n := countNonEscapedCells(out.String()); n != 50 {
		t.Errorf("cell glyphs = %d, want 50", n)
	}
}

func TestProbeTerminalSizeOnNonTerminal(t *testing.T) {
	// A bytes.Buffer is not an *os.File: probe must degrade to "unknown"
	// rather than fail or block.
	if got := ProbeTerminalSize(&bytes.Buffer{}); got != (TerminalSize{}) {
		t.Errorf("ProbeTerminalSize(buffer) = %+v, want zero value", got)
	}
}
