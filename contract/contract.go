// Package contract defines the single shared type boundary between the
// simulation (game package) and the client (renderer/input).
//
// Rules (DESIGN.md, STORIES.md Story 0):
//   - The simulation never imports the client, and vice versa. Both import
//     this package only.
//   - Everything here is plain data. No interfaces with behavior, no I/O,
//     no time source. Target state is data, not behavior (Aggro-Memory-
//     Readiness rule: seams exist as fields, behavior stays elsewhere).
//   - This file is the seam both agents build against. Changes here are
//     breaking changes; append fields, never repurpose them.
package contract

// Kind enumerates entity classes visible on the grid. The client maps kinds
// to colors; the sim only assigns kinds. Unknown kinds must render as a
// neutral color, never crash the client.
type Kind uint8

const (
	// KindEmpty must remain the zero value: CellState literals and zero-value
	// grids rely on Kind(0) meaning "empty ground" (contract doc + renderer).
	KindEmpty Kind = iota
	KindZombie
	KindCity
	KindUnit
	KindWall
	KindTower
)

// Vec2 is an integer grid coordinate. 1 cell = 1 pixel.
type Vec2 struct {
	X, Y int32
}

// Command is the only input shape the simulation accepts. The client builds
// commands from input (keyboard now, mouse later); the sim resolves them at
// the next tick. Commands are data: the sim never calls back into the client.
type Command struct {
	Type   CommandType
	Target Vec2 // grid cell the command refers to
	// Entity, when non-zero, identifies a specific entity for the command
	// (e.g. which unit group to move). Zero means "group/all".
	Entity int64
}

// CommandType enumerates the v1 command vocabulary (STORIES.md Story 0:
// move, attack, build, select) plus the Story 6 build modes and the
// Story 6 demolish mode.
type CommandType uint8

const (
	CmdMoveTo CommandType = iota
	CmdAttackMove
	CmdAttack
	CmdBuild
	CmdSelect
	CmdBuildTower
	// CmdDemolish removes a player-built structure (wall or tower) at the
	// target cell. Only wall/tower cells are removable; anything else is a
	// no-op (Story 6 demolish, appended per the append-only rule).
	CmdDemolish
)

// EntityView is a read-only projection of one entity for rendering. The sim
// produces these; the client only consumes them. IDs are stable for the
// lifetime of an entity and never reused within a session (no save in v1).
type EntityView struct {
	ID   int64
	Kind Kind
	Pos  Vec2
	// HP is meaningful for cities, units, walls, towers. Zero for zombies
	// is not an error: zombie HP becomes relevant with variety (expansion).
	HP, MaxHP int32
}

// WorldSnapshot is the complete, read-only view of one tick of the world.
// The sim produces one snapshot per tick; the client renders the newest one.
// Buffer reuse (ping-pong): Cells and Entities reference sim-owned buffers
// that alternate on a 2-tick cycle. A published snapshot's buffers are
// stable while it is newest and for exactly one tick after; the tick after
// that they may be recycled. Clients must render the newest snapshot
// immediately and must not retain older snapshots across ticks.
type WorldSnapshot struct {
	Tick   int64
	Width  int32
	Height int32
	// Cells is Width*Height cell states, row-major (y*Width + x).
	// CellKind zero-value maps to "empty".
	Cells    []CellState
	Entities []EntityView
	// Resources is the player's kill-bounty pool (Story 7 spends it;
	// it exists in the contract from day one as plain data).
	Resources int64
	// Score, Wave, AliveZombies are HUD fields (Stories 2, 4, 8).
	Score        int64
	Wave         int64
	AliveZombies int64
	// CityHP/CityMaxHP are the Story 4 city pool: HP remaining and its
	// starting value. Kills counts zombie deaths (always 0 until combat
	// gives zombies a way to die, Story 5+).
	CityHP    int64
	CityMaxHP int64
	Kills     int64
	GameOver  bool
}

// CellState is the static-grid layer under moving entities: terrain and
// structures that occupy cells. Moving entities appear only in Entities.
type CellState struct {
	Kind Kind // KindZero value is empty ground
	// WallHP carries structure hit points: meaningful when Kind == KindWall
	// or Kind == KindTower (Story 6 reuses the field as structure HP).
	WallHP int32
	IsCity bool // true = city cluster cell
}

// Game is the contract the simulation must satisfy and the client programs
// against. One method per tick: take commands, return the world. This is the
// entire sim surface for v1 — the "server with a local keyboard" shape that
// future multiplayer reuses unchanged.
type Game interface {
	// Step advances the simulation exactly one tick with the given commands
	// and returns the resulting snapshot. Deterministic: same inputs, same
	// outputs (AI-speed constraint, DESIGN.md 4b). No I/O, no clock.
	Step(cmds []Command) WorldSnapshot
}

// Story 7 build costs (kill-bounty economy). These are the single source of
// truth for what a wall/tower placement spends from WorldSnapshot.Resources:
// the sim uses them for spend validation, the client for cost display and
// pre-warning. Append-only per the contract rules; balance tuning goes
// through a lead-approved request cycle (values are lead-set first guesses
// until the user playtest tunes them).
const (
	// WallCost is the Resources spent by a successful CmdBuild (wall).
	WallCost int64 = 50
	// TowerCost is the Resources spent by a successful CmdBuildTower.
	TowerCost int64 = 150
)
