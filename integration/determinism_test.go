// determinism_test.go — Story 10 scenario 2: same seed + same command
// stream ⇒ identical final StateHasher digest, across independently
// constructed worlds. The digest is the canonical sha256 chain over the
// full tick sequence (game.StateHasher) — the same chain the txlog end
// line and the bench report use.
package integration

import (
	"testing"

	"citiesandzombies/contract"
	"citiesandzombies/game"
)

func TestDeterminismSameSeedSameStream(t *testing.T) {
	const seed = 42
	const ticks = 400

	// Two independently constructed worlds, driven by two independent
	// CommandGen instances with the same seed — the bench's exact shape.
	a := game.NewGame(seed)
	b := game.NewGame(seed)
	genA := game.NewCommandGen(seed)
	genB := game.NewCommandGen(seed)
	shA := game.NewStateHasher(game.Width, game.Height)
	shB := game.NewStateHasher(game.Width, game.Height)
	for tick := int64(1); tick <= ticks; tick++ {
		snapA := a.Step(genA.Commands(tick))
		shA.Add(snapA.Tick, snapA)
		snapB := b.Step(genB.Commands(tick))
		shB.Add(snapB.Tick, snapB)
		// The first tick already matches: same seed, same stream ⇒ same
		// trajectory at every tick, not just the final frame.
		if snapA.Score != snapB.Score || snapA.CityHP != snapB.CityHP || snapA.Wave != snapB.Wave ||
			snapA.AliveZombies != snapB.AliveZombies || snapA.Kills != snapB.Kills || snapA.Resources != snapB.Resources {
			t.Fatalf("tick %d: trajectories diverge (a: score=%d hp=%d wave=%d alive=%d kills=%d res=%d / b: score=%d hp=%d wave=%d alive=%d kills=%d res=%d)",
				tick,
				snapA.Score, snapA.CityHP, snapA.Wave, snapA.AliveZombies, snapA.Kills, snapA.Resources,
				snapB.Score, snapB.CityHP, snapB.Wave, snapB.AliveZombies, snapB.Kills, snapB.Resources)
		}
	}
	if shA.Hex() != shB.Hex() {
		t.Errorf("digests differ: a=%s b=%s (same seed, same stream)", shA.Hex(), shB.Hex())
	}
}

func TestDeterminismDigestDiscriminatesSeeds(t *testing.T) {
	// Sanity: the digest must NOT collapse unrelated seeds to one value —
	// otherwise the determinism check above would be vacuous.
	const ticks = 200
	a := game.NewGame(42)
	b := game.NewGame(43)
	gen := game.NewCommandGen(42)
	gen2 := game.NewCommandGen(43)
	shA := game.NewStateHasher(game.Width, game.Height)
	shB := game.NewStateHasher(game.Width, game.Height)
	for tick := int64(1); tick <= ticks; tick++ {
		snapA := a.Step(gen.Commands(tick))
		shA.Add(snapA.Tick, snapA)
		snapB := b.Step(gen2.Commands(tick))
		shB.Add(snapB.Tick, snapB)
	}
	if shA.Hex() == shB.Hex() {
		t.Error("digests for seed 42 and 43 are identical — digest is not discriminating")
	}
}

// TestNoInputDigestStable: the fully no-input variant (nil commands) of
// the same discipline — two independent worlds, identical digest.
func TestNoInputDigestStable(t *testing.T) {
	const ticks = 300
	a := game.NewGame(42)
	b := game.NewGame(42)
	shA := game.NewStateHasher(game.Width, game.Height)
	shB := game.NewStateHasher(game.Width, game.Height)
	for tick := int64(1); tick <= ticks; tick++ {
		snapA := a.Step(nil)
		shA.Add(snapA.Tick, snapA)
		snapB := b.Step(nil)
		shB.Add(snapB.Tick, snapB)
	}
	if shA.Hex() != shB.Hex() {
		t.Errorf("no-input digests differ: a=%s b=%s", shA.Hex(), shB.Hex())
	}
}

// TestDigestIncludesCommandEffects pins that a command applied mid-run
// changes the final digest vs a free run of the same seed (the sim must
// react to the command — otherwise the digest could not detect any run).
func TestDigestIncludesCommandEffects(t *testing.T) {
	const ticks = 300
	a := game.NewGame(42)
	b := game.NewGame(42)
	shA := game.NewStateHasher(game.Width, game.Height)
	shB := game.NewStateHasher(game.Width, game.Height)
	for tick := int64(1); tick <= ticks; tick++ {
		snapA := a.Step(nil)
		shA.Add(snapA.Tick, snapA)
		var cmds []contract.Command
		if tick == 100 {
			// Move the whole army south of the city.
			cmds = []contract.Command{{Type: contract.CmdMoveTo, Target: contract.Vec2{X: 100, Y: 90}}}
		}
		snapB := b.Step(cmds)
		shB.Add(snapB.Tick, snapB)
	}
	if shA.Hex() == shB.Hex() {
		t.Error("a scripted CmdMoveTo at tick 100 did not change the digest — the sim ignored the command")
	}
}
