// ring_test.go — Story 11 T5/T5a: data-plane ring layout, write/read, bounds.
package main

import (
	"encoding/binary"
	"math"
	"os"
	"path/filepath"
	"testing"
)

func TestSlotLayoutConstants(t *testing.T) {
	// 5 planes * 150x200 + 5 scalars = 150005 floats.
	want := 5*150*200 + 5
	if SlotFloats != want {
		t.Fatalf("SlotFloats = %d, want %d", SlotFloats, want)
	}
	if SlotBytes != want*4 {
		t.Fatalf("SlotBytes = %d, want %d", SlotBytes, want*4)
	}
	// The file size is 24-byte header + slotCount * SlotBytes.
	if got := HeaderBytes + SlotBytes*128; got != 24+128*600020 {
		t.Fatalf("file size = %d, want %d", got, 24+128*600020)
	}
}

func TestRingHeaderBytes(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ring.bin")
	r, err := openRing(path, 2)
	if err != nil {
		t.Fatalf("openRing: %v", err)
	}
	defer r.close()

	// Raw bytes, decoded by the §3a spec — not via ring.readSlot — to pin
	// the exact on-disk layout.
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	if len(raw) != HeaderBytes+2*SlotBytes {
		t.Fatalf("file size = %d, want %d", len(raw), HeaderBytes+2*SlotBytes)
	}
	if string(raw[0:8]) != "CNZ-PDR1" {
		t.Fatalf("magic = %q, want CNZ-PDR1", string(raw[0:8]))
	}
	if got := binary.LittleEndian.Uint32(raw[8:12]); got != 1 {
		t.Fatalf("version = %d, want 1", got)
	}
	if got := binary.LittleEndian.Uint32(raw[12:16]); got != 2 {
		t.Fatalf("slot_count = %d, want 2", got)
	}
	if got := binary.LittleEndian.Uint64(raw[16:24]); got != 600020 {
		t.Fatalf("slot_size_bytes = %d, want 600020", got)
	}
}

// TestDataPlaneReaderContract pins the same layout the Python-side reader
// (ml/protocol.py DataPlaneReader — the reference) assumes: header at 0, slots
// at 24 + i*slot_size, float32 LE, planes channel-major C-order, scalars after
// the planes. It re-derives each slot from the raw file exactly as the
// reference reader does (same offsets, same endianness, same slicing).
func TestDataPlaneReaderContract(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ring.bin")
	r, err := openRing(path, 4)
	if err != nil {
		t.Fatalf("openRing: %v", err)
	}
	defer r.close()

	const planesLen = 5 * 150 * 200
	// Known fill: every plane value == its channel; every scalar == its index.
	planes := make([]float32, planesLen)
	scalars := make([]float32, 5)
	for i := 0; i < planesLen; i++ {
		planes[i] = float32(i / (150 * 200))
	}
	for i := 0; i < 5; i++ {
		scalars[i] = float32(i)
	}
	if err := r.writeSlot(2, planes, scalars); err != nil {
		t.Fatalf("writeSlot: %v", err)
	}

	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	const headerBytes = 24
	const slotSize = 600020

	// Header contract.
	if string(raw[0:8]) != "CNZ-PDR1" {
		t.Fatalf("magic = %q", string(raw[0:8]))
	}
	if binary.LittleEndian.Uint32(raw[8:12]) != 1 {
		t.Fatal("version != 1")
	}
	if binary.LittleEndian.Uint32(raw[12:16]) != 4 {
		t.Fatal("slot_count != 4")
	}
	if binary.LittleEndian.Uint64(raw[16:24]) != slotSize {
		t.Fatal("slot_size != 600020")
	}

	// Slot contract: byte offset = 24 + slot*600020; LE float32 decode;
	// planes = floats[0 : C*H*W], scalars = floats[C*H*W : C*H*W+5].
	const planesFloats = 5 * 150 * 200
	for slot := 0; slot < 4; slot++ {
		offset := headerBytes + slot*slotSize
		block := raw[offset : offset+slotSize]
		// Re-decode exactly as the Python reader does: every 4 bytes are one
		// LE float32, planes reshaped channel-major, scalars after the planes.
		floats := make([]float32, slotSize/4)
		for i := range floats {
			floats[i] = math.Float32frombits(binary.LittleEndian.Uint32(block[i*4:]))
		}
		gotPlanes := floats[:planesFloats]
		gotScalars := floats[planesFloats : planesFloats+5]
		if slot == 2 {
			for i := range gotPlanes {
				if gotPlanes[i] != planes[i] {
					t.Fatalf("slot 2 plane[%d] = %v, want %v", i, gotPlanes[i], planes[i])
				}
			}
			for i := range gotScalars {
				if gotScalars[i] != scalars[i] {
					t.Fatalf("slot 2 scalar[%d] = %v, want %v", i, gotScalars[i], scalars[i])
				}
			}
		} else {
			// Unwritten slots: file content is zero-filled (O_TRUNC).
			for i, v := range gotPlanes {
				if v != 0 {
					t.Fatalf("slot %d plane[%d] = %v, want 0 (unwritten)", slot, i, v)
				}
			}
			for i, v := range gotScalars {
				if v != 0 {
					t.Fatalf("slot %d scalar[%d] = %v, want 0 (unwritten)", slot, i, v)
				}
			}
		}
	}
}

func TestRingExistingFileMismatch(t *testing.T) {
	dir := t.TempDir()

	// Pre-create a file with a valid header but the wrong slot_count.
	badCount := filepath.Join(dir, "bad-count.bin")
	header := make([]byte, 24)
	copy(header[0:8], "CNZ-PDR1")
	binary.LittleEndian.PutUint32(header[8:12], 1)
	binary.LittleEndian.PutUint32(header[12:16], 5) // wrong: we will ask for 2
	binary.LittleEndian.PutUint64(header[16:24], 600020)
	if err := os.WriteFile(badCount, append(header, make([]byte, 24+5*600020-24)...), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	if _, err := openRing(badCount, 2); err == nil {
		t.Fatal("openRing with mismatched slot_count: want error")
	}

	// Pre-create a file with a bad magic.
	badMagic := filepath.Join(dir, "bad-magic.bin")
	header2 := make([]byte, 24)
	copy(header2[0:8], "XXXXXXXX")
	binary.LittleEndian.PutUint32(header2[8:12], 1)
	binary.LittleEndian.PutUint32(header2[12:16], 2)
	binary.LittleEndian.PutUint64(header2[16:24], 600020)
	if err := os.WriteFile(badMagic, append(header2, make([]byte, 5*600020)...), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	if _, err := openRing(badMagic, 2); err == nil {
		t.Fatal("openRing with bad magic: want error")
	}

	// Pre-create a file with mismatched slot_size.
	badSize := filepath.Join(dir, "bad-size.bin")
	header3 := make([]byte, 24)
	copy(header3[0:8], "CNZ-PDR1")
	binary.LittleEndian.PutUint32(header3[8:12], 1)
	binary.LittleEndian.PutUint32(header3[12:16], 2)
	binary.LittleEndian.PutUint64(header3[16:24], 600021) // wrong
	if err := os.WriteFile(badSize, append(header3, make([]byte, 2*600021)...), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	if _, err := openRing(badSize, 2); err == nil {
		t.Fatal("openRing with mismatched slot_size: want error")
	}

	// And a valid file opens fine.
	good := filepath.Join(dir, "good.bin")
	header4 := make([]byte, 24)
	copy(header4[0:8], "CNZ-PDR1")
	binary.LittleEndian.PutUint32(header4[8:12], 1)
	binary.LittleEndian.PutUint32(header4[12:16], 2)
	binary.LittleEndian.PutUint64(header4[16:24], 600020)
	if err := os.WriteFile(good, append(header4, make([]byte, 2*600020)...), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	r, err := openRing(good, 2)
	if err != nil {
		t.Fatalf("openRing(valid existing): %v", err)
	}
	r.close()
}

func TestRingWriteRead(t *testing.T) {
	r, err := openRing(filepath.Join(t.TempDir(), "ring.bin"), 8)
	if err != nil {
		t.Fatalf("openRing: %v", err)
	}
	defer r.close()

	planes := make([]float32, 5*150*200)
	scalars := make([]float32, 5)
	for i := range planes {
		planes[i] = float32(i) / 1000
	}
	for i := range scalars {
		scalars[i] = float32(i+1) * 0.5
	}
	if err := r.writeSlot(3, planes, scalars); err != nil {
		t.Fatalf("writeSlot: %v", err)
	}
	// A second slot is independent: write a different slot and confirm the first is untouched.
	otherPlanes := make([]float32, 5*150*200)
	for i := range otherPlanes {
		otherPlanes[i] = -1.0
	}
	if err := r.writeSlot(0, otherPlanes, scalars); err != nil {
		t.Fatalf("writeSlot slot 0: %v", err)
	}
	gotP2, _, err := r.readSlot(0)
	if err != nil {
		t.Fatalf("readSlot slot 0: %v", err)
	}
	if gotP2[0] != -1.0 {
		t.Fatalf("slot 0 planes[0] = %v, want -1", gotP2[0])
	}

	gotP, gotS, err := r.readSlot(3)
	if err != nil {
		t.Fatalf("readSlot: %v", err)
	}
	if len(gotP) != len(planes) || len(gotS) != 5 {
		t.Fatalf("readSlot lens = %d/%d, want %d/5", len(gotP), len(gotS), len(planes))
	}
	for i := range gotP {
		if math.Abs(float64(gotP[i]-planes[i])) > 1e-6 {
			t.Fatalf("plane[%d] = %v, want %v", i, gotP[i], planes[i])
		}
	}
	for i := range gotS {
		if math.Abs(float64(gotS[i]-scalars[i])) > 1e-6 {
			t.Fatalf("scalar[%d] = %v, want %v", i, gotS[i], scalars[i])
		}
	}
}

func TestRingBounds(t *testing.T) {
	r, err := openRing(filepath.Join(t.TempDir(), "ring.bin"), 2)
	if err != nil {
		t.Fatalf("openRing: %v", err)
	}
	defer r.close()
	planes := make([]float32, 5*150*200)
	scalars := make([]float32, 5)
	if err := r.writeSlot(2, planes, scalars); err == nil {
		t.Fatal("writeSlot out of range: want error")
	}
	if err := r.writeSlot(-1, planes, scalars); err == nil {
		t.Fatal("writeSlot negative: want error")
	}
	if _, _, err := r.readSlot(2); err == nil {
		t.Fatal("readSlot out of range: want error")
	}
	if err := r.writeSlot(0, make([]float32, 3), scalars); err == nil {
		t.Fatal("writeSlot mismatched plane length: want error")
	}
	if err := r.writeSlot(0, planes, make([]float32, 4)); err == nil {
		t.Fatal("writeSlot mismatched scalars length: want error")
	}
}

func TestRingRejectsBadSlotCount(t *testing.T) {
	if _, err := openRing(filepath.Join(t.TempDir(), "ring.bin"), 0); err == nil {
		t.Fatal("openRing(0): want error")
	}
}
