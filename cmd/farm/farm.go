// farm.go — Story 11 T7/T8: the environment pool and the synchronous scheduler.
//
// Architecture (single goroutine owning all game state; the only concurrent
// piece is the stdio reader goroutine in main.go):
//
//   - a fixed pool of `batch` worker slots, each running one episode
//     (seed base + episodeSeq, horizon/act-interval/knobs from config);
//   - envs are stepped in lockstep: between batches the pool advances one tick
//     at a time (nil commands, no decisions) until every active env sits at a
//     decision point (next tick is a multiple of actInterval);
//   - at each decision point, one obs_batch_ready is emitted (the trainer reads
//     the ring slots and replies with one actions message, index-aligned);
//   - actions apply as one decision-tick per env; episodes that end (lost or
//     horizon) emit episode_end;
//   - dead slots are refilled lazily at the top of the loop with fresh episodes
//     (fresh seeds), keeping the pool at batch size;
//   - freeze halts all advancement (checked at the top of the loop and as a
//     non-blocking peek in the catch-up phase): while frozen, ticks never
//     advance, episode_end never fires, and no state is lost (the sim is
//     pure and tick-driven) — resume is exact.
//
// The scheduler is deterministic: the same (seed, action sequence) always
// produces identical observations and digests (T21 test, batch_test.go).
package main

import (
	"errors"
	"fmt"
	stdio "io"

	"citiesandzombies/contract"
	"citiesandzombies/game"
)

// farmIO is the control-plane transport between the scheduler and the outside
// world (the stdio reader goroutine + the trainer, in production). Tests drive
// the scheduler with a captureIO instead.
//
// Emit publishes one message (the scheduler never blocks here). WaitMessage
// blocks for the next control-plane message; ok=false means the trainer closed
// stdin (clean shutdown). PeekMessage is non-blocking: (nil, false, nil) when
// no message is buffered; otherwise the buffered message is consumed and
// (msg, true, nil) is returned. (nil, false, io.EOF) means the trainer
// channel closed.
type farmIO interface {
	Emit(msg any) error
	WaitMessage() (any, bool)
	PeekMessage() (any, bool, error)
}

// envState is one worker's live episode.
type envState struct {
	id     int
	params Params
	epSeq  int64
	world  *game.World
	digest *game.StateHasher
	tick   int64
	active bool
}

// pendingBatch is a stashed actions message waiting for the freeze gate to
// open (e.g., actions that arrived while the farm was frozen). It is applied
// exactly once, after unfreeze.
type pendingBatch struct {
	seq     int64
	actions []ActionMsg
}

// farm is the environment pool + synchronous scheduler.
type farm struct {
	cfg           config
	ring          *ring
	pool          []*envState
	nextEp        int64
	gate          *freezeGate
	batchSeq      int64
	inFlight      bool
	awaitedSeq    int64
	batchActive   []*envState
	pending       *pendingBatch
	shutdown      bool
	episodesEnded int64
}

// newEnv builds one worker for the given slot: a fresh world with the
// per-episode knobs applied pre-tick, and the canonical digest folding the
// initial snapshot (mirrors game.RunEpisode exactly).
func newEnv(id int, p Params, epSeq int64) *envState {
	w := game.NewGame(p.Seed)
	w.SetWaveGrowth(p.WaveGrowth)
	w.SetWaveInterval(p.WaveInterval)
	w.SetScoreWeight(p.ScoreWeight)
	digest := game.NewStateHasher(game.Width, game.Height)
	digest.Add(0, w.Snapshot())
	return &envState{
		id:     id,
		params: p,
		epSeq:  epSeq,
		world:  w,
		digest: digest,
		tick:   0,
		active: true,
	}
}

// newFarm builds the pool. Episode seeds are derived as seed + episodeSeq.
func newFarm(cfg config, ring *ring) *farm {
	f := &farm{
		cfg:  cfg,
		ring: ring,
		gate: &freezeGate{},
		pool: make([]*envState, cfg.batch),
	}
	for i := range f.pool {
		f.pool[i] = newEnv(i, f.paramsFor(int64(i)), int64(i))
	}
	f.nextEp = int64(cfg.batch)
	return f
}

// paramsFor derives one episode's Params from the config.
func (f *farm) paramsFor(epSeq int64) Params {
	return Params{
		Seed:         f.cfg.seed + int64(epSeq),
		HorizonTicks: f.cfg.horizon,
		ActInterval:  f.cfg.actInterval,
		WaveGrowth:   f.cfg.waveGrowth,
		WaveInterval: f.cfg.waveInt,
		ScoreWeight:  f.cfg.scoreWt,
	}
}

// atDecision reports whether the env's next tick is a decision tick.
func atDecision(e *envState) bool {
	return (e.tick+1)%e.params.ActInterval == 0
}

// needsCatchUp reports whether any active env is still short of a decision point.
func (f *farm) needsCatchUp() bool {
	for _, e := range f.pool {
		if e.active && !atDecision(e) {
			return true
		}
	}
	return false
}

// stepOnce advances one env by a single non-decision tick (nil commands),
// folding the post-tick snapshot into the digest, and emits episode_end if
// the episode terminated.
func (f *farm) stepOnce(io farmIO, e *envState) {
	if !e.active {
		return
	}
	snap := e.world.Step(nil)
	e.tick++
	e.digest.Add(e.tick, snap)
	f.checkEpisodeEnd(io, e, snap)
}

// stepCatchUp advances every non-decision-point env by one non-decision tick.
func (f *farm) stepCatchUp(io farmIO) {
	for _, e := range f.pool {
		if !e.active || atDecision(e) {
			continue
		}
		f.stepOnce(io, e)
	}
}

// checkEpisodeEnd emits episode_end and marks the env dead if the episode
// terminated (lost on GameOver, or horizon reached).
func (f *farm) checkEpisodeEnd(io farmIO, e *envState, snap contract.WorldSnapshot) {
	if !e.active {
		return
	}
	outcome := ""
	switch {
	case snap.GameOver:
		outcome = game.OutcomeLost
	case e.tick >= e.params.HorizonTicks:
		outcome = game.OutcomeHorizon
	}
	if outcome == "" {
		return
	}
	e.active = false
	f.episodesEnded++
	f.emitEpisodeEnd(io, e, outcome, snap)
}

// refill replaces dead slots with fresh episodes (fresh seeds, monotonic
// episodeSeq), keeping the pool at batch size.
func (f *farm) refill() {
	for i, e := range f.pool {
		if e.active {
			continue
		}
		f.pool[i] = newEnv(i, f.paramsFor(f.nextEp), f.nextEp)
		f.nextEp++
	}
}

// activePool returns the active envs in slot order.
func (f *farm) activePool() []*envState {
	out := make([]*envState, 0, len(f.pool))
	for _, e := range f.pool {
		if e.active {
			out = append(out, e)
		}
	}
	return out
}

// emitBatch writes the obs of every active env to the ring and emits
// obs_batch_ready. The ring base double-buffers 0 / batch by batchSeq.
func (f *farm) emitBatch(io farmIO) error {
	active := f.activePool()
	if len(active) == 0 {
		return fmt.Errorf("farm: no active envs at batch emission")
	}
	f.batchSeq++
	seq := f.batchSeq
	base := 0
	if seq%2 == 0 {
		base = f.cfg.batch
	}
	headers := make([]EnvHeader, 0, len(active))
	for i, e := range active {
		obs := game.EncodeObservation(e.world.Snapshot())
		if err := f.ring.writeSlot(base+i, obs.Planes, obs.Scalars); err != nil {
			return err
		}
		headers = append(headers, EnvHeader{
			EnvID:      e.id,
			EpisodeSeq: e.epSeq,
			Seed:       e.params.Seed,
			Tick:       e.tick,
			ParamsHash: e.params.hash(),
		})
	}
	if err := f.ring.flush(); err != nil {
		return err
	}
	if err := io.Emit(ObsBatchReady{
		Type:          MsgObsBatchReady,
		SchemaVersion: game.ObsSchemaVersion,
		BatchSeq:      seq,
		Count:         len(active),
		SlotBase:      base,
		SlotBytes:     SlotBytes,
		Envs:          headers,
	}); err != nil {
		return err
	}
	f.inFlight = true
	f.awaitedSeq = seq
	f.batchActive = active
	return nil
}

// applyActions applies the batch's actions as one decision tick per env.
// Index-aligned with the emitted batch; missing entries are silent skips.
func (f *farm) applyActions(io farmIO, actions []ActionMsg) {
	for i, e := range f.batchActive {
		if i >= len(actions) {
			break
		}
		act := actionToGame(actions[i])
		snap := e.world.Step(act.Commands())
		e.tick++
		e.digest.Add(e.tick, snap)
		f.checkEpisodeEnd(io, e, snap)
	}
	f.inFlight = false
	f.awaitedSeq = 0
	f.batchActive = nil
}

// applyPending applies a stashed actions message (arrived while frozen) as
// one decision tick per env.
func (f *farm) applyPending(io farmIO) {
	if f.pending == nil {
		return
	}
	pending := f.pending
	f.pending = nil
	if f.batchActive == nil {
		// defensive: no batch survives an unfreeze with pending actions
		return
	}
	for i, e := range f.batchActive {
		if i >= len(pending.actions) {
			break
		}
		act := actionToGame(pending.actions[i])
		snap := e.world.Step(act.Commands())
		e.tick++
		e.digest.Add(e.tick, snap)
		f.checkEpisodeEnd(io, e, snap)
	}
	f.inFlight = false
	f.awaitedSeq = 0
	f.batchActive = nil
}

// emitEpisodeEnd reports one terminated episode to the trainer (protocol §5).
func (f *farm) emitEpisodeEnd(io farmIO, e *envState, outcome string, snap contract.WorldSnapshot) {
	msg := EpisodeEnd{
		Type:          MsgEpisodeEnd,
		SchemaVersion: game.ObsSchemaVersion,
		EnvID:         e.id,
		EpisodeSeq:    e.epSeq,
		Seed:          e.params.Seed,
		Ticks:         e.tick,
		Score:         snap.Score,
		Outcome:       outcome,
		ParamsHash:    e.params.hash(),
		Digest:        e.digest.Hex(),
	}
	if err := io.Emit(msg); err != nil {
		fmt.Printf("farm: episode_end emit failed: %v\n", err)
	}
}

// emitShutdown sends the clean-exit signal to the trainer (best effort).
func (f *farm) emitShutdown(io farmIO, reason string) {
	_ = io.Emit(ShutdownMsg{Type: MsgShutdown, Reason: reason})
}

// maxEpisodesReached reports whether the configured episode cap was reached.
func (f *farm) maxEpisodesReached() bool {
	return f.cfg.maxEpisodes > 0 && f.episodesEnded >= f.cfg.maxEpisodes
}

// run is the main synchronous scheduler. It blocks on the control plane and
// returns on shutdown/EOF (clean exit) or on protocol errors.
func (f *farm) run(io farmIO) error {
	if err := checkSchemaVersion(); err != nil {
		return err
	}
epoch:
	for {
		// Bounded mode: exit cleanly once the configured number of episodes
		// has ended (0 = unlimited).
		if f.maxEpisodesReached() {
			f.emitShutdown(io, "max-episodes reached")
			return nil
		}

		// Phase 0: frozen — idle deterministically, never advancing ticks.
		if f.gate.Frozen() {
			m, ok := io.WaitMessage()
			if !ok {
				f.emitShutdown(io, "stdin EOF")
				return nil
			}
			switch msg := m.(type) {
			case FreezeMsg:
				// idempotent: stays frozen
			case UnfreezeMsg:
				f.gate.Unfreeze()
				if f.pending != nil {
					f.applyPending(io)
					f.pending = nil
				}
			case Actions:
				if f.inFlight && msg.BatchSeq == f.awaitedSeq {
					f.pending = &pendingBatch{seq: msg.BatchSeq, actions: msg.Actions}
				} else {
					fmt.Printf("farm: ignoring stray actions batch_seq=%d (awaiting=%d)\n", msg.BatchSeq, f.awaitedSeq)
				}
			case ShutdownMsg:
				f.emitShutdown(io, "shutdown")
				return nil
			default:
				return fmt.Errorf("protocol: unexpected message type on control plane")
			}
			continue epoch
		}

		// Refill dead slots lazily.
		if !f.inFlight {
			f.refill()

			// Catch-up: advance non-decision envs until every active env is
			// at a decision point. Freeze is observed via a non-blocking peek
			// so a freeze arriving mid-catch-up stops advancement immediately.
			for f.needsCatchUp() {
				f.stepCatchUp(io)
				m, has, err := io.PeekMessage()
				if err != nil {
					if errors.Is(err, stdio.EOF) {
						// Trainer channel closed: shut down cleanly.
						f.emitShutdown(io, "stdin EOF")
						return nil
					}
					return err
				}
				if has {
					switch m.(type) {
					case FreezeMsg:
						f.gate.Freeze()
					case UnfreezeMsg:
						// no-op: not frozen
					case ShutdownMsg:
						f.shutdown = true
					case Actions:
						fmt.Printf("farm: ignoring actions before an obs_batch_ready was emitted\n")
					default:
						return fmt.Errorf("protocol: unexpected message type on control plane")
					}
				}
				if f.shutdown || f.gate.Frozen() {
					break
				}
			}
			if f.shutdown {
				f.emitShutdown(io, "shutdown")
				return nil
			}
			if f.gate.Frozen() {
				continue epoch
			}

			// Emit the batch.
			if err := f.emitBatch(io); err != nil {
				return err
			}
		}

		// In-flight: wait for the trainer's actions for this batch.
		m, ok := io.WaitMessage()
		if !ok {
			f.emitShutdown(io, "stdin EOF")
			return nil
		}
		switch msg := m.(type) {
		case Actions:
			if msg.BatchSeq != f.awaitedSeq {
				fmt.Printf("farm: ignoring stale actions batch_seq=%d (awaiting=%d)\n", msg.BatchSeq, f.awaitedSeq)
				continue epoch
			}
			f.applyActions(io, msg.Actions)
		case FreezeMsg:
			f.gate.Freeze()
		case UnfreezeMsg:
			f.gate.Unfreeze()
		case ShutdownMsg:
			f.emitShutdown(io, "shutdown")
			return nil
		default:
			return fmt.Errorf("protocol: unexpected message type on control plane")
		}
	}
}
