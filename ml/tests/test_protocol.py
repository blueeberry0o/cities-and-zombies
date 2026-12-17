"""Protocol consumer: control-plane client + data-plane reader."""

import json
import struct

import numpy as np
import pytest

import ml.schema as schema
from ml.protocol import (
    ActionPayload,
    ControlPlaneClient,
    ControlProtocolError,
    DataPlaneReader,
    EpisodeEnd,
    HEADER_BYTES,
    MAGIC,
    MemoryTransport,
    ObsBatchReady,
    Observation,
    VERSION,
    build_actions_message,
    build_freeze_message,
    build_shutdown_message,
    build_unfreeze_message,
    read_batch_from_message,
)


def _write_slot(f, planes, scalars):
    f.write(np.asarray(planes, dtype=np.float32).tobytes())
    f.write(np.asarray(scalars, dtype=np.float32).tobytes())


def _make_ring(tmp_path, slots=2):
    """Build a synthetic data-plane ring file; returns (path, [(planes, scalars), ...])."""
    rng = np.random.default_rng(0)
    data = []
    path = tmp_path / "ring.bin"
    slot_size = (schema.C_SPATIAL * schema.H * schema.W + schema.N_SCALARS) * 4
    with open(path, "wb") as f:
        f.write(MAGIC)
        f.write(struct.pack("<I", VERSION))
        f.write(struct.pack("<I", slots))
        f.write(struct.pack("<Q", slot_size))
        for i in range(slots):
            planes = rng.random((schema.C_SPATIAL, schema.H, schema.W)).astype(np.float32)
            scalars = rng.random((schema.N_SCALARS,)).astype(np.float32)
            _write_slot(f, planes, scalars)
            data.append((planes, scalars))
    return path, data


# ------------------------------------------------------------------ client

def test_write_messages_are_valid_json_lines():
    rt = MemoryTransport()
    client = ControlPlaneClient(rt)
    msg = build_actions_message([ActionPayload(env_id=1, cmd=schema.ACTION_SKIP)])
    assert msg["type"] == "actions"
    parsed = json.dumps(msg)
    assert json.loads(parsed)["actions"][0]["cmd"] == schema.ACTION_SKIP


def test_send_freeze_unfreeze_shutdown_write_correct_lines():
    rt = MemoryTransport()
    client = ControlPlaneClient(rt)
    client.send_freeze()
    client.send_unfreeze()
    client.shutdown()
    lines = rt.outbox
    assert [json.loads(l)["type"] for l in lines] == ["freeze", "unfreeze", "shutdown"]


def test_send_actions_message_round_trips_through_transport():
    rt = MemoryTransport()
    client = ControlPlaneClient(rt)
    actions = [
        ActionPayload(env_id=7, cmd=schema.ACTION_MOVE_TO, target_x=10, target_y=11),
        ActionPayload(env_id=7, cmd=schema.ACTION_SKIP),
    ]
    client.send_actions(actions)
    line = rt.outbox[0]
    msg = json.loads(line)
    assert msg["type"] == "actions"
    assert msg["actions"][0]["env_id"] == 7
    assert msg["actions"][0]["cmd"] == schema.ACTION_MOVE_TO
    assert msg["actions"][0]["target_x"] == 10
    assert msg["actions"][0]["target_y"] == 11
    assert msg["actions"][1]["cmd"] == schema.ACTION_SKIP
    assert msg["actions"][1].get("target_x") is None


def test_connect_first_message_must_be_obs_batch_ready():
    rt = MemoryTransport()
    rt.push({"type": "episode_end", "env_id": 1, "seed": 1, "params_hash": "x",
             "ticks": 1, "final_score": 0.0, "outcome": "lost", "schema_version": 1})
    client = ControlPlaneClient(rt)
    with pytest.raises(ControlProtocolError, match="first control message"):
        client.connect()


def test_connect_schema_version_mismatch_hard_error():
    rt = MemoryTransport()
    rt.push({"type": "obs_batch_ready", "schema_version": 99,
             "env_ids": [1], "slot_indices": [0]})
    client = ControlPlaneClient(rt)
    with pytest.raises(ControlProtocolError):
        client.connect()


def test_connect_valid_message_returns_parsed_batch():
    rt = MemoryTransport()
    rt.push({"type": "obs_batch_ready", "schema_version": 1,
             "env_ids": [10, 11], "slot_indices": [3, 4]})
    client = ControlPlaneClient(rt)
    msg = client.connect()
    assert isinstance(msg, ObsBatchReady)
    assert msg.env_ids == [10, 11]
    assert msg.slot_indices == [3, 4]
    assert msg.schema_version == 1


def test_connect_stream_close_raises():
    rt = MemoryTransport()
    client = ControlPlaneClient(rt)
    with pytest.raises(EOFError):
        client.connect()


def test_wait_episode_end_parses_and_drains_others():
    rt = MemoryTransport()
    rt.push({"type": "obs_batch_ready", "schema_version": 1,
             "env_ids": [1], "slot_indices": [0]})
    rt.push({"type": "episode_end", "env_id": 1, "seed": 42, "params_hash": "abc",
             "ticks": 1000, "final_score": 123.5, "outcome": "horizon",
             "schema_version": 1})
    client = ControlPlaneClient(rt)
    end = client.wait_episode_end()
    assert isinstance(end, EpisodeEnd)
    assert end.env_id == 1 and end.outcome == "horizon"
    assert end.final_score == 123.5
    # the obs_batch_ready encountered along the way is drained, not silently dropped
    assert len(client.skipped_messages) == 1
    assert client.skipped_messages[0]["type"] == "obs_batch_ready"


def test_wait_episode_end_unknown_outcome_hard_error():
    rt = MemoryTransport()
    rt.push({"type": "episode_end", "env_id": 1, "seed": 42, "params_hash": "abc",
             "ticks": 1000, "final_score": 1.0, "outcome": "exploded",
             "schema_version": 1})
    client = ControlPlaneClient(rt)
    with pytest.raises(ControlProtocolError, match="outcome"):
        client.wait_episode_end()


def test_wait_episode_end_bad_schema_version_hard_error():
    rt = MemoryTransport()
    rt.push({"type": "episode_end", "env_id": 1, "seed": 42, "params_hash": "abc",
             "ticks": 1000, "final_score": 1.0, "outcome": "horizon",
             "schema_version": 2})
    client = ControlPlaneClient(rt)
    with pytest.raises(ControlProtocolError):
        client.wait_episode_end()


def test_action_payload_validation():
    ActionPayload(env_id=1, cmd=schema.ACTION_SKIP)  # ok
    ActionPayload(env_id=1, cmd=schema.ACTION_MOVE_TO, target_x=0, target_y=0)  # ok
    with pytest.raises(ControlProtocolError):
        ActionPayload(env_id=1, cmd=schema.ACTION_MOVE_TO)               # missing target
    with pytest.raises(ControlProtocolError):
        ActionPayload(env_id=1, cmd=schema.ACTION_SKIP, target_x=0, target_y=0)  # skip+target
    with pytest.raises(ControlProtocolError):
        ActionPayload(env_id=1, cmd=99)                                   # out of range
    with pytest.raises(ControlProtocolError):
        ActionPayload(env_id=1, cmd=schema.ACTION_BUILD_TOWER, target_x=200, target_y=0)  # out of bounds


def test_obs_batch_ready_validation():
    with pytest.raises(ControlProtocolError):
        ObsBatchReady(env_ids=[1, 2], slot_indices=[0], schema_version=1)  # parallel mismatch
    with pytest.raises(ControlProtocolError):
        ObsBatchReady(env_ids=[1], slot_indices=[0], schema_version=2)     # schema mismatch


# -------------------------------------------------------------- data plane

def test_reader_reads_slots_identity(tmp_path):
    path, data = _make_ring(tmp_path, slots=2)
    with DataPlaneReader(path) as reader:
        assert reader.slot_count == 2
        obs = reader.read_slot(0)
        assert obs.slot_index == 0
        assert obs.planes.shape == (schema.C_SPATIAL, schema.H, schema.W)
        assert obs.scalars.shape == (schema.N_SCALARS,)
        np.testing.assert_allclose(obs.planes, data[0][0], atol=1e-6)
        np.testing.assert_allclose(obs.scalars, data[0][1], atol=1e-6)


def test_reader_read_batch_preserves_order(tmp_path):
    path, data = _make_ring(tmp_path, slots=3)
    with DataPlaneReader(path) as reader:
        obs = reader.read_batch([2, 0, 1])
        assert [o.slot_index for o in obs] == [2, 0, 1]
        np.testing.assert_allclose(obs[0].planes, data[2][0], atol=1e-6)


def test_reader_out_of_range_slot_hard_error(tmp_path):
    path, _ = _make_ring(tmp_path, slots=2)
    with DataPlaneReader(path) as reader:
        with pytest.raises(ControlProtocolError):
            reader.read_slot(2)


def test_reader_bad_magic_hard_error(tmp_path):
    path = tmp_path / "bad.bin"
    path.write_bytes(b"XXXXXXXX" + b"\x01\x00\x00\x00" + b"\x01\x00\x00\x00" + b"\x00\x00\x00\x00\x00\x00\x00\x00")
    with pytest.raises(ControlProtocolError):
        DataPlaneReader(path)


def test_reader_wrong_version_hard_error(tmp_path):
    path = tmp_path / "v2.bin"
    path.write_bytes(MAGIC + struct.pack("<I", 2) + struct.pack("<I", 1) +
                     struct.pack("<Q", (schema.C_SPATIAL * schema.H * schema.W + schema.N_SCALARS) * 4))
    with pytest.raises(ControlProtocolError, match="version"):
        DataPlaneReader(path)


def test_reader_wrong_slot_size_hard_error(tmp_path):
    path = tmp_path / "badslot.bin"
    path.write_bytes(MAGIC + struct.pack("<I", VERSION) + struct.pack("<I", 1) + struct.pack("<Q", 999))
    with pytest.raises(ControlProtocolError, match="slot size"):
        DataPlaneReader(path)


def test_reader_too_small_hard_error(tmp_path):
    path = tmp_path / "tiny.bin"
    path.write_bytes(b"\x01\x02\x03")
    with pytest.raises(ControlProtocolError):
        DataPlaneReader(path)


def test_observation_shape_validation(tmp_path):
    path, _ = _make_ring(tmp_path, slots=1)
    with DataPlaneReader(path) as reader:
        with pytest.raises(ControlProtocolError):
            Observation(slot_index=0,
                        planes=np.zeros((5, 10, 10), dtype=np.float32),
                        scalars=np.zeros((schema.N_SCALARS,), dtype=np.float32))
        with pytest.raises(ControlProtocolError):
            Observation(slot_index=0,
                        planes=np.zeros((schema.C_SPATIAL, schema.H, schema.W), dtype=np.float32),
                        scalars=np.zeros((2,), dtype=np.float32))


def test_read_batch_from_message_maps_env_ids(tmp_path):
    path, data = _make_ring(tmp_path, slots=3)
    msg = ObsBatchReady(env_ids=[11, 12], slot_indices=[2, 0], schema_version=1)
    with DataPlaneReader(path) as reader:
        paired = read_batch_from_message(msg, reader)
        assert [env_id for env_id, _ in paired] == [11, 12]
        assert paired[0][1].slot_index == 2
        assert paired[1][1].slot_index == 0
        np.testing.assert_allclose(paired[0][1].planes, data[2][0], atol=1e-6)
