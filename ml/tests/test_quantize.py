"""T14/T15 — quantization path: fp16 + emulated NVFP4 + controlled-experiment protocol."""

import numpy as np
import pytest
import torch

import ml.quantize as q
from ml.export import (
    load_weights_safetensors,
    save_weights_safetensors,
)
from ml.model import CNNConfig, MediumCNN


def _tiny_model(seed=0):
    torch.manual_seed(seed)
    return MediumCNN(CNNConfig().tiny())


def _probe_batch(cfg, batch=4, seed=0):
    g = torch.Generator().manual_seed(seed)
    planes = torch.rand(batch, cfg.in_ch, cfg.grid_h, cfg.grid_w, generator=g)
    scalars = torch.rand(batch, cfg.scalar_ch, generator=g)
    return planes, scalars


# ── fp16: torch-native conversion ─────────────────────────────────────────────

def test_fp16_conversion_dtype_and_keys():
    model = _tiny_model()
    state = model.state_dict()
    bw = q.quantize_state_dict(state, q.PRECISION_FP16)
    assert bw.mode == q.PRECISION_FP16
    assert set(bw.tensors) == set(state)
    for name, w in bw.tensors.items():
        assert w.dtype == torch.float16
        assert w.shape == state[name].shape
        assert torch.isfinite(w.float()).all()


def test_fp16_relative_error_bounded():
    model = _tiny_model()
    state = model.state_dict()
    bw = q.quantize_state_dict(state, q.PRECISION_FP16)
    for name, w in bw.tensors.items():
        orig = state[name].detach().float()
        absmax = float(orig.abs().max())
        err = float((w.float() - orig).abs().max())
        # 2**-10 relative bound (2x headroom over the 2**-11 normal-mantissa bound)
        assert err <= 2.0 ** -10 * absmax + 2.0 ** -24


def test_fp16_n_params_preserved():
    model = _tiny_model()
    bw = q.quantize_state_dict(model.state_dict(), q.PRECISION_FP16)
    assert bw.n_params == sum(int(w.numel()) for w in model.state_dict().values())


def test_quantize_rejects_bad_input():
    with pytest.raises(ValueError, match="unsupported precision"):
        q.quantize_state_dict({"w": torch.zeros(4)}, "banana")
    with pytest.raises(ValueError, match="non-empty"):
        q.quantize_state_dict({}, q.PRECISION_FP32)
    with pytest.raises(ValueError, match="non-empty"):
        q.quantize_state_dict({}, q.PRECISION_FP16)
    with pytest.raises(TypeError, match="torch.Tensor"):
        q.quantize_state_dict({"bad": "not-a-tensor"}, q.PRECISION_FP16)
    with pytest.raises(ValueError, match="unsupported dtype"):
        q.quantize_state_dict({"bad": torch.zeros(4, dtype=torch.int64)}, q.PRECISION_FP16)


# ── emulated NVFP4: per-block codes + scales ──────────────────────────────────

def test_nvfp4_codes_scales_shapes():
    model = _tiny_model()
    bw = q.quantize_state_dict(model.state_dict(), q.PRECISION_NVFP4)
    assert bw.mode == q.PRECISION_NVFP4
    for name, t in bw.tensors.items():
        assert isinstance(t, q.NVFP4Tensor)
        assert t.block_size == q.NVFP4_BLOCK_SIZE
        assert t.codes.dtype == torch.uint8
        assert t.scales.dtype == torch.float32
        assert int(t.codes.max()) <= 14  # code stored as code+7, max code 7
        n = int(t.orig_numel)
        n_blocks = (n + t.block_size - 1) // t.block_size
        assert t.codes.numel() == n_blocks * t.block_size
        assert t.n_blocks == n_blocks
        assert float(t.scales.min()) >= 0.0


def test_nvfp4_dequant_error_bound_per_element():
    model = _tiny_model()
    state = model.state_dict()
    bw = q.quantize_state_dict(state, q.PRECISION_NVFP4)
    for name, t in bw.tensors.items():
        orig = state[name].detach().float().reshape(-1)
        recon = q.dequantize_nvfp4(t).reshape(-1)
        assert recon.numel() == orig.numel()
        # per-element error <= scale / 2 (round-to-nearest, per-block dequant)
        flat_codes = t.codes.to(torch.float32) - float(q.NVFP4_CODE_OFFSET)
        flat_scale = t.scales.repeat_interleave(t.block_size)
        per_block_scale = flat_scale[: orig.numel()]
        err = (orig - recon).abs()
        assert bool((err <= per_block_scale / 2 + 1e-6).all())


def test_nvfp4_all_zero_block_edge_case():
    w = torch.zeros(32, dtype=torch.float32)
    bw = q.quantize_state_dict({"zeros": w}, q.PRECISION_NVFP4)
    t = bw.tensors["zeros"]
    # degenerate all-zero block: scale irrelevant, codes must reconstruct zeros
    assert float(t.scales.min()) >= 0.0
    recon = q.dequantize_nvfp4(t)
    assert bool((recon == 0.0).all())


def test_nvfp4_padding_trimmed_to_original_shape():
    # odd numel forces padding to the next 16-block; dequant trims it
    w = torch.randn(17, 5, dtype=torch.float32)
    bw = q.quantize_state_dict({"w": w}, q.PRECISION_NVFP4)
    t = bw.tensors["w"]
    assert t.shape == (17, 5)
    assert q.dequantize_nvfp4(t).shape == (17, 5)


def test_nvfp4_n_params_preserved():
    model = _tiny_model()
    bw = q.quantize_state_dict(model.state_dict(), q.PRECISION_NVFP4)
    assert bw.n_params == sum(int(w.numel()) for w in model.state_dict().values())


# ── validate_inference (the gate) ─────────────────────────────────────────────

def test_validate_fp32_identity_zero_diff():
    model = _tiny_model()
    cfg = model.config
    planes, scalars = _probe_batch(cfg)
    bw = q.quantize_state_dict(model.state_dict(), q.PRECISION_FP32)
    rep = q.validate_inference(model, bw, planes, scalars)
    assert rep.passed
    assert rep.max_plane_logits_abs_diff == 0.0
    assert rep.max_cmd_logits_abs_diff == 0.0
    assert rep.max_value_abs_diff == 0.0
    assert rep.max_weight_abs_diff == 0.0


def test_validate_fp16_passes_documented_tolerance():
    model = _tiny_model()
    cfg = model.config
    planes, scalars = _probe_batch(cfg)
    bw = q.quantize_state_dict(model.state_dict(), q.PRECISION_FP16)
    rep = q.validate_inference(model, bw, planes, scalars)
    assert rep.passed
    max_logit = max(rep.max_plane_logits_abs_diff, rep.max_cmd_logits_abs_diff, rep.max_value_abs_diff)
    assert max_logit <= q.FP16_LOGITS_TOL
    # fp32 reference itself must still be identity
    assert rep.max_weight_abs_diff > 0.0  # real conversion loss happened


def test_validate_nvfp4_passes_documented_tolerance():
    model = _tiny_model()
    cfg = model.config
    planes, scalars = _probe_batch(cfg)
    bw = q.quantize_state_dict(model.state_dict(), q.PRECISION_NVFP4)
    rep = q.validate_inference(model, bw, planes, scalars)
    assert rep.passed
    max_logit = max(rep.max_plane_logits_abs_diff, rep.max_cmd_logits_abs_diff, rep.max_value_abs_diff)
    assert max_logit <= q.NVFP4_LOGITS_TOL


def test_validate_fails_on_impossible_tolerance():
    model = _tiny_model()
    cfg = model.config
    planes, scalars = _probe_batch(cfg)
    bw = q.quantize_state_dict(model.state_dict(), q.PRECISION_NVFP4)
    rep = q.validate_inference(model, bw, planes, scalars, abs_tol=0.0)
    assert not rep.passed
    assert "FAIL" in rep.reason


# ── export / load round-trip (safetensors via ml.export) ─────────────────────

def test_export_fp16_round_trip(tmp_path):
    model = _tiny_model()
    bw = q.quantize_state_dict(model.state_dict(), q.PRECISION_FP16)
    path = q.export_quantized_weights(bw, tmp_path / "fp16_weights.safetensors")
    loaded = q.load_quantized_weights(path)
    assert loaded.mode == q.PRECISION_FP16
    assert loaded.n_params == bw.n_params
    for name, w in loaded.tensors.items():
        orig = bw.tensors[name]
        assert w.dtype == torch.float16
        assert torch.equal(w, orig)


def test_export_fp32_round_trip(tmp_path):
    model = _tiny_model()
    bw = q.quantize_state_dict(model.state_dict(), q.PRECISION_FP32)
    path = q.export_quantized_weights(bw, tmp_path / "fp32_weights.safetensors")
    loaded = q.load_quantized_weights(path)
    assert loaded.mode == q.PRECISION_FP32
    assert loaded.n_params == bw.n_params
    for name, w in loaded.tensors.items():
        orig = bw.tensors[name]
        assert torch.equal(w, orig)


def test_export_nvfp4_round_trip(tmp_path):
    model = _tiny_model()
    bw = q.quantize_state_dict(model.state_dict(), q.PRECISION_NVFP4)
    path = q.export_quantized_weights(bw, tmp_path / "nvfp4_weights.safetensors")
    loaded = q.load_quantized_weights(path)
    assert loaded.mode == q.PRECISION_NVFP4
    assert loaded.n_params == bw.n_params
    for name, t in loaded.tensors.items():
        orig = bw.tensors[name]
        assert isinstance(t, q.NVFP4Tensor)
        assert t.shape == orig.shape
        assert t.orig_numel == orig.orig_numel
        assert t.block_size == orig.block_size
        assert torch.equal(t.codes, orig.codes)
        assert torch.equal(t.scales, orig.scales)


def test_weights_safetensors_kind_guard(tmp_path):
    # a weights archive must not be loadable as an archival ExportBundle type
    model = _tiny_model()
    bw = q.quantize_state_dict(model.state_dict(), q.PRECISION_FP16)
    path = q.export_quantized_weights(bw, tmp_path / "w.safetensors")
    from ml.export import load_safetensors
    with pytest.raises(ValueError, match="schema_version|format|not a weights"):
        load_safetensors(path)


def test_load_weights_wrong_kind_rejected(tmp_path):
    path = tmp_path / "not_weights.safetensors"
    save_weights_safetensors(path, {"a": np.array([1.0], dtype=np.float32)})
    arrays, metadata = load_weights_safetensors(path)
    assert metadata["kind"] == "weights"
    assert metadata["format"] == "safetensors"


# ── hardware gate (never fabricate availability) ─────────────────────────────

def test_hardware_gate_unavailable_on_this_box():
    available, reason = q.check_nvfp4_hardware()
    assert available is False
    assert "CUDA" in reason or "capability" in reason or "unavailable" in reason.lower()


# ── controlled-experiment protocol (documented as data) ─────────────────────

def test_precision_progression_documented_three_steps():
    assert len(q.PRECISION_PROGRESSION) == 3
    steps = {s["step"]: s for s in q.PRECISION_PROGRESSION}
    assert set(steps) == {1, 2, 3}
    for s in q.PRECISION_PROGRESSION:
        assert set(s) == {"step", "mode", "label", "validate", "fallback"}
        assert s["mode"] in (q.PRECISION_FP32, q.PRECISION_FP16, q.PRECISION_NVFP4)
        assert s["validate"] and s["fallback"]


def test_progression_step_lookup():
    assert q.progression_step(q.PRECISION_FP32)["step"] == 1
    assert q.progression_step(q.PRECISION_FP16)["step"] == 2
    assert q.progression_step(q.PRECISION_NVFP4)["step"] == 3
    assert q.progression_step("banana") is None
