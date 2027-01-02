package repositoryimport

import "slices"

// Keep only the rejected observations when moving away from a candidate.
// A return to the same work restores them without copying old file lists,
// approvals or waivers into the review of a different manifest.
type pastRejection struct {
	Assignment, Area, Worker string
	Findings                 []ReviewFinding
	Fixes                    []ReviewFix
	Notes                    []string
}

func workKey(c Candidate) string {
	c.Commit, c.Digest, c.Authors = "", "", nil
	c.Outputs = slices.Clone(c.Outputs)
	for i := range c.Outputs {
		c.Outputs[i].Authors = nil
	}
	return manifestDigest(c)
}

func (r *Review) restoreRejections(prior Review) {
	if prior.Digest == "" {
		return
	}
	r.History = make(map[string][]pastRejection, len(prior.History))
	for key, old := range prior.History {
		r.History[key] = old
	}
	previous := slices.Clone(prior.Restored)
	for _, record := range prior.Assignments {
		if record.Result != nil && len(record.Result.Findings) > 0 {
			previous = append(previous, pastRejection{
				Assignment: record.ID, Area: record.Area, Worker: record.Result.Worker,
				Findings: record.Result.Findings, Fixes: record.Result.Fixes, Notes: record.Result.Notes,
			})
		}
	}
	if len(previous) > 0 {
		r.History[workKey(prior.Candidate)] = previous
	}
	if len(r.History) > 0 {
		key := workKey(r.Candidate)
		r.Restored = r.History[key]
		delete(r.History, key)
	}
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
