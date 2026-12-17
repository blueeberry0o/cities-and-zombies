// ring_test.go — Story 11 T5: data-plane ring layout, write/read, bounds.
package main

import (
	"math"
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
	// The file size is slotCount * SlotBytes, with no header.
	if got := SlotBytes * 2 * 64; got != 2*64*600020 {
		t.Fatalf("file size = %d, want %d", got, 2*64*600020)
	}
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
