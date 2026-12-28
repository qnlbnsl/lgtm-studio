package contracts_test

import (
	"testing"

	_ "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

func TestContractDescriptions(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"common", "token-reply", "events", "commands", "folders", "join", "open", "link-stage-2", "link-architecture"} {
		t.Run(name, func(t *testing.T) { matchDescription(t, "testdata/golden/"+name+".txt") })
	}
}
