package repositoryimport

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"slices"

	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func reviewApproval(_ context.Context, a ReviewAssignment) (ReviewResult, error) {
	return ReviewResult{Assignment: a.ID, Reviewer: a.Reviewer, Candidate: a.Candidate, Approved: true}, nil
}

func TestPlannedParallelImportReview(t *testing.T) {
	c := reviewFixture(t)
	reviewers := []string{"producer", "agent-b", "artist", "agent-a"}
	run := func(first string) Review {
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		entered := make(chan struct{}, 2)
		release := make(chan struct{})
		var calls atomic.Int32
		var snapshots []Review
		var flow atomic.Bool
		review, err := RunReview(ctx, c, Review{}, reviewers, 2, func(ctx context.Context, a ReviewAssignment) (ReviewResult, error) {
			if a.Candidate != c.Digest || a.Commit != c.Commit || a.Reviewer == "producer" || a.Reviewer == "artist" {
				t.Errorf("bad assignment %+v", a)
			}
			if a.Flow {
				flow.Store(true)
				if len(a.Outputs) != len(c.Outputs) || a.Files[setupFile] == "" {
					t.Error("missing integration evidence")
				}
			} else {
				for _, o := range a.Outputs {
					if a.Area != o.Area {
						t.Error("unrelated evidence")
					}
				}
			}
			a.Outputs[0].Evidence["changed"] = "caller"
			a.Files["intruder"] = "outside"
			if calls.Add(1) <= 2 {
				entered <- struct{}{}
				if a.Reviewer == first {
					for range 2 {
						select {
						case <-entered:
						case <-ctx.Done():
							return ReviewResult{}, ctx.Err()
						}
					}
				} else {
					select {
					case <-release:
					case <-ctx.Done():
						return ReviewResult{}, ctx.Err()
					}
				}
			}
			return reviewApproval(ctx, a)
		}, func(_ context.Context, progress Review) error {
			snapshots = append(snapshots, progress)
			if len(snapshots) > 1 {
				select {
				case <-release:
				default:
					close(release)
				}
			}
			return nil
		})
		if err != nil || !review.Approved(c) || !flow.Load() || calls.Load() != 6 {
			t.Fatalf("review failed: %v %+v", err, review)
		}
		if len(snapshots) < 7 || snapshots[0].Approved(c) || !snapshots[len(snapshots)-1].Approved(c) {
			t.Fatal("journal lost a transition")
		}
		snapshots[0].Candidate.Files["modified"] = "outside"
		if !review.Approved(c) {
			t.Fatal("journal can mutate accepted review")
		}
		return review
	}
	a, b := run("agent-a"), run("agent-b")
	if !reflect.DeepEqual(a, b) {
		t.Fatal("completion order changed the verdict")
	}
	replay, err := RunReview(t.Context(), c, a, nil, 0, nil)
	if err != nil || !reflect.DeepEqual(replay, a) {
		t.Fatal("retry repeated accepted assignments", err)
	}
	for _, change := range []func(*Candidate){
		func(c *Candidate) { c.Files[setupFile] = "new" },
		func(c *Candidate) { c.Files[guideFile] = "new" },
		func(c *Candidate) { c.Commit = "different" },
		func(c *Candidate) { c.Files["icon.svg"] = "new" },
		func(c *Candidate) { c.Scope = "new" },
		func(c *Candidate) { c.Outputs[0].Evidence["check"] = "new" },
	} {
		next := reviewFixture(t)
		change(&next)
		next.Digest = next.digest()
		if a.Approved(next) {
			t.Fatal("prior verdict accepted a different candidate")
		}
	}
	a.Assignments[0].Result.Approved = false
	if a.Approved(c) {
		t.Fatal("mutated approval accepted")
	}
}

func TestReviewReassignsOnlyMissingResults(t *testing.T) {
	c := reviewFixture(t)
	ctx := t.Context()
	reviewers := []string{"one", "two", "three"}
	lost := errors.New("runner lost")
	var first ReviewResult
	partial, err := RunReview(ctx, c, Review{}, reviewers, 2, func(ctx context.Context, a ReviewAssignment) (ReviewResult, error) {
		if a.Area == "guide" {
			first, _ = reviewApproval(ctx, a)
			return ReviewResult{}, lost
		}
		return reviewApproval(ctx, a)
	})
	if !errors.Is(err, lost) || partial.Approved(c) {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(partial)
	var restored Review
	if err := json.Unmarshal(raw, &restored); err != nil {
		t.Fatal(err)
	}
	calls := 0
	late, err := RunReview(ctx, c, restored, reviewers, 2, func(_ context.Context, a ReviewAssignment) (ReviewResult, error) {
		calls++
		if a.Area != "guide" || a.ID == first.Assignment {
			t.Error("replayed accepted work or reused a lost assignment")
		}
		return first, nil
	})
	if !errors.Is(err, ErrReviewResult) || calls != 1 || late.Approved(c) {
		t.Fatal("late reply accepted", err)
	}
	finished, err := RunReview(ctx, c, late, reviewers, 2, reviewApproval)
	if err != nil || !finished.Approved(c) {
		t.Fatal(err)
	}
	if _, err := RunReview(ctx, c, Review{}, []string{"producer", "artist", "one", "one"}, 2, reviewApproval); !errors.Is(err, ErrReviewers) {
		t.Fatal("self approval", err)
	}
}

func TestReviewRepairsAndConflicts(t *testing.T) {
	c := reviewFixture(t)
	ctx := t.Context()
	reviewers := []string{"agent-a", "agent-b", "agent-c"}
	edits, err := RunReview(ctx, c, Review{}, reviewers, 3, func(ctx context.Context, a ReviewAssignment) (ReviewResult, error) {
		r, _ := reviewApproval(ctx, a)
		if a.Flow || a.Area == "links" {
			r.Approved = false
			r.Findings = []ReviewFinding{{Output: "icon", Key: "geometry", Detail: "Wrong width"}}
			letter := "a"
			if a.Flow {
				letter = "b"
			}
			r.Fixes = []ReviewFix{{Output: "icon", Target: "icon/width", Proposal: letter, Digest: proposalDigest(letter)}, {Output: "icon", Target: "icon/fill", Proposal: "c", Digest: proposalDigest("c")}}
		}
		return r, nil
	})
	if err != nil || edits.Approved(c) || len(edits.Findings) != 1 || len(edits.Conflicts) != 1 || len(edits.Conflicts[0].Proposals) != 2 || len(edits.Fixes) != 1 {
		t.Fatalf("unexpected proposals: %v %+v", err, edits)
	}
	next := reviewFixture(t)
	next.Commit = "repaired"
	next.Files["icon.svg"] = "changed"
	next.Digest = next.digest()
	if _, err := RunReview(ctx, next, edits, reviewers, 2, reviewApproval); !errors.Is(err, ErrStaleEvidence) {
		t.Fatalf("accepted stale dependent evidence: %v", err)
	}
	affected := Affected(c, next)
	for _, o := range next.Outputs {
		if slices.Contains(affected, o.ID) {
			o.Evidence["check"] = "rechecked:" + o.ID
		}
	}
	next.Digest = next.digest()
	var mu sync.Mutex
	var areas []string
	var excluded []string
	for _, a := range edits.Assignments {
		if len(a.Result.Fixes) > 0 {
			excluded = append(excluded, a.Result.Reviewer)
		}
	}
	verified, err := RunReview(ctx, next, edits, append(reviewers, "agent-d", "agent-e"), 3, func(ctx context.Context, a ReviewAssignment) (ReviewResult, error) {
		mu.Lock()
		defer mu.Unlock()
		areas = append(areas, a.Area)
		if slices.Contains(excluded, a.Reviewer) {
			t.Error("reviewed own fix")
		}
		return reviewApproval(ctx, a)
	})
	slices.Sort(areas)
	if err != nil || !verified.Approved(next) || !slices.Equal(areas, []string{flowArea, "layout", "links", "navigation"}) {
		t.Fatalf("wrong repair scope: %v %v", err, areas)
	}
}

func TestReviewJournalFailureAndCancellation(t *testing.T) {
	c := reviewFixture(t)
	ctx := t.Context()
	reviewers := []string{"one", "two"}
	interrupted := errors.New("journal unavailable")
	previous, err := RunReview(ctx, c, Review{}, reviewers, 2, reviewApproval, func(_ context.Context, r Review) error {
		if r.Approved(c) {
			return interrupted
		}
		return nil
	})
	if !errors.Is(err, interrupted) || previous.Approved(c) {
		t.Fatal("journal error published an unrecorded verdict", err)
	}
	next, err := RunReview(ctx, c, previous, []string{"three"}, 2, reviewApproval)
	if err != nil || !next.Approved(c) {
		t.Fatal("replacement did not resume", err)
	}
	stopped, cancel := context.WithCancel(ctx)
	defer cancel()
	early, err := RunReview(stopped, c, Review{}, reviewers, 2, func(ctx context.Context, a ReviewAssignment) (ReviewResult, error) {
		cancel()
		return reviewApproval(ctx, a)
	})
	if !errors.Is(err, context.Canceled) || early.Approved(c) {
		t.Fatal("cancelled review passed", err)
	}
}

func TestReviewUsesAuthenticatedWorkersRatherThanSlotNames(t *testing.T) {
	c := reviewFixture(t)
	for _, worker := range []string{"producer", "artist", "one-worker"} {
		t.Run(worker, func(t *testing.T) {
			r, err := RunReview(t.Context(), c, Review{}, []string{"first-slot", "second-slot"}, 2, func(ctx context.Context, a ReviewAssignment) (ReviewResult, error) {
				result, err := reviewApproval(ctx, a)
				result.Worker = worker
				if worker != "one-worker" && a.Flow {
					result.Worker = "independent"
				}
				return result, err
			})
			if err == nil || r.Approved(c) {
				t.Fatal("assignment labels substituted for independent authenticated workers")
			}
		})
	}
}

func TestFindingRequiresNewAnswerEvenAfterAnUnrelatedEdit(t *testing.T) {
	c := reviewFixture(t)
	people := []string{"one", "two", "three"}
	first, err := RunReview(t.Context(), c, Review{}, people, 2, func(ctx context.Context, a ReviewAssignment) (ReviewResult, error) {
		r, _ := reviewApproval(ctx, a)
		if a.Area == "guide" {
			r.Approved = false
			r.Findings = []ReviewFinding{{"guide", "example", "Wrong command"}}
		}
		return r, nil
	})
	if err != nil || len(first.Findings) != 1 {
		t.Fatal(err)
	}
	for _, edit := range []string{"source", "author", "commit", "unchanged"} {
		next := reviewFixture(t)
		switch edit {
		case "unchanged":
		case "author":
			next.Authors = append(next.Authors, "new-agent")
		case "source":
			next.SourceDelta = "changed"
		default:
			next.Commit = "new"
		}
		next.Digest = next.digest()
		var reviewed bool
		review, err := RunReview(t.Context(), next, first, people, 1, func(ctx context.Context, a ReviewAssignment) (ReviewResult, error) {
			if a.Area == "guide" {
				reviewed = true
				for _, old := range first.Assignments {
					if old.ID == a.ID {
						t.Error("reused a previous request")
					}
				}
				if !slices.Equal(a.Recheck, first.Findings) {
					t.Error("lost finding")
				}
			}
			return reviewApproval(ctx, a)
		})
		if edit != "source" {
			if err != nil || reviewed || review.Approved(next) || !slices.Equal(review.Findings, first.Findings) {
				t.Fatal("unchanged work lost its finding", edit, err)
			}
			continue
		}
		if err != nil || !reviewed || !review.Approved(next) {
			t.Fatal(edit, err)
		}
	}
}

func TestRevertedReviewRestoresOnlyRejectedFindings(t *testing.T) {
	ctx := t.Context()
	c := reviewFixture(t)
	people := []string{"one", "two", "three"}
	first, err := RunReview(ctx, c, Review{}, people, 3, func(ctx context.Context, a ReviewAssignment) (ReviewResult, error) {
		r, _ := reviewApproval(ctx, a)
		if a.Area == "guide" {
			r.Approved = false
			r.Findings = []ReviewFinding{{"guide", "syntax", "Wrong command"}}
		}
		return r, nil
	})
	if err != nil || !first.rejected() {
		t.Fatal("missing initial rejection", err)
	}
	rejected := first.Assignments[0]
	if rejected.Area != "guide" {
		t.Fatal("expected guide first")
	}
	waived := first.snapshot()
	waived.applyOverrides(map[string]string{findingID(rejected.ID, first.Findings[0]): rejected.ID})
	if !waived.Approved(c) {
		t.Fatal("waiver did not release the verdict")
	}
	unrelated := reviewFixture(t)
	unrelated.Files["test.config"] = "changed"
	for _, o := range unrelated.Outputs {
		if o.ID == "tests" {
			o.Evidence["check"] = "rechecked"
		}
	}
	unrelated.Digest = unrelated.digest()
	reopened, err := resumeReview(unrelated, waived)
	if err != nil || !slices.Equal(reopened.Assignments[0].Recheck, first.Findings) {
		t.Fatal("waived finding omitted from changed work", err)
	}

	b := reviewFixture(t)
	b.Commit = "second"
	b.Files[guideFile] = "fixed"
	for _, o := range b.Outputs {
		if o.ID == "guide" {
			o.Evidence["check"] = "retested"
		}
	}
	b.Digest = b.digest()
	var interrupted Review
	approved, err := RunReview(ctx, b, first, people, 3, reviewApproval, func(_ context.Context, r Review) error {
		if interrupted.Digest == "" {
			interrupted = r
		}
		return nil
	})
	if err != nil || !approved.Approved(b) || interrupted.Approved(b) {
		t.Fatal("repair did not complete", err)
	}
	for _, prior := range []Review{interrupted, approved} {
		for _, changed := range []bool{false, true} {
			next := reviewFixture(t)
			if changed {
				next.Commit = "back"
				next.Authors = []string{"another"}
				next.Outputs[0].Authors = []string{"new-author"}
				next.Digest = next.digest()
			}
			held, err := RunReview(ctx, next, prior, nil, 0, nil)
			if err != nil || !held.valid() || held.Candidate.Digest != next.Digest || !held.rejected() || !slices.Equal(held.Findings, first.Findings) || len(held.Restored) != 1 {
				t.Fatal("reversion did not retain the finding", err, held.Findings)
			}
			old := held.Restored[0]
			overrides := map[string]string{findingID(old.Assignment, old.Findings[0]): old.Assignment}
			resumed, err := runReview(ctx, next, held, people, 3, false, overrides, func(ctx context.Context, a ReviewAssignment) (ReviewResult, error) {
				for _, original := range first.Assignments {
					if a.ID == original.ID {
						t.Error("replayed an assignment from before the repair", a.Area)
					}
				}
				return reviewApproval(ctx, a)
			})
			if err != nil || !resumed.Approved(next) || resumed.rejected() {
				t.Fatal("waiver did not permit the remaining independent checks", err)
			}
		}
	}
}
