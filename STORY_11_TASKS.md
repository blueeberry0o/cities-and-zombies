# Story 11: Task Decomposition — ML Training Pipeline

*26 fine-grained tasks, three owners [GO] + [FARM] + [TRAINER], 128k context window, maximum parallelism.*

## Owner tags

- **[GO]**: game/ package changes (observation encoder, action decoder, episode loop, determinism guarantees)
- **[FARM]**: cmd/farm + policy boundary (worker pool, stdio/JSON-lines, freeze backpressure, batch assembly)
- **[TRAINER]**: ml/ Python package (PPO trainer, curriculum, quantization, export format)

## Task list

### Phase 1: Foundation (episode loop + observation encoder)

**T1 [GO] — DONE, merged fc8c173**: Observation encoder — multi-channel plane encoding (zombie/unit/wall/tower/city-HP channels + scalars), fixed-shape tensors, batch dim = env count, schema versioned (row 71). Pure function of state, table-driven tests.

**T2 [GO] — DONE, merged fc8c173**: Action decoder — contract command set (move-to, build wall/tower, demolish, skip) + per-cell targeting plane. Policy head outputs categorical over commands + spatial probability plane. Table-driven tests.

**T3 [GO] — DONE, merged fc8c173**: Episode loop — headless (no renderer, no real-time clock), N=1000 ticks horizon, policy acts every K=5 GAME ticks, deterministic given (seed, params). Decision rate throughput-bound, not real-time (row 68).

**T4 [GO] — DONE, merged fc8c173**: Determinism guarantees — same seed + same commands = identical outcome. Extend existing determinism tests to cover episode loop. No map iteration, no clock reads, ordered entity processing (row 48).

**Dependency**: T1-T4 can run in parallel within [GO] owner. T3 depends on T1+T2 (encoder + decoder shapes).

### Phase 2: Policy boundary (stdio/JSON-lines)

**T5 [FARM] — IN PROGRESS (dispatched 19:22)**: Policy boundary protocol — define message format (observation in, action out, episode terminates with outcome). Transport-agnostic, same shape works for v2 in-process. JSON-lines for v1 stdio.

**T6 [FARM] — IN PROGRESS**: Freeze backpressure — freeze command halts farm when trainer buffer full. Lossless by construction (sim pure, tick-driven: frozen = no game time elapses). Part of policy-boundary protocol, not bolt-on (row 68).

**T7 [FARM] — IN PROGRESS**: Environment farm — cmd/farm generalized from cmd/bench. Worker pool of (seed, params) worlds, batched observations (batch=64 initial), synchronous loop (farm generates batch → GPU trains → farm gets new policy → repeat).

**T8 [FARM] — IN PROGRESS**: Batch assembly — collect observations from worker pool, send to trainer, receive actions, apply to sim. Batch=64 initial, scale up if GPU utilization low (row 60).

**Dependency**: T5-T8 depend on T1-T4 (observation/action shapes must exist). T6 depends on T5 (freeze is part of protocol). T7-T8 depend on T5 (boundary must exist).

### Phase 3: PPO trainer (Python side)

**T9 [TRAINER] — COMMITTED b18b651, awaiting final report**: PPO trainer — fp32 training, ~20M-param medium CNN, standard PPO implementation (policy gradient, learns stochastic policy, optimizes advantage). Terminal-only reward (row 70).

**T10 [TRAINER] — COMMITTED 80f4ed5, awaiting final report**: Action masking — mask illegal actions (insufficient resources, occupied cell) in trainer to accelerate learning. Contra accepted: masked space during training differs from full space at play time. Sim stays silent no-op (row 73).

**T11 [TRAINER] — COMMITTED ee49bb0, awaiting final report**: Curriculum — PARAM-based via existing per-World knobs (-wavegrowth, -waveinterval, unit counts). Grid stays fixed 200×150 (row 69). Early training = gentler params, ramping toward shipped defaults.

**T12 [TRAINER] — COMMITTED 2ec3422, awaiting final report**: Export format — observation/action tensors exportable (npz/safetensors/arrow) for archival and schema versioning. Farm and trainer colocated on Blackwell box (row 67), so cross-machine transfer not v1 requirement.

**T13 [TRAINER] — COMMITTED 736b32c, awaiting final report**: Divergence artifact — command sequence + state snapshots at decision points (row 76). Snapshots are fixed-shape plane tensors (same schema as observations). Richer than txlog hash chain, cheaper than full transaction trace.

**Dependency**: T9-T13 depend on T5 (policy boundary must exist). T10-T13 can run in parallel within [TRAINER] owner.

### Phase 4: Quantization path (fp32 → fp16 → NVFP4)

**T14 — DONE, merged ea9853d**: Quantization path — fp32 train → validate convergence → quantize to NVFP4 → deploy for full-size episodes (rows 65-66). NVFP4 inference 1.5-3.0x faster than fp16, but NVFP4 training uncharted for PPO. Incremental path with known fallback.

**T15 — DONE, merged ea9853d**: Precision progression — fp32 → fp16 → NVFP4, incremental risk-taking (row 66). Each step controlled experiment with known fallback.

**Dependency**: T14-T15 depend on T9 (PPO trainer must exist). Sequential: fp32 first, then fp16, then NVFP4.

### Phase 5: Curriculum + eval (deferred)

**T16 [TRAINER]**: Curriculum ramp — early training gentler params, ramping toward shipped defaults as policy stabilizes. (Part of T11, but tracked separately for progress.)

**T17 [TRAINER]**: Eval protocol — DEFERRED to backlog (row 72). Persisting scores/run history not v1; goal is train SLM, not build leaderboard. Eval protocol (seed suite, N episodes, p50/p95, baselines) is expansion material once pipeline works.

**Dependency**: T16 depends on T11 (curriculum params exist). T17 deferred.

### Phase 6: Integration tests

**T18 — PAUSED (needs CUDA system; user directive 2026-12-17)**: Cross-process episode reproducibility — same seed → same digest across processes. Extend cmd/bench digest checks to cover farm ↔ trainer boundary.

**T19 — PAUSED (needs CUDA system; user directive 2026-12-17)**: Freeze losslessness — freeze/resume → identical outcome. Test that frozen = no game time elapses, nothing lost (row 68).

**T20 — PAUSED (needs CUDA system; user directive 2026-12-17)**: Schema-version pinning — checkpoints record schema version. Test that old checkpoints fail loudly on schema mismatch.

**T21 — PAUSED (needs CUDA system; user directive 2026-12-17)**: Batch assembly correctness — batch=64 observations match individual episode observations. Test that batching doesn't corrupt state.

**T22 — PAUSED (needs CUDA system; user directive 2026-12-17)**: Freeze backpressure under load — trainer buffer full → freeze → trainer catches up → unfreeze → no state loss. Test under synthetic load.

**T23 — PAUSED (needs CUDA system; user directive 2026-12-17)**: PPO convergence — small-grid curriculum episodes, verify PPO learns (score improves over N updates). Not a hard acceptance criterion, but a sanity check.

**T24 — PAUSED (needs CUDA system; user directive 2026-12-17)**: Action masking correctness — masked actions never selected during training. Test that masking reduces action space correctly.

**T25 — PAUSED (needs CUDA system; user directive 2026-12-17)**: Export format round-trip — export → import → identical tensors. Test npz/safetensors/arrow formats.

**T26 — PAUSED (needs CUDA system; user directive 2026-12-17)**: Quantization validation — fp32 → NVFP4 → verify inference output matches fp32 within tolerance. Test that quantization doesn't break policy.

**Dependency**: T18-T26 depend on all previous tasks (integration tests come last). Can run in parallel across owners.

## Parallelism strategy (128k context)

**Wave 1 (foundation)**: T1-T4 [GO] in parallel. Single context window holds all four tasks. Observation encoder + action decoder + episode loop + determinism tests.

**Wave 2 (policy boundary)**: T5-T8 [FARM] in parallel. Depends on Wave 1 (shapes must exist). Freeze + farm + batch assembly.

**Wave 3 (PPO trainer)**: T9-T13 [TRAINER] in parallel. Depends on Wave 2 (boundary must exist). PPO + masking + curriculum + export + divergence artifact.

**Wave 4 (quantization)**: T14-T15 [TRAINER] sequential. Depends on Wave 3. fp32 → fp16 → NVFP4 progression.

**Wave 5 (integration)**: T18-T26 all owners in parallel. Depends on all waves. Integration tests.

**Deferred**: T16-T17 (curriculum ramp + eval protocol) — backlog.

## Context window usage

With 128k context:
- Wave 1: ~20k tokens (4 tasks, all [GO], shared state shapes)
- Wave 2: ~25k tokens (4 tasks, all [FARM], policy boundary protocol)
- Wave 3: ~30k tokens (5 tasks, all [TRAINER], PPO + masking + curriculum)
- Wave 4: ~10k tokens (2 tasks, sequential, quantization)
- Wave 5: ~40k tokens (9 tasks, all owners, integration tests)

Each wave fits comfortably in 128k. Cross-wave dependencies are explicit (shapes → boundary → trainer → quantization → integration).

## Resume backlog (paused per user directive 2026-12-17 — needs CUDA-enabled system)
### Milestone ordering (user decision 2026-12-17)

- Phase 1 (RTX 4090 24GB box, docker/podman + CUDA): train fp32 first (row 64 — stable gradients, standard PPO tooling); fp16/bf16 autocast only if throughput becomes the bottleneck (row 66). No quantization experiments yet.
- Milestone definition (gate for Phase 2): end-to-end pipeline functional (farm <-> trainer over stdio), freeze/resume lossless, same-seed cross-process determinism (T18-T22), PPO convergence sanity (T23 — score improves over N updates), masking correctness (T24), export round-trip (T25).
- Phase 2 (after milestone): quantization details — fp8/bf8 path on Ada, NVFP4 emulated validation (T26), real NVFP4 only on the Blackwell box.


- Wave 5 integration T18-T26 (all owners) — paused. [T18 Go-side half DONE 8206db3/6a12ed9: cross-process digest determinism test cmd/farm/crossproc_test.go; T21 coverage verified intact; trainer-side halves remain paused for Wave 5.]
- [DONE 9da3dd6, merged 6925a7c] FARM: actions-envelope parser conforms to §3b flat trainer envelope; cross-language round-trip + determinism tests in cmd/farm/xlang_test.go (856cb5b).
- [DONE 9da3dd6] FARM: control-plane diagnostics now go to stderr; stdout is strictly JSON-lines.
- [DONE 6a2900a+5d8a031, merged 5d8a031] T16 curriculum delivery per §3c: trainer-side encoder/sender (ml/protocol.py, ml/curriculum.py params_message helper) + farm-side strict parse with episode-boundary-only application (cmd/farm) + cross-language tests; pytest baseline now 152 passed/1 skipped. Params-hash decision: per-episode hash covers the params each episode actually ran with (lead-approved).
- T17 eval protocol (deferred expansion material, row 72).
