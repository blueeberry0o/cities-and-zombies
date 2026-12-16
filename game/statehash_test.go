package game

import (
	"testing"

	"citiesandzombies/contract"
)

// TestStateHasherDeterminism: identical runs hash identically; any divergence
// changes the digest (user request 2026-12-16: hash over all game states for
// run validation).
func TestStateHasherDeterminism(t *testing.T) {
	run := func(seed int64) string {
		w := NewGame(seed)
		sh := NewStateHasher(Width, Height)
		for i := int64(1); i <= 150; i++ {
			snap := w.Step(nil)
			sh.Add(snap.Tick, snap)
		}
		return sh.Hex()
	}
	a := run(42)
	b := run(42)
	if a != b {
		t.Fatalf("same seed diverged: %s vs %s", a, b)
	}
	c := run(43)
	if a == c {
		t.Fatal("different seeds hashed identically")
	}
	if len(a) != 64 {
		t.Fatalf("sha256 hex length = %d, want 64", len(a))
	}
}

// TestStateHasherNilSafe: a nil hasher is a safe no-op (disabled logging).
func TestStateHasherNilSafe(t *testing.T) {
	var sh *StateHasher
	sh.Add(1, contract.WorldSnapshot{})
	if sh.Hex() != "" {
		t.Fatalf("nil hasher hex = %q, want empty", sh.Hex())
	}
}
