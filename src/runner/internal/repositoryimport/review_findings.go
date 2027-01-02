package repositoryimport

import (
	"maps"
	"slices"
)

// Save rejected observations when moving away from a candidate.
// A return to the same work restores them without copying old file lists,
// approvals or waivers into the review of a different manifest.
type pastRejection struct {
	Assignment, Area, Worker string
	Evidence                 map[string]string
	Findings                 []ReviewFinding
	Fixes                    []ReviewFix
	Notes                    []string
}

// Keep exact rejections across detours, including a return to older
// evidence. Recheck holds only the objections still open on departure.
type reviewHistory struct {
	Rejected []pastRejection
	Recheck  []ReviewFinding
}

func workKey(c Candidate) string {
	c.Commit, c.Digest, c.Authors = "", "", nil
	if c.SetupDigest != "" {
		c.Files = maps.Clone(c.Files)
		c.Files[setupFile] = c.SetupDigest
	}
	// Find the same work first. Compare each affected output's evidence
	// separately so an unrelated rerun cannot reopen a rejection.
	c.Outputs = slices.Clone(c.Outputs)
	for i, o := range c.Outputs {
		c.Outputs[i] = ReviewOutput{ID: o.ID, Files: o.Files, Omission: o.Omission}
	}
	return manifestDigest(c)
}

func (r *Review) restoreHistory(prior Review) []ReviewFinding {
	if prior.Digest == "" {
		return nil
	}
	r.History = make(map[string]reviewHistory, len(prior.History))
	for key, old := range prior.History {
		r.History[key] = old
	}
	priorKey := workKey(prior.Candidate)
	previous := r.History[priorKey]
	previous.Rejected = slices.Clone(previous.Rejected)
	previous.Recheck = prior.originalFindings()
	outputs := outputsByID(prior.Candidate)
	for _, record := range prior.Assignments {
		if record.Result != nil && len(record.Result.Findings) > 0 {
			evidence := map[string]string{}
			for _, f := range record.Result.Findings {
				if _, ok := evidence[f.Output]; !ok {
					evidence[f.Output] = manifestDigest(outputs[f.Output].Evidence)
				}
			}
			previous.Rejected = append(previous.Rejected, pastRejection{
				Assignment: record.ID, Area: record.Area, Worker: record.Result.Worker,
				Evidence: evidence, Findings: record.Result.Findings, Fixes: record.Result.Fixes, Notes: record.Result.Notes,
			})
		}
	}
	if len(previous.Rejected)+len(previous.Recheck) > 0 {
		r.History[priorKey] = previous
	}
	if len(r.History) == 0 {
		return nil
	}
	key := workKey(r.Candidate)
	restored := r.History[key]
	// A changed receipt needs an independent recheck. resumeReview
	// excludes the findings still backed by the same rejected evidence.
	pending := restored.Recheck
	if len(restored.Rejected) == 0 {
		delete(r.History, key)
		return pending
	}
	restored.Recheck = nil
	r.History[key] = restored
	current := outputsByID(r.Candidate)
	digests := map[string]string{}
	for _, old := range restored.Rejected {
		matches := func(id string) bool {
			if _, ok := digests[id]; !ok {
				digests[id] = manifestDigest(current[id].Evidence)
			}
			return old.Evidence[id] == digests[id]
		}
		old.Findings = slices.DeleteFunc(slices.Clone(old.Findings), func(f ReviewFinding) bool { return !matches(f.Output) })
		if len(old.Findings) == 0 {
			continue
		}
		old.Fixes = slices.DeleteFunc(slices.Clone(old.Fixes), func(f ReviewFix) bool { return !matches(f.Output) })
		r.Restored = append(r.Restored, old)
	}
	return pending
}

func findingID(assignment string, f ReviewFinding) string {
	return manifestDigest([]any{assignment, f})
}

// Only the coordinator can supply owner decisions. A reviewer cannot
// create a waiver, and a decision cannot pre-authorize a future reply.
func (r *Review) applyOverrides(ids map[string]string) {
	if len(ids) == 0 {
		return
	}
	match := func(assignment string, findings []ReviewFinding) {
		for _, f := range findings {
			id := findingID(assignment, f)
			if ids[id] == assignment && assignment != "" {
				if r.Waived == nil {
					r.Waived = map[string]bool{}
				}
				r.Waived[id] = true
			}
		}
	}
	for _, old := range r.Restored {
		match(old.Assignment, old.Findings)
	}
	for _, record := range r.Assignments {
		if record.Result != nil && !record.Result.Approved {
			match(record.ID, record.Result.Findings)
		}
	}
	r.summarize()
}

// Keep the original result in the journal. A suggestion still applies
// only if at least one open finding names its output.
func (r Review) remaining(result ReviewResult) ReviewResult {
	if len(r.Waived) == 0 || len(result.Findings) == 0 {
		return result
	}
	open := map[string]bool{}
	result.Findings = slices.DeleteFunc(slices.Clone(result.Findings), func(f ReviewFinding) bool {
		if r.Waived[findingID(result.Assignment, f)] {
			return true
		}
		open[f.Output] = true
		return false
	})
	result.Fixes = slices.DeleteFunc(slices.Clone(result.Fixes), func(f ReviewFix) bool { return !open[f.Output] })
	return result
}

func (r Review) overridden(result ReviewResult) bool {
	return !result.Approved && len(result.Findings) > 0 && len(r.remaining(result).Findings) == 0
}

func (old pastRejection) result() ReviewResult {
	return ReviewResult{Assignment: old.Assignment, Worker: old.Worker, Findings: old.Findings, Fixes: old.Fixes, Notes: old.Notes}
}

// A decision applies only to the old manifest. Rebuild the unfiltered
// objections on a copy so a new reviewer sees even waived findings.
func (r Review) originalFindings() []ReviewFinding {
	if len(r.Waived) > 0 {
		r.Waived = nil
		r.summarize()
	}
	return r.Findings
}
