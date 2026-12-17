package game

// determinism_test.go — Story 9 determinism audit + guarantee tests.
//
// Two layers of evidence, mirroring the Story 9 acceptance criteria:
//
//  1. Audit (static + behavioral): the sim contains no map iteration, no
//     clock reads, no goroutines in the tick path (TestDeterminismSourceScan
//     is a mechanical grep of the non-test production files), and all entity
//     processing is index/sequence based (verified by code review; the
//     behavioral snapshot-identity tests below back the "no order drift"
//     half of the claim).
//  2. Guarantee: same seed + same commands = identical final state
//     (TestDeterminismAudit, TestCommandGenDeterminism), including across
//     interleaved runs to prove the per-World seeded rng shares no state
//     (TestPerWorldRNGIsolated), and different seeds produce different
//     trajectories (TestDifferentSeedsDiverge).
//
// These tests are the table-driven "audit result" the Story 9 brief asks
// for: a human reviewing the PR reads this file and sees exactly what was
// checked, not just that it was green.

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"citiesandzombies/contract"
)

// runWorldPair drives two independent worlds through the same tick sequence
// and returns each world's final StateHasher digest and final snapshot.
// useCommands switches between a nil command stream and a seeded CommandGen
// stream (same seed → same commands, the Story 9 "same commands" claim).
func runWorldPair(t *testing.T, seed int64, ticks int64, useCommands bool) (digestA, digestB string, snapA, snapB contract.WorldSnapshot) {
	t.Helper()
	run := func() (string, contract.WorldSnapshot) {
		w := NewGame(seed)
		sh := NewStateHasher(Width, Height)
		var gen *CommandGen
		if useCommands {
			gen = NewCommandGen(seed)
		}
		var snap contract.WorldSnapshot
		for tick := int64(1); tick <= ticks; tick++ {
			var cmds []contract.Command
			if gen != nil {
				cmds = gen.Commands(tick)
			}
			snap = w.Step(cmds)
			sh.Add(snap.Tick, snap)
		}
		return sh.Hex(), snap
	}
	a, sa := run()
	b, sb := run()
	return a, b, sa, sb
}

// assertHUDEqual compares the snapshot's HUD-level fields (everything the
// status line renders), so an identical-digest claim is never weakened to a
// hash-only claim.
func assertHUDEqual(t *testing.T, tick int64, a, b contract.WorldSnapshot) {
	t.Helper()
	if a.Tick != b.Tick || a.Tick != tick {
		t.Errorf("Tick mismatch: %d vs %d (want %d)", a.Tick, b.Tick, tick)
	}
	if a.Wave != b.Wave {
		t.Errorf("Wave mismatch: %d vs %d", a.Wave, b.Wave)
	}
	if a.AliveZombies != b.AliveZombies {
		t.Errorf("AliveZombies mismatch: %d vs %d", a.AliveZombies, b.AliveZombies)
	}
	if a.CityHP != b.CityHP || a.CityMaxHP != b.CityMaxHP {
		t.Errorf("CityHP mismatch: (%d/%d) vs (%d/%d)", a.CityHP, a.CityMaxHP, b.CityHP, b.CityMaxHP)
	}
	if a.Kills != b.Kills {
		t.Errorf("Kills mismatch: %d vs %d", a.Kills, b.Kills)
	}
	if a.Resources != b.Resources {
		t.Errorf("Resources mismatch: %d vs %d", a.Resources, b.Resources)
	}
	if a.Score != b.Score {
		t.Errorf("Score mismatch: %d vs %d", a.Score, b.Score)
	}
	if a.GameOver != b.GameOver {
		t.Errorf("GameOver mismatch: %v vs %v", a.GameOver, b.GameOver)
	}
}

// TestDeterminismAudit is the table-driven proof of the Story 9 guarantee:
// identical seeds produce identical final StateHasher digests over many
// ticks — with no commands and with a seeded command stream — and the final
// snapshots match field-by-field.
func TestDeterminismAudit(t *testing.T) {
	tests := []struct {
		name        string
		seed        int64
		ticks       int64
		useCommands bool
	}{
		{"150 ticks, no commands", 42, 150, false},
		{"400 ticks, seeded command stream", 42, 400, true},
		{"300 ticks, seeded command stream", 7, 300, true},
		{"1000 ticks, seeded command stream", 99, 1000, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			digestA, digestB, snapA, snapB := runWorldPair(t, tc.seed, tc.ticks, tc.useCommands)
			if len(digestA) != 64 || len(digestB) != 64 {
				t.Fatalf("sha256 hex length = %d/%d, want 64", len(digestA), len(digestB))
			}
			if digestA != digestB {
				t.Fatalf("same seed diverged: digestA=%s digestB=%s", digestA, digestB)
			}
			assertHUDEqual(t, tc.ticks, snapA, snapB)
		})
	}
}

// TestSnapshotIdentityEveryTick compares full snapshots — every cell, every
// entity, every HUD field, per tick — so any order drift anywhere in the
// tick path is caught, not just one final hash.
func TestSnapshotIdentityEveryTick(t *testing.T) {
	const seed int64 = 1234
	const ticks = 200
	a := NewGame(seed)
	b := NewGame(seed)
	gen := NewCommandGen(seed)
	for tick := 1; tick <= ticks; tick++ {
		cmds := gen.Commands(int64(tick))
		sa := a.Step(cmds)
		sb := b.Step(cmds)
		assertHUDEqual(t, int64(tick), sa, sb)
		if len(sa.Cells) != len(sb.Cells) {
			t.Fatalf("tick %d: Cells length mismatch: %d vs %d", tick, len(sa.Cells), len(sb.Cells))
		}
		for i := range sa.Cells {
			if sa.Cells[i] != sb.Cells[i] {
				t.Fatalf("tick %d: Cell[%d] mismatch: %+v vs %+v", tick, i, sa.Cells[i], sb.Cells[i])
			}
		}
		if len(sa.Entities) != len(sb.Entities) {
			t.Fatalf("tick %d: Entities length mismatch: %d vs %d", tick, len(sa.Entities), len(sb.Entities))
		}
		for i := range sa.Entities {
			if sa.Entities[i] != sb.Entities[i] {
				t.Fatalf("tick %d: Entities[%d] mismatch: %+v vs %+v", tick, i, sa.Entities[i], sb.Entities[i])
			}
		}
	}
}

// TestPerWorldRNGIsolated proves the seeded RNG is per-World: world A,
// run alone to completion, must produce the identical final snapshot and
// digest as world A interleaved with an independent world B. A global or
// shared rng stream would leak B's consumption into A.
func TestPerWorldRNGIsolated(t *testing.T) {
	const ticks = 300
	// Sequential baseline (A alone).
	baseline := NewGame(11)
	baselineGen := NewCommandGen(11)
	baselineSnap := contract.WorldSnapshot{}
	baselineHasher := NewStateHasher(Width, Height)
	for tick := int64(1); tick <= ticks; tick++ {
		baselineSnap = baseline.Step(baselineGen.Commands(tick))
		baselineHasher.Add(baselineSnap.Tick, baselineSnap)
	}
	// Interleaved: A tick-1, B tick-1, A tick-2, B tick-2, ...
	a := NewGame(11)
	b := NewGame(22)
	aGen := NewCommandGen(11)
	bGen := NewCommandGen(22)
	aHasher := NewStateHasher(Width, Height)
	var aSnap contract.WorldSnapshot
	for tick := int64(1); tick <= ticks; tick++ {
		bSnap := b.Step(bGen.Commands(tick))
		aSnap = a.Step(aGen.Commands(tick))
		aHasher.Add(aSnap.Tick, aSnap)
		_ = bSnap // B is consumed only to prove A is unaffected by its presence.
	}
	if aHasher.Hex() != baselineHasher.Hex() {
		t.Fatalf("interleaved A digest %s != sequential baseline %s", aHasher.Hex(), baselineHasher.Hex())
	}
	assertHUDEqual(t, ticks, aSnap, baselineSnap)
}

// TestDifferentSeedsDiverge is the sanity check: different seeds produce
// different trajectories. The hash covers the full snapshot (cells,
// entities, HUD), so any divergent spawn placement or movement would break
// equality.
func TestDifferentSeedsDiverge(t *testing.T) {
	pairs := []struct {
		a, b int64
	}{{1, 2}, {42, 43}, {7, 8}, {100, 101}}
	for _, p := range pairs {
		t.Run(fmt.Sprintf("seed %d vs seed %d", p.a, p.b), func(t *testing.T) {
			da := runDigest(t, p.a, 300, true)
			db := runDigest(t, p.b, 300, true)
			if da == db {
				t.Fatalf("seeds %d and %d produced identical digests (%s)", p.a, p.b, da)
			}
		})
	}
}

func runDigest(t *testing.T, seed int64, ticks int64, useCommands bool) string {
	t.Helper()
	w := NewGame(seed)
	sh := NewStateHasher(Width, Height)
	var gen *CommandGen
	if useCommands {
		gen = NewCommandGen(seed)
	}
	for tick := int64(1); tick <= ticks; tick++ {
		var cmds []contract.Command
		if gen != nil {
			cmds = gen.Commands(tick)
		}
		snap := w.Step(cmds)
		sh.Add(snap.Tick, snap)
	}
	return sh.Hex()
}

// TestCommandGenDeterminism pins the generator's purity claims:
// (a) identical (seed, tick) -> identical commands across calls, and
// (b) different seeds -> different streams (same ticks).
func TestCommandGenDeterminism(t *testing.T) {
	gen := NewCommandGen(42)
	for tick := 1; tick <= 100; tick++ {
		a := gen.Commands(int64(tick))
		b := gen.Commands(int64(tick))
		if len(a) != len(b) {
			t.Fatalf("tick %d: CommandGen returned %d commands, want %d", tick, len(a), len(b))
		}
		for j := range a {
			if a[j] != b[j] {
				t.Fatalf("tick %d: command %d differs between identical calls: %+v vs %+v", tick, j, a[j], b[j])
			}
		}
	}
	// Different seeds must produce different streams over the same ticks.
	g1 := NewCommandGen(1)
	g2 := NewCommandGen(2)
	differ := false
	for tick := 1; tick <= 200; tick++ {
		c1, c2 := g1.Commands(int64(tick)), g2.Commands(int64(tick))
		if len(c1) != len(c2) {
			differ = true
			break
		}
		for j := range c1 {
			if c1[j] != c2[j] {
				differ = true
				break
			}
		}
		if differ {
			break
		}
	}
	if !differ {
		t.Fatal("seeds 1 and 2 produced identical command streams over 200 ticks")
	}
	// The stream is sparse-but-nonempty: some tick carries a command.
	someCommands := false
	for tick := 1; tick <= 100; tick++ {
		if len(gen.Commands(int64(tick))) > 0 {
			someCommands = true
			break
		}
	}
	if !someCommands {
		t.Fatal("CommandGen produced zero commands over 100 ticks (stream is too sparse to exercise the sim)")
	}
}

// forbiddenDeterminismPatterns are static markers that would break the
// Story 9 determinism guarantee if they appeared in production game code.
// The audit is intentionally a mechanical grep: a future change that
// sneaks one in fails CI long before it ships, and the table makes the
// claim reviewable. Keep the list conservative — only patterns that would
// be a genuine determinism bug, not merely style.
var forbiddenDeterminismPatterns = []string{
	`"time"`, // import of the wall-clock package (no clock reads, full stop)
	"time.Now", "time.Since", "time.Until", "time.After", "time.Parse", "time.Unix",
	"make(map", "map[", // no maps anywhere in the tick path
	"sort.", "sync.", // no ordering helpers or primitives in the tick path
	"go func", "chan ", // no goroutine scheduling order
	"fmt.", // no printing/IO in the sim package
}

// TestDeterminismSourceScan is the static half of the Story 9 audit: it
// greps every non-test production file of package game for markers that
// would break determinism. Test files are skipped (they may use maps for
// assertions); the tick path must stay pure.
func TestDeterminismSourceScan(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatalf("glob: %v", err)
	}
	if len(files) == 0 {
		t.Fatal("no .go files found — test must run from the game package directory")
	}
	scanned := 0
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue // test helpers are not the tick path
		}
		scanned++
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatalf("read %s: %v", f, err)
		}
		content := string(src)
		for _, pattern := range forbiddenDeterminismPatterns {
			if strings.Contains(content, pattern) {
				t.Errorf("%s: forbidden pattern %q found — keep the sim deterministic", f, pattern)
			}
		}
		// The only randomness source allowed is the per-World seeded
		// rng: every `rand.New` must pair with `rand.NewSource(`.
		for _, line := range strings.Split(content, "\n") {
			if strings.Contains(line, "rand.New") && !strings.Contains(line, "rand.New(rand.NewSource(") {
				t.Errorf("%s: unseeded or non-standard rand source on line %q", f, strings.TrimSpace(line))
			}
		}
	}
	if scanned == 0 {
		t.Fatal("no non-test files were scanned")
	}
}
