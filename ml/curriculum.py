"""T11 — PARAM-based curriculum (row 69).

The grid is fixed 200x150 (Width/Height are compile-time constants in game/;
row 69 supersedes the small-grid half of row 54). The curriculum therefore
ramps ONLY the per-World params that exist on main:

  - wave_growth  (float) — `-wavegrowth` flag / `World.SetWaveGrowth` (default 1.2;
    DESIGN rows 13/41 mention 2.0, but the code and both flag-defaults say 1.2 —
    the code is authoritative; lead ruling 2026-12-17, decision row 79, supersedes row 13)
  - wave_interval (int ticks) — `-waveinterval` flag / `World.SetWaveInterval`
    (default 100)
  - unit_count (int) — `World.SetNumUnits` (per-World knob, main 888f6c4;
    shipped default InitialUnits = 4, game/units.go:38). Before 888f6c4 there was
    no per-World knob and this field was None; the knob landed and the schedule
    now ramps it.

Early training = gentler params, ramping linearly toward shipped defaults:
lower wave growth + longer interval + a LARGER starting army (a well-defended
city is an easier episode) all ease the episode early; both ease-to-shipped
axes then ramp toward the shipped values as the policy stabilizes.

Schedule shape (lead-approved 2026-12-17, ruling on 3bad48e):

  unit_count: 8 (full defender ring) -> 4 (shipped default)

`config.unit_count` / `params_for(progress)` / `shipped_defaults()` all carry it.
The farm applies the dict via its per-episode EpisodeParams.Configure closure
(game/episode.go): func(w *game.World) { w.SetWaveGrowth(g); w.SetWaveInterval(i);
w.SetNumUnits(n) }.

Delivery (landed, T16): the control-plane "params" message (§3c, FROZEN
shape defined in STORY_11_PROTOCOL.md — NOT here) carries the ramp from
the trainer (source of truth) to the farm, which applies it at EPISODE
BOUNDARIES only. `params_message(Curriculum(), progress)` maps
params_for(progress) onto the §3c wire message; the trainer sends it via
ControlPlaneClient.send_params (or build_params_message). For v1
integration the farm also accepts the same knobs as static startup flags
(-wavegrowth/-waveinterval/-numunits); this schedule module remains the
single source of truth for the ramp.
`configure_params(progress)` / `params.as_configure_params()`
(shape: {wave_growth, wave_interval, num_units}) are the stable API
surface the §3c mapping consumes.
"""

from __future__ import annotations

from dataclasses import dataclass

from ml import protocol

# Shipped defaults (verified read-only on main: game/waves.go:46 and game/units.go:38;
# both flag-defaults print the same numbers).
SHIPPED_WAVE_GROWTH = 1.2
SHIPPED_WAVE_INTERVAL = 100
SHIPPED_UNIT_COUNT = 4

# Curriculum bounds are sanity bounds, not protocol constants. Gentle ramp =
# lower wave growth + longer interval + more units; each is clamped by validation.
MIN_WAVE_GROWTH = 1.0
MAX_WAVE_GROWTH = 2.5
MIN_WAVE_INTERVAL = 25
MAX_WAVE_INTERVAL = 500
MIN_UNIT_COUNT = 0
MAX_UNIT_COUNT = 8  # one city => a Chebyshev ring of 8 cells; the cap matches the usable ring


@dataclass(frozen=True)
class CurriculumConfig:
    """Endpoints of the linear ramp (progress 0 = start, progress 1 = end)."""

    start_wave_growth: float = 1.1
    end_wave_growth: float = SHIPPED_WAVE_GROWTH
    start_wave_interval: int = 150
    end_wave_interval: int = SHIPPED_WAVE_INTERVAL
    start_unit_count: int = 8
    end_unit_count: int = SHIPPED_UNIT_COUNT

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
        for name, v in (
            ("start_unit_count", self.start_unit_count),
            ("end_unit_count", self.end_unit_count),
        ):
            if not isinstance(v, int) or isinstance(v, bool):
                raise TypeError(f"{name} must be an int, got {type(v).__name__}")
            if not (MIN_UNIT_COUNT <= v <= MAX_UNIT_COUNT):
                raise ValueError(
                    f"{name}={v} outside [{MIN_UNIT_COUNT}, {MAX_UNIT_COUNT}]"
                )


@dataclass(frozen=True)
class CurriculumParams:
    """Resolved per-episode params.

    unit_count is None only if the caller explicitly constructs CurriculumParams
    without it (the shipped default is SHIPPED_UNIT_COUNT). Use as_dict()/
    as_configure_params() to hand the dict straight to the farm.
    """

    wave_growth: float
    wave_interval: int
    unit_count: int = SHIPPED_UNIT_COUNT
    progress: float = 0.0

    def as_dict(self) -> dict:
        return {
            "wave_growth": self.wave_growth,
            "wave_interval": self.wave_interval,
            "unit_count": self.unit_count,
            "progress": self.progress,
        }

    def as_configure_params(self) -> dict:
        """Dict shape the farm's EpisodeParams.Configure closure consumes."""
        return {
            "wave_growth": self.wave_growth,
            "wave_interval": self.wave_interval,
            "num_units": self.unit_count,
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
        units = cfg.start_unit_count + (cfg.end_unit_count - cfg.start_unit_count) * p
        return CurriculumParams(
            wave_growth=growth,
            wave_interval=max(1, int(round(interval))),
            unit_count=max(MIN_UNIT_COUNT, int(round(units))),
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
            "unit_count": SHIPPED_UNIT_COUNT,
            "note": "shipped defaults; applied by the farm via EpisodeParams.Configure",
        }

    def as_dict(self, progress: float) -> dict:
        return self.params_for(progress).as_dict()

    def configure_params(self, progress: float) -> dict:
        """Per-episode params in the farm's Configure shape (num_units)."""
        return self.params_for(progress).as_configure_params()


def params_message(curriculum: Curriculum, progress: float) -> dict:
    """Map params_for(progress) onto the §3c wire message (STORY_11_PROTOCOL.md).

    The §3c curriculum ramp message is trainer -> farm, flat shape, FROZEN
    (defined in STORY_11_PROTOCOL.md §3c — this module does NOT invent the
    shape; ml.protocol.build_params_message is the single encoder):

        {"type":"params","wave_growth":<float>,"wave_interval":<int>,"num_units":<int>}

    `progress` is clipped to [0, 1] by params_for exactly as always. The
    farm applies the message at EPISODE BOUNDARIES only (§3c).
    """
    p = curriculum.params_for(progress)
    return protocol.build_params_message(
        wave_growth=p.wave_growth,
        wave_interval=p.wave_interval,
        num_units=p.unit_count,
    )
