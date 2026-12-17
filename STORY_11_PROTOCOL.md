# Story 11 — Policy Boundary Protocol v1 (LEAD-OWNED SEAM)

*This file is the frozen contract between the Go side (game/, cmd/farm) and the Python side (ml/). It is lead-owned: changes go through the request cycle (CNZ-{ROLE}-nnn) and land as lead commits on main. Schema changes bump `ObsSchemaVersion`.*

## 1. Observation schema v1 (`ObsSchemaVersion = 1`)

Per env, per decision point (every K=5 game ticks), the Go encoder produces:

**Spatial planes** — fixed shape (C_spatial=5, H=150, W=200), float32, values in [0,1]:

| Channel | Meaning | Encoding |
|---|---|---|
| 0 | zombie occupancy | stack depth / maxStack (maxStack per current sim rules) |
| 1 | player unit occupancy | 1.0 where a unit stands |
| 2 | wall occupancy | 1.0 where a player-built wall stands |
| 3 | tower occupancy | 1.0 where a player-built tower stands |
| 4 | city HP | city-cell HP / CityMaxHP, 0 elsewhere |

**Scalar channels** — fixed order, float32, each normalized to [0,1] where bounded:

| # | Scalar | Notes |
|---|---|---|
| 0 | tick / N (progress through episode) | N=1000 horizon |
| 1 | wave number / expected max wave | bounded proxy for pressure |
| 2 | alive zombies / cap | pressure signal |
| 3 | score / score cap | score formula (Story 8) |
| 4 | resources / resource cap | economy signal |

Rules:
- The encoder is a PURE function of World state (game/ purity rule unchanged).
- Channel order above is FROZEN for schema v1. Adding channels = schema v2 (append-only at the end; existing channels never move).
- Every checkpoint records `ObsSchemaVersion`; mismatched checkpoints fail loudly, never silently.

## 2. Action format

The policy emits, per decision point:
- `cmd`: enum {0=skip, 1=move-to, 2=build-wall, 3=build-tower, 4=demolish}
- `target`: (x, y) cell for move-to/build/demolish; nil for skip

Go side translates actions into contract.Cmd* commands. The sim remains the sole authority on legality (silent no-op stays). Action masking is trainer-side only (row 73): the trainer may zero illegal actions using legality info the Go side exposes as pure functions (occupancy/resources); it never changes sim behavior.

## 3. Transport v1 (colocated box, row 67)

- **Control plane**: stdio JSON-lines between farm process (Go) and trainer process (Python). One JSON object per line. Message types: `obs_batch_ready`, `actions`, `freeze`, `unfreeze`, `episode_end`, `shutdown`.
- **Data plane**: tensor batches move via a memory-mapped binary file (ring buffer, fixed slot size = C_spatial*H*W float32 per env + scalars). The control message `obs_batch_ready` carries the slot offsets; `actions` carries commands inline (tiny).
- Rationale: JSON-lines carrying 64 envs × planes per step would be ~150MB/s of base64 — the mmap data plane keeps the boundary cheap without changing the message shapes. The message envelope stays transport-agnostic so v2 (in-process queues) reuses the same types.

## 4. Freeze semantics (row 68)

- Trainer sends `freeze` when its buffer is full; farm stops advancing ticks. Lossless by construction: the sim is pure and tick-driven — frozen means no game time elapses, no state is lost.
- Farm must not drop episodes while frozen; it idles deterministically.
- Trainer sends `unfreeze` when it has drained. Freeze/unfreeze are idempotent and ordered per the control plane.

## 5. Episode lifecycle

1. Farm starts an episode with (seed, params); sim runs headless.
2. Every K=5 ticks the encoder emits an observation; trainer returns actions at the next decision point.
3. Episode ends: horizon reached (N=1000) → `outcome=horizon`; city destroyed → `outcome=lost`.
4. `episode_end` carries: env_id, seed, params hash, ticks, final score, outcome, schema version.
5. Divergence artifact (row 76): command sequence + snapshot indices per episode, appended to the episode log.

## 6. Schema versioning

- `ObsSchemaVersion` is exported by Go (game/) and checked by Python (ml/) at connection time; mismatch = hard error, never silent.
- Checkpoints store schema version + action format version; the trainer refuses to load mismatched checkpoints.
