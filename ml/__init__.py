"""ml — Cities and Zombies ML training pipeline (Story 11, Wave 3).

Python-side owner of the [TRAINER] tasks (T9-T13) plus the control-plane /
data-plane consumer of the frozen policy-boundary protocol (STORY_11_PROTOCOL.md).

Layering (frozen seam, STORY_11_PROTOCOL.md):
  - Go (game/) encodes World state -> fixed-shape float32 plane tensors + scalars.
  - This package consumes those tensors; it does NOT change sim behavior, grid
    size, or sim rules. Action masking is a trainer-side optimization (row 73).
  - Schema is versioned (ObsSchemaVersion). Checkpoints/exports record it and
    mismatched ones are hard errors, never silent (protocol section 6).

Modules (landed so far):
  schema      — frozen schema constants + action format (mirror of the seam)
  model       — ~20M-param medium CNN (AlphaZero-style), configurable
  ppo         — PPO trainer (T9): rollout, GAE, clipped-surrogate update
  masking     — action masking (T10): illegal-action masking
  curriculum  — PARAM-based curriculum (T11): -wavegrowth/-waveinterval/-unit_count ramp
  export      — observation/action tensors archival (T12): npz + safetensors, versioned
  divergence  — command sequence + snapshots at decision points (T13): tensor diff
  protocol    — control-plane client + data-plane reader (protocol consumer)
"""

from . import schema

__version__ = "0.2.0"

__all__ = ["schema"]
