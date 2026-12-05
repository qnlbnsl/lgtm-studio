package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/qnlbnsl/lgtm-studio/src/client/internal/config"
	"github.com/qnlbnsl/lgtm-studio/src/client/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/client/internal/state"
)

// joinCheckInterval is how often a client that waits for its join looks at the state folder.
var joinCheckInterval = 2 * time.Second

// WaitForJoin returns true once the state folder holds a saved identity and no other process holds
// the folder, so that Run can start. It returns false when ctx ends first. While the identity is
// missing it never takes the folder's lock, so lgtm-client join can take it, and it logs one line
// for the whole wait. The service of a machine that the installer from the server set up starts the
// client this way before step 2 of "Add machine" has joined it (issue 1661).
func WaitForJoin(ctx context.Context, opts Options) bool {
	opts = withDefaults(opts)
	dir := opts.StateDir
	if dir == "" {
		var err error
		if dir, err = config.StateDir(opts.Getenv); err != nil {
			// Run names the missing setting.
			return true
		}
	}
	identity := filepath.Join(dir, state.IdentityFile)
	logged := false
	for {
		if _, err := os.Lstat(identity); err == nil {
			folder, err := state.Open(dir)
			if err == nil {
				if folder.Close() == nil {
					return true
				}
			} else if !errors.Is(err, state.ErrFolderLocked) {
				// Run reports a folder it cannot use.
				return true
			}
		} else if !logged {
			newOutgoingLogger(opts.Stderr, link.NewOutgoingFilter()).Info("client_waiting_for_join",
				"message", "No saved enrollment yet. The client starts once lgtm-client join has enrolled this machine.")
			logged = true
		}
		timer := time.NewTimer(joinCheckInterval)
		select {
		case <-ctx.Done():
			timer.Stop()
			return false
		case <-timer.C:
		}
	}
}
