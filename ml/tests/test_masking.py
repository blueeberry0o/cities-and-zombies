"""T10 action-masking rules (planes-derived + resource-aware)."""

import torch

import ml.schema as schema
from ml.masking import (
    Legality,
    cell_empty_from_planes,
    cell_demolishable_from_planes,
    default_cell_mask,
    default_command_mask,
)


def _planes(fill_zombie=0.0, fill_wall=0.0):
    planes = torch.zeros(1, schema.C_SPATIAL, 4, 5)
    if fill_zombie:
        planes[0, schema.Z_ZOMBIE, 0, 0] = fill_zombie  # zombie at cell (0,0)
    if fill_wall:
        planes[0, schema.Z_WALL, 1, 1] = fill_wall  # wall at cell (1,1)
    return planes


def test_empty_cell_means_all_channels_zero():
    planes = _planes()
    mask = cell_empty_from_planes(planes)
    assert bool(mask.all())
    planes[0, schema.Z_UNIT, 2, 2] = 1.0
    assert not bool(cell_empty_from_planes(planes)[0, 2, 2])


def test_demolishable_is_wall_or_tower():
    planes = _planes()
    mask = cell_demolishable_from_planes(planes)
    assert not bool(mask.any())
    planes[0, schema.Z_WALL, 0, 0] = 1.0
    assert bool(cell_demolishable_from_planes(planes)[0, 0, 0])
    planes[0, schema.Z_TOWER, 1, 1] = 1.0
    assert bool(cell_demolishable_from_planes(planes)[0, 1, 1])


def test_command_mask_resources_gate_builds():
    planes = _planes()
    mask = default_command_mask(planes, resources=torch.tensor([10.0]))
    assert not mask[0, schema.ACTION_BUILD_WALL]
    assert not mask[0, schema.ACTION_BUILD_TOWER]
    mask = default_command_mask(planes, resources=torch.tensor([60.0]))
    assert mask[0, schema.ACTION_BUILD_WALL]
    assert not mask[0, schema.ACTION_BUILD_TOWER]
    mask = default_command_mask(planes, resources=torch.tensor([200.0]))
    assert mask[0, schema.ACTION_BUILD_WALL]
    assert mask[0, schema.ACTION_BUILD_TOWER]


def test_command_mask_demolish_requires_demolishable_cell():
    planes = _planes()
    mask = default_command_mask(planes, resources=torch.tensor([100.0]))
    assert not mask[0, schema.ACTION_DEMOLISH]  # no walls/towers
    planes[0, schema.Z_WALL, 0, 0] = 1.0
    mask = default_command_mask(planes, resources=torch.tensor([100.0]))
    assert mask[0, schema.ACTION_DEMOLISH]


def test_command_mask_skip_and_move_to_always_legal():
    planes = _planes()
    mask = default_command_mask(planes, resources=torch.tensor([0.0]))
    assert mask[0, schema.ACTION_SKIP]
    assert mask[0, schema.ACTION_MOVE_TO]


def test_cell_mask_per_command_shape():
    planes = _planes()
    mask = default_cell_mask(planes, schema.ACTION_BUILD_WALL)
    assert mask.shape == (1, 4 * 5)
    mask = default_cell_mask(planes, schema.ACTION_DEMOLISH)
    assert mask.shape == (1, 4 * 5)
    mask = default_cell_mask(planes, schema.ACTION_MOVE_TO)
    assert bool(mask.all())


def test_legality_class_explicit_overrides():
    explicit = torch.zeros(1, schema.ACTION_COUNT, dtype=torch.bool)
    explicit[0, schema.ACTION_SKIP] = True
    legality = Legality(cmd_legality=explicit)
    mask = legality.cmd_mask(_planes())
    assert bool(mask[0, schema.ACTION_SKIP])
    assert not bool(mask[0, schema.ACTION_MOVE_TO])  # explicit override wins


def test_legality_cell_mask_env():
    planes = _planes(fill_wall=1.0)
    legality = Legality(resources=torch.tensor([200.0]))
    mask = legality.cell_mask(planes[0:1], schema.ACTION_BUILD_WALL)
    # (0,0) should be empty (no wall there); (1,1) holds the wall -> not empty
    assert bool(mask[0, 0, 0]) and not bool(mask[0, 1, 1])
    mask_flat = legality.cell_mask_env(planes[0], schema.ACTION_DEMOLISH)
    assert mask_flat.shape == (4 * 5,)
    assert bool(mask_flat.reshape(4, 5)[1, 1])
