package main

import (
	"testing"

	"citiesandzombies/contract"
	"citiesandzombies/game"
)

func cmdsEqual(a, b []contract.Command) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// The bench's command stream is the sim's deterministic CommandGen (game
// package, S9-SIM-owned). These tests pin how the bench consumes it:
// same seed -> identical stream (the acceptance criterion rests on it),
// different seeds diverge, and every generated command is well-formed.
func TestCommandGenStreamDeterminism(t *testing.T) {
	a := game.NewCommandGen(42)
	b := game.NewCommandGen(42)
	for tick := int64(1); tick <= 400; tick++ {
		if !cmdsEqual(a.Commands(tick), b.Commands(tick)) {
			t.Fatalf("tick %d diverged for same seed", tick)
		}
	}
}

func TestCommandGenSeedSensitive(t *testing.T) {
	a := game.NewCommandGen(42)
	b := game.NewCommandGen(43)
	differ := false
	for tick := int64(1); tick <= 400 && !differ; tick++ {
		if !cmdsEqual(a.Commands(tick), b.Commands(tick)) {
			differ = true
		}
	}
	if !differ {
		t.Fatal("different seeds produced identical streams over 400 ticks")
	}
}

// Every generated command is well-formed: a known type, Entity == 0 (group),
// in-bounds target — nothing the sim would reject by malformation (build
// rejection by cost/occupancy is legitimate and NOT part of this check).
func TestCommandGenCommandsWellFormed(t *testing.T) {
	s := game.NewCommandGen(42)
	for tick := int64(1); tick <= 400; tick++ {
		for _, c := range s.Commands(tick) {
			switch c.Type {
			case contract.CmdMoveTo, contract.CmdBuild, contract.CmdBuildTower, contract.CmdDemolish:
			default:
				t.Fatalf("tick %d: unexpected command type %v", tick, c.Type)
			}
			if c.Entity != 0 {
				t.Fatalf("tick %d: command %+v has non-zero Entity (must be 0, group)", tick, c)
			}
			if c.Target.X < 0 || c.Target.X >= game.Width || c.Target.Y < 0 || c.Target.Y >= game.Height {
				t.Fatalf("tick %d: target %+v out of grid", tick, c.Target)
			}
		}
	}
}

// The stream is sparse but present (~35% of ticks carry a command).
func TestCommandGenStreamSparse(t *testing.T) {
	s := game.NewCommandGen(42)
	nonEmpty := 0
	for tick := int64(1); tick <= 200; tick++ {
		if len(s.Commands(tick)) > 0 {
			nonEmpty++
		}
	}
	if nonEmpty == 0 || nonEmpty > 170 {
		t.Errorf("non-empty ticks = %d/200, want a sparse but non-empty stream", nonEmpty)
	}
}
