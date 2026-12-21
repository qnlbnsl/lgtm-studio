package terminal

import (
	"bytes"
	"testing"
)

// TestRingKeepsTheLastBytesWithOffsets checks the rule "Output has offsets": output is counted
// from 0, the ring keeps the last bytes, and an offset that is gone starts at the oldest kept byte.
func TestRingKeepsTheLastBytesWithOffsets(t *testing.T) {
	t.Parallel()
	ring := NewRing(8)
	ring.Write([]byte("abcde"))
	if start, data := ring.Since(0, -1); start != 0 || string(data) != "abcde" {
		t.Fatalf("Since(0) = %d %q, want 0 abcde", start, data)
	}
	ring.Write([]byte("fghij"))
	if ring.Next() != 10 || ring.Oldest() != 2 {
		t.Fatalf("next %d oldest %d, want 10 and 2", ring.Next(), ring.Oldest())
	}
	if start, data := ring.Since(0, -1); start != 2 || string(data) != "cdefghij" {
		t.Fatalf("Since(0) after the wrap = %d %q, want 2 cdefghij", start, data)
	}
	if start, data := ring.Since(7, 2); start != 7 || string(data) != "hi" {
		t.Fatalf("Since(7, 2) = %d %q, want 7 hi", start, data)
	}
	if start, data := ring.Since(40, -1); start != 10 || len(data) != 0 {
		t.Fatalf("Since(40) = %d %q, want 10 and nothing", start, data)
	}
	// A write larger than the ring keeps its end.
	ring.Write(bytes.Repeat([]byte("x"), 20))
	ring.Write([]byte("yz"))
	if start, data := ring.Since(0, -1); start != 24 || string(data) != "xxxxxxyz" {
		t.Fatalf("Since(0) after a long write = %d %q, want 24 xxxxxxyz", start, data)
	}
}
