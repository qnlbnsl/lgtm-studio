package runner

import (
	"context"
	"errors"
)

// guardIdentity is a stub of the test writer for the recovery identity probe.
type guardIdentity struct {
	StartTime    uint64
	BootIdentity string
	GroupID      int
}

// recoverGuard is a stub of the test writer. A nil probe uses native identity.
func recoverGuard(context.Context, string, func(int) (guardIdentity, error)) error {
	return errors.ErrUnsupported
}

// beforeGuardTermination is a stub of the test writer for the supervisor test barrier.
var beforeGuardTermination func(context.Context) error
