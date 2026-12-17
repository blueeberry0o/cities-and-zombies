// freeze.go — Story 11 T6: freeze backpressure.
//
// Freeze is part of the policy-boundary protocol (STORY_11_PROTOCOL.md §4),
// not a bolt-on. When the trainer's buffer is full it sends freeze; the farm
// stops advancing episode ticks and idles deterministically — no game time
// elapses and no state is lost (the sim is pure and tick-driven). When the
// trainer drains and sends unfreeze, advancement resumes exactly where it
// left off. Episodes are never dropped while frozen.
//
// Semantics (required by T6):
//   - freeze is idempotent: freeze while already frozen is a no-op
//   - unfreeze is idempotent: unfreeze while not frozen is a no-op
//   - both are ordered: stdin messages arrive in trainer order and are
//     processed in that order (the control plane is a total order)
//   - while frozen, ticks never advance and episode_end never fires
package main

// freezeGate is the idempotent freeze state machine. It is deliberately small
// and side-effect-free: the scheduler owns the game-time guarantees.
type freezeGate struct{ frozen bool }

// Freeze transitions the gate to frozen. It returns true iff this call moved
// the gate from not-frozen to frozen (idempotent on repeat).
func (g *freezeGate) Freeze() bool {
	if g.frozen {
		return false
	}
	g.frozen = true
	return true
}

// Unfreeze transitions the gate to not-frozen. It returns true iff this call
// moved the gate from frozen to not-frozen (idempotent on repeat).
func (g *freezeGate) Unfreeze() bool {
	if !g.frozen {
		return false
	}
	g.frozen = false
	return true
}

// Frozen reports the current gate state.
func (g *freezeGate) Frozen() bool {
	return g.frozen
}
