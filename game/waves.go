package game

import (
	"math"
)

// Story 2: wave scheduler. Waves are purely time-driven: Wave N fires when
// World.tick first reaches WaveInterval*N, i.e. Wave N lands exactly at
// tick 100*N (Wave 1 at tick 100, the first 10-second mark at 10 tps).
//
// Snapshot-mutation strategy: COPY-ON-PUBLISH. The contract requires a
// published WorldSnapshot to never be mutated after publishing. Zombies live
// in the static cell layer (Cells[y*Width+x].Kind == KindZombie) AND as
// EntityView entries (Kind KindZombie), so the grid buffer mutates on wave
// ticks. Step therefore deep-copies the cell buffer only on the tick a wave
// fires (every 100 ticks); on all other ticks the snapshot aliases the
// internal buffer as before. This keeps the Story 3 hot loop (1k zombies
// moving per tick) allocation-free: copying once per wave is negligible next
// to per-tick work, and the aliasing snapshots in between are safe because
// zombies are static in Story 2 (they only appear, never move).

// WaveInterval is the number of ticks between waves. At 10 tps this is the
// 10 seconds of STORY 2 ("growing waves every 10 seconds"). Wave N lands on
// tick WaveInterval * N, so Wave 1 lands at tick 100.
const WaveInterval int64 = 100

// SetWaveInterval overrides this World's ticks-between-waves (user request
// 2026-12-16: a startup argument; values <= 0 clamp to 1 so waves keep
// firing). The next wave tick is recomputed from the waves fired so far.
func (w *World) SetWaveInterval(n int64) {
	if n < 1 {
		n = 1
	}
	w.waveInterval = n
	w.waves.nextWaveTick = w.waves.wave * w.waveInterval
	if w.waves.wave == 0 {
		w.waves.nextWaveTick = w.waveInterval
	}
}

// WaveGrowth is the DEFAULT wave-size growth base (Story 8 criterion:
// "difficulty curve is tunable via a single constant"). Wave N spawns
// 1 + floor(WaveGrowth^(N-1)) zombies — an EXPONENTIAL curve (user request
// 2026-12-16: switch the growth function to exponential; default base 1.2,
// per-user choice). Per-World override: SetWaveGrowth.
const WaveGrowth = 1.2

// WaveCount is the number of zombies Wave N spawns at the DEFAULT growth:
// 1 + floor(WaveGrowth^(N-1)) — exponential in the wave number (user request
// 2026-12-16). The epsilon keeps float representation error from drifting the
// floor at integral powers.
func WaveCount(n int64) int {
	return 1 + wavePow(WaveGrowth, n)
}

// wavePow is the exponential wave-size term floor(b^(N-1)) with guards:
// NaN/Inf and absurd magnitudes clamp to a finite cap so a huge base cannot
// overflow the int conversion or hang the spawn loop.
func wavePow(b float64, n int64) int {
	p := math.Pow(b, float64(n-1))
	if math.IsNaN(p) || math.IsInf(p, 0) || p > 1e12 {
		p = 1e12
	}
	return int(math.Floor(p) + 1e-9)
}

// WaveCount returns the number of zombies Wave N spawns at this World's
// growth base: 1 + floor(w.waveGrowth^(N-1)) — exponential (user request
// 2026-12-16).
func (w *World) WaveCount(n int64) int {
	return 1 + wavePow(w.waveGrowth, n)
}

// SetWaveGrowth overrides this World's wave-size growth base (user request
// 2026-12-16: float argument, default WaveGrowth = 1.2). Values <= 0 are
// clamped to a tiny positive so waves never vanish entirely.
func (w *World) SetWaveGrowth(f float64) {
	if f <= 0 {
		f = 1e-9
	}
	w.waveGrowth = f
}

// waveScheduler owns the wave clock and the wave-derived snapshot HUD
// fields. All randomness flows through World's seeded rng, so identical
// seeds produce identical spawn sequences.
type waveScheduler struct {
	// wave is the number of waves fired so far (0 before tick 100).
	wave int64
	// nextWaveTick is the tick at which the next wave fires; Wave 1 fires
	// at WaveInterval.
	nextWaveTick int64
	// aliveZombies counts zombie cells stamped so far. Story 2 has no
	// combat, so zombies accumulate until later stories kill them.
	aliveZombies int64
}

// fire runs due waves and returns whether the cell buffer changed (caller
// must copy-on-publish when true). Spawns of one wave are processed in a
// defined order (index order) using only the seeded World rng.
func (s *waveScheduler) fire(tick int64, w *World) bool {
	if tick < s.nextWaveTick {
		return false
	}
	// tick == WaveInterval*N for exactly one N per wave; fire one wave per
	// due tick (waves are strictly 100 ticks apart by construction).
	s.wave++
	n := w.WaveCount(s.wave)
	for i := 0; i < n; i++ {
		x, y := w.edgeCell()
		w.addZombie(x, y)
	}
	// aliveZombies is maintained by addZombie (single source of truth).
	s.nextWaveTick += w.waveInterval
	return true
}

// due reports whether the next wave fires at this tick. Step checks due()
// BEFORE stamping so the copy-on-publish buffer swap happens first and
// previously published snapshots keep referencing a buffer that is never
// written again.
func (s *waveScheduler) due(tick int64) bool {
	return tick >= s.nextWaveTick
}

// edgeCell picks one random cell on the grid border (any of the four edges)
// using World's seeded rng. Order of rng consumption: which edge, then the
// position along it — deterministic for a given seed.
func (w *World) edgeCell() (x, y int) {
	switch w.rng.Intn(4) {
	case 0: // top edge
		return w.rng.Intn(Width), 0
	case 1: // bottom edge
		return w.rng.Intn(Width), Height - 1
	case 2: // left edge
		return 0, w.rng.Intn(Height)
	default: // right edge
		return Width - 1, w.rng.Intn(Height)
	}
}
