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

// importFixture is a repository whose import branch the machine's own identity committed.
type importFixture struct {
	t           *testing.T
	dir, remote string
	base        string
	key         string
	automatic   bool
}

const importAddress = "42+octo@users.noreply.github.com"

func newImportFixture(t *testing.T, automatic bool) *importFixture {
	t.Helper()
	dir, remote := pushFixture(t)
	f := &importFixture{t: t, dir: dir, remote: remote, automatic: automatic, key: filepath.Join(t.TempDir(), "key")}
	if out, err := exec.Command("ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-f", f.key).CombinedOutput(); err != nil {
		t.Fatalf("Create the signing key: %v\n%s", err, out)
	}
	f.git("push", "origin", "main")
	f.base = f.git("rev-parse", "HEAD")
	f.git("switch", "-c", importdestination.Branch)
	return f
}

func (f *importFixture) git(args ...string) string {
	f.t.Helper()
	return fixtureGit(f.t, f.dir, args...)
}

// save commits one file as an agent does, with an attribution line.
func (f *importFixture) save(name, text string) string {
	f.t.Helper()
	file := filepath.Join(f.dir, name)
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		f.t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
		f.t.Fatal(err)
	}
	f.git("add", ".")
	f.git("commit", "-m", name+"\n\nCo-Authored-By: An Agent <agent@example.test>")
	return f.git("rev-parse", "HEAD")
}

func (f *importFixture) publish(tip, published string) (*link.PushBranchResult, error) {
	f.t.Helper()
	c := &link.ImportCommit{Title: "Import the repository", Author: &link.GitIdentity{Name: "octo", Email: importAddress, Sign: true},
		BaseBranch: "main", BaseCommit: f.base, VerifiedCommit: tip, PublishedCommit: published}
	machine := &link.GetPushTokenResponse{MachineCredentials: true}
	if !f.automatic {
		return Push(f.t.Context(), f.dir, &link.PushBranch{Branch: importdestination.Branch, RemoteBranch: importdestination.Branch, ImportCommit: c}, machine, "machine", f.key)
	}
	repo := repository{dir: f.dir, git: fixtureGitPath(f.t), env: environment()}
	return repo.publishImport(f.t.Context(), remote{repo: repo, destination: f.remote},
		&link.VerifiedImportPush{Repository: "owner/repo", BaseBranch: "main", BaseCommit: f.base, VerifiedCommit: tip, PreviousBasic: published}, c, machine, "machine", f.key)
}

// published checks the one commit of a publication against the verified commit and its parents.
func (f *importFixture) published(tip, last string, parents ...string) string {
	f.t.Helper()
	before := f.git("for-each-ref", "refs/heads")
	got, err := f.publish(tip, last)
	if err != nil {
		f.t.Fatal(err)
	}
	commit := got.GetRemoteCommit()
	if !f.automatic && got.GetLocalCommit() != tip {
		f.t.Fatalf("The result names the local commit %q.", got.GetLocalCommit())
	}
	if f.git("for-each-ref", "refs/heads") != before {
		f.t.Fatal("The publication changed a local branch.")
	}
	if at := fixtureGit(f.t, f.remote, "rev-parse", "refs/heads/"+importdestination.Branch); at != commit {
		f.t.Fatalf("The remote branch is at %s, not at %s.", at, commit)
	}
	want := strings.Join([]string{f.git("rev-parse", tip+"^{tree}"), strings.Join(parents, " "), "octo", importAddress, "octo", importAddress, "Import the repository"}, "\n")
	if shown := fixtureGit(f.t, f.remote, "show", "-s", "--format=%T%n%P%n%an%n%ae%n%cn%n%ce%n%B", commit); shown != want {
		f.t.Fatalf("The published commit is\n%s\nand not\n%s", shown, want)
	}
	if !strings.Contains(fixtureGit(f.t, f.remote, "cat-file", "commit", commit), "gpgsig -----BEGIN SSH SIGNATURE-----") {
		f.t.Fatal("The published commit has no signature.")
	}
	return commit
}

func bothWays(t *testing.T, test func(*testing.T, *importFixture)) {
	for name, automatic := range map[string]bool{"button": false, "automatic": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			test(t, newImportFixture(t, automatic))
		})
	}
}

func TestImportIsPublishedAsOneCommit(t *testing.T) {
	t.Parallel()
	bothWays(t, func(t *testing.T, f *importFixture) {
		f.save("design/mockups/home.html", "Home")
		tip := f.save(".lgtm/studio.json", "{}")
		first := f.published(tip, "", f.base)
		// A repeated attempt, also one of a server that did not hear of the first, changes nothing.
		for _, known := range []string{first, ""} {
			if again := f.published(tip, known, f.base); again != first {
				t.Fatalf("The repeated publication gave %s.", again)
			}
		}
		// A later publication adds one commit.
		f.save("design/mockups/home.html", "Second home")
		second := f.published(f.save(".lgtm/studio.json", `{"second":true}`), first, first)
		if count := fixtureGit(t, f.remote, "rev-list", "--count", f.base+".."+second); count != "2" {
			t.Fatalf("The pull request has %s commits.", count)
		}
	})
}

// GitHub merges the one commit, with a merge commit or squashed again. The next delivery starts at the
// merged base and still needs no force.
func TestImportIsPublishedAgainAfterAMerge(t *testing.T) {
	t.Parallel()
	for _, method := range []string{"merge", "squash"} {
		t.Run(method, func(t *testing.T) {
			t.Parallel()
			bothWays(t, func(t *testing.T, f *importFixture) {
				first := f.published(f.save(".lgtm/studio.json", "{}"), "", f.base)
				host := t.TempDir()
				other := func(args ...string) string { return fixtureGit(t, host, args...) }
				other("clone", f.remote, ".")
				other("config", "user.name", "Host")
				other("config", "user.email", "host@example.test")
				other("switch", "main")
				if method == "merge" {
					other("merge", "--no-ff", "-m", "Merge the import", "origin/"+importdestination.Branch)
				} else {
					other("commit", "--allow-empty", "-m", "other work")
					other("merge", "--squash", "origin/"+importdestination.Branch)
					other("commit", "-m", "Merge the import")
				}
				other("push", "origin", "main")
				f.git("fetch", "origin")
				f.base = f.git("rev-parse", "origin/main")
				f.git("reset", "--hard", f.base)
				parents := []string{f.base}
				if method == "squash" {
					parents = []string{first, f.base}
				}
				f.published(f.save(".lgtm/studio.json", `{"second":true}`), first, parents...)
			})
		})
	}
}

func TestImportCommitKeepsEveryCheck(t *testing.T) {
	t.Parallel()
	for scenario, want := range map[string]error{
		"outside files": errImportHistory, "branch of another person": errImportOccupied, "base outside the import": errImportChanged, "tip moved": errImportChanged,
	} {
		t.Run(scenario, func(t *testing.T) {
			t.Parallel()
			bothWays(t, func(t *testing.T, f *importFixture) {
				switch scenario {
				case "outside files":
					f.save("main.go", "package main")
				case "branch of another person":
					f.git("switch", "main")
					f.save("theirs", "Their work")
					f.git("push", "origin", "main:refs/heads/"+importdestination.Branch)
					f.git("reset", "--hard", f.base)
					f.git("switch", importdestination.Branch)
				case "base outside the import":
					f.git("switch", "main")
					base := f.save("later", "Later work")
					f.git("push", "origin", "main")
					f.base = base
					f.git("switch", importdestination.Branch)
				}
				tip := f.save(".lgtm/studio.json", "{}")
				if scenario == "tip moved" {
					if f.automatic {
						t.Skip("Push compares the tip of the automatic delivery in TestVerifiedImportPush.")
					}
					f.save(".lgtm/studio.json", `{"moved":true}`)
				}
				before := fixtureGit(t, f.remote, "for-each-ref")
				if _, err := f.publish(tip, ""); err == nil || err.Error() != want.Error() {
					t.Fatalf("The publication gave %v, not %v.", err, want)
				}
				if fixtureGit(t, f.remote, "for-each-ref") != before {
					t.Fatal("A refused publication changed the remote.")
				}
			})
		})
	}
}

// The commits before the import may hold private addresses, so only a base on GitHub can be published on.
func TestImportNeedsItsBaseOnGitHub(t *testing.T) {
	t.Parallel()
	objects := func(f *importFixture) string {
		return fixtureGit(f.t, f.remote, "cat-file", "--batch-all-objects", "--batch-check") + fixtureGit(f.t, f.remote, "for-each-ref")
	}
	for _, scenario := range []string{"local base", "local base beside a moved one", "no base branch"} {
		t.Run(scenario, func(t *testing.T) {
			t.Parallel()
			f := newImportFixture(t, false)
			f.git("switch", "main")
			switch scenario {
			case "local base beside a moved one":
				f.save("theirs", "Pushed work")
				f.git("push", "origin", "main")
				f.git("reset", "--hard", f.base)
			case "no base branch":
				fixtureGit(t, f.remote, "update-ref", "-d", "refs/heads/main")
			}
			f.base = f.save("private", "Work that was never pushed")
			f.git("switch", importdestination.Branch)
			f.git("reset", "--hard", f.base)
			tip, before := f.save(".lgtm/studio.json", "{}"), objects(f)
			if _, err := f.publish(tip, ""); err == nil || err.Error() != "The base commit of the import is not on GitHub. Push the base branch first." {
				t.Fatalf("The publication gave %v.", err)
			}
			if objects(f) != before {
				t.Fatal("A refused publication reached the remote.")
			}
		})
	}
	t.Run("moved base", func(t *testing.T) {
		t.Parallel()
		f := newImportFixture(t, false)
		host := newImportHost(t, f.remote)
		host.save("other", "Later work")
		host.git("push", "origin", "main")
		f.published(f.save(".lgtm/studio.json", "{}"), "", f.base)
	})
}

// importHost is GitHub, or another person, with an own copy of the remote.
type importHost struct {
	t   *testing.T
	dir string
}

func newImportHost(t *testing.T, remote string) *importHost {
	t.Helper()
	h := &importHost{t: t, dir: t.TempDir()}
	h.git("clone", remote, ".")
	h.git("config", "user.name", "Host")
	h.git("config", "user.email", "host@example.test")
	h.git("switch", "main")
	return h
}

func (h *importHost) git(args ...string) string { return fixtureGit(h.t, h.dir, args...) }

func (h *importHost) save(name, text string) {
	h.t.Helper()
	if err := os.WriteFile(filepath.Join(h.dir, name), []byte(text), 0o600); err != nil {
		h.t.Fatal(err)
	}
	h.git("add", ".")
	h.git("commit", "-m", name)
}

// merge delivers the import onto a base with an unrelated change of a file.
func (h *importHost) merge(method string) {
	h.t.Helper()
	h.git("fetch", "origin")
	branch := "origin/" + importdestination.Branch
	h.save("other", h.git("rev-parse", "HEAD"))
	switch method {
	case "merge":
		h.git("merge", "--no-ff", "-m", "Merge the import", branch)
	case "squash":
		h.git("merge", "--squash", branch)
		h.git("commit", "-m", "Merge the import")
	case "rebase":
		h.git("switch", "--detach", branch)
		h.git("rebase", "main")
		h.git("branch", "-f", "main", "HEAD")
		h.git("switch", "main")
	}
	h.git("push", "origin", "main")
}

// setup commits a guide and the setup document that Studio writes over it.
func (f *importFixture) setup(name string) string {
	f.t.Helper()
	f.save("design/"+name+".html", name)
	source := f.save(".lgtm/repository.md", name)
	return f.save(".lgtm/studio.json", `{"version":1,"source":"`+source+`","objects":{".lgtm/repository.md":"`+f.git("rev-parse", "HEAD:.lgtm/repository.md")+`"},"summary":"`+name+`"}`)
}

// Each import of the repository recognizes the branch that the last one left on GitHub, whose
// publication the server of a new project does not know.
func TestNextImportRecognizesTheLastOne(t *testing.T) {
	t.Parallel()
	for _, methods := range [][]string{{"squash", "squash"}, {"rebase", "squash"}, {"squash", "merge"}} {
		for _, twice := range []bool{false, true} {
			t.Run(strings.Join(methods, " then ")+map[bool]string{true: " of two publications"}[twice], func(t *testing.T) {
				t.Parallel()
				bothWays(t, func(t *testing.T, f *importFixture) {
					host := newImportHost(t, f.remote)
					publish := func(name, last string) string {
						t.Helper()
						tip := f.setup(name)
						result, err := f.publish(tip, last)
						if err != nil {
							t.Fatalf("The import %s is refused: %v", name, err)
						}
						// The runner can stop after the push and before the server hears of it.
						again, err := f.publish(tip, last)
						if err != nil || again.GetRemoteCommit() != result.GetRemoteCommit() {
							t.Fatalf("The repeated publication of %s gave %v, %v.", name, again, err)
						}
						return result.GetRemoteCommit()
					}
					for number, method := range append(methods, "") {
						name := string(rune('a' + number))
						last := publish(name, "")
						if twice {
							publish(name+" again", last)
						}
						if method == "" {
							break
						}
						host.merge(method)
						f.git("fetch", "origin", "main")
						f.base = f.git("rev-parse", "FETCH_HEAD")
						f.git("switch", "-C", importdestination.Branch, f.base)
					}
				})
			})
		}
	}
}

// GitHub's copy of the import differs from what the branch holds, so the branch stays.
func TestNextImportKeepsUndeliveredContent(t *testing.T) {
	t.Parallel()
	bothWays(t, func(t *testing.T, f *importFixture) {
		host := newImportHost(t, f.remote)
		if _, err := f.publish(f.setup("a"), ""); err != nil {
			t.Fatal(err)
		}
		host.git("fetch", "origin")
		host.save("other", "Later work")
		host.git("merge", "--squash", "origin/"+importdestination.Branch)
		host.save("design/a.html", "Not what the import holds")
		host.git("push", "origin", "main")
		f.git("fetch", "origin", "main")
		f.base = f.git("rev-parse", "FETCH_HEAD")
		f.git("switch", "-C", importdestination.Branch, f.base)
		if _, err := f.publish(f.setup("b"), ""); err == nil || err.Error() != errImportOccupied.Error() {
			t.Fatalf("The branch with undelivered content was taken over: %v", err)
		}
	})
}
