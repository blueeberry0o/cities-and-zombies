// Command client is the playable entry point for Story 1: it constructs
// the simulation (game.NewGame), runs a frame loop at 10 fps, and renders
// each snapshot with the ANSI terminal renderer.
//
// Exit is Ctrl-C for v1: the loop installs a SIGINT handler that restores
// the cursor and quits cleanly. Raw-mode keyboard exit ("q") belongs to
// the Story 5 input system and is deliberately not built here.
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

	w := game.NewGame(seed)

	// Ctrl-C exits cleanly: cancel the loop context.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	r := client.NewANSI(os.Stdout)
	r.Size = client.ProbeTerminalSize(os.Stdout) // zero on non-TTY: draw full grid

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
		}
	}
}
