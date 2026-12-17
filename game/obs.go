// obs.go — Story 11 T1: the observation encoder (Go side, schema v1).
//
// Per STORY_11_PROTOCOL.md (frozen seam, commit 991e869):
//
//   - Spatial planes: fixed shape (C_spatial=5, H=150, W=200), float32,
//     values in [0,1]. Channel order is FROZEN for schema v1 (append-only
//     at the end in v2; existing channels never move):
//     0 Zombie occupancy  — stack depth per cell / maxStack
//     1 Player unit        — 1.0 where a unit stands
//     2 Wall occupancy    — 1.0 where a player-built wall stands
//     3 Tower occupancy   — 1.0 where a player-built tower stands
//     4 City HP           — city-cell HP / CityMaxHP, 0 elsewhere
//
//   - Scalar channels: fixed order, float32, each normalized to [0,1]
//     where bounded:
//     0 tick / ObsTickHorizon          (N=1000 horizon)
//     1 wave / ObsExpectedMaxWave      (bounded pressure proxy)
//     2 alive zombies / ObsAliveCap    (bounded pressure signal)
//     3 score / ObsScoreCap
//     4 resources / ObsResourcesCap
//
// The encoder is a PURE function of the published WorldSnapshot: no I/O, no
// clock, no map, no goroutine, no randomness (enforced by the determinism
// source scan). The Observation is freshly allocated and safe to retain.
// Scalars read the HUD fields off the snapshot; planes come from the cell
// layer (walls/towers/city) and the entity views (units/zombies), so the same
// snapshot always encodes to identical bytes.
package game

import "citiesandzombies/contract"

// ObsSchemaVersion is the observation schema version this encoder produces.
// Frozen at 1 by STORY_11_PROTOCOL.md; bumping it is a protocol change. The
// Python side checks this constant at connection time.
const ObsSchemaVersion = 1

// Fixed normalization bounds for the scalar channels (schema v1, frozen).
// Choosing these is the Go side's responsibility (the protocol fixes the
// channel order and the [0,1] requirement, not the caps); they are exported
// so the farm, the trainer and the checkpoints all reason about the same
// scale.
const (
	// ObsTickHorizon is the N the tick scalar is normalized against (N=1000,
	// the episode horizon per the protocol).
	ObsTickHorizon int64 = 1000
	// ObsExpectedMaxWave is the wave count expected at horizon under the
	// default wave interval (100 ticks -> wave 10 at tick 1000). A bounded
	// proxy for pressure.
	ObsExpectedMaxWave int64 = 10
	// ObsAliveCap is the alive-zombie saturation bound. Realistic v1 runs
	// peak in the low hundreds; the cap stays bounded above that.
	ObsAliveCap int64 = 1024
	// ObsScoreCap is the score saturation bound (strong runs ~20k score).
	ObsScoreCap int64 = 25000
	// ObsResourcesCap is the resources saturation bound (kill bounty ~10 per
	// kill; strong runs accumulate ~20k).
	ObsResourcesCap int64 = 25000
)

// Fixed spatial-plane channel indices (FROZEN order for schema v1).
const (
	ObsChannelZombieDepth = iota // 0: stack depth / maxStack
	ObsChannelUnit               // 1: 1.0 where a unit stands
	ObsChannelWall               // 2: 1.0 where a wall stands
	ObsChannelTower              // 3: 1.0 where a tower stands
	ObsChannelCity               // 4: city-cell HP / CityMaxHP, 0 elsewhere
	ObsPlaneCount                // = 5
)

// Fixed scalar channel indices (FROZEN order for schema v1).
const (
	ObsScalarTick      = iota // 0: tick / ObsTickHorizon
	ObsScalarWave             // 1: wave / ObsExpectedMaxWave
	ObsScalarAlive            // 2: alive zombies / ObsAliveCap
	ObsScalarScore            // 3: score / ObsScoreCap
	ObsScalarResources        // 4: resources / ObsResourcesCap
	ObsScalarCount            // = 5
)

// Observation is the fixed-shape encoding of one decision point for one env.
//
// Planes is ObsPlaneCount * Height * Width floats, row-major within each
// plane (index y*Width + x), channel-major (channel c occupies indices
// [c*Height*Width, (c+1)*Height*Width)). Scalars is ObsScalarCount floats in
// the frozen scalar order. Values are in [0,1].
type Observation struct {
	Width   int32
	Height  int32
	Planes  []float32
	Scalars []float32
}

// EncodeObservation encodes one published WorldSnapshot into a fresh
// Observation (its slices are independently owned; safe to retain). Pure
// function of the snapshot: same snapshot -> identical bytes.
//
// Defensive contract: a snapshot inconsistent with its own dimensions
// (non-positive width/height, or a Cells slice of the wrong length) yields a
// zero-filled planes buffer with the HUD-derived scalars still computed —
// the encoder never panics and never does I/O.
func EncodeObservation(snap contract.WorldSnapshot) Observation {
	w := int32(snap.Width)
	h := int32(snap.Height)
	len2 := 0
	if w > 0 && h > 0 {
		len2 = int(w) * int(h)
	}

	planes := make([]float32, ObsPlaneCount*len2)
	if len(snap.Cells) == len2 && len2 > 0 {
		tile := len2
		wallBase := ObsChannelWall * tile
		towerBase := ObsChannelTower * tile
		cityBase := ObsChannelCity * tile
		cityFrac := cityHPFraction(snap.CityHP, snap.CityMaxHP)

		// Cell-layer channels: walls, towers, and the city HP plane.
		for i := 0; i < len2; i++ {
			c := snap.Cells[i]
			if c.Kind == contract.KindWall {
				planes[wallBase+i] = 1.0
			}
			if c.Kind == contract.KindTower {
				planes[towerBase+i] = 1.0
			}
			if c.IsCity {
				planes[cityBase+i] = cityFrac
			}
		}

		// Entity-layer channels: unit footprint and stack-depth zombies,
		// attributed per cell. The zombie counter is order-independent
		// (increments only), so encoding is deterministic.
		unitBase := ObsChannelUnit * tile
		zombieBase := ObsChannelZombieDepth * tile
		zombieCounts := make([]int, len2)
		for _, e := range snap.Entities {
			i := int(e.Pos.Y)*int(w) + int(e.Pos.X)
			if i < 0 || i >= len2 {
				continue
			}
			if e.Kind == contract.KindUnit {
				planes[unitBase+i] = 1.0
			} else if e.Kind == contract.KindZombie {
				zombieCounts[i]++
			}
		}
		maxStackF := float32(maxStack)
		for i, n := range zombieCounts {
			if n <= 0 {
				continue
			}
			c := float32(n)
			if c > maxStackF {
				c = maxStackF
			}
			planes[zombieBase+i] = c / maxStackF
		}
	}

	scalars := make([]float32, ObsScalarCount)
	for s := 0; s < ObsScalarCount; s++ {
		scalars[s] = scalarValue(snap, s)
	}

	return Observation{Width: w, Height: h, Planes: planes, Scalars: scalars}
}

// scalarValue renders one frozen scalar channel for a snapshot.
func scalarValue(snap contract.WorldSnapshot, s int) float32 {
	switch s {
	case ObsScalarTick:
		return clampUnit(float32(snap.Tick) / float32(ObsTickHorizon))
	case ObsScalarWave:
		return clampUnit(float32(snap.Wave) / float32(ObsExpectedMaxWave))
	case ObsScalarAlive:
		return clampUnit(float32(snap.AliveZombies) / float32(ObsAliveCap))
	case ObsScalarScore:
		return clampUnit(float32(snap.Score) / float32(ObsScoreCap))
	case ObsScalarResources:
		return clampUnit(float32(snap.Resources) / float32(ObsResourcesCap))
	}
	return 0
}

// ObservationBatch is the fixed-shape encoding of one decision point across
// a batch of envs (batch dim = env count). Planes layout: env e occupies
// [e*ObsPlaneCount*H*W, (e+1)*ObsPlaneCount*H*W) and Scalars
// [e*ObsScalarCount, (e+1)*ObsScalarCount). Views returned by Env share the
// batch buffer; do not retain beyond the batch's lifetime.
type ObservationBatch struct {
	Width   int32
	Height  int32
	Count   int
	Planes  []float32
	Scalars []float32
}

// EncodeObservations encodes a batch of snapshots into one ObservationBatch.
func EncodeObservations(snaps []contract.WorldSnapshot) ObservationBatch {
	n := len(snaps)
	var batch ObservationBatch
	if n == 0 {
		return batch
	}
	batch.Width = snaps[0].Width
	batch.Height = snaps[0].Height
	batch.Count = n
	len2 := int(batch.Width) * int(batch.Height)
	if batch.Width <= 0 || batch.Height <= 0 || len2 <= 0 {
		batch.Planes = make([]float32, 0)
		batch.Scalars = make([]float32, n*ObsScalarCount)
		for i := range snaps {
			for s := 0; s < ObsScalarCount; s++ {
				batch.Scalars[i*ObsScalarCount+s] = scalarValue(snaps[i], s)
			}
		}
		return batch
	}
	batch.Planes = make([]float32, n*ObsPlaneCount*len2)
	batch.Scalars = make([]float32, n*ObsScalarCount)
	for i := range snaps {
		single := EncodeObservation(snaps[i])
		copy(batch.Planes[i*ObsPlaneCount*len2:(i+1)*ObsPlaneCount*len2], single.Planes)
		copy(batch.Scalars[i*ObsScalarCount:(i+1)*ObsScalarCount], single.Scalars)
	}
	return batch
}

// Env returns a zero-copy view of env i's encoding into the batch buffer.
func (b *ObservationBatch) Env(i int) Observation {
	if i < 0 || i >= b.Count {
		return Observation{Width: b.Width, Height: b.Height}
	}
	len2 := int(b.Width) * int(b.Height)
	planeOff := i * ObsPlaneCount * len2
	scalarOff := i * ObsScalarCount
	return Observation{
		Width:   b.Width,
		Height:  b.Height,
		Planes:  b.Planes[planeOff : planeOff+ObsPlaneCount*len2],
		Scalars: b.Scalars[scalarOff : scalarOff+ObsScalarCount],
	}
}

// cityHPFraction normalizes the city HP pool to [0,1]; zero when the pool is
// missing or already at zero.
func cityHPFraction(hp, maxHP int64) float32 {
	if maxHP <= 0 || hp <= 0 {
		return 0
	}
	f := float32(hp) / float32(maxHP)
	if f > 1.0 {
		f = 1.0
	}
	return f
}

func clampUnit(v float32) float32 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}
