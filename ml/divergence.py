"""T13 — Divergence artifact (row 76).

The training artifact is (a) the full command sequence the policy issued, with
tick numbers, and (b) state snapshots at each decision point (every K=5 ticks).
Snapshots are fixed-shape plane tensors in the SAME schema as observations
(5 x 150 x 200 float32), so the diff is a tensor comparison — richer than the
txlog hash chain (a validation tool for interactive play) and cheaper than the
full transaction trace (txexpand). The txlog hash chain stays OFF for training
(rows 74-75, 77).

Append-only: commands and snapshots are recorded in non-decreasing tick order.
Diff is stateless comparison; nothing is replayed or mutated here.
"""

from __future__ import annotations

from dataclasses import dataclass, field

import numpy as np

import ml.schema as schema


@dataclass(frozen=True)
class CommandRecord:
    """One issued command at a decision point."""

    tick: int
    cmd: int
    target_x: int | None = None
    target_y: int | None = None

    def __post_init__(self) -> None:
        if not 0 <= self.cmd < schema.ACTION_COUNT:
            raise ValueError(f"cmd {self.cmd} out of range [0, {schema.ACTION_COUNT})")
        if self.tick < 0:
            raise ValueError("tick must be >= 0")
        requires = schema.action_requires_target(self.cmd)
        has_both = self.target_x is not None and self.target_y is not None
        has_none = self.target_x is None and self.target_y is None
        if requires and not has_both:
            raise ValueError(f"cmd {self.cmd} requires a target (x, y)")
        if not requires and not has_none:
            raise ValueError(f"cmd {self.cmd} must not carry a target")
        if requires:
            if not (0 <= self.target_x < schema.W and 0 <= self.target_y < schema.H):
                raise ValueError("target out of grid bounds")


@dataclass(frozen=True)
class SnapshotRecord:
    """One fixed-shape plane snapshot at a decision point."""

    tick: int
    planes: np.ndarray  # (C_SPATIAL, H, W) float32 in [0, 1]

    def __post_init__(self) -> None:
        planes = np.asarray(self.planes)
        if planes.shape != schema.spatial_shape():
            raise ValueError(f"snapshot planes shape {planes.shape} != {schema.spatial_shape()}")
        if self.tick < 0:
            raise ValueError("tick must be >= 0")
        lo = float(planes.min())
        hi = float(planes.max())
        if lo < -1e-6 or hi > 1.0 + 1e-6:
            raise ValueError(f"snapshot planes out of [0, 1]: min={lo}, max={hi}")


@dataclass(frozen=True)
class SnapshotMismatch:
    index: int
    tick: int
    max_abs_diff: float
    mean_abs_diff: float


@dataclass(frozen=True)
class CommandMismatch:
    index: int
    tick: int
    cmd_expected: int
    cmd_actual: int
    target_expected: tuple[int | None, int | None]
    target_actual: tuple[int | None, int | None]


@dataclass(frozen=True)
class TensorDiff:
    """Outcome of comparing two artifacts."""

    is_identical: bool
    n_commands: int
    n_snapshots: int
    snapshot_mismatches: list[SnapshotMismatch] = field(default_factory=list)
    command_mismatches: list[CommandMismatch] = field(default_factory=list)
    max_abs_diff_overall: float = 0.0

    def summary(self) -> dict:
        return {
            "is_identical": self.is_identical,
            "n_commands": self.n_commands,
            "n_snapshots": self.n_snapshots,
            "snapshot_mismatch_count": len(self.snapshot_mismatches),
            "command_mismatch_count": len(self.command_mismatches),
            "max_abs_diff_overall": self.max_abs_diff_overall,
        }


class DivergenceArtifact:
    """Append-only per-episode divergence log (command sequence + snapshots)."""

    def __init__(self,
                 env_id: int | None = None,
                 seed: int | None = None,
                 params_hash: str | None = None,
                 outcome: str | None = None,
                 final_score: float | None = None,
                 schema_version: int = schema.OBS_SCHEMA_VERSION) -> None:
        if schema_version != schema.OBS_SCHEMA_VERSION:
            raise ValueError(
                f"schema_version {schema_version} != frozen {schema.OBS_SCHEMA_VERSION}"
            )
        self.env_id = env_id
        self.seed = seed
        self.params_hash = params_hash
        self.outcome = outcome
        self.final_score = final_score
        self.schema_version = schema_version
        self.commands: list[CommandRecord] = []
        self.snapshots: list[SnapshotRecord] = []

    # ------------------------------------------------------------- recorders

    def record_command(self, tick: int, cmd: int,
                       target_x: int | None = None, target_y: int | None = None) -> CommandRecord:
        record = CommandRecord(tick=tick, cmd=cmd, target_x=target_x, target_y=target_y)
        if self.commands and tick < self.commands[-1].tick:
            raise ValueError(
                f"non-monotone tick order: {tick} < previous {self.commands[-1].tick}"
            )
        self.commands.append(record)
        return record

    def record_snapshot(self, tick: int, planes: np.ndarray) -> SnapshotRecord:
        planes = np.asarray(planes, dtype=np.float32)
        record = SnapshotRecord(tick=tick, planes=planes)
        if self.snapshots and tick < self.snapshots[-1].tick:
            raise ValueError(
                f"non-monotone tick order: {tick} < previous {self.snapshots[-1].tick}"
            )
        self.snapshots.append(record)
        return record

    # ------------------------------------------------------------- accessors

    @property
    def snapshot_indices(self) -> list[int]:
        """Indices of snapshots in the snapshot list (each with its tick)."""
        return list(range(len(self.snapshots)))

    def snapshot_ticks(self) -> list[int]:
        return [s.tick for s in self.snapshots]

    def command_ticks(self) -> list[int]:
        return [c.tick for c in self.commands]

    def to_dict(self) -> dict:
        return {
            "env_id": self.env_id,
            "seed": self.seed,
            "params_hash": self.params_hash,
            "outcome": self.outcome,
            "final_score": self.final_score,
            "schema_version": self.schema_version,
            "commands": [
                {"tick": c.tick, "cmd": c.cmd,
                 "target_x": c.target_x, "target_y": c.target_y}
                for c in self.commands
            ],
            "snapshots": [
                {
                    "tick": s.tick,
                    "planes": np.asarray(s.planes, dtype=np.float32).tolist(),
                }
                for s in self.snapshots
            ],
        }

    @classmethod
    def from_dict(cls, data: dict) -> "DivergenceArtifact":
        art = cls(
            env_id=data.get("env_id"),
            seed=data.get("seed"),
            params_hash=data.get("params_hash"),
            outcome=data.get("outcome"),
            final_score=data.get("final_score"),
            schema_version=int(data.get("schema_version", schema.OBS_SCHEMA_VERSION)),
        )
        for c in data.get("commands", []):
            art.record_command(c["tick"], c["cmd"], c.get("target_x"), c.get("target_y"))
        for s in data.get("snapshots", []):
            art.record_snapshot(s["tick"], np.array(s["planes"], dtype=np.float32))
        return art

    # ------------------------------------------------------------- diffing

    def diff(self, other: "DivergenceArtifact", atol: float = 1e-6) -> TensorDiff:
        """Tensor-comparison diff against another artifact (row 76)."""
        if self.schema_version != other.schema_version:
            raise ValueError("schema_version mismatch: refusing to diff")
        snap_mismatches: list[SnapshotMismatch] = []
        n = min(len(self.snapshots), len(other.snapshots))
        max_abs = 0.0
        for i in range(n):
            a = self.snapshots[i]
            b = other.snapshots[i]
            if a.tick != b.tick:
                snap_mismatches.append(SnapshotMismatch(i, a.tick, float("inf"), float("inf")))
                continue
            d = np.abs(np.asarray(a.planes) - np.asarray(b.planes))
            m = float(d.max())
            mean = float(d.mean())
            max_abs = max(max_abs, m)
            if m > atol:
                snap_mismatches.append(SnapshotMismatch(i, a.tick, m, mean))
        cmd_mismatches: list[CommandMismatch] = []
        n_cmds = min(len(self.commands), len(other.commands))
        for i in range(n_cmds):
            a = self.commands[i]
            b = other.commands[i]
            if a.tick != b.tick or a.cmd != b.cmd or a.target_x != b.target_x or a.target_y != b.target_y:
                cmd_mismatches.append(CommandMismatch(
                    i, a.tick, a.cmd, b.cmd,
                    (a.target_x, a.target_y), (b.target_x, b.target_y),
                ))
        is_identical = (
            len(self.commands) == len(other.commands)
            and len(self.snapshots) == len(other.snapshots)
            and not snap_mismatches
            and not cmd_mismatches
        )
        if len(self.snapshots) != len(other.snapshots) or len(self.commands) != len(other.commands):
            is_identical = False
        return TensorDiff(
            is_identical=is_identical,
            n_commands=max(len(self.commands), len(other.commands)),
            n_snapshots=max(len(self.snapshots), len(other.snapshots)),
            snapshot_mismatches=snap_mismatches,
            command_mismatches=cmd_mismatches,
            max_abs_diff_overall=max_abs,
        )
