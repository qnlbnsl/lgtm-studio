package agents

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/folders"
	"golang.org/x/sys/unix"
)

// TestReleaseAfterRestartRequiresTheStartsGitIdentity is issue 1783: a client that rebuilds a start
// from its guard journal after a restart reports the first commit of the unborn checkout only when
// the checkout still has the Git identity that the start saw. A changed device number alone does
// not refuse after a restart of the machine, and still refuses without one.
func TestReleaseAfterRestartRequiresTheStartsGitIdentity(t *testing.T) {
	t.Parallel()
	boot, err := nativeGuardBoot()
	if err != nil {
		t.Fatal("could not read the boot of the machine")
	}
	cases := []struct {
		name string
		// change changes the checkout or the record after the start, before the release.
		change func(t *testing.T, g releaseGit, record *guardJournal)
		// refused says that the release must report no first commit.
		refused bool
	}{
		{name: "unchanged", change: func(*testing.T, releaseGit, *guardJournal) {}},
		{name: "another Git folder swapped in", refused: true, change: func(t *testing.T, g releaseGit, _ *guardJournal) {
			other := g.repo(t, "other")
			g.commit(t, other, "first commit of another repository")
			parked := filepath.Join(g.base, "parked")
			for _, move := range [][2]string{
				{filepath.Join(g.root, ".git"), parked}, {filepath.Join(other, ".git"), filepath.Join(g.root, ".git")},
				{parked, filepath.Join(other, ".git")},
			} {
				if os.Rename(move[0], move[1]) != nil {
					t.Fatal("could not swap the Git folders")
				}
			}
		}},
		{name: "a record without the start's identity", refused: true, change: func(_ *testing.T, _ releaseGit, record *guardJournal) {
			record.GitIdentity = nil
		}},
		{name: "device numbers changed by a restart of the machine", change: func(_ *testing.T, _ releaseGit, record *guardJournal) {
			record.CheckoutBoot = "an earlier boot"
			record.Device++
			record.GitIdentity.Marker.Device++
			record.GitIdentity.Git.Device++
			record.GitIdentity.Common.Device++
		}},
		{name: "a device number changed without a restart", refused: true, change: func(_ *testing.T, _ releaseGit, record *guardJournal) {
			record.GitIdentity.Git.Device++
		}},
		{name: "an inode changed with a restart of the machine", refused: true, change: func(_ *testing.T, _ releaseGit, record *guardJournal) {
			record.CheckoutBoot = "an earlier boot"
			record.GitIdentity.Git.Inode++
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			g := newReleaseGit(t)
			held, reason, _ := folders.OpenAttached(t.Context(), g.root, attachedTarget(nil))
			if held == nil || !held.Unborn {
				t.Fatalf("the unborn checkout did not open: %v", reason)
			}
			var stat unix.Stat_t
			if unix.Fstat(int(held.Dir.Fd()), &stat) != nil {
				t.Fatal("could not read the checkout's folder")
			}
			// The record goes through the journal, as a restarted client reads it.
			path := filepath.Join(t.TempDir(), "start.json")
			if writeGuardJournal(path, guardJournal{
				AgentID: "agent", StartID: "start", Phase: guardCleanupPending, CheckoutPath: held.Path,
				Device: uint64(stat.Dev), Inode: stat.Ino, Unborn: true, GitIdentity: held.GitIdentity(), CheckoutBoot: boot,
			}) != nil {
				t.Fatal("could not write the journal")
			}
			_ = held.Dir.Close()
			record, err := readGuardJournal(path)
			if err != nil || record.GitIdentity == nil {
				t.Fatalf("the journal lost the start's Git identity: %v", err)
			}
			first := g.commit(t, g.root, "first commit after the start")
			c.change(t, g, &record)

			r := &Runner{}
			got := r.firstCommit(t.Context(), record, nil)
			reopened := reopenCheckout(record)
			var again *string
			if reopened != nil {
				again = reopened.FirstCommitAtRelease(t.Context())
				_ = reopened.Dir.Close()
			}
			for source, commit := range map[string]*string{"the release from the record": got, "the reopened checkout": again} {
				switch {
				case c.refused && commit != nil:
					t.Errorf("%s reported the first commit %s", source, *commit)
				case !c.refused && (commit == nil || *commit != first):
					t.Errorf("%s reported %v, want the first commit %s", source, commit, first)
				}
			}
		})
	}
}

type releaseGit struct {
	base, root string
}

func newReleaseGit(t *testing.T) releaseGit {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal("could not resolve the test folder")
	}
	g := releaseGit{base: base}
	g.root = g.repo(t, "checkout")
	return g
}

func (g releaseGit) repo(t *testing.T, name string) string {
	t.Helper()
	dir := filepath.Join(g.base, name)
	if os.Mkdir(dir, 0o700) != nil {
		t.Fatal("could not make the checkout folder")
	}
	g.git(t, dir, "init", "--quiet", "--template=", "--initial-branch=main")
	return dir
}

func (g releaseGit) commit(t *testing.T, dir, message string) string {
	t.Helper()
	g.git(t, dir, "commit", "--quiet", "--allow-empty", "--no-gpg-sign", "-m", message)
	return g.git(t, dir, "rev-parse", "HEAD")
}

func (g releaseGit) git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "git", args...)
	cmd.Dir = dir
	cmd.Env = []string{
		"PATH=" + os.Getenv("PATH"), "HOME=" + g.base, "XDG_CONFIG_HOME=" + g.base, "GIT_CONFIG_NOSYSTEM=1",
		"GIT_CONFIG_GLOBAL=" + os.DevNull, "GIT_CONFIG_SYSTEM=" + os.DevNull,
		"GIT_AUTHOR_NAME=Fixture", "GIT_AUTHOR_EMAIL=fixture@example.invalid",
		"GIT_COMMITTER_NAME=Fixture", "GIT_COMMITTER_EMAIL=fixture@example.invalid",
	}
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("the fixture Git command %q failed: %v", args, err)
	}
	return strings.TrimSpace(string(out))
}
