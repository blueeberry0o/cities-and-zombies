"""T10 — action masking (trainer-side, deterministic).

The Go side (Wave 1) will expose legality as pure functions and pass the results;
the trainer consumes them and zeroes illegal action logits. Until those pure
functions land, this module derives legality deterministically from the frozen
observation planes plus the resource scalar (actual kill-bounty pool handed to
the trainer by the caller), and is the documented fallback — never a second
source of truth. When the Go side lands, the caller passes an explicit
`Legality` with the Go-side arrays instead of the derived one.

Rules (trainer-side defaults, frozen planes only):
  - cell_empty      = no zombie/unit/wall/tower/city channel > 0 (strict: no entity or structure)
  - cell_demolishable = wall channel > 0 or tower channel > 0 (player-built structure)
  - command mask:
      skip      always legal
      move-to   always legal (the sim no-ops illegal moves)
      build-wall   resources >= WALL_COST (50)
      build-tower  resources >= TOWER_COST (150)
      demolish     any demolishable cell exists
  - cell mask per command:
      move-to / skip   all cells
      build-wall / build-tower   empty cells
      demolish   demolishable cells
"""

from __future__ import annotations

import torch

import ml.schema as schema


def cell_empty_from_planes(planes: torch.Tensor) -> torch.Tensor:
    """(B, H, W) bool — cells with no zombie/unit/wall/tower/city occupancy."""
    z = planes[:, schema.Z_ZOMBIE]
    u = planes[:, schema.Z_UNIT]
    w = planes[:, schema.Z_WALL]
    t = planes[:, schema.Z_TOWER]
    c = planes[:, schema.Z_CITY_HP]
    return (z == 0) & (u == 0) & (w == 0) & (t == 0) & (c == 0)


def cell_demolishable_from_planes(planes: torch.Tensor) -> torch.Tensor:
    """(B, H, W) bool — cells holding a player-built wall or tower."""
    w = planes[:, schema.Z_WALL]
    t = planes[:, schema.Z_TOWER]
    return (w > 0) | (t > 0)


def default_command_mask(
    planes: torch.Tensor,
    resources: torch.Tensor | None = None,
) -> torch.Tensor:
    """(B, ACTION_COUNT) bool — True = legal command for each env.

    Args:
        planes: (B, C, H, W) — frozen observation planes
        resources: (B,) float — actual kill-bounty pool, or None if not exposed
                    (documented fallback: build commands treated as legal — the
                    sim enforces the cost; the trainer only zeroes hard-illegal
                    actions).
    """
    B = planes.size(0)
    demolish_any = cell_demolishable_from_planes(planes).any(dim=(1, 2))
    if resources is None:
        build_wall = torch.ones(B, dtype=torch.bool, device=planes.device)
        build_tower = torch.ones(B, dtype=torch.bool, device=planes.device)
    else:
        res = resources.to(planes.device)
        build_wall = res >= schema.WALL_COST
        build_tower = res >= schema.TOWER_COST

    mask = torch.stack(
        [
            torch.ones(B, dtype=torch.bool, device=planes.device),                 # skip
            torch.ones(B, dtype=torch.bool, device=planes.device),                 # move-to
            build_wall,                                                          # build-wall
            build_tower,                                                         # build-tower
            demolish_any,                                                        # demolish
        ],
        dim=1,
    )
    return mask


def default_cell_mask(planes: torch.Tensor, cmd: int) -> torch.Tensor:
    """(B, H*W) bool — legal target cells for a command (planes-derived)."""
    B, H, W = planes.size(0), planes.size(2), planes.size(3)
    if cmd == schema.ACTION_SKIP or cmd == schema.ACTION_MOVE_TO:
        return torch.ones(B, H * W, dtype=torch.bool, device=planes.device)
    if cmd in (schema.ACTION_BUILD_WALL, schema.ACTION_BUILD_TOWER):
        mask = cell_empty_from_planes(planes)
    elif cmd == schema.ACTION_DEMOLISH:
        mask = cell_demolishable_from_planes(planes)
    else:
        raise ValueError(f"unknown cmd {cmd}")
    return mask.reshape(B, H * W)


class Legality:
    """Trainer-side legality provider (T10).

    Go-side pure functions (Wave 1) will populate `cmd_legality` /
    `cell_empty` / `cell_demolishable` explicitly; the trainer prefers those
    (they are the frozen legality authority). When absent, masks are derived
    from the frozen planes + the resource scalar — the documented fallback.
    """

    def __init__(
        self,
        resources: torch.Tensor | None = None,
        cmd_legality: torch.Tensor | None = None,
        cell_empty: torch.Tensor | None = None,
        cell_demolishable: torch.Tensor | None = None,
    ):
        self.resources = resources
        self.cmd_legality = cmd_legality
        self.cell_empty = cell_empty
        self.cell_demolishable = cell_demolishable

    def cmd_mask(self, planes: torch.Tensor) -> torch.Tensor:
        """(B, ACTION_COUNT) bool."""
        if self.cmd_legality is not None:
            return self.cmd_legality.to(planes.device)
        return default_command_mask(planes, resources=self.resources)

    def cell_mask(self, planes: torch.Tensor, cmd: int) -> torch.Tensor:
        """(B, H, W) bool — legal cells for the command."""
        if cmd == schema.ACTION_SKIP or cmd == schema.ACTION_MOVE_TO:
            return torch.ones(planes.size(0), planes.size(2), planes.size(3), dtype=torch.bool, device=planes.device)
        if cmd in (schema.ACTION_BUILD_WALL, schema.ACTION_BUILD_TOWER):
            mask = self.cell_empty if self.cell_empty is not None else cell_empty_from_planes(planes)
            return mask.to(planes.device)
        if cmd == schema.ACTION_DEMOLISH:
            mask = self.cell_demolishable if self.cell_demolishable is not None else cell_demolishable_from_planes(planes)
            return mask.to(planes.device)
        raise ValueError(f"unknown cmd {cmd}")

    def cell_mask_env(self, env_planes: torch.Tensor, cmd: int) -> torch.Tensor:
        """(H*W,) bool — legal cells for one env (planes (1, C, H, W) or (C, H, W))."""
        if env_planes.dim() == 3:
            env_planes = env_planes.unsqueeze(0)
        flat = self.cell_mask(env_planes, cmd).reshape(env_planes.size(0), -1)
        return flat.squeeze(0)

    def as_dict(self) -> dict:
        return {
            "resources": None if self.resources is None else self.resources.tolist(),
            "has_explicit_cmd_legality": self.cmd_legality is not None,
            "has_explicit_cell_empty": self.cell_empty is not None,
            "has_explicit_cell_demolishable": self.cell_demolishable is not None,
        }
