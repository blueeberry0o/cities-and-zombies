# Story 11: ML training pipeline — self-play RL for AI player

**As a** developer/researcher  
**I want** to train a policy network to play Cities and Zombies via self-play RL  
**So that** the AI learns optimal strategy from outcome reward alone, not hand-written rules

**Acceptance criteria:**

- [ ] Observation encoder: multi-channel plane encoding (zombie/unit/wall/tower/city-HP channels + scalars) — fixed-shape tensors, batch dim = env count
- [ ] Action decoder: contract command set (move-to, build wall/tower, demolish, skip) + per-cell targeting plane — policy outputs categorical over commands + spatial probability plane
- [ ] Episode loop: HEADLESS (no renderer, no real-time clock), N=1000 ticks horizon, policy acts every K=5 GAME ticks, deterministic given (seed, params) — decision rate is throughput-bound, not real-time (row 68)
- [ ] Freeze backpressure: freeze command halts the farm when the trainer buffer is full — lossless by construction (sim is pure and tick-driven: frozen = no game time elapses, nothing is lost) (row 68)
- [ ] Policy boundary: v1 stdio/JSON-lines (farm ↔ trainer process), transport-agnostic message format (observation in, action out, episode terminates with outcome)
- [ ] Environment farm: cmd/farm generalized from cmd/bench — worker pool of (seed, params) worlds, batched observations (batch=64 initial), synchronous loop (farm generates batch → GPU trains → farm gets new policy → repeat)
- [ ] PPO trainer: fp32 training, ~20M-param medium CNN, standard PPO implementation (policy gradient, learns stochastic policy, optimizes advantage)
- [ ] Curriculum: PARAM-based via existing per-World knobs (-wavegrowth, -waveinterval, unit counts); grid stays fixed 200×150 (row 69) — Width/Height are compile-time constants, so true small-grid is deferred expansion material
- [ ] Export format: observation/action tensors exportable (npz/safetensors/arrow) for archival and schema versioning only — farm and trainer are colocated on the Blackwell box (row 67), so cross-machine transfer is not a v1 requirement
- [ ] Quantization path: fp32 train → validate convergence on small-grid curriculum → quantize to NVFP4 → deploy for full-size episodes
- [ ] Eval baseline: DEFERRED to backlog (row 72) — persisting scores/run history for eval is not v1; the goal is to train the SLM, not build a leaderboard. Eval protocol (seed suite, N episodes, p50/p95, baselines) is expansion material once the pipeline works

**Dependencies:** Stories 0-10 (all complete at tag v0.9.0)  
**Expansion boundary:** no multiplayer, no leaderboards, no persistent score history, no eval protocol (rows 72-74) — score is per-episode only; no MCTS (PPO first, MCTS as upgrade path); no DQN (deferred as comparison baseline); action masking is trainer-side, sim stays silent no-op (row 73); txlog hash OFF by default for training throughput (row 74)

**Owner:** \[ML\] (observation encoder, action decoder, episode loop, farm) + \[TRAINER\] (PPO integration, quantization) — or single \[ML\] owner if one person wears both hats

* * *

## Technical decisions (DESIGN.md rows 52-74)

**Objective:** Max score via self-play RL (row 52) — policy learns from outcome reward only, not imitation; human txlog = eval baseline  
**Compute:** RTX Pro 6000 Blackwell (Max-Q) + AMD Ryzen 5 7600 (6C/12T) + 64GB RAM — farm and trainer colocated on this one box; in-machine data movement, export format is archival-only (rows 53, 67)  
**Episode shape:** PARAM curriculum (row 69) — grid fixed 200×150; curriculum via -wavegrowth/-waveinterval/units; small-grid deferred (supersedes row 54's small-grid half)  
**Action vocabulary:** Contract command set + per-cell targeting plane (row 55)  
**Episode horizon:** N=1000 ticks (row 56)  
**Act-every-K:** K=5 game ticks per decision — headless: the rate is throughput-bound, not real-time (rows 57, 68)  
**Algorithm:** PPO to start, DQN deferred as comparison (row 58)  
**Batch size:** 64 parallel envs initially, scale up if GPU utilization low (row 60)  
**Model size:** \~20M-param medium CNN (row 61)  
**Training loop:** Synchronous first, async later (row 62)  
**PCIe bandwidth:** 5.0 x16 (~64GB/s theoretical), batch=1024-2048 practical without saturation (row 63)  
**Precision path:** fp32 train → fp16 → NVFP4 progression, incremental risk-taking (row 66)  
**Quantization timing:** Once at convergence, deploy NVFP4 for full-size episodes (row 65)  
**Reward:** Terminal-only — final score at episode end; shaping deferred until the farm proves learning too slow (row 70)  
**Encoding home:** Go encodes state → plane tensors; Python consumes tensors; schema versioned (row 71)  
**Eval protocol:** DEFERRED to backlog (row 72) — persisting scores is not v1; eval protocol is expansion material once the pipeline works  
**Action masking:** YES — mask illegal actions in the trainer (row 73); sim stays silent no-op; masking is trainer-side optimization, contra accepted (model may attempt masked actions at play time)  
**Txlog hash:** OFF by default for training throughput (rows 74-75, 77) — the per-tick -statehash fold is the 6x cost (row 51) and is skipped entirely; the txlog hash chain (row 32) hashes the input line per command, not the full state, so it is primary-key cost and unnecessary for training. Divergence analysis artifact: command sequence + state snapshots at decision points (row 76) — richer than the hash chain, cheaper than the full transaction trace. -statehash is a flag, not an architectural choice — turn it back on if the necessity arises

* * *

## Implementation notes

**Observation encoder (row 71):** Encoded in Go — a pure function of state, table-driven tested, compact wire format; Python consumes tensors only. Schema is versioned; every checkpoint records the schema version. Channels: zombie occupancy (stack depth), player units, walls, towers, city HP, wave timer, resources. Scalars: tick number, wave number, alive count, score. Fixed-shape tensors (C × H × W), batch dim = env count.

**Action decoder:** Policy head outputs (a) categorical distribution over command types (move-to, build wall, build tower, demolish, skip), (b) per-cell probability plane for spatial targeting (where to move/build). AlphaZero-style: CNN over grid planes, policy head produces action distribution.

**Episode loop:** Headless — no renderer, no real-time clock; the sim advances by ticks ("10 tps" is only the interactive-frame semantics; headless runs at whatever the CPU sustains). Policy acts every K=5 GAME ticks, so decision rate is throughput-bound. Episode terminates at tick N=1000 (horizon) or city destroyed (loss). Score formula (Story 8) provides reward signal. Deterministic given (seed, params) — same seed + same actions = identical outcome.

**Freeze backpressure (row 68):** when the trainer buffer is full, a freeze command halts episode generation. Lossless by construction: the sim is pure and tick-driven (row 48), so frozen means no game time elapses and no state is lost — learning latency is intercepted without losing the game. The freeze is part of the policy-boundary protocol, not a bolt-on.

**Policy boundary (v1):** stdio/JSON-lines between farm process (Go) and trainer process (Python) — both on the Blackwell box (row 67); same-machine, so the boundary is cheap and can collapse to in-process queues in v2. Messages: observation batch (tensors), action batch (commands + targeting), episode outcome (score, survival ticks, hash chain). Transport-agnostic format — same message shape works for v2 in-process farm.

**Environment farm:** Generalize cmd/bench → cmd/farm. Worker pool of (seed, params) worlds, each world runs independent episode. Batch observations (batch=64 initial), send to trainer, receive actions, apply to sim. Synchronous loop: farm generates batch → GPU trains → farm gets new policy → repeat.

**PPO trainer:** fp32 training, ~20M-param medium CNN. Standard PPO implementation (policy gradient, learns stochastic policy, optimizes advantage). Batch=64 observations per update. Scale batch to 256/512/1024 as long as GPU utilization improves and PCIe doesn't saturate.

**Curriculum (row 69):** PARAM-based — grid stays fixed 200×150 (Width/Height are compile-time constants with stride math throughout game/; changing them is a real refactor, deferred). Curriculum varies the per-World params that already exist: -wavegrowth, -waveinterval, unit counts. Early training = gentler params, ramping toward shipped defaults as the policy stabilizes. True small-grid curriculum remains expansion material.

**Export format:** Observation/action tensors exportable (npz/safetensors/arrow) so env-gen and trainer can split across machines. Format must be versioned (schema evolution); efficiency matters less now that farm and trainer share one machine (in-process transfer), but keep it tensor-native for archival replay.

**Quantization path:** fp32 train → validate convergence on small-grid curriculum → quantize to NVFP4 → deploy for full-size episodes. NVFP4 inference is 1.5-3.0x faster than fp16, but NVFP4 training is uncharted territory for PPO. Incremental path: fp32 → fp16 → NVFP4, each step a controlled experiment with known fallback.

**Reward (row 70):** Terminal-only — reward = final score at episode end (horizon-reached or city-destroyed). Shaping deferred until the farm proves learning is too slow.

**Eval baseline:** Human txlog plays as comparison ("can the model beat blueeberry0o?"). Score formula (Story 8) as reward signal. Run history (Story 8) tracks episode outcomes. Fairness note: K=5 gives the model one decision per 0.5s of game time while a human plays continuously — document the comparison, don't pretend it is reaction-equal.

* * *

## Expansion list (NOT in Story 11)

*   MCTS + self-play (AlphaZero-style) — PPO first, MCTS as upgrade path once observation format proven
    
*   DQN comparison baseline — deferred
    
*   Multiplayer — separate story
    
*   Leaderboards / persistent score history — separate story
    
*   Aggro memory, fog of war, zombie variety — separate expansion items
    
*   GUI renderer — separate expansion item
