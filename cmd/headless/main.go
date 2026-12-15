// Command headless is a smoke-test entry point: it runs the simulation
// for a fixed number of ticks with a fixed seed and prints a single
// ASCII snapshot of the grid to stdout. It is not a renderer and not
// part of the game's I/O boundary — the game package stays pure.
package main

import (
	"fmt"

	"citiesandzombies/contract"
	"citiesandzombies/game"
)

const (
	seed  = 42
	ticks = 10
)

func main() {
	w := game.NewGame(seed)
	var snap contract.WorldSnapshot
	for i := 0; i < ticks; i++ {
		snap = w.Step(nil)
	}
	fmt.Printf("tick=%d grid=%dx%d entities=%d\n",
		snap.Tick, snap.Width, snap.Height, len(snap.Entities))
	printGrid(snap)
}

// printGrid renders one ASCII snapshot: '.' = empty, '#' = city.
func printGrid(snap contract.WorldSnapshot) {
	line := make([]byte, 0, snap.Width+1)
	for y := int32(0); y < snap.Height; y++ {
		line = line[:0]
		for x := int32(0); x < snap.Width; x++ {
			c := snap.Cells[y*snap.Width+x]
			if c.IsCity || c.Kind == contract.KindCity {
				line = append(line, '#')
			} else {
				line = append(line, '.')
			}
		}
		line = append(line, '\n')
		fmt.Print(string(line))
	}
}
