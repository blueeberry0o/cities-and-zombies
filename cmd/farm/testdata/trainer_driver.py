#!/usr/bin/env python3
"""Trainer-side driver for the cmd/farm cross-language interop test.

Speaks the frozen control plane with the repo's ml package (the reference
trainer implementations):

- reads the farm's obs_batch_ready via ControlPlaneClient (schema-checked,
  parallel env_ids/slot_indices),
- validates + reads the data plane (header magic/version/slot-size, slot
  shapes) via DataPlaneReader — STORY_11_PROTOCOL.md §3a,
- replies with a trainer-shaped FLAT actions batch (§3b:
  {"type":"actions","actions":[{"env_id":i,"cmd":c,
  "target_x":x,"target_y":y}]}, NO batch_seq) via
  ControlPlaneClient.send_actions(ActionPayload...),
- collects episode_ends, sends shutdown; once the farm has exited (stdin EOF)
  the ring file is quiesced — it is then re-verified byte-exact and a result
  JSON is written for the Go test.

Modes:
  mixed    env 0 skips; envs 1..3 move-to (non-skip) — the interop case
  allskip  every env skips — the control for "non-skip changes state"
  params   every env skips, AND the trainer sends one §3c curriculum
           params message ({"type":"params","wave_growth":2.0,
           "wave_interval":50,"num_units":0}) via
           ControlPlaneClient.send_params right after the first
           obs_batch_ready — the Go farm must apply it at the next
           episode boundary (T16 cross-language round-trip)

Usage: trainer_driver.py MODE RING_PATH RESULT_PATH

Diagnostics go to stderr ONLY — stdout is the control plane to the farm.
"""

from __future__ import annotations

import hashlib
import json
import sys
from pathlib import Path

# Import the repo's ml package (citiesandzombies/ml) by repo-root path.
ROOT = Path(__file__).resolve().parents[3]
sys.path.insert(0, str(ROOT))

from ml import protocol as P  # noqa: E402


class StdioTransport:
    """Control-plane transport: read_line from stdin, write_line to stdout."""

    def read_line(self) -> str:
        line = sys.stdin.readline()
        if not line:
            raise EOFError("farm closed the control plane")
        return line.rstrip("\n")

    def write_line(self, line: str) -> None:
        sys.stdout.write(line + "\n")
        sys.stdout.flush()


def actions_for(mode: str, env_ids: list[int]) -> list[P.ActionPayload]:
    """Trainer-shaped §3b actions: flat env_id/cmd/target_x/target_y."""
    if mode in ("allskip", "params"):
        return [P.ActionPayload(env_id=e, cmd=0) for e in env_ids]
    if mode == "mixed":
        # env 0 skips (no meaningful target); envs 1..3 move-to, distinct
        # in-grid corners. W=200, H=150 (frozen schema).
        targets = {1: (0, 0), 2: (199, 0), 3: (0, 149)}
        out = []
        for e in env_ids:
            if e == 0:
                out.append(P.ActionPayload(env_id=0, cmd=0))
            else:
                x, y = targets.get(e, (100, 75))
                out.append(P.ActionPayload(env_id=e, cmd=1, target_x=x, target_y=y))
        return out
    raise SystemExit(f"unknown mode {mode!r}")


def main() -> int:
    mode, ring_path, result_path = sys.argv[1], Path(sys.argv[2]), Path(sys.argv[3])
    client = P.ControlPlaneClient(StdioTransport())

    # First control message must be obs_batch_ready with the frozen schema.
    ob = client.connect()
    first_env_ids = list(ob.env_ids)
    print(f"driver: first batch env_ids={first_env_ids} schema={ob.schema_version}",
          file=sys.stderr)
    if mode == "params":
        # §3c curriculum ramp: the trainer is the source of truth. Self-check
        # the encoder (strict shape + ranges) before putting it on the wire;
        # the farm's parser is the consumer of record.
        m = P.build_params_message(wave_growth=2.0, wave_interval=50, num_units=0)
        parsed = P.parse_params_message(m)
        assert parsed.wave_growth == 2.0 and parsed.wave_interval == 50 and parsed.num_units == 0
        client.send_params(wave_growth=2.0, wave_interval=50, num_units=0)
        print("driver: sent §3c params message", file=sys.stderr)
    # Answer the FIRST batch like any other obs_batch_ready.
    client.send_actions(actions_for(mode, ob.env_ids))

    ends: list[object] = []
    ends_detail: list[dict] = []
    n_batches = 0
    slot_count = 0
    slot_bytes = 0
    sha = ""
    with P.DataPlaneReader(ring_path) as reader:
        slot_count = reader.slot_count
        slot_bytes = reader.slot_size
        while True:
            try:
                raw = client.read_message()
            except EOFError:
                break  # farm exited: the ring file is now quiesced
            mtype = raw.get("type")
            if mtype == "obs_batch_ready":
                n_batches += 1
                b = P._parse_obs_batch_ready(raw)  # validates schema + parallel lists
                reader.read_batch(b.slot_indices)   # §3a shapes hard-checked
                client.send_actions(actions_for(mode, b.env_ids))
            elif mtype == "episode_end":
                P._parse_episode_end(raw)  # validates schema_version + outcome
                ends.append(raw.get("digest"))
                ends_detail.append({"episode_seq": raw.get("episode_seq"),
                                    "params_hash": raw.get("params_hash")})
            # freeze/unfreeze/shutdown: unexpected in this flow; ignored.

    # Best-effort clean termination signal (the farm may already be gone).
    try:
        client.shutdown()
    except (BrokenPipeError, OSError):
        pass

    # Quiesced-ring verification (§3a byte-exactness, cross-language).
    blob = ring_path.read_bytes()
    sha = hashlib.sha256(blob).hexdigest()
    with P.DataPlaneReader(ring_path) as reader2:
        if reader2.version != 1 or reader2.slot_count != slot_count \
                or reader2.slot_size != slot_bytes:
            raise SystemExit("data-plane header changed mid-run")
        for i in range(reader2.slot_count):
            reader2.read_slot(i)  # magic/version/slot-size + shapes hard-checked

    result = {
        "mode": mode,
        "schema_version": ob.schema_version,
        "first_env_ids": first_env_ids,
        "slot_count": slot_count,
        "slot_bytes": slot_bytes,
        "sha256": sha,
        "ends": len(ends),
        "digests": sorted(str(e) for e in ends),
        "ends_detail": sorted(ends_detail, key=lambda d: d["episode_seq"] or 0),
        "n_batches": n_batches,
    }
    result_path.write_text(json.dumps(result, sort_keys=True))
    print(f"driver: done ends={len(ends)} batches={n_batches}", file=sys.stderr)
    return 0


if __name__ == "__main__":
    try:
        sys.exit(main())
    except SystemExit:
        raise
    except BaseException:
        import traceback
        traceback.print_exc()
        sys.exit(1)