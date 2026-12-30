package mockups

import (
	"context"
	"errors"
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
	value *T
	err   error
}

func (s *Service) designContext(ctx context.Context, work designWork) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithTimeout(ctx, 4*time.Minute)
	if work.start == "" {
		return ctx, cancel
	}
	ctx, stop := s.watchUIStop(ctx, work.c.machine, work.c.agent, work.start)
	return ctx, func() { stop(); cancel() }
}

func outsideDesign[K comparable, T any](ctx context.Context, s *Service, work designWork, step string, key K, run func(context.Context) (T, error), lockFile string) (*T, error) {
	return outsideDesignWithCleanup(ctx, s, work, step, key, run, lockFile, nil)
}

// Cleanup sees the same result as the permission recheck, even if that pass
// refuses the request or the client leaves before it runs.
func outsideDesignWithCleanup[K comparable, T any](ctx context.Context, s *Service, work designWork, step string, key K, run func(context.Context) (T, error), lockFile string, cleanup func(*T)) (*T, error) {
	answer, err := link.ToolStep(ctx, step, func(ctx context.Context) (designStepResult[K, T], func()) {
		ctx, cancel := s.designContext(ctx, work)
		defer cancel()
		a := designStepResult[K, T]{scope: work, key: key, value: new(T)}
		var release func()
		if lockFile != "" {
			release, a.err = s.lockUI(ctx, &uiJob{owner: work.c.place, Path: lockFile})
			if a.err != nil {
				if errors.Is(a.err, context.DeadlineExceeded) {
					a.err = errors.New("The save timed out while another job was using the drawing. No changes were saved. Try again when that job finishes.")
				}
				return a, nil
			}
		}
		*a.value, a.err = run(ctx)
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
		if cleanup != nil {
			leave := release
			release = func() {
				if leave != nil {
					leave()
				}
				cleanup(a.value)
			}
		}
		return a, release
	})
	if err != nil || answer == nil {
		return nil, err
	}
	if answer.scope != work || answer.key != key {
		return nil, errPencilChanged
	}
	if lockFile != "" && errors.Is(answer.err, context.DeadlineExceeded) {
		return nil, errors.New("The edit timed out before Studio could save the drawing. Wait for any running drawing job to finish, then try again.")
	}
	return answer.value, answer.err
}
