// ring.go — Story 11 T5: the data plane (memory-mapped ring of float32 slots).
//
// Layout (per STORY_11_PROTOCOL.md §3, mmap variant):
//
//	file size  = slotCount * slotBytes   (pure data; no header)
//	slot i     = byte offset i * slotBytes
//	slotFloats = ObsPlaneCount*Width*Height + ObsScalarCount
//	            = 5*150*200 + 5 = 150005 floats = 600020 bytes
//
// Each slot holds ONE env's encoding: planes (channel-major, row-major within
// a plane) followed by scalars — exactly the Observation layout. obs_batch_ready
// carries slot_base + count + slot_bytes; the trainer maps the file read-only
// and reads slots [slot_base, slot_base+count).
//
// The ring is double-buffered: with `batch` envs per batch, the capacity is
// 2*batch and the slot base passed to the trainer alternates 0 / batch, so a
// batch can be written while the trainer is still reading the previous batch.
package main

import (
	"encoding/binary"
	"fmt"
	"math"
	"os"
	"syscall"

	"citiesandzombies/game"
)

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
// maps it read-write. An existing file with the wrong size is truncated to
// the required size (the file is a private scratch buffer, not a checkpoint).
func openRing(path string, slotCount int) (*ring, error) {
	if slotCount < 1 {
		return nil, fmt.Errorf("ring: slotCount must be >= 1 (got %d)", slotCount)
	}
	if SlotBytes != SlotFloats*4 {
		return nil, fmt.Errorf("ring: inconsistent layout constants (%d vs %d)", SlotBytes, SlotFloats*4)
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("ring: open %s: %w", path, err)
	}
	size := int64(slotCount) * int64(SlotBytes)
	if err := f.Truncate(size); err != nil {
		f.Close()
		return nil, fmt.Errorf("ring: resize %s: %w", path, err)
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
// be ObsScalarCount floats.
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
	base := slot * r.slotBytes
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
	base := slot * r.slotBytes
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
