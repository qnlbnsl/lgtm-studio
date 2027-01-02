package mockups

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/importlimits"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/board"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machinecalls"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/testruns"
	"google.golang.org/protobuf/proto"
)

// Each reviewer starts in its own checkout at the same immutable commit.
// Never use the lead's live folder for a candidate review.
func (s *Service) startReviewers(ctx context.Context, tx *store.Tx, project, lead, machine string, progress *link.ImportReviewProgress) error {
	var blocked, grant, key string
	var pending []byte
	if err := tx.QueryRow(ctx, `SELECT blocked_assignment,reviewer_grant,input_key,pending FROM import_candidate_reviews
 WHERE project_id=$1 AND manifest=$2 AND commit_id=$3 AND verdict='' AND problem='' FOR UPDATE`, project, progress.Manifest, progress.Commit).Scan(&blocked, &grant, &key, &pending); err != nil {
		return err
	}
	// A runner may disconnect before the terminal event is delivered.
	// On a retry the same frozen assignment can request one replacement,
	// preserving the other reviewers. Never override an explicit owner stop.
	if _, err := tx.Exec(ctx, `UPDATE import_review_workers SET answer='' WHERE project_id=$1 AND manifest=$2
 AND answer IS NULL AND worker_id IN (SELECT id FROM agents WHERE project_id=$1 AND role='reviewer'
 AND state IN ('failed','stopped') AND owner_stopped_start IS DISTINCT FROM start_id)`, project, progress.Manifest); err != nil {
		return err
	}
	var running int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM import_review_workers w JOIN agents a ON a.id=w.worker_id AND a.project_id=w.project_id
 WHERE w.project_id=$1 AND w.manifest=$2 AND w.answer IS NULL AND a.state IN ('starting','working')`, project, progress.Manifest).Scan(&running); err != nil {
		return err
	}
	for _, a := range progress.Assignments {
		var started bool
		if err := tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM import_review_workers WHERE project_id=$1 AND assignment_id=$2)", project, a.Id).Scan(&started); err != nil {
			return err
		}
		if started {
			continue
		}
		start := agents.WorkerStart{
			LeadID: lead, Queued: true, Role: web.AgentRole_AGENT_ROLE_REVIEWER,
			PermissionLevel:   web.PermissionLevel_PERMISSION_LEVEL_READ_ONLY,
			ReviewedSubjectID: lead, AssignmentLabel: "Import review · " + a.Area, Task: a.Brief,
			Complexity: link.WorkerComplexity_WORKER_COMPLEXITY_HIGH, ComplexityReason: "Verify the saved import against the source and independent evidence.",
			WorkArea: web.ModelWorkArea_MODEL_WORK_AREA_ANY,
			Review:   &agents.ReviewChoice{StartPoint: progress.Commit, SubjectAgent: lead},
		}
		if blocked == a.Id && grant != "" {
			start.UserModelGrantID = grant
			start.ReviewWork = projects.CandidateReviewWork(project, lead, key, a.Id, pending)
		}
		var worker agents.StartedWorker
		err := tx.Savepoint(ctx, func(child *store.Tx) error {
			var err error
			worker, err = s.StartImportReviewer(ctx, child, machine, start)
			return err
		})
		if err != nil {
			// The next completion makes room for queued assignments.
			var noPlace *agents.NoPlace
			if errors.As(err, &noPlace) {
				if running > 0 {
					return nil
				}
				return &projects.ReviewWait{Message: "Independent review needs a free reviewer place. Retry delivery when capacity returns."}
			}
			var refused *agents.WorkerRefusal
			needsVendor := errors.As(err, &refused) && refused.Kind == link.ToolRefusalKind_TOOL_REFUSAL_KIND_NO_OTHER_VENDOR
			grantChanged := start.UserModelGrantID != "" && store.DomainSentence(err) != ""
			if needsVendor || grantChanged {
				if _, err := tx.Exec(ctx, "UPDATE import_candidate_reviews SET blocked_assignment=$2,reviewer_grant='' WHERE project_id=$1", project, a.Id); err != nil {
					return err
				}
				return &projects.ReviewWait{Message: fmt.Sprintf("Independent review of %s at %s needs a reviewer from another vendor. Enable another eligible vendor in the runner's model settings and retry delivery, or call ask_owner with same_vendor_review true and reviewed_subject_id %q to allow one independent reviewer of the same vendor for this assignment. Studio rechecks the candidate before starting.", a.Area, progress.Commit, lead)}
			}
			if refused != nil {
				return &projects.ReviewWait{Message: "Independent candidate review is waiting. " + refused.Sentence + " Check the runner's model settings and retry delivery."}
			}
			return err
		}
		if blocked == a.Id {
			if _, err := tx.Exec(ctx, "UPDATE import_candidate_reviews SET blocked_assignment='',reviewer_grant='' WHERE project_id=$1", project); err != nil {
				return err
			}
		}
		if worker.ProjectID != project || worker.ID == lead || worker.ID == "" {
			return projects.ErrImportAuthority
		}
		if _, err := tx.Exec(ctx, `INSERT INTO import_review_workers(project_id,assignment_id,manifest,area,worker_id)
 VALUES($1,$2,$3,$4,$5)`, project, a.Id, progress.Manifest, a.Area, worker.ID); err != nil {
			return err
		}
		running++
	}
	return nil
}

// ImportReviewReply is called by the authenticated worker lifecycle. An old
// worker cannot answer for a new assignment. Only the last answer wakes the
// lead, which rechecks the actual branch before requesting the verdict.
func (s *Service) ImportReviewReply(ctx context.Context, tx *store.Tx, worker, answer string) (lead string, handled bool, err error) {
	var project string
	var stopped bool
	err = tx.QueryRow(ctx, `SELECT p.id,p.lead_agent_id,coalesce(a.owner_stopped_start=a.start_id,false) FROM import_review_workers r JOIN projects p ON p.id=r.project_id
 JOIN import_candidate_reviews c ON c.project_id=p.id AND c.manifest=r.manifest AND c.verdict='' AND c.problem=''
 JOIN agents a ON a.id=r.worker_id AND a.project_id=p.id AND a.started_by_agent_id=p.lead_agent_id
 WHERE r.worker_id=$1 AND a.role='reviewer' AND NOT p.archived AND NOT p.deleted AND p.import_status=1 FOR UPDATE OF p`, worker).Scan(&project, &lead, &stopped)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	if stopped {
		return "", true, nil
	}
	if len(answer) > 65536 || strings.ContainsRune(answer, 0) || !utf8.ValidString(answer) {
		answer = ""
	}
	updated, err := tx.Exec(ctx, "UPDATE import_review_workers SET answer=$2 WHERE worker_id=$1 AND answer IS NULL", worker, answer)
	if err != nil || updated.RowsAffected() == 0 {
		return "", true, err
	}
	var waiting bool
	err = tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM import_review_workers WHERE project_id=$1 AND answer IS NULL)", project).Scan(&waiting)
	if err != nil || waiting {
		return "", true, err
	}
	return lead, true, nil
}

// Summarize repeated parts without copying screenshots or the full drawing.
// The digest also binds groups and screens beyond the examples in the brief.
func reviewRepeatEvidence(progress *web.GetImportProgressResponse) (map[string]string, error) {
	data, err := proto.MarshalOptions{Deterministic: true}.Marshal(progress)
	if err != nil {
		return nil, err
	}
	e := map[string]string{"groups": fmt.Sprint(len(progress.UnresolvedFamilies)), "composition": fmt.Sprintf("%x", sha256.Sum256(data))}
	for i, f := range progress.UnresolvedFamilies[:min(24, len(progress.UnresolvedFamilies))] {
		// Quoting protects line boundaries. The runner treats this as data.
		name := reviewExcerpt(fmt.Sprintf("%d %.128s", i+1, f.Id))
		examples := strings.Join(f.Screens[:min(3, len(f.Screens))], ", ")
		brief := fmt.Sprintf("%q source %q screens %q", f.Reason, f.Source, examples)
		e[name] = reviewExcerpt(brief)
	}
	return e, nil
}

func reviewExcerpt(value string) string {
	value = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, value)
	if len(value) > 256 {
		value = value[:256]
		for !utf8.ValidString(value) {
			value = value[:len(value)-1]
		}
	}
	if strings.TrimSpace(value) == "" {
		return "Unspecified"
	}
	return strings.TrimSpace(value)
}

func reviewInputs(ctx context.Context, tx *store.Tx, project string, inv *web.RepositoryInventory, assets []string) (*link.ImportReviewRequest, string, error) {
	var lead, testing, definition, run, scope string
	if err := tx.QueryRow(ctx, `SELECT p.lead_agent_id,p.import_extras,o.testing,o.test_definition,o.run_id
 FROM projects p JOIN import_options o ON o.project_id=p.id WHERE p.id=$1`, project).Scan(&lead, &scope, &testing, &definition, &run); err != nil {
		return nil, "", err
	}
	req := &link.ImportReviewRequest{Commit: inv.Head, Reviewers: []string{"integration", "sources", "checks"}}
	rows, err := tx.Query(ctx, "SELECT id FROM agents WHERE project_id=$1 AND role<>'reviewer' ORDER BY id", project)
	if err != nil {
		return nil, "", err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, "", err
		}
		req.Authors = append(req.Authors, id)
	}
	if err := rows.Err(); err != nil {
		return nil, "", err
	}
	add := func(id, area string, files []string, evidence map[string]string) {
		req.Outputs = append(req.Outputs, &link.ImportReviewOutput{Id: id, Area: area, Files: files, Evidence: evidence})
	}
	digest := func(data string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(data))) }
	add("guide", "sources", []string{".lgtm/repository.md"}, map[string]string{"guide": digest(inv.RepositoryGuide)})
	// The review also covers the approved work and the actual submission.
	// Never turn a team handoff into an approval.
	work, err := tx.Query(ctx, `SELECT s.number,s.goal,coalesce((SELECT text FROM sprint_outputs o WHERE o.sprint_id=s.id AND o.phase_id='collect' AND NOT o.by_owner ORDER BY o.number DESC LIMIT 1),'') FROM sprints s WHERE s.project_id=$1 ORDER BY s.number`, project)
	if err != nil {
		return nil, "", err
	}
	defer work.Close()
	for work.Next() {
		var n int
		var goal, submission string
		if err := work.Scan(&n, &goal, &submission); err != nil {
			return nil, "", err
		}
		if strings.TrimSpace(submission) == "" {
			return nil, "", projects.ErrImportAuthority
		}
		add(fmt.Sprintf("submission-%d", n), "scope", nil, map[string]string{"submission": digest(goal + "\x00" + submission), "goal": reviewExcerpt(goal), "result": reviewExcerpt(submission)})
	}
	if err := work.Err(); err != nil {
		return nil, "", err
	}
	empty, err := tx.Query(ctx, `SELECT cell,source_commit,reason FROM import_empty_cells WHERE project_id=$1 ORDER BY cell`, project)
	if err != nil {
		return nil, "", err
	}
	defer empty.Close()
	for empty.Next() {
		var cell, commit, reason string
		if err := empty.Scan(&cell, &commit, &reason); err != nil {
			return nil, "", err
		}
		add("empty-"+digest(cell), "scope", nil, map[string]string{"empty interface": reviewExcerpt(cell), "source": commit, "reason": reviewExcerpt(reason), "receipt": digest(cell + "\x00" + commit + "\x00" + reason)})
	}
	if err := empty.Err(); err != nil {
		return nil, "", err
	}
	if len(assets) > 0 {
		files := slices.Clone(assets)
		slices.Sort(files)
		checks, err := board.CandidateInterfaceDigest(ctx, tx, project)
		if err != nil {
			return nil, "", err
		}
		drawing := map[string]string{"assets": digest(scope + "\x00" + string(inv.AssetIndex)), "checks": checks}
		add("drawing", "interface", slices.Compact(files), drawing)
		progress := new(web.GetImportProgressResponse)
		if err := compositionProgress(ctx, tx, project, progress); err != nil {
			return nil, "", err
		}
		drawing["linked"] = fmt.Sprint(progress.LinkedOccurrences)
		drawing["overrides"] = fmt.Sprint(progress.LocalOverrides)
		if len(progress.UnresolvedFamilies) > 0 {
			evidence, err := reviewRepeatEvidence(progress)
			if err != nil {
				return nil, "", err
			}
			add("reuse", "interface", nil, evidence)
		}
	}
	if testing != "" && !slices.Contains(inv.OutstandingParts, "tests") {
		evidence := map[string]string{"selection": testing, "definition": digest(definition)}
		if run != "" {
			summary, _, err := testruns.BaselineSummary(ctx, tx, run)
			if err != nil {
				return nil, "", err
			}
			evidence["run"] = run
			for i, line := range strings.Split(summary, "\n") {
				if len(line) > 256 || line == "" || line != strings.TrimSpace(line) || strings.IndexFunc(line, unicode.IsControl) >= 0 {
					line = digest(line)
				}
				evidence[fmt.Sprintf("baseline %d", i)] = line
			}
		}
		var files []string
		if inv.TestDefinition != nil {
			files = []string{".lgtm/tests.json"}
		}
		add("tests", "tests", files, evidence)
	}
	// A team submission or an empty cell describes the delivered artifacts.
	// Reopen its scope when any underlying receipt or selected artifact changes,
	// even if the original goal and submission text stay unchanged.
	var deps []string
	var artifacts link.ImportReviewRequest
	for _, o := range req.Outputs {
		if o.Area != "scope" {
			deps = append(deps, o.Id)
			artifacts.Outputs = append(artifacts.Outputs, o)
		}
	}
	raw, err := proto.MarshalOptions{Deterministic: true}.Marshal(&artifacts)
	if err != nil {
		return nil, "", err
	}
	receipt := fmt.Sprintf("%x", sha256.Sum256(raw))
	for _, o := range req.Outputs {
		if o.Area == "scope" {
			o.DependsOn = slices.Clone(deps)
			o.Evidence["artifacts"] = receipt
		}
	}
	for _, part := range inv.OutstandingParts {
		req.Outputs = append(req.Outputs, &link.ImportReviewOutput{Id: part, Area: "scope", Omission: "Deferred in the saved setup"})
	}
	return req, lead, nil
}

// Send compact evidence and authenticated answers. The server neither
// interprets the answers nor computes the assignment coverage or verdict.
func (s *Service) reviewExchange(ctx context.Context, tx *store.Tx, p place, project string, req *link.ImportReviewRequest) (*link.ImportReviewProgress, string, error) {
	data, err := proto.MarshalOptions{Deterministic: true}.Marshal(req)
	if err != nil {
		return nil, "", err
	}
	digest := sha256.Sum256(data)
	op, err := projects.AuthorizeImport(ctx, tx, projects.ImportInput{Project: project, Runner: p.machine, Checkout: p.checkout, Operation: fmt.Sprintf("review-%x", digest), Review: true, Digest: digest[:], Size: uint64(len(data))})
	if err != nil {
		return nil, "", err
	}
	result, err := s.call(ctx, p, machinecalls.Request{Call: &link.MachineCall{Kind: &link.MachineCall_PlanImport{PlanImport: op}}, Upload: data, Download: importlimits.PlanBytes})
	if err != nil {
		return nil, "", err
	}
	receipt := result.Reply.GetPlanImport()
	progress := new(link.ImportReviewProgress)
	if !importlimits.MatchesPlan(op, receipt, result.Data) || proto.Unmarshal(result.Data, progress) != nil || progress.Commit != req.Commit || progress.Manifest == "" {
		return nil, "", projects.ErrImportAuthority
	}
	if err := projects.CompleteImportOperation(ctx, tx, p.machine, p.checkout, receipt); err != nil {
		return nil, "", err
	}
	return progress, op.ScopeRevision, nil
}

func (s *Service) reviewCandidate(ctx context.Context, tx *store.Tx, p place, project string, inv *web.RepositoryInventory, assets []string) (string, error) {
	req, lead, err := reviewInputs(ctx, tx, project, inv, assets)
	if err != nil {
		return "", err
	}
	data, err := proto.MarshalOptions{Deterministic: true}.Marshal(req)
	if err != nil {
		return "", err
	}
	currentScope, err := projects.ReviewScope(ctx, tx, project, p.machine, p.checkout)
	if err != nil {
		return "", err
	}
	key := fmt.Sprintf("%x", sha256.Sum256(append(data, currentScope...)))
	var previous, review, pending []byte
	var oldKey, manifest, verdict, problem string
	err = tx.QueryRow(ctx, `SELECT input_key,manifest,previous_review,review,verdict,problem,pending
 FROM import_candidate_reviews WHERE project_id=$1 FOR UPDATE`, project).Scan(&oldKey, &manifest, &previous, &review, &verdict, &problem, &pending)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return "", err
	}
	// Completed findings belong to these inputs. Only an unanswered
	// assignment can be retried without a change to the candidate.
	explicitRetry := false
	if oldKey != key {
		if len(review) > 0 {
			previous = review
		}
	} else {
		if verdict != "" {
			return "", nil
		}
		if problem != "" {
			if len(pending) == 0 || len(review) != 0 {
				return problem, nil
			}
			if !board.ExplicitImportDelivery(ctx) {
				return "", projects.ErrImportReviewPending
			}
			explicitRetry = true
			if _, err := tx.Exec(ctx, `UPDATE import_candidate_reviews SET problem='',last_wait='' WHERE project_id=$1`, project); err != nil {
				return "", err
			}
		}
		// A resource limit can split one review over several batches. Keep
		// every answer until each assignment has an authenticated response.
		assignments := new(link.ImportReviewProgress)
		if proto.Unmarshal(pending, assignments) != nil || assignments.Manifest != manifest || assignments.Commit != inv.Head || len(assignments.Assignments) == 0 {
			return "", projects.ErrImportAuthority
		}
		if err := s.startReviewers(ctx, tx, project, lead, p.machine, assignments); err != nil {
			return "", err
		}
		rows, err := tx.Query(ctx, `SELECT assignment_id,worker_id,answer FROM import_review_workers WHERE project_id=$1 AND manifest=$2 ORDER BY assignment_id`, project, manifest)
		if err != nil {
			return "", err
		}
		defer rows.Close()
		for rows.Next() {
			var answer *string
			a := new(link.ImportReviewAnswer)
			if err := rows.Scan(&a.Assignment, &a.Reviewer, &answer); err != nil {
				return "", err
			}
			if answer == nil {
				return "", projects.ErrImportReviewPending
			}
			a.Text = *answer
			req.Answers = append(req.Answers, a)
		}
		if err := rows.Err(); err != nil {
			return "", err
		}
		if len(inv.Screens) > 0 {
			byWorker := map[string]*link.ImportReviewAnswer{}
			for _, answer := range req.Answers {
				byWorker[answer.Reviewer] = answer
			}
			observed, err := tx.Query(ctx, `SELECT r.worker_id,r.entry FROM import_review_previews r
 JOIN import_review_workers w ON w.worker_id=r.worker_id
 WHERE w.project_id=$1 AND w.manifest=$2 AND r.revision=(SELECT max(revision) FROM mockup_revisions WHERE scope=$3)
 ORDER BY r.worker_id,r.entry`, project, manifest, "project:"+project)
			if err != nil {
				return "", err
			}
			defer observed.Close()
			for observed.Next() {
				var worker, entry string
				if err := observed.Scan(&worker, &entry); err != nil {
					return "", err
				}
				if answer := byWorker[worker]; answer != nil {
					answer.ObservedPreviews = append(answer.ObservedPreviews, entry)
				}
			}
			if err := observed.Err(); err != nil {
				return "", err
			}
		}
		if len(req.Answers) != len(assignments.Assignments) {
			return "", projects.ErrImportReviewPending
		}
	}
	req.PreviousReview = previous
	progress, scope, err := s.reviewExchange(ctx, tx, p, project, req)
	if err != nil {
		return "", err
	}
	if scope != currentScope || oldKey == key && progress.Manifest != manifest {
		return "", projects.ErrImportAuthority
	}
	if oldKey == key && len(progress.Assignments) > 0 && progress.Problem != "" {
		// Retry malformed or missing responses once, without launching
		// another full review or throwing away valid independent work.
		tag, err := tx.Exec(ctx, `UPDATE import_candidate_reviews SET retried=true WHERE project_id=$1 AND manifest=$2 AND NOT retried`, project, manifest)
		if err != nil {
			return "", err
		}
		if tag.RowsAffected() == 0 && !explicitRetry {
			progress.Problem += " Automatic retry exhausted. Retry delivery explicitly to replace only the unanswered reviewers."
			if _, err := tx.Exec(ctx, "UPDATE import_candidate_reviews SET problem=$2 WHERE project_id=$1", project, progress.Problem); err != nil {
				return "", err
			}
			return "", &projects.ReviewWait{Message: progress.Problem}
		}
		for _, assignment := range progress.Assignments {
			removed, err := tx.Exec(ctx, `DELETE FROM import_review_workers WHERE project_id=$1 AND manifest=$2 AND assignment_id=$3`, project, manifest, assignment.Id)
			if err != nil {
				return "", err
			}
			if removed.RowsAffected() != 1 {
				return "", projects.ErrImportAuthority
			}
		}
		if err := s.startReviewers(ctx, tx, project, lead, p.machine, progress); err != nil {
			return "", err
		}
		return "", projects.ErrImportReviewPending
	}
	// A request for fresh evidence has no completed review to cache.
	// Retain the last verdict and its findings for the next comparison.
	if progress.Problem != "" && len(progress.Assignments) == 0 && (len(progress.Review) == 0 || bytes.Equal(progress.Review, review)) {
		return "", &projects.ReviewWait{Message: progress.Problem}
	}
	if oldKey != key {
		if _, err := tx.Exec(ctx, "DELETE FROM import_review_workers WHERE project_id=$1", project); err != nil {
			return "", err
		}
	}
	pending = nil
	if len(progress.Summaries) > 0 && len(progress.Assignments) == 0 {
		pending, err = proto.MarshalOptions{Deterministic: true}.Marshal(&link.ImportReviewProgress{Manifest: progress.Manifest, Commit: progress.Commit, Summaries: progress.Summaries})
		if err != nil {
			return "", err
		}
	}
	if len(progress.Assignments) > 0 {
		pending, err = proto.MarshalOptions{Deterministic: true}.Marshal(progress)
		if err != nil {
			return "", err
		}
	}
	if _, err := tx.Exec(ctx, `INSERT INTO import_candidate_reviews(project_id,commit_id,input_key,scope_revision,manifest,verdict,previous_review,review,problem,pending)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)
 ON CONFLICT(project_id) DO UPDATE SET commit_id=excluded.commit_id,input_key=excluded.input_key,scope_revision=excluded.scope_revision,manifest=excluded.manifest,
 verdict=excluded.verdict,previous_review=excluded.previous_review,review=excluded.review,problem=excluded.problem,pending=excluded.pending,retried=false,last_wait='',blocked_assignment='',reviewer_grant=''`,
		project, inv.Head, key, scope, progress.Manifest, progress.Verdict, previous, progress.Review, progress.Problem, pending); err != nil {
		return "", err
	}
	if len(progress.Assignments) > 0 {
		if err := s.startReviewers(ctx, tx, project, lead, p.machine, progress); err != nil {
			return "", err
		}
		return "", projects.ErrImportReviewPending
	}
	if progress.Problem != "" {
		// Keep negative evidence as well as positive results. A refused move
		// would roll the receipt back and lose unaffected approvals on repair.
		return "", &projects.ReviewWait{Message: progress.Problem}
	}
	if progress.Verdict == "" || len(progress.Review) == 0 {
		return "", projects.ErrImportAuthority
	}
	return "", nil
}
