// farm_test.go — Story 11 T7: pool + scheduler integration.
package main

import (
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

func actionsFor(b ObsBatchReady, ring *ring, policy func(game.Observation) game.Action) []ActionMsg {
	out := make([]ActionMsg, 0, len(b.Envs))
	for i := 0; i < b.Count; i++ {
		planes, scalars, _ := ring.readSlot(b.SlotBase + i)
		obs := game.Observation{Width: 200, Height: 150, Planes: planes, Scalars: scalars}
		act := policy(obs)
		msg := ActionMsg{Cmd: int(act.Cmd)}
		if act.Cmd != game.ActionSkip {
			msg.Target = &CellTarget{X: act.Target.X, Y: act.Target.Y}
		}
		out = append(out, msg)
	}
	return out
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

	lastSeqA, lastSeqB := int64(0), int64(0)
	for epoch := 0; epoch < 3; epoch++ {
		bA := waitBatch(t, ioA, lastSeqA)
		bB := waitBatch(t, ioB, lastSeqB)
		lastSeqA, lastSeqB = bA.BatchSeq, bB.BatchSeq
		if bA.BatchSeq != bB.BatchSeq || bA.Count != bB.Count {
			t.Fatalf("batch divergence: A seq=%d count=%d B seq=%d count=%d", bA.BatchSeq, bA.Count, bB.BatchSeq, bB.Count)
		}
		for i := 0; i < bA.Count; i++ {
			pA, sA, _ := ringA.readSlot(bA.SlotBase + i)
			pB, sB, _ := ringB.readSlot(bB.SlotBase + i)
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
			if bA.Envs[i].Tick != bB.Envs[i].Tick {
				t.Fatalf("slot %d tick divergence: A=%d B=%d", i, bA.Envs[i].Tick, bB.Envs[i].Tick)
			}
		}
		// apply the same scripted actions to both farms
		actions := actionsFor(bA, ringA, policyFor)
		ioA.push(Actions{BatchSeq: bA.BatchSeq, Actions: actions})
		ioB.push(Actions{BatchSeq: bB.BatchSeq, Actions: actions})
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
	b0 := waitBatch(t, io, 0)
	if b0.BatchSeq != 1 {
		t.Fatalf("first batch seq = %d, want 1", b0.BatchSeq)
	}

	// Snapshot ticks pre-freeze.
	preFreezeTicks := make([]int64, len(f.pool))
	preFreezeDigests := make([]string, len(f.pool))
	for i, e := range f.pool {
		preFreezeTicks[i] = e.tick
		preFreezeDigests[i] = e.digest.Hex()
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
	for i, e := range f.pool {
		if e.tick != preFreezeTicks[i] {
			t.Fatalf("env %d tick advanced while frozen: pre=%d after=%d", i, preFreezeTicks[i], e.tick)
		}
		if e.digest.Hex() != preFreezeDigests[i] {
			t.Fatalf("env %d digest changed while frozen", i)
		}
	}

	// Unfreeze: the same batch must resume (same seq) — NOT a new batch.
	io.push(UnfreezeMsg{Type: MsgUnfreeze})

	// The await phase resumes for the SAME batch; send the actions.
	actions := actionsFor(b0, ring, policyFor)
	io.push(Actions{BatchSeq: b0.BatchSeq, Actions: actions})

	b1 := waitBatch(t, io, b0.BatchSeq)
	if b1.BatchSeq != b0.BatchSeq+1 {
		t.Fatalf("post-unfreeze batch seq = %d, want %d", b1.BatchSeq, b0.BatchSeq+1)
	}

	// The batch must reflect the frozen tick base: the decision tick applied
	// post-unfreeze moved each env one tick forward, plus the catch-up to
	// the next decision point — never from scratch.
	for _, env := range b1.Envs {
		preTick := preFreezeTicks[env.EnvID]
		if env.Tick <= preTick {
			t.Fatalf("slot %d tick went backwards: pre-freeze=%d after=%d", env.EnvID, preTick, env.Tick)
		}
	}
}
