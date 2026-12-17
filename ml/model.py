"""~20M-param medium CNN — the policy/value network for the PPO trainer (T9).

Architecture (AlphaZero-style, frozen observation schema):
  - Input: 5 frozen spatial channels (zombie/unit/wall/tower/city-HP planes,
    [0,1]) + the 5 frozen scalars concatenated as broadcast per-cell planes
    (scalars are a trainer-internal input transform; the observation schema
    itself is unchanged).
  - Full-res low-level branch (3x3 convs) feeds the per-cell targeting plane
    (1x1 conv -> (B, H, W) logits, softmax over cells) — the "per-cell
    targeting plane" from the protocol.
  - Pooled trunk (2x2 max-pool -> 256-ch -> 512-ch) feeds the command head
    (5-way categorical: skip/move-to/build-wall/build-tower/demolish) and the
    value head (scalar) via global average pool.
  - Joint action: π(cmd, cell | s) = π_cmd(cmd | s) * π_cell(cell | s).
    For cmd == skip the target plane is unused (target is nil).

Design target: ~20M params. The default config lands at ~19.7M (measured).
Tests use a tiny config (CNNConfig.tiny) so they run in milliseconds on CPU.
"""

from __future__ import annotations

from dataclasses import dataclass, field

import torch
from torch import nn

import ml.schema as schema


@dataclass(frozen=True)
class CNNConfig:
    """Architecture knobs for the medium CNN. Defaults = the ~20M spec."""

    grid_h: int = schema.H
    grid_w: int = schema.W
    branch_ch: int = 64        # full-res branch channels (input stage)
    branch_out: int = 128     # full-res branch output channels (policy plane in)
    stage1_ch: int = 256      # pooled stage-1 channels
    stage2_ch: int = 512     # pooled stage-2 channels
    n_trunk_512: int = 8      # number of 512-ch convs at the deep stage
    value_hidden1: int = 512
    value_hidden2: int = 256
    in_ch: int = schema.C_SPATIAL            # spatial channels
    scalar_ch: int = schema.N_SCALARS         # scalar broadcast channels
    num_actions: int = schema.ACTION_COUNT   # command head size

    @property
    def in_channels(self) -> int:
        return self.in_ch + self.scalar_ch  # 5 spatial + 5 broadcast scalars = 10

    @property
    def params(self) -> int:
        # Recompute by building the model once (cheap: no weights init work).
        return sum(p.numel() for p in MediumCNN(self).parameters())

    def tiny(self) -> "CNNConfig":
        """Small config for tests/CI (few tens of K params, CPU-fast)."""
        return CNNConfig(
            grid_h=10, grid_w=12,
            branch_ch=8, branch_out=12,
            stage1_ch=16, stage2_ch=24,
            n_trunk_512=2,
            value_hidden1=16, value_hidden2=16,
        )


class MediumCNN(nn.Module):
    """AlphaZero-style policy/value network over the frozen observation schema."""

    def __init__(self, config: CNNConfig | None = None):
        super().__init__()
        self.config = config or CNNConfig()
        cfg = self.config
        in_ch = cfg.in_channels

        # Full-res low-level branch for the per-cell targeting plane.
        self.branch = nn.Sequential(
            nn.Conv2d(in_ch, cfg.branch_ch, 3, padding=1), nn.ReLU(),
            nn.Conv2d(cfg.branch_ch, cfg.branch_ch, 3, padding=1), nn.ReLU(),
            nn.Conv2d(cfg.branch_ch, cfg.branch_out, 3, padding=1), nn.ReLU(),
        )
        self.policy_plane = nn.Conv2d(cfg.branch_out, 1, 1)

        # Pooled trunk for command + value heads.
        trunk_layers: list[nn.Module] = [
            nn.MaxPool2d(2),
            nn.Conv2d(cfg.branch_out, cfg.stage1_ch, 3, padding=1), nn.ReLU(),
            nn.Conv2d(cfg.stage1_ch, cfg.stage1_ch, 3, padding=1), nn.ReLU(),
            nn.Conv2d(cfg.stage1_ch, cfg.stage1_ch, 3, padding=1), nn.ReLU(),
            nn.MaxPool2d(2),
            nn.Conv2d(cfg.stage1_ch, cfg.stage2_ch, 3, padding=1), nn.ReLU(),
        ]
        for _ in range(cfg.n_trunk_512 - 1):
            trunk_layers += [nn.Conv2d(cfg.stage2_ch, cfg.stage2_ch, 3, padding=1), nn.ReLU()]
        self.trunk = nn.Sequential(*trunk_layers)

        self.pool = nn.AdaptiveAvgPool2d(1)
        self.cmd_head = nn.Linear(cfg.stage2_ch, cfg.num_actions)
        self.value = nn.Sequential(
            nn.Linear(cfg.stage2_ch, cfg.value_hidden1), nn.ReLU(),
            nn.Linear(cfg.value_hidden1, cfg.value_hidden2), nn.ReLU(),
            nn.Linear(cfg.value_hidden2, 1),
        )

    def forward(
        self, planes: torch.Tensor, scalars: torch.Tensor
    ) -> tuple[torch.Tensor, torch.Tensor, torch.Tensor]:
        """Forward pass.

        Args:
            planes: (B, C_SPATIAL, H, W) float32, channels in [0,1]
            scalars: (B, N_SCALARS) float32, values normalized to [0,1]

        Returns:
            (plane_logits, cmd_logits, value):
                plane_logits: (B, H, W) — per-cell targeting logits
                cmd_logits: (B, ACTION_COUNT) — per-command logits
                value: (B, 1) — scalar value estimate
        """
        if planes.dim() != 4 or planes.size(1) != self.config.in_ch:
            raise ValueError(
                f"planes must be (B, {self.config.in_ch}, H, W); got {tuple(planes.shape)}"
            )
        if scalars.dim() != 2 or scalars.size(1) != self.config.scalar_ch:
            raise ValueError(
                f"scalars must be (B, {self.config.scalar_ch}); got {tuple(scalars.shape)}"
            )
        batch = planes.size(0)
        # Broadcast scalars as constant planes (trainer-internal input transform).
        scalar_planes = scalars.view(batch, self.config.scalar_ch, 1, 1).expand(
            batch, self.config.scalar_ch, planes.size(2), planes.size(3)
        )
        x = torch.cat([planes, scalar_planes], dim=1)  # (B, 10, H, W)

        br = self.branch(x)                      # (B, branch_out, H, W)
        plane = self.policy_plane(br).squeeze(1)  # (B, H, W)
        trunk = self.trunk(br)                   # (B, stage2_ch, H/4, W/4)
        feat = self.pool(trunk).flatten(1)       # (B, stage2_ch)

        cmd = self.cmd_head(feat)                # (B, ACTION_COUNT)
        value = self.value(feat)                 # (B, 1)
        return plane, cmd, value

    def policy_distribution(
        self, planes: torch.Tensor, scalars: torch.Tensor
    ) -> tuple[torch.Tensor, torch.Tensor]:
        """Softmax distributions. Returns (cmd_prob (B,K), cell_prob (B,H,W))."""
        plane_logits, cmd_logits, _ = self.forward(planes, scalars)
        return torch.softmax(cmd_logits, dim=-1), torch.softmax(
            plane_logits.flatten(1), dim=-1
        ).reshape(planes.size(0), planes.size(2), planes.size(3))

    def value_estimate(self, planes: torch.Tensor, scalars: torch.Tensor) -> torch.Tensor:
        """Scalar value estimate (B, 1)."""
        return self.forward(planes, scalars)[2]

    def num_params(self) -> int:
        return sum(p.numel() for p in self.parameters())
