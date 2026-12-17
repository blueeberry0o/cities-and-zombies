// Command client is the playable entry point: it constructs the simulation
// (game.NewGame), runs a frame loop at 10 fps, and renders each snapshot
// with the ANSI terminal renderer.
//
// Input (Story 5/6): raw-mode stdin (key_linux.go) is drained by a
// background reader into keysCh; every frame the loop polls it (pollKeys)
// and feeds the bytes to client.InputState — the pure key→command state
// machine that owns the move-to hotkeys (WASD/arrows move the client-side
// cursor; Enter confirms → a group contract.CmdMoveTo; Esc cancels) and
// the Story 6 build modes ('b' wall / 't' tower: Enter emits
// contract.CmdBuild / contract.CmdBuildTower at the cursor, keeping the
// mode; Esc cancels back to the move-to flow) and the Story 6 demolish
// mode ('x': Enter emits contract.CmdDemolish at the cursor, keeping the
// mode; Esc cancels back to the move-to flow). The cursor is client-side
// presentation state only (it lives in client.InputState; the simulation
// never sees it) — the commands are built there and handed to game.Step
// here, which applies them (build commands place structure cells,
// demolish commands remove them).
//
// Exit is Ctrl-C: the loop installs a SIGINT handler that restores the
// cursor and quits cleanly. The game-over restart rule is unchanged (Story
// 4): any keypress on the game-over screen starts a fresh game; the
// decision lives in client.InputState (game over + printable/Enter).
//
// The renderer is injected behind the client.Renderer interface; swapping
// in a GUI renderer later does not touch this file's structure.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"time"

	"citiesandzombies/contract"

	"citiesandzombies/client"
	"citiesandzombies/game"
)

const (
	frameInterval = 100 * time.Millisecond // 10 fps, matching the sim's 10 tps
	defaultSeed   = 42
	// Flag defaults are package-level constants (Story 10, lead-approved
	// S10-CLI-001) so tests can pin them without executing main(): the
	// values are identical to the pre-extraction literals/constants.
	defaultTxlogPath    = "cnz-tx.log"
	defaultDebug        = false
	defaultWaveGrowth   = game.WaveGrowth
	defaultWaveInterval = game.WaveInterval
	defaultScoreWeight  = game.ScoreWeight
	// runHistoryMax is the number of recent run scores the session keeps
	// (Story 8): the player can see their last 10 scores on the game-over
	// screen.
	runHistoryMax = 10
)

func main() {
	seed := int64(defaultSeed)
	txlogPath := flag.String("txlog", defaultTxlogPath, "transaction log base name (written only with -debug; base is auto-prefixed YYYYMMDD-hhmmss- per run; 'off' disables)")
	debugFlag := flag.Bool("debug", defaultDebug, "debug mode: write the transaction log and draw the verification line; decided once at startup, zero per-tick cost when off")
	waveGrowthFlag := flag.Float64("wavegrowth", defaultWaveGrowth, "wave-size growth base: Wave N spawns 1+floor(value^(N-1)) zombies, exponential in N (default 1.2)")
	waveIntervalFlag := flag.Int64("waveinterval", defaultWaveInterval, "ticks between waves: Wave N lands at tick N*value (default 100)")
	scoreWeightFlag := flag.Float64("scoreweight", defaultScoreWeight, "score-formula scale: Score = floor(value * (ScorePerWave*waves + ScorePerKill*kills + ScoreAliveBonus*cities-alive)); <=0 clamps to 0 (default 1.0)")
	flag.Parse()
	if len(os.Args) > 1 {
		if s, err := strconv.ParseInt(os.Args[1], 10, 64); err == nil {
			seed = s
		}
	}

	// Ctrl-C exits cleanly: cancel the loop context.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	// Raw mode on a Linux TTY (bare keypresses arrive immediately);
	// line-buffered fallback elsewhere (Enter arrives as a line).
	initTerminal()
	defer RestoreTerminal()
	startKeyReader()

	// Transaction log (user request 2026-12-16): written ONLY in debug
	// mode (-debug), decided once at startup: when off, record stays the
	// no-op below and no diff/IO ever runs per tick. A bad path warns and
	// continues without logging rather than exiting.
	var tx *client.TxLogger
	if *debugFlag {
		name := txLogName(*txlogPath)
		var err error
		tx, err = client.NewTxLogger(name)
		if err != nil {
			fmt.Fprintln(os.Stderr, "txlog: open failed:", err, "(continuing without logging)")
		} else {
			fmt.Fprintln(os.Stderr, "txlog: writing", name)
			defer tx.Close()
		}
	}

	r := client.NewANSI(os.Stdout)
	r.Size = client.ProbeTerminalSize(os.Stdout) // zero on non-TTY: draw full grid
	r.Debug = *debugFlag                         // verification line: decided once at startup
	// Story 7 (kill-bounty economy): the build-cost map is injected from
	// the contract's constants (the single source of truth for build
	// spend, per the lead's S7-CLI-001 ruling — do not hardcode values
	// here). The client presentation layer stays game-free; the wiring
	// layer (this file) reads the constants and hands plain data to the
	// renderer. Demolish is not a paid build, so it carries no cost.
	r.BuildCosts = buildCosts()

	w := game.NewGame(seed)
	w.SetWaveGrowth(*waveGrowthFlag)
	w.SetWaveInterval(*waveIntervalFlag)
	w.SetScoreWeight(*scoreWeightFlag)
	input := client.NewInputState(game.Width, game.Height)
	// Story 8: the session's in-memory run history (last runHistoryMax
	// scores, newest first). It lives here, client-side, mirrors the
	// snapshots this loop renders, and persists across restarts by design
	// — it is the "last N scores" the player is invited to beat. It is
	// never saved and never cleared by a restart.
	history := client.NewRunHistory(runHistoryMax)
	var lastSnap contract.WorldSnapshot
	ticker := time.NewTicker(frameInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			// Restore the cursor before leaving the alternate frame state.
			os.Stdout.WriteString("\x1b[?25h\x1b[0m")
			if tx != nil {
				tx.End(exitReason(lastSnap, "ctrl-c"), lastSnap)
			}
			return
		case <-ticker.C:
			// Poll input every frame: the drain goroutine keeps stdin
			// non-blocking, so move-to keys are never swallowed.
			keys := pollKeys()
			cmds, restart := input.Feed(keys)
			snap := w.Step(cmds)
			// Story 8: record the finished run's score at the game-over
			// latch (the run's frozen final state) — exactly once per run
			// (rising edge), before any restart clears the display.
			history.Observe(snap)
			if tx != nil {
				tx.AddState(snap.Tick, snap)
				lastSnap = snap
			}
			// Transaction log (user request 2026-12-16, minimal format):
			// one-time header + one input-trace line per input event.
			// The sim is deterministic given (seed, input), so per-tick
			// diffs stay out of the file and are reproducible on demand.
			if tx != nil {
				tx.Header(seed, *waveGrowthFlag, snap)
				if len(keys) > 0 || len(cmds) > 0 || restart {
					tx.Input(snap.Tick, cmds, restart, snap)
				}
			}

			// Mirror the client-side cursor into the renderer (nil =
			// move-to mode off). The cursor lives in client.InputState,
			// client-side only — the simulation never sees it.
			cur := input.CursorPos()
			r.Cursor = &cur
			// Story 6: surface the active build mode in the hint line
			// so the player knows what Enter places.
			r.BuildMode = input.BuildMode()
			// Cycle-selection wiring (user request): feed the live unit-ID list
			// (simulation order) into the input state machine; mirror the selected
			// unit's position into the renderer for highlight.
			input.SetUnits(unitIDsInOrder(snap))
			r.Selected = nil
			if sel := input.SelectedID(); sel != 0 {
				if p, ok := findUnitPos(snap, sel); ok {
					r.Selected = &p
				}
			}

			// Story 8: mirror the persisted history into the renderer
			// (plain data; rendered only on the game-over screen).
			r.History = history.Scores()

			input.SetGameOver(snap.GameOver)
			if err := r.Render(snap); err != nil {
				if tx != nil {
					tx.End(exitReason(lastSnap, "pipe-closed"), lastSnap)
				}
				return // terminal gone (e.g. pipe closed): exit quietly
			}
			// Story 4 restart rule, now decided inside InputState: on
			// the game-over screen, any printable key or Enter starts
			// a fresh game (new World, same seed behavior).
			if restart {
				w = game.NewGame(seed)
				w.SetWaveGrowth(*waveGrowthFlag)
				w.SetWaveInterval(*waveIntervalFlag)
				input.ResetCursor()
				// The history is deliberately NOT reset: it is the
				// session's record of the last N run scores. The fresh
				// display follows from the fresh snapshot alone (the
				// renderer is a pure function of it), so a restart starts
				// a fresh frame: score/wave/kills/HP/resources all read
				// from the new world and the game-over screen is gone.
			}
		}
	}
}

// unitIDsInOrder returns the live unit entity IDs in simulation order.
func unitIDsInOrder(snap contract.WorldSnapshot) []int64 {
	ids := make([]int64, 0, 4)
	for _, e := range snap.Entities {
		if e.Kind == contract.KindUnit {
			ids = append(ids, e.ID)
		}
	}
	return ids
}

// buildCosts returns the Story 7 build-cost map the renderer injects:
// one entry per paid build mode, read live from the contract's constants
// (the single source of truth for build spend; do not hardcode values
// here — balance tuning goes through the lead's request cycle). Demolish
// is not a paid build, so it carries no entry — the renderer shows the
// bare demolish suffix with no cost.
func buildCosts() map[client.BuildMode]int64 {
	return map[client.BuildMode]int64{
		client.BuildWall:  contract.WallCost,
		client.BuildTower: contract.TowerCost,
	}
}

// findUnitPos returns the grid position of unit id, if present.
func findUnitPos(snap contract.WorldSnapshot, id int64) (contract.Vec2, bool) {
	for _, e := range snap.Entities {
		if e.Kind == contract.KindUnit && e.ID == id {
			return e.Pos, true
		}
	}
	return contract.Vec2{}, false
}

// commandName maps a CommandType to its log vocabulary.
func commandName(t contract.CommandType) string {
	switch t {
	case contract.CmdMoveTo:
		return "move-to"
	case contract.CmdAttackMove:
		return "attack-move"
	case contract.CmdAttack:
		return "attack"
	case contract.CmdBuild:
		return "build"
	case contract.CmdBuildTower:
		return "build-tower"
	case contract.CmdDemolish:
		return "demolish"
	case contract.CmdSelect:
		return "select"
	default:
		return fmt.Sprintf("cmd%d", uint8(t))
	}
}

// exitReason names why the run ended for the log's end marker: a defeat
// (game-over latch) is reported as "lost" — the run ended because the city
// fell — otherwise the exit cause stands verbatim ("ctrl-c" on SIGINT,
// "pipe-closed" when the terminal went away).
func exitReason(snap contract.WorldSnapshot, cause string) string {
	if snap.GameOver {
		return "lost"
	}
	return cause
}

// txLogName prefixes the transaction log base name with a
// YYYYMMDD-hhmmss- stamp so every debug run writes its own git-ignored
// file (user request 2026-12-16: prefix format e.g.
// 20261216-150512-cnz-tx.log). "off" and "" pass through unchanged; a
// directory in the given path is preserved around the stamped base.
func txLogName(p string) string {
	if p == "" || p == "off" {
		return p
	}
	dir := filepath.Dir(p)
	base := filepath.Base(p)
	stamped := time.Now().Format("20060102-150405") + "-" + base
	if dir == "." || dir == string(filepath.Separator) {
		return stamped
	}
	return filepath.Join(dir, stamped)
}
