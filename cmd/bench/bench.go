// bench.go — the Story 9 bench driver: one independent World per game,
// run in parallel goroutines, driven by the deterministic seeded command
// stream — game.NewCommandGen (S9-SIM's game/bench.go), a pure function of
// (seed, tick) — an optional StateHasher digest per game (-statehash; OFF
// by default so the bench measures raw sim speed), and a stats/summary report.
//
// No renderer, no input, no real-time clock in the simulation path: the
// sim is driven at full speed, and wall-clock measurement (time.Now around
// the per-game loop, and around the whole driver) exists only to measure
// throughput. One World per goroutine is the intended parallel shape:
// the game package keeps all mutable state per-World (the only package-level
// var is the read-only dirOrder), so N goroutines each holding a World are
// safe. The container is CPU-capped at 2 cores, so the numbers reported
// here are floors, not ceilings.
package main

import (
	"fmt"
	"io"
	"math"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"citiesandzombies/game"
)

// gameResult captures one game's outcome: the digest of the full tick
// chain, the actually-stepped tick count and the per-game wall time.
type gameResult struct {
	digest     string
	ticks      int64
	wall       time.Duration
	gameOver   bool
	terminated string // "game-over" | "max-ticks"
}

// runGame runs one deterministic game: a fresh World from seed, the
// deterministic command stream (game.NewCommandGen — one instance per game,
// stateless), Step in ascending tick order until the game-over latch
// or the tick cap. Ticks stopped early are honest (the digest folds only
// the ticks actually stepped). No clock touches the sim — time.Now is only
// for the throughput measurement.
func runGame(cfg config, seed int64) gameResult {
	w := game.NewGame(seed)
	w.SetWaveGrowth(cfg.waveGrowth)
	w.SetWaveInterval(cfg.waveInterval)
	w.SetScoreWeight(cfg.scoreWeight)
	stream := game.NewCommandGen(seed)
	// The state-hash fold is opt-in (user request 2026-12-17): OFF by default
	// so the bench measures raw sim speed, matching a non-debug interactive
	// session. -statehash enables per-tick folding + the DETERMINISM check.
	var sh *game.StateHasher
	if cfg.stateHash {
		sh = game.NewStateHasher(game.Width, game.Height)
	}

	start := time.Now()
	ticksStepped := int64(0)
	gameOver := false
	for tick := int64(1); tick <= cfg.maxTicks; tick++ {
		snap := w.Step(stream.Commands(tick))
		if sh != nil {
			sh.Add(snap.Tick, snap)
		}
		ticksStepped = tick
		if snap.GameOver {
			gameOver = true
			break
		}
	}
	wall := time.Since(start)

	terminated := "max-ticks"
	if gameOver {
		terminated = "game-over"
	}
	digest := ""
	if sh != nil {
		digest = sh.Hex()
	}
	return gameResult{
		digest:     digest,
		ticks:      ticksStepped, // number of ticks actually stepped
		wall:       wall,
		gameOver:   gameOver,
		terminated: terminated,
	}
}

// benchOutcome is the full result of a bench run.
type benchOutcome struct {
	cfg           config
	results       []gameResult
	totalWall     time.Duration
	avgTicks      float64
	totalTicks    int64
	stats         tpsStats
	distinct      []string
	determinismOk bool
}

// runBench runs cfg.games independent games in parallel goroutines and
// aggregates the results. Digests and per-game ticks are the deterministic
// part; wall time is the measurement.
func runBench(cfg config) benchOutcome {
	results := make([]gameResult, cfg.games)
	var wg sync.WaitGroup
	wallStart := time.Now()
	for i := 0; i < cfg.games; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			results[i] = runGame(cfg, cfg.seed+int64(i))
		}(i)
	}
	wg.Wait()
	totalWall := time.Since(wallStart)

	totalTicks := int64(0)
	perGameRates := make([]float64, cfg.games)
	for i, r := range results {
		totalTicks += r.ticks
		perGameRates[i] = perGameRate(r)
	}
	stats := computeStats(perGameRates)
	distinct := distinctDigests(digestsOf(results))

	return benchOutcome{
		cfg:           cfg,
		results:       results,
		totalWall:     totalWall,
		totalTicks:    totalTicks,
		avgTicks:      float64(totalTicks) / float64(cfg.games),
		stats:         stats,
		distinct:      distinct,
		determinismOk: !cfg.stateHash || len(distinct) == cfg.games,
	}
}

// perGameRate is one game's throughput: ticks actually stepped over the
// per-game wall time. Guards a zero wall by reporting 0 rather than +Inf.
func perGameRate(r gameResult) float64 {
	if r.wall <= 0 {
		return 0
	}
	return float64(r.ticks) / r.wall.Seconds()
}

// tpsStats is the aggregate ticks-per-second picture across games.
type tpsStats struct {
	avg float64
	min float64
	max float64
	p50 float64
	p95 float64
}

// computeStats aggregates per-game ticks/sec rates (avg, min, max,
// nearest-rank p50/p95). rates must be non-empty.
func computeStats(rates []float64) tpsStats {
	if len(rates) == 0 {
		return tpsStats{}
	}
	sorted := make([]float64, len(rates))
	copy(sorted, rates)
	sort.Float64s(sorted)
	sum := 0.0
	for _, r := range rates {
		sum += r
	}
	return tpsStats{
		avg: sum / float64(len(rates)),
		min: sorted[0],
		max: sorted[len(sorted)-1],
		p50: nearestRank(sorted, 0.5),
		p95: nearestRank(sorted, 0.95),
	}
}

// nearestRank returns the nearest-rank percentile of a sorted slice:
// rank = ceil(p * n), clamped to [1, n].
func nearestRank(sorted []float64, p float64) float64 {
	if len(sorted) == 0 {
		return 0
	}
	rank := int(math.Ceil(p * float64(len(sorted))))
	if rank < 1 {
		rank = 1
	}
	if rank > len(sorted) {
		rank = len(sorted)
	}
	return sorted[rank-1]
}

// digestsOf extracts the per-game digests.
func digestsOf(results []gameResult) []string {
	out := make([]string, len(results))
	for i, r := range results {
		out[i] = r.digest
	}
	return out
}

// distinctDigests returns the sorted set of unique digests across the run.
func distinctDigests(digests []string) []string {
	seen := make(map[string]bool, len(digests))
	var out []string
	for _, d := range digests {
		if !seen[d] {
			seen[d] = true
			out = append(out, d)
		}
	}
	sort.Strings(out)
	return out
}

// summarize prints the human-readable report to w. The machine-readable
// summary line is emitted last, alone on its own line, so a future CI check
// can grep for it (format: "bench-summary key=value ...").
func (o benchOutcome) summarize(w io.Writer) {
	cfg := o.cfg
	fmt.Fprintf(w, "Story 9 bench — %d games (seed %d, wave growth %.4g, wave interval %d, score weight %.4g, max ticks %d, statehash %t)\n",
		cfg.games, cfg.seed, cfg.waveGrowth, cfg.waveInterval, cfg.scoreWeight, cfg.maxTicks, cfg.stateHash)
	for i, r := range o.results {
		rate := perGameRate(r)
		fmt.Fprintf(w, "  game %3d: ticks=%-4d wall=%-10s tps=%-9s terminated=%s digest=%s\n",
			i, r.ticks, r.wall.Round(time.Millisecond), formatTicksPerSec(rate), r.terminated, truncateDigest(r.digest))
	}
	fmt.Fprintf(w, "\ntotal wall time: %s  (avg ticks per game: %.1f; total ticks: %d)\n",
		o.totalWall.Round(time.Millisecond), o.avgTicks, o.totalTicks)
	fmt.Fprintf(w, "ticks/sec across games: avg=%s min=%s max=%s p50=%s p95=%s\n",
		formatTicksPerSec(o.stats.avg), formatTicksPerSec(o.stats.min), formatTicksPerSec(o.stats.max), formatTicksPerSec(o.stats.p50), formatTicksPerSec(o.stats.p95))
	fmt.Fprintf(w, "global throughput: %s tps (total ticks / total wall)\n", formatTicksPerSec(float64(o.totalTicks)/o.totalWall.Seconds()))

	if !o.cfg.stateHash {
		fmt.Fprintf(w, "\nDETERMINISM: SKIP (statehash off — digests not folded; pass -statehash to enable)\n")
	} else {
		fmt.Fprintf(w, "\nDETERMINISM: %s (%d distinct digests across %d games)\n",
			passFail(o.determinismOk), len(o.distinct), len(o.results))
	}
	if !o.determinismOk {
		shown := 0
		for _, d := range o.distinct {
			if shown >= 10 {
				fmt.Fprintf(w, "  ... and %d more distinct digests\n", len(o.distinct)-10)
				break
			}
			fmt.Fprintf(w, "  distinct digest: %s\n", d)
			shown++
		}
	}
	fmt.Fprint(w, o.summaryLine())
}

// summaryLine is the machine-readable stable line, printed last and alone.
func (o benchOutcome) summaryLine() string {
	digest := ""
	if len(o.results) > 0 {
		digest = o.results[0].digest
	}
	var b strings.Builder
	b.WriteString("bench-summary")
	fmt.Fprintf(&b, " games=%d seed=%d", o.cfg.games, o.cfg.seed)
	fmt.Fprintf(&b, " avg-tps=%s min-tps=%s max-tps=%s p50-tps=%s p95-tps=%s",
		formatTicksPerSec(o.stats.avg), formatTicksPerSec(o.stats.min), formatTicksPerSec(o.stats.max),
		formatTicksPerSec(o.stats.p50), formatTicksPerSec(o.stats.p95))
	fmt.Fprintf(&b, " total-ticks=%d total-wall-seconds=%.6f", o.totalTicks, o.totalWall.Seconds())
	detValue := passFailLower(o.determinismOk)
	distinctCount := len(o.distinct)
	if !o.cfg.stateHash {
		detValue = "off"
		distinctCount = 0
	}
	fmt.Fprintf(&b, " determinism=%s distinct-digests=%d digest=%s\n",
		detValue, distinctCount, digest)
	return b.String()
}

func passFail(ok bool) string {
	if ok {
		return "PASS"
	}
	return "FAIL"
}

func passFailLower(ok bool) string {
	if ok {
		return "pass"
	}
	return "fail"
}

func formatTicksPerSec(v float64) string {
	return strconv.FormatFloat(v, 'f', 1, 64)
}

func truncateDigest(d string) string {
	if len(d) <= 12 {
		return d
	}
	return d[:12] + "…"
}
