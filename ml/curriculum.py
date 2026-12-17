"""T11 — PARAM-based curriculum (row 69).

The grid is fixed 200x150 (Width/Height are compile-time constants in game/;
row 69 supersedes the small-grid half of row 54). The curriculum therefore
ramps ONLY the per-World params that already exist:

  - wave_growth  (float) — `-wavegrowth` flag / `World.SetWaveGrowth` (default 1.2;
    DESIGN rows 13/41 mention 2.0, but the code and both flag-defaults say 1.2 —
    the code is authoritative and the stale doc was flagged to the lead)
  - wave_interval (int ticks) — `-waveinterval` flag / `World.SetWaveInterval`
    (default 100)

Unit counts are NOT part of the schedule: `InitialUnits = 4` is a compile-time
constant (game/units.go:38) and there is no per-World unit-count knob. Exposing
one would require a Go-side change and is flagged separately to the lead as a
request; this module documents the gap rather than faking a knob.

Early training = gentler params (slower exponential growth, longer tick interval),
ramping linearly toward the shipped defaults as the policy stabilizes.
"""

from __future__ import annotations

from dataclasses import dataclass

# Shipped defaults (verified read-only on main, game/waves.go:25,46; both the
# bench and client flag help text print the same numbers).
SHIPPED_WAVE_GROWTH = 1.2
SHIPPED_WAVE_INTERVAL = 100

# Curriculum bounds are sanity bounds, not protocol constants. Gentler ramp =
# lower wave growth + longer interval; both are clamped by validation below.
MIN_WAVE_GROWTH = 1.0
MAX_WAVE_GROWTH = 2.5
MIN_WAVE_INTERVAL = 25
MAX_WAVE_INTERVAL = 500


@dataclass(frozen=True)
class CurriculumConfig:
    """Endpoints of the linear ramp (progress 0 = start, progress 1 = end)."""

    start_wave_growth: float = 1.1
    end_wave_growth: float = SHIPPED_WAVE_GROWTH
    start_wave_interval: int = 150
    end_wave_interval: int = SHIPPED_WAVE_INTERVAL

    def __post_init__(self) -> None:
        if not isinstance(self.start_wave_growth, (int, float)) or not isinstance(
            self.end_wave_growth, (int, float)
        ):
            raise TypeError("wave_growth values must be numeric")
        for name, v in (
            ("start_wave_growth", self.start_wave_growth),
            ("end_wave_growth", self.end_wave_growth),
        ):
            if not (MIN_WAVE_GROWTH <= v <= MAX_WAVE_GROWTH):
                raise ValueError(
                    f"{name}={v} outside [{MIN_WAVE_GROWTH}, {MAX_WAVE_GROWTH}]"
                )
        for name, v in (
            ("start_wave_interval", self.start_wave_interval),
            ("end_wave_interval", self.end_wave_interval),
        ):
            if not isinstance(v, int) or isinstance(v, bool):
                raise TypeError(f"{name} must be an int (ticks), got {type(v).__name__}")
            if not (MIN_WAVE_INTERVAL <= v <= MAX_WAVE_INTERVAL):
                raise ValueError(
                    f"{name}={v} outside [{MIN_WAVE_INTERVAL}, {MAX_WAVE_INTERVAL}]"
                )


@dataclass(frozen=True)
class CurriculumParams:
    """Resolved per-episode params (unit_count is always None — see module doc)."""

    wave_growth: float
    wave_interval: int
    unit_count: None = None
    progress: float = 0.0

    def as_dict(self) -> dict:
        return {
            "wave_growth": self.wave_growth,
            "wave_interval": self.wave_interval,
            "unit_count": self.unit_count,
            "progress": self.progress,
        }


class Curriculum:
    """Linear PARAM ramp over the shipped knobs; progress clipped to [0, 1]."""

    def __init__(self, config: CurriculumConfig | None = None) -> None:
        self.config = config if config is not None else CurriculumConfig()

    def params_for(self, progress: float) -> CurriculumParams:
        """Resolve params at progress in [0, 1]; out-of-range values are clipped."""
        p = float(progress)
        if p != p:  # NaN
            raise ValueError("progress must be a number, got NaN")
        p = min(max(p, 0.0), 1.0)
        cfg = self.config
        growth = cfg.start_wave_growth + (cfg.end_wave_growth - cfg.start_wave_growth) * p
        interval = cfg.start_wave_interval + (cfg.end_wave_interval - cfg.start_wave_interval) * p
        return CurriculumParams(
            wave_growth=growth,
            wave_interval=max(1, int(round(interval))),
            unit_count=None,
            progress=p,
        )

    def episode_start_params(self, episode_index: int, total_episodes: int) -> CurriculumParams:
        """Convenience: progress for an episode index within a fixed horizon."""
        if total_episodes < 1:
            raise ValueError("total_episodes must be >= 1")
        progress = episode_index / float(total_episodes) if episode_index >= 0 else 0.0
        return self.params_for(progress)

    def shipped_defaults(self) -> dict:
        return {
            "wave_growth": SHIPPED_WAVE_GROWTH,
            "wave_interval": SHIPPED_WAVE_INTERVAL,
            "unit_count": None,
            "note": "shipped defaults; unit_count has no per-World knob (compile-time constant)",
        }

    def as_dict(self, progress: float) -> dict:
        return self.params_for(progress).as_dict()
