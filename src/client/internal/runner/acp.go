package runner

import (
	"context"
	"os"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// acpSession is a stub of the test writer.
type acpSession struct{}

// sessionChoices is a stub of the test writer.
type sessionChoices struct {
	ModeID   string
	ModelID  string
	EffortID string
}

// openSession is a stub of the test writer.
func openSession(context.Context, *guardProcess, *os.File) (*acpSession, error) {
	return &acpSession{}, nil
}

// configure is a stub of the test writer.
func (*acpSession) configure(context.Context, *linkv1.StartAgent) (sessionChoices, error) {
	return sessionChoices{}, nil
}

// prompt is a stub of the test writer.
func (*acpSession) prompt(context.Context, string, OutputOptions) (<-chan linkv1.TurnOutcome, error) {
	return nil, nil
}

// cancel is a stub of the test writer.
func (*acpSession) cancel(context.Context) error {
	return nil
}
