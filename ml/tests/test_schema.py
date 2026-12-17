"""Schema constants must match the frozen protocol exactly."""

import ml.schema as schema


def test_schema_version_is_v1():
    assert schema.OBS_SCHEMA_VERSION == 1
    assert schema.ACTION_FORMAT_VERSION == 1


def test_spatial_shape_is_5x150x200():
    assert schema.C_SPATIAL == 5
    assert schema.H == 150
    assert schema.W == 200
    assert schema.spatial_shape() == (5, 150, 200)


def test_channel_order_is_frozen():
    assert schema.SPATIAL_CHANNELS == (
        "zombie_occupancy",
        "player_unit_occupancy",
        "wall_occupancy",
        "tower_occupancy",
        "city_hp",
    )
    assert schema.Z_ZOMBIE == 0
    assert schema.Z_UNIT == 1
    assert schema.Z_WALL == 2
    assert schema.Z_TOWER == 3
    assert schema.Z_CITY_HP == 4


def test_scalars_fixed_order():
    assert schema.N_SCALARS == 5
    assert schema.SCALAR_NAMES == (
        "tick_frac",
        "wave_frac",
        "alive_frac",
        "score_frac",
        "resources_frac",
    )
    assert schema.scalar_index("tick_frac") == 0
    assert schema.scalar_index("resources_frac") == 4


def test_episode_constants():
    assert schema.HORIZON == 1000
    assert schema.DECISION_EVERY == 5
    assert schema.N_DECISIONS == 200


def test_action_vocabulary_frozen():
    assert schema.ACTION_SKIP == 0
    assert schema.ACTION_MOVE_TO == 1
    assert schema.ACTION_BUILD_WALL == 2
    assert schema.ACTION_BUILD_TOWER == 3
    assert schema.ACTION_DEMOLISH == 4
    assert schema.ACTION_NAMES == ("skip", "move-to", "build-wall", "build-tower", "demolish")
    assert schema.ACTION_COUNT == 5
    assert schema.ACTION_NAMES[schema.ACTION_SKIP] == "skip"


def test_target_required_commands():
    assert schema.action_requires_target(schema.ACTION_SKIP) is False
    assert schema.action_requires_target(schema.ACTION_MOVE_TO) is True
    assert schema.action_requires_target(schema.ACTION_BUILD_WALL) is True
    assert schema.action_requires_target(schema.ACTION_BUILD_TOWER) is True
    assert schema.action_requires_target(schema.ACTION_DEMOLISH) is True


def test_flat_size_and_action_name():
    assert schema.obs_flat_size() == 5 * 150 * 200 + 5
    assert schema.action_name(schema.ACTION_MOVE_TO) == "move-to"
    assert schema.action_name(schema.ACTION_SKIP) == "skip"


def test_economy_constants():
    assert schema.WALL_COST == 50
    assert schema.TOWER_COST == 150
