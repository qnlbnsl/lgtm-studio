package folders

import (
	"context"
	"sync"
)

// worktreeRepositories gives the worktree operations of one repository their turn, keyed by the
// repository's common Git folder. Git's own locks would refuse one of two operations that run
// together.
var worktreeRepositories = struct {
	sync.Mutex
	turns map[string]*worktreeTurn
}{turns: make(map[string]*worktreeTurn)}

type worktreeTurn struct {
	held  chan struct{}
	users int
}

// LockWorktreeRepository waits for the turn of the repository whose common Git folder is
// commonDir. It returns the function that gives the turn back, or ctx's error.
func LockWorktreeRepository(ctx context.Context, commonDir string) (func(), error) {
	worktreeRepositories.Lock()
	turn := worktreeRepositories.turns[commonDir]
	if turn == nil {
		turn = &worktreeTurn{held: make(chan struct{}, 1)}
		worktreeRepositories.turns[commonDir] = turn
	}
	turn.users++
	worktreeRepositories.Unlock()
	leave := func() {
		worktreeRepositories.Lock()
		turn.users--
		if turn.users == 0 {
			delete(worktreeRepositories.turns, commonDir)
		}
		worktreeRepositories.Unlock()
	}
	select {
	case turn.held <- struct{}{}:
		var once sync.Once
		return func() {
			once.Do(func() {
				<-turn.held
				leave()
			})
		}, nil
	case <-ctx.Done():
		leave()
		return nil, ctx.Err()
	}
}
