// Command bench is the Story 9 headless/bench harness: it runs N games
// headlessly (one World per goroutine, no renderer, no input, no real-time
// clock in the sim path), reports ticks/sec across games (avg/min/max and
// nearest-rank p50/p95, plus total wall time), and verifies determinism:
// with the same seed (and same command stream) every game must produce the
// same StateHasher final digest — the identical-final-state criterion.
//
// Usage: go run ./cmd/bench -games 100 -seed 42 [-wavegrowth 1.2 -waveinterval 100 -scoreweight 1.0 -max-ticks 500 -statehash]
//
// Output: a human-readable report, then a stable machine-readable summary
// line ("bench-summary key=value ...") that a future CI regression check
// can grep for. Exit codes: 0 on success (including determinism PASS),
// 1 on determinism FAIL (the regression hook), 2 on argument/validation
// error. Wall-clock measurement exists only to measure throughput; the
// sim itself is clock-free. The state-hash fold is OFF by default (-statehash
// enables it): with it off the DETERMINISM check is skipped (exit 0) and the
// bench measures raw sim speed, matching a non-debug interactive session.
package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
)

func main() {
	cfg, err := parseFlags(os.Args[1:], os.Stderr)
	if err != nil {
		// -h/-help: the flag package already printed the usage.
		if errors.Is(err, flag.ErrHelp) {
			os.Exit(0)
		}
		os.Exit(2)
	}

	outcome := runBench(cfg)
	outcome.summarize(os.Stdout)

	if !outcome.determinismOk {
		fmt.Fprintln(os.Stderr, "bench: DETERMINISM FAIL — the same seed produced different final digests (see above); check for nondeterminism in the sim path")
		os.Exit(1)
	}
}
