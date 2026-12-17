// statehash.go — rolling state hash for run validation (user request
// 2026-12-16: a hash over all game states, stored on the minimal log's end
// line so an expansion replay elsewhere can prove it reproduced the exact
// same simulation). The chain is a single incremental sha256: every tick's
// canonical state is folded in order, so the final hex digest identifies the
// entire state sequence, not just the last frame.
//
// Canonical per-tick encoding (all little-endian, fixed width, no strings):
//
//	tick(8) cityHP(8) cityMaxHP(8) wave(8) aliveZombies(8) score(8) kills(8)
//	resources(8)
//	then entities in snapshot order: id(8) kind(1) x(4) y(4) hp(4)
//	then the cell layer row-major: kind(1) wallHP(4) isCity(1) per cell.
//
// The cell layer is included (user choice: entities + HUD + cell checksum) so
// any cell desync between a run and an expansion replay changes the digest.
// Resources joined the chain in Story 7 (lead decision): the economy pool is
// first-class sim state and replay validation must cover it. MIGRATION NOTE:
// pre-Story-7 logs recorded end-line hashes under the old 7-field HUD encoding
// and can no longer be validated by the current code (one-time, documented).
package game

import (
	"crypto/sha256"
	"encoding/binary"
	"hash"

	"citiesandzombies/contract"
)

// StateHasher folds one canonical snapshot per tick into a sha256 chain.
type StateHasher struct {
	h   hash.Hash
	buf []byte
	n   int
}

// NewStateHasher returns a hasher sized for a Width*Height grid.
func NewStateHasher(width, height int32) *StateHasher {
	cells := int(width) * int(height)
	// per tick: 8*8 HUD fields + entities (21 bytes each, generous cap) +
	// cells (6 bytes each).
	buf := make([]byte, 8*8+21*4096+6*cells)
	return &StateHasher{h: sha256.New(), buf: buf}
}

// Add folds one tick's snapshot into the chain.
func (s *StateHasher) Add(tick int64, snap contract.WorldSnapshot) {
	if s == nil {
		return
	}
	b := s.buf[:0]
	b = appendInt64(b, tick)
	b = appendInt64(b, snap.CityHP)
	b = appendInt64(b, snap.CityMaxHP)
	b = appendInt64(b, snap.Wave)
	b = appendInt64(b, snap.AliveZombies)
	b = appendInt64(b, snap.Score)
	b = appendInt64(b, snap.Kills)
	b = appendInt64(b, snap.Resources)
	for _, e := range snap.Entities {
		b = appendInt64(b, e.ID)
		b = append(b, byte(e.Kind))
		b = appendInt32(b, e.Pos.X)
		b = appendInt32(b, e.Pos.Y)
		b = appendInt32(b, e.HP)
	}
	for _, c := range snap.Cells {
		b = append(b, byte(c.Kind))
		b = appendInt32(b, c.WallHP)
		if c.IsCity {
			b = append(b, 1)
		} else {
			b = append(b, 0)
		}
	}
	if len(b) > len(s.buf) {
		// Grow defensively (entity log can exceed the initial cap).
		s.buf = make([]byte, len(b)*2)
		b = s.buf[:0]
		b = appendInt64(b, tick)
		b = appendInt64(b, snap.CityHP)
		b = appendInt64(b, snap.CityMaxHP)
		b = appendInt64(b, snap.Wave)
		b = appendInt64(b, snap.AliveZombies)
		b = appendInt64(b, snap.Score)
		b = appendInt64(b, snap.Kills)
		b = appendInt64(b, snap.Resources)
		for _, e := range snap.Entities {
			b = appendInt64(b, e.ID)
			b = append(b, byte(e.Kind))
			b = appendInt32(b, e.Pos.X)
			b = appendInt32(b, e.Pos.Y)
			b = appendInt32(b, e.HP)
		}
		for _, c := range snap.Cells {
			b = append(b, byte(c.Kind))
			b = appendInt32(b, c.WallHP)
			if c.IsCity {
				b = append(b, 1)
			} else {
				b = append(b, 0)
			}
		}
	}
	s.h.Write(b)
}

// Hex returns the current chain digest as lowercase hex.
func (s *StateHasher) Hex() string {
	if s == nil || s.h == nil {
		return ""
	}
	return fmtHex(s.h.Sum(nil))
}

func appendInt64(b []byte, v int64) []byte {
	return binary.LittleEndian.AppendUint64(b, uint64(v))
}

func appendInt32(b []byte, v int32) []byte {
	return binary.LittleEndian.AppendUint32(b, uint32(v))
}

const hexDigits = "0123456789abcdef"

func fmtHex(bs []byte) string {
	out := make([]byte, len(bs)*2)
	for i, c := range bs {
		out[i*2] = hexDigits[c>>4]
		out[i*2+1] = hexDigits[c&0xf]
	}
	return string(out)
}
