// episode.go — Story 11 T3: the headless episode loop (Go side, schema v1).
//
// Per STORY_11_PROTOCOL.md (frozen seam) §5 (episode lifecycle):
//
//   - Farm starts an episode with (seed, params); the sim runs headless.
//   - Every K=actTicks=5 ticks the encoder emits an observation; the trainer
//     returns actions at the next decision point.
//   - Episode ends: horizon reached (N=1000) -> outcome=horizon; the city is
//     destroyed -> outcome=lost.
//
// In this file the "trainer" is the PolicyFn callback: it receives the fresh
// observation of the pre-tick state (state after tick t-1) at each decision
// point and returns the Action for tick t. The returned action is applied via
// the sim's own Step; the sim remains the sole authority on legality (a
// silent no-op stays). An out-of-range action cmd is normalized to skip —
// the policy may never send one, but RunEpisode stays deterministic anyway.
// A nil policy behaves as the skip policy (documented: no-op episodes).
package game

import (
	"citiesandzombies/contract"
)

// DefaultHorizonTicks is the protocol's default horizon (N=1000 ticks).
const DefaultHorizonTicks = 1000

// DefaultActInterval is the protocol's fixed decision interval (K=5 ticks).
const DefaultActInterval = 5

// OutcomeHorizon is the outcome string when the horizon is reached.
const OutcomeHorizon = "horizon"

// OutcomeLost is the outcome string when the city is destroyed.
const OutcomeLost = "lost"

// PolicyFn maps one observation (the state after tick t-1) to the action to
// apply at tick t. The callback MUST be a pure, deterministic function of the
// observation — RunEpisode has no other randomness source.
type PolicyFn func(observation Observation) Action

// EpisodeParams describes one headless episode.
type EpisodeParams struct {
	// Seed is the sim seed (per-World seeded rng; deterministic per call).
	Seed int64
	// HorizonTicks is the episode horizon in ticks; <= 0 selects the default.
	HorizonTicks int64
	// ActInterval is the ticks-between-decisions interval; <= 0 selects the
	// default. Decisions happen at ticks divisible by ActInterval.
	ActInterval int64
	// Configure, when non-nil, is applied to the freshly-built world after
	// construction and before any tick runs (per-episode curriculum knobs:
	// SetWaveGrowth, SetWaveInterval, SetScoreWeight, DisableWaves, ...).
	// It must be a pure, deterministic function of the world — RunEpisode
	// does not inspect or hash it.
	Configure func(*World)
}

// EpisodeOutcome is the summary of a finished episode. It carries the
// final snapshot's HUD fields plus the digest — no raw snapshots or
// observations are retained (the internal ping-pong buffers would otherwise
// be aliased across ticks).
type EpisodeOutcome struct {
	// Ticks is the number of ticks elapsed (for outcome=lost, the tick at
	// which the city was destroyed).
	Ticks int64
	// Outcome is OutcomeHorizon or OutcomeLost.
	Outcome string
	// Score is the final score (the Story 8 formula, per the HUD).
	Score int64
	// Wave is the final wave count.
	Wave int64
	// AliveZombies is the final zombie count.
	AliveZombies int64
	// Kills is the final kill count.
	Kills int64
	// Resources is the final kill-bounty pool.
	Resources int64
	// CityHP is the final city HP pool.
	CityHP int64
	// GameOver is true when the city pool has hit zero.
	GameOver bool
	// SchemaVersion is the observation schema version in effect.
	SchemaVersion int
	// Digest is the canonical sha256 chain over the episode: the initial
	// snapshot plus one fold per post-tick snapshot, exactly the canonical
	// digest Story 9 pins for replay validation. Same seed + same policy +
	// same tick count produces an identical digest.
	Digest string
}

// RunEpisode runs one headless episode and returns its outcome.
//
// Semantics:
//   - Ticks 1..HorizonTicks. At tick t where t % ActInterval == 0 (5, 10, ...)
//     the observation of the pre-tick state (state after tick t-1) is encoded
//     and handed to the policy; the returned action is applied at tick t.
//   - All ticks advance the sim (non-decision ticks step with no commands).
//   - The episode ends early with outcome=lost as soon as the city pool
//     hits zero (the sim latches GameOver; the episode returns at that tick).
//   - Otherwise it ends with outcome=horizon at tick == HorizonTicks.
//   - The digest is the canonical sha256 chain (game/statehash.go) folded
//     over the initial state and every post-tick snapshot, so any divergence
//     in the trajectory changes the digest.
//
// RunEpisode never retains snapshots or observations, allocates only fresh
// Observation buffers per decision point (safe to retain by the caller),
// and introduces no randomness or I/O of its own.
func RunEpisode(params EpisodeParams, policy PolicyFn) EpisodeOutcome {
	if params.HorizonTicks <= 0 {
		params.HorizonTicks = DefaultHorizonTicks
	}
	if params.ActInterval <= 0 {
		params.ActInterval = DefaultActInterval
	}

	w := NewGame(params.Seed)
	if params.Configure != nil {
		params.Configure(w)
	}

	digest := NewStateHasher(Width, Height)
	digest.Add(0, w.Snapshot())

	var last contract.WorldSnapshot
	for tick := int64(1); tick <= params.HorizonTicks; tick++ {
		if tick%params.ActInterval == 0 {
			// Pre-tick state -> observation -> action -> commands.
			obs := EncodeObservation(w.Snapshot())
			action := Action{Cmd: ActionSkip}
			if policy != nil {
				action = policy(obs)
			}
			if action.Cmd >= ActionCount {
				action = Action{Cmd: ActionSkip}
			}
			last = w.Step(action.Commands())
		} else {
			last = w.Step(nil)
		}
		digest.Add(tick, last)
		if last.GameOver {
			return EpisodeOutcome{
				Ticks:         tick,
				Outcome:       OutcomeLost,
				Score:         last.Score,
				Wave:          last.Wave,
				AliveZombies:  last.AliveZombies,
				Kills:         last.Kills,
				Resources:     last.Resources,
				CityHP:        last.CityHP,
				GameOver:      true,
				SchemaVersion: ObsSchemaVersion,
				Digest:        digest.Hex(),
			}
		}
	}

	return EpisodeOutcome{
		Ticks:         params.HorizonTicks,
		Outcome:       OutcomeHorizon,
		Score:         last.Score,
		Wave:          last.Wave,
		AliveZombies:  last.AliveZombies,
		Kills:         last.Kills,
		Resources:     last.Resources,
		CityHP:        last.CityHP,
		GameOver:      last.GameOver,
		SchemaVersion: ObsSchemaVersion,
		Digest:        digest.Hex(),
	}
}
