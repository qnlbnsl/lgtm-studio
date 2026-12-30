package importscope

import (
	"testing"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

func TestNumberOfAgentsWithoutAChoice(t *testing.T) {
	t.Parallel()
	for limit, want := range map[uint32]uint32{0: 1, 1: 1, 3: 3, 4: 4, 798: 4} {
		if got := AgentsOf(&link.Facts{AgentLimit: limit}); got != want {
			t.Errorf("A machine with room for %d agents gives %d, want %d.", limit, got, want)
		}
	}
}
