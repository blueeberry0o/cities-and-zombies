// bench.go — Story 9: bench support surface for headless harnesses.
//
// The harness (cmd/bench, owned by the client half — see STORIES.md
// Story 9) runs N games with a fixed seed and measures ticks/sec. That
// surface is already sufficient with the existing exports:
//
//   - NewGame(seed) — constructs the initial world deterministically.
//   - (*World).Step([]contract.Command) — one pure tick; no I/O, no clock,
//     no renderer. There is no tick-loop export because the loop IS the
//     surface (for t := range ticks { w.Step(...) }); adding a speculative
//     runner API would duplicate the harness's own timing loop.
//   - SetWaveGrowth / SetWaveInterval / SetScoreWeight — per-World tunables.
//   - StateHasher — the canonical sha256 chain for final-state comparison.
//
// The one genuinely new export is CommandGen, a deterministic pseudo-random
// command generator. A bench must be able to say "same seed + same commands
// = identical final state" for arbitrary tick counts, and a fully scripted
// command stream would freeze a single scenario. The generator gives the
// harness a deterministic stream (a pure function of seed and tick) that
// still exercises the sim: unit movement, build attempts, flow-field
// recomputes.
package game

import (
	"math/rand"

	"citiesandzombies/contract"
)

// benchBand is the half-width of the targeting band around the city cluster
// used for generated commands. The cluster is centered on the grid, so the
// band stays inside the map (clamped anyway) and near the action — builds
// land on the besieger ring, move-tos drive unit movement, demolish
// attempts target the same band.
const benchBand int32 = 24

// CommandGen is a deterministic pseudo-random command generator for headless
// bench runs (Story 9). The commands it produces are a pure function of the
// seed and the tick: identical (seed, tick) pairs always produce identical
// commands — across processes, across worlds, across calls — so "same seed
// + same commands = identical final state" is testable through the
// generator itself. It is deliberately stateless (no internal state, no I/O,
// no clock, no goroutines), so callers may regenerate or reuse the stream as
// they like. It is NOT a balanced strategy: it exists to exercise the sim
// (movement, build paths, flow-field recomputes) at bench scale.
//
// Guarantee scope: same seed + same tick sequence + same Go toolchain ->
// same command stream. (The sim already relies on math/rand with a fixed
// seed for NewGame; the generator uses the same discipline.)
type CommandGen struct {
	seed int64
}

// NewCommandGen returns a generator bound to seed. The generator is
// stateless; every call to Commands(tick) is independent of the others.
func NewCommandGen(seed int64) *CommandGen {
	return &CommandGen{seed: seed}
}

// Commands returns the commands for one tick, freshly allocated (the caller
// retains the slice). The result is a pure function of (seed, tick):
// identical (seed, tick) pairs always produce identical commands.
//
// The stream is deliberately sparse (~35% of ticks carry a command) so the
// bench can mix commanded and natural play; the tick index is mixed in
// arithmetically (wrapping int64 — wrapping is deterministic), which keeps
// the stream stable for the same seed without any per-tick state.
func (g *CommandGen) Commands(tick int64) []contract.Command {
	if g == nil {
		return nil
	}
	// Wrapping uint64 mixing: deterministic across processes for a given
	// seed, no per-tick state.
	mixed := uint64(tick)*0x9E3779B97F4A7C15 ^ uint64(g.seed)
	rng := rand.New(rand.NewSource(int64(mixed)))
	cmds := make([]contract.Command, 0, 2)
	r := rng.Intn(100)
	if r < 25 {
		// Group move-to: Entity == 0 gives every unit the destination.
		// Always well-formed; accepted by the sim (units retarget).
		x, y := benchBandCell(rng)
		cmds = append(cmds, contract.Command{Type: contract.CmdMoveTo, Target: contract.Vec2{X: x, Y: y}})
	} else if r < 32 {
		// Build attempt (wall or tower) at a pseudo-random band cell.
		// Accepted only when the cell is empty ground and the pool covers
		// the contract cost — silently rejected otherwise (economy semantics).
		x, y := benchBandCell(rng)
		if rng.Intn(2) == 0 {
			cmds = append(cmds, contract.Command{Type: contract.CmdBuild, Target: contract.Vec2{X: x, Y: y}})
		} else {
			cmds = append(cmds, contract.Command{Type: contract.CmdBuildTower, Target: contract.Vec2{X: x, Y: y}})
		}
	} else if r < 35 {
		// Demolish attempt at a pseudo-random band cell. Accepted only when
		// a wall/tower actually sits there — silently rejected otherwise.
		x, y := benchBandCell(rng)
		cmds = append(cmds, contract.Command{Type: contract.CmdDemolish, Target: contract.Vec2{X: x, Y: y}})
	}
	return cmds
}

// benchBandCell picks a deterministic pseudo-random cell in the band around
// the city cluster, clamped to the grid. The same rng stream always yields
// the same cell, so generated targets are stable for a given (seed, tick).
func benchBandCell(rng *rand.Rand) (x, y int32) {
	x0 := Width/2 - cityW/2
	y0 := Height/2 - cityH/2
	loX := int32(x0) - benchBand
	loY := int32(y0) - benchBand
	x = loX + int32(rng.Intn(int(cityW+2*benchBand)))
	y = loY + int32(rng.Intn(int(cityH+2*benchBand)))
	if x < 0 {
		x = 0
	}
	if x >= Width {
		x = Width - 1
	}
	if y < 0 {
		y = 0
	}
	if y >= Height {
		y = Height - 1
	}
	return x, y
}
