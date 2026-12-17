// episode_test.go — Story 11 T3: headless episode loop tests.
package game

import (
	"testing"

	"citiesandzombies/contract"
)

// scriptedPolicy is a deterministic, pure policy: it always moves the unit
// group to a fixed cell. It is used wherever a real policy would be needed.
func scriptedPolicy(obs Observation) Action {
	return Action{Cmd: ActionMoveTo, Target: contract.Vec2{X: 100, Y: 75}}
}

func TestRunEpisodeHorizon(t *testing.T) {
	outcome := RunEpisode(EpisodeParams{
		Seed:         42,
		HorizonTicks: 100,
		ActInterval:  5,
	}, scriptedPolicy)

	if outcome.Outcome != OutcomeHorizon {
		t.Fatalf("outcome = %q, want %q", outcome.Outcome, OutcomeHorizon)
	}
	if outcome.Ticks != 100 {
		t.Fatalf("ticks = %d, want 100", outcome.Ticks)
	}
	if outcome.GameOver {
		t.Fatalf("GameOver = true at horizon")
	}
	if outcome.SchemaVersion != ObsSchemaVersion {
		t.Fatalf("schema version = %d, want %d", outcome.SchemaVersion, ObsSchemaVersion)
	}
	if len(outcome.Digest) != 64 {
		t.Fatalf("digest length = %d, want 64 hex chars", len(outcome.Digest))
	}
	if outcome.CityHP <= 0 {
		t.Fatalf("city HP = %d, want > 0 at horizon (world should have survived)", outcome.CityHP)
	}
}

func TestRunEpisodeDeterministic(t *testing.T) {
	params := EpisodeParams{
		Seed:         123,
		HorizonTicks: 200,
		ActInterval:  10,
	}
	a := RunEpisode(params, scriptedPolicy)
	b := RunEpisode(params, scriptedPolicy)

	if a.Digest != b.Digest {
		t.Fatalf("same seed+actions diverged: digestA=%s digestB=%s", a.Digest, b.Digest)
	}
	if a.Outcome != b.Outcome {
		t.Fatalf("outcome mismatch: %q vs %q", a.Outcome, b.Outcome)
	}
	if a.Ticks != b.Ticks {
		t.Fatalf("ticks mismatch: %d vs %d", a.Ticks, b.Ticks)
	}
	if a.Score != b.Score || a.Wave != b.Wave || a.Kills != b.Kills || a.Resources != b.Resources {
		t.Fatalf("HUD mismatch: (%d %d %d %d) vs (%d %d %d %d)",
			a.Score, a.Wave, a.Kills, a.Resources,
			b.Score, b.Wave, b.Kills, b.Resources)
	}
}

func TestRunEpisodeDifferentSeedsDiverge(t *testing.T) {
	params := EpisodeParams{HorizonTicks: 100, ActInterval: 10}
	a := RunEpisode(EpisodeParams{Seed: 1, HorizonTicks: params.HorizonTicks, ActInterval: params.ActInterval}, scriptedPolicy)
	b := RunEpisode(EpisodeParams{Seed: 99, HorizonTicks: params.HorizonTicks, ActInterval: params.ActInterval}, scriptedPolicy)

	if a.Digest == b.Digest {
		t.Fatalf("different seeds produced identical digests: %s", a.Digest)
	}
}

func TestRunEpisodeDecisionCadence(t *testing.T) {
	count := 0
	policy := func(obs Observation) Action {
		count++
		return Action{Cmd: ActionSkip}
	}
	outcome := RunEpisode(EpisodeParams{
		Seed:         7,
		HorizonTicks: 100,
		ActInterval:  10,
	}, policy)
	// 100 ticks / actInterval 10 -> decisions at ticks 10,20,...,100 => 10 calls.
	if count != 10 {
		t.Fatalf("policy called %d times, want 10", count)
	}
	if outcome.Ticks != 100 {
		t.Fatalf("ticks = %d, want 100", outcome.Ticks)
	}
}

func TestRunEpisodeDefaults(t *testing.T) {
	outcome := RunEpisode(EpisodeParams{
		Seed: 55,
		// HorizonTicks/ActInterval left zero -> defaults.
	}, nil)
	// Default horizon is 1000 ticks even though we pass zero — but that's a
	// long run for a test; the horizon field itself must NOT be zero and the
	// digest must be well-formed. (A full-length default run is covered by
	// the determinism suite; here we only assert the plumbing.)
	if outcome.Ticks <= 0 {
		t.Fatalf("ticks = %d, want > 0 (default horizon)", outcome.Ticks)
	}
	if outcome.Outcome != OutcomeHorizon && outcome.Outcome != OutcomeLost {
		t.Fatalf("outcome = %q, want horizon or lost", outcome.Outcome)
	}
	if len(outcome.Digest) != 64 {
		t.Fatalf("digest length = %d, want 64", len(outcome.Digest))
	}
}

func TestRunEpisodeNilPolicySkip(t *testing.T) {
	outcome := RunEpisode(EpisodeParams{
		Seed:         42,
		HorizonTicks: 120,
		ActInterval:  5,
	}, nil)
	// A nil policy is a no-op episode: no commands, no decisions, sim still
	// runs. First wave fires at tick 100 by default, so at horizon 120 the
	// world is live with alive zombies.
	if outcome.Outcome != OutcomeHorizon {
		t.Fatalf("outcome = %q, want horizon", outcome.Outcome)
	}
	if outcome.Ticks != 120 {
		t.Fatalf("ticks = %d, want 120", outcome.Ticks)
	}
	if outcome.AliveZombies <= 0 {
		t.Fatalf("alive zombies = %d, want > 0 (wave 1 must have spawned at tick 100)", outcome.AliveZombies)
	}
}

func TestRunEpisodeLost(t *testing.T) {
	// Configure disables units (nothing kills zombies) so the city falls.
	outcome := RunEpisode(EpisodeParams{
		Seed:         11,
		HorizonTicks: 1000,
		ActInterval:  5,
		Configure:    func(w *World) { w.DisableUnits() },
	}, scriptedPolicy)

	if outcome.Outcome != OutcomeLost {
		t.Fatalf("outcome = %q, want lost (city should fall with units disabled)", outcome.Outcome)
	}
	if !outcome.GameOver {
		t.Fatalf("GameOver = false on lost outcome")
	}
	if outcome.CityHP != 0 {
		t.Fatalf("city HP = %d, want 0 on lost", outcome.CityHP)
	}
	if outcome.Ticks >= 1000 {
		t.Fatalf("ticks = %d, want < 1000 (lost before horizon)", outcome.Ticks)
	}
	if len(outcome.Digest) != 64 {
		t.Fatalf("digest length = %d, want 64", len(outcome.Digest))
	}
}

func TestRunEpisodeOutOfRangeCmdNormalizesToSkip(t *testing.T) {
	policy := func(obs Observation) Action {
		return Action{Cmd: ActionType(200), Target: contract.Vec2{X: 1, Y: 1}}
	}
	outcome := RunEpisode(EpisodeParams{
		Seed:         42,
		HorizonTicks: 15,
		ActInterval:  5,
	}, policy)
	// Out-of-range cmds normalize to skip: still completes and survives.
	if outcome.Outcome != OutcomeHorizon {
		t.Fatalf("outcome = %q, want horizon", outcome.Outcome)
	}
	if len(outcome.Digest) != 64 {
		t.Fatalf("digest length = %d, want 64", len(outcome.Digest))
	}
}

func TestRunEpisodeObsPerDecisionFresh(t *testing.T) {
	// The episode must encode a FRESH Observation per decision point and hand
	// the policy a retained copy, never a shared buffer: observations retained
	// across calls must each carry their own decision-time state. If the loop
	// secretly reused one buffer, all retained observations would alias the
	// same slice and repeat the LAST tick scalar instead of an increasing one.
	var retained []Observation
	policy := func(obs Observation) Action {
		retained = append(retained, obs)
		return Action{Cmd: ActionSkip}
	}
	RunEpisode(EpisodeParams{
		Seed:         42,
		HorizonTicks: 15,
		ActInterval:  5,
	}, policy)
	if len(retained) != 3 {
		t.Fatalf("policy called %d times, want 3 (ticks 5, 10, 15)", len(retained))
	}
	last := float32(-1.0)
	for i, o := range retained {
		if o.Scalars[ObsScalarTick] <= last {
			t.Errorf("observation %d stale: tick scalar %f <= previous decision %f",
				i, o.Scalars[ObsScalarTick], last)
		}
		last = o.Scalars[ObsScalarTick]
		if len(o.Planes) != ObsPlaneCount*Width*Height {
			t.Errorf("observation %d planes len = %d, want %d",
				i, len(o.Planes), ObsPlaneCount*Width*Height)
		}
		if len(o.Scalars) != ObsScalarCount {
			t.Errorf("observation %d scalars len = %d, want %d", i, len(o.Scalars), ObsScalarCount)
		}
	}
}
