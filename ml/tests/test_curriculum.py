"""T11 — PARAM-based curriculum (row 69)."""

import pytest

from ml.curriculum import (
    Curriculum,
    CurriculumConfig,
    SHIPPED_WAVE_GROWTH,
    SHIPPED_WAVE_INTERVAL,
    SHIPPED_UNIT_COUNT,
)


def test_start_is_gentle_shipped_is_end():
    cur = Curriculum()
    early = cur.params_for(0.0)
    late = cur.params_for(1.0)
    assert early.wave_growth < late.wave_growth            # gentler growth early
    assert early.wave_interval > late.wave_interval        # slower waves early
    assert early.unit_count > late.unit_count              # bigger army early (easier episode)
    assert late.wave_growth == pytest.approx(SHIPPED_WAVE_GROWTH)
    assert late.wave_interval == SHIPPED_WAVE_INTERVAL
    assert late.unit_count == SHIPPED_UNIT_COUNT


def test_linear_midpoint():
    cur = Curriculum()
    mid = cur.params_for(0.5)
    assert mid.wave_growth == pytest.approx(1.15)
    assert mid.wave_interval == 125
    assert mid.unit_count == 6       # 8 + (4-8)*0.5 = 6
    assert mid.progress == 0.5


def test_progress_clipped_not_raised():
    cur = Curriculum()
    assert cur.params_for(-1.0).progress == 0.0
    assert cur.params_for(2.0).progress == 1.0
    assert cur.params_for(-1.0).wave_growth == cur.params_for(0.0).wave_growth
    assert cur.params_for(2.0).wave_growth == cur.params_for(1.0).wave_growth


def test_nan_progress_raises():
    with pytest.raises(ValueError):
        Curriculum().params_for(float("nan"))


def test_episode_start_params_helper():
    cur = Curriculum()
    assert cur.episode_start_params(0, 10).progress == 0.0
    assert cur.episode_start_params(5, 10).progress == 0.5
    assert cur.episode_start_params(10, 10).progress == 1.0
    with pytest.raises(ValueError):
        cur.episode_start_params(3, 0)


def test_invalid_config_rejected():
    with pytest.raises(ValueError):
        CurriculumConfig(start_wave_growth=0.0)            # below MIN_WAVE_GROWTH
    with pytest.raises(ValueError):
        CurriculumConfig(start_wave_interval=1)            # below MIN_WAVE_INTERVAL
    with pytest.raises(TypeError):
        CurriculumConfig(start_wave_interval=150.5)        # non-int
    with pytest.raises(TypeError):
        CurriculumConfig(start_wave_growth="1.1")          # non-numeric
    with pytest.raises(TypeError):
        CurriculumConfig(start_unit_count=8.0)             # non-int
    with pytest.raises(ValueError):
        CurriculumConfig(start_unit_count=-1)              # below MIN_UNIT_COUNT
    with pytest.raises(ValueError):
        CurriculumConfig(end_unit_count=99)                # above MAX_UNIT_COUNT (ring-capped)


def test_unit_count_ramps_and_documented():
    # Before 888f6c4 (SetNumUnits) there was no per-World unit knob and this
    # field was None; the knob landed, so it is now an int ramping 8 -> 4.
    cur = Curriculum()
    params = cur.params_for(0.7)
    assert params.unit_count == 5                          # 8 + (4-8)*0.7 = 5.2 -> 5
    d = params.as_dict()
    assert d["unit_count"] == 5
    defaults = cur.shipped_defaults()
    assert defaults["unit_count"] == SHIPPED_UNIT_COUNT
    assert defaults["wave_growth"] == pytest.approx(SHIPPED_WAVE_GROWTH)
    assert defaults["wave_interval"] == SHIPPED_WAVE_INTERVAL


def test_configure_params_shape_for_farm_configure_closure():
    cur = Curriculum()
    d = cur.configure_params(0.5)
    # The farm's EpisodeParams.Configure closure consumes this shape:
    # w.SetWaveGrowth(g); w.SetWaveInterval(i); w.SetNumUnits(n).
    assert set(d.keys()) == {"wave_growth", "wave_interval", "num_units"}
    assert d["wave_growth"] == pytest.approx(1.15)
    assert d["wave_interval"] == 125
    assert d["num_units"] == 6
    # as_configure_params on a resolved params object agrees with the class helper
    params = cur.params_for(0.5)
    assert params.as_configure_params()["num_units"] == d["num_units"]


def test_as_dict_round_trip():
    cur = Curriculum()
    d = cur.as_dict(0.25)
    assert d["wave_growth"] == pytest.approx(1.125)
    assert d["wave_interval"] == 138  # 150 + (100-150)*0.25 = 137.5 -> round-half-even
    assert d["unit_count"] == 7        # 8 + (4-8)*0.25 = 7.0 -> 7
    assert d["progress"] == 0.25


def test_schedule_monotonicity_gentle_to_shipped():
    """Growth must increase, interval must decrease, unit_count must decrease monotonically."""
    cur = Curriculum()
    prev = None
    for i in range(11):
        p = i / 10.0
        params = cur.params_for(p)
        if prev is not None:
            assert params.wave_growth >= prev.wave_growth
            assert params.wave_interval <= prev.wave_interval
            assert params.unit_count <= prev.unit_count
        prev = params
