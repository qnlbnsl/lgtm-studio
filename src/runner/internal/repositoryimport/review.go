package repositoryimport

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strings"
	"unicode/utf8"
)

var (
	ErrReviewers     = errors.New("independent reviewers unavailable")
	ErrReviewResult  = errors.New("invalid or stale import review result")
	ErrStaleEvidence = errors.New("an affected output still uses earlier check evidence")
)

// ReviewAssignment names one isolated inspection of the same frozen commit.
// Files and Outputs include only the assigned evidence, except for the
// integration assignment that follows the complete delivery flow.
type ReviewAssignment struct {
	ID, Project, Source, Scope, Commit, Candidate, Reviewer, Area string
	Flow                                                          bool
	Previews                                                      []string
	Recheck                                                       []ReviewFinding
	Outputs                                                       []ReviewOutput
	Files                                                         map[string]string
}

type ReviewFinding struct{ Output, Key, Detail string }

// Reviewers propose a bounded patch in isolation. The lead integrates
// selected changes through the original writer before a new review.
type ReviewFix struct{ Output, Target, Proposal, Digest string }

type ReviewConflict struct {
	Target    string
	Proposals []ReviewFix
}

type ReviewResult struct {
	Worker                          string
	Checks                          map[string]string
	Notes                           []string
	Assignment, Reviewer, Candidate string
	Approved                        bool
	Findings                        []ReviewFinding
	Fixes                           []ReviewFix
}

type ReviewRecord struct {
	Area, ID, Reviewer string
	Attempt            int
	Recheck            []ReviewFinding
	Result             *ReviewResult
}

// Review is the durable value for a single candidate and its assignments.
// Carried results retain the original candidate and reviewer identities.
// A digest detects changes to a trusted journal. Dispatch must authenticate
// the assigned reviewer independently of the fields supplied in a reply.
type Review struct {
	Candidate     Candidate
	Round         uint64
	Assignments   []ReviewRecord
	RepairAuthors []string
	History       map[string][]pastRejection `json:",omitempty"`
	Restored      []pastRejection            `json:",omitempty"`
	Waived        map[string]bool            `json:",omitempty"`

	Findings        []ReviewFinding
	Fixes           []ReviewFix
	Conflicts       []ReviewConflict
	Verdict, Digest string
}

func (r Review) digest() string {
	r.Digest = ""
	return manifestDigest(r)
}

func (r Review) valid() bool { return r.Candidate.valid() && r.Digest == r.digest() }

// Approved must be checked against the candidate about to be delivered.
func (r Review) Approved(c Candidate) bool {
	return r.Verdict != "" && c.valid() && r.Candidate.Digest == c.Digest && r.valid() && r.Verdict == r.verdict()
}

func (r Review) verdict() string {
	if len(r.Findings)+len(r.Fixes)+len(r.Conflicts) != 0 {
		return ""
	}
	areas := map[string]bool{flowArea: true}
	for _, o := range r.Candidate.Outputs {
		areas[o.Area] = true
	}
	reviewers := map[string]bool{}
	for _, record := range r.Assignments {
		reply := record.Result
		if !areas[record.Area] || reply == nil || (!reply.Approved && !r.overridden(*reply)) || reply.Assignment != record.ID || reply.Reviewer != record.Reviewer {
			return ""
		}
		delete(areas, record.Area)
		// Slots route work. When the dispatch layer supplied an authenticated
		// worker, count and check that identity for independence.
		worker := reply.Worker
		if worker == "" {
			worker = record.Reviewer
		}
		if reply.Candidate == r.Candidate.Digest && !r.independent(worker) {
			return ""
		}
		reviewers[worker] = true
	}
	if len(areas) != 0 || len(reviewers) < 2 {
		return ""
	}
	return manifestDigest(struct {
		Candidate string
		Approvals []ReviewRecord
		Waived    map[string]bool `json:",omitempty"`
	}{r.Candidate.Digest, r.Assignments, r.Waived})
}

// The progress callback, dispatch functions and coordinator must never
// share mutable journal data, including nested evidence and proposal slices.
func (r Review) snapshot() Review {
	data, err := json.Marshal(r)
	if err != nil {
		panic(err)
	}
	var out Review
	if err = json.Unmarshal(data, &out); err != nil {
		panic(err)
	}
	return out
}

func (r Review) assignment(record ReviewRecord) ReviewAssignment {
	c := r.Candidate
	a := ReviewAssignment{Recheck: slices.Clone(record.Recheck), ID: record.ID, Project: c.Project, Source: c.Source, Scope: c.Scope, Commit: c.Commit, Candidate: c.Digest, Reviewer: record.Reviewer, Area: record.Area, Flow: record.Area == flowArea, Files: map[string]string{}}
	if a.Area == "interface" {
		a.Previews = slices.Clone(c.Previews)
	}
	if a.Flow {
		a.Files = maps.Clone(c.Files)
	}
	for _, o := range c.Outputs {
		if a.Flow || o.Area == record.Area {
			a.Outputs = append(a.Outputs, cloneOutput(o))
			for _, file := range o.Files {
				a.Files[file] = c.Files[file]
			}
		}
	}
	return a
}

func (r Review) independent(worker string) bool {
	if !reviewKey(worker) || slices.Contains(r.Candidate.Authors, worker) || slices.Contains(r.RepairAuthors, worker) {
		return false
	}
	for _, o := range r.Candidate.Outputs {
		if slices.Contains(o.Authors, worker) {
			return false
		}
	}
	return true
}

func (r Review) accepts(record ReviewRecord, result ReviewResult) bool {
	if result.Worker != "" && !r.independent(result.Worker) {
		return false
	}
	if result.Assignment != record.ID || result.Candidate != r.Candidate.Digest || result.Reviewer != record.Reviewer {
		return false
	}
	if result.Approved {
		return len(result.Findings)+len(result.Fixes) == 0
	}
	if len(result.Findings) == 0 || len(result.Findings) > maxItems || len(result.Fixes) > maxItems {
		return false
	}
	outputs := outputsByID(r.Candidate)
	found := map[string]bool{}
	for _, f := range result.Findings {
		o, ok := outputs[f.Output]
		restated := record.Area == flowArea && slices.ContainsFunc(record.Recheck, func(old ReviewFinding) bool { return old.Output == f.Output && old.Key == f.Key })
		if !restated && !(record.Area == flowArea && f.Output == setupFile) && (!ok || record.Area != flowArea && record.Area != o.Area) || !reviewKey(f.Key) || !utf8Text(f.Detail) {
			return false
		}
		found[f.Output] = true
	}
	for _, fix := range result.Fixes {
		if !found[fix.Output] || !reviewKey(fix.Target) || !utf8Text(fix.Proposal) || fix.Digest != proposalDigest(fix.Proposal) {
			return false
		}
	}
	return true
}

func utf8Text(text string) bool {
	return len(text) <= 4096 && strings.TrimSpace(text) != "" && !strings.ContainsRune(text, 0) && utf8.ValidString(text)
}

// Use assignment order, not arrival order, for duplicate findings and fixes.
// Distinct proposals to one target remain visible and block the verdict.
func (r *Review) summarize() {
	r.Findings = nil
	r.Fixes = nil
	r.Conflicts = nil
	findings := map[ReviewFinding]bool{}
	proposals := map[string]map[string]ReviewFix{}
	collect := func(result ReviewResult) {
		for _, f := range result.Findings {
			if !findings[f] {
				r.Findings = append(r.Findings, f)
				findings[f] = true
			}
		}
		for _, f := range result.Fixes {
			if proposals[f.Target] == nil {
				proposals[f.Target] = map[string]ReviewFix{}
			}
			proposals[f.Target][f.Digest] = f
		}
	}

	for _, a := range r.Assignments {
		if a.Result != nil {
			collect(r.remaining(*a.Result))
		} else {
			collect(ReviewResult{Findings: a.Recheck})
		}
	}
	for _, old := range r.Restored {
		collect(r.remaining(old.result()))
	}
	for _, target := range slices.Sorted(maps.Keys(proposals)) {
		variants := proposals[target]
		var fixes []ReviewFix
		for _, digest := range slices.Sorted(maps.Keys(variants)) {
			fixes = append(fixes, variants[digest])
		}
		if len(fixes) == 1 {
			r.Fixes = append(r.Fixes, fixes[0])
		} else {
			r.Conflicts = append(r.Conflicts, ReviewConflict{Target: target, Proposals: fixes})
		}
	}
	r.Verdict = r.verdict()
	r.Digest = r.digest()
}

// Findings can include an earlier concern waiting to be rechecked.
// Only a completed assignment can reject the current candidate.
func (r Review) rejected() bool {
	return slices.ContainsFunc(r.Restored, func(old pastRejection) bool {
		return len(r.remaining(old.result()).Findings) > 0
	}) || slices.ContainsFunc(r.Assignments, func(a ReviewRecord) bool {
		return a.Result != nil && len(r.remaining(*a.Result).Findings) > 0
	})
}

func resumeReview(c Candidate, prior Review) (Review, error) {
	if !c.valid() {
		return Review{}, ErrCandidate
	}
	if prior.Digest != "" {
		if !prior.valid() || prior.Candidate.Project != c.Project {
			return Review{}, ErrReviewResult
		}
		if prior.Candidate.Digest == c.Digest {
			return prior.snapshot(), nil
		}
	} else if prior.Candidate.Digest != "" || len(prior.Assignments) > 0 {
		return Review{}, ErrReviewResult
	}
	r := Review{Candidate: c, Round: prior.Round + 1, RepairAuthors: slices.Clone(prior.RepairAuthors)}
	r.restoreRejections(prior)
	recheck := map[string][]ReviewFinding{}
	areas := map[string]bool{flowArea: true}
	redo := map[string]bool{flowArea: true}
	if !slices.Equal(prior.Candidate.Previews, c.Previews) {
		redo["interface"] = true
	}
	old, now := outputsByID(prior.Candidate), outputsByID(c)
	for _, id := range Affected(prior.Candidate, c) {
		redo[now[id].Area] = true
		if prev, ok := old[id]; ok {
			redo[prev.Area] = true
			// Only the file owner supplies direct evidence. A dependent
			// gets another inspection, even if its own files did not move.
			direct := !slices.Equal(prev.Files, now[id].Files) || slices.ContainsFunc(now[id].Files, func(path string) bool { return prior.Candidate.Files[path] != c.Files[path] })
			if direct && len(now[id].Evidence) > 0 && maps.Equal(prev.Evidence, now[id].Evidence) && c.Scope == prior.Candidate.Scope && c.Source == prior.Candidate.Source && c.SourceDelta == prior.Candidate.SourceDelta {
				return Review{}, ErrStaleEvidence
			}
		}
	}
	for id, o := range old {
		if _, present := now[id]; !present {
			redo[o.Area] = true
		}
	}
	for _, o := range c.Outputs {
		areas[o.Area] = true
	}
	// An edit outside the named output can resolve a finding. Only a
	// new independent answer can close it. Keep it visible until then.
	restored := map[ReviewFinding]bool{}
	for _, old := range r.Restored {
		for _, finding := range old.Findings {
			restored[finding] = true
		}
	}
	for _, finding := range prior.originalFindings() {
		if restored[finding] {
			// The original objection already blocks this exact work.
			continue
		}
		area := flowArea
		if o, ok := now[finding.Output]; ok {
			area = o.Area
		}
		redo[area] = true
		recheck[area] = append(recheck[area], finding)
	}
	carried := map[string]ReviewRecord{}
	for _, a := range prior.Assignments {
		if a.Result == nil {
			continue
		}
		if len(a.Result.Fixes) > 0 {
			author := a.Result.Worker
			if author == "" {
				author = a.Reviewer
			}
			r.RepairAuthors = append(r.RepairAuthors, author)
		}
		worker := a.Result.Worker
		if worker == "" {
			worker = a.Reviewer
		}
		if !redo[a.Area] && areas[a.Area] && a.Result.Approved && r.independent(worker) {
			carried[a.Area] = a
		}
	}
	r.RepairAuthors = sortedCopy(r.RepairAuthors)
	for _, area := range slices.Sorted(maps.Keys(areas)) {
		record, ok := carried[area]
		if !ok {
			record = ReviewRecord{Area: area, Recheck: recheck[area]}
		}
		r.Assignments = append(r.Assignments, record)
	}
	if len(r.Restored) > 0 {
		r.summarize()
	}
	return r.snapshot(), nil
}

func (r Review) participants(reviewers []string) ([]string, []int) {
	excluded := map[string]bool{}
	for _, id := range r.Candidate.Authors {
		excluded[id] = true
	}
	for _, o := range r.Candidate.Outputs {
		for _, id := range o.Authors {
			excluded[id] = true
		}
	}
	for _, id := range r.RepairAuthors {
		excluded[id] = true
	}
	available := slices.DeleteFunc(sortedCopy(reviewers), func(id string) bool { return excluded[id] || !reviewKey(id) })
	var pending []int
	for i, a := range r.Assignments {
		if a.Result == nil {
			pending = append(pending, i)
		}
	}
	return available, pending
}

// RunReview dispatches independent inspections in bounded parallel batches.
// The optional journal receives a detached snapshot before each batch and
// after each result. An interrupted caller resumes with the last snapshot.
// A callback failure leaves the affected assignment open for a fresh attempt.
// Findings are a review outcome, not a dispatch error.
func RunReview(ctx context.Context, c Candidate, prior Review, reviewers []string, capacity int,
	dispatch func(context.Context, ReviewAssignment) (ReviewResult, error), progress ...func(context.Context, Review) error) (Review, error) {
	return runReview(ctx, c, prior, reviewers, capacity, false, nil, dispatch, progress...)
}

// An exchange completes already dispatched assignments. A direct retry
// instead gets fresh identities so late replies cannot be replayed.
func runReview(ctx context.Context, c Candidate, prior Review, reviewers []string, capacity int, dispatched bool, overrides map[string]string,
	dispatch func(context.Context, ReviewAssignment) (ReviewResult, error), progress ...func(context.Context, Review) error) (Review, error) {
	if err := ctx.Err(); err != nil {
		return prior, err
	}
	r, err := resumeReview(c, prior)
	if err != nil {
		return prior, err
	}
	r.applyOverrides(overrides)
	available, pending := r.participants(reviewers)
	// A valid rejection survives another reviewer's malformed or missing
	// reply. Finish the missing checks when there is a repair to inspect.
	if len(pending) == 0 || r.rejected() {
		return r, nil
	}
	used := map[string]int{}
	for _, record := range r.Assignments {
		if record.Result != nil {
			used[record.Reviewer]++
		}
	}
	slices.SortStableFunc(available, func(a, b string) int { return used[a] - used[b] })
	if dispatch == nil || capacity <= 0 || len(available) == 0 || len(available) == 1 && (len(used) == 0 || len(used) == 1 && used[available[0]] > 0) {
		return prior, ErrReviewers
	}
	last := prior
	checkpoint := func() error {
		r.summarize()
		for _, save := range progress {
			if save != nil {
				if err := save(ctx, r.snapshot()); err != nil {
					return err
				}
			}
		}
		last = r
		last.Assignments = slices.Clone(r.Assignments)
		return nil
	}
	type reply struct {
		index  int
		result ReviewResult
		err    error
	}
	var failures []error
	next := 0
	for batch := range slices.Chunk(pending, min(capacity, len(available))) {
		if err := ctx.Err(); err != nil {
			return last, err
		}
		for _, i := range batch {
			a := &r.Assignments[i]
			if dispatched && a.ID != "" {
				continue
			}
			a.Reviewer = available[next%len(available)]
			next++
			// Even an exact reversion gets a fresh round. No reply from
			// an earlier visit can complete one of these checks.
			a.Attempt++
			a.ID = manifestDigest([]any{c.Digest, r.Round, a.Area, a.Reviewer, a.Attempt})
		}
		if err := checkpoint(); err != nil {
			return last, err
		}
		answers := make(chan reply, len(batch))
		batchCtx, cancel := context.WithCancel(ctx)
		for _, i := range batch {
			a := r.assignment(r.Assignments[i])
			go func() {
				result, err := dispatch(batchCtx, a)
				result.Checks = maps.Clone(result.Checks)
				result.Notes = slices.Clone(result.Notes)
				result.Findings = slices.Clone(result.Findings)
				result.Fixes = slices.Clone(result.Fixes)
				answers <- reply{i, result, err}
			}()
		}
		var stop error
		for range batch {
			response := <-answers
			if stop != nil {
				continue
			}
			if ctx.Err() != nil {
				stop = ctx.Err()
				cancel()
				continue
			}
			a := &r.Assignments[response.index]
			switch {
			case response.err != nil:
				failures = append(failures, response.err)
			case !r.accepts(*a, response.result):
				failures = append(failures, ErrReviewResult)
			default:
				a.Result = &response.result
			}
			if stop = checkpoint(); stop != nil {
				cancel()
			}
		}
		cancel()
		if stop != nil {
			return last, stop
		}
	}
	if len(failures) == 0 && r.Verdict == "" && len(r.Findings) == 0 {
		return r, ErrReviewers
	}
	return r, errors.Join(failures...)
}
