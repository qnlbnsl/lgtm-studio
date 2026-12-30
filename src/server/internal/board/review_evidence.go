package board

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/acceptance"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// reviewedWork is the work of a verdict, as Studio knows it. It decides which test runs belong to it.
type reviewedWork struct {
	Project string
	// Task is the reviewed task, and Commit its submission. Only a task has one submitted commit.
	Task, Commit string
	// Sprint is the sprint of a product review. The runs that admitted its tasks belong to it.
	Sprint string
	// Head is the commit of the reviewer's checkout, as its runner read it.
	Head string
}

// observed is the commit that the reviewer had in front of it.
func (w reviewedWork) observed() string {
	if commitForm.MatchString(w.Head) {
		return w.Head
	}
	return w.Commit
}

// recordEvidence saves on each check what backs a verdict at the time that the reviewer gives it. A
// later change of the agent's model or machine must not change that account. It returns the
// statements that Studio's records contradict. A missing or unknown detail is no such statement: the
// check then has no run, and only the reviewer's report supports it.
func recordEvidence(ctx context.Context, q querier, worker string, work reviewedWork, checks []*acceptance.Check, pass bool) ([]string, error) {
	var machine, harness, model string
	if err := q.QueryRow(ctx, "SELECT machine_id,harness,coalesce(observed_model_id,model_id,'') FROM agents WHERE id=$1", worker).Scan(&machine, &harness, &model); err != nil {
		return nil, err
	}
	var problems []string
	for _, c := range checks {
		o := &webv1.EvidenceContext{MachineId: machine, Harness: harness, ModelId: model, Commit: work.observed()}
		c.Observation = o
		// The summary of a request for changes stands on every check, so it has no method of its own.
		// A check without evidence is already refused.
		if !pass || c.Evidence == "" {
			continue
		}
		claim := acceptance.ReadClaim(c.Evidence)
		suite := acceptance.Tag(c, "suite")
		o.Method = claim.Method
		if claim.Method != "test" && suite == "" {
			if !acceptance.Observed(c.Evidence) {
				problems = append(problems, "Check "+c.Id+": The evidence has no observation. Add what you observed.")
			}
			c.Evidence = claim.Text
			continue
		}
		run, problem, err := reviewedRun(ctx, q, work, claim, suite)
		if err != nil {
			return nil, err
		}
		if problem == "" && run == nil && !acceptance.Observed(c.Evidence) {
			problem = "Studio has no result of run " + cmp.Or(claim.Run, acceptance.RunForm.FindString(c.Evidence)) + " for this work. Add what you observed."
		}
		if problem != "" {
			problems = append(problems, "Check "+c.Id+": "+problem)
		}
		if run != nil {
			o.Method, o.RunId, o.RunResult, o.Commit = "test", run.ID, run.Result, run.Commit
		}
		// The text keeps a run and a result that Studio did not confirm, because no other field names them.
		if claim.Text != "" && (run != nil || claim.Run == "" && claim.Result == "") {
			c.Evidence = claim.Text
		}
	}
	return problems, nil
}

// evidenceProblem finds the check and the kind of each refusal of recordEvidence.
var evidenceProblem = regexp.MustCompile(`Check [a-f0-9]{16}-[0-9]+: (?:The evidence has|Studio has|Studio recorded run|Studio recorded the result|Run) `)

// repeatedFailure counts the earlier results of a submission with the same failure as text. The
// reviewer chooses the runs that a refusal names, so a refusal counts by its check and its kind.
func repeatedFailure(text string, earlier []string) int {
	same := func(old, problem string) bool { return strings.Contains(old, problem) }
	problems := evidenceProblem.FindAllString(text, -1)
	if problems == nil {
		problems = []string{text}
		same = func(old, text string) bool {
			return old == text || old == cut(verificationHold+strings.TrimPrefix(text, IncompleteReview), 3000)
		}
	}
	most := 0
	for _, problem := range problems {
		count := 0
		for _, old := range earlier {
			if same(old, problem) {
				count++
			}
		}
		most = max(most, count)
	}
	return most
}

type evidenceRun struct{ ID, Result, Commit string }

// reviewedRun finds the test run behind a result. It returns nothing when Studio cannot tie a run to
// the reviewed work, and a problem when its record says something else than the reviewer.
func reviewedRun(ctx context.Context, q querier, work reviewedWork, claim acceptance.Claim, suite string) (*evidenceRun, string, error) {
	installed, err := testGateInstalled(ctx, q)
	if err != nil || !installed {
		return nil, "", err
	}
	id := claim.Run
	if id == "" && suite != "" {
		// The evidence of a suite can start with the bare identifier.
		id, _, _ = strings.Cut(claim.Text, " ")
	}
	id = acceptance.RunForm.ReplaceAllStringFunc(id, strings.ToLower)
	run, err := readEvidenceRun(ctx, q, work, id, suite)
	if err != nil {
		return nil, "", err
	}
	if run == nil && claim.Run == "" && claim.Result != "" && work.Task != "" {
		// A stated result without a run can mean the run that admitted the task. This is only a guess, so
		// a different result or another identifier in the text leaves the reviewer's report alone.
		err := q.QueryRow(ctx, "SELECT run_id FROM test_task_runs WHERE task_id=$1", work.Task).Scan(&id)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, "", nil
		}
		if err != nil {
			return nil, "", err
		}
		if run, err = readEvidenceRun(ctx, q, work, id, suite); err != nil {
			return nil, "", err
		}
		other := func(named string) bool { return !strings.EqualFold(named, id) }
		if run != nil && (run.result != claim.Result || slices.ContainsFunc(acceptance.RunForm.FindAllString(claim.Text, -1), other)) {
			return nil, "", nil
		}
	}
	if run == nil {
		return nil, "", nil
	}
	clean := !run.changes && run.commit != ""
	switch {
	case run.admits != nil:
		if run.changes {
			// The server matched the tree of this run with the tree of the submitted commit.
			run.commit = *run.admits
		}
	case work.Task == "" && work.Sprint == "":
		// An import has no submitted commit, so its record names the commit of the run.
		if run.changes {
			run.commit = ""
		}
	case clean && (run.commit == work.Commit || work.Task == "" && run.commit == work.Head):
		// The checkout of a task's reviewer is an observation. It does not say what was submitted.
	case clean && work.Task != "" && work.Commit != "":
		return nil, "Studio recorded run " + id + " for commit " + run.commit + ", and the submission is commit " + work.Commit + ". Name a run of the submission, or leave the run out.", nil
	default:
		return nil, "", nil
	}
	if run.result == "" {
		return nil, "Run " + id + " did not include the suite " + suite + ". Name a run of that suite, or leave the run out.", nil
	}
	if claim.Result != "" && claim.Result != run.result {
		return nil, "Studio recorded the result " + strings.ReplaceAll(run.result, "_", " ") + " for run " + id + ", not " + claim.Result + ". Correct the result, or leave it out.", nil
	}
	if run.result != "passed" && run.result != "failed" {
		return nil, "", nil
	}
	return &evidenceRun{ID: id, Result: run.result, Commit: run.commit}, "", nil
}

type recordedRun struct {
	commit  string
	changes bool
	// admits is the commit of the reviewed task that this run admitted. It is nil for any other run.
	admits *string
	// result is the state of the run, or of the suite in it. It is empty when the run lacks the suite.
	result string
}

// readEvidenceRun reads a run of this project under the current approved test definition. A run that
// admitted the reviewed work counts as well, also from another project of the repository. An import
// has its own first run before the repository has a definition. Every other run stays unknown, so a
// reviewer learns nothing about it.
func readEvidenceRun(ctx context.Context, q querier, work reviewedWork, id, suite string) (*recordedRun, error) {
	if !validID(id) {
		return nil, nil
	}
	var run recordedRun
	var approved bool
	var project *string
	err := q.QueryRow(ctx, `
SELECT r.project_id, r.state, coalesce(r.commit,''), r.with_changes,
       (SELECT coalesce(t.commit,t.head_commit,'') FROM test_task_runs a JOIN tasks t ON t.id=a.task_id
        WHERE a.run_id=r.id AND (t.id=$3 OR t.sprint_id=$4) ORDER BY t.number DESC LIMIT 1),
       (NOT r.definition_differs AND coalesce(r.definition_sha256=coalesce(d.sha256,preset.sha256),false))
         OR EXISTS (SELECT 1 FROM import_options o WHERE o.project_id=p.id AND o.run_id=r.id)
FROM test_runs r JOIN projects p ON p.id=$2 AND p.repository_id=r.repository_id
LEFT JOIN test_definitions d ON d.repository_id=r.repository_id
LEFT JOIN test_repository_presets preset ON preset.repository_id=r.repository_id
WHERE r.id=$1 AND r.class<>'mutation' AND r.comparison_suite=''`, id, work.Project, work.Task, work.Sprint).
		Scan(&project, &run.result, &run.commit, &run.changes, &run.admits, &approved)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if run.admits == nil && (!approved || deref(project) != work.Project) {
		return nil, nil
	}
	if suite == "" {
		return &run, nil
	}
	rows, err := q.Query(ctx, "SELECT state FROM test_legs WHERE run_id=$1 AND suite_key=$2", id, suite)
	if err != nil {
		return nil, err
	}
	legs, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, err
	}
	// One suite can pass in a run that failed. It passed when it did on each platform.
	run.result = ""
	for _, leg := range legs {
		if run.result == "" || run.result == "passed" || run.result == "failed" && leg != "passed" {
			run.result = leg
		}
	}
	return &run, nil
}

// recordPreviews marks the checks whose views Studio itself saw on this submission. A check that
// names no view stays the reviewer's report, because no record says which preview it means.
func recordPreviews(checks []*acceptance.Check, seen browserResult) {
	for _, c := range checks {
		screen := acceptance.Tag(c, "screen")
		if !(screen != "" && seen.screens[screen] || acceptance.Tag(c, "screens") != "" && len(seen.screens) > 0 ||
			acceptance.Tag(c, "components") != "" && len(seen.components) > 0) {
			continue
		}
		o := c.Observation
		if o.Method == "reading" {
			o.Method = "preview"
		}
		o.PreviewConfirmed = true
		if o.RunId == "" {
			o.Commit = seen.commit
		}
	}
}

// RecordProductEvidence returns the checks of a product review with what backs its verdict. A pass
// also needs a result for each of them.
func RecordProductEvidence(ctx context.Context, q Querier, worker Agent, sprintID string, req *linkv1.FinishTaskRequest) ([]*acceptance.Check, error) {
	checks, err := productAssignments(ctx, q, sprintID, nil)
	if err != nil {
		return nil, err
	}
	pass := req.GetVerdict() == linkv1.ReviewVerdict_REVIEW_VERDICT_PASS
	var problems []string
	if pass {
		if err := acceptance.Evidence(checks, req.GetSummary()); err != nil {
			problems = append(problems, evidenceRefusal(err))
		}
	}
	contradicted, err := recordEvidence(ctx, q, worker.ID, reviewedWork{Project: worker.ProjectID, Sprint: sprintID, Head: req.GetHeadCommit()}, checks, pass)
	if err != nil {
		return nil, err
	}
	if problems = append(problems, contradicted...); len(problems) > 0 {
		return nil, invalid(cut(strings.Join(problems, " "), 1024))
	}
	return checks, nil
}

// SaveProductEvidence keeps the product checks behind the review task's own check, so each reviewer of
// a round has a record of its own.
func SaveProductEvidence(ctx context.Context, tx *store.Tx, taskID string, checks []*acceptance.Check) error {
	var saved string
	if err := tx.QueryRow(ctx, "SELECT coalesce(acceptance_result,'') FROM tasks WHERE id=$1", taskID).Scan(&saved); err != nil {
		return err
	}
	var own []*acceptance.Check
	if err := json.Unmarshal([]byte(saved), &own); err != nil {
		return err
	}
	return saveChecks(ctx, tx, taskID, append(own, checks...), false)
}

// splitReview separates the result of a review task's own check from the product checks after it.
func splitReview(saved string) (own, product string) {
	var all []json.RawMessage
	if json.Unmarshal([]byte(saved), &all) != nil || len(all) < 2 {
		return saved, ""
	}
	rest, err := json.Marshal(all[1:])
	if err != nil {
		return saved, ""
	}
	return "[" + string(all[0]) + "]", string(rest)
}
