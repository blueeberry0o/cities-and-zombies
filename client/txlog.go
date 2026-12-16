// txlog.go — Story 5 playtest tooling: an append-only TRANSACTION log of
// the game's changes (user request 2026-12-16: "a file log which like a
// transaction log, does not hold the actual info but the changes"). The log
// stores deltas, not state: one line per tick listing what CHANGED since the
// previous tick — entity spawns (+id), deaths (-id), moves (~id old->new),
// city HP movement, wave number, game-over latch — plus a one-time baseline
// header (seed, grid, city rect) so the full game picture can be replayed
// from the log alone. A screenshot showing a tick then adds information to
// the log by pointing at its tick line: the log says what happened there.
//
// The log is client-side and non-invasive: it diffs consecutive snapshots,
// so the simulation stays untouched and the log can never desync from what
// the simulation published.
package client

import (
	"bufio"
	"fmt"
	"os"
	"sort"
	"strings"

	"citiesandzombies/contract"
)

// TxLogger appends one transaction line per tick to a file. The zero value
// is not usable; construct with NewTxLogger.
type TxLogger struct {
	f            *os.File
	w            *bufio.Writer
	disabled     bool
	baselineDone bool
	lastTick     int64
	havePrev     bool
	prev         contract.WorldSnapshot
}

// NewTxLogger opens path for appending and writes nothing yet. A path of
// "off" disables logging (returns a logger whose methods are no-ops).
func NewTxLogger(path string) (*TxLogger, error) {
	if path == "" || path == "off" {
		return &TxLogger{disabled: true}, nil
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return nil, err
	}
	return &TxLogger{f: f, w: bufio.NewWriter(f)}, nil
}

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

// Log records the changes between prev and cur (one line per tick). On the
// first call it writes the baseline header; when a restart is detected
// (cur tick below prev tick) it writes a restart marker line first.
func (t *TxLogger) Log(prev, cur contract.WorldSnapshot) {
	if t.disabled {
		return
	}
	if !t.baselineDone {
		t.baselineDone = true
		fmt.Fprintf(t.w, "# baseline grid=%dx%d city=%s\n",
			cur.Width, cur.Height, cityRectString(prev, cur))
	} else if t.havePrev && cur.Tick < t.lastTick {
		fmt.Fprintf(t.w, "# restart at tick %d\n", cur.Tick)
	}
	line := DiffLine(prev, cur)
	if line != "" {
		fmt.Fprintln(t.w, line)
	}
	t.lastTick = cur.Tick
	t.prev = cur
	t.havePrev = true
	_ = t.w.Flush()
}

// cityRectString returns "x0,y0,w,h" of the city bounding box across prev
// and cur, or "-" when no city cell is visible in either.
func cityRectString(prev, cur contract.WorldSnapshot) string {
	x0, y0, x1, y1 := int32(-1), int32(-1), int32(-1), int32(-1)
	for _, s := range []contract.WorldSnapshot{prev, cur} {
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
	}
	if x0 < 0 {
		return "-"
	}
	return fmt.Sprintf("%d,%d,%d,%d", x0, y0, x1-x0+1, y1-y0+1)
}

// kindTag maps a Kind to a one-letter tag for the transaction log.
func kindTag(k contract.Kind) string {
	switch k {
	case contract.KindZombie:
		return "z"
	case contract.KindUnit:
		return "u"
	case contract.KindCity:
		return "c"
	case contract.KindWall:
		return "w"
	default:
		return "?"
	}
}

// DiffLine renders the changes between two consecutive snapshots as one
// transaction line: "tick N: +id:tag@(x,y) -id ~id(x,y)->(x,y) city a->b
// wave w over". Empty string when nothing changed (besides the tick).
func DiffLine(prev, cur contract.WorldSnapshot) string {
	var adds, dels, moves []string
	prevIDs := make(map[int64]contract.EntityView, len(prev.Entities))
	for _, e := range prev.Entities {
		prevIDs[e.ID] = e
	}
	curIDs := make(map[int64]contract.EntityView, len(cur.Entities))
	for _, e := range cur.Entities {
		curIDs[e.ID] = e
	}
	for _, e := range cur.Entities {
		p, ok := prevIDs[e.ID]
		if !ok {
			adds = append(adds, fmt.Sprintf("+%d:%s@(%d,%d)", e.ID, kindTag(e.Kind), e.Pos.X, e.Pos.Y))
			continue
		}
		if p.Pos != e.Pos || p.HP != e.HP {
			moves = append(moves, fmt.Sprintf("~%d(%d,%d)->(%d,%d)%s",
				e.ID, p.Pos.X, p.Pos.Y, e.Pos.X, e.Pos.Y, hpDelta(p.HP, e.HP)))
		}
	}
	for _, e := range prev.Entities {
		if _, ok := curIDs[e.ID]; !ok {
			dels = append(dels, fmt.Sprintf("-%d:%s@(%d,%d)", e.ID, kindTag(e.Kind), e.Pos.X, e.Pos.Y))
		}
	}
	sort.Strings(adds)
	sort.Strings(dels)
	sort.Strings(moves)

	var b strings.Builder
	fmt.Fprintf(&b, "tick %d:", cur.Tick)
	for _, s := range adds {
		b.WriteByte(' ')
		b.WriteString(s)
	}
	for _, s := range dels {
		b.WriteByte(' ')
		b.WriteString(s)
	}
	for _, s := range moves {
		b.WriteByte(' ')
		b.WriteString(s)
	}
	if cur.CityHP != prev.CityHP {
		fmt.Fprintf(&b, " city %d->%d", prev.CityHP, cur.CityHP)
	}
	if cur.Wave != prev.Wave {
		fmt.Fprintf(&b, " wave %d", cur.Wave)
	}
	if cur.GameOver && !prev.GameOver {
		b.WriteString(" over")
	}
	line := b.String()
	if line == "tick "+fmt.Sprint(cur.Tick)+":" {
		return "" // no changes recorded beyond the tick itself
	}
	return line
}

// hpDelta renders the HP change suffix for a moved entity, or "" when HP
// did not change.
func hpDelta(prev, cur int32) string {
	if prev == cur {
		return ""
	}
	return fmt.Sprintf(" hp%d->%d", prev, cur)
}
