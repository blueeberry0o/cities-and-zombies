// params.go — per-episode configuration of the farm (Story 11 T7/T8).
//
// The farm keeps each worker's per-World knobs in one hashable struct: the
// canonical params hash is emitted in every episode_end message (protocol
// §5) so the trainer/checkpoint can attribute an outcome to its exact
// configuration. Keeping the fields hashable is deliberate: the Configure
// closure that game.EpisodeParams carries is not hashable, so the farm owns
// the hashable knobs itself and applies them to the world in newEnv.
package main

import (
	"crypto/sha256"
	"fmt"
	"strconv"
)

// Params describes one episode's configuration. Every field is pure data —
// no closures, no I/O — so it can be hashed and compared exactly.
type Params struct {
	// Seed is the per-world sim seed. In the farm each new episode draws a
	// fresh seed from the base seed (seed + episodeSeq), mirroring cmd/bench's
	// seed+i convention.
	Seed int64
	// HorizonTicks is the episode horizon in ticks (protocol N=1000 default).
	HorizonTicks int64
	// ActInterval is the ticks-between-decisions interval (K=5 default).
	ActInterval int64
	// WaveGrowth is the wave-size growth base (game.WaveGrowth default).
	WaveGrowth float64
	// WaveInterval is the ticks-between-waves interval (game.WaveInterval default).
	WaveInterval int64
	// ScoreWeight is the score-formula scale (game.ScoreWeight default).
	ScoreWeight float64
	// NumUnits is the finite starting-army size (game.InitialUnits default,
	// curriculum knob — applied per episode via w.SetNumUnits).
	NumUnits int
}

// validate reports a human-readable error if the params are not actionable.
func (p Params) validate() error {
	if p.HorizonTicks < 1 {
		return fmt.Errorf("horizon must be >= 1 (got %d)", p.HorizonTicks)
	}
	if p.ActInterval < 1 {
		return fmt.Errorf("act-interval must be >= 1 (got %d)", p.ActInterval)
	}
	if p.WaveInterval < 1 {
		return fmt.Errorf("wave interval must be >= 1 (got %d)", p.WaveInterval)
	}
	if p.NumUnits < 0 {
		return fmt.Errorf("num-units must be >= 0 (got %d)", p.NumUnits)
	}
	return nil
}

// hash is the canonical sha256 digest of the exact configuration (hex).
// It is stable across processes: floats are formatted with a minimal hex
// float representation that round-trips exactly.
func (p Params) hash() string {
	s := fmt.Sprintf("seed=%d|horizon=%d|actinterval=%d|wavegrowth=%s|waveinterval=%d|scoreweight=%s|numunits=%d",
		p.Seed,
		p.HorizonTicks,
		p.ActInterval,
		strconv.FormatFloat(p.WaveGrowth, 'g', -1, 64),
		p.WaveInterval,
		strconv.FormatFloat(p.ScoreWeight, 'g', -1, 64),
		p.NumUnits)
	sum := sha256.Sum256([]byte(s))
	return fmt.Sprintf("%x", sum)
}
