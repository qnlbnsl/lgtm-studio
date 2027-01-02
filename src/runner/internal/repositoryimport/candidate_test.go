package repositoryimport

import (
	"context"
	"encoding/json"
	"google.golang.org/protobuf/proto"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/internal/testgit"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/checkout"
)

// CommitCandidate builds a frozen fixture through the checkout writer.
func CommitCandidate(ctx context.Context, repo *checkout.Checkout, setup *link.CommitSetup, spec CandidateSpec) (Candidate, error) {
	if repo == nil || setup.GetImportBranch() == "" || setup.TriggerBranch != "" || setup.LocalTargetBranch != "" || setup.LocalImportCommit != "" || setup.AssetsSize != 0 {
		return Candidate{}, ErrCandidate
	}
	req := proto.CloneOf(setup)
	spec, err := prepareSpec(spec)
	if err != nil {
		return Candidate{}, err
	}
	if _, err = candidateFiles(ctx, repo, req.Head, spec, req.Design, req.Screens, req.DeferredParts, req.RequireGuide); err != nil {
		return Candidate{}, err
	}
	committed, err := repo.CommitSetup(ctx, req)
	if err != nil {
		return Candidate{}, err
	}
	return FreezeCandidate(ctx, repo, committed.Commit, spec)
}

func candidateRepo(t *testing.T) (*checkout.Checkout, *link.CommitSetup, CandidateSpec) {
	t.Helper()
	root := t.TempDir()
	t.Setenv("HOME", root)
	main := filepath.Join(root, "repo")
	lead := filepath.Join(root, "worktrees", "0190a1b2-c3d4-7e5f-8a9b-0c1d2e3f4a5b")
	git := func(dir string, args ...string) string {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), "git", args...)
		cmd.Dir = dir
		cmd.Env = testgit.Env()
		data, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%v: %v %s", args, err, data)
		}
		return strings.TrimSpace(string(data))
	}
	git(root, "init", "-q", "-b", "main", main)
	git(main, "config", "user.name", "Owner")
	git(main, "config", "user.email", "owner@example.com")
	git(main, "commit", "-qm", "Source", "--allow-empty")
	git(main, "worktree", "add", "-qb", "lead", lead)
	if err := os.Mkdir(filepath.Join(lead, ".lgtm"), 0755); err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string]string{".lgtm/repository.md": "Guide", "screen.fig": "Drawing", "test.go": "package sample"} {
		if err := os.WriteFile(filepath.Join(lead, name), []byte(data), 0644); err != nil {
			t.Fatal(err)
		}
	}
	git(lead, "add", "-A")
	git(lead, "commit", "-qm", "Artifacts")
	repo, err := (checkout.Locator{Workspace: root}).Open(t.Context(), lead)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { repo.Close() })
	spec := CandidateSpec{Project: "p", Source: git(main, "rev-parse", "HEAD"), Scope: "initial", Outputs: []ReviewOutput{
		{ID: "guide", Area: "guide", Files: []string{".lgtm/repository.md"}, Evidence: map[string]string{"read": "one"}},
		{ID: "screen", Area: "interface", Files: []string{"screen.fig"}, Evidence: map[string]string{"placement": "two"}},
		{ID: "unit", Area: "tests", Files: []string{"test.go"}, Evidence: map[string]string{"baseline": "failed"}},
		{ID: "architecture", Area: "guide", Omission: "Deferred by owner"},
	}}
	return repo, &link.CommitSetup{Head: git(lead, "rev-parse", "HEAD"), ImportBranch: "lead", Summary: "Sample", Design: "screen.fig", RequireGuide: true, DeferredParts: []string{"architecture"}}, spec
}

func TestPlannedWholeCandidateReview(t *testing.T) {
	repo, setup, spec := candidateRepo(t)
	ctx := t.Context()
	c, err := CommitCandidate(ctx, repo, setup, spec)
	if err != nil {
		t.Fatal(err)
	}
	if c.Commit == setup.Head || len(c.Files) != 4 || c.Files[".lgtm/studio.json"] == "" {
		t.Fatalf("missing final setup: %+v", c)
	}
	if err := os.WriteFile(filepath.Join(repo.Path, "screen.fig"), []byte("Owner edit"), 0644); err != nil {
		t.Fatal(err)
	}
	slices.Reverse(spec.Outputs)
	again, err := FreezeCandidate(ctx, repo, c.Commit, spec)
	if err != nil || !reflect.DeepEqual(again, c) {
		t.Fatalf("A working tree edit or output ordering changed the frozen manifest: %v %v", again, err)
	}
	spec.Outputs[1].Evidence["baseline"] = "passed"
	if c.Digest == "" || !c.valid() {
		t.Fatal("Manifest aliases its source")
	}
	saved, err := json.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	var restored Candidate
	if err := json.Unmarshal(saved, &restored); err != nil || !restored.valid() {
		t.Fatalf("restore: %v", err)
	}
	for _, change := range []func(*Candidate){
		func(c *Candidate) { c.Scope = "other" },
		func(c *Candidate) { c.Commit = c.Source },
		func(c *Candidate) { c.Files[".lgtm/studio.json"] = "changed" },
		func(c *Candidate) { c.Files["screen.fig"] = "changed" },
		func(c *Candidate) { c.Files[".lgtm/repository.md"] = "changed" },
		func(c *Candidate) { c.Outputs[0].Omission = "removed" },
		func(c *Candidate) { c.Outputs[1].Evidence["read"] = "changed" },
	} {
		var altered Candidate
		if err := json.Unmarshal(saved, &altered); err != nil {
			t.Fatal(err)
		}
		change(&altered)
		if altered.valid() {
			t.Fatal("Accepted a substituted manifest")
		}
	}
}

func TestImportVerdictRejectsMissingEvidence(t *testing.T) {
	repo, setup, spec := candidateRepo(t)
	for _, alter := range []func(*CandidateSpec){
		func(s *CandidateSpec) { s.Outputs[0].Evidence = nil },
		func(s *CandidateSpec) { s.Outputs[0].Files = []string{"missing"} },
		func(s *CandidateSpec) { s.Outputs[1].Files = nil },
		func(s *CandidateSpec) { s.Outputs[3].Omission = "" },
		func(s *CandidateSpec) { s.Outputs[0].ID = s.Outputs[1].ID },
		func(s *CandidateSpec) { s.Outputs[0].DependsOn = []string{"missing"} },
	} {
		copy := spec
		copy.Outputs = slices.Clone(spec.Outputs)
		alter(&copy)
		if _, err := CommitCandidate(t.Context(), repo, setup, copy); err == nil {
			t.Fatal("incomplete candidate committed")
		}
		if _, err := os.Stat(filepath.Join(repo.Path, ".lgtm/studio.json")); !os.IsNotExist(err) {
			t.Fatal("setup changed before validation")
		}
	}
}

func TestCandidateRejectsDirectories(t *testing.T) {
	repo, setup, spec := candidateRepo(t)
	spec.Outputs[2].Files = []string{".lgtm"}
	if _, err := CommitCandidate(t.Context(), repo, setup, spec); err == nil {
		t.Fatal("directory accepted as a file")
	}
}

func TestReviewRechecksSourceAndRepairedGuide(t *testing.T) {
	repo, setup, spec := candidateRepo(t)
	ctx := t.Context()
	first, err := CommitCandidate(ctx, repo, setup, spec)
	if err != nil {
		t.Fatal(err)
	}
	write := func(file, body string) string {
		t.Helper()
		if err := os.WriteFile(filepath.Join(repo.Path, file), []byte(body), 0644); err != nil {
			t.Fatal(err)
		}
		git := func(args ...string) string {
			cmd := exec.CommandContext(ctx, "git", args...)
			cmd.Dir, cmd.Env = repo.Path, testgit.Env()
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatal(err, string(out))
			}
			return strings.TrimSpace(string(out))
		}
		git("add", file)
		git("commit", "-qm", "Repair import")
		return git("rev-parse", "HEAD")
	}
	next, err := FreezeCandidate(ctx, repo, write("app.go", "package sample"), spec)
	if err != nil || len(Affected(first, next)) != len(spec.Outputs) {
		t.Fatal("source change reused previous approvals", err)
	}
	guide := write(guideFile, "Repaired guide")
	if _, err := FreezeCandidate(ctx, repo, guide, spec); err == nil {
		t.Fatal("accepted outdated setup")
	}
	setup.Head, setup.PreviousSetupSource = guide, setup.Head
	repaired, err := CommitCandidate(ctx, repo, setup, spec)
	if err != nil || repaired.Commit == guide || repaired.Files[guideFile] == first.Files[guideFile] {
		t.Fatal("guide was not rebound", err)
	}
	people := []string{"one", "two", "three", "four"}
	prior, err := RunReview(ctx, next, Review{}, people, 1, reviewApproval)
	if err != nil {
		t.Fatal(err)
	}
	check := func(c Candidate, id string) {
		t.Helper()
		if outputsByID(prior.Candidate)[id].Evidence["savedFiles"] == outputsByID(c)[id].Evidence["savedFiles"] {
			t.Fatal("missing fresh evidence for", id)
		}
		review, err := RunReview(ctx, c, prior, people, 1, reviewApproval)
		if err != nil || !review.Approved(c) {
			t.Fatal("repair could not pass independent review", id, err)
		}
		prior = review
	}
	check(repaired, "guide")
	setup.Head, setup.PreviousSetupSource = write("screen.fig", "Fixed drawing"), setup.Head
	fixed, err := CommitCandidate(ctx, repo, setup, spec)
	if err != nil {
		t.Fatal(err)
	}
	check(fixed, "screen")
}
