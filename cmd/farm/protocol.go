// protocol.go — Story 11 T5 (+ Wave 2 follow-up): the policy boundary protocol
// (Go producer side).
//
// Implemented per STORY_11_PROTOCOL.md (frozen seam):
//
//   - Control plane: stdio JSON-lines between the farm (Go) and the trainer
//     (Python). One JSON object per line; exactly six message types, with
//     fields per the protocol:
//     obs_batch_ready  (farm -> trainer) observation batch ready, carrying
//     parallel env_ids/slot_indices lists (§3a, FROZEN)
//     actions         (trainer -> farm) per-env commands inline (§3b, FROZEN:
//     FLAT {"type":"actions","actions":[{"env_id":i,"cmd":c,
//     "target_x":x,"target_y":y}]}, NO batch_seq on the wire)
//     freeze          (trainer -> farm) stop episode advancement
//     unfreeze        (trainer -> farm) resume episode advancement
//     episode_end     (farm -> trainer) one episode terminated
//     shutdown        (either side)     clean termination
//   - Data plane: memory-mapped binary file (ring of float32 slots, §3a).
//     obs_batch_ready carries slot indices, never the tensors themselves
//     (the whole point of the mmap data plane).
//
// Every control-plane message carries schema_version; the farm hard-errors at
// startup if its compiled-in ObsSchemaVersion is not the protocol's v1 (the
// producer-side half of the §6 pinning rule — the consumer (trainer) re-checks
// the same constant at connection time and fails loudly on mismatch).
//
// Malformed input discipline (§3b): the input path rejects malformed lines
// hard — unknown types, missing required fields, bad types are errors, never
// silent. Diagnostics go to stderr, NEVER stdout (stdout is strictly
// JSON-lines).
//
// Transport-agnostic by construction: the shapes are transport-agnostic, so
// the v2 in-process variant (row 67) reuses the same types.
package main

import (
	"encoding/json"
	"fmt"
	"math"

	"citiesandzombies/contract"
	"citiesandzombies/game"
)

// Control-plane message types (frozen set, STORY_11_PROTOCOL.md §3/§3c).
const (
	MsgObsBatchReady = "obs_batch_ready"
	MsgActions       = "actions"
	MsgFreeze        = "freeze"
	MsgUnfreeze      = "unfreeze"
	MsgEpisodeEnd    = "episode_end"
	MsgShutdown      = "shutdown"
	MsgParams        = "params" // §3c curriculum ramp (trainer -> farm)
)

// ObsBatchReady is the farm -> trainer batch-ready signal (§3a, FROZEN). The
// observation tensors live in the data plane (ring), NOT in the envelope.
// env_ids and slot_indices are parallel lists (len == env count).
type ObsBatchReady struct {
	Type          string `json:"type"`
	SchemaVersion int    `json:"schema_version"`
	EnvIDs        []int  `json:"env_ids"`
	SlotIndices   []int  `json:"slot_indices"`
}

// ActionMsg is one env's action at one decision point, in the §3b FLAT wire
// shape: {"env_id":<int>,"cmd":<int>,"target_x":<int|null>,"target_y":<int|null>}.
// env_id and cmd are required; target_x/target_y carry the cell for non-skip
// cmds and are absent (null) for skip (cmd 0). cmd is the frozen enum
// (0=skip, 1=move-to, 2=build-wall, 3=build-tower, 4=demolish).
//
// There is NO batch_seq on the wire (§3b): §3a's obs_batch_ready carries no
// sequence number, so the trainer cannot echo one. Staleness/backpressure is
// handled by the lockstep loop + freeze gate, not by a wire sequence. A
// batch_seq field on an incoming line (legacy/foreign producer) is ignored —
// encoding/json drops unknown fields and the farm must not require it.
type ActionMsg struct {
	EnvID   int  `json:"env_id"`
	Cmd     int  `json:"cmd"`
	TargetX *int `json:"target_x"`
	TargetY *int `json:"target_y"`
}

// Actions is the trainer -> farm action batch (§3b canonical shape). Actions
// are self-describing: each entry carries its own env_id, so the farm routes
// by env id, never by position ("no positional dependence", §3b).
type Actions struct {
	Type    string      `json:"type"`
	Actions []ActionMsg `json:"actions"`
}

// ParamsMsg is the §3c curriculum ramp message (trainer -> farm, FROZEN wire
// shape): {"type":"params","wave_growth":<float>,"wave_interval":<int>,
// "num_units":<int>}. Flat, no ack/seq: the trainer is the source of truth
// (ml/curriculum.py params_for), the farm is an applier. The farm applies the
// values at EPISODE BOUNDARIES only — never mid-episode (§3c determinism
// rule); the scheduler queues the message and applies it when a slot is
// refilled (farm.go refill -> applyPendingParams).
type ParamsMsg struct {
	Type         string  `json:"type"`
	WaveGrowth   float64 `json:"wave_growth"`
	WaveInterval int64   `json:"wave_interval"`
	NumUnits     int     `json:"num_units"`
}

// paramsWire is the raw §3c shape used at parse time. Pointer fields
// distinguish "absent" from "zero", which is what the strict missing-field
// discipline needs (same pattern as actionWire): all three fields are
// REQUIRED; wrong JSON types are hard errors from encoding/json.
type paramsWire struct {
	WaveGrowth   *float64 `json:"wave_growth"`
	WaveInterval *int64   `json:"wave_interval"`
	NumUnits     *int     `json:"num_units"`
}

// parseParamsMessage decodes and validates one §3c params line. Hard error on
// any malformed shape: missing field, wrong JSON type, out-of-range value —
// never silent (same discipline as parseAction). Validation ranges mirror the
// farm's config validation: wave_interval >= 1, num_units >= 0; wave_growth
// must be finite and > 0 (game/ clamps <= 0, but a non-positive growth is a
// malformed curriculum value — rejected at the boundary, never silently fixed).
func parseParamsMessage(line []byte) (ParamsMsg, error) {
	var w paramsWire
	if err := json.Unmarshal(line, &w); err != nil {
		return ParamsMsg{}, fmt.Errorf("protocol: params: malformed: %w", err)
	}
	if w.WaveGrowth == nil {
		return ParamsMsg{}, fmt.Errorf("protocol: params: missing required field wave_growth")
	}
	if w.WaveInterval == nil {
		return ParamsMsg{}, fmt.Errorf("protocol: params: missing required field wave_interval")
	}
	if w.NumUnits == nil {
		return ParamsMsg{}, fmt.Errorf("protocol: params: missing required field num_units")
	}
	if math.IsNaN(*w.WaveGrowth) || math.IsInf(*w.WaveGrowth, 0) || *w.WaveGrowth <= 0 {
		return ParamsMsg{}, fmt.Errorf("protocol: params: wave_growth must be finite and > 0 (got %v)", *w.WaveGrowth)
	}
	if *w.WaveInterval < 1 {
		return ParamsMsg{}, fmt.Errorf("protocol: params: wave_interval must be >= 1 (got %d)", *w.WaveInterval)
	}
	if *w.NumUnits < 0 {
		return ParamsMsg{}, fmt.Errorf("protocol: params: num_units must be >= 0 (got %d)", *w.NumUnits)
	}
	return ParamsMsg{
		Type:         MsgParams,
		WaveGrowth:   *w.WaveGrowth,
		WaveInterval: *w.WaveInterval,
		NumUnits:     *w.NumUnits,
	}, nil
}

// EpisodeEnd is the farm -> trainer termination signal for one episode
// (protocol §5: env_id, seed, params hash, ticks, final score, outcome,
// schema version; episode_seq and digest are folded in as extras — digest is
// the canonical state chain, episode_seq aids replay/dedup; the reference
// reader ignores extras).
type EpisodeEnd struct {
	Type          string `json:"type"`
	SchemaVersion int    `json:"schema_version"`
	EnvID         int    `json:"env_id"`
	EpisodeSeq    int64  `json:"episode_seq"`
	Seed          int64  `json:"seed"`
	Ticks         int64  `json:"ticks"`
	FinalScore    int64  `json:"final_score"`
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

// actionWire is the raw §3b per-action shape used at parse time. Pointer
// fields distinguish "absent" from "zero", which is what the strict
// missing-field discipline needs: env_id and cmd are REQUIRED, and
// target_x/target_y are required together for non-skip cmds (ignored for
// skip).
type actionWire struct {
	EnvID   *int `json:"env_id"`
	Cmd     *int `json:"cmd"`
	TargetX *int `json:"target_x"`
	TargetY *int `json:"target_y"`
}

// parseAction decodes and validates one §3b per-action object. Hard error on
// any malformed shape: missing env_id/cmd, out-of-range cmd, missing or
// half-present target for a non-skip cmd, bad JSON types.
func parseAction(idx int, elem []byte) (ActionMsg, error) {
	var w actionWire
	if err := json.Unmarshal(elem, &w); err != nil {
		return ActionMsg{}, fmt.Errorf("protocol: actions[%d]: malformed: %w", idx, err)
	}
	if w.EnvID == nil {
		return ActionMsg{}, fmt.Errorf("protocol: actions[%d]: missing required field env_id", idx)
	}
	if w.Cmd == nil {
		return ActionMsg{}, fmt.Errorf("protocol: actions[%d]: missing required field cmd", idx)
	}
	if *w.Cmd < 0 || *w.Cmd >= game.ActionCount {
		return ActionMsg{}, fmt.Errorf("protocol: actions[%d]: cmd %d out of range [0, %d)", idx, *w.Cmd, game.ActionCount)
	}
	// target_x/target_y: required together for non-skip cmds; must be present
	// together or absent together for every cmd (skip ignores any target).
	if (w.TargetX == nil) != (w.TargetY == nil) {
		return ActionMsg{}, fmt.Errorf("protocol: actions[%d]: target_x/target_y must be present together", idx)
	}
	if *w.Cmd != int(game.ActionSkip) && w.TargetX == nil {
		return ActionMsg{}, fmt.Errorf("protocol: actions[%d]: cmd %d requires target_x/target_y", idx, *w.Cmd)
	}
	m := ActionMsg{EnvID: *w.EnvID, Cmd: *w.Cmd}
	if w.TargetX != nil {
		x, y := *w.TargetX, *w.TargetY
		m.TargetX, m.TargetY = &x, &y
	}
	return m, nil
}

// actionToGame converts a decoded ActionMsg to the sim's Action. Out-of-range
// cmds normalize to skip (defense in depth — the parser already rejects them,
// and the sim can never receive a cmd outside 0..4); non-skip actions with a
// missing target also normalize to skip (a nil target is meaningless for
// move-to/build/demolish — same discipline as RunEpisode).
func actionToGame(m ActionMsg) game.Action {
	if m.Cmd < 0 || m.Cmd >= game.ActionCount {
		return game.Action{Cmd: game.ActionSkip}
	}
	cmd := game.ActionType(m.Cmd)
	if cmd == game.ActionSkip {
		return game.Action{Cmd: game.ActionSkip}
	}
	if m.TargetX == nil || m.TargetY == nil {
		return game.Action{Cmd: game.ActionSkip}
	}
	return game.Action{
		Cmd:    cmd,
		Target: contract.Vec2{X: int32(*m.TargetX), Y: int32(*m.TargetY)},
	}
}

// parseControlMessage decodes one stdin/stdout line into a typed message.
// Only the trainer -> farm types are accepted (actions, freeze, unfreeze,
// shutdown); obs_batch_ready and episode_end are farm -> trainer messages and
// are protocol violations on the input path. Every rejection is a hard error.
func parseControlMessage(line []byte) (any, error) {
	var head struct {
		Type string `json:"type"`
	}
	if err := json.Unmarshal(line, &head); err != nil {
		return nil, fmt.Errorf("protocol: malformed JSON: %w", err)
	}
	switch head.Type {
	case MsgParams:
		return parseParamsMessage(line)
	case MsgActions:
		var raw struct {
			Type    string            `json:"type"`
			Actions []json.RawMessage `json:"actions"`
		}
		if err := json.Unmarshal(line, &raw); err != nil {
			return nil, fmt.Errorf("protocol: malformed actions: %w", err)
		}
		if raw.Type != MsgActions {
			return nil, fmt.Errorf("protocol: actions type mismatch (%q)", raw.Type)
		}
		if raw.Actions == nil {
			return nil, fmt.Errorf(`protocol: actions message missing required "actions" array`)
		}
		actions := make([]ActionMsg, 0, len(raw.Actions))
		for i, elem := range raw.Actions {
			a, err := parseAction(i, elem)
			if err != nil {
				return nil, err
			}
			actions = append(actions, a)
		}
		return Actions{Type: MsgActions, Actions: actions}, nil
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
