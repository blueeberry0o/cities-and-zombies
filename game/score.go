// score.go — Story 8: the score formula and endless-loop support.
//
// Formula (documented derivation; every value is tuning material — see the
// derivation notes below. The user is away, so these are sim-number-derived
// defaults, NOT playtest-validated):
//
//	Score = floor(ScoreWeight * (ScorePerWave*wavesSurvived + ScorePerKill*kills + ScoreAliveBonus*citiesAlive))
//
// where
//   - wavesSurvived = w.waves.wave — the number of waves FIRED so far
//     (Story 4's original Score; the Story 8 formula keeps it as the
//     dominant term). v1 has no win state, so waves only increase.
//   - kills = w.kills — zombie deaths through both combat paths (unit
//     auto-defend and tower auto-fire, both via the killZombie hook).
//   - citiesAlive = 1 while the single v1 city has HP > 0 else 0. Multi-
//     city expansion replaces this with a count of living cities.
//   - ScoreWeight (default 1.0) is the single tunable multiplier for the
//     whole formula (like WaveGrowth tunes wave size — the CLI flag is
//     the client half's job; see cmd/client for the -wavegrowth pattern).
//
// Constant derivation from sim numbers (default growth waves.go: Wave N
// spawns 1 + floor(1.2^(N-1)) zombies — Wave 1 = 2, Wave 5 = 3, Wave 10 =
// 6, Wave 20 = 32, Wave 30 = 198; cumulative spawns through wave 10 = 32,
// through wave 20 = 197 — see economy.go):
//
//   - ScorePerWave = 100: the dominant survival signal, deliberately
//     comparable to ~10 kills' value. A full-efficiency run through
//     wave 10 kills ~32 zombies (~320 kill points at 10/kill, ~1/3 of
//     the wave weight); "how many waves did you survive" stays the
//     primary number, matching the current Story 4 behavior's feel.
//   - ScorePerKill = 10: mirrors KillBounty = 10 (economy.go) — one kill
//     earns one bounty worth of score, so the economy and the score stay
//     in the same units. At ~197 lifetime kills (deep run, default
//     growth) a perfect run accrues ~1970 kill points vs 2000 wave
//     points — the two components stay within ~1:1 at the end of a strong
//     run, so efficiency stays meaningful without swamping survival.
//   - ScoreAliveBonus = 250: ~2.5 waves' worth; the "kept the city
//     standing" reward — meaningful but not dominant.
//
// Known semantics (documented, not hidden): the alive bonus is a LIVE
// term. A fresh run publishes Score = ScoreAliveBonus (the alive floor,
// 250 at the default weight) and the bonus LAPSES on the game-over tick —
// the score drops by ScoreAliveBonus exactly when the city falls. This is
// the honest literal reading of "cities alive": the alternative — a
// cliff-free formula — needs a terminal-state concept the snapshot does
// not carry. Flagged to the lead for a ruling.
//
// Determinism: Score is a pure function of ordered sim state (the wave
// counter, the kill counter, the city HP pool) — no map iteration, no
// time-of-day, no randomness. Same run -> same Score at every tick. The
// state hash (statehash.go) needs NO change: Score was already an int64
// field in the chain (Story 7 note); only its meaning changed.
//
// Endless loop: restart is the client half's mechanic (Story 4: any key
// on the game-over screen -> a fresh game.NewGame(seed), same seed).
// That resets Score by construction — the fresh world's waves/kills are
// 0 and the city is alive (the floor). Nothing sim-side needs changing;
// score_test.go pins the baseline.
package game

import "math"

// ScorePerWave is the score granted per wave survived (dominant
// survival signal; see derivation above).
const ScorePerWave int64 = 100

// ScorePerKill is the score granted per zombie killed (one kill's worth
// of score == one kill's worth of resources, KillBounty = 10).
const ScorePerKill int64 = 10

// ScoreAliveBonus is the bonus granted while the (single, v1) city is
// alive. See the "Known semantics" note above: it is live and lapses on
// the game-over tick.
const ScoreAliveBonus int64 = 250

// ScoreWeight is the DEFAULT score-formula scale (per-World override:
// SetScoreWeight, mirroring SetWaveGrowth). Non-finite (NaN/±Inf) and
// <= 0 values clamp to 0, so the score never goes negative and a
// (degenerate) 0 disables it.
const ScoreWeight = 1.0

// SetScoreWeight overrides this World's score-formula scale (user
// request 2026-12-16 parity with SetWaveGrowth: one tunable constant per
// curve). Non-finite (NaN/±Inf) and <= 0 values clamp to 0 (lead ruling,
// Story 10 S10-SIM-001: the "score never goes negative" invariant must
// hold for ANY input — the bare `f <= 0` guard cannot see NaN, and
// SetScoreWeight(NaN) published MinInt64 via the int64(NaN) conversion).
func (w *World) SetScoreWeight(f float64) {
	if f <= 0 || math.IsNaN(f) || math.IsInf(f, 0) {
		f = 0
	}
	w.scoreWeight = f
}

// score computes the Story 8 score from this World's state. It is pure —
// same state in, same score out. The float→int64 conversion is
// SATURATING (lead ruling, Story 10 S10-SIM-001): the published score is
// always in [0, MaxInt64] — a huge finite weight (e.g. 1e300) saturates
// to MaxInt64 instead of wrapping negative through the int64 conversion.
func (w *World) score() int64 {
	alive := int64(0)
	if w.cityHP > 0 {
		alive = 1
	}
	f := w.scoreWeight * float64(ScorePerWave*w.waves.wave+ScorePerKill*w.kills+ScoreAliveBonus*alive)
	if math.IsNaN(f) || f <= 0 {
		return 0
	}
	if f >= float64(math.MaxInt64) {
		return math.MaxInt64
	}
	return int64(f)
}
