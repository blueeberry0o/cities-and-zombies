"""T13 — divergence artifact: command sequence + snapshots, tensor diff."""

import numpy as np
import pytest

import ml.schema as schema
from ml.divergence import DivergenceArtifact, TensorDiff


def _artifact(seed=0, commands=1, snapshots=1):
    rng = np.random.default_rng(seed)
    art = DivergenceArtifact(env_id=1, seed=42, params_hash="deadbeef", outcome="horizon",
                             final_score=100.0)
    for i in range(snapshots):
        planes = rng.random((schema.C_SPATIAL, schema.H, schema.W)).astype(np.float32)
        art.record_snapshot(i * 5, planes)
    for i in range(commands):
        art.record_command(i * 5, schema.ACTION_MOVE_TO, i % schema.W, i % schema.H)
    return art


def test_identical_artifacts_diff_clean():
    a, b = _artifact(0), _artifact(0)
    d = a.diff(b)
    assert d.is_identical
    assert d.snapshot_mismatches == []
    assert d.command_mismatches == []
    assert d.max_abs_diff_overall == 0.0
    assert d.n_snapshots == 1 and d.n_commands == 1


def test_snapshot_mismatch_detected():
    a = _artifact(0)
    c = DivergenceArtifact(env_id=1, seed=42)
    c.record_snapshot(0, np.ones((schema.C_SPATIAL, schema.H, schema.W), dtype=np.float32))
    c.record_command(0, schema.ACTION_MOVE_TO, 0, 0)
    d = a.diff(c)
    assert not d.is_identical
    assert len(d.snapshot_mismatches) == 1
    assert d.snapshot_mismatches[0].index == 0
    assert d.snapshot_mismatches[0].max_abs_diff > 0
    assert d.max_abs_diff_overall > 0


def test_command_mismatch_detected():
    a = _artifact(0)
    b = _artifact(0)
    b2 = DivergenceArtifact(env_id=1, seed=42)
    b2.record_command(0, schema.ACTION_BUILD_WALL, 0, 0)  # different command
    d = a.diff(b2)
    assert not d.is_identical
    assert len(d.command_mismatches) == 1
    m = d.command_mismatches[0]
    assert m.cmd_expected == a.commands[0].cmd
    assert m.cmd_actual == schema.ACTION_BUILD_WALL


def test_count_mismatch_forces_not_identical():
    a = _artifact(0, snapshots=2)
    b = _artifact(0, snapshots=1)
    d = a.diff(b)
    assert not d.is_identical


def test_schema_version_mismatch_hard_error():
    # Constructor rejects a mismatched schema version outright.
    with pytest.raises(ValueError):
        DivergenceArtifact(schema_version=99)
    with pytest.raises(ValueError):
        DivergenceArtifact.from_dict({"schema_version": 99, "commands": [], "snapshots": []})
    # Diff-time defense-in-depth: same-version pair diffs fine; mutating an
    # attribute to mismatch must raise (the artifact class is mutable by design).
    a = _artifact(0)
    b = _artifact(0)
    b.schema_version = 99
    with pytest.raises(ValueError, match="schema_version"):
        a.diff(b)


def test_command_validation_target_required():
    art = DivergenceArtifact()
    with pytest.raises(ValueError):
        art.record_command(0, schema.ACTION_MOVE_TO)          # missing target
    with pytest.raises(ValueError):
        art.record_command(0, schema.ACTION_SKIP, 0, 0)         # skip + target
    with pytest.raises(ValueError):
        art.record_command(0, schema.ACTION_MOVE_TO, 200, 0)    # x out of bounds


def test_snapshot_validation_shape_and_range():
    art = DivergenceArtifact()
    with pytest.raises(ValueError):
        art.record_snapshot(0, np.zeros((5, 10, 10), dtype=np.float32))  # wrong shape
    with pytest.raises(ValueError):
        art.record_snapshot(0, np.full((5, 150, 200), 2.0, dtype=np.float32))  # out of range


def test_monotone_tick_order_enforced():
    art = DivergenceArtifact()
    art.record_snapshot(5, np.zeros((schema.C_SPATIAL, schema.H, schema.W), dtype=np.float32))
    with pytest.raises(ValueError, match="monotone"):
        art.record_snapshot(3, np.zeros((schema.C_SPATIAL, schema.H, schema.W), dtype=np.float32))
    art3 = DivergenceArtifact()
    art3.record_command(5, schema.ACTION_SKIP)
    with pytest.raises(ValueError, match="monotone"):
        art3.record_command(3, schema.ACTION_SKIP)
    # equal ticks are allowed (non-decreasing)
    art4 = DivergenceArtifact()
    art4.record_command(5, schema.ACTION_SKIP)
    art4.record_command(5, schema.ACTION_SKIP)


def test_to_dict_from_dict_round_trip():
    art = _artifact(1, commands=2, snapshots=2)
    data = art.to_dict()
    rebuilt = DivergenceArtifact.from_dict(data)
    assert rebuilt.env_id == art.env_id
    assert rebuilt.seed == art.seed
    assert rebuilt.schema_version == art.schema_version
    assert len(rebuilt.commands) == len(art.commands)
    assert len(rebuilt.snapshots) == len(art.snapshots)
    assert rebuilt.commands[0].cmd == art.commands[0].cmd
    assert rebuilt.commands[0].target_x == art.commands[0].target_x
    np.testing.assert_allclose(rebuilt.snapshots[0].planes, art.snapshots[0].planes, atol=1e-6)
    d = art.diff(rebuilt)
    assert d.is_identical


def test_empty_artifacts_identical():
    a = DivergenceArtifact()
    b = DivergenceArtifact()
    assert a.diff(b).is_identical
    assert a.snapshot_ticks() == []
    assert a.snapshot_indices == []
