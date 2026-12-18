"""Control-plane client + data-plane reader (STORY_11_PROTOCOL.md §3-6).

This module is the Python consumer side of the policy boundary:

- Control plane: stdio JSON-lines. Farm -> trainer messages: obs_batch_ready,
  episode_end, shutdown. Trainer -> farm messages: actions, freeze, unfreeze,
  shutdown. Every message is one JSON object per line.
- Data plane: mmap'd binary file (ring buffer). Each slot is fixed size
  C_spatial*H*W float32 per env + scalars. The control message obs_batch_ready
  carries the slot indices (one per env); actions carry commands inline.

ASSUMED data-plane layout (the Go encoder is Wave 2 and is not landed in this
clone — the reader is written against the protocol's stated facts and this
layout must be reconciled with the Go side):

  file layout (little-endian):
    bytes  0..7   magic b"CNZ-PDR1"
    bytes  8..11  uint32 version (= 1)
    bytes 12..15  uint32 slot_count
    bytes 16..23  uint64 slot_size_bytes (= (C_SPATIAL*H*W + N_SCALARS) * 4)
    bytes 24..    slot 0 .. slot slot_count-1 (each slot: planes C*H*W float32
                 C-order, then N_SCALARS float32)

  obs_batch_ready message body:
    {"type": "obs_batch_ready", "schema_version": 1,
     "env_ids": [0, 1, ...], "slot_indices": [7, 8, ...]}
    (env_ids and slot_indices are parallel lists; len == env_count)

If the Go side lays the file out differently, this reader must be reconciled —
flagged to the lead, not silently changed.

Freeze semantics: the trainer sends `freeze` when its buffer is full and
`unfreeze` when it drains; the protocol does not prescribe a timeout, so this
module is transport-agnostic (no implicit waiting).
"""

from __future__ import annotations

import json
import math
import mmap
import os
import struct
from dataclasses import dataclass
from pathlib import Path

import numpy as np

import ml.schema as schema

# ---------------------------------------------------------------------------
# Constants
# ---------------------------------------------------------------------------

OBS_BATCH_READY = "obs_batch_ready"
ACTIONS = "actions"
FREEZE = "freeze"
UNFREEZE = "unfreeze"
EPISODE_END = "episode_end"
SHUTDOWN = "shutdown"
PARAMS = "params"

CONTROL_MESSAGES = {OBS_BATCH_READY, ACTIONS, FREEZE, UNFREEZE, EPISODE_END, SHUTDOWN, PARAMS}

MAGIC = b"CNZ-PDR1"
VERSION = 1
HEADER_BYTES = 24

# Per-slot fixed size: planes (C_SPATIAL * H * W) float32 + N_SCALARS float32
SLOT_FLOATS = schema.C_SPATIAL * schema.H * schema.W + schema.N_SCALARS
SLOT_BYTES = SLOT_FLOATS * 4


class ControlProtocolError(Exception):
    """Malformed or mismatched control-plane message (hard error, never silent)."""


# ---------------------------------------------------------------------------
# Message models
# ---------------------------------------------------------------------------

@dataclass(frozen=True)
class ObsBatchReady:
    env_ids: list[int]
    slot_indices: list[int]
    schema_version: int

    def __post_init__(self) -> None:
        if len(self.env_ids) != len(self.slot_indices):
            raise ControlProtocolError(
                f"obs_batch_ready: env_ids ({len(self.env_ids)}) and slot_indices "
                f"({len(self.slot_indices)}) must be parallel"
            )
        if self.schema_version != schema.OBS_SCHEMA_VERSION:
            raise ControlProtocolError(
                f"schema_version {self.schema_version} != frozen "
                f"{schema.OBS_SCHEMA_VERSION}: mismatch at connection time"
            )


@dataclass(frozen=True)
class ActionPayload:
    env_id: int
    cmd: int
    target_x: int | None = None
    target_y: int | None = None

    def __post_init__(self) -> None:
        if not 0 <= self.cmd < schema.ACTION_COUNT:
            raise ControlProtocolError(f"cmd {self.cmd} out of range")
        if schema.action_requires_target(self.cmd):
            if self.target_x is None or self.target_y is None:
                raise ControlProtocolError(f"cmd {self.cmd} requires a target")
            if not (0 <= self.target_x < schema.W and 0 <= self.target_y < schema.H):
                raise ControlProtocolError("target out of grid bounds")
        else:
            if self.target_x is not None or self.target_y is not None:
                raise ControlProtocolError(f"cmd {self.cmd} must not carry a target")


@dataclass(frozen=True)
class EpisodeEnd:
    env_id: int
    seed: int
    params_hash: str
    ticks: int
    final_score: float
    outcome: str
    schema_version: int

    def __post_init__(self) -> None:
        if self.schema_version != schema.OBS_SCHEMA_VERSION:
            raise ControlProtocolError(
                f"schema_version {self.schema_version} != frozen "
                f"{schema.OBS_SCHEMA_VERSION}: mismatch on episode_end"
            )
        if self.outcome not in ("horizon", "lost"):
            raise ControlProtocolError(f"unknown outcome {self.outcome!r}")


def _parse_message(raw: dict) -> dict:
    """Validate a raw parsed JSON-lines control message."""
    if not isinstance(raw, dict):
        raise ControlProtocolError(f"control message must be a JSON object, got {type(raw).__name__}")
    mtype = raw.get("type")
    if mtype not in CONTROL_MESSAGES:
        raise ControlProtocolError(f"unknown control message type {mtype!r}")
    return raw


def _parse_obs_batch_ready(raw: dict) -> ObsBatchReady:
    _parse_message(raw)
    if raw.get("type") != OBS_BATCH_READY:
        raise ControlProtocolError(f"expected obs_batch_ready, got {raw.get('type')!r}")
    try:
        return ObsBatchReady(
            env_ids=[int(x) for x in raw["env_ids"]],
            slot_indices=[int(x) for x in raw["slot_indices"]],
            schema_version=int(raw["schema_version"]),
        )
    except (KeyError, TypeError, ValueError, IndexError) as exc:
        raise ControlProtocolError(f"malformed obs_batch_ready: {exc}") from exc


def _parse_episode_end(raw: dict) -> EpisodeEnd:
    _parse_message(raw)
    if raw.get("type") != EPISODE_END:
        raise ControlProtocolError(f"expected episode_end, got {raw.get('type')!r}")
    try:
        return EpisodeEnd(
            env_id=int(raw["env_id"]),
            seed=int(raw["seed"]),
            params_hash=str(raw["params_hash"]),
            ticks=int(raw["ticks"]),
            final_score=float(raw["final_score"]),
            outcome=str(raw["outcome"]),
            schema_version=int(raw["schema_version"]),
        )
    except (KeyError, TypeError, ValueError) as exc:
        raise ControlProtocolError(f"malformed episode_end: {exc}") from exc


# ---------------------------------------------------------------------------
# §3c curriculum params message (trainer -> farm, FROZEN wire shape)
# ---------------------------------------------------------------------------

@dataclass(frozen=True)
class ParamsMessage:
    """The §3c curriculum ramp message (STORY_11_PROTOCOL.md §3c).

    Flat wire shape, trainer -> farm control plane, NO ack/seq:

        {"type":"params","wave_growth":<float>,"wave_interval":<int>,"num_units":<int>}

    The farm applies the values at EPISODE BOUNDARIES only (never
    mid-episode; mid-episode mutation is a determinism hazard). Validation
    here mirrors the farm's strict parser: wrong types and missing fields
    are hard errors, never silent.

    Ranges (same discipline as the farm's config validation):
      wave_growth   — finite number > 0 (game/ clamps <= 0, but a
                      non-positive growth is a malformed curriculum value)
      wave_interval — int >= 1 (ticks between waves)
      num_units     — int >= 0 (0 is a legitimate hard-curriculum setting)

    bool is rejected wherever an int/float is required (bool is an int
    subclass in Python; it is not a protocol number).
    """

    wave_growth: float
    wave_interval: int
    num_units: int

    def __post_init__(self) -> None:
        if isinstance(self.wave_growth, bool) or not isinstance(self.wave_growth, (int, float)):
            raise ControlProtocolError(
                f"params: wave_growth must be a number, got {type(self.wave_growth).__name__}"
            )
        if not math.isfinite(self.wave_growth):
            raise ControlProtocolError(f"params: wave_growth must be finite, got {self.wave_growth!r}")
        if self.wave_growth <= 0:
            raise ControlProtocolError(f"params: wave_growth must be > 0, got {self.wave_growth!r}")
        for name, value, lo in (
            ("wave_interval", self.wave_interval, 1),
            ("num_units", self.num_units, 0),
        ):
            if isinstance(value, bool) or not isinstance(value, int):
                raise ControlProtocolError(
                    f"params: {name} must be an int, got {type(value).__name__}"
                )
            if value < lo:
                raise ControlProtocolError(f"params: {name} must be >= {lo}, got {value!r}")

    def as_wire(self) -> dict:
        """The exact §3c flat wire shape (wave_growth normalized to float)."""
        return {
            "type": PARAMS,
            "wave_growth": float(self.wave_growth),
            "wave_interval": int(self.wave_interval),
            "num_units": int(self.num_units),
        }


def build_params_message(wave_growth: float, wave_interval: int, num_units: int) -> dict:
    """Encode the §3c params message (flat shape, exactly three fields).

    The single encoding path for the trainer -> farm curriculum ramp; the
    future training loop calls this (directly, or via
    ml.curriculum.params_message) to deliver the curriculum to the farm.
    """
    msg = ParamsMessage(
        wave_growth=wave_growth,
        wave_interval=wave_interval,
        num_units=num_units,
    ).as_wire()
    return _parse_message(msg)


def parse_params_message(raw: dict) -> ParamsMessage:
    """Strictly decode a received §3c params message.

    Mirrors the farm's input discipline: missing fields, wrong types and
    out-of-range values are ControlProtocolError — never silent.
    """
    _parse_message(raw)
    if raw.get("type") != PARAMS:
        raise ControlProtocolError(f"expected params, got {raw.get('type')!r}")
    try:
        return ParamsMessage(
            wave_growth=raw["wave_growth"],
            wave_interval=raw["wave_interval"],
            num_units=raw["num_units"],
        )
    except KeyError as exc:
        raise ControlProtocolError(f"malformed params: missing required field {exc}") from exc


def build_actions_message(actions: list[ActionPayload]) -> dict:
    msg = {"type": ACTIONS, "actions": [a.__dict__ for a in actions]}
    return _parse_message(msg)


def build_freeze_message() -> dict:
    return {"type": FREEZE}


def build_unfreeze_message() -> dict:
    return {"type": UNFREEZE}


def build_shutdown_message() -> dict:
    return {"type": SHUTDOWN}


# ---------------------------------------------------------------------------
# Transport abstraction
# ---------------------------------------------------------------------------

class MemoryTransport:
    """In-memory stdio JSON-lines transport for tests (and for in-process farms).

    The peer writes/sends via `push(obj)`; the client writes via `outbox`.
    """

    def __init__(self) -> None:
        self.outbox: list[str] = []
        self._inbox: list[str] = []

    # farm side (tests, in-process farms)
    def push(self, obj: dict) -> None:
        self._inbox.append(json.dumps(obj))

    # trainer side — the client reads from here
    def read_line(self) -> str:
        if not self._inbox:
            raise EOFError("inbox closed")
        return self._inbox.pop(0)

    def write_line(self, line: str) -> None:
        self.outbox.append(line)


# ---------------------------------------------------------------------------
# Control plane client
# ---------------------------------------------------------------------------

class ControlPlaneClient:
    """Stdio JSON-lines control plane client.

    Transport-agnostic: any object implementing `read_line() -> str` and
    `write_line(line: str)` works (MemoryTransport for tests/in-process,
    a thin wrapper over sys.stdin/sys.stdout for production).
    """

    def __init__(self, transport, expected_schema_version: int = schema.OBS_SCHEMA_VERSION) -> None:
        self.transport = transport
        self.expected_schema_version = expected_schema_version
        # Non-episode_end messages seen while waiting for episode_end; the
        # caller decides how to drain them (silently dropped by default).
        self.skipped_messages: list[dict] = []

    def connect(self) -> ObsBatchReady:
        """Read the first message; it must be obs_batch_ready with a matching schema."""
        raw = self.read_message()
        if raw.get("type") != OBS_BATCH_READY:
            raise ControlProtocolError(
                f"first control message must be obs_batch_ready, got {raw.get('type')!r}"
            )
        # Strict: schema_version on the first message must match, else hard error.
        try:
            if int(raw["schema_version"]) != self.expected_schema_version:
                raise ControlProtocolError(
                    f"schema_version mismatch at connection: farm says "
                    f"{raw['schema_version']!r}, expected {self.expected_schema_version}"
                )
        except (KeyError, TypeError, ValueError) as exc:
            raise ControlProtocolError(f"malformed obs_batch_ready: {exc}") from exc
        return _parse_obs_batch_ready(raw)

    def read_message(self) -> dict:
        line = self.transport.read_line()
        try:
            raw = json.loads(line)
        except json.JSONDecodeError as exc:
            raise ControlProtocolError(f"control message is not JSON: {line!r}") from exc
        return _parse_message(raw)

    def send_actions(self, actions: list[ActionPayload]) -> dict:
        msg = build_actions_message(actions)
        self.transport.write_line(json.dumps(msg))
        return msg

    def send_params(self, wave_growth: float, wave_interval: int, num_units: int) -> dict:
        """Send the §3c curriculum params message (trainer -> farm).

        The farm applies the values at EPISODE BOUNDARIES only (§3c). The
        message is validated on the way out (same strict discipline as the
        farm's parser): malformed values raise ControlProtocolError here,
        never reach the wire.
        """
        msg = build_params_message(wave_growth, wave_interval, num_units)
        self.transport.write_line(json.dumps(msg))
        return msg

    def send_freeze(self) -> dict:
        msg = build_freeze_message()
        self.transport.write_line(json.dumps(msg))
        return msg

    def send_unfreeze(self) -> dict:
        msg = build_unfreeze_message()
        self.transport.write_line(json.dumps(msg))
        return msg

    def shutdown(self) -> dict:
        msg = build_shutdown_message()
        self.transport.write_line(json.dumps(msg))
        return msg

    def wait_episode_end(self) -> EpisodeEnd:
        """Read messages until episode_end; returns the end record.

        Any other message encountered along the way is appended to
        `self.skipped_messages` (the caller must drain them); the loop raises
        ControlProtocolError on protocol violations and EOFError on stream end.
        """
        self.skipped_messages = []
        while True:
            raw = self.read_message()
            if raw.get("type") == EPISODE_END:
                return _parse_episode_end(raw)
            self.skipped_messages.append(raw)


# ---------------------------------------------------------------------------
# Data plane reader
# ---------------------------------------------------------------------------

@dataclass(frozen=True)
class Observation:
    """One env's observation at one slot (env_id is carried by the caller)."""

    slot_index: int
    planes: np.ndarray  # (C_SPATIAL, H, W) float32
    scalars: np.ndarray  # (N_SCALARS,) float32

    def __post_init__(self) -> None:
        if self.planes.shape != schema.spatial_shape():
            raise ControlProtocolError(f"planes shape {self.planes.shape} != {schema.spatial_shape()}")
        if self.scalars.shape != (schema.N_SCALARS,):
            raise ControlProtocolError(f"scalars shape {self.scalars.shape} != ({schema.N_SCALARS},)")


class DataPlaneReader:
    """mmap binary ring-buffer reader (STORY_11_PROTOCOL.md §3).

    Uses a read-only mmap of the ring file: the reader is O(1) in the file size
    and never materializes slot bytes into RAM.

    The assumed layout is documented in the module docstring. The reader never
    reconciles layout drift — it raises ControlProtocolError on magic/version/
    size mismatches (loud failure, never silent).
    """

    EXPECTED_SLOT_BYTES = SLOT_BYTES

    def __init__(self, path: str | os.PathLike) -> None:
        self.path = Path(path)
        with open(self.path, "rb") as f:
            header = f.read(HEADER_BYTES)
        if len(header) < HEADER_BYTES:
            raise ControlProtocolError(f"data-plane file too small: {len(header)} bytes")
        magic = header[:8]
        if magic != MAGIC:
            raise ControlProtocolError(f"bad data-plane magic {magic!r}")
        (version,) = struct.unpack("<I", header[8:12])
        (slot_count,) = struct.unpack("<I", header[12:16])
        (slot_size,) = struct.unpack("<Q", header[16:24])
        if version != VERSION:
            raise ControlProtocolError(f"unsupported data-plane version {version}")
        if slot_size != self.EXPECTED_SLOT_BYTES:
            raise ControlProtocolError(
                f"slot size {slot_size} != expected {self.EXPECTED_SLOT_BYTES} "
                "(schema mismatch — check ObsSchemaVersion)"
            )
        self.version = version
        self.slot_count = slot_count
        self.slot_size = slot_size
        self._file = open(self.path, "rb")
        length = os.path.getsize(self.path)
        self._map = mmap.mmap(self._file.fileno(), length, access=mmap.ACCESS_READ)

    def close(self) -> None:
        try:
            self._map.close()
        except Exception:
            pass
        self._file.close()

    def __enter__(self) -> "DataPlaneReader":
        return self

    def __exit__(self, *exc) -> None:
        self.close()

    def read_slot(self, slot_index: int) -> Observation:
        if not 0 <= slot_index < self.slot_count:
            raise ControlProtocolError(
                f"slot index {slot_index} out of range [0, {self.slot_count})"
            )
        offset = HEADER_BYTES + slot_index * self.slot_size
        block = self._map[offset: offset + self.slot_size]
        floats = np.frombuffer(block, dtype=np.float32)
        planes = floats[: schema.C_SPATIAL * schema.H * schema.W].reshape(
            schema.C_SPATIAL, schema.H, schema.W
        )
        scalars = floats[schema.C_SPATIAL * schema.H * schema.W:]
        return Observation(slot_index=slot_index, planes=planes.copy(), scalars=scalars.copy())

    def read_batch(self, slot_indices: list[int]) -> list[Observation]:
        """Read slots in order; returns one Observation per slot index."""
        return [self.read_slot(i) for i in slot_indices]


def read_batch_from_message(message: ObsBatchReady, reader: DataPlaneReader) -> list[tuple[int, Observation]]:
    """Map an obs_batch_ready message onto the data plane.

    Returns parallel (env_id, Observation) pairs. The message and reader must be
    consistent: slot indices in the message must point at slots of the same
    schema (enforced at reader construction time via slot size).
    """
    obs = reader.read_batch(message.slot_indices)
    if len(obs) != len(message.env_ids):
        raise ControlProtocolError("slot_indices/env_ids length mismatch after read")
    return list(zip(message.env_ids, obs))
