"""Frozen observation/action schema (protocol v1) — the Python-side mirror.

This module mirrors STORY_11_PROTOCOL.md exactly. It is a READ-ONLY view of the
frozen seam: the Go side (game/) is the single owner of the encoding (row 71).
No Go-side file lives here, so the constants are re-stated and checked in tests
against the protocol text. The authoritative source is the protocol itself —
this module must never be the reason the two sides disagree.

Schema v1 (STORY_11_PROTOCOL.md section 1):
  Spatial planes — fixed shape (C=5, H=150, W=200), float32, values in [0,1].
    channel 0: zombie occupancy (stack depth / maxStack)
    channel 1: player unit occupancy (1.0 where a unit stands)
    channel 2: wall occupancy (1.0 where a player-built wall stands)
    channel 3: tower occupancy (1.0 where a player-built tower stands)
    channel 4: city HP (city-cell HP / CityMaxHP, 0 elsewhere)
  Scalar channels — fixed order, float32, each normalized to [0,1] where bounded:
    0: tick / N (progress through episode)   N = 1000 horizon
    1: wave number / expected max wave        (bounded proxy for pressure)
    2: alive zombies / cap                    (pressure signal)
    3: score / score cap                      (Story 8 score formula)
    4: resources / resource cap               (economy signal)

Rules (protocol section 1): the encoder is a PURE function of World state;
channel order is FROZEN — adding channels means schema v2 (append-only);
every checkpoint records ObsSchemaVersion.

Action format (protocol section 2):
  cmd enum {0=skip, 1=move-to, 2=build-wall, 3=build-tower, 4=demolish}
  target: (x, y) cell for move-to/build/demolish; nil for skip
"""

from __future__ import annotations

# ---- Schema versioning ---------------------------------------------------
OBS_SCHEMA_VERSION = 1
ACTION_FORMAT_VERSION = 1

# ---- Fixed spatial shape (frozen) ----------------------------------------
C_SPATIAL = 5
H = 150
W = 200

# Frozen channel order (never reorder; append-only at the end = schema v2).
SPATIAL_CHANNELS = (
    "zombie_occupancy",
    "player_unit_occupancy",
    "wall_occupancy",
    "tower_occupancy",
    "city_hp",
)

Z_ZOMBIE = 0
Z_UNIT = 1
Z_WALL = 2
Z_TOWER = 3
Z_CITY_HP = 4

# ---- Scalars (frozen order) ----------------------------------------------
N_SCALARS = 5
SCALAR_NAMES = (
    "tick_frac",       # 0: tick / N
    "wave_frac",       # 1: wave / expected max wave
    "alive_frac",      # 2: alive zombies / cap
    "score_frac",      # 3: score / score cap
    "resources_frac",  # 4: resources / resource cap
)

# ---- Episode semantics (frozen) ------------------------------------------
HORIZON = 1000        # N — ticks per episode (row 56)
DECISION_EVERY = 5    # K — policy acts every 5 GAME ticks (rows 57, 68)
N_DECISIONS = HORIZON // DECISION_EVERY  # 200 decision points per episode

# ---- Action vocabulary (frozen) ------------------------------------------
ACTION_SKIP = 0
ACTION_MOVE_TO = 1
ACTION_BUILD_WALL = 2
ACTION_BUILD_TOWER = 3
ACTION_DEMOLISH = 4

ACTION_NAMES = (
    "skip",
    "move-to",
    "build-wall",
    "build-tower",
    "demolish",
)

ACTION_COUNT = len(ACTION_NAMES)  # 5

# Cells carry a target (x, y) for all commands except skip.
TARGET_REQUIRED = frozenset({ACTION_MOVE_TO, ACTION_BUILD_WALL, ACTION_BUILD_TOWER, ACTION_DEMOLISH})

# ---- Economy constants (contract/contract.go — read-only source of truth) --
# Kept here for trainer-side legality defaults only; the sim is the sole
# authority on spend (contract.WallCost / TowerCost, Story 7).
WALL_COST = 50
TOWER_COST = 150

# ---- Scalar normalization caps --------------------------------------------
# The exact per-scalar caps (expected max wave, alive cap, score cap, resource
# cap) are Go-side encoding constants that are NOT currently exposed through the
# frozen protocol. The trainer therefore does NOT invent them: it validates the
# frozen invariants only — spatial channels in [0,1], scalars in [0,1] (per
# protocol section 1 "normalized to [0,1] where bounded"), and the fixed shape.
# Any trainer-side normalization that needs a cap must be read from the Go side
# (or passed in as an assumption — never guessed).
VALID_RANGE = (0.0, 1.0)
VALID_RANGE_EPS = 1e-5  # tolerate float round-trip noise at the boundary


def scalar_index(name: str) -> int:
    """Index of a scalar by name (KeyError if unknown)."""
    return SCALAR_NAMES.index(name)


def action_name(cmd: int) -> str:
    """Human-readable command name for a frozen enum value."""
    if 0 <= cmd < ACTION_COUNT:
        return ACTION_NAMES[cmd]
    raise ValueError(f"unknown action cmd {cmd}")


def action_requires_target(cmd: int) -> bool:
    """True if the command carries a (x, y) target (skip does not)."""
    return cmd in TARGET_REQUIRED


def spatial_shape():
    """(C, H, W) for one env's planes."""
    return (C_SPATIAL, H, W)


def obs_flat_size() -> int:
    """Scalars-only flat size: C*H*W planes + N_SCALARS scalars."""
    return C_SPATIAL * H * W + N_SCALARS
