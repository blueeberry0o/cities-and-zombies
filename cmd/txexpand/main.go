// txexpand is a headless log-expansion tool (user request 2026-12-16:
// "log-expansion functionality which does not require the UI layer so it can
// be generated with as few overhead as possible"). It reads a MINIMAL
// transaction log (the header + input-trace lines the client writes with
// -debug) and EXPANDS it back into the full per-tick transaction trace:
// every tick line with spawns (+id:tag@), deaths (-id:tag@), moves
// (~id(old)->(new) hp), city HP movement, wave number and the game-over
// latch.
//
// The expansion is pure replay: the simulation is deterministic given
// (seed, wave growth, input sequence), so feeding the logged input bytes back
// through the pure key→command state machine reproduces every tick exactly.
// No terminal, no renderer, no 10 fps gate: the sim runs at full speed, which
// is why this needs no UI layer and stays cheap.
package main

import (
	"bufio"
	"flag"
	"fmt"
	"io"
	"os"
	"sort"
	"strconv"
	"strings"

	"citiesandzombies/client"
	"citiesandzombies/contract"
	"citiesandzombies/game"
)

func main() {
	inPath := flag.String("in", "cnz-tx.log", "minimal transaction log to expand (header + input lines)")
	outPath := flag.String("out", "", "expanded full trace destination ('' or '-' = stdout)")
	flag.Parse()
	if err := runExpand(*inPath, *outPath); err != nil {
		fmt.Fprintln(os.Stderr, "txexpand:", err)
		os.Exit(1)
	}
}

// runExpand expands the minimal log at inPath into the full trace on outPath.
func runExpand(inPath, outPath string) error {
	f, err := os.Open(inPath)
	if err != nil {
		return err
	}
	defer f.Close()
	var out io.Writer = os.Stdout
	if outPath != "" && outPath != "-" {
		of, err := os.Create(outPath)
		if err != nil {
			return err
		}
		defer of.Close()
		out = of
	}
	return Expand(f, out)
}

// cmdTypeByName maps the log's cmd= vocabulary back to command types.
var cmdTypeByName = map[string]contract.CommandType{
	"move":        contract.CmdMoveTo,
	"attack-move": contract.CmdAttackMove,
	"attack":      contract.CmdAttack,
	"build":       contract.CmdBuild,
	"select":      contract.CmdSelect,
	"tower":       contract.CmdBuildTower,
	"demolish":    contract.CmdDemolish,
}

// inputEvent is one parsed input-trace line of a minimal log.
type inputEvent struct {
	tick    int64
	keys    []byte
	cmds    []contract.Command
	restart bool
}

// Expand reads the minimal log from r and writes the expanded full trace to w.
// It returns an error only on I/O failure or a malformed header; unknown lines
// are ignored so the tool stays forward-compatible.
func Expand(r io.Reader, w io.Writer) error {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	var seed int64
	var growth float64
	haveHeader := false
	var events []inputEvent
	var endLine *endMark
	trailing := 0
	for sc.Scan() {
		line := sc.Text()
		if endLine != nil {
			// Trailing garbage after the end marker: a bug in whatever
			// wrote the log must not inflate or mislead the expansion.
			trailing++
			continue
		}
		if strings.HasPrefix(line, "# start ") || strings.HasPrefix(line, "# seed=") {
			seed, growth, haveHeader = parseHeader(line)
			continue
		}
		if strings.HasPrefix(line, "# end ") {
			em := parseEndLine(line)
			endLine = &em
			continue
		}
		if !strings.HasPrefix(line, "input tick=") {
			continue
		}
		ev, ok := parseInputLine(line)
		if !ok {
			continue
		}
		events = append(events, ev)
	}
	if err := sc.Err(); err != nil {
		return err
	}
	if !haveHeader {
		return fmt.Errorf("no header line: cannot replay without seed/growth")
	}
	// Split the input trace into segments at restart markers: each segment
	// replays against one fresh World (the game-over restart rule gives the
	// new world its own tick numbering, so segment-local ticks restart at 1).
	type segment struct {
		byTick map[int64][]inputEvent
		max    int64
	}
	var segs []segment
	cur := segment{byTick: map[int64][]inputEvent{}, max: 0}
	for _, ev := range events {
		cur.byTick[ev.tick] = append(cur.byTick[ev.tick], ev)
		if ev.tick > cur.max {
			cur.max = ev.tick
		}
		if ev.restart {
			segs = append(segs, cur)
			cur = segment{byTick: map[int64][]inputEvent{}, max: 0}
		}
	}
	segs = append(segs, cur)
	// The end line carries the run's final tick: the replay must cover every
	// tick up to it, not just ticks that carry input (user log
	// 20261216-223742: input stops at tick 481, the run ends at 1605).
	if endLine != nil && len(segs) > 0 && endLine.tick > segs[len(segs)-1].max {
		segs[len(segs)-1].max = endLine.tick
	}

	sh := game.NewStateHasher(game.Width, game.Height)
	var last contract.WorldSnapshot
	haveLast := false
	for _, seg := range segs {
		world := game.NewGame(seed)
		world.SetWaveGrowth(growth)
		input := client.NewInputState(game.Width, game.Height)
		var prev contract.WorldSnapshot
		for tick := int64(1); tick <= seg.max; tick++ {
			var cmds []contract.Command
			for _, ev := range seg.byTick[tick] {
				if len(ev.cmds) > 0 {
					// New-format line: commands recorded structurally.
					cmds = append(cmds, ev.cmds...)
					continue
				}
				c, _ := input.Feed(ev.keys)
				cmds = append(cmds, c...)
			}
			snap := world.Step(cmds)
			if line := diffLine(prev, snap); line != "" {
				fmt.Fprintln(w, line)
			}
			sh.Add(snap.Tick, snap)
			prev = snap
			last = snap
			haveLast = true
		}
	}
	if endLine != nil {
		if trailing > 0 {
			fmt.Fprintf(os.Stderr, "txexpand: warning: %d trailing line(s) after end marker ignored\n", trailing)
		}
		if haveLast {
			got := sh.Hex()
			if got != endLine.hash {
				return fmt.Errorf("state hash mismatch: expansion produced %s, log records %s (simulation diverged)", got, endLine.hash)
			}
			if last.CityHP != endLine.cityHP || last.AliveZombies != endLine.alive || last.Tick != endLine.tick {
				return fmt.Errorf("end-line HUD fields do not match replay: log cityHP=%d alive=%d tick=%d, replay cityHP=%d alive=%d tick=%d",
					endLine.cityHP, endLine.alive, endLine.tick, last.CityHP, last.AliveZombies, last.Tick)
			}
		}
	}
	return nil
}

// endMark is a parsed "# end ..." terminal line: the run's final stats and
// the state-hash chain digest used to validate an expansion replay.
type endMark struct {
	tick   int64
	cityHP int64
	alive  int64
	hash   string
}

// parseEndLine parses "# end seed=... growth=... tick=N cityHP=... ... hash=... reason=...".
func parseEndLine(line string) endMark {
	var em endMark
	for _, f := range strings.Fields(strings.TrimPrefix(line, "# ")) {
		switch {
		case strings.HasPrefix(f, "tick="):
			em.tick, _ = strconv.ParseInt(strings.TrimPrefix(f, "tick="), 10, 64)
		case strings.HasPrefix(f, "cityHP="):
			em.cityHP, _ = strconv.ParseInt(strings.TrimPrefix(f, "cityHP="), 10, 64)
		case strings.HasPrefix(f, "alive="):
			em.alive, _ = strconv.ParseInt(strings.TrimPrefix(f, "alive="), 10, 64)
		case strings.HasPrefix(f, "hash="):
			em.hash = strings.TrimPrefix(f, "hash=")
		}
	}
	return em
}

// parseHeader parses "# seed=%d growth=%g grid=%dx%d city=%s".
func parseHeader(line string) (seed int64, growth float64, ok bool) {
	fields := strings.Fields(strings.TrimPrefix(line, "# "))
	for _, f := range fields {
		switch {
		case strings.HasPrefix(f, "seed="):
			seed, _ = strconv.ParseInt(strings.TrimPrefix(f, "seed="), 10, 64)
			ok = true
		case strings.HasPrefix(f, "growth="):
			growth, _ = strconv.ParseFloat(strings.TrimPrefix(f, "growth="), 64)
		}
	}
	return seed, growth, ok
}

// parseInputLine parses "input tick=%d keys=%q cmds=%s restart=%t".
func parseInputLine(line string) (inputEvent, bool) {
	body := strings.TrimPrefix(line, "input ")
	fields := strings.Fields(body)
	if len(fields) == 0 {
		return inputEvent{}, false
	}
	var ev inputEvent
	ok := false
	for _, f := range fields {
		switch {
		case strings.HasPrefix(f, "tick="):
			n, err := strconv.ParseInt(strings.TrimPrefix(f, "tick="), 10, 64)
			if err != nil {
				return inputEvent{}, false
			}
			ev.tick = n
			ok = true
		case strings.HasPrefix(f, "keys="):
			v := strings.TrimPrefix(f, "keys=")
			if v == "-" {
				ev.keys = nil
				break
			}
			s, err := strconv.Unquote(v)
			if err != nil {
				return inputEvent{}, false
			}
			ev.keys = []byte(s)
		case strings.HasPrefix(f, "restart="):
			ev.restart = strings.TrimPrefix(f, "restart=") == "true"
		case strings.HasPrefix(f, "cmd="):
			name := strings.TrimPrefix(f, "cmd=")
			ty, ok := cmdTypeByName[name]
			if !ok {
				return inputEvent{}, false
			}
			ev.cmds = append(ev.cmds, contract.Command{Type: ty})
		case strings.HasPrefix(f, "target="):
			v := strings.Trim(strings.TrimPrefix(f, "target="), "()")
			xs, ys, ok := strings.Cut(v, ",")
			if !ok {
				return inputEvent{}, false
			}
			x, err1 := strconv.ParseInt(xs, 10, 32)
			y, err2 := strconv.ParseInt(ys, 10, 32)
			if err1 != nil || err2 != nil || len(ev.cmds) == 0 {
				return inputEvent{}, false
			}
			ev.cmds[len(ev.cmds)-1].Target = contract.Vec2{X: int32(x), Y: int32(y)}
		case strings.HasPrefix(f, "entity="):
			if n, err := strconv.ParseInt(strings.TrimPrefix(f, "entity="), 10, 64); err == nil && len(ev.cmds) > 0 {
				ev.cmds[len(ev.cmds)-1].Entity = n
			}
		}
	}
	return ev, ok
}

// diffLine renders one expanded transaction line for the changes between two
// consecutive snapshots: "tick N: +id:tag@(x,y) -id:tag@(x,y)
// ~id(x,y)->(x,y) hp... city a->b wave n over". Empty when nothing changed.
func diffLine(prev, cur contract.WorldSnapshot) string {
	prevIDs := make(map[int64]contract.EntityView, len(prev.Entities))
	for _, e := range prev.Entities {
		prevIDs[e.ID] = e
	}
	curIDs := make(map[int64]contract.EntityView, len(cur.Entities))
	for _, e := range cur.Entities {
		curIDs[e.ID] = e
	}
	var adds, dels, moves []string
	for _, e := range cur.Entities {
		p, ok := prevIDs[e.ID]
		if !ok {
			adds = append(adds, fmt.Sprintf("+%d:%s@(%d,%d)", e.ID, kindTag(e.Kind), e.Pos.X, e.Pos.Y))
			continue
		}
		if p.Pos != e.Pos || p.HP != e.HP {
			suffix := ""
			if p.HP != e.HP {
				suffix = fmt.Sprintf(" hp%d->%d", p.HP, e.HP)
			}
			moves = append(moves, fmt.Sprintf("~%d(%d,%d)->(%d,%d)%s",
				e.ID, p.Pos.X, p.Pos.Y, e.Pos.X, e.Pos.Y, suffix))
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
	if line == "tick "+strconv.FormatInt(cur.Tick, 10)+":" {
		return ""
	}
	return line
}

// kindTag maps a Kind to its one-letter log tag.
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
