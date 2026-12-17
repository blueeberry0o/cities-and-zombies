package client

import (
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"citiesandzombies/contract"
)

// TestTxLoggerMinimalFile: the minimal log holds the one-time reproducibility
// header and one input-trace line per input event (user request 2026-12-16:
// "minimal: seed + input trace only"). Per-tick diffs are gone: the sim is
// deterministic given (seed, input), so moves/spawns/deaths stay out of the
// file and are reproducible by re-running.
func TestTxLoggerMinimalFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cnz-tx.log")
	tl, err := NewTxLogger(path)
	if err != nil {
		t.Fatalf("NewTxLogger: %v", err)
	}
	snap := contract.WorldSnapshot{
		Width:  10,
		Height: 5,
		Tick:   1,
		Cells: []contract.CellState{
			{Kind: contract.KindCity, IsCity: true},
		},
	}
	tl.Header(42, 2.0, snap)
	tl.Header(42, 2.0, snap) // idempotent: a second call writes nothing
	tl.Input(1, []contract.Command{{Type: contract.CmdMoveTo, Target: contract.Vec2{X: 1, Y: 0}}}, false, snap)
	tl.Input(2, nil, true, snap)
	if err := tl.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read log: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	if len(lines) != 3 {
		t.Fatalf("log lines = %d, want 3 (header + two input events): %q", len(lines), lines)
	}
	if lines[0] != "# start seed=42 growth=2 grid=10x5 city=0,0,1,1" {
		t.Errorf("header line = %q, want the seed/grid/city header", lines[0])
	}
	if lines[1] != "input tick=1 cmd=move source=(-1,-1) target=(1,0)" {
		t.Errorf("input line 1 = %q", lines[1])
	}
	if lines[2] != "input tick=2 restart=true" {
		t.Errorf("input line 2 = %q", lines[2])
	}
	// Disabled logger is a safe no-op.
	off, err := NewTxLogger("off")
	if err != nil {
		t.Fatalf("NewTxLogger(off): %v", err)
	}
	off.Header(42, 2.0, snap)
	off.Input(1, nil, false, contract.WorldSnapshot{})
	if err := off.Close(); err != nil {
		t.Fatalf("off Close: %v", err)
	}
}

// TestTxLoggerNoCityHeader: the header renders "-" for the city rect when
// the snapshot has no city cell, so the header never lies about the world.
func TestTxLoggerNoCityHeader(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cnz-tx.log")
	tl, err := NewTxLogger(path)
	if err != nil {
		t.Fatalf("NewTxLogger: %v", err)
	}
	tl.Header(7, 2.0, contract.WorldSnapshot{Width: 4, Height: 4, Tick: 0})
	if err := tl.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read log: %v", err)
	}
	if got := strings.TrimSpace(string(data)); got != "# start seed=7 growth=2 grid=4x4 city=-" {
		t.Errorf("header = %q, want city rect '-'", got)
	}
}

// TestTxLoggerEndLine: the terminal "# end" line is written exactly once,
// carries the run's final stats + state-hash chain, and is idempotent.
func TestTxLoggerEndLine(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cnz-tx.log")
	tl, err := NewTxLogger(path)
	if err != nil {
		t.Fatalf("NewTxLogger: %v", err)
	}
	snap := contract.WorldSnapshot{
		Width: 10, Height: 5, Tick: 7,
		CityHP: 400, CityMaxHP: 500, AliveZombies: 3,
		Kills: 1, Score: 2, Wave: 1,
		Entities: []contract.EntityView{
			{ID: 1, Kind: contract.KindUnit, Pos: contract.Vec2{X: 0, Y: 0}},
			{ID: 2, Kind: contract.KindUnit, Pos: contract.Vec2{X: 1, Y: 0}},
		},
	}
	tl.Header(42, 2.0, snap)
	tl.AddState(7, snap)
	tl.End("ctrl-c", snap)
	tl.End("ctrl-c", snap) // idempotent: second call writes nothing
	if err := tl.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	if len(lines) != 2 {
		t.Fatalf("lines = %d, want 2 (header + one end line): %q", len(lines), lines)
	}
	if !strings.HasPrefix(lines[1], "# end seed=42 growth=2 tick=7 ") {
		t.Errorf("end line prefix wrong: %q", lines[1])
	}
	for _, want := range []string{"cityHP=400", "cityMaxHP=500", "alive=3", "kills=1", "score=2", "wave=1", "units=2", "reason=ctrl-c"} {
		if !strings.Contains(lines[1], want) {
			t.Errorf("end line missing %q: %q", want, lines[1])
		}
	}
	// hash= is a 64-hex sha256 digest.
	fields := strings.Fields(lines[1])
	var hashField string
	for _, f := range fields {
		if strings.HasPrefix(f, "hash=") {
			hashField = strings.TrimPrefix(f, "hash=")
		}
	}
	if len(hashField) != 64 {
		t.Errorf("hash field length = %d, want 64: %q", len(hashField), hashField)
	}
}

// TestTxLoggerInflationGuard: SetMaxBytes caps growth: once the cap is hit,
// further input lines are dropped and the end marker records reason=size.
func TestTxLoggerInflationGuard(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cnz-tx.log")
	tl, err := NewTxLogger(path)
	if err != nil {
		t.Fatalf("NewTxLogger: %v", err)
	}
	tl.Header(42, 2.0, contract.WorldSnapshot{Width: 10, Height: 5})
	tl.SetMaxBytes(40)
	for i := int64(1); i <= 10; i++ {
		tl.Input(i, []contract.Command{{Type: contract.CmdMoveTo, Target: contract.Vec2{X: int32(i), Y: 0}}}, false, contract.WorldSnapshot{Width: 10, Height: 5})
	}
	if err := tl.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if !strings.Contains(string(data), "reason=size") {
		t.Errorf("end marker with reason=size missing: %q", data)
	}
}

// TestTxLoggerDemolishCommand: the demolish mode's command renders as a
// structured input line (cmd=demolish target=(x,y)); no source/entity
// (removal carries neither), so the line is stable and replayable.
func TestTxLoggerDemolishCommand(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cnz-tx.log")
	tl, err := NewTxLogger(path)
	if err != nil {
		t.Fatalf("NewTxLogger: %v", err)
	}
	snap := contract.WorldSnapshot{Width: 10, Height: 5, Tick: 3}
	tl.Header(42, 2.0, snap)
	tl.Input(3, []contract.Command{{Type: contract.CmdDemolish, Target: contract.Vec2{X: 4, Y: 2}}}, false, snap)
	if err := tl.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read log: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	if len(lines) != 2 {
		t.Fatalf("log lines = %d, want 2 (header + one input event): %q", len(lines), lines)
	}
	if lines[1] != "input tick=3 cmd=demolish target=(4,2)" {
		t.Errorf("demolish input line = %q", lines[1])
	}
}

// TestTxLoggerInputNoCursorLines: cursor movement produces no input line —
// only play-affecting events are logged (user request 2026-12-16).
func TestTxLoggerInputNoCursorLines(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cnz-tx.log")
	tl, err := NewTxLogger(path)
	if err != nil {
		t.Fatalf("NewTxLogger: %v", err)
	}
	tl.Header(42, 2.0, contract.WorldSnapshot{Width: 10, Height: 5})
	tl.Input(1, nil, false, contract.WorldSnapshot{Width: 10, Height: 5}) // cursor move: nothing
	if err := tl.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if lines := strings.Split(strings.TrimSpace(string(data)), "\n"); len(lines) != 1 {
		t.Fatalf("lines = %d, want 1 (header only): %q", len(lines), lines)
	}
}

// --- Story 10 hardening: txlog invariants ---

// TestTxLoggerOffEmptyPath: the "" and "off" paths disable logging — every
// method is a no-op, Close is safe, and no file is created.
func TestTxLoggerOffEmptyPath(t *testing.T) {
	for _, path := range []string{"", "off"} {
		t.Run("path="+path, func(t *testing.T) {
			tl, err := NewTxLogger(path)
			if err != nil {
				t.Fatalf("NewTxLogger(%q): %v", path, err)
			}
			snap := contract.WorldSnapshot{Width: 4, Height: 4, Tick: 1}
			tl.Header(42, 2.0, snap)
			tl.Input(1, []contract.Command{{Type: contract.CmdBuild, Target: contract.Vec2{X: 1, Y: 1}}}, true, snap)
			tl.AddState(1, snap)
			tl.End("ctrl-c", snap)
			if err := tl.Close(); err != nil {
				t.Errorf("Close(%q): %v", path, err)
			}
		})
	}
}

// TestTxLoggerOpenFailure: a path in a nonexistent directory fails loudly —
// error returned, no partial logger.
func TestTxLoggerOpenFailure(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "does-not-exist")
	logger, err := NewTxLogger(filepath.Join(dir, "cnz-tx.log"))
	if err == nil {
		t.Fatal("NewTxLogger must fail on a missing directory")
	}
	if logger != nil {
		t.Errorf("NewTxLogger must return nil on failure, got %+v", logger)
	}
}

// TestTxLoggerOffAddStateNoOp: a disabled logger's AddState is a safe no-op
// (the hash chain stays empty; no panic, no file).
func TestTxLoggerOffAddStateNoOp(t *testing.T) {
	tl, err := NewTxLogger("off")
	if err != nil {
		t.Fatalf("NewTxLogger: %v", err)
	}
	tl.AddState(1, contract.WorldSnapshot{Tick: 1}) // must not panic
	if err := tl.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
}

// TestTxLoggerCmdNameVocabulary: every command type maps to its log
// vocabulary, and an out-of-vocabulary type falls back to "cmd<N>".
func TestTxLoggerCmdNameVocabulary(t *testing.T) {
	cases := []struct {
		ct   contract.CommandType
		want string
	}{
		{contract.CmdMoveTo, "move"},
		{contract.CmdAttackMove, "attack-move"},
		{contract.CmdAttack, "attack"},
		{contract.CmdBuild, "build"},
		{contract.CmdSelect, "select"},
		{contract.CmdBuildTower, "tower"},
		{contract.CmdDemolish, "demolish"},
		{contract.CommandType(77), "cmd77"},
	}
	for _, tc := range cases {
		if got := cmdName(tc.ct); got != tc.want {
			t.Errorf("cmdName(%d) = %q, want %q", tc.ct, got, tc.want)
		}
	}
}

// TestTxLoggerBuildCommandLine: a build event renders cmd=build with the
// target cell and no source/entity (a wall is not bound to a unit).
func TestTxLoggerBuildCommandLine(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cnz-tx.log")
	tl, err := NewTxLogger(path)
	if err != nil {
		t.Fatalf("NewTxLogger: %v", err)
	}
	snap := contract.WorldSnapshot{Width: 10, Height: 5, Tick: 4}
	tl.Header(42, 2.0, snap)
	tl.Input(4, []contract.Command{{Type: contract.CmdBuild, Target: contract.Vec2{X: 4, Y: 2}}}, false, snap)
	if err := tl.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read log: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	if len(lines) != 2 {
		t.Fatalf("lines = %d, want 2 (header + one input line): %q", len(lines), lines)
	}
	if lines[1] != "input tick=4 cmd=build target=(4,2)" {
		t.Errorf("build input line = %q", lines[1])
	}
}

// TestTxLoggerTowerCommandLine: a tower-placement event renders cmd=tower.
func TestTxLoggerTowerCommandLine(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cnz-tx.log")
	tl, err := NewTxLogger(path)
	if err != nil {
		t.Fatalf("NewTxLogger: %v", err)
	}
	snap := contract.WorldSnapshot{Width: 10, Height: 5, Tick: 4}
	tl.Header(42, 2.0, snap)
	tl.Input(4, []contract.Command{{Type: contract.CmdBuildTower, Target: contract.Vec2{X: 6, Y: 3}}}, false, snap)
	if err := tl.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read log: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	if len(lines) != 2 {
		t.Fatalf("lines = %d, want 2: %q", len(lines), lines)
	}
	if lines[1] != "input tick=4 cmd=tower target=(6,3)" {
		t.Errorf("tower input line = %q", lines[1])
	}
}

// TestTxLoggerUnknownCommandTypeRendersCmdN: an out-of-vocabulary command
// type renders with the "cmd<N>" fallback label (parseable, no crash).
func TestTxLoggerUnknownCommandTypeRendersCmdN(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cnz-tx.log")
	tl, err := NewTxLogger(path)
	if err != nil {
		t.Fatalf("NewTxLogger: %v", err)
	}
	snap := contract.WorldSnapshot{Width: 10, Height: 5, Tick: 4}
	tl.Header(42, 2.0, snap)
	tl.Input(4, []contract.Command{{Type: contract.CommandType(77), Target: contract.Vec2{X: 2, Y: 2}}}, false, snap)
	if err := tl.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read log: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	if len(lines) != 2 {
		t.Fatalf("lines = %d, want 2: %q", len(lines), lines)
	}
	if lines[1] != "input tick=4 cmd=cmd77 target=(2,2)" {
		t.Errorf("unknown-type input line = %q", lines[1])
	}
}

// TestTxLoggerInputCommandsAndRestartInOneCall: one Input call carrying
// commands AND a restart marker writes one line per command, then the
// restart marker last (in that order).
func TestTxLoggerInputCommandsAndRestartInOneCall(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cnz-tx.log")
	tl, err := NewTxLogger(path)
	if err != nil {
		t.Fatalf("NewTxLogger: %v", err)
	}
	snap := contract.WorldSnapshot{Width: 10, Height: 5, Tick: 1}
	tl.Header(42, 2.0, snap)
	tl.Input(1, []contract.Command{
		{Type: contract.CmdMoveTo, Target: contract.Vec2{X: 4, Y: 2}},
		{Type: contract.CmdBuild, Target: contract.Vec2{X: 5, Y: 3}},
	}, true, snap)
	if err := tl.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read log: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	if len(lines) != 4 {
		t.Fatalf("lines = %d, want 4 (header + 2 commands + restart): %q", len(lines), lines)
	}
	if lines[1] != "input tick=1 cmd=move source=(-1,-1) target=(4,2)" {
		t.Errorf("line 1 = %q", lines[1])
	}
	if lines[2] != "input tick=1 cmd=build target=(5,3)" {
		t.Errorf("line 2 = %q", lines[2])
	}
	if lines[3] != "input tick=1 restart=true" {
		t.Errorf("line 3 = %q, want the restart marker last", lines[3])
	}
}

// TestTxLoggerPerUnitMoveEntityField: a per-unit move logs the commanded
// unit's cell as source and carries entity=<id>.
func TestTxLoggerPerUnitMoveEntityField(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cnz-tx.log")
	tl, err := NewTxLogger(path)
	if err != nil {
		t.Fatalf("NewTxLogger: %v", err)
	}
	snap := contract.WorldSnapshot{
		Width: 10, Height: 5, Tick: 3,
		Entities: []contract.EntityView{
			{ID: 42, Kind: contract.KindUnit, Pos: contract.Vec2{X: 3, Y: 1}},
		},
	}
	tl.Header(42, 2.0, snap)
	tl.Input(3, []contract.Command{{Type: contract.CmdMoveTo, Entity: 42, Target: contract.Vec2{X: 5, Y: 2}}}, false, snap)
	if err := tl.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read log: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	if len(lines) != 2 {
		t.Fatalf("lines = %d, want 2: %q", len(lines), lines)
	}
	if lines[1] != "input tick=3 cmd=move source=(3,1) target=(5,2) entity=42" {
		t.Errorf("per-unit move line = %q", lines[1])
	}
}

// TestTxLoggerGroupMoveCentroidSource: a group move logs the floored centroid
// of the live units as source.
func TestTxLoggerGroupMoveCentroidSource(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cnz-tx.log")
	tl, err := NewTxLogger(path)
	if err != nil {
		t.Fatalf("NewTxLogger: %v", err)
	}
	snap := contract.WorldSnapshot{
		Width: 10, Height: 5, Tick: 1,
		Entities: []contract.EntityView{
			{ID: 1, Kind: contract.KindUnit, Pos: contract.Vec2{X: 1, Y: 1}},
			{ID: 2, Kind: contract.KindUnit, Pos: contract.Vec2{X: 3, Y: 3}},
		},
	}
	tl.Header(42, 2.0, snap)
	tl.Input(1, []contract.Command{{Type: contract.CmdMoveTo, Target: contract.Vec2{X: 9, Y: 9}}}, false, snap)
	if err := tl.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read log: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	if len(lines) != 2 {
		t.Fatalf("lines = %d, want 2: %q", len(lines), lines)
	}
	if lines[1] != "input tick=1 cmd=move source=(2,2) target=(9,9)" {
		t.Errorf("group move line = %q", lines[1])
	}
}

// TestTxLoggerPerUnitMoveUnknownUnitSource: a per-unit move for a unit that
// is not in the snapshot logs source=(-1,-1) — never panics, never lies.
func TestTxLoggerPerUnitMoveUnknownUnitSource(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cnz-tx.log")
	tl, err := NewTxLogger(path)
	if err != nil {
		t.Fatalf("NewTxLogger: %v", err)
	}
	snap := contract.WorldSnapshot{Width: 10, Height: 5, Tick: 3} // no units
	tl.Header(42, 2.0, snap)
	tl.Input(3, []contract.Command{{Type: contract.CmdMoveTo, Entity: 42, Target: contract.Vec2{X: 5, Y: 2}}}, false, snap)
	if err := tl.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read log: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	if len(lines) != 2 {
		t.Fatalf("lines = %d, want 2: %q", len(lines), lines)
	}
	if lines[1] != "input tick=3 cmd=move source=(-1,-1) target=(5,2) entity=42" {
		t.Errorf("unknown-unit move line = %q", lines[1])
	}
}

// TestTxLoggerEndLineHashIsLastField: the validation digest closes the end
// line — hash= is the final field, and it is a 64-char hex sha256.
func TestTxLoggerEndLineHashIsLastField(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cnz-tx.log")
	tl, err := NewTxLogger(path)
	if err != nil {
		t.Fatalf("NewTxLogger: %v", err)
	}
	snap := contract.WorldSnapshot{
		Width: 10, Height: 5, Tick: 7,
		CityHP: 400, CityMaxHP: 500, AliveZombies: 3,
		Kills: 1, Score: 2, Wave: 1,
		Entities: []contract.EntityView{
			{ID: 1, Kind: contract.KindUnit, Pos: contract.Vec2{X: 0, Y: 0}},
		},
	}
	tl.Header(42, 2.0, snap)
	tl.AddState(7, snap)
	tl.End("ctrl-c", snap)
	if err := tl.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	if len(lines) != 2 {
		t.Fatalf("lines = %d, want 2: %q", len(lines), lines)
	}
	fields := strings.Fields(lines[1])
	last := fields[len(fields)-1]
	if !strings.HasPrefix(last, "hash=") {
		t.Fatalf("last field = %q, want hash=...", last)
	}
	hash := strings.TrimPrefix(last, "hash=")
	if len(hash) != 64 {
		t.Fatalf("hash length = %d, want 64", len(hash))
	}
	if _, err := hex.DecodeString(hash); err != nil {
		t.Errorf("hash is not hex: %v", err)
	}
}

// TestTxLoggerEndMarkerOnlyWrittenAtCap: once the size cap is hit, the
// logger drops further input lines, writes the end marker exactly once
// (reason=size) and disables itself — the log can never inflate past the
// cap.
func TestTxLoggerEndMarkerOnlyWrittenAtCap(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cnz-tx.log")
	tl, err := NewTxLogger(path)
	if err != nil {
		t.Fatalf("NewTxLogger: %v", err)
	}
	tl.Header(42, 2.0, contract.WorldSnapshot{Width: 10, Height: 5})
	tl.SetMaxBytes(40) // one input line (~50 bytes) is allowed; the rest is refused
	for i := int64(1); i <= 10; i++ {
		tl.Input(i, []contract.Command{{Type: contract.CmdMoveTo, Target: contract.Vec2{X: int32(i), Y: 0}}}, false, contract.WorldSnapshot{Width: 10, Height: 5})
	}
	if err := tl.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	inputLines := 0
	endLines := 0
	for _, line := range lines {
		if strings.HasPrefix(line, "input ") {
			inputLines++
		}
		if strings.HasPrefix(line, "# end") {
			endLines++
			if !strings.Contains(line, "reason=size") {
				t.Errorf("end marker missing reason=size: %q", line)
			}
		}
	}
	if inputLines != 1 {
		t.Errorf("input lines written = %d, want exactly 1 (cap 40)", inputLines)
	}
	if endLines != 1 {
		t.Errorf("end marker lines = %d, want exactly 1", endLines)
	}
	if lines[0] != "# start seed=42 growth=2 grid=10x5 city=-" {
		t.Errorf("header line = %q", lines[0])
	}
}

// TestTxLoggerSetMaxBytesZeroUnlimited: SetMaxBytes(0) disables the cap —
// every input line lands and the logger writes no end marker of its own.
func TestTxLoggerSetMaxBytesZeroUnlimited(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cnz-tx.log")
	tl, err := NewTxLogger(path)
	if err != nil {
		t.Fatalf("NewTxLogger: %v", err)
	}
	tl.Header(42, 2.0, contract.WorldSnapshot{Width: 10, Height: 5})
	tl.SetMaxBytes(0)
	for i := int64(1); i <= 5; i++ {
		tl.Input(i, []contract.Command{{Type: contract.CmdBuild, Target: contract.Vec2{X: int32(i), Y: 0}}}, false, contract.WorldSnapshot{Width: 10, Height: 5})
	}
	if err := tl.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	if len(lines) != 6 {
		t.Fatalf("lines = %d, want 6 (header + 5 inputs): %q", len(lines), lines)
	}
	for _, line := range lines {
		if strings.Contains(line, "# end") || strings.Contains(line, "reason=size") {
			t.Errorf("uncapped logger must not write an end marker: %q", line)
		}
	}
}
