package contract

// Compile-time proof that the interface pattern works: any concrete type
// intended to be a Game must satisfy contract.Game. The game package will
// add the same assertion line (`var _ contract.Game = (*game.World)(nil)`)
// when it exists; until then this stub proves the mechanism and locks the
// signature. If Game's signature changes incompatibly, these lines fail to
// compile — by design (STORIES.md Story 0: "client code that doesn't
// satisfy the interface fails to build").

// stubGame exists only to demonstrate the compile-time check. It will be
// deleted when the real game package lands (Story 1).
type stubGame struct{}

func (*stubGame) Step(cmds []Command) WorldSnapshot { panic("stub") }

var _ Game = (*stubGame)(nil)

// Ensure the assertion form above is load-bearing: if a type is missing the
// Step method or has the wrong signature, this file fails to build.
