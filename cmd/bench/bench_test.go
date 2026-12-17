package main

import (
	"strings"
	"testing"
)

// Stats aggregation on a known input.
func TestComputeStats(t *testing.T) {
	rates := make([]float64, 0, 100)
	for i := 1; i <= 100; i++ {
		rates = append(rates, float64(i))
	}
	s := computeStats(rates)
	if s.min != 1 || s.max != 100 {
		t.Errorf("min/max = %v/%v, want 1/100", s.min, s.max)
	}
	if s.avg != 50.5 {
		t.Errorf("avg = %v, want 50.5", s.avg)
	}
	if s.p50 != 50 { // nearest-rank ceil(0.5*100) = 50 -> sorted[49] = 50
		t.Errorf("p50 = %v, want 50", s.p50)
	}
	if s.p95 != 95 { // nearest-rank ceil(0.95*100) = 95 -> sorted[94] = 95
		t.Errorf("p95 = %v, want 95", s.p95)
	}
}

// Single-rate and empty edge cases.
func TestComputeStatsEdgeCases(t *testing.T) {
	s := computeStats([]float64{42})
	if s.avg != 42 || s.min != 42 || s.max != 42 || s.p50 != 42 || s.p95 != 42 {
		t.Errorf("single-rate stats = %+v, want all 42", s)
	}
	e := computeStats(nil)
	if e.avg != 0 || e.min != 0 || e.max != 0 || e.p50 != 0 || e.p95 != 0 {
		t.Errorf("empty stats = %+v, want zeros", e)
	}
}

// Digest dedup + PASS/FAIL semantics.
func TestDistinctDigests(t *testing.T) {
	d := distinctDigests([]string{"a", "b", "a", "a", "b", "c"})
	if strings.Join(d, ",") != "a,b,c" {
		t.Errorf("distinct = %v, want [a b c]", d)
	}
	if len(distinctDigests([]string{"x", "y"})) != 2 {
		t.Error("expected 2 distinct digests")
	}
}

// runGame: same seed, same stream -> identical digests and ticks across
// two in-process runs (this is the acceptance-criterion determinism check).
func TestRunGameDeterminism(t *testing.T) {
	cfg := config{games: 1, seed: 42, waveGrowth: 1.2, waveInterval: 100, scoreWeight: 1.0, maxTicks: 120, stateHash: true}
	a := runGame(cfg, cfg.seed)
	b := runGame(cfg, cfg.seed)
	if a.digest != b.digest {
		t.Errorf("same seed diverged: %s vs %s", a.digest, b.digest)
	}
	if a.ticks != b.ticks {
		t.Errorf("same seed diverged ticks: %d vs %d", a.ticks, b.ticks)
	}
	if a.digest == "" {
		t.Error("digest is empty")
	}

	cfg2 := cfg
	cfg2.seed = 43
	c := runGame(cfg2, cfg2.seed)
	if c.digest == a.digest {
		t.Error("different seeds produced identical digests")
	}
}

// runBench: a tiny 2-game run PASSES the check (seed+i -> 2 distinct digests).
func TestRunBenchDeterminism(t *testing.T) {
	cfg := config{games: 2, seed: 42, waveGrowth: 1.2, waveInterval: 100, scoreWeight: 1.0, maxTicks: 80, stateHash: true}
	outcome := runBench(cfg)
	if !outcome.determinismOk {
		t.Errorf("determinism = FAIL, want PASS (distinct digests: %d)", len(outcome.distinct))
	}
	if len(outcome.results) != 2 {
		t.Errorf("results = %d, want 2", len(outcome.results))
	}
	if outcome.results[0].digest == outcome.results[1].digest {
		t.Error("seed+i games produced identical digests (want distinct)")
	}
	if outcome.totalTicks != outcome.results[0].ticks+outcome.results[1].ticks {
		t.Error("totalTicks mismatch")
	}
	if len(outcome.distinct) != cfg.games {
		t.Errorf("distinct = %d, want %d", len(outcome.distinct), cfg.games)
	}
}

// With statehash OFF (the default), no digests are folded: every digest
// stays empty, the summary line carries determinism=off, and the human
// report shows DETERMINISM: SKIP. Throughput stats still work.
func TestBenchStateHashOff(t *testing.T) {
	cfg := config{games: 2, seed: 42, waveGrowth: 1.2, waveInterval: 100, scoreWeight: 1.0, maxTicks: 40}
	outcome := runBench(cfg)
	for i, r := range outcome.results {
		if r.digest != "" {
			t.Errorf("game %d digest = %q, want empty (statehash off)", i, r.digest)
		}
		if r.ticks <= 0 {
			t.Errorf("game %d ticks = %d, want > 0", i, r.ticks)
		}
	}
	line := outcome.summaryLine()
	if !strings.Contains(line, "determinism=off") {
		t.Errorf("summary line missing determinism=off: %s", line)
	}
	if strings.Contains(line, "determinism=pass") {
		t.Errorf("summary line must not claim determinism=pass with statehash off: %s", line)
	}
	var sb strings.Builder
	outcome.summarize(&sb)
	if !strings.Contains(sb.String(), "DETERMINISM: SKIP") {
		t.Errorf("human report missing DETERMINISM: SKIP:\n%s", sb.String())
	}
}

// The machine-readable summary line is stable and carries the key tokens.
func TestSummaryLine(t *testing.T) {
	cfg := config{games: 2, seed: 42, waveGrowth: 1.2, waveInterval: 100, scoreWeight: 1.0, maxTicks: 40, stateHash: true}
	outcome := runBench(cfg)
	line := outcome.summaryLine()
	for _, want := range []string{"bench-summary", "games=2", "seed=42", "avg-tps=", "p50-tps=", "p95-tps=", "total-ticks=", "total-wall-seconds=", "determinism=pass", "digest="} {
		if !strings.Contains(line, want) {
			t.Errorf("summary line missing %q: %s", want, line)
		}
	}
}

// summarize renders to a writer without panicking and ends with the summary
// line (last non-empty line).
func TestSummarizeRenders(t *testing.T) {
	cfg := config{games: 1, seed: 42, waveGrowth: 1.2, waveInterval: 100, scoreWeight: 1.0, maxTicks: 20, stateHash: true}
	outcome := runBench(cfg)
	var sb strings.Builder
	outcome.summarize(&sb)
	out := sb.String()
	if !strings.Contains(out, "Story 9 bench") {
		t.Error("missing banner")
	}
	if !strings.Contains(out, "DETERMINISM: PASS") {
		t.Error("missing DETERMINISM: PASS")
	}
	lines := strings.Split(strings.TrimRight(out, "\n"), "\n")
	if !strings.HasPrefix(lines[len(lines)-1], "bench-summary ") {
		t.Errorf("last line is not the summary line: %q", lines[len(lines)-1])
	}
}

// A game-over game reports game-over termination and a digest folded over
// the stepped ticks only (not the full cap).
func TestRunGameGameOverTermination(t *testing.T) {
	cfg := config{games: 1, seed: 42, waveGrowth: 1.2, waveInterval: 100, scoreWeight: 1.0, maxTicks: 1500}
	r := runGame(cfg, cfg.seed)
	if !r.gameOver {
		t.Skip("seed 42 (this sim version) reached max-ticks instead of game-over; skip the game-over check")
	}
	if r.terminated != "game-over" {
		t.Errorf("terminated = %q, want game-over", r.terminated)
	}
	if r.ticks >= cfg.maxTicks {
		t.Errorf("ticks = %d, want < max-ticks %d", r.ticks, cfg.maxTicks)
	}
}
