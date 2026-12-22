package testruns

import (
	"testing"

	"google.golang.org/protobuf/proto"
)

func TestWorkerBudgetTracksAvailableMemory(t *testing.T) {
	t.Parallel()
	r := runner{Slots: 16, Processors: 24, MemoryBytes: 32 << 30}
	suite := Suite{Kind: "playwright"}
	for _, tc := range []struct {
		used *uint32
		cost uint64
		want uint32
	}{
		{nil, 1 << 30, 2},
		{proto.Uint32(15), 0, 2},
		{proto.Uint32(15), 1 << 30, 12},
		{proto.Uint32(80), 1 << 30, 3},
		{proto.Uint32(90), 2 << 30, 0},
		{proto.Uint32(99), 1 << 30, 0},
	} {
		if got := r.parallelism(suite, tc.used, tc.cost); got != tc.want {
			t.Errorf("Cost %d and load %v returned %d slots, want %d", tc.cost, tc.used, got, tc.want)
		}
	}
	r.Slots = 1
	if got := r.parallelism(suite, proto.Uint32(10), 1<<30); got != 1 {
		t.Fatalf("Overrode the configured slot limit: %d", got)
	}
}
