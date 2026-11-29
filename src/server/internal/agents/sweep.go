package agents

import (
	"context"
	"time"
)

// Sweep is a test writer stub.
func (*Service) Sweep(context.Context, time.Time) error { return nil }

// RunSweep is a test writer stub.
func (*Service) RunSweep(ctx context.Context, _ func(error)) { <-ctx.Done() }
