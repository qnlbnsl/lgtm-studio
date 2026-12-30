package publish

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/importdestination"
)

// GitHub makes the merge commit of a delivered import. The next delivery starts from it, and the
// machine has to have it before the lead can integrate it.
func TestSecondImportDeliveryAfterAMergeOnGitHub(t *testing.T) {
	t.Parallel()
	for _, method := range []string{"merge", "squash"} {
		t.Run(method, func(t *testing.T) {
			t.Parallel()
			dir, dst := pushFixture(t)
			git := func(args ...string) string { return fixtureGit(t, dir, args...) }
			save := func(name, text string) string {
				t.Helper()
				file := filepath.Join(dir, name)
				if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
					t.Fatal(err)
				}
				git("add", ".")
				git("commit", "-m", name)
				return git("rev-parse", "HEAD")
			}
			git("push", "origin", "main")
			start := git("rev-parse", "HEAD")
			git("switch", "-c", importdestination.Branch)
			first := save(".lgtm/studio.json", "{}")
			path, err := exec.LookPath("git")
			if err != nil {
				t.Fatal(err)
			}
			repo := repository{dir: dir, git: path, env: environment()}
			destination := remote{repo: repo, destination: dst}
			machine := &link.GetPushTokenResponse{MachineCredentials: true}
			if _, err := repo.publishImport(t.Context(), destination, &link.VerifiedImportPush{Repository: "owner/repo", BaseBranch: "main", BaseCommit: start, VerifiedCommit: first}, nil, machine, "machine", ""); err != nil {
				t.Fatal(err)
			}

			// The hosting service merges the pull request in its own copy.
			host := t.TempDir()
			other := func(args ...string) string { return fixtureGit(t, host, args...) }
			other("clone", dst, ".")
			other("config", "user.name", "Host")
			other("config", "user.email", "host@example.test")
			other("switch", "main")
			if method == "merge" {
				other("merge", "--no-ff", "-m", "Merge the import", "origin/"+importdestination.Branch)
			} else {
				other("merge", "--squash", "origin/"+importdestination.Branch)
				other("commit", "-m", "Merge the import")
			}
			other("push", "origin", "main")
			merged := other("rev-parse", "HEAD")

			second := save("design/mockups/home.html", "Home")
			publish := func(tip string) error {
				_, err := repo.publishImport(t.Context(), destination, &link.VerifiedImportPush{Repository: "owner/repo", BaseBranch: "main", BaseCommit: merged, VerifiedCommit: tip, PreviousBasic: first}, nil, machine, "machine", "")
				return err
			}
			if publish(second) == nil {
				t.Fatal("published an import without its base")
			}
			// The owner's branch and files stay as they are.
			git("switch", "main")
			if err := os.WriteFile(filepath.Join(dir, "draft"), []byte("unsaved"), 0o600); err != nil {
				t.Fatal(err)
			}
			refs, status := git("for-each-ref"), git("status", "--porcelain=v1", "-b")
			if err := destination.fetchCommit(t.Context(), merged); err != nil {
				t.Fatal(err)
			}
			if git("for-each-ref") != refs || git("status", "--porcelain=v1", "-b") != status {
				t.Fatal("the fetch changed the owner's checkout")
			}
			if err := destination.fetchCommit(t.Context(), strings.Repeat("0", 39)+"1"); err == nil {
				t.Fatal("reported a commit that the remote does not have")
			}
			if err := os.Remove(filepath.Join(dir, "draft")); err != nil {
				t.Fatal(err)
			}
			git("switch", importdestination.Branch)
			git("merge", "--no-edit", merged)
			if err := publish(save(".lgtm/studio.json", `{"second":true}`)); err != nil {
				t.Fatal("the integrated import was refused", err)
			}
		})
	}
}
