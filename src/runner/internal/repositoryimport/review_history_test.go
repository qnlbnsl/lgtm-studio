package repositoryimport

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/qnlbnsl/lgtm-studio/src/internal/testgit"
)

func rejectGuide(ctx context.Context, a ReviewAssignment) (ReviewResult, error) {
	result, _ := reviewApproval(ctx, a)
	if a.Area == "guide" {
		result.Approved = false
		result.Findings = []ReviewFinding{{"guide", "syntax", "Wrong command"}}
	}
	return result, nil
}

func TestRevertedGuideWithRegeneratedSetup(t *testing.T) {
	ctx := t.Context()
	repo, setup, spec := candidateRepo(t)
	people := []string{"one", "two", "three"}
	original, err := CommitCandidate(ctx, repo, setup, spec)
	if err != nil {
		t.Fatal(err)
	}
	first, err := RunReview(ctx, original, Review{}, people, 3, rejectGuide)
	if err != nil || !first.rejected() {
		t.Fatal("missing rejection", err)
	}
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.CommandContext(ctx, "git", args...)
		cmd.Dir, cmd.Env = repo.Path, testgit.Env()
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%v: %v %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	save := func(guide string) Candidate {
		t.Helper()
		if err := os.WriteFile(filepath.Join(repo.Path, guideFile), []byte(guide), 0644); err != nil {
			t.Fatal(err)
		}
		git("commit", "--allow-empty", "-qam", guide)
		setup.PreviousSetupSource, setup.Head = setup.Head, git("rev-parse", "HEAD")
		c, err := CommitCandidate(ctx, repo, setup, spec)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	fixed := save("Guide, repaired")
	repaired, err := RunReview(ctx, fixed, first, people, 3, reviewApproval)
	if err != nil || !repaired.Approved(fixed) {
		t.Fatal("repair did not pass", err)
	}
	back := save("Guide")
	if back.Files[setupFile] == original.Files[setupFile] || back.Digest == original.Digest || workKey(back) != workKey(original) || !back.valid() || !original.valid() {
		t.Fatal("regenerated setup should change the manifest but preserve review history")
	}
	held, err := RunReview(ctx, back, repaired, nil, 0, nil)
	if err != nil || !held.rejected() || !slices.Equal(held.Findings, first.Findings) {
		t.Fatal("the reverted guide escaped the original rejection", err, held.Findings)
	}

	setup.Summary = "Different instructions"
	if changed := save("Guide"); workKey(changed) == workKey(back) {
		t.Fatal("the work key lost a substantive setup change")
	}
}

func TestUnansweredRecheckSurvivesDetour(t *testing.T) {
	ctx := t.Context()
	people := []string{"one", "two", "three"}
	first, err := RunReview(ctx, reviewFixture(t), Review{}, people, 3, rejectGuide)
	if err != nil || !first.rejected() {
		t.Fatal("missing initial objection", err)
	}
	changeTests := func(version string) Candidate {
		c := reviewFixture(t)
		c.Commit = version
		c.Files["test.config"] = version
		for _, o := range c.Outputs {
			if o.ID == "tests" {
				o.Evidence["check"] = version
			}
		}
		c.Digest = c.digest()
		return c
	}
	stopped := errors.New("review interrupted")
	interruptGuide := func(ctx context.Context, a ReviewAssignment) (ReviewResult, error) {
		if a.Area == "guide" {
			if !slices.Equal(a.Recheck, first.Findings) {
				t.Errorf("missing or duplicate recheck: %v", a.Recheck)
			}
			return ReviewResult{}, stopped
		}
		return reviewApproval(ctx, a)
	}
	b := changeTests("second")
	partial, err := RunReview(ctx, b, first, people, 3, interruptGuide)
	if !errors.Is(err, stopped) || partial.rejected() {
		t.Fatal("the interrupted recheck should remain pending", err)
	}
	// This approval applies to a different test configuration. Returning
	// to the interrupted one must ask about the old guide objection again.
	c := changeTests("third")
	detour, err := RunReview(ctx, c, partial, people, 3, func(ctx context.Context, a ReviewAssignment) (ReviewResult, error) {
		result, _ := reviewApproval(ctx, a)
		if a.Flow {
			result.Approved = false
			result.Findings = []ReviewFinding{{"tests", "other", "New problem with the third configuration"}}
		}
		return result, nil
	})
	if err != nil || len(detour.Findings) != 1 || detour.Findings[0].Output != "tests" {
		t.Fatal("the detour should leave only an unrelated finding", err, detour.Findings)
	}
	back, err := RunReview(ctx, b, detour, people, 3, interruptGuide)
	if !errors.Is(err, stopped) || back.rejected() || !slices.Equal(back.Findings, first.Findings) || back.Approved(b) {
		t.Fatal("a carried approval displaced the unanswered recheck", err, back.Findings)
	}
	done, err := RunReview(ctx, b, back, people, 3, reviewApproval)
	if err != nil || !done.Approved(b) {
		t.Fatal("a new guide answer did not complete the review", err)
	}
}

// Fresh evidence must be reviewed with the original objection, even after a detour.
func TestRevertedGuideWithFreshReceipts(t *testing.T) {
	ctx := t.Context()
	people := []string{"one", "two", "three"}
	candidate := func(guide, run string) Candidate {
		c := reviewFixture(t)
		c.Commit = guide + run
		c.Files[guideFile] = guide
		for _, o := range c.Outputs {
			o.Evidence["run"] = run
		}
		c.Digest = c.digest()
		return c
	}
	first, err := RunReview(ctx, candidate("incorrect", "run1"), Review{}, people, 3, rejectGuide)
	if err != nil || !first.rejected() {
		t.Fatal("expected rejection", err)
	}
	repair := candidate("correct", "run2")
	fixed, err := RunReview(ctx, repair, first, people, 3, reviewApproval)
	if err != nil || !fixed.Approved(repair) {
		t.Fatal("repair did not pass review", err)
	}
	back := candidate("incorrect", "run3")
	fresh, err := RunReview(ctx, back, fixed, people, 3, func(ctx context.Context, a ReviewAssignment) (ReviewResult, error) {
		if a.Area == "guide" && !slices.Equal(a.Recheck, first.Findings) {
			t.Errorf("missing guide objection: %v", a.Recheck)
		}
		return reviewApproval(ctx, a)
	})
	if err != nil || !fresh.Approved(back) {
		t.Fatal("new evidence was not reviewed", err, fresh.Findings)
	}
	old := candidate("incorrect", "run1")
	held, err := RunReview(ctx, old, fresh, nil, 0, nil)
	if err != nil || !held.rejected() || !slices.Equal(held.Findings, first.Findings) {
		t.Fatal("return to rejected evidence lost the finding", err, held.Findings)
	}
}

func TestRecheckOnlyTheOutputWithNewEvidence(t *testing.T) {
	ctx := t.Context()
	c := reviewFixture(t)
	people := []string{"one", "two", "three"}
	first, err := RunReview(ctx, c, Review{}, people, 3, func(ctx context.Context, a ReviewAssignment) (ReviewResult, error) {
		result, _ := reviewApproval(ctx, a)
		if a.Flow {
			result.Approved = false
			result.Findings = []ReviewFinding{{"sidebar", "missing", "Missing observation"}, {"tests", "stale", "Repeat the check"}}
		}
		return result, nil
	})
	if err != nil || !first.rejected() {
		t.Fatal(err)
	}
	change := func(ids ...string) Candidate {
		next := reviewFixture(t)
		for _, o := range next.Outputs {
			if slices.Contains(ids, o.ID) {
				o.Evidence["check"] = "fresh"
			}
		}
		next.Digest = next.digest()
		return next
	}
	partial, err := RunReview(ctx, change("tests"), first, nil, 0, nil)
	if err != nil || len(partial.Restored) != 1 || !slices.Equal(partial.Restored[0].Findings, first.Findings[:1]) || len(partial.Findings) != 2 {
		t.Fatal("unchanged sidebar must still block", err, partial.Findings)
	}
	next := change("tests", "sidebar")
	done, err := RunReview(ctx, next, partial, people, 3, func(ctx context.Context, a ReviewAssignment) (ReviewResult, error) {
		for _, o := range a.Outputs {
			if !a.Flow && (o.ID == "tests" || o.ID == "sidebar") && !slices.ContainsFunc(a.Recheck, func(f ReviewFinding) bool { return f.Output == o.ID }) {
				t.Errorf("missing %s objection", o.ID)
			}
		}
		return reviewApproval(ctx, a)
	})
	if err != nil || !done.Approved(next) {
		t.Fatal(err, done.Findings)
	}
}
