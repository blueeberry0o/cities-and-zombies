"""T11 — PARAM-based curriculum (row 69)."""

import pytest

from ml.curriculum import (
    Curriculum,
    CurriculumConfig,
    SHIPPED_WAVE_GROWTH,
    SHIPPED_WAVE_INTERVAL,
)


def test_start_is_gentle_shipped_is_end():
    cur = Curriculum()
    early = cur.params_for(0.0)
    late = cur.params_for(1.0)
    assert early.wave_growth < late.wave_growth            # gentler growth early
    assert early.wave_interval > late.wave_interval        # slower waves early
    assert late.wave_growth == pytest.approx(SHIPPED_WAVE_GROWTH)
    assert late.wave_interval == SHIPPED_WAVE_INTERVAL


def test_linear_midpoint():
    cur = Curriculum()
    mid = cur.params_for(0.5)
    assert mid.wave_growth == pytest.approx(1.15)
    assert mid.wave_interval == 125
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


def test_unit_count_always_none_and_documented():
    cur = Curriculum()
    params = cur.params_for(0.7)
    assert params.unit_count is None
    d = params.as_dict()
    assert d["unit_count"] is None
    defaults = cur.shipped_defaults()
    assert defaults["unit_count"] is None
    assert defaults["wave_growth"] == pytest.approx(SHIPPED_WAVE_GROWTH)
    assert defaults["wave_interval"] == SHIPPED_WAVE_INTERVAL


def test_as_dict_round_trip():
    cur = Curriculum()
    d = cur.as_dict(0.25)
    assert d["wave_growth"] == pytest.approx(1.125)
    assert d["wave_interval"] == 138  # 150 + (100-150)*0.25 = 137.5 -> round-half-even
    assert d["progress"] == 0.25


def test_schedule_monotonicity_gentle_to_shipped():
    """Growth must increase and interval must decrease monotonically."""
    cur = Curriculum()
    prev = None
    for i in range(11):
        p = i / 10.0
        params = cur.params_for(p)
        if prev is not None:
            assert params.wave_growth >= prev.wave_growth
            assert params.wave_interval <= prev.wave_interval
        prev = params
