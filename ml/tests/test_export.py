"""T12 — export format: npz + safetensors archival with schema-version gating."""

import numpy as np
import pytest

import ml.schema as schema
from ml.export import (
    ExportBundle,
    load_npz,
    load_safetensors,
    save_npz,
    save_safetensors,
)


def _bundle(N=1, seed=0, with_rewards=True):
    rng = np.random.default_rng(seed)
    return ExportBundle(
        schema_version=schema.OBS_SCHEMA_VERSION,
        action_format_version=schema.ACTION_FORMAT_VERSION,
        planes=rng.random((N, schema.C_SPATIAL, schema.H, schema.W)).astype(np.float32),
        scalars=rng.random((N, schema.N_SCALARS)).astype(np.float32),
        actions_cmd=np.array([schema.ACTION_MOVE_TO] * N + [schema.ACTION_DEMOLISH] * 0, dtype=np.int64)[:N],
        actions_cells=np.arange(N, dtype=np.int64) % 100,
        rewards=rng.random((N,)).astype(np.float32) if with_rewards else None,
    )


def test_npz_round_trip_identical_tensors(tmp_path):
    bundle = _bundle()
    path = save_npz(tmp_path / "archival.npz", bundle)
    loaded = load_npz(path)
    assert loaded.schema_version == schema.OBS_SCHEMA_VERSION
    assert loaded.action_format_version == schema.ACTION_FORMAT_VERSION
    np.testing.assert_allclose(loaded.planes, bundle.planes, atol=1e-6)
    np.testing.assert_allclose(loaded.scalars, bundle.scalars, atol=1e-6)
    np.testing.assert_array_equal(loaded.actions_cmd, bundle.actions_cmd)
    np.testing.assert_array_equal(loaded.actions_cells, bundle.actions_cells)
    np.testing.assert_allclose(loaded.rewards, bundle.rewards, atol=1e-6)


def test_npz_mismatched_schema_version_hard_error(tmp_path):
    path = save_npz(tmp_path / "archival.npz", _bundle())
    with pytest.raises(ValueError, match="schema_version"):
        load_npz(path, expected_schema_version=999)


def test_npz_without_rewards_round_trips(tmp_path):
    bundle = _bundle(with_rewards=False)
    path = save_npz(tmp_path / "archival.npz", bundle)
    loaded = load_npz(path)
    assert loaded.rewards is None


def test_bundle_rejects_mismatched_schema_at_construct_time():
    with pytest.raises(ValueError, match="schema_version"):
        ExportBundle(
            schema_version=2,  # mismatched at source
            action_format_version=schema.ACTION_FORMAT_VERSION,
            planes=np.zeros((1, schema.C_SPATIAL, schema.H, schema.W), dtype=np.float32),
            scalars=np.zeros((1, schema.N_SCALARS), dtype=np.float32),
            actions_cmd=np.zeros((1,), dtype=np.int64),
            actions_cells=np.zeros((1,), dtype=np.int64),
        )


def test_bundle_rejects_bad_planes_shape():
    with pytest.raises(ValueError, match="planes"):
        ExportBundle(
            schema_version=schema.OBS_SCHEMA_VERSION,
            action_format_version=schema.ACTION_FORMAT_VERSION,
            planes=np.zeros((1, 5, 10, 10), dtype=np.float32),  # wrong grid
            scalars=np.zeros((1, schema.N_SCALARS), dtype=np.float32),
            actions_cmd=np.zeros((1,), dtype=np.int64),
            actions_cells=np.zeros((1,), dtype=np.int64),
        )


def test_safetensors_round_trip_identical_tensors(tmp_path):
    st = pytest.importorskip("safetensors")
    bundle = _bundle(seed=3)
    path = save_safetensors(tmp_path / "archival.safetensors", bundle)
    loaded = load_safetensors(path)
    assert loaded.schema_version == schema.OBS_SCHEMA_VERSION
    np.testing.assert_allclose(loaded.planes, bundle.planes, atol=1e-6)
    np.testing.assert_allclose(loaded.scalars, bundle.scalars, atol=1e-6)
    np.testing.assert_array_equal(loaded.actions_cmd, bundle.actions_cmd)
    np.testing.assert_array_equal(loaded.actions_cells, bundle.actions_cells)
    np.testing.assert_allclose(loaded.rewards, bundle.rewards, atol=1e-6)


def test_safetensors_mismatched_schema_version_hard_error(tmp_path):
    pytest.importorskip("safetensors")
    path = save_safetensors(tmp_path / "archival.safetensors", _bundle(seed=2))
    with pytest.raises(ValueError, match="schema_version"):
        load_safetensors(path, expected_schema_version=999)


def test_both_formats_load_same_bundle(tmp_path):
    pytest.importorskip("safetensors")
    bundle = _bundle(seed=7)
    loaded_npz = load_npz(save_npz(tmp_path / "a.npz", bundle))
    loaded_st = load_safetensors(save_safetensors(tmp_path / "b.safetensors", bundle))
    np.testing.assert_allclose(loaded_npz.planes, loaded_st.planes, atol=1e-6)
    np.testing.assert_allclose(loaded_npz.rewards, loaded_st.rewards, atol=1e-6)
    np.testing.assert_array_equal(loaded_npz.actions_cmd, loaded_st.actions_cmd)


# ── weights safetensors path (T14/T15) ───────────────────────────────────────

def test_weights_safetensors_round_trip(tmp_path):
    from ml.export import load_weights_safetensors, save_weights_safetensors
    arrays = {
        "conv1_weight": np.array([1.0, 2.0, 3.0], dtype=np.float32),
        "conv1_scales": np.array([0.1, 0.2], dtype=np.float32),
        "conv1_codes": np.array([7, 6, 5, 4], dtype=np.uint8),
    }
    path = save_weights_safetensors(
        tmp_path / "w.safetensors", arrays,
        metadata_extra={"precision": "fp16", "num_params": "3"},
    )
    loaded, metadata = load_weights_safetensors(path)
    assert metadata["kind"] == "weights"
    assert metadata["format"] == "safetensors"
    assert metadata["precision"] == "fp16"
    assert np.array_equal(loaded["conv1_weight"], arrays["conv1_weight"])
    assert np.array_equal(loaded["conv1_codes"], arrays["conv1_codes"])


def test_weights_safetensors_rejects_bad_key(tmp_path):
    from ml.export import save_weights_safetensors
    with pytest.raises(ValueError, match="invalid safetensors array key"):
        save_weights_safetensors(tmp_path / "w.safetensors",
                                 {"bad key": np.zeros(4, dtype=np.float32)})


def test_weights_safetensors_rejects_unsupported_dtype(tmp_path):
    from ml.export import save_weights_safetensors
    with pytest.raises(ValueError, match="unsupported dtype"):
        save_weights_safetensors(tmp_path / "w.safetensors",
                                 {"w": np.zeros(4, dtype=np.bool_)})


def test_weights_archive_not_loadable_as_archival_bundle(tmp_path):
    from ml.export import load_safetensors, save_weights_safetensors
    path = save_weights_safetensors(
        tmp_path / "w.safetensors",
        {"a": np.array([1.0], dtype=np.float32)},
        metadata_extra={"precision": "fp16"},
    )
    with pytest.raises(ValueError):
        load_safetensors(path)


def test_weights_archive_kind_guard(tmp_path):
    # an observation/action archival bundle is NOT a weights archive
    from ml.export import load_weights_safetensors
    bundle = _bundle()
    path = save_safetensors(tmp_path / "archival.safetensors", bundle)
    with pytest.raises(ValueError, match="not a weights"):
        load_weights_safetensors(path)
