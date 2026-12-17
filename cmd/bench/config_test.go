package main

import (
	"io"
	"testing"

	"citiesandzombies/game"
)

// No arguments -> documented defaults: 100 games, seed 42, sim defaults,
// 2000 max ticks.
func TestParseFlagsDefaults(t *testing.T) {
	cfg, err := parseFlags(nil, io.Discard)
	if err != nil {
		t.Fatalf("parseFlags(nil) error = %v", err)
	}
	if cfg.games != 100 {
		t.Errorf("games = %d, want 100", cfg.games)
	}
	if cfg.seed != 42 {
		t.Errorf("seed = %d, want 42", cfg.seed)
	}
	if cfg.waveGrowth != game.WaveGrowth {
		t.Errorf("waveGrowth = %v, want %v", cfg.waveGrowth, game.WaveGrowth)
	}
	if cfg.waveInterval != game.WaveInterval {
		t.Errorf("waveInterval = %d, want %d", cfg.waveInterval, game.WaveInterval)
	}
	if cfg.scoreWeight != game.ScoreWeight {
		t.Errorf("scoreWeight = %v, want %v", cfg.scoreWeight, game.ScoreWeight)
	}
	if cfg.maxTicks != 2000 {
		t.Errorf("maxTicks = %d, want 2000", cfg.maxTicks)
	}
	if cfg.stateHash {
		t.Errorf("stateHash = %v, want false (default off: raw sim speed like a non-debug session)", cfg.stateHash)
	}
}

// Explicit flags are parsed and validated.
func TestParseFlagsExplicit(t *testing.T) {
	cfg, err := parseFlags([]string{
		"-games", "7",
		"-seed", "123",
		"-wavegrowth", "1.5",
		"-waveinterval", "40",
		"-scoreweight", "2.5",
		"-max-ticks", "90",
		"-statehash",
	}, io.Discard)
	if err != nil {
		t.Fatalf("parseFlags error = %v", err)
	}
	if cfg.games != 7 || cfg.seed != 123 || cfg.waveGrowth != 1.5 || cfg.waveInterval != 40 || cfg.scoreWeight != 2.5 || cfg.maxTicks != 90 || !cfg.stateHash {
		t.Errorf("explicit parse = %+v", cfg)
	}
}

// Invalid settings are rejected with a clear error.
func TestParseFlagsValidation(t *testing.T) {
	cases := [][]string{
		{"-games", "0"},
		{"-games", "-1"},
		{"-max-ticks", "0"},
		{"-waveinterval", "0"},
	}
	for _, args := range cases {
		if _, err := parseFlags(args, io.Discard); err == nil {
			t.Errorf("parseFlags(%v) error = nil, want validation error", args)
		}
	}
}

// A missing value flag is a parse error, not a panic.
func TestParseFlagsMissingValue(t *testing.T) {
	if _, err := parseFlags([]string{"-games"}, io.Discard); err == nil {
		t.Error("parseFlags([-games]) error = nil, want parse error")
	}
}
