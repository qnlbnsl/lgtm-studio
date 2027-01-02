package repositoryimport

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/importlimits"
	"google.golang.org/protobuf/proto"
)

var errUnavailable = errors.New("review input unavailable")

// CheckImportAnswer validates a submission without opening a checkout.
// The tool runs against the frozen dispatch. The lead may be editing its
// checkout, or the assignment may be running on a different machine.
func CheckImportAnswer(op *link.CheckImportAnswer, data []byte) (*link.CheckedImportAnswer, error) {
	var req link.ImportReviewSubmission
	sum := sha256.Sum256(data)
	if op.GetProjectId() == "" || len(data) > importlimits.InventoryBytes || uint64(len(data)) != op.Size || !bytes.Equal(op.Sha256, sum[:]) || proto.Unmarshal(data, &req) != nil || req.Answer == nil {
		return nil, ErrReviewResult
	}
	var review Review
	if json.Unmarshal(req.PreviousReview, &review) != nil || !review.valid() ||
		review.Candidate.Project != op.ProjectId || review.Candidate.Commit != req.Commit {
		return nil, ErrReviewResult
	}
	out := &link.CheckedImportAnswer{Commit: req.Commit, Manifest: review.Candidate.Digest}
	answer := req.Answer
	switch {
	case answer.Stopped:
		out.Problem = "The reviewer has been stopped."
	case !review.independent(answer.Reviewer):
		out.Problem = "The reviewer must be independent of the work under review."
	case slices.ContainsFunc(review.Assignments, func(r ReviewRecord) bool {
		return r.Result != nil && r.Result.Candidate == out.Manifest && r.Result.Worker == answer.Reviewer
	}):
		out.Problem = "This reviewer already answered another assignment on the candidate."
	default:
		out.Problem = "The assignment is not pending on this candidate."
		for _, record := range review.Assignments {
			if record.ID == "" || answer.Assignment != record.ID || record.Result != nil {
				continue
			}
			result, err := evaluateAnswer(review.assignment(record), answer)
			switch {
			case errors.Is(err, errUnavailable):
				// The tool accepts an explicit abstention. Delivery still waits.
				out.Problem = ""
			case err != nil:
				out.Problem = err.Error()
			case !review.accepts(record, result):
				out.Problem = "The result does not belong to this assignment."
			default:
				out.Problem = ""
			}
			break
		}
	}
	return out, nil
}

// All paths use the same typed submission. A stopped reviewer can leave
// an objection but cannot approve a candidate. Notes never cast a vote.
func evaluateAnswer(a ReviewAssignment, answer *link.ImportReviewAnswer) (ReviewResult, error) {
	refuse := func(reason string) (ReviewResult, error) {
		return ReviewResult{}, fmt.Errorf("%w: %s: %s", ErrReviewResult, a.Area, reason)
	}
	v := answer.GetVerdict()
	if answer.GetStopped() && (v == nil || v.GetApproved() || len(v.Findings) == 0) {
		return ReviewResult{}, fmt.Errorf("%w: %w. The owner stopped the reviewer for %s. Only the owner can retry.", ErrReviewResult, errUnavailable, a.Area)
	}
	if v == nil {
		return refuse("No verdict was submitted. Use submit_import_review.")
	}
	if answer.Assignment != a.ID || v.Assignment != a.ID || v.Candidate != a.Candidate || v.Commit != a.Commit {
		return refuse("The assignment, candidate or commit does not match the frozen review.")
	}
	if !reviewKey(answer.Reviewer) {
		return refuse("Missing reviewer identity.")
	}
	for _, note := range v.Notes {
		if !utf8Text(note) {
			return refuse("Each note must be nonempty and at most 4096 bytes.")
		}
	}
	if v.Unavailable != "" {
		if !utf8Text(v.Unavailable) || v.Approved != nil || len(v.Checks)+len(v.Findings)+len(v.Fixes) != 0 {
			return refuse("Give a nonempty unavailable reason of at most 4096 bytes and omit approved, checks, findings and fixes.")
		}
		return ReviewResult{}, fmt.Errorf("%w: %w for %s. %s", ErrReviewResult, errUnavailable, a.Area, v.Unavailable)
	}
	if v.Approved == nil {
		return refuse("Set approved to true or false, or give an unavailable reason.")
	}
	if v.GetApproved() && len(v.Findings)+len(v.Fixes) > 0 {
		return refuse("An approval cannot include findings or fixes.")
	}
	if !v.GetApproved() && len(v.Findings) == 0 {
		return refuse("A rejection requires at least one finding with output, key and detail.")
	}
	if len(v.Findings) > maxItems || len(v.Fixes) > maxItems {
		return refuse("Too many findings or fixes.")
	}

	result := ReviewResult{Assignment: a.ID, Candidate: a.Candidate, Reviewer: a.Reviewer, Worker: answer.Reviewer,
		Approved: v.GetApproved(), Checks: map[string]string{}, Notes: slices.Clone(v.Notes)}
	outputs := map[string]ReviewOutput{}
	for _, output := range a.Outputs {
		outputs[output.ID] = output
	}
	if a.Flow {
		outputs[setupFile] = ReviewOutput{ID: setupFile}
	}
	for _, check := range v.Checks {
		output, ok := outputs[check.GetOutput()]
		if !ok {
			return refuse("Each check must name an assigned output.")
		}
		if _, duplicate := result.Checks[output.ID]; duplicate {
			return refuse("Duplicate check for " + output.ID + ".")
		}
		if !specificCheck(output, check.Detail) {
			return refuse("Give a specific observation for " + output.ID + " naming its ID, a file or an evidence key.")
		}
		result.Checks[output.ID] = check.Detail
	}
	if result.Approved {
		for _, output := range a.Outputs {
			if result.Checks[output.ID] == "" {
				return refuse("Missing a check of " + output.ID + ".")
			}
		}
		if a.Flow && result.Checks[setupFile] == "" {
			return refuse("Missing a check of " + setupFile + ".")
		}
		observed := map[string]bool{}
		for _, path := range answer.ObservedPreviews {
			observed[path] = true
		}
		for _, path := range a.Previews {
			if !observed[path] {
				return refuse("Missing a saved preview observation for " + path + ".")
			}
		}
	}
	found := map[string]bool{}
	for _, finding := range v.Findings {
		if !reviewKey(finding.GetKey()) || !utf8Text(finding.GetDetail()) {
			return refuse("Give each finding a nonempty key of up to 256 bytes without surrounding spaces or control characters. Supply a nonempty detail of up to 4096 bytes.")
		}
		if _, ok := outputs[finding.Output]; !ok && !(a.Flow && slices.ContainsFunc(a.Recheck, func(old ReviewFinding) bool {
			return old.Output == finding.Output && old.Key == finding.Key
		})) {
			ids := slices.Sorted(maps.Keys(outputs))
			message := "Name an assigned output. Valid identifiers include"
			for _, id := range ids {
				quoted := fmt.Sprintf(" %q", id)
				if len(message)+len(quoted) > 700 {
					message += " … See the assigned outputs in your brief or its paged record"
					break
				}
				message += quoted
			}
			message += "."
			if a.Flow {
				message += " You can also repeat the output and key of an integration recheck."
			}
			return refuse(message)
		}
		found[finding.Output] = true
		result.Findings = append(result.Findings, ReviewFinding{Output: finding.Output, Key: finding.Key, Detail: finding.Detail})
	}
	for _, fix := range v.Fixes {
		if !found[fix.GetOutput()] || !reviewKey(fix.GetTarget()) || !utf8Text(fix.GetProposal()) {
			return refuse("Each fix must name an output with a finding, a target and a nonempty proposal of up to 4096 bytes.")
		}
		result.Fixes = append(result.Fixes, ReviewFix{Output: fix.Output, Target: fix.Target, Proposal: fix.Proposal, Digest: proposalDigest(fix.Proposal)})
	}
	return result, nil
}

func specificCheck(output ReviewOutput, detail string) bool {
	if !utf8Text(detail) {
		return false
	}
	text := strings.TrimSpace(detail)
	if _, bareKey := output.Evidence[text]; bareKey || text == output.ID || slices.Contains(output.Files, text) {
		return false
	}
	names := func(key string) bool { return key != "" && strings.Contains(detail, key) }
	if names(output.ID) || slices.ContainsFunc(output.Files, names) {
		return true
	}
	for key := range output.Evidence {
		if names(key) {
			return true
		}
	}
	return false
}
