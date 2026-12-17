// batch_test.go — Story 11 T8: batch assembly + the T21 determinism test.
//
// T21: batch=64 batched observations match individual episodes. The farm drives
// a pool of fresh envs (one per slot, seed = base + slot). A fresh reference
// replays the same (seed, action sequence) via the identical policy and must
// produce byte-identical observations AND digests — through the farm loop.
package main

import (
	"path/filepath"
	"regexp"
	"testing"
	"time"

	"citiesandzombies/contract"
	"citiesandzombies/game"
)

var hex64 = regexp.MustCompile(`^[0-9a-f]{64}$`)

// referenceEnv mirrors one farm slot in isolation (fresh world + digest),
// driven by the same protocol exchange the trainer drives against the farm.
type referenceEnv struct {
	world  *game.World
	digest *game.StateHasher
	tick   int64
}

func newReference(t *testing.T, p Params) *referenceEnv {
	t.Helper()
	w := game.NewGame(p.Seed)
	w.SetWaveGrowth(p.WaveGrowth)
	w.SetWaveInterval(p.WaveInterval)
	w.SetScoreWeight(p.ScoreWeight)
	w.SetNumUnits(p.NumUnits)
	d := game.NewStateHasher(game.Width, game.Height)
	d.Add(0, w.Snapshot())
	return &referenceEnv{world: w, digest: d, tick: 0}
}

// catchUpTo nil-steps the reference to the given tick (no decisions in between:
// the same protocol exchange applies the decisions outside catch-up).
func (r *referenceEnv) catchUpTo(tick int64) {
	for r.tick < tick {
		snap := r.world.Step(nil)
		r.tick++
		r.digest.Add(r.tick, snap)
	}
}

// applyDecision steps the reference once with the given action (the decision tick).
func (r *referenceEnv) applyDecision(action game.Action) {
	snap := r.world.Step(action.Commands())
	r.tick++
	r.digest.Add(r.tick, snap)
}

func planesEqual(a, b []float32) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func scalarsEqual(a, b []float32) bool { return planesEqual(a, b) }

func TestBatchMatchesIndividualEpisodes(t *testing.T) {
	cfg := testConfig(64, 15) // horizon 15 so episodes end inside the test window
	ring, err := openRing(filepath.Join(t.TempDir(), "ring.bin"), 2*cfg.batch)
	if err != nil {
		t.Fatalf("openRing: %v", err)
	}
	defer ring.close()
	f := newFarm(cfg, ring)
	io := newCaptureIO()
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = f.run(io)
	}()
	defer func() {
		io.close()
		<-done
	}()

	policy := func(obs game.Observation) game.Action {
		return game.Action{Cmd: game.ActionMoveTo, Target: contract.Vec2{X: 100, Y: 75}}
	}

	refs := make(map[int]*referenceEnv)

	for batchNum := 0; batchNum < 3; batchNum++ {
		b := waitBatch(t, io, batchNum+1)
		if len(b.EnvIDs) != 64 {
			t.Fatalf("batch %d env count = %d, want 64", batchNum, len(b.EnvIDs))
		}
		if len(b.SlotIndices) != 64 {
			t.Fatalf("batch %d slot count = %d, want 64", batchNum, len(b.SlotIndices))
		}
		if b.SchemaVersion != game.ObsSchemaVersion {
			t.Fatalf("batch %d schema_version = %d, want %d", batchNum, b.SchemaVersion, game.ObsSchemaVersion)
		}
		for i := 0; i < len(b.EnvIDs); i++ {
			envID := b.EnvIDs[i]
			slotIdx := b.SlotIndices[i]
			farmTick := f.pool[envID].tick
			ref := refs[envID]
			if ref == nil {
				ref = newReference(t, f.pool[envID].params)
				refs[envID] = ref
			}
			ref.catchUpTo(farmTick)
			if ref.tick != farmTick {
				t.Fatalf("slot %d: ref tick = %d, farm tick = %d", envID, ref.tick, farmTick)
			}

			planes, scalars, err := ring.readSlot(slotIdx)
			if err != nil {
				t.Fatalf("slot %d readSlot: %v", slotIdx, err)
			}
			wantObs := game.EncodeObservation(ref.world.Snapshot())
			if !planesEqual(planes, wantObs.Planes) {
				t.Fatalf("slot %d planes diverge from individual episode", envID)
			}
			if !scalarsEqual(scalars, wantObs.Scalars) {
				t.Fatalf("slot %d scalars diverge from individual episode", envID)
			}
			if ref.digest.Hex() == "" {
				t.Fatalf("slot %d reference digest is empty", envID)
			}
		}

		// Compute the same actions the trainer would (from the ring), push them
		// to the farm, and apply the identical actions to the references.
		actions := actionsFor(b, ring, policy)
		io.push(Actions{BatchSeq: int64(batchNum + 1), Actions: actions})
		for i, envID := range b.EnvIDs {
			ref := refs[envID]
			act := actionToGame(actions[i])
			ref.applyDecision(act)
		}
	}

	// Batch 2 (tick 14) applied the last decision tick (15) — every episode
	// ends with outcome=horizon. Drain the episode_end messages and assert
	// their shapes and the digest chain (== the reference's canonical chain).
	deadline := time.After(10 * time.Second)
	for len(episodeEnds(io)) < 64 {
		select {
		case <-io.notify:
		case <-deadline:
			t.Fatalf("timed out waiting for 64 episode_end messages; got %d", len(episodeEnds(io)))
		}
	}

	ends := episodeEnds(io)
	if len(ends) != 64 {
		t.Fatalf("episode_end count = %d, want 64", len(ends))
	}
	for _, e := range ends {
		if e.SchemaVersion != game.ObsSchemaVersion {
			t.Fatalf("episode_end schema_version = %d, want %d", e.SchemaVersion, game.ObsSchemaVersion)
		}
		if e.Outcome != game.OutcomeHorizon {
			t.Fatalf("episode_end outcome = %q, want %q", e.Outcome, game.OutcomeHorizon)
		}
		if e.Ticks != 15 {
			t.Fatalf("episode_end ticks = %d, want 15", e.Ticks)
		}
		if e.Seed != 42+int64(e.EnvID) {
			t.Fatalf("episode_end seed = %d, want %d", e.Seed, 42+int64(e.EnvID))
		}
		if !hex64.MatchString(e.Digest) {
			t.Fatalf("episode_end digest %q is not 64 hex chars", e.Digest)
		}
		if e.ParamsHash == "" {
			t.Fatal("episode_end params_hash is empty")
		}
		// T21/digest-chain: the farm's digest must equal the fresh reference's.
		ref := refs[e.EnvID]
		if ref == nil {
			t.Fatalf("no reference for ended slot %d", e.EnvID)
		}
		if ref.tick != 15 {
			t.Fatalf("reference tick for slot %d = %d, want 15", e.EnvID, ref.tick)
		}
		if ref.digest.Hex() != e.Digest {
			t.Fatalf("slot %d: episode_end digest %s != reference digest %s", e.EnvID, e.Digest, ref.digest.Hex())
		}
	}
}
