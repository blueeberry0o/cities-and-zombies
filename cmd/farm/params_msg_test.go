// params_msg_test.go — Story 11 T16: §3c curriculum params message.
//
// Covers the two halves of the §3c delivery mechanism:
//
//  1. strict parsing: malformed params lines (missing fields, wrong types,
//     out-of-range values) are hard errors — never silent, never a stall
//     (same discipline as the §3b actions parser);
//  2. episode-boundary semantics: a params message received mid-episode does
//     NOT apply until an episode boundary (the slot refill that replaces a
//     terminated episode); live episodes are never mutated mid-flight.
//
// The cross-language round-trip (Python encoder -> Go farm applies) lives in
// xlang_test.go (TestCrossLanguageParamsMessageApplied) against the real
// ml/protocol.py encoder.
package main

import (
	"path/filepath"
	"strings"
	"testing"

	"citiesandzombies/game"
)

// startFarmWithDiag is startFarm (farm_test.go) with the farm's diagnostic
// writer redirected to a buffer so tests can assert the old->new application
// log (§3c: the farm logs old->new to stderr on application).
func startFarmWithDiag(t *testing.T, cfg config, diag *syncBuffer) (*farm, *captureIO, *ring, chan struct{}) {
	t.Helper()
	r, err := openRing(filepath.Join(t.TempDir(), "ring.bin"), 2*cfg.batch)
	if err != nil {
		t.Fatalf("openRing: %v", err)
	}
	t.Cleanup(func() { r.close() })
	f := newFarm(cfg, r)
	f.diag = diag
	io := newCaptureIO()
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = f.run(io)
	}()
	return f, io, r, done
}

// countUnitChannel counts the player-unit footprint (plane channel 1, FROZEN
// schema v1 order) of one ring slot — the observable proof that a refilled
// episode's World actually carries the new num_units.
func countUnitChannel(t *testing.T, r *ring, slot int) int {
	t.Helper()
	planes, _, err := r.readSlot(slot)
	if err != nil {
		t.Fatalf("readSlot(%d): %v", slot, err)
	}
	base := game.ObsChannelUnit * game.Width * game.Height
	count := 0
	for _, v := range planes[base : base+game.Width*game.Height] {
		if v != 0 {
			count++
		}
	}
	return count
}

// TestParseParamsMessageStrict pins the §3c wire shape on the farm input
// path: valid lines parse to the exact values; every malformed shape is a
// hard error.
func TestParseParamsMessageStrict(t *testing.T) {
	valid := []struct {
		line         string
		wantGrowth   float64
		wantInterval int64
		wantUnits    int
	}{
		{`{"type":"params","wave_growth":2.0,"wave_interval":50,"num_units":0}`, 2.0, 50, 0},
		{`{"type":"params","wave_interval":50,"num_units":0,"wave_growth":1.1}`, 1.1, 50, 0},
		{`{"type":"params","wave_growth":2,"wave_interval":50,"num_units":8}`, 2.0, 50, 8},
		// Unknown fields are ignored (encoding/json discipline, same as §3b
		// batch_seq): the farm must not require or reject extras.
		{`{"type":"params","batch_seq":7,"wave_growth":2.0,"wave_interval":50,"num_units":8}`, 2.0, 50, 8},
	}
	for _, c := range valid {
		got, err := parseControlMessage([]byte(c.line))
		if err != nil {
			t.Fatalf("line %q: parse: %v", c.line, err)
		}
		m, ok := got.(ParamsMsg)
		if !ok {
			t.Fatalf("line %q: got type %T, want ParamsMsg", c.line, got)
		}
		if m.Type != MsgParams || m.WaveGrowth != c.wantGrowth ||
			m.WaveInterval != c.wantInterval || m.NumUnits != c.wantUnits {
			t.Fatalf("line %q: parsed %+v, want growth=%v interval=%d units=%d",
				c.line, m, c.wantGrowth, c.wantInterval, c.wantUnits)
		}
	}

	malformed := []string{
		`{"type":"params"}`, // every field missing
		`{"type":"params","wave_growth":2.0,"wave_interval":50}`,                  // num_units missing
		`{"type":"params","wave_interval":50,"num_units":0}`,                      // wave_growth missing
		`{"type":"params","wave_growth":2.0,"num_units":0}`,                       // wave_interval missing
		`{"type":"params","wave_growth":"2.0","wave_interval":50,"num_units":0}`,  // wrong type
		`{"type":"params","wave_growth":2.0,"wave_interval":"50","num_units":0}`,  // wrong type
		`{"type":"params","wave_growth":2.0,"wave_interval":50,"num_units":"0"}`,  // wrong type
		`{"type":"params","wave_growth":2.0,"wave_interval":50,"num_units":true}`, // wrong type
		`{"type":"params","wave_growth":true,"wave_interval":50,"num_units":0}`,   // wrong type
		`{"type":"params","wave_growth":2.0,"wave_interval":50.5,"num_units":0}`,  // float into int field
		`{"type":"params","wave_growth":2.0,"wave_interval":150,"num_units":1.5}`, // float into int field
		`{"type":"params","wave_growth":null,"wave_interval":50,"num_units":0}`,   // null == absent
		`{"type":"params","wave_growth":0,"wave_interval":50,"num_units":0}`,      // wave_growth <= 0
		`{"type":"params","wave_growth":-1,"wave_interval":50,"num_units":0}`,     // wave_growth <= 0
		`{"type":"params","wave_growth":2.0,"wave_interval":0,"num_units":0}`,     // wave_interval < 1
		`{"type":"params","wave_growth":2.0,"wave_interval":50,"num_units":-1}`,   // num_units < 0
	}
	for _, line := range malformed {
		if _, err := parseControlMessage([]byte(line)); err == nil {
			t.Fatalf("line %q: want hard error, got nil", line)
		}
	}
}

// TestParamsAppliedOnlyAtEpisodeBoundary is the §3c semantics test: a params
// message received mid-episode does not apply until an episode boundary; the
// refilled episodes carry the new knobs (observable in the farm config, the
// per-env params record, the stderr old->new log, and the actual unit count
// in the ring observations).
func TestParamsAppliedOnlyAtEpisodeBoundary(t *testing.T) {
	cfg := testConfig(4, 20) // batch 4, horizon 20, act interval 5, no episode cap
	diag := &syncBuffer{}
	f, io, ring, done := startFarmWithDiag(t, cfg, diag)
	defer func() {
		io.close()
		<-done
	}()

	// Startup state mirrors the config (shipped defaults).
	if f.cfg.waveGrowth != game.WaveGrowth || f.cfg.waveInt != game.WaveInterval || f.cfg.numUnits != game.InitialUnits {
		t.Fatalf("startup config = (%v, %d, %d), want shipped defaults", f.cfg.waveGrowth, f.cfg.waveInt, f.cfg.numUnits)
	}
	for i := range f.pool {
		e := f.pool[i]
		if e.params.WaveGrowth != game.WaveGrowth || e.params.WaveInterval != game.WaveInterval || e.params.NumUnits != game.InitialUnits {
			t.Fatalf("env %d startup params = %+v, want shipped defaults", e.id, e.params)
		}
	}

	// First batch: every env's unit footprint shows the starting army.
	b1 := waitBatch(t, io, 1)
	for _, slot := range b1.SlotIndices {
		if got := countUnitChannel(t, ring, slot); got != game.InitialUnits {
			t.Fatalf("batch 1 slot %d: unit count = %d, want %d", slot, got, game.InitialUnits)
		}
	}

	// Mid-episode §3c params message: queued, NOT applied while episodes live.
	io.push(ParamsMsg{Type: MsgParams, WaveGrowth: 2.0, WaveInterval: 50, NumUnits: 0})
	if f.cfg.numUnits != game.InitialUnits {
		t.Fatal("params applied with no episode boundary yet (must apply at boundaries only)")
	}

	// Drive the pool with all-skip actions until the params land at a
	// boundary: answer every emitted batch, then look for the boundary. All
	// four initial episodes share one horizon, so they terminate together and
	// the boundary refill replaces the whole pool in one epoch.
	applied := false
	var postBatch ObsBatchReady
	skipActions := func(b ObsBatchReady) {
		skips := make([]ActionMsg, 0, len(b.EnvIDs))
		for _, id := range b.EnvIDs {
			skips = append(skips, ActionMsg{EnvID: id, Cmd: int(game.ActionSkip)})
		}
		io.push(Actions{Type: MsgActions, Actions: skips})
	}
	skipActions(b1) // answer the startup batch; the loop answers every later one
	for n := 2; n <= 8; n++ {
		b := waitBatch(t, io, n)
		if f.cfg.numUnits == 0 {
			applied = true
			postBatch = b
			break
		}
		skipActions(b)
	}
	if !applied {
		t.Fatal("params never applied at an episode boundary")
	}

	// The applied values are exactly the message's.
	if f.cfg.waveGrowth != 2.0 || f.cfg.waveInt != 50 || f.cfg.numUnits != 0 {
		t.Fatalf("applied config = (%v, %d, %d), want (2, 50, 0)", f.cfg.waveGrowth, f.cfg.waveInt, f.cfg.numUnits)
	}
	// Old->new logged to stderr (§3c; diagnostics are stderr-only).
	log := string(diag.Bytes())
	for _, want := range []string{"wave_growth 1.2 -> 2", "wave_interval 100 -> 50", "num_units 4 -> 0"} {
		if !strings.Contains(log, want) {
			t.Fatalf("stderr log missing %q; got: %s", want, log)
		}
	}
	// The post-boundary batch's envs actually carry the new knobs: the unit
	// footprint of every refilled env is zero (num_units 0) — the per-World
	// SetNumUnits knob took effect, not just the farm-side record.
	if len(postBatch.EnvIDs) != cfg.batch {
		t.Fatalf("post-boundary batch env count = %d, want %d", len(postBatch.EnvIDs), cfg.batch)
	}
	for _, slot := range postBatch.SlotIndices {
		if got := countUnitChannel(t, ring, slot); got != 0 {
			t.Fatalf("post-boundary slot %d: unit count = %d, want 0", slot, got)
		}
	}
	// And the live in-flight episodes before the boundary were never mutated:
	// their params records still describe the startup config (the refilled
	// pool above is built from f.paramsFor, which now reads the new config).
	for i := range f.pool {
		e := f.pool[i]
		if e.params.WaveGrowth != 2.0 || e.params.WaveInterval != 50 || e.params.NumUnits != 0 {
			t.Fatalf("refilled env %d params = %+v, want the §3c message values", e.id, e.params)
		}
	}
}
