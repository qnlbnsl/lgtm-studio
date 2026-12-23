package testruns

import (
	"testing"

	"google.golang.org/protobuf/proto"
)

func TestWorkerBudgetTracksAvailableMemory(t *testing.T) {
	t.Parallel()
	r := runner{Slots: 16, Processors: 24, MemoryBytes: 32 << 30}
	for _, tc := range []struct {
		kind string
		used *uint32
		cost uint64
		want uint32
	}{
		{"playwright", nil, 1 << 30, 2},
		{"playwright", proto.Uint32(15), 0, 6},
		{"playwright", proto.Uint32(75), 0, 3},
		{"playwright", proto.Uint32(15), 1 << 30, 12},
		{"playwright", proto.Uint32(80), 1 << 30, 3},
		{"playwright", proto.Uint32(90), 2 << 30, 0},
		{"playwright", proto.Uint32(99), 1 << 30, 0},
		{"command", nil, 1 << 30, 2},
		{"command", proto.Uint32(15), 0, 6},
		{"command", proto.Uint32(15), 1 << 30, 6},
		{"command", proto.Uint32(80), 1 << 30, 3},
	} {
		if got := r.parallelism(Suite{Kind: tc.kind}, tc.used, tc.cost); got != tc.want {
			t.Errorf("Kind %s, cost %d and load %v returned %d slots, want %d", tc.kind, tc.cost, tc.used, got, tc.want)
		}
	}
	r.Slots = 1
	if got := r.parallelism(Suite{Kind: "playwright"}, proto.Uint32(10), 1<<30); got != 1 {
		t.Fatalf("Overrode the configured slot limit: %d", got)
	}
}
