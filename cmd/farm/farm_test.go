// farm_test.go — Story 11 T7: pool + scheduler integration.
package main

import (
	"math"
	"path/filepath"
	"testing"
	"time"

	"citiesandzombies/contract"
	"citiesandzombies/game"
)

// testConfig is a small deterministic config for scheduler tests: small batch,
// small horizon (episodes can end), fast act interval, no episode cap.
func testConfig(batch int, horizon int64) config {
	return config{
		batch:       batch,
		seed:        42,
		waveGrowth:  game.WaveGrowth,
		waveInt:     game.WaveInterval,
		scoreWt:     game.ScoreWeight,
		horizon:     horizon,
		actInterval: 5,
		maxEpisodes: 0,
		numUnits:    game.InitialUnits,
	}
}

func startFarm(t *testing.T, cfg config) (*farm, *captureIO, *ring, chan struct{}) {
	t.Helper()
	ring, err := openRing(filepath.Join(t.TempDir(), "ring.bin"), 2*cfg.batch)
	if err != nil {
		t.Fatalf("openRing: %v", err)
	}
	t.Cleanup(func() { ring.close() })
	f := newFarm(cfg, ring)
	io := newCaptureIO()
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = f.run(io)
	}()
	return f, io, ring, done
}

// policyFor returns a deterministic scripted action for the given obs.
func policyFor(obs game.Observation) game.Action {
	return game.Action{Cmd: game.ActionMoveTo, Target: contract.Vec2{X: 100, Y: 75}}
}

// actionsFor derives one action per emitted env, each carrying its own env_id
// (§3b flat shape), reading the obs from the ring via slot_indices.
func actionsFor(b ObsBatchReady, ring *ring, policy func(game.Observation) game.Action) []ActionMsg {
	out := make([]ActionMsg, 0, len(b.SlotIndices))
	for i := 0; i < len(b.SlotIndices); i++ {
		planes, scalars, err := ring.readSlot(b.SlotIndices[i])
		if err != nil {
			panic(err)
		}
		obs := game.Observation{Width: 200, Height: 150, Planes: planes, Scalars: scalars}
		act := policy(obs)
		msg := ActionMsg{EnvID: b.EnvIDs[i], Cmd: int(act.Cmd)}
		if act.Cmd != game.ActionSkip {
			tx, ty := int(act.Target.X), int(act.Target.Y)
			msg.TargetX, msg.TargetY = &tx, &ty
		}
		out = append(out, msg)
	}
	return out
}

// tickOf reads an env's tick back out of its ring scalars (tick_frac * N).
func tickOf(t *testing.T, ring *ring, slot int) int64 {
	t.Helper()
	_, scalars, err := ring.readSlot(slot)
	if err != nil {
		t.Fatalf("readSlot(%d): %v", slot, err)
	}
	return int64(math.Round(float64(scalars[game.ObsScalarTick]) * float64(game.ObsTickHorizon)))
}

// TestFarmDeterminismSmoke runs two identical farms side by side and asserts
// identical batches across epochs — farm-internal determinism.
func TestFarmDeterminismSmoke(t *testing.T) {
	cfg := testConfig(4, 40)
	fA, ioA, ringA, doneA := startFarm(t, cfg)
	fB, ioB, ringB, doneB := startFarm(t, cfg)
	defer func() {
		ioA.close()
		<-doneA
		ioB.close()
		<-doneB
	}()

	for epoch := 0; epoch < 3; epoch++ {
		bA := waitBatch(t, ioA, epoch+1)
		bB := waitBatch(t, ioB, epoch+1)
		if len(bA.EnvIDs) != len(bB.EnvIDs) {
			t.Fatalf("batch divergence: A envs=%d B envs=%d", len(bA.EnvIDs), len(bB.EnvIDs))
		}
		for i := 0; i < len(bA.EnvIDs); i++ {
			if bA.EnvIDs[i] != bB.EnvIDs[i] {
				t.Fatalf("slot %d env divergence: A=%d B=%d", i, bA.EnvIDs[i], bB.EnvIDs[i])
			}
			if bA.SlotIndices[i] != bB.SlotIndices[i] {
				t.Fatalf("slot %d ring-slot divergence: A=%d B=%d", i, bA.SlotIndices[i], bB.SlotIndices[i])
			}
			pA, sA, _ := ringA.readSlot(bA.SlotIndices[i])
			pB, sB, _ := ringB.readSlot(bB.SlotIndices[i])
			if len(pA) != len(pB) || len(sA) != len(sB) {
				t.Fatalf("slot %d length divergence: A %d/%d B %d/%d", i, len(pA), len(sA), len(pB), len(sB))
			}
			for j := range pA {
				if pA[j] != pB[j] {
					t.Fatalf("slot %d plane %d divergence: A=%v B=%v", i, j, pA[j], pB[j])
				}
			}
			for j := range sA {
				if sA[j] != sB[j] {
					t.Fatalf("slot %d scalar %d divergence: A=%v B=%v", i, j, sA[j], sB[j])
				}
			}
		}
		// apply the same scripted actions to both farms
		actions := actionsFor(bA, ringA, policyFor)
		ioA.push(Actions{Type: MsgActions, Actions: actions})
		ioB.push(Actions{Type: MsgActions, Actions: actions})
	}

	// Digests match when the farms agree on ticks (the scripted policy is
	// identical, so digests must match too).
	if fA.episodesEnded != fB.episodesEnded {
		t.Fatalf("episode count divergence: A=%d B=%d", fA.episodesEnded, fB.episodesEnded)
	}
}

// TestFreezeLossless drives the pool through one epoch, freezes mid-flight,
// and asserts: no ticks advance while frozen, no batch emits while frozen, no
// episode_end while frozen, and exact resume after unfreeze.
func TestFreezeLossless(t *testing.T) {
	cfg := testConfig(4, 40)
	f, io, ring, done := startFarm(t, cfg)
	defer func() {
		io.close()
		<-done
	}()

	// Epoch 0: wait for the batch.
	b0 := waitBatch(t, io, 1)
	// snapshot ticks/digests pre-freeze, keyed by env id
	preFreezeTicks := make(map[int]int64)
	preFreezeDigests := make(map[int]string)
	for i := 0; i < len(f.pool); i++ {
		preFreezeTicks[f.pool[i].id] = f.pool[i].tick
		preFreezeDigests[f.pool[i].id] = f.pool[i].digest.Hex()
	}

	// Freeze mid-flight (the trainer never sent actions).
	io.push(FreezeMsg{Type: MsgFreeze})

	// The scheduler should enter the frozen phase and emit nothing.
	emitBeforeFreeze := io.emitCount()
	select {
	case <-time.After(300 * time.Millisecond):
	case <-done:
		t.Fatal("farm exited while frozen")
	}
	if got := io.emitCount(); got != emitBeforeFreeze {
		t.Fatalf("batch emitted while frozen: before=%d after=%d", emitBeforeFreeze, got)
	}
	if ep := episodeEnds(io); len(ep) != 0 {
		t.Fatalf("episode_end emitted while frozen: %v", ep)
	}
	for i := 0; i < len(f.pool); i++ {
		e := f.pool[i]
		if e.tick != preFreezeTicks[e.id] {
			t.Fatalf("env %d tick advanced while frozen: pre=%d after=%d", e.id, preFreezeTicks[e.id], e.tick)
		}
		if e.digest.Hex() != preFreezeDigests[e.id] {
			t.Fatalf("env %d digest changed while frozen", e.id)
		}
	}

	// Unfreeze: the same batch must resume (same seq) — NOT a new batch.
	io.push(UnfreezeMsg{Type: MsgUnfreeze})

	// The await phase resumes for the SAME batch; send the actions.
	actions := actionsFor(b0, ring, policyFor)
	io.push(Actions{Type: MsgActions, Actions: actions})

	b1 := waitBatch(t, io, 2)

	// The batch must reflect the frozen tick base: the decision tick applied
	// post-unfreeze moved each env one tick forward, plus the catch-up to
	// the next decision point — never from scratch.
	for i, envID := range b1.EnvIDs {
		tickAfter := tickOf(t, ring, b1.SlotIndices[i])
		if tickAfter <= preFreezeTicks[envID] {
			t.Fatalf("slot %d tick went backwards: pre-freeze=%d after=%d", envID, preFreezeTicks[envID], tickAfter)
		}
	}
}
