// ring.go — Story 11 T5 (+ §3a conformance): the data plane
// (memory-mapped ring of float32 slots).
//
// Layout per STORY_11_PROTOCOL.md §3a (FROZEN — byte-exact spec, ratified by
// the Python reader ml/protocol.py):
//
//	file size = HeaderBytes + slotCount * SlotBytes   (little-endian)
//	bytes 0..7   magic "CNZ-PDR1" (8 ASCII bytes)
//	bytes 8..11  uint32 version (= 1)
//	bytes 12..15 uint32 slot_count
//	bytes 16..23 uint64 slot_size_bytes (= 600020)
//	slot i at byte offset HeaderBytes + i * SlotBytes
//
// Each slot holds ONE env's encoding: planes (5*150*200 float32, channel-major
// C-order — channel c at [c*150*200, (c+1)*150*200), row-major y*Width+x), then
// 5 float32 scalars in the frozen order (tick_frac, wave_frac, alive_frac,
// score_frac, resources_frac) — exactly the Observation layout.
//
// The ring is double-buffered: with `batch` envs per batch, the capacity is
// 2*batch and the slot base passed to the trainer alternates 0 / batch, so a
// batch can be written while the trainer is still reading the previous batch.
//
// Hard-error discipline (never silently reconcile): the writer refuses to
// open a file whose existing header disagrees with the in-memory spec
// (magic/version/slot_count/slot_size), and refuses to start at all if the
// compiled-in layout constants disagree with the frozen spec.
package main

import (
	"encoding/binary"
	"fmt"
	"math"
	"os"
	"syscall"

	"citiesandzombies/game"
)

// Ring layout constants (§3a — FROZEN, verified against the Python reader).
const (
	// ringVersion is the data-plane format version (protocol v1).
	ringVersion = 1
	// HeaderBytes is the fixed little-endian header size (magic + version +
	// slot_count + slot_size_bytes).
	HeaderBytes = 24
	// ringMagic is the 8-byte little-endian magic.
	ringMagic = "CNZ-PDR1"
	// defaultSlotBytes is the frozen per-slot size: (5*150*200 + 5) float32.
	defaultSlotBytes = 600020
)

var ringMagicBytes = []byte(ringMagic)

// SlotFloats is the fixed per-env slot size in floats (5 planes * 150x200 + 5 scalars).
const (
	SlotFloats = game.ObsPlaneCount*game.Width*game.Height + game.ObsScalarCount
	SlotBytes  = SlotFloats * 4
)

// ring is a single memory-mapped file holding fixed-size slots.
type ring struct {
	f         *os.File
	data      []byte
	slotCount int
	slotBytes int
}

// openRing creates-or-opens the mmap file at path with slotCount slots and
// maps it read-write. An existing file whose header disagrees with the spec
// (magic, version, slot_count or slot_size) is a hard error — never silently
// truncated or reconciled. An empty or absent file is initialized fresh.
func openRing(path string, slotCount int) (*ring, error) {
	if slotCount < 1 {
		return nil, fmt.Errorf("ring: slotCount must be >= 1 (got %d)", slotCount)
	}
	// Compile-time spec check: the writer must agree with the frozen §3a
	// layout, never drift from it.
	if SlotBytes != defaultSlotBytes {
		return nil, fmt.Errorf("ring: slot size %d != frozen spec %d (magic CNZ-PDR1, §3a)", SlotBytes, defaultSlotBytes)
	}
	if SlotFloats != game.ObsPlaneCount*game.Width*game.Height+game.ObsScalarCount {
		return nil, fmt.Errorf("ring: slot floats %d inconsistent with game constants", SlotFloats)
	}

	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("ring: open %s: %w", path, err)
	}

	// Existing non-empty file: verify the header byte-for-byte and refuse on
	// any mismatch. Only a fully-matching header may be truncated and reused.
	st, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, fmt.Errorf("ring: stat %s: %w", path, err)
	}
	if st.Size() > 0 {
		header := make([]byte, HeaderBytes)
		if _, err := f.ReadAt(header, 0); err != nil {
			f.Close()
			return nil, fmt.Errorf("ring: read existing header %s: %w", path, err)
		}
		if string(header[0:8]) != ringMagic {
			f.Close()
			return nil, fmt.Errorf("ring: existing file magic %q != frozen %q — refusing to reconcile", header[0:8], ringMagic)
		}
		if v := binary.LittleEndian.Uint32(header[8:12]); v != ringVersion {
			f.Close()
			return nil, fmt.Errorf("ring: existing file version %d != frozen %d", v, ringVersion)
		}
		if n := binary.LittleEndian.Uint32(header[12:16]); int(n) != slotCount {
			f.Close()
			return nil, fmt.Errorf("ring: existing file slot_count %d != requested %d", n, slotCount)
		}
		if s := binary.LittleEndian.Uint64(header[16:24]); int(s) != SlotBytes {
			f.Close()
			return nil, fmt.Errorf("ring: existing file slot_size %d != frozen %d", s, SlotBytes)
		}
	}

	size := int64(HeaderBytes) + int64(slotCount)*int64(SlotBytes)
	if err := f.Truncate(size); err != nil {
		f.Close()
		return nil, fmt.Errorf("ring: resize %s: %w", path, err)
	}

	// Write the §3a header at offset 0 (magic + version + slot_count +
	// slot_size_bytes, little-endian).
	header := make([]byte, HeaderBytes)
	copy(header[0:8], ringMagicBytes)
	binary.LittleEndian.PutUint32(header[8:12], ringVersion)
	binary.LittleEndian.PutUint32(header[12:16], uint32(slotCount))
	binary.LittleEndian.PutUint64(header[16:24], uint64(SlotBytes))
	if _, err := f.WriteAt(header, 0); err != nil {
		f.Close()
		return nil, fmt.Errorf("ring: write header %s: %w", path, err)
	}

	data, err := syscall.Mmap(int(f.Fd()), 0, int(size), syscall.PROT_READ|syscall.PROT_WRITE, syscall.MAP_SHARED)
	if err != nil {
		f.Close()
		return nil, fmt.Errorf("ring: mmap %s: %w", path, err)
	}
	return &ring{f: f, data: data, slotCount: slotCount, slotBytes: SlotBytes}, nil
}

// writeSlot copies one env's encoding (planes followed by scalars) into the
// given slot. planes must be ObsPlaneCount*Width*Height floats; scalars must
// be ObsScalarCount floats. Slots live at byte offset HeaderBytes + i*SlotBytes.
func (r *ring) writeSlot(slot int, planes []float32, scalars []float32) error {
	if slot < 0 || slot >= r.slotCount {
		return fmt.Errorf("ring: slot %d out of range [0, %d)", slot, r.slotCount)
	}
	if len(planes) != game.ObsPlaneCount*game.Width*game.Height {
		return fmt.Errorf("ring: obs planes len = %d, want %d", len(planes), game.ObsPlaneCount*game.Width*game.Height)
	}
	if len(scalars) != game.ObsScalarCount {
		return fmt.Errorf("ring: obs scalars len = %d, want %d", len(scalars), game.ObsScalarCount)
	}
	base := HeaderBytes + slot*r.slotBytes
	copy(r.data[base:base+len(planes)*4], floatsToBytes(planes))
	copy(r.data[base+len(planes)*4:base+(len(planes)+len(scalars))*4], floatsToBytes(scalars))
	return nil
}

// readSlot returns a copy of the slot's encoding (planes followed by scalars).
// Copy-out is deliberate: the caller (tests / verification) must not alias the
// live mmap region.
func (r *ring) readSlot(slot int) (planes []float32, scalars []float32, err error) {
	if slot < 0 || slot >= r.slotCount {
		return nil, nil, fmt.Errorf("ring: slot %d out of range [0, %d)", slot, r.slotCount)
	}
	base := HeaderBytes + slot*r.slotBytes
	nb := len(r.data)
	if base+r.slotBytes > nb {
		return nil, nil, fmt.Errorf("ring: slot %d past data end (%d < %d)", slot, nb, base+r.slotBytes)
	}
	planes = make([]float32, game.ObsPlaneCount*game.Width*game.Height)
	scalars = make([]float32, game.ObsScalarCount)
	copy(planes, bytesToFloats(r.data[base:base+len(planes)*4]))
	copy(scalars, bytesToFloats(r.data[base+len(planes)*4:base+(len(planes)+len(scalars))*4]))
	return planes, scalars, nil
}

// flush forces data written into the mmap region to the underlying file.
func (r *ring) flush() error {
	if len(r.data) == 0 {
		return nil
	}
	if err := r.f.Sync(); err != nil {
		return fmt.Errorf("ring: sync: %w", err)
	}
	return nil
}

// close unmaps the region and closes the file.
func (r *ring) close() error {
	if len(r.data) > 0 {
		if err := syscall.Munmap(r.data); err != nil {
			return fmt.Errorf("ring: munmap: %w", err)
		}
		r.data = nil
	}
	if r.f != nil {
		if err := r.f.Close(); err != nil {
			return fmt.Errorf("ring: close: %w", err)
		}
		r.f = nil
	}
	return nil
}

// floatsToBytes encodes float32 values little-endian into a raw byte slice.
func floatsToBytes(f []float32) []byte {
	buf := make([]byte, len(f)*4)
	for i, v := range f {
		binary.LittleEndian.PutUint32(buf[i*4:], math.Float32bits(v))
	}
	return buf
}

// bytesToFloats decodes little-endian float32 values from a raw byte slice.
func bytesToFloats(b []byte) []float32 {
	out := make([]float32, len(b)/4)
	for i := range out {
		out[i] = math.Float32frombits(binary.LittleEndian.Uint32(b[i*4:]))
	}
	return out
}
