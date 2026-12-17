// config.go — the bench's flag surface and validation.
//
// Story 9 (headless/bench harness): the flags mirror the client's tuning
// surface (cmd/client/main.go) plus the bench-specific knobs. Parsing is
// factored into parseFlags so the unit tests can exercise the defaults and
// validation without spawning the binary.
package main

import (
	"flag"
	"fmt"
	"io"

	"citiesandzombies/game"
)

// Bench defaults mirror cmd/client/main.go's defaults (defaultSeed = 42).
const (
	defaultGames    = 100
	defaultSeed     = 42
	defaultMaxTicks = 2000
)

// config is the parsed, validated bench configuration.
type config struct {
	games        int
	seed         int64
	waveGrowth   float64
	waveInterval int64
	scoreWeight  float64
	maxTicks     int64
	stateHash    bool
}

// parseFlags parses args (without the program name) into a config. out is
// the destination for flag-package usage/errors. Validation errors are
// returned as errors — the caller prints them and exits non-zero.
func parseFlags(args []string, out io.Writer) (config, error) {
	var cfg config
	fs := flag.NewFlagSet("bench", flag.ContinueOnError)
	fs.SetOutput(out)
	games := fs.Int("games", defaultGames, "number of games to run in parallel")
	seed := fs.Int64("seed", defaultSeed, "seed for the simulation and the command stream (same seed + same stream = identical final state)")
	waveGrowth := fs.Float64("wavegrowth", game.WaveGrowth, "wave-size growth base: Wave N spawns 1+floor(value^(N-1)) zombies (default "+fmt.Sprintf("%g", game.WaveGrowth)+")")
	waveInterval := fs.Int64("waveinterval", game.WaveInterval, "ticks between waves: Wave N lands at tick N*value (default "+fmt.Sprintf("%d", game.WaveInterval)+")")
	scoreWeight := fs.Float64("scoreweight", game.ScoreWeight, "score-formula scale; <=0 clamps to 0 (default "+fmt.Sprintf("%g", game.ScoreWeight)+")")
	stateHash := fs.Bool("statehash", false, "fold the sha256 state-hash chain every tick (per-game digest + DETERMINISM check); OFF by default so the bench measures raw sim speed, matching a non-debug session")
	maxTicks := fs.Int64("max-ticks", defaultMaxTicks, "per-game tick cap: a game ends on the game-over latch or at this cap, whichever comes first (default 2000)")
	if err := fs.Parse(args); err != nil {
		return cfg, err
	}
	cfg = config{
		games:        *games,
		seed:         *seed,
		waveGrowth:   *waveGrowth,
		waveInterval: *waveInterval,
		scoreWeight:  *scoreWeight,
		maxTicks:     *maxTicks,
		stateHash:    *stateHash,
	}
	if cfg.games < 1 {
		return cfg, fmt.Errorf("-games must be >= 1 (got %d)", cfg.games)
	}
	if cfg.maxTicks < 1 {
		return cfg, fmt.Errorf("-max-ticks must be >= 1 (got %d)", cfg.maxTicks)
	}
	if cfg.waveInterval < 1 {
		return cfg, fmt.Errorf("-waveinterval must be >= 1 (got %d)", cfg.waveInterval)
	}
	return cfg, nil
}
