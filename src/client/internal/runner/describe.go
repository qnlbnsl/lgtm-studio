package runner

import (
	"context"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// describer is a stub of the test writer.
type describer struct {
	stateDir string
	helper   string
	env      []string
	filter   OutputFilter
	resolve  func(context.Context, bool) (adapterLaunch, error)
	start    func(context.Context, guardSpec) (*guardProcess, error)
}

// Describe is a stub of the test writer.
func (*describer) Describe(context.Context, string, *linkv1.DescribeHarness) (*linkv1.HarnessDescribed, error) {
	return nil, nil
}
