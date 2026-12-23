package folders

import (
	"os"
	"path/filepath"
	"testing"
)

// The tests of this file hold issue 1885: a checkout without refs/remotes/origin/HEAD takes the
// remote's own default branch as its main branch, not the branch that is checked out.

// remoteHeadFixture makes a bare repository whose HEAD names dev, with the branches main and dev,
// and a checkout on the working branch sprint-0 without refs/remotes/origin/HEAD. Its origin is an
// HTTPS link that the client's own Git settings send to the bare repository.
func remoteHeadFixture(t *testing.T, f checkoutFixture) (checkout, link string) {
	t.Helper()
	remote := filepath.Join(f.base, "remote.git")
	makeCheckoutDir(t, remote)
	f.gitCommand(t, remote, "init", "--quiet", "--bare", "--template=", "--initial-branch=main")
	source := f.repo(t, "source", "main")
	f.commit(t, source, "first")
	f.gitCommand(t, source, "branch", "dev")
	f.gitCommand(t, source, "push", "--quiet", remote, "main", "dev")
	f.gitCommand(t, remote, "symbolic-ref", "HEAD", "refs/heads/dev")

	checkout = f.repo(t, "checkout", "sprint-0")
	f.commit(t, checkout, "work")
	link = "https://example.invalid/team/remote.git"
	f.gitCommand(t, checkout, "config", "--local", "remote.origin.url", link)
	// The client's own Git settings live in the home folder that the fixture set for the test.
	writeCheckoutFile(t, filepath.Join(f.home, ".gitconfig"),
		[]byte("[url \""+remote+"\"]\n\tinsteadOf = "+link+"\n"), 0o600)
	return checkout, link
}

func TestInspectFolderMainBranchFromRemote(t *testing.T) {
	// Serial. This case changes the process environment.
	t.Run("the remote's default branch wins over the checked-out branch", func(t *testing.T) {
		// Serial. This case changes the process environment.
		f := newCheckoutFixture(t)
		useCheckoutHome(t, f)
		checkout, _ := remoteHeadFixture(t, f)
		facts, refusal := Inspect(t.Context(), checkout, f.home)
		if refusal != folderOK || facts == nil {
			t.Fatalf("got refusal %s, want facts", refusal)
		}
		if facts.GetMainBranch() != "dev" || facts.GetCheckedOutBranch() != "sprint-0" {
			t.Errorf("got main branch %q and checked-out branch %q, want dev and sprint-0",
				facts.GetMainBranch(), facts.GetCheckedOutBranch())
		}
	})

	t.Run("the locally known remote head wins over the remote", func(t *testing.T) {
		// Serial. This case changes the process environment.
		f := newCheckoutFixture(t)
		useCheckoutHome(t, f)
		checkout, _ := remoteHeadFixture(t, f)
		f.gitCommand(t, checkout, "update-ref", "refs/remotes/origin/main", "HEAD")
		f.gitCommand(t, checkout, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main")
		facts, refusal := Inspect(t.Context(), checkout, f.home)
		if refusal != folderOK || facts.GetMainBranch() != "main" {
			t.Errorf("got refusal %s and main branch %q, want main", refusal, facts.GetMainBranch())
		}
	})

	t.Run("an unreachable remote leaves the checked-out branch", func(t *testing.T) {
		// Serial. This case changes the process environment.
		f := newCheckoutFixture(t)
		useCheckoutHome(t, f)
		checkout, _ := remoteHeadFixture(t, f)
		if err := os.RemoveAll(filepath.Join(f.base, "remote.git")); err != nil {
			t.Fatal(err)
		}
		facts, refusal := Inspect(t.Context(), checkout, f.home)
		if refusal != folderOK || facts.GetMainBranch() != "sprint-0" {
			t.Errorf("got refusal %s and main branch %q, want sprint-0", refusal, facts.GetMainBranch())
		}
	})

	t.Run("a withheld origin is not asked", func(t *testing.T) {
		// Serial. This case changes the process environment.
		f := newCheckoutFixture(t)
		useCheckoutHome(t, f)
		checkout, _ := remoteHeadFixture(t, f)
		// The same bare repository behind an account-relative link, which the facts withhold.
		home := "fixture-user@example.invalid:~/remote.git"
		f.gitCommand(t, checkout, "config", "--local", "remote.origin.url", home)
		writeCheckoutFile(t, filepath.Join(f.home, ".gitconfig"),
			[]byte("[url \""+filepath.Join(f.base, "remote.git")+"\"]\n\tinsteadOf = "+home+"\n"), 0o600)
		facts, refusal := Inspect(t.Context(), checkout, f.home)
		if refusal != folderOK || facts.GetMainBranch() != "sprint-0" || !facts.GetRemoteOmitted() {
			t.Errorf("got refusal %s, main branch %q and withheld origin %t, want sprint-0 and a withheld origin",
				refusal, facts.GetMainBranch(), facts.GetRemoteOmitted())
		}
	})
}
