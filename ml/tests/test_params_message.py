"""T16 — §3c curriculum params message (trainer -> farm, FROZEN wire shape).

Wire shape (STORY_11_PROTOCOL.md §3c):

    {"type":"params","wave_growth":<float>,"wave_interval":<int>,"num_units":<int>}

Flat, trainer -> farm control plane, no ack/seq. The farm applies the
values at EPISODE BOUNDARIES only; malformed input is a hard error, never
silent — the same discipline the tests below pin on the trainer encoder.
"""

import json

import pytest

import ml.curriculum as curriculum
from ml.protocol import (
    ControlPlaneClient,
    ControlProtocolError,
    MemoryTransport,
    PARAMS,
    build_params_message,
    parse_params_message,
)


# ---------------------------------------------------------------- wire shape

def test_build_params_message_exact_shape():
    msg = build_params_message(1.1, 150, 8)
    # §3c: exactly the flat {type, wave_growth, wave_interval, num_units} shape.
    assert set(msg.keys()) == {"type", "wave_growth", "wave_interval", "num_units"}
    assert msg == {"type": "params", "wave_growth": 1.1, "wave_interval": 150, "num_units": 8}
    assert msg["type"] == PARAMS
    # int fields are ints on the wire; wave_growth is normalized to float.
    assert isinstance(msg["wave_interval"], int) and not isinstance(msg["wave_interval"], bool)
    assert isinstance(msg["num_units"], int) and not isinstance(msg["num_units"], bool)
    assert isinstance(msg["wave_growth"], float)
    # JSON-lines round-trip is lossless.
    assert json.loads(json.dumps(msg)) == msg


def test_build_params_message_int_growth_normalized_to_float():
    msg = build_params_message(2, 50, 0)
    assert isinstance(msg["wave_growth"], float)
    assert msg["wave_growth"] == 2.0
    assert msg == {"type": "params", "wave_growth": 2.0, "wave_interval": 50, "num_units": 0}


# ------------------------------------------------------- malformed-input hard errors

@pytest.mark.parametrize("growth", [True, False, "1.1", None, [1.1], float("nan"), float("inf"), 0, -1, -0.5])
def test_build_params_message_rejects_bad_wave_growth(growth):
    with pytest.raises(ControlProtocolError):
        build_params_message(growth, 150, 8)


@pytest.mark.parametrize("interval", [True, 150.0, "150", None, 0, -1, [150], float("nan")])
def test_build_params_message_rejects_bad_wave_interval(interval):
    with pytest.raises(ControlProtocolError):
        build_params_message(1.1, interval, 8)


@pytest.mark.parametrize("units", [True, 8.0, "8", None, -1, [8], float("nan")])
def test_build_params_message_rejects_bad_num_units(units):
    with pytest.raises(ControlProtocolError):
        build_params_message(1.1, 150, units)


def test_send_params_rejects_malformed_before_wire():
    rt = MemoryTransport()
    client = ControlPlaneClient(rt)
    with pytest.raises(ControlProtocolError):
        client.send_params(1.1, 0, 8)  # wave_interval < 1
    with pytest.raises(ControlProtocolError):
        client.send_params(1.1, 150, -1)  # num_units < 0
    with pytest.raises(ControlProtocolError):
        client.send_params("1.1", 150, 8)  # wrong type
    assert rt.outbox == []  # nothing reached the wire


# ---------------------------------------------------------------- parse side

def test_parse_params_message_round_trip():
    msg = build_params_message(1.25, 75, 3)
    parsed = parse_params_message(json.loads(json.dumps(msg)))
    assert parsed.wave_growth == 1.25
    assert parsed.wave_interval == 75
    assert parsed.num_units == 3
    assert parsed.as_wire() == msg


@pytest.mark.parametrize("raw", [
    {"type": "params"},                                            # all fields missing
    {"type": "params", "wave_growth": 1.1, "wave_interval": 150},   # num_units missing
    {"type": "params", "wave_growth": 1.1, "num_units": 8},         # wave_interval missing
    {"type": "params", "wave_interval": 150, "num_units": 8},       # wave_growth missing
    {"type": "params", "wave_growth": "1.1", "wave_interval": 150, "num_units": 8},
    {"type": "params", "wave_growth": True, "wave_interval": 150, "num_units": 8},
    {"type": "params", "wave_growth": 1.1, "wave_interval": "150", "num_units": 8},
    {"type": "params", "wave_growth": 1.1, "wave_interval": 150.0, "num_units": 8},
    {"type": "params", "wave_growth": 1.1, "wave_interval": 150, "num_units": True},
    {"type": "params", "wave_growth": 1.1, "wave_interval": 150, "num_units": None},
    {"type": "params", "wave_growth": 0.0, "wave_interval": 150, "num_units": 8},
    {"type": "params", "wave_growth": 1.1, "wave_interval": 0, "num_units": 8},
    {"type": "params", "wave_growth": 1.1, "wave_interval": 150, "num_units": -1},
    {"type": "freeze"},  # wrong type for this parser
])
def test_parse_params_message_rejects_malformed(raw):
    with pytest.raises(ControlProtocolError):
        parse_params_message(raw)


# ---------------------------------------------------------------- sender path

def test_send_params_writes_wire_line():
    rt = MemoryTransport()
    client = ControlPlaneClient(rt)
    client.send_params(1.1, 150, 8)
    assert len(rt.outbox) == 1
    assert json.loads(rt.outbox[0]) == {"type": "params", "wave_growth": 1.1,
                                        "wave_interval": 150, "num_units": 8}


def test_send_params_matches_encoder():
    rt = MemoryTransport()
    client = ControlPlaneClient(rt)
    client.send_params(2.0, 50, 0)
    assert json.loads(rt.outbox[0]) == build_params_message(2.0, 50, 0)


# ------------------------------------------------- curriculum mapping (§3c)

def test_curriculum_mapping_endpoints():
    """progress 0.0 -> gentle ramp start; 1.0 -> shipped defaults (row 79)."""
    cur = curriculum.Curriculum()
    early = cur.params_for(0.0)
    late = cur.params_for(1.0)
    assert early.wave_growth == pytest.approx(1.1)
    assert early.wave_interval == 150
    assert early.unit_count == 8
    assert late.wave_growth == pytest.approx(1.2)   # SHIPPED_WAVE_GROWTH
    assert late.wave_interval == 100                # SHIPPED_WAVE_INTERVAL
    assert late.unit_count == 4                     # SHIPPED_UNIT_COUNT


def test_curriculum_params_message_endpoints():
    cur = curriculum.Curriculum()
    msg0 = curriculum.params_message(cur, 0.0)
    assert set(msg0.keys()) == {"type", "wave_growth", "wave_interval", "num_units"}
    assert msg0["type"] == "params"
    assert msg0["wave_growth"] == pytest.approx(1.1)
    assert msg0["wave_interval"] == 150
    assert msg0["num_units"] == 8

    parsed = parse_params_message(msg0)
    assert parsed.wave_growth == pytest.approx(1.1)
    assert parsed.wave_interval == 150
    assert parsed.num_units == 8

    msg1 = curriculum.params_message(cur, 1.0)
    assert msg1["type"] == "params"
    assert msg1["wave_growth"] == pytest.approx(1.2)
    assert msg1["wave_interval"] == 100
    assert msg1["num_units"] == 4


def test_curriculum_params_message_matches_configure_params():
    """The §3c mapping is exactly params_for(progress).as_configure_params()."""
    cur = curriculum.Curriculum()
    for progress in (0.0, 0.25, 0.5, 0.75, 1.0):
        msg = curriculum.params_message(cur, progress)
        cp = cur.configure_params(progress)
        assert msg == build_params_message(cp["wave_growth"], cp["wave_interval"], cp["num_units"])
        parsed = parse_params_message(msg)
        assert parsed.wave_growth == pytest.approx(cp["wave_growth"])
        assert parsed.wave_interval == cp["wave_interval"]
        assert parsed.num_units == cp["num_units"]


def test_curriculum_params_message_progress_clipped():
    """Out-of-range progress is clipped by params_for, never raised."""
    cur = curriculum.Curriculum()
    assert curriculum.params_message(cur, -1.0) == curriculum.params_message(cur, 0.0)
    assert curriculum.params_message(cur, 2.0) == curriculum.params_message(cur, 1.0)
