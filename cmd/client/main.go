// Command client is the playable entry point: it constructs the simulation
// (game.NewGame), runs a frame loop at 10 fps, and renders each snapshot
// with the ANSI terminal renderer. Story 4 adds the game-over screen and
// restart-on-keypress (any key on a Linux TTY via raw mode; Enter when
// raw mode is unavailable — see key_linux.go / key_noop.go).
//
// Exit is Ctrl-C for v1: the loop installs a SIGINT handler that restores
// the cursor and quits cleanly. The full input system (unit selection,
// move-to commands) belongs to Story 5; key input here is deliberately
// minimal — a restart signal on the game-over screen only.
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

	// Story 4 restart input: raw mode on a Linux TTY (any keypress
	// restarts); line-buffered fallback elsewhere (Enter restarts).
	initTerminal()
	defer RestoreTerminal()
	startKeyReader()

	r := client.NewANSI(os.Stdout)
	r.Size = client.ProbeTerminalSize(os.Stdout) // zero on non-TTY: draw full grid

	w := game.NewGame(seed)
	ticker := time.NewTicker(frameInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			// Restore the cursor before leaving the alternate frame state.
			os.Stdout.WriteString("\x1b[?25h\x1b[0m")
			return
		case <-ticker.C:
			snap := w.Step(nil)
			if err := r.Render(snap); err != nil {
				return // terminal gone (e.g. pipe closed): exit quietly
			}
			// Story 4: on the game-over screen, any keypress starts a
			// fresh game (new World, same seed behavior). During normal
			// play, input is ignored; Ctrl-C still exits.
			if shouldRestart(snap.GameOver, WaitAnyKey()) {
				w = game.NewGame(seed)
			}
		}
	}
}
