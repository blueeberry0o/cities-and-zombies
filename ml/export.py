"""T12 — Export format (archival + schema versioning, row 67).

Observation/action tensors are exported as npz (primary) or safetensors
(optional when the `safetensors` package is importable — installed in this env).
The export records ObsSchemaVersion / ACTION_FORMAT_VERSION and loading
refuses mismatched checkpoints (hard error, never silent). Efficiency is not a
v1 requirement: farm and trainer are colocated on one box (row 67), so the
format is for archival replay and schema audit.

Determinism: no wall-clock fields are written; two equal bundles produce
byte-comparable arrays. safetensors metadata values are strings; the npz meta
cell is a 1-element JSON string array for transparency.
"""

from __future__ import annotations

import json
import os
from dataclasses import dataclass
from pathlib import Path

import numpy as np

import ml.schema as schema

_NPZ_META_KEY = "__meta__"


@dataclass(frozen=True)
class ExportBundle:
    """Versioned observation/action tensors for archival replay."""

    schema_version: int
    action_format_version: int
    planes: np.ndarray  # (N, C_SPATIAL, H, W) float32 in [0, 1]
    scalars: np.ndarray  # (N, N_SCALARS) float32 in [0, 1]
    actions_cmd: np.ndarray  # (N,) int64 — enum
    actions_cells: np.ndarray  # (N,) int64 — flat target index (-1 for skip)
    rewards: np.ndarray | None = None  # (N,) float32 or None

    def __post_init__(self) -> None:
        if self.schema_version != schema.OBS_SCHEMA_VERSION:
            raise ValueError(
                f"schema_version {self.schema_version} != frozen "
                f"{schema.OBS_SCHEMA_VERSION}: refusing to export"
            )
        if self.action_format_version != schema.ACTION_FORMAT_VERSION:
            raise ValueError(
                f"action_format_version {self.action_format_version} != frozen "
                f"{schema.ACTION_FORMAT_VERSION}: refusing to export"
            )
        n = self.planes.shape[0]
        if self.planes.shape != (n, schema.C_SPATIAL, schema.H, schema.W):
            raise ValueError(
                f"planes shape {self.planes.shape} != ({n}, C_SPATIAL={schema.C_SPATIAL}, H={schema.H}, W={schema.W})"
            )
        if self.scalars.shape != (n, schema.N_SCALARS):
            raise ValueError(f"scalars shape {self.scalars.shape} != ({n}, N_SCALARS={schema.N_SCALARS})")
        if self.actions_cmd.shape != (n,) or self.actions_cells.shape != (n,):
            raise ValueError("action arrays must be (N,)")
        if self.rewards is not None and self.rewards.shape != (n,):
            raise ValueError("rewards must be (N,)")

    def arrays(self) -> dict:
        out = {
            "planes": self.planes.astype(np.float32),
            "scalars": self.scalars.astype(np.float32),
            "actions_cmd": self.actions_cmd.astype(np.int64),
            "actions_cells": self.actions_cells.astype(np.int64),
        }
        if self.rewards is not None:
            out["rewards"] = self.rewards.astype(np.float32)
        return out

    def metadata(self, fmt: str) -> dict:
        return {
            "format": fmt,
            "schema_version": self.schema_version,
            "action_format_version": self.action_format_version,
            "n_envs": int(self.planes.shape[0]),
            "spatial_shape": "5x150x200",
        }


def save_npz(path: str | os.PathLike, bundle: ExportBundle) -> Path:
    """Write an npz archive; format is self-describing via embedded __meta__."""
    path = Path(path)
    meta = bundle.metadata("npz")
    arrays = bundle.arrays()
    arrays[_NPZ_META_KEY] = np.array([json.dumps(meta)], dtype=object)
    np.savez(str(path), **arrays)
    return path


def load_npz(path: str | os.PathLike,
             expected_schema_version: int = schema.OBS_SCHEMA_VERSION) -> ExportBundle:
    """Load an npz archive; mismatched schema_version is a hard error."""
    path = Path(path)
    raw = np.load(str(path), allow_pickle=True)
    try:
        meta = json.loads(str(raw[_NPZ_META_KEY][0]))
    except Exception as exc:
        raise ValueError(f"npz is missing embedded metadata: {path}") from exc
    if int(meta.get("schema_version", -1)) != expected_schema_version:
        raise ValueError(
            f"schema_version mismatch: archive says {meta.get('schema_version')!r}, "
            f"expected {expected_schema_version}: refusing to load"
        )
    if int(meta.get("action_format_version", -1)) != schema.ACTION_FORMAT_VERSION:
        raise ValueError(
            f"action_format_version mismatch: archive says "
            f"{meta.get('action_format_version')!r}: refusing to load"
        )
    if str(meta.get("format", "")) != "npz":
        raise ValueError(f"unsupported archive format in metadata: {meta.get('format')!r}")
    return ExportBundle(
        schema_version=int(meta["schema_version"]),
        action_format_version=int(meta["action_format_version"]),
        planes=np.asarray(raw["planes"], dtype=np.float32),
        scalars=np.asarray(raw["scalars"], dtype=np.float32),
        actions_cmd=np.asarray(raw["actions_cmd"], dtype=np.int64),
        actions_cells=np.asarray(raw["actions_cells"], dtype=np.int64),
        rewards=np.asarray(raw["rewards"], dtype=np.float32) if "rewards" in raw else None,
    )


def save_safetensors(path: str | os.PathLike, bundle: ExportBundle) -> Path:
    """Write a .safetensors archive (optional path; requires safetensors)."""
    try:
        from safetensors.numpy import save_file as _save_file
        from safetensors.numpy import safe_open as _safe_open  # noqa: F401
    except ImportError as exc:
        raise ImportError(
            "safetensors export requires the `safetensors` package "
            "(pip install safetensors); use save_npz instead"
        ) from exc
    path = Path(path)
    arrays = bundle.arrays()
    arrays["actions_cmd"] = arrays["actions_cmd"].astype(np.int64)
    meta = bundle.metadata("safetensors")
    metadata_str = {k: str(v) for k, v in meta.items()}
    _save_file(arrays, str(path), metadata=metadata_str)
    return path


def load_safetensors(path: str | os.PathLike,
                     expected_schema_version: int = schema.OBS_SCHEMA_VERSION) -> ExportBundle:
    """Load a .safetensors archive; mismatched schema_version is a hard error."""
    try:
        from safetensors.numpy import load_file as _load_file
        from safetensors.numpy import safe_open as _safe_open
    except ImportError as exc:
        raise ImportError(
            "safetensors load requires the `safetensors` package "
            "(pip install safetensors); use load_npz instead"
        ) from exc
    path = Path(path)
    with _safe_open(str(path), framework="np") as f:
        metadata_str = f.metadata() or {}
    if int(metadata_str.get("schema_version", "-1")) != expected_schema_version:
        raise ValueError(
            f"schema_version mismatch: archive says "
            f"{metadata_str.get('schema_version')!r}, expected {expected_schema_version}: refusing to load"
        )
    if int(metadata_str.get("action_format_version", "-1")) != schema.ACTION_FORMAT_VERSION:
        raise ValueError(
            f"action_format_version mismatch: archive says "
            f"{metadata_str.get('action_format_version')!r}: refusing to load"
        )
    if metadata_str.get("format") != "safetensors":
        raise ValueError(f"unsupported archive format in metadata: {metadata_str.get('format')!r}")
    arrays = _load_file(str(path))
    return ExportBundle(
        schema_version=int(metadata_str["schema_version"]),
        action_format_version=int(metadata_str["action_format_version"]),
        planes=np.asarray(arrays["planes"], dtype=np.float32),
        scalars=np.asarray(arrays["scalars"], dtype=np.float32),
        actions_cmd=np.asarray(arrays["actions_cmd"], dtype=np.int64),
        actions_cells=np.asarray(arrays["actions_cells"], dtype=np.int64),
        rewards=np.asarray(arrays["rewards"], dtype=np.float32) if "rewards" in arrays else None,
    )


def save_weights_safetensors(path: str | os.PathLike,
                             arrays: dict,
                             metadata_extra: dict | None = None) -> Path:
    """Write a weight-tensor dict (fp32/fp16/emulated-NVFP4 codes+scales) as safetensors.

    Unlike the archival ExportBundle path, this format is NOT schema-versioned:
    weights are model-side and must remain loadable regardless of the frozen
    observation schema. The `kind` metadata key ("weights") distinguishes this
    archive from the observation/action ExportBundle safetensors archives.
    Keys must be valid safetensors keys (no spaces) — validated here.

    Shape contract: one numpy array per weight tensor, plus (NVFP4 emulated)
    one flat uint8 codes array per weight tensor and one per-block float32
    scales array per weight tensor (flat, unreshaped).
    """
    try:
        from safetensors.numpy import save_file as _save_file
    except ImportError as exc:
        raise ImportError(
            "safetensors export requires the `safetensors` package "
            "(pip install safetensors); use npz instead"
        ) from exc
    path = Path(path)
    for key in arrays:
        if not isinstance(key, str) or not key or " " in key or "\x00" in key:
            raise ValueError(f"invalid safetensors array key: {key!r}")
        arr = np.asarray(arrays[key])
        if arr.dtype not in (np.float32, np.float16, np.float64, np.uint8, np.int8, np.int16, np.int32, np.int64, np.uint16):
            raise ValueError(f"unsupported dtype for weight array {key!r}: {arr.dtype}")
    metadata = {"format": "safetensors", "kind": "weights"}
    if metadata_extra:
        metadata.update({str(k): str(v) for k, v in metadata_extra.items()})
    _save_file(arrays, str(path), metadata=metadata)
    return path


def load_weights_safetensors(path: str | os.PathLike) -> tuple[dict, dict]:
    """Load a weights safetensors archive. Returns (arrays, metadata).

    Raises ValueError if the archive is not a weights archive or is corrupt.
    """
    try:
        from safetensors.numpy import load_file as _load_file, safe_open as _safe_open
    except ImportError as exc:
        raise ImportError(
            "safetensors load requires the `safetensors` package "
            "(pip install safetensors)"
        ) from exc
    path = Path(path)
    with _safe_open(str(path), framework="np") as f:
        metadata = f.metadata() or {}
    if metadata.get("format") != "safetensors" or metadata.get("kind") != "weights":
        raise ValueError(
            "not a weights safetensors archive (format/kind mismatch): "
            f"format={metadata.get('format')!r} kind={metadata.get('kind')!r}"
        )
    arrays = _load_file(str(path))
    return arrays, metadata
