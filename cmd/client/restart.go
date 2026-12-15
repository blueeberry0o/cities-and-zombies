package main

// shouldRestart is the Story 4 restart rule, extracted for headless testing:
// on the game-over screen, any keypress starts a fresh game. During normal
// play, input is irrelevant (Story 5 owns the full input system) and Ctrl-C
// still exits via the frame loop's SIGINT handling.
func shouldRestart(gameOver, keyPressed bool) bool {
	return gameOver && keyPressed
}
