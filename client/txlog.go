// txlog.go — Story 5 playtest tooling: the MINIMAL, reproducible
// transaction log (user request 2026-12-16: "minimal: seed + input trace
// only"). The simulation is deterministic given (seed, input sequence), so
// the log stores only what is NOT reproducible from those two: a one-time
// header (seed, wave growth, grid size, city rect) and the input trace
// (every key event, command and restart, each with its tick). Moves, spawns,
// deaths and city HP movement are reproducible by re-running the same seed
// with the same input, so they stay out of the file.
//
// The terminal end line ("# end ...") marks the run's end so a buggy or
// truncated run can never inflate the log silently: it carries the final
// tick, the HUD fields an expansion replay needs for validation, and the
// state-hash chain digest (game.StateHasher: sha256 folded once per tick
// over entities + HUD + cell layer) so a replay elsewhere can prove it
// reproduced this exact run (user request 2026-12-16).
//
// The log is client-side and non-invasive: the client writes it from what
// it fed to the simulation, so the simulation stays untouched and the log
// can never desync from what the simulation published.
package client

import (
	"bufio"
	"fmt"
	"os"

	"citiesandzombies/contract"
	"citiesandzombies/game"
)

// TxLogger appends the minimal transaction log to a file. The zero value
// is not usable; construct with NewTxLogger.
type TxLogger struct {
	f          *os.File
	w          *bufio.Writer
	disabled   bool
	headerDone bool
	endDone    bool
	maxBytes   int64
	written    int64
	lastSnap   contract.WorldSnapshot
	seed       int64
	growth     float64
	sh         *game.StateHasher
}

// NewTxLogger opens path for appending and writes nothing yet. A path of
// "off" (or "") disables logging (returns a logger whose methods are no-ops).
func NewTxLogger(path string) (*TxLogger, error) {
	if path == "" || path == "off" {
		return &TxLogger{disabled: true}, nil
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return nil, err
	}
	return &TxLogger{
		f:  f,
		w:  bufio.NewWriter(f),
		sh: game.NewStateHasher(game.Width, game.Height),
	}, nil
}

// SetMaxBytes caps the log file size (user request 2026-12-16: inflation
// guard — a bug that floods input lines can never grow the log without
// bound): once the cap is reached, further input lines are dropped and the
// terminal end marker is written with reason=size. 0 disables the cap.
func (t *TxLogger) SetMaxBytes(n int64) { t.maxBytes = n }

// Close flushes and closes the underlying file. Safe on a disabled logger.
func (t *TxLogger) Close() error {
	if t.disabled {
		return nil
	}
	if t.w != nil {
		_ = t.w.Flush()
	}
	if t.f != nil {
		return t.f.Close()
	}
	return nil
}

// Header writes the one-time reproducibility header: seed, wave growth
// factor, grid size and the city bounding rect ("x0,y0,w,h", "-" when no
// city cell exists). The growth factor is part of run recreation: wave
// sizes depend on it, so a replay needs it (user request 2026-12-16).
// Calling it more than once writes nothing further.
func (t *TxLogger) Header(seed int64, growth float64, snap contract.WorldSnapshot) {
	if t.disabled || t.headerDone {
		return
	}
	t.headerDone = true
	t.seed = seed
	t.growth = growth
	fmt.Fprintf(t.w, "# start seed=%d growth=%g grid=%dx%d city=%s\n",
		seed, growth, snap.Width, snap.Height, cityRectString(snap))
	_ = t.w.Flush()
}

// Input appends one input-trace line: the tick at which input was
// consumed, the raw key bytes as seen by the state machine, the commands
// they produced and the restart latch. keys and cmds are pre-rendered by
// the caller ("-" when empty).
func (t *TxLogger) Input(tick int64, keys, cmds string, restart bool) {
	if t.disabled {
		return
	}
	if t.maxBytes > 0 && t.written >= t.maxBytes {
		t.End("size", t.lastSnap)
		t.disabled = true
		return
	}
	// keys is already rendered by the caller (describeKeys quotes it);
	// Input writes the field verbatim.
	line := fmt.Sprintf("input tick=%d keys=%s cmds=%s restart=%t\n",
		tick, keys, cmds, restart)
	fmt.Fprint(t.w, line)
	t.written += int64(len(line))
	_ = t.w.Flush()
}

// AddState folds one tick's snapshot into the run's state-hash chain (no-op
// when disabled). The chain is what the end line's hash= field carries, so
// an expansion replay elsewhere can prove it reproduced this run exactly.
func (t *TxLogger) AddState(tick int64, snap contract.WorldSnapshot) {
	if t.disabled {
		return
	}
	t.lastSnap = snap
	t.sh.Add(tick, snap)
}

// End writes the terminal "# end" line exactly once: the run's seed/growth,
// the final tick, the HUD fields an expansion replay needs for validation,
// the state-hash chain digest and the exit reason. Safe on a disabled
// logger and on repeated calls (only the first writes).
func (t *TxLogger) End(reason string, snap contract.WorldSnapshot) {
	if t.disabled || t.endDone {
		return
	}
	t.endDone = true
	units := 0
	for _, e := range snap.Entities {
		if e.Kind == contract.KindUnit {
			units++
		}
	}
	// hash= is the LAST field: the validation digest closes the line.
	fmt.Fprintf(t.w, "# end seed=%d growth=%g tick=%d cityHP=%d cityMaxHP=%d alive=%d kills=%d score=%d wave=%d units=%d reason=%s hash=%s\n",
		t.seed, t.growth, snap.Tick, snap.CityHP, snap.CityMaxHP, snap.AliveZombies,
		snap.Kills, snap.Score, snap.Wave, units, reason, t.sh.Hex())
	_ = t.w.Flush()
}

// cityRectString returns "x0,y0,w,h" of the city bounding box of a
// snapshot, or "-" when no city cell exists.
func cityRectString(snap contract.WorldSnapshot) string {
	x0, y0, x1, y1 := int32(-1), int32(-1), int32(-1), int32(-1)
	s := snap
	for y := int32(0); y < s.Height; y++ {
		for x := int32(0); x < s.Width; x++ {
			idx := int(y)*int(s.Width) + int(x)
			if idx < 0 || idx >= len(s.Cells) {
				continue
			}
			c := s.Cells[idx]
			if c.IsCity || c.Kind == contract.KindCity {
				if x0 < 0 || x < x0 {
					x0 = x
				}
				if y0 < 0 || y < y0 {
					y0 = y
				}
				if x > x1 {
					x1 = x
				}
				if y > y1 {
					y1 = y
				}
			}
		}
	}
	if x0 < 0 {
		return "-"
	}
	return fmt.Sprintf("%d,%d,%d,%d", x0, y0, x1-x0+1, y1-y0+1)
}
