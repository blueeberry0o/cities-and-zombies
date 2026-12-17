// config_test.go — Story 11 T7: flag parsing and validation.
package main

import (
	"io"
	"strings"
	"testing"

	"citiesandzombies/game"
)

func TestParseFlagsDefaults(t *testing.T) {
	cfg, err := parseFlags([]string{}, io.Discard)
	if err != nil {
		t.Fatalf("parseFlags(defaults): %v", err)
	}
	if cfg.batch != 64 {
		t.Fatalf("batch = %d, want 64", cfg.batch)
	}
	if cfg.seed != 42 {
		t.Fatalf("seed = %d, want 42", cfg.seed)
	}
	if cfg.horizon != 1000 {
		t.Fatalf("horizon = %d, want 1000", cfg.horizon)
	}
	if cfg.actInterval != 5 {
		t.Fatalf("actInterval = %d, want 5", cfg.actInterval)
	}
	if cfg.waveGrowth != game.WaveGrowth {
		t.Fatalf("waveGrowth = %v, want %v", cfg.waveGrowth, game.WaveGrowth)
	}
	if cfg.waveInt != game.WaveInterval {
		t.Fatalf("waveInt = %d, want %d", cfg.waveInt, game.WaveInterval)
	}
	if cfg.scoreWt != game.ScoreWeight {
		t.Fatalf("scoreWt = %v, want %v", cfg.scoreWt, game.ScoreWeight)
	}
	if cfg.maxEpisodes != 0 {
		t.Fatalf("maxEpisodes = %d, want 0 (unlimited)", cfg.maxEpisodes)
	}
	if cfg.mmapPath != "" {
		t.Fatalf("mmapPath = %q, want empty (resolved by caller)", cfg.mmapPath)
	}
}

func TestParseFlagsExplicit(t *testing.T) {
	cfg, err := parseFlags([]string{
		"-batch", "8",
		"-seed", "7",
		"-wavegrowth", "1.5",
		"-waveinterval", "10",
		"-scoreweight", "2.0",
		"-horizon", "50",
		"-actinterval", "2",
		"-mmap", "/tmp/xyz.bin",
		"-max-episodes", "3",
	}, io.Discard)
	if err != nil {
		t.Fatalf("parseFlags: %v", err)
	}
	if cfg.batch != 8 {
		t.Fatalf("batch = %d, want 8", cfg.batch)
	}
	if cfg.seed != 7 {
		t.Fatalf("seed = %d, want 7", cfg.seed)
	}
	if cfg.waveGrowth != 1.5 {
		t.Fatalf("waveGrowth = %v, want 1.5", cfg.waveGrowth)
	}
	if cfg.waveInt != 10 {
		t.Fatalf("waveInt = %d, want 10", cfg.waveInt)
	}
	if cfg.scoreWt != 2.0 {
		t.Fatalf("scoreWt = %v, want 2.0", cfg.scoreWt)
	}
	if cfg.horizon != 50 {
		t.Fatalf("horizon = %d, want 50", cfg.horizon)
	}
	if cfg.actInterval != 2 {
		t.Fatalf("actInterval = %d, want 2", cfg.actInterval)
	}
	if cfg.mmapPath != "/tmp/xyz.bin" {
		t.Fatalf("mmapPath = %q, want /tmp/xyz.bin", cfg.mmapPath)
	}
	if cfg.maxEpisodes != 3 {
		t.Fatalf("maxEpisodes = %d, want 3", cfg.maxEpisodes)
	}
}

func TestParseFlagsValidationErrors(t *testing.T) {
	cases := [][]string{
		{"-batch", "0"},
		{"-horizon", "0"},
		{"-actinterval", "0"},
		{"-waveinterval", "0"},
		{"-max-episodes", "-1"},
	}
	for _, args := range cases {
		if _, err := parseFlags(args, io.Discard); err == nil {
			t.Fatalf("args %v: want validation error, got nil", args)
		}
	}
}

func TestParseFlagsHelp(t *testing.T) {
	_, err := parseFlags([]string{"-h"}, io.Discard)
	if err == nil {
		t.Fatal("-h: want an error (errHelp)")
	}
	if _, ok := err.(errHelp); !ok {
		t.Fatalf("-h: err type = %T, want errHelp", err)
	}
}

func TestResolvedMmapDefaults(t *testing.T) {
	cfg, err := parseFlags([]string{}, io.Discard)
	if err != nil {
		t.Fatalf("parseFlags: %v", err)
	}
	if got := cfg.resolvedMmap(); strings.HasSuffix(got, "/farm-ring.bin") == false {
		t.Fatalf("resolvedMmap default = %q, want *farm-ring.bin", got)
	}
	cfg.mmapPath = "/tmp/explicit.bin"
	if got := cfg.resolvedMmap(); got != "/tmp/explicit.bin" {
		t.Fatalf("resolvedMmap explicit = %q, want /tmp/explicit.bin", got)
	}
}
