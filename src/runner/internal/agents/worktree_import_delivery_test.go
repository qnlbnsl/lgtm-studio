package agents

import (
	"os"
	"path/filepath"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/importdestination"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/publish"
)

// Three imports of one repository, each from its own worktree. GitHub squashes or rebases each onto a
// base that moved, and the next import takes over the branches that the last one left.
func TestImportsFollowEachOtherAfterASquash(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		methods     []string
		twice, lost bool
	}{
		"squash":                  {methods: []string{"squash", "squash"}},
		"rebase":                  {methods: []string{"rebase", "squash"}},
		"squash of two":           {methods: []string{"squash", "squash"}, twice: true},
		"rebase of two":           {methods: []string{"rebase", "squash"}, twice: true},
		"with undelivered design": {methods: []string{"squash"}, lost: true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newWorktreeFixture(t)
			root := filepath.Dir(f.lead)
			remote, host := filepath.Join(root, "remote"), filepath.Join(root, "host")
			f.run(t, root, "init", "--quiet", "--bare", remote)
			f.run(t, f.lead, "remote", "add", "origin", remote)
			f.run(t, f.lead, "push", "--quiet", "origin", "main")
			f.run(t, root, "clone", "--quiet", "--branch", "main", remote, host)
			save := func(dir, name, content string) string {
				t.Helper()
				file := filepath.Join(dir, name)
				if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(file, []byte(content+"\n"), 0600); err != nil {
					t.Fatal(err)
				}
				f.run(t, dir, "add", ".")
				f.run(t, dir, "commit", "--quiet", "-m", name)
				return f.run(t, dir, "rev-parse", "HEAD")
			}
			for number, method := range append(test.methods, "") {
				base := f.run(t, f.lead, "rev-parse", "main")
				req := f.request(importdestination.Branch)
				req.AgentId, req.ImportLead, req.WorktreeStartPoint = "lead-import", true, &base
				old := ""
				if number > 0 {
					old = f.run(t, f.lead, "rev-parse", importdestination.Branch)
				}
				wt, reason := openWorktree(t.Context(), f.workspace, req.AgentId, req)
				if test.lost && number == 1 {
					if wt != nil || f.run(t, f.lead, "rev-parse", importdestination.Branch) != old {
						t.Fatal("A branch with undelivered content was taken over.")
					}
					return
				}
				if wt == nil {
					t.Fatalf("The import %d is refused: %v", number, reason)
				}
				wt.Dir.Close()
				if f.run(t, wt.Path, "rev-parse", "HEAD") != base {
					t.Fatalf("The import %d does not start at the base.", number)
				}
				published := ""
				for round := range map[bool]int{false: 1, true: 2}[test.twice] {
					content := string(rune('a'+number)) + string(rune('0'+round))
					save(wt.Path, "design/"+content+".html", content)
					source := save(wt.Path, ".lgtm/repository.md", content)
					tip := save(wt.Path, ".lgtm/studio.json", `{"version":1,"source":"`+source+`","objects":{".lgtm/repository.md":"`+f.run(t, wt.Path, "rev-parse", "HEAD:.lgtm/repository.md")+`"},"summary":"Imported"}`)
					result, err := publish.Push(t.Context(), f.lead, &linkv1.PushBranch{Branch: importdestination.Branch, RemoteBranch: importdestination.Branch, ImportCommit: &linkv1.ImportCommit{
						Title: "Import", Author: &linkv1.GitIdentity{Name: "octo", Email: "42+octo@users.noreply.github.com"},
						BaseBranch: "main", BaseCommit: base, VerifiedCommit: tip, PublishedCommit: published}}, &linkv1.GetPushTokenResponse{MachineCredentials: true}, "machine", "")
					if err != nil {
						t.Fatalf("The publication %d of the import %d is refused: %v", round, number, err)
					}
					published = result.GetRemoteCommit()
				}
				if method == "" {
					return
				}
				save(host, "other", base)
				f.run(t, host, "fetch", "--quiet", "origin")
				branch := "origin/" + importdestination.Branch
				if method == "rebase" {
					f.run(t, host, "switch", "--quiet", "--detach", branch)
					f.run(t, host, "rebase", "--quiet", "main")
					f.run(t, host, "branch", "-f", "main", "HEAD")
					f.run(t, host, "switch", "--quiet", "main")
				} else {
					f.run(t, host, "merge", "--quiet", "--squash", branch)
					if test.lost {
						if err := os.WriteFile(filepath.Join(host, "design", "a0.html"), []byte("another design"), 0600); err != nil {
							t.Fatal(err)
						}
						f.run(t, host, "add", ".")
					}
					f.run(t, host, "commit", "--quiet", "-m", "Import")
				}
				f.run(t, host, "push", "--quiet", "origin", "main")
				f.run(t, f.lead, "pull", "--quiet", "--ff-only", "origin", "main")
				if !removeWorktree(nil, f.workspace, req.AgentId, wt.Path) {
					t.Fatal("The worktree of a finished import stays.")
				}
			}
		})
	}
}
