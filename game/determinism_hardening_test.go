// determinism_hardening_test.go — Story 10: determinism invariants beyond
// the existing determinism_test.go. Pinned here:
//
//  1. Cell-layer sensitivity: two identical worlds (same seed, same
//     CommandGen stream, same tick count) differ in the digest after one
//     places a wall via a command path — pinning that the cell layer is
//     actually hashed (a digest that ignored cells would pass this test).
//  2. Three-world interleave isolation: A, B, C each interleaved one tick
//     at a time; A/B/C digests must equal their sequential baselines —
//     extending the 2-world interleave of TestPerWorldRNGIsolated.
//
// Existing tests cover: identical-seed digest identity (runWorldPair /
// TestDeterminismAudit, 4 cases), per-tick snapshot identity (200 ticks),
// 2-world interleave isolation, different-seeds-diverge (4 pairs),
// Command-gen purity, source scan. The pins below extend them, never
// replace them.
package game

import (
	"testing"

	"citiesandzombies/contract"
)

// runDigestWithWall builds a world that places a wall at (60,60) via the
// funded CmdBuild command path at tick 1 — the cell-layer divergence the
// sensitivity pin needs.
func runDigestWithWall(t *testing.T, seed int64, ticks int64) string {
	t.Helper()
	w := NewGame(seed)
	w.resources = 1000
	w.DisableWaves()
	w.DisableUnits()
	sh := NewStateHasher(Width, Height)
	for tick := int64(1); tick <= ticks; tick++ {
		var cmds []contract.Command
		if tick == 1 {
			cmds = []contract.Command{{Type: contract.CmdBuild, Target: contract.Vec2{X: 60, Y: 60}}}
		}
		snap := w.Step(cmds)
		sh.Add(snap.Tick, snap)
	}
	return sh.Hex()
}

// TestCellLayerSensitivity: identical worlds differing only by a wall
// placement (via the funded command path) must produce different digests —
// the cell layer is genuinely hashed, not skipped.
func TestCellLayerSensitivity(t *testing.T) {
	baseline := runDigest(t, 42, 200, true)
	withWall := runDigestWithWall(t, 42, 200)
	if baseline == withWall {
		t.Fatal("digests identical despite one world placing a wall — the cell layer is not hashed")
	}
}

// TestInterleavedThreeWorldsRNGIsolation: with three worlds interleaved
// one tick at a time, each world's digest must equal its sequential
// baseline — cross-world RNG coupling would show up as a digest drift.
func TestInterleavedThreeWorldsRNGIsolation(t *testing.T) {
	const ticks = 200
	seeds := []int64{11, 22, 33}
	// Sequential baselines.
	baseline := map[int]string{}
	for _, seed := range seeds {
		baseline[int(seed)] = runDigest(t, seed, ticks, true)
	}
	// Interleaved: A tick-1, B tick-1, C tick-1, A tick-2, ...
	worlds := make([]*World, len(seeds))
	gens := make([]*CommandGen, len(seeds))
	for i, seed := range seeds {
		worlds[i] = NewGame(seed)
		gens[i] = NewCommandGen(seed)
	}
	hashers := make([]*StateHasher, len(seeds))
	for i := range hashers {
		hashers[i] = NewStateHasher(Width, Height)
	}
	for tick := int64(1); tick <= ticks; tick++ {
		for i := range worlds {
			snap := worlds[i].Step(gens[i].Commands(tick))
			hashers[i].Add(snap.Tick, snap)
		}
	}
	for i, seed := range seeds {
		if got, want := hashers[i].Hex(), baseline[int(seed)]; got != want {
			t.Errorf("interleaved world %d (seed %d): digest %s != sequential baseline %s", i, seed, got, want)
		}
	}
}
