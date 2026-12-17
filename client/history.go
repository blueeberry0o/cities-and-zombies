// history.go — Story 8: the session's in-memory run history. The client
// package owns this: it is pure (no I/O, no clock, no game logic), it
// consumes the same snapshots the frame loop renders, and it records
// one score per finished run. It is NOT part of the simulation (the
// sim never sees it, and the snapshot's score is rendered as-is — the
// client never recomputes the formula).
//
// A "run" finishes when the game-over latch flips: the first snapshot
// with GameOver=true is the run's frozen final state (the sim freezes
// there — no waves fire, zombies stop moving), so that snapshot's
// Score is the run's final score. Detection is a RISING EDGE inside
// Observe: a steady game-over screen (the frozen world held for seconds
// until the player restarts) records exactly once, and a fresh run
// (GameOver=false after the restart) re-arms the edge for the next run.
// The history persists across restarts by design — it is the
// "last N scores" the player is invited to beat — and is never cleared
// by a restart.
package client

import "citiesandzombies/contract"

// RunHistory keeps the newest scores of finished runs, newest first,
// capped at max. The zero value is not usable; construct with NewRunHistory.
type RunHistory struct {
	max         int
	scores      []int64 // newest first
	wasGameOver bool
}

// NewRunHistory returns a RunHistory keeping the newest max scores
// (newest first). A max <= 0 disables recording: Observe returns false
// and Scores is always empty, so the renderer can be told to skip the
// history line without any nil handling at the call site.
func NewRunHistory(max int) *RunHistory {
	if max < 0 {
		max = 0
	}
	return &RunHistory{max: max}
}

// Observe feeds one snapshot to the history. It records the run's final
// score exactly once — on the GameOver rising edge — and returns true
// when a record happened. A steady game-over snapshot (GameOver already
// latched) records nothing; a fresh snapshot (GameOver false, e.g.
// right after a restart) re-arms the edge without recording. The
// history is never cleared by restart: it is the session's record.
func (h *RunHistory) Observe(snap contract.WorldSnapshot) bool {
	if h.max <= 0 {
		h.wasGameOver = snap.GameOver
		return false
	}
	if snap.GameOver && !h.wasGameOver {
		h.scores = append([]int64{snap.Score}, h.scores...)
		if len(h.scores) > h.max {
			h.scores = h.scores[:h.max]
		}
		h.wasGameOver = true
		return true
	}
	h.wasGameOver = snap.GameOver
	return false
}

// Len returns the number of recorded scores (never more than the cap).
func (h *RunHistory) Len() int { return len(h.scores) }

// Scores returns a copy of the recorded scores, newest first. The copy
// is safe to hand to the renderer and to retain past the frame; the
// caller may not retain the internal backing array. A nil history
// (never observed, or cap 0) returns nil.
func (h *RunHistory) Scores() []int64 {
	if len(h.scores) == 0 {
		return nil
	}
	out := make([]int64, len(h.scores))
	copy(out, h.scores)
	return out
}
