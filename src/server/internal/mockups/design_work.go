package mockups

import (
	"context"
	"time"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
)

// A step belongs to one authenticated request. Recompute its scope on each
// pass so a different checkout or revision cannot inherit its answer.
type designWork struct {
	c           caller
	role, start string
}

type designStepResult[K comparable, T any] struct {
	scope designWork
	key   K
	value T
	err   error
}

func outsideDesign[K comparable, T any](ctx context.Context, s *Service, work designWork, step string, key K, run func(context.Context) (T, error), lockFile string) (*T, error) {
	answer, err := link.ToolStep(ctx, step, func(ctx context.Context) (designStepResult[K, T], func()) {
		ctx, cancel := context.WithTimeout(ctx, 4*time.Minute)
		defer cancel()
		if work.start != "" {
			var stop context.CancelFunc
			ctx, stop = s.watchUIStop(ctx, work.c.machine, work.c.agent, work.start)
			defer stop()
		}
		a := designStepResult[K, T]{scope: work, key: key}
		var release func()
		if lockFile != "" {
			release, a.err = s.lockUI(ctx, &uiJob{owner: work.c.place, Path: lockFile})
			if a.err != nil {
				return a, nil
			}
		}
		a.value, a.err = run(ctx)
		// Wait for any owner upload before Link rechecks CanSaveDrawing.
		// Nothing queues between that decision and the guarded write.
		if lockFile != "" && a.err == nil {
			var unlock func()
			unlock, a.err = s.lockUpload(ctx, work.c.place, lockFile)
			if a.err == nil {
				leave := release
				release = func() { unlock(); leave() }
			}
		}
		if ctx.Err() != nil {
			a.err = context.Cause(ctx)
		}
		return a, release
	})
	if err != nil || answer == nil {
		return nil, err
	}
	if answer.scope != work || answer.key != key {
		return nil, errPencilChanged
	}
	return &answer.value, answer.err
}
