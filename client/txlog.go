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
	"strconv"
	"strings"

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

// Input appends one input-trace line per play-affecting event (user
// request 2026-12-16: cursor moves are NOT logged — they change no game
// state; build and tower events carry target=(x,y); move commands carry
// source=(x,y) and target=(x,y); the restart marker line carries
// restart=true). Lines are keyed by field name so parsers stay stable.
func (t *TxLogger) Input(tick int64, cmds []contract.Command, restart bool, snap contract.WorldSnapshot) {
	if t.disabled {
		return
	}
	if t.maxBytes > 0 && t.written >= t.maxBytes {
		t.End("size", t.lastSnap)
		t.disabled = true
		return
	}
	for _, c := range cmds {
		t.writeInput(t.renderInput(tick, c, false, snap))
	}
	if restart {
		t.writeInput(t.renderInput(tick, contract.Command{}, true, snap))
	}
}

// writeInput appends one rendered input line (newline-terminated),
// accounting for the size cap.
func (t *TxLogger) writeInput(line string) {
	fmt.Fprintln(t.w, line)
	t.written += int64(len(line) + 1)
	_ = t.w.Flush()
}

// renderInput renders one input-trace line: "input tick=N cmd=NAME
// [source=(x,y) ]target=(x,y) [entity=E]" for a command, or
// "input tick=N restart=true" for the restart marker.
func (t *TxLogger) renderInput(tick int64, c contract.Command, restart bool, snap contract.WorldSnapshot) string {
	var b strings.Builder
	b.WriteString("input tick=")
	b.WriteString(strconv.FormatInt(tick, 10))
	if restart {
		b.WriteString(" restart=true")
		return b.String()
	}
	b.WriteString(" cmd=")
	b.WriteString(cmdName(c.Type))
	if c.Type == contract.CmdMoveTo {
		src := moveSource(c, snap)
		b.WriteString(" source=(")
		b.WriteString(strconv.FormatInt(int64(src.X), 10))
		b.WriteString(",")
		b.WriteString(strconv.FormatInt(int64(src.Y), 10))
		b.WriteString(")")
	}
	b.WriteString(" target=(")
	b.WriteString(strconv.FormatInt(int64(c.Target.X), 10))
	b.WriteString(",")
	b.WriteString(strconv.FormatInt(int64(c.Target.Y), 10))
	b.WriteString(")")
	if c.Entity != 0 {
		b.WriteString(" entity=")
		b.WriteString(strconv.FormatInt(c.Entity, 10))
	}
	return b.String()
}

// cmdName maps a command type to its log vocabulary.
func cmdName(t contract.CommandType) string {
	switch t {
	case contract.CmdMoveTo:
		return "move"
	case contract.CmdAttackMove:
		return "attack-move"
	case contract.CmdAttack:
		return "attack"
	case contract.CmdBuild:
		return "build"
	case contract.CmdSelect:
		return "select"
	case contract.CmdBuildTower:
		return "tower"
	case contract.CmdDemolish:
		return "demolish"
	default:
		return fmt.Sprintf("cmd%d", uint8(t))
	}
}

// moveSource returns the origin cell of a move command: the commanded
// unit's cell for a per-unit command, the centroid (floored) of the live
// units for a group command, (-1,-1) when no units are alive.
func moveSource(c contract.Command, snap contract.WorldSnapshot) contract.Vec2 {
	if c.Entity != 0 {
		for _, e := range snap.Entities {
			if e.ID == c.Entity && e.Kind == contract.KindUnit {
				return e.Pos
			}
		}
		return contract.Vec2{X: -1, Y: -1}
	}
	var sx, sy int64
	n := int64(0)
	for _, e := range snap.Entities {
		if e.Kind == contract.KindUnit {
			sx += int64(e.Pos.X)
			sy += int64(e.Pos.Y)
			n++
		}
	}
	if n == 0 {
		return contract.Vec2{X: -1, Y: -1}
	}
	return contract.Vec2{X: int32(sx / n), Y: int32(sy / n)}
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
