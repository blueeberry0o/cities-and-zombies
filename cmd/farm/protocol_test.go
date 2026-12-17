// protocol_test.go — Story 11 T5: control-plane message shapes, schema check.
package main

import (
	"encoding/json"
	"strings"
	"testing"

	"citiesandzombies/contract"
	"citiesandzombies/game"
)

func TestCheckSchemaVersionHappyPath(t *testing.T) {
	if err := checkSchemaVersion(); err != nil {
		t.Fatalf("checkSchemaVersion: %v, want nil (compiled with ObsSchemaVersion=1)", err)
	}
}

func TestActionToGameRoundTrip(t *testing.T) {
	// skip: cmd 0, nil target → skip
	if a := actionToGame(ActionMsg{Cmd: 0}); a.Cmd != game.ActionSkip {
		t.Fatalf("ActionSkip → cmd = %v, want ActionSkip", a.Cmd)
	}
	// move-to with a target
	mv := ActionMsg{Cmd: 1, Target: &CellTarget{X: 11, Y: 22}}
	a := actionToGame(mv)
	if a.Cmd != game.ActionMoveTo {
		t.Fatalf("cmd = %v, want ActionMoveTo", a.Cmd)
	}
	if a.Target.X != 11 || a.Target.Y != 22 {
		t.Fatalf("target = %+v, want {11 22}", a.Target)
	}
	if got := a.Commands(); len(got) != 1 || got[0].Type != contract.CmdMoveTo {
		t.Fatalf("commands = %+v, want one CmdMoveTo", got)
	}
	// non-skip with nil target → skip (safety fallback)
	if a := actionToGame(ActionMsg{Cmd: 2}); a.Cmd != game.ActionSkip {
		t.Fatalf("non-skip with nil target → cmd = %v, want ActionSkip", a.Cmd)
	}
	// out-of-range cmd → skip
	if a := actionToGame(ActionMsg{Cmd: 99}); a.Cmd != game.ActionSkip {
		t.Fatalf("cmd=99 → cmd = %v, want ActionSkip", a.Cmd)
	}
	if a := actionToGame(ActionMsg{Cmd: -1}); a.Cmd != game.ActionSkip {
		t.Fatalf("cmd=-1 → cmd = %v, want ActionSkip", a.Cmd)
	}
	// skip with a target: target ignored
	if a := actionToGame(ActionMsg{Cmd: 0, Target: &CellTarget{X: 1, Y: 2}}); a.Cmd != game.ActionSkip {
		t.Fatalf("skip with target → cmd = %v, want ActionSkip", a.Cmd)
	}
}

func TestParseControlMessage(t *testing.T) {
	cases := []struct {
		name string
		line string
		want any
	}{
		{"actions", `{"type":"actions","batch_seq":3,"actions":[{"cmd":1,"target":{"x":5,"y":6}},{"cmd":0,"target":null}]}`, nil},
		{"freeze", `{"type":"freeze"}`, FreezeMsg{}},
		{"unfreeze", `{"type":"unfreeze"}`, UnfreezeMsg{}},
		{"shutdown", `{"type":"shutdown","reason":"done"}`, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := parseControlMessage([]byte(c.line))
			if err != nil {
				t.Fatalf("parse: %v", err)
			}
			switch c.name {
			case "actions":
				m, ok := got.(Actions)
				if !ok {
					t.Fatalf("got type %T, want Actions", got)
				}
				if m.BatchSeq != 3 || len(m.Actions) != 2 {
					t.Fatalf("got %+v, want seq=3 actions=2", m)
				}
				if m.Actions[0].Target == nil || m.Actions[0].Target.X != 5 || m.Actions[0].Target.Y != 6 {
					t.Fatalf("actions[0].target = %+v, want {5 6}", m.Actions[0].Target)
				}
				if m.Actions[1].Target != nil {
					t.Fatalf("actions[1].target = %+v, want nil", m.Actions[1].Target)
				}
			case "freeze":
				m, ok := got.(FreezeMsg)
				if !ok || m.Type != MsgFreeze {
					t.Fatalf("got %+v, want FreezeMsg{type=freeze}", got)
				}
			case "unfreeze":
				m, ok := got.(UnfreezeMsg)
				if !ok || m.Type != MsgUnfreeze {
					t.Fatalf("got %+v, want UnfreezeMsg{type=unfreeze}", got)
				}
			case "shutdown":
				m, ok := got.(ShutdownMsg)
				if !ok || m.Reason != "done" {
					t.Fatalf("got %+v, want ShutdownMsg{reason=done}", got)
				}
			}
		})
	}
}

func TestParseControlMessageRejectsWrongDirection(t *testing.T) {
	for _, line := range []string{
		`{"type":"obs_batch_ready"}`,
		`{"type":"episode_end"}`,
		`{"type":"nonsense"}`,
		`this is not json`,
		`{}`,
	} {
		if _, err := parseControlMessage([]byte(line)); err == nil {
			t.Fatalf("line %q: want error, got nil", line)
		}
	}
}

func TestEncodeMessageNewlineSeparated(t *testing.T) {
	msg := ShutdownMsg{Type: MsgShutdown, Reason: "r"}
	b, err := encodeMessage(msg)
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	if !strings.HasSuffix(string(b), "\n") || strings.Count(string(b), "\n") != 1 {
		t.Fatalf("encoded %q: want exactly one trailing newline", string(b))
	}
	// And the JSON is decodable.
	var round ShutdownMsg
	if err := json.Unmarshal(b[:len(b)-1], &round); err != nil {
		t.Fatalf("round-trip: %v", err)
	}
	if round.Reason != "r" {
		t.Fatalf("reason = %q, want r", round.Reason)
	}
}

func TestObsBatchReadyShape(t *testing.T) {
	msg := ObsBatchReady{
		Type: MsgObsBatchReady, SchemaVersion: game.ObsSchemaVersion,
		EnvIDs:      []int{0, 1, 2},
		SlotIndices: []int{0, 1, 2},
	}
	b, _ := json.Marshal(msg)
	var back ObsBatchReady
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if back.SchemaVersion != 1 {
		t.Fatalf("schema_version = %d, want 1", back.SchemaVersion)
	}
	if len(back.EnvIDs) != 3 || back.EnvIDs[0] != 0 || back.EnvIDs[2] != 2 {
		t.Fatalf("env_ids = %+v", back.EnvIDs)
	}
	if len(back.SlotIndices) != 3 || back.SlotIndices[0] != 0 || back.SlotIndices[2] != 2 {
		t.Fatalf("slot_indices = %+v", back.SlotIndices)
	}
	// §3a: parallel lists — lengths must stay equal.
	if len(back.EnvIDs) != len(back.SlotIndices) {
		t.Fatalf("env_ids and slot_indices lengths differ: %d vs %d", len(back.EnvIDs), len(back.SlotIndices))
	}
	// The schema version is pinned to v1 on the wire.
	if strings.Contains(string(b), `"schema_version":11`) {
		t.Fatal("schema_version should be 1, not 11")
	}
	// The §3a wire shape is exactly {type, schema_version, env_ids, slot_indices}.
	if !strings.Contains(string(b), `"env_ids"`) || !strings.Contains(string(b), `"slot_indices"`) {
		t.Fatalf("missing required §3a keys: %s", string(b))
	}
}

func TestEpisodeEndShape(t *testing.T) {
	msg := EpisodeEnd{
		Type: MsgEpisodeEnd, SchemaVersion: game.ObsSchemaVersion,
		EnvID: 1, EpisodeSeq: 9, Seed: 42, Ticks: 1000, FinalScore: 123,
		Outcome: game.OutcomeHorizon, ParamsHash: "deadbeef", Digest: "0f0e0d",
	}
	b, _ := json.Marshal(msg)
	var back EpisodeEnd
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if back.FinalScore != 123 || back.Outcome != game.OutcomeHorizon || back.Digest != "0f0e0d" || back.EpisodeSeq != 9 {
		t.Fatalf("bad round-trip: %+v", back)
	}
	// §5: the wire key is final_score.
	if !strings.Contains(string(b), `"final_score":123`) {
		t.Fatalf("episode_end wire shape missing final_score: %s", string(b))
	}
}
