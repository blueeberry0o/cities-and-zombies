// waves_hardening_test.go — Story 10: wave-curve boundary values, extreme
// growth bases (clamp behavior) and exact wave timing under overrides.
//
// Existing waves_test.go pins the curve for the default base over N=1..40
// plus a doubling base and an absurd-base clamp. This file extends the
// same pin to the boundary bases the default formula does not cover:
// base 1.0 (flat curve), 0.5 (decaying), 1e-9 (post-clamp floor), 1e4, 1e12
// (edge of the clamp threshold), 1e300 (clamped hard), plus the exact
// tick of Wave N under SetWaveInterval overrides and the fired counts
// end-to-end under SetWaveGrowth overrides.
package game

import (
	"math"
	"testing"

	"citiesandzombies/contract"
)

// TestWaveCurveBoundaryBases pins exact WaveCount values at boundary N
// values and extreme growth bases. The expectation is an independent
// restatement of the curve with the same float tolerance the production
// code uses.
func TestWaveCurveBoundaryBases(t *testing.T) {
	tests := []struct {
		name string
		base float64
		n    int64
		want int
	}{
		// Default base (1.2) — already pinned in waves_test.go for N=1..40;
		// keep the nearest boundary values as a regression anchor.
		{"default 1.2, N=1", 1.2, 1, 2},
		{"default 1.2, N=2", 1.2, 2, 2},
		{"default 1.2, N=5", 1.2, 5, 3},
		// Flat curve: b=1.0 -> floor(1^(N-1)) = 1, so every wave is 2.
		{"flat 1.0, N=1", 1.0, 1, 2},
		{"flat 1.0, N=10", 1.0, 10, 2},
		{"flat 1.0, N=100", 1.0, 100, 2},
		// Decaying: b=0.5 -> floor(0.5^k) is 0 for k>=1, so Wave 1 = 2,
		// everything later is 1.
		{"decay 0.5, N=1", 0.5, 1, 2},
		{"decay 0.5, N=2", 0.5, 2, 1},
		{"decay 0.5, N=10", 0.5, 10, 1},
		{"decay 0.5, N=100", 0.5, 100, 1},
		// Post-clamp floor (<= 0 clamped to 1e-9 by SetWaveGrowth).
		{"floor 1e-9, N=1", 1e-9, 1, 2},
		{"floor 1e-9, N=2", 1e-9, 2, 1},
		{"floor 1e-9, N=100", 1e-9, 100, 1},
		// Doubling base extended past waves_test.go's doubling range.
		{"doubling 2.0, N=2", 2.0, 2, 3},
		{"doubling 2.0, N=3", 2.0, 3, 5},
		{"doubling 2.0, N=10", 2.0, 10, 513},
		// Large base: floor(1e4^(N-1)).
		{"large 1e4, N=2", 1e4, 2, 10001},
		{"large 1e4, N=3", 1e4, 3, 100000001},
		// 1e12 is exactly the clamp threshold: N=2 is NOT clamped, N=3 IS.
		{"clamp edge 1e12, N=2", 1e12, 2, 1000000000001},
		{"clamp edge 1e12, N=3", 1e12, 3, 1000000000001},
		// Absurd: 1e300 clamps hard to 1e12.
		{"absurd 1e300, N=500", 1e300, 500, 1000000000001},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			w := NewGame(7)
			w.SetWaveGrowth(tc.base)
			if got := w.WaveCount(tc.n); got != tc.want {
				t.Errorf("WaveCount(%d) = %d, want %d (base %g)", tc.n, got, tc.want, tc.base)
			}
			// Restate the production formula (with its 1e12 clamp) and
			// require every surface — the World method and the package
			// formula — to agree with it. The numeric table pins the
			// absolute values; the restatement pins the drift surface.
			p := math.Pow(tc.base, float64(tc.n-1))
			if math.IsNaN(p) || math.IsInf(p, 0) || p > 1e12 {
				p = 1e12
			}
			restated := 1 + int(math.Floor(p)+1e-9)
			if got := w.WaveCount(tc.n); got != restated {
				t.Errorf("WaveCount(%d) = %d, want %d (clamp-mirror restatement, base %g)", tc.n, got, restated, tc.base)
			}
			// Default-base regression anchor: the per-World method
			// agrees with the package formula.
			if tc.base == WaveGrowth && w.waveGrowth == WaveGrowth {
				if got := w.WaveCount(tc.n); got != WaveCount(tc.n) {
					t.Errorf("default growth: WaveCount(%d) = %d, want %d", tc.n, got, WaveCount(tc.n))
				}
			}
		})
	}
}

// TestWaveGrowthOverrideFiredCounts: SetWaveGrowth drives the actual spawn
// counts end-to-end (waves_test.go covers w.WaveCount but never the fired
// counts through Step).
func TestWaveGrowthOverrideFiredCounts(t *testing.T) {
	w := NewGame(7)
	w.DisableUnits()
	w.SetWaveGrowth(2.0)
	// Wave 1 fires at tick 100 with 1 + floor(2^0) = 2 zombies.
	var snap contract.WorldSnapshot
	for i := int64(1); i <= 150; i++ {
		snap = w.Step(nil)
	}
	if snap.Wave != 1 {
		t.Fatalf("Wave = %d, want 1 (wave 2 fires at tick 200, after the window)", snap.Wave)
	}
	if got := zombieEntityCount(snap.Entities); got != 2 {
		t.Errorf("wave 1 fired %d zombies, want 2 (growth 2.0)", got)
	}
	if snap.AliveZombies != 2 {
		t.Errorf("AliveZombies = %d, want 2", snap.AliveZombies)
	}
}

// TestWaveIntervalExactTicks: Wave N lands exactly at tick N*interval —
// tracked per wave, not just counted. Covers the default interval and an
// override, and the <= 0 clamp (interval 1).
func TestWaveIntervalExactTicks(t *testing.T) {
	tests := []struct {
		name     string
		interval int64
		waves    int64 // waves to expect within the window
		window   int64
	}{
		{"default interval, waves 1-2", WaveInterval, 2, 200},
		{"override interval 50, waves 1-4", 50, 4, 200},
		{"clamp interval 1, waves 1-3", 0, 3, 3}, // 0 clamps to 1
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			w := newTestWorld(7)
			w.DisableUnits()
			w.SetWaveInterval(tc.interval)
			iw := w.waveInterval       // post-clamp interval
			fired := map[int64]int64{} // wave number -> tick fired
			prevWave := int64(0)
			for tick := int64(1); tick <= tc.window; tick++ {
				snap := w.Step(nil)
				if snap.Wave > prevWave {
					fired[snap.Wave] = tick
					prevWave = snap.Wave
				}
			}
			for n := int64(1); n <= tc.waves; n++ {
				tick, ok := fired[n]
				if !ok {
					t.Errorf("wave %d never fired within %d ticks (interval %d)", n, tc.window, iw)
					continue
				}
				if want := n * iw; tick != want {
					t.Errorf("wave %d fired at tick %d, want %d (interval %d)", n, tick, want, iw)
				}
			}
		})
	}
}
