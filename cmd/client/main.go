// Command client is the playable entry point: it constructs the simulation
// (game.NewGame), runs a frame loop at 10 fps, and renders each snapshot
// with the ANSI terminal renderer.
//
// Input (Story 5): raw-mode stdin (key_linux.go) is drained by a background
// reader into keysCh; every frame the loop polls it (pollKeys) and feeds the
// bytes to client.InputState — the pure key→command state machine that owns
// the move-to hotkeys ('m' enters move-to mode; arrows/WASD move the
// client-side cursor; Enter confirms → a group contract.CmdMoveTo; Esc
// cancels). The cursor is client-side presentation state only (it lives in
// client.InputState; the simulation never sees it) — the CmdMoveTo command
// is built there and handed to game.Step here.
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
	"os"
	"os/signal"
	"strconv"
	"time"

	"citiesandzombies/client"
	"citiesandzombies/game"
)

const (
	frameInterval = 100 * time.Millisecond // 10 fps, matching the sim's 10 tps
	defaultSeed   = 42
)

func main() {
	seed := int64(defaultSeed)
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

	r := client.NewANSI(os.Stdout)
	r.Size = client.ProbeTerminalSize(os.Stdout) // zero on non-TTY: draw full grid

	w := game.NewGame(seed)
	input := client.NewInputState(game.Width, game.Height)
	ticker := time.NewTicker(frameInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			// Restore the cursor before leaving the alternate frame state.
			os.Stdout.WriteString("\x1b[?25h\x1b[0m")
			return
		case <-ticker.C:
			// Poll input every frame: the drain goroutine keeps stdin
			// non-blocking, so move-to keys are never swallowed.
			cmds, restart := input.Feed(pollKeys())
			snap := w.Step(cmds)

			// Mirror the client-side cursor into the renderer (nil =
			// move-to mode off). The cursor lives in client.InputState,
			// client-side only — the simulation never sees it.
			if input.InMoveMode() {
				cur := input.CursorPos()
				r.Cursor = &cur
			} else {
				r.Cursor = nil
			}
			r.MoveMode = input.InMoveMode()

			input.SetGameOver(snap.GameOver)
			if err := r.Render(snap); err != nil {
				return // terminal gone (e.g. pipe closed): exit quietly
			}
			// Story 4 restart rule, now decided inside InputState: on
			// the game-over screen, any printable key or Enter starts
			// a fresh game (new World, same seed behavior).
			if restart {
				w = game.NewGame(seed)
				input.ResetCursor()
			}
		}
	}
}
