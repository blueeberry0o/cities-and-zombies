// config.go — Story 11 T7: cmd/farm flags (the generalization of cmd/bench).
//
// Pattern (mirrors cmd/bench): a config struct + a flag-parsing function that
// returns the struct or an error, then the caller exits with the documented
// code. Defaults follow the frozen seam: batch=64 envs, seed=42, horizon N=1000,
// act interval K=5, plus the per-episode knobs (wavegrowth/waveinterval/
// scoreweight) that drive the curriculum (row 53: PARAM-based, grid fixed).
package main

import (
	"flag"
	"fmt"
	"io"
	"os"

	"citiesandzombies/game"
)

// Defaults. Batch and seed are the bench-style knobs; horizon/act interval are
// the frozen protocol defaults (N=1000, K=5); the wave/score knobs mirror
// cmd/bench's defaults and game/'s invariants.
const (
	defaultBatch       = 64
	defaultSeed        = 42
	defaultHorizon     = int64(1000)
	defaultActInterval = int64(5)
	defaultMaxEpisodes = 0 // 0 = run until shutdown / trainer EOF
	defaultNumUnits    = game.InitialUnits
)

// config is the parsed farm configuration.
type config struct {
	batch       int
	seed        int64
	waveGrowth  float64
	waveInt     int64
	scoreWt     float64
	horizon     int64
	actInterval int64
	mmapPath    string
	maxEpisodes int64
	numUnits    int
}

// errHelp is returned when the user asked for help; the caller exits 0.
type errHelp struct{}

func (e errHelp) Error() string { return "help requested" }

// parseFlags parses args (typically os.Args[1:]) into a config. It returns
// errHelp when the user asked for help (the caller exits 0).
func parseFlags(args []string, stderr io.Writer) (config, error) {
	var cfg config
	fs := flag.NewFlagSet("farm", flag.ContinueOnError)
	fs.SetOutput(stderr)
	batch := fs.Int("batch", defaultBatch, "number of envs in the worker pool (batch size), >= 1")
	seed := fs.Int64("seed", defaultSeed, "base seed; episode seeds are seed + episodeSeq")
	waveGrowth := fs.Float64("wavegrowth", game.WaveGrowth, "wave size growth base (clamped positive by the world)")
	waveInt := fs.Int64("waveinterval", game.WaveInterval, "ticks between waves (clamped >= 1)")
	scoreWt := fs.Float64("scoreweight", game.ScoreWeight, "score formula scale (clamped >= 0 by the world)")
	horizon := fs.Int64("horizon", defaultHorizon, "episode horizon in ticks (N, protocol default 1000)")
	actInterval := fs.Int64("actinterval", defaultActInterval, "ticks between decisions (K, protocol default 5)")
	mmapPath := fs.String("mmap", "", "path of the mmap data-plane file (default: temp dir farm-ring.bin)")
	maxEpisodes := fs.Int64("max-episodes", defaultMaxEpisodes, "exit cleanly after this many episodes end (0 = forever)")
	numUnits := fs.Int("numunits", defaultNumUnits, "finite starting-army size per episode (curriculum knob; applied via w.SetNumUnits)")
	if err := fs.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return cfg, errHelp{}
		}
		return cfg, err
	}
	cfg.batch = *batch
	cfg.seed = *seed
	cfg.waveGrowth = *waveGrowth
	cfg.waveInt = *waveInt
	cfg.scoreWt = *scoreWt
	cfg.horizon = *horizon
	cfg.actInterval = *actInterval
	cfg.mmapPath = *mmapPath
	cfg.maxEpisodes = *maxEpisodes
	cfg.numUnits = *numUnits

	if err := cfg.validate(); err != nil {
		return cfg, err
	}
	return cfg, nil
}

func (c config) validate() error {
	if c.batch < 1 {
		return fmt.Errorf("batch must be >= 1 (got %d)", c.batch)
	}
	if c.horizon < 1 {
		return fmt.Errorf("horizon must be >= 1 (got %d)", c.horizon)
	}
	if c.actInterval < 1 {
		return fmt.Errorf("act-interval must be >= 1 (got %d)", c.actInterval)
	}
	if c.waveInt < 1 {
		return fmt.Errorf("wave interval must be >= 1 (got %d)", c.waveInt)
	}
	if c.maxEpisodes < 0 {
		return fmt.Errorf("max-episodes must be >= 0 (got %d)", c.maxEpisodes)
	}
	if c.numUnits < 0 {
		return fmt.Errorf("num-units must be >= 0 (got %d)", c.numUnits)
	}
	return nil
}

// resolvedMmap returns the effective mmap path (default: temp dir farm-ring.bin).
func (c config) resolvedMmap() string {
	if c.mmapPath != "" {
		return c.mmapPath
	}
	return os.TempDir() + "/farm-ring.bin"
}
