// freeze_test.go — Story 11 T6: freeze gate idempotency and ordering.
package main

import "testing"

func TestFreezeIdempotency(t *testing.T) {
	g := &freezeGate{}
	if g.Frozen() {
		t.Fatal("fresh gate should not be frozen")
	}
	if !g.Freeze() {
		t.Fatal("first Freeze() should report the transition")
	}
	if g.Freeze() {
		t.Fatal("repeat Freeze() should be a no-op")
	}
	if !g.Frozen() {
		t.Fatal("gate should be frozen")
	}
	if !g.Unfreeze() {
		t.Fatal("first Unfreeze() should report the transition")
	}
	if g.Unfreeze() {
		t.Fatal("repeat Unfreeze() should be a no-op")
	}
	if g.Frozen() {
		t.Fatal("gate should be unfrozen")
	}
}

func TestFreezeOrdering(t *testing.T) {
	// Ordering is structural: the control plane delivers messages in trainer
	// order, and the gate transitions in that same order. Simulate a mixed
	// stream and assert the final state matches the LAST relevant message.
	g := &freezeGate{}
	g.Freeze()    // 1st freeze
	g.Unfreeze()  // 1st unfreeze
	g.Freeze()    // 2nd freeze
	g.Freeze()    // 3rd freeze (no-op)
	g.Unfreeze()  // 2nd unfreeze
	g.Unfreeze()  // 3rd unfreeze (no-op)
	if g.Frozen() {
		t.Fatal("gate should be unfrozen after the final Unfreeze()")
	}

	// And with an extra freeze at the end the gate ends frozen.
	g2 := &freezeGate{}
	g2.Freeze()
	g2.Unfreeze()
	g2.Freeze()
	if !g2.Frozen() {
		t.Fatal("gate should be frozen after the final Freeze()")
	}
	if g2.Freeze() {
		t.Fatal("extra Freeze() on a frozen gate should be a no-op")
	}
}
