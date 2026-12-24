package testruns

import (
	"testing"

	"google.golang.org/protobuf/proto"
)

func TestWorkerBudgetTracksAvailableMemory(t *testing.T) {
	t.Parallel()
	const gib = 1 << 30
	for _, tc := range []struct {
		kind       string
		processors uint32
		memory     uint64
		used       *uint32
		cost       uint64
		want       uint32
	}{
		{"playwright", 24, 32 * gib, nil, gib, 2},
		{"playwright", 24, 32 * gib, proto.Uint32(15), 0, 6},
		{"playwright", 24, 32 * gib, proto.Uint32(15), gib, 12},
		{"playwright", 24, 32 * gib, proto.Uint32(80), gib, 3},
		{"playwright", 24, 32 * gib, proto.Uint32(90), 2 * gib, 0},
		{"playwright", 24, 32 * gib, proto.Uint32(99), gib, 0},
		{"command", 78, 204 * gib, proto.Uint32(66), 0, 19},
		{"command", 24, 32 * gib, nil, 0, 2},
		{"command", 24, 32 * gib, proto.Uint32(15), 0, 6},
		// The largest process of a command does not measure its whole pool.
		{"command", 24, 32 * gib, proto.Uint32(75), 50 << 20, 2},
		{"command", 24, 16 * gib, proto.Uint32(75), 0, 1},
		{"command", 24, 16 * gib, proto.Uint32(80), 0, 0},
		{"command", 4, 32 * gib, proto.Uint32(10), 0, 1},
		{"command", 2, 32 * gib, nil, 0, 1},
		{"go", 24, 32 * gib, nil, 0, 16},
	} {
		r := runner{Slots: 100, Processors: tc.processors, MemoryBytes: tc.memory}
		if tc.kind == "go" {
			r.Slots = 16
		}
		suite := Suite{Kind: tc.kind}
		if got := r.parallelism(suite, tc.used, tc.cost); got != tc.want {
			t.Errorf("%s on %d processors with %d GiB, load %v and cost %d returned %d workers, want %d",
				tc.kind, tc.processors, tc.memory/gib, tc.used, tc.cost, got, tc.want)
		}
		r.Slots = 1
		if got := r.parallelism(suite, tc.used, tc.cost); got > 1 {
			t.Errorf("%s overrode the configured slot limit: %d", tc.kind, got)
		}
	}
}
