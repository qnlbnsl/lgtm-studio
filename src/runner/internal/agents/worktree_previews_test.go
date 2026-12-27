//go:build !windows

package agents

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/previews"
)

// watchedPreviews looks at the folder and the process at the moment when the removal may begin.
type watchedPreviews struct {
	*previews.Runner
	left func()
}

func (w watchedPreviews) Leave(ctx context.Context, folder string) (func(), error) {
	done, err := w.Runner.Leave(ctx, folder)
	w.left()
	return done, err
}

// Issue 2724: a worktree is removed only after the preview in it ended. A worktree that stays keeps its preview.
func TestRemovedWorktreeStopsItsPreview(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name  string
		dirty bool
	}{{"clean", false}, {"with work", true}} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			f := newWorktreeFixture(t)
			path := f.worktreeOf(t, "team", "lgtm/team-aaaaaa")
			if test.dirty {
				if err := os.WriteFile(filepath.Join(path, "notes.txt"), []byte("draft"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			runner, err := previews.New(previews.Options{Scripted: true, StateDir: t.TempDir(), Env: os.Environ()})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(runner.Shutdown)
			// The shell writes its process number outside the worktree and becomes the preview.
			record := filepath.Join(t.TempDir(), "pid")
			outcome := runner.Run(&linkv1.RunPreview{
				PreviewId: "0190a1b2-c3d4-7e5f-8a9b-000000000001", CheckoutPath: path, Port: 1,
				Command:      "echo $$ > '" + record + ".new' && mv '" + record + ".new' '" + record + "' && exec sleep 300",
				FolderTarget: &linkv1.FolderTarget{Kind: linkv1.FolderTargetKind_FOLDER_TARGET_KIND_WORKTREE},
			}, func(context.Context, *linkv1.Event) (uint64, error) { return 1, nil })
			if outcome != linkv1.CommandOutcome_COMMAND_OUTCOME_DONE {
				t.Fatalf("The preview's start returned %v.", outcome)
			}
			var pid int
			for deadline := time.Now().Add(10 * time.Second); pid == 0; time.Sleep(10 * time.Millisecond) {
				if time.Now().After(deadline) {
					t.Fatal("The preview did not record its process.")
				}
				data, _ := os.ReadFile(record)
				pid, _ = strconv.Atoi(strings.TrimSpace(string(data)))
			}
			alive := func() bool { return !errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) }

			checked := false
			removed := removeWorktree(watchedPreviews{runner, func() {
				checked = true
				requireFolder(t, path, true)
				if alive() {
					t.Error("The removal began while the preview ran.")
				}
			}}, f.workspace, "team", path)
			if removed == test.dirty || checked == test.dirty || alive() != test.dirty {
				t.Fatalf("removed %v, stopped its preview first %v, preview alive %v", removed, checked, alive())
			}
			requireFolder(t, path, test.dirty)
		})
	}
}
