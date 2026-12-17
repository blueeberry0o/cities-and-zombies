// protocol.go — Story 11 T5: the policy boundary protocol (Go producer side).
//
// Implemented per STORY_11_PROTOCOL.md (frozen seam):
//
//   - Control plane: stdio JSON-lines between the farm (Go) and the trainer
//     (Python). One JSON object per line; exactly six message types, with
//     fields per the protocol:
//     obs_batch_ready  (farm -> trainer) observation batch ready, carries
//     slot offsets into the data plane (plus per-env headers)
//     actions         (trainer -> farm) per-env commands inline (tiny)
//     freeze          (trainer -> farm) stop episode advancement
//     unfreeze        (trainer -> farm) resume episode advancement
//     episode_end     (farm -> trainer) one episode terminated
//     shutdown        (either side)     clean termination
//   - Data plane: memory-mapped binary file, a ring of float32 slots, each
//     slot holding one env's encoding (C_spatial*H*W floats + scalars).
//     obs_batch_ready carries the slot base + count + bytes-per-slot.
//
// Every control-plane message carries schema_version; the farm hard-errors at
// startup if its compiled-in ObsSchemaVersion is not the protocol's v1 (the
// producer-side half of the §6 pinning rule — the consumer (trainer) re-checks
// the same constant at connection time and fails loudly on mismatch).
//
// Transport-agnostic by construction: the shapes are transport-agnostic, so
// the v2 in-process variant (row 67) reuses the same types.
package main

import (
	"encoding/json"
	"fmt"

	"citiesandzombies/contract"
	"citiesandzombies/game"
)

// Control-plane message types (frozen set, STORY_11_PROTOCOL.md §3).
const (
	MsgObsBatchReady = "obs_batch_ready"
	MsgActions       = "actions"
	MsgFreeze        = "freeze"
	MsgUnfreeze      = "unfreeze"
	MsgEpisodeEnd    = "episode_end"
	MsgShutdown      = "shutdown"
)

// EnvHeader identifies one episode inside a batch.
type EnvHeader struct {
	EnvID      int    `json:"env_id"`
	EpisodeSeq int64  `json:"episode_seq"`
	Seed       int64  `json:"seed"`
	Tick       int64  `json:"tick"`
	ParamsHash string `json:"params_hash"`
}

// ObsBatchReady is the farm -> trainer batch-ready signal. The observation
// tensors themselves live in the data plane (ring); they are NOT carried in
// the envelope (the whole point of the mmap data plane — JSON-lines would
// serialize ~150MB/s of floats per step).
type ObsBatchReady struct {
	Type          string      `json:"type"`
	SchemaVersion int         `json:"schema_version"`
	BatchSeq      int64       `json:"batch_seq"`
	Count         int         `json:"count"`
	SlotBase      int         `json:"slot_base"`
	SlotBytes     int         `json:"slot_bytes"`
	Envs          []EnvHeader `json:"envs"`
}

// CellTarget is the (x, y) cell of a target. Nil in actions means "no
// target" (skip commands); out-of-range targets are sim-side rejections.
type CellTarget struct {
	X int32 `json:"x"`
	Y int32 `json:"y"`
}

// ActionMsg is one env's action at one decision point. cmd is the frozen
// enum (0=skip, 1=move-to, 2=build-wall, 3=build-tower, 4=demolish); target
// is nil for skip (protocol §2).
type ActionMsg struct {
	Cmd    int         `json:"cmd"`
	Target *CellTarget `json:"target"`
}

// Actions is the trainer -> farm action batch. Actions[i] is the action for
// the i-th env of the current obs_batch_ready (index-aligned, in emitted
// order). A missing or short entry is a silent skip (sim-side no-op).
type Actions struct {
	Type     string      `json:"type"`
	BatchSeq int64       `json:"batch_seq"`
	Actions  []ActionMsg `json:"actions"`
}

// EpisodeEnd is the farm -> trainer termination signal for one episode
// (protocol §5: env_id, seed, params hash, ticks, final score, outcome,
// schema version; digest is folded in as well — it is the canonical state
// chain and costs nothing).
type EpisodeEnd struct {
	Type          string `json:"type"`
	SchemaVersion int    `json:"schema_version"`
	EnvID         int    `json:"env_id"`
	EpisodeSeq    int64  `json:"episode_seq"`
	Seed          int64  `json:"seed"`
	Ticks         int64  `json:"ticks"`
	Score         int64  `json:"score"`
	Outcome       string `json:"outcome"`
	ParamsHash    string `json:"params_hash"`
	Digest        string `json:"digest"`
}

// FreezeMsg and UnfreezeMsg carry no payload beyond the type (protocol §4).
type FreezeMsg struct {
	Type string `json:"type"`
}

type UnfreezeMsg struct {
	Type string `json:"type"`
}

// ShutdownMsg is emitted by either side to request clean termination.
type ShutdownMsg struct {
	Type   string `json:"type"`
	Reason string `json:"reason,omitempty"`
}

// checkSchemaVersion is the startup gate (T5). It hard-errors unless the
// compiled-in ObsSchemaVersion is the protocol's v1 — never silently
// serving a mismatched schema.
func checkSchemaVersion() error {
	if game.ObsSchemaVersion != 1 {
		return fmt.Errorf("policy boundary: ObsSchemaVersion = %d, want 1 (protocol v1) — refusing to start", game.ObsSchemaVersion)
	}
	return nil
}

// actionToGame converts a decoded ActionMsg to the sim's Action. Out-of-range
// cmds normalize to skip (the sim can never receive a cmd outside 0..4);
// non-skip actions with a nil target also normalize to skip (a nil target is
// meaningless for move-to/build/demolish — same discipline as RunEpisode).
func actionToGame(m ActionMsg) game.Action {
	if m.Cmd < 0 || m.Cmd >= game.ActionCount {
		return game.Action{Cmd: game.ActionSkip}
	}
	cmd := game.ActionType(m.Cmd)
	if cmd == game.ActionSkip {
		return game.Action{Cmd: game.ActionSkip}
	}
	if m.Target == nil {
		return game.Action{Cmd: game.ActionSkip}
	}
	return game.Action{
		Cmd:    cmd,
		Target: contract.Vec2{X: m.Target.X, Y: m.Target.Y},
	}
}

// parseControlMessage decodes one stdin/stdout line into a typed message.
// Only the trainer -> farm types are accepted (actions, freeze, unfreeze,
// shutdown); obs_batch_ready and episode_end are farm -> trainer messages and
// are protocol violations on the input path.
func parseControlMessage(line []byte) (any, error) {
	var head struct {
		Type string `json:"type"`
	}
	if err := json.Unmarshal(line, &head); err != nil {
		return nil, fmt.Errorf("protocol: malformed JSON: %w", err)
	}
	switch head.Type {
	case MsgActions:
		var m Actions
		if err := json.Unmarshal(line, &m); err != nil {
			return nil, fmt.Errorf("protocol: malformed actions: %w", err)
		}
		if m.Type != MsgActions {
			return nil, fmt.Errorf("protocol: actions type mismatch (%q)", m.Type)
		}
		return m, nil
	case MsgFreeze:
		return FreezeMsg{Type: MsgFreeze}, nil
	case MsgUnfreeze:
		return UnfreezeMsg{Type: MsgUnfreeze}, nil
	case MsgShutdown:
		var m ShutdownMsg
		if err := json.Unmarshal(line, &m); err != nil {
			return nil, fmt.Errorf("protocol: malformed shutdown: %w", err)
		}
		return m, nil
	case MsgObsBatchReady:
		return nil, fmt.Errorf("protocol: obs_batch_ready is a farm -> trainer message (not valid input)")
	case MsgEpisodeEnd:
		return nil, fmt.Errorf("protocol: episode_end is a farm -> trainer message (not valid input)")
	default:
		return nil, fmt.Errorf("protocol: unknown message type %q", head.Type)
	}
}

// encodeMessage marshals one message to a single JSON line (newline-terminated).
func encodeMessage(msg any) ([]byte, error) {
	b, err := json.Marshal(msg)
	if err != nil {
		return nil, fmt.Errorf("protocol: encode %T: %w", msg, err)
	}
	b = append(b, '\n')
	return b, nil
}
