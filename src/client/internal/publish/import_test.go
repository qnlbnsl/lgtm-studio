package publish

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/qnlbnsl/lgtm-studio/src/client/internal/checkout"
	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/importdestination"
)

func TestVerifiedImportPush(t *testing.T) {
	t.Parallel()
	for _, scenario := range []string{"publish", "basic", "invalid basic", "basic extra file", "base moved", "branch occupied", "unrelated history", "tip moved", "new remote", "invalid source"} {
		t.Run(scenario, func(t *testing.T) {
			t.Parallel()
			dir, dst := pushFixture(t)
			git := func(args ...string) string { return fixtureGit(t, dir, args...) }
			git("push", "origin", "main")
			base := git("rev-parse", "HEAD")
			branch := importdestination.Branch
			git("switch", "-c", branch)
			if scenario == "unrelated history" {
				if err := os.WriteFile(filepath.Join(dir, "unrelated"), []byte("another project"), 0600); err != nil {
					t.Fatal(err)
				}
				git("add", ".")
				git("commit", "-m", "unrelated")
				git("rm", "unrelated")
				git("commit", "-m", "remove")
			}
			if err := os.Mkdir(filepath.Join(dir, ".lgtm"), 0700); err != nil {
				t.Fatal(err)
			}
			data := "{}"
			if scenario == "basic" || scenario == "basic extra file" {
				data, _ = checkout.BasicSetupJSON(base)
				if scenario == "basic extra file" {
					if err := os.WriteFile(filepath.Join(dir, ".lgtm", "repository.md"), []byte("extra"), 0600); err != nil {
						t.Fatal(err)
					}
				}
			}
			if err := os.WriteFile(filepath.Join(dir, ".lgtm", "studio.json"), []byte(data), 0600); err != nil {
				t.Fatal(err)
			}
			git("add", ".")
			git("commit", "-m", "setup")
			tip := git("rev-parse", "HEAD")
			git("switch", "main")
			v := &link.VerifiedImportPush{Repository: "owner/repo", BaseBranch: "main", BaseCommit: base, VerifiedCommit: tip}
			req := &link.PushBranch{RemoteBranch: branch, VerifiedImport: v}
			creds := &link.GetPushTokenResponse{MachineCredentials: true}
			switch scenario {
			case "basic", "invalid basic", "basic extra file":
				v.BasicOnly = true
			case "base moved":
				git("commit", "--allow-empty", "-m", "move")
				git("push", "origin", "main")
			case "branch occupied":
				git("push", "origin", "main:refs/heads/"+branch)
			case "tip moved", "new remote", "invalid source":
				if scenario == "tip moved" {
					v.VerifiedCommit = base
					v.BaseCommit = tip
				}
				if scenario == "invalid source" {
					req.Branch = "main"
				}
				if _, err := Push(t.Context(), dir, req, creds, "machine"); !errors.Is(err, errImportChanged) {
					t.Fatalf("unsafe push: %v", err)
				}
				return
			}
			path, err := exec.LookPath("git")
			if err != nil {
				t.Fatal(err)
			}
			repo := repository{dir: dir, git: path, env: environment()}
			destination := remote{repo: repo, destination: dst}
			before := git("ls-remote", "origin", "refs/heads/"+branch)
			got, err := repo.publishImport(t.Context(), destination, v, creds, "machine")
			after := git("ls-remote", "origin", "refs/heads/"+branch)
			if scenario == "publish" || scenario == "basic" {
				if err != nil || got.GetRemoteCommit() != tip || after != tip+"\trefs/heads/"+branch {
					t.Fatalf("publish: %v %s", err, after)
				}
				if _, err = repo.publishImport(t.Context(), destination, v, creds, "machine"); err != nil {
					t.Fatal(err)
				}
			} else if err == nil || after != before {
				t.Fatalf("unsafe publication: %v %s", err, after)
			}
		})
	}
}
