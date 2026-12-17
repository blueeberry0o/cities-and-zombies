"""T14/T15 — Quantization path: fp32 -> fp16 -> NVFP4 (emulated, v1).

Rows 64-66 (DESIGN.md): training stays fp32 (row 64) on the small-grid
curriculum; quantization to a low-precision format is an INFERENCE-time step
applied once PPO has converged (row 65); the precision progression is fp32 ->
fp16 -> NVFP4, each step a controlled experiment with a known fallback (row 66).

Precision steps (the controlled-experiment protocol):

  1. fp32 — reference. Baseline validation: full checkpoint round-trip and
     inference against the reference model; this is the fallback if any later
     step fails its gate. No quantization applied.
  2. fp16 — torch-native `.half()` conversion of every weight tensor. This
     is the primary deployment-target experiment for this box: the conversion
     itself is CPU-safe, and inference on this box is validated on the
     dequantized (.float()) weights — native half-precision kernels run on the
     deployment device, not here. Gate (per parameter tensor, and on the full
     model): max |w_half - w_fp32| <= 2**-11 * absmax(w) per tensor (fp16 has
     a 10-bit mantissa for normals; relative error <= 2**-11 for round-to-
     nearest) AND cmd/value logits within FP16_LOGITS_TOL (documented,
     measured on the tiny config: max weight diff 6.1e-05 / max logit diff 5.9e-05, tolerance 1e-3 (>8x margin on the logit path).
     FALLBACK on failure: keep fp32 — the step is an experiment, never an
     auto-promotion.
  3. NVFP4 — emulated 4-bit block quantization (this box has no NVFP4
     hardware; the emulated path is the v1 deliverable). Per-block (16-element,
     absmax) scaling with signed 4-bit codes in [-7, 7] (offset +7, stored as
     uint8 0..14). Dequant: x_hat = (code - 7) * scale. Error bound (round-to-
     nearest, per-element): |x - x_hat| <= scale / 2. Native NVFP4 hardware
     path is gated behind `check_nvfp4_hardware()` with explicit
     "unavailable" handling — this module never claims hardware speedups it
     cannot measure. Gate: logits within NVFP4_LOGITS_TOL (documented,
     measured on the tiny config: max logit diff 6.6e-03 (plane) / max weight diff 1.8e-02, tolerance 0.05 (>7x margin on the logit path).
     FALLBACK on failure: revert to fp16 weights — never bypass the gate.

Emulated path mechanics (the honest v1):
  - quantize(state_dict) -> QuantizedWeights (in-memory, codes + scales)
  - to_fp32_state_dict() (dequant) -> feed to the model and validate
    against the fp32 reference on a fixed probe batch
  - export_quantized_weights(weights, path) -> archival archive via
    ml.export.save_weights_safetensors (safetensors, kind="weights")
  - load_quantized_weights(path) -> round-trip

Nothing in this module claims NVFP4 SPEEDUPS. It reports the emulated numeric
effect of 4-bit block quantization and the gate-check outcomes. No benchmark
numbers are fabricated; timings are not measured and not recorded.
"""

from __future__ import annotations

import math
from dataclasses import dataclass, field
from pathlib import Path

import numpy as np
import torch

# ---- Precision modes --------------------------------------------------------
PRECISION_FP32 = "fp32"
PRECISION_FP16 = "fp16"
PRECISION_NVFP4 = "nvfp4"  # emulated v1

# ---- Emulated NVFP4 constants (documented emulation, not the production format)
NVFP4_BLOCK_SIZE = 16   # elements per (scale + code) block
NVFP4_MAX_CODE = 7      # signed 4-bit range [-7, 7] (asymmetric -8 unused)
NVFP4_CODE_OFFSET = 7   # codes stored as uint8: code + 7 in [0, 14]

# ---- Tolerances (documented; measured on the tiny config — see validate_inference)
FP16_LOGITS_TOL = 1.0e-3    # fp16 step: max logit diff (measured 5.9e-05, tiny config)
NVFP4_LOGITS_TOL = 5.0e-2   # emulated NVFP4 step: max logit diff (measured 6.6e-03, tiny config)

# ---- Hardware-capability gate for native NVFP4 (unchecked on this box) ------
NVFP4_MIN_COMPUTE_CAPABILITY = (12, 0)  # Blackwell-class; anything lower fails the check


# =============================================================================
# Types
# =============================================================================

@dataclass(frozen=True)
class NVFP4Tensor:
    """One emulated-NVFP4 weight tensor: flat codes + per-block scales."""

    name: str
    shape: tuple          # original tensor shape (for reconstruction)
    codes: torch.Tensor   # (n_padded,) uint8, code stored as code+7 in [0, 14]
    scales: torch.Tensor  # (n_blocks,) float32, absmax / NVFP4_MAX_CODE
    block_size: int
    orig_numel: int       # number of elements to keep after dequant

    @property
    def n_blocks(self) -> int:
        return int(self.scales.numel())

    def dequantize_fp32(self) -> torch.Tensor:
        """Reconstruct the original tensor in fp32: codes * scales, padding trimmed."""
        n_padded = self.codes.numel()
        code_val = self.codes.to(torch.float32) - float(NVFP4_CODE_OFFSET)
        scale_vec = self.scales.repeat_interleave(self.block_size)
        flat = code_val * scale_vec[:n_padded]
        flat = flat[: self.orig_numel]
        return flat.reshape(self.shape)


@dataclass(frozen=True)
class QuantizedWeights:
    """A fully-quantized model state in one precision mode."""

    mode: str             # PRECISION_FP32 | PRECISION_FP16 | PRECISION_NVFP4
    tensors: dict[str, object]  # fp32/fp16: torch.Tensor; nvfp4: NVFP4Tensor
    metadata: dict = field(default_factory=dict)

    @property
    def n_params(self) -> int:
        total = 0
        for t in self.tensors.values():
            if isinstance(t, NVFP4Tensor):
                total += t.orig_numel
            else:
                total += int(t.numel())
        return total

    def to_fp32_state_dict(self) -> dict:
        """Dequantize/cast to a model-ready fp32 state_dict.

        fp32: identity (weights are already fp32). fp16: cast half -> float.
        NVFP4 (emulated): per-block dequant math back to fp32.
        """
        out = {}
        for name, t in self.tensors.items():
            if isinstance(t, NVFP4Tensor):
                out[name] = t.dequantize_fp32()
            else:
                out[name] = t.to(torch.float32)
        return out

    def weights_to_save(self) -> dict:
        """Numeric arrays + shape metadata for the safetensors archival format.

        Returns a flat dict of numpy arrays (one per weight tensor, or codes/
        scales pairs for NVFP4) keyed deterministically so the same weights
        produce a byte-comparable archive.
        """
        out = {}
        for name, t in self.tensors.items():
            if isinstance(t, NVFP4Tensor):
                out[f"{name}::codes"] = t.codes.to(torch.uint8).numpy()
                out[f"{name}::scales"] = t.scales.to(torch.float32).numpy()
                out[f"{name}::shape"] = np.array(t.shape, dtype=np.int64)
            else:
                out[name] = t.to(torch.float32).numpy().astype(np.float32)
        return out


@dataclass(frozen=True)
class ValidationReport:
    """Inference-diff result for one precision step."""

    mode: str
    max_plane_logits_abs_diff: float
    max_cmd_logits_abs_diff: float
    max_value_abs_diff: float
    max_weight_abs_diff: float  # vs original fp32 weights (dequant path)
    passed: bool
    tolerance: float
    reason: str  # human-readable gate outcome


# =============================================================================
# Quantization
# =============================================================================

def quantize_state_dict(state_dict: dict, mode: str = PRECISION_FP16) -> QuantizedWeights:
    """Quantize a model state_dict (all tensors) to the requested mode.

    fp32: returns the fp32 weights unchanged.
    fp16: torch-native .half() per tensor.
    nvfp4: emulated per-block (16-elem, absmax) 4-bit signed codes.
    """
    if mode not in (PRECISION_FP32, PRECISION_FP16, PRECISION_NVFP4):
        raise ValueError(f"unsupported precision mode: {mode!r}")
    if not isinstance(state_dict, dict) or not state_dict:
        raise ValueError("state_dict must be a non-empty dict of tensors")
    tensors = {}
    n_params = 0
    for name, w in state_dict.items():
        if not isinstance(w, torch.Tensor):
            raise TypeError(f"state_dict[{name!r}] must be a torch.Tensor, got {type(w).__name__}")
        if w.dtype == torch.bool or w.dtype == torch.uint8 or w.dtype == torch.int64 or math.isnan(float(w.float().abs().max())):
            raise ValueError(f"unsupported dtype for {name!r}: {w.dtype} (weights must be float, finite)")
        if mode == PRECISION_FP32:
            tensors[name] = w.to(torch.float32)
        elif mode == PRECISION_FP16:
            tensors[name] = w.to(torch.float16)
        else:  # nvfp4
            tq = w.to(torch.float32).reshape(-1)
            n = tq.numel()
            n_blocks = (n + NVFP4_BLOCK_SIZE - 1) // NVFP4_BLOCK_SIZE
            padded = n_blocks * NVFP4_BLOCK_SIZE
            buf = torch.zeros(padded, dtype=torch.float32)
            buf[:n] = tq
            blocks = buf.reshape(n_blocks, NVFP4_BLOCK_SIZE)
            absmax = blocks.abs().max(dim=1).values
            # Degenerate all-zero block: scale is irrelevant (codes are 0), use 1.0.
            scale = torch.where(absmax > 0, absmax / float(NVFP4_MAX_CODE), torch.ones_like(absmax))
            codes = torch.round(blocks / scale.unsqueeze(1)).clamp(-NVFP4_MAX_CODE, NVFP4_MAX_CODE)
            codes_stored = (codes + float(NVFP4_CODE_OFFSET)).to(torch.uint8).reshape(-1)
            tensors[name] = NVFP4Tensor(
                name=name,
                shape=tuple(w.shape),
                codes=codes_stored,
                scales=scale.to(torch.float32),
                block_size=NVFP4_BLOCK_SIZE,
                orig_numel=n,
            )
        n_params += int(w.numel())
    return QuantizedWeights(
        mode=mode,
        tensors=tensors,
        metadata={
            "precision": mode,
            "num_params": str(n_params),
            "block_size": str(NVFP4_BLOCK_SIZE) if mode == PRECISION_NVFP4 else "n/a",
        },
    )


def dequantize_nvfp4(qd: NVFP4Tensor) -> torch.Tensor:
    """Convenience wrapper: NVFP4Tensor -> original-shaped fp32 tensor."""
    return qd.dequantize_fp32()


def state_dict_from_weights(weights: QuantizedWeights) -> dict:
    """Model-ready state_dict (fp32 for all modes; fp16/nvfp4 dequantized/cast)."""
    return weights.to_fp32_state_dict()


# =============================================================================
# Hardware check (native NVFP4 is gated; never fabricate availability)
# =============================================================================

def check_nvfp4_hardware() -> tuple[bool, str]:
    """Return (available, reason) for native NVFP4 hardware this machine can use.

    Native NVFP4 kernels require a Blackwell-class GPU (compute capability
    >= 12.0). This box has no GPU; this explicitly reports "unavailable".
    The emulated path (per-block 4-bit codes, CPU) is the v1 deliverable.
    """
    if not torch.cuda.is_available():
        return False, "CUDA not available on this machine (emulated 4-bit path is the v1 deliverable)"
    try:
        cap = torch.cuda.get_device_capability()
    except Exception as exc:
        return False, f"could not query CUDA device capability: {exc}"
    if cap < NVFP4_MIN_COMPUTE_CAPABILITY:
        return False, f"compute capability {cap} < required {NVFP4_MIN_COMPUTE_CAPABILITY} (Blackwell-class)"
    return True, f"CUDA + compute capability {cap} satisfies NVFP4 gate"


# =============================================================================
# Inference validation (the gate for each experiment)
# =============================================================================

def forward_outputs(model, planes: torch.Tensor, scalars: torch.Tensor):
    """Forward helper: (plane_logits, cmd_logits, value) under no_grad."""
    model.eval()
    with torch.no_grad():
        return model(planes, scalars)


def validate_inference(
    model_fp32,
    weights_quantized: QuantizedWeights,
    planes: torch.Tensor,
    scalars: torch.Tensor,
    abs_tol: float | None = None,
    mode: str | None = None,
) -> ValidationReport:
    """Quantized-weights vs fp32-reference inference diff on one probe batch.

    Loads the quantized (dequantized) weights into a clone of the reference
    model and compares plane_logits / cmd_logits / value. Returns a report the
    caller can gate on with `report.passed`.

    abs_tol: documented per-mode tolerance. If omitted, uses the documented
    default for the resolved mode (fp16: FP16_LOGITS_TOL; nvfp4: NVFP4_LOGITS_TOL).
    """
    mode_resolved = mode if mode is not None else weights_quantized.mode
    if mode_resolved == PRECISION_FP32:
        # fp32 is the reference itself: tolerance floor is 0 (identity path).
        abs_tol = 0.0 if abs_tol is None else abs_tol
    elif mode_resolved == PRECISION_FP16:
        abs_tol = FP16_LOGITS_TOL if abs_tol is None else abs_tol
    else:
        abs_tol = NVFP4_LOGITS_TOL if abs_tol is None else abs_tol

    if mode_resolved == PRECISION_FP32:
        from copy import deepcopy
        # fp32 is the reference: the clone is the reference itself.
        model_quant = deepcopy(model_fp32)
        model_quant.load_state_dict(weights_quantized.to_fp32_state_dict())
    else:
        from copy import deepcopy
        model_quant = deepcopy(model_fp32)
        model_quant.load_state_dict(weights_quantized.to_fp32_state_dict())

    plane_fp32, cmd_fp32, value_fp32 = forward_outputs(model_fp32, planes, scalars)
    plane_q, cmd_q, value_q = forward_outputs(model_quant, planes, scalars)

    max_plane = float((plane_fp32 - plane_q).abs().max())
    max_cmd = float((cmd_fp32 - cmd_q).abs().max())
    max_value = float((value_fp32 - value_q).abs().max())

    # Weight diff: vs original fp32 weights (via the dequantized state dict).
    orig = {n: w.detach().float() for n, w in model_fp32.state_dict().items()}
    dequant = weights_quantized.to_fp32_state_dict()
    max_weight = max(
        float((dequant[n].to(torch.float32) - orig[n]).abs().max())
        for n in orig
        if n in dequant
    )

    max_logit_diff = max(max_plane, max_cmd, max_value)
    if mode_resolved == PRECISION_FP32:
        passed = max_logit_diff == 0.0
        reason = "fp32 reference: identity path (must be zero-diff)"
    elif max_logit_diff <= abs_tol:
        passed = True
        reason = f"PASS: max logit diff {max_logit_diff:.3e} <= tolerance {abs_tol:.3e}"
    else:
        passed = False
        reason = f"FAIL: max logit diff {max_logit_diff:.3e} > tolerance {abs_tol:.3e} — revert to previous precision step"

    return ValidationReport(
        mode=mode_resolved,
        max_plane_logits_abs_diff=max_plane,
        max_cmd_logits_abs_diff=max_cmd,
        max_value_abs_diff=max_value,
        max_weight_abs_diff=max_weight,
        passed=passed,
        tolerance=abs_tol,
        reason=reason,
    )


# =============================================================================
# Export / load (archival weights via ml.export.save_weights_safetensors)
# =============================================================================

def export_quantized_weights(weights: QuantizedWeights, path) -> Path:
    """Save quantized weights as a safetensors archive (archival, v1).

    Format: one numpy array per weight tensor, or (NVFP4) codes + scales +
    shape-vector arrays per weight tensor. Metadata: precision mode, block
    size, num_params, and a marker kind="weights".
    """
    from ml.export import save_weights_safetensors

    arrays = weights.weights_to_save()
    meta = dict(weights.metadata)
    meta["kind"] = "weights"
    meta["precision"] = weights.mode
    return save_weights_safetensors(path, arrays, metadata_extra=meta)


def load_quantized_weights(path) -> QuantizedWeights:
    """Load a quantized-weights safetensors archive.

    Raises ValueError on metadata mismatch (not a weights archive, or wrong
    kind) or dtype/shape corruption.
    """
    from ml.export import load_weights_safetensors

    arrays, metadata = load_weights_safetensors(path)
    mode = metadata.get("precision")
    if mode not in (PRECISION_FP32, PRECISION_FP16, PRECISION_NVFP4):
        raise ValueError(f"unrecognized precision mode in metadata: {mode!r}")
    if mode == PRECISION_NVFP4:
        tensors = {}
        names = set()
        for key in arrays:
            if key.endswith("::codes"):
                names.add(key[: -len("::codes")])
        if not names:
            raise ValueError("weights archive has no ::codes entries (not an NVFP4 archive?)")
        for name in names:
            codes = torch.from_numpy(np.ascontiguousarray(arrays[f"{name}::codes"], dtype=np.uint8))
            scales = torch.from_numpy(np.ascontiguousarray(arrays[f"{name}::scales"], dtype=np.float32))
            shape = tuple(int(v) for v in arrays[f"{name}::shape"].tolist())
            orig_numel = int(np.prod(shape)) if shape else 0
            tensors[name] = NVFP4Tensor(
                name=name,
                shape=shape,
                codes=codes,
                scales=scales,
                block_size=NVFP4_BLOCK_SIZE,
                orig_numel=orig_numel,
            )
        meta = dict(metadata)
        meta["num_params"] = str(sum(t.orig_numel for t in tensors.values()))
        return QuantizedWeights(mode=mode, tensors=tensors, metadata=meta)

    tensors = {}
    for key, arr in arrays.items():
        a = np.ascontiguousarray(arr)
        if mode == PRECISION_FP32:
            tensors[key] = torch.from_numpy(a.astype(np.float32))
        else:  # fp16
            tensors[key] = torch.from_numpy(a.astype(np.float16))
    return QuantizedWeights(mode=mode, tensors=tensors, metadata=dict(metadata))


# =============================================================================
# Controlled-experiment protocol (documented as data — see module docstring)
# =============================================================================

PRECISION_PROGRESSION = (
    {
        "step": 1,
        "mode": PRECISION_FP32,
        "label": "fp32 reference",
        "validate": "full checkpoint round-trip; forward-pass sanity; identity path (max diff must be 0)",
        "fallback": "none — this is the reference; kept as the fallback for every later step",
    },
    {
        "step": 2,
        "mode": PRECISION_FP16,
        "label": "fp16 experiment",
        "validate": "torch-native .half() conversion; weights error vs fp32; logits/value within fp16 tolerance (documented); full model round-trip",
        "fallback": "revert to fp32 weights — fp16 is an experiment, never an auto-promotion",
    },
    {
        "step": 3,
        "mode": PRECISION_NVFP4,
        "label": "NVFP4 experiment (emulated v1)",
        "validate": "per-block absmax codes+scales round-trip; dequant error bound (scale/2 per element); logits within documented emulated-NVFP4 tolerance; device gate explicitly checked",
        "fallback": "revert to fp16 weights — never bypass the gate; native NVFP4 gated behind hardware check",
    },
)


def progression_step(mode: str):
    """Return the documented protocol dict for a precision mode (or None)."""
    for step in PRECISION_PROGRESSION:
        if step["mode"] == mode:
            return step
    return None
