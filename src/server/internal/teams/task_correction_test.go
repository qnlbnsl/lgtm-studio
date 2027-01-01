package teams_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	v1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/board"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/modelpolicy"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/settings"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest/migrated"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/teams"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/teams/roles"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow/workflowtest"
	md "github.com/qnlbnsl/lgtm-studio/src/server/modeldefaults"
	"google.golang.org/protobuf/proto"
)

// Keep the real assignment and observation checks while standing in for the runner.
type correctionWorkers struct {
	reviewWorkers
	policy  *modelpolicy.Service
	service agents.Service
}

func (w *correctionWorkers) DeliverAssignment(ctx context.Context, tx *store.Tx, machine, lead, worker, task, text string) (agents.DeliveredMessage, error) {
	return w.service.DeliverAssignment(ctx, tx, machine, lead, worker, task, text)
}

func (w *correctionWorkers) StartWorker(ctx context.Context, tx *store.Tx, machine string, req agents.WorkerStart) (agents.StartedWorker, error) {
	worker, err := w.reviewWorkers.StartWorker(ctx, tx, machine, req)
	if err != nil {
		return worker, err
	}
	r, err := w.policy.TaskRequest(ctx, tx, req.TaskID)
	if err != nil {
		return worker, err
	}
	r.AssignmentID, r.LaunchID = worker.ID, worker.ID
	res, err := w.policy.ResolveInTx(ctx, tx, r)
	if err != nil {
		return worker, err
	}
	worker.Resolution = res
	if res.Selection == nil {
		return worker, fmt.Errorf("no initial selection: %v", res)
	}
	if err = w.policy.BindAssignment(ctx, tx, worker.ID, worker.ID, res); err != nil {
		return worker, err
	}
	if _, err = tx.Exec(ctx, `UPDATE agents SET state='starting',start_id=id,model_id=$2,effort_id=$3,sign_in_id=$4,harness=$5 WHERE id=$1`, worker.ID, res.Selection.ModelId, res.Selection.EffortId, res.Placement.SignInId, res.Selection.Harness); err != nil {
		return worker, err
	}
	branch := req.Branch
	if branch == nil && !req.InLeadCheckout {
		branch = proto.String("lgtm/" + worker.ID)
	}
	if _, err = tx.Exec(ctx, "UPDATE agents SET branch=$2 WHERE id=$1", worker.ID, branch); err != nil {
		return worker, err
	}
	return worker, w.policy.Observe(ctx, tx, worker.ID, worker.ID, &v1.ModelObservedSelection{ResolutionId: res.Id, Selection: res.Selection, Placement: res.Placement})
}

func TestTaskCorrection(t *testing.T) {
	t.Parallel()
	for _, db := range []string{"PostgreSQL", "SQLite"} {
		for _, outcome := range []string{
			"return", "failed", "stopped", "blocked", "committed",
			"replace", "reclassified", "unavailable", "quota", "forbidden",
			"owner", "initial", "newly_available", "observed", "unknown",
			"unnamed", "shared", "old_branch", "restarted",
		} {
			t.Run(db+"/"+outcome, func(t *testing.T) {
				workers := &correctionWorkers{reviewWorkers: reviewWorkers{fakeWorkers: &fakeWorkers{}}}
				var f toolsFixture
				if db == "SQLite" {
					f = boardToolsFixtureOn(t, migrated.OpenSQLite(t), workers.fakeWorkers)
				} else {
					f = newBoardToolsFixture(t, workers.fakeWorkers)
				}
				testTaskCorrection(t, f, workers, outcome)
			})
		}
	}
}

func testTaskCorrection(t *testing.T, f toolsFixture, workers *correctionWorkers, outcome string) {
	exec := func(sql string, args ...any) {
		t.Helper()
		workflowtest.Exec(t, f.db, sql, args...)
	}
	exec(`CREATE TABLE repositories(id text PRIMARY KEY);
INSERT INTO repositories VALUES ('r1');
INSERT INTO agents(id,project_id,machine_id,name,role,started_by_agent_id,harness,state)
SELECT 'team','p1',machine_id,'Team lead','team_lead',id,harness,'working' FROM agents WHERE role='lead';
CREATE TABLE repository_folders(id text,machine_id text,resolved_path text);
ALTER TABLE projects ADD COLUMN folder_id text;
ALTER TABLE agents ADD COLUMN checkout_folder_id text;
ALTER TABLE agents ADD COLUMN failure_reason text;
ALTER TABLE agents ADD COLUMN worktree_path text;
ALTER TABLE thread_items ADD COLUMN post_id text;
ALTER TABLE agents ADD COLUMN branch text;
ALTER TABLE agents ADD COLUMN start_id text;
ALTER TABLE agents ADD COLUMN idle_release text;
ALTER TABLE agents ADD COLUMN idle_previous_start text;
ALTER TABLE agents ADD COLUMN sign_in_id text;
ALTER TABLE agents ADD COLUMN sign_in_revision bigint DEFAULT 1;
ALTER TABLE agents ADD COLUMN start_mode integer DEFAULT 1;
ALTER TABLE agents ADD COLUMN holds_folder boolean DEFAULT false;
ALTER TABLE projects ADD COLUMN import_start_commit text;
ALTER TABLE projects ADD COLUMN archived boolean DEFAULT false;
ALTER TABLE projects ADD COLUMN import_checked_commit text;
ALTER TABLE projects ADD COLUMN import_extras text;
ALTER TABLE projects ADD COLUMN import_extras_inventory text;
CREATE TABLE import_discovery(project_id text,part text,detail text);
CREATE TABLE import_options(project_id text,setup_policy text, refresh_base text)`)
	if err := f.db.Migrate(t.Context(), teams.Migrations(), workflow.Migrations(), roles.Migrations(), board.Migrations(), settings.Migrations(), modelpolicy.Migrations()); err != nil {
		t.Fatal(err)
	}
	placement := func(account, harness, model string) md.Placement {
		return md.Placement{MachineID: testMachine, SignInID: account, CredentialRevision: 1, Harness: harness, RunMode: "acp", EligibleMachine: true, SignedIn: true, Authorized: true,
			Models: []md.AdvertisedModel{{ModelID: model, Canonical: model, Efforts: []string{"medium", "high"}, Tiers: []string{"standard"}}}}
	}
	author := placement("original", "claude", "claude-sonnet-5-5")
	reviewer := placement("independent", "codex", "gpt-6.1-sol")
	reviewer.SignedIn = false
	options := modelpolicy.Options{Store: f.db, Inventory: func(context.Context, modelpolicy.Querier) (modelpolicy.Inventory, error) {
		return modelpolicy.Inventory{Revision: "snapshot", Placements: []md.Placement{author, reviewer}}, nil
	}}
	workers.policy = modelpolicy.New(options)
	work := board.New(f.db, nil, workflow.NewService(f.db))
	work.SetModelPolicy(workers.policy)
	workers.service.WorkerBoard = work
	work.SetWake(func(ctx context.Context, tx *store.Tx, _, agent, _, post, text string) (bool, error) {
		workers.messages = append(workers.messages, text)
		_, err := tx.Exec(ctx, "INSERT INTO thread_items(agent_id,post_id,number,turn) VALUES($1,$2,$3,$3)", agent, post, len(workers.messages))
		return err == nil, err
	})
	f.part = teams.NewWithWorkers(workers)
	f.part.SetBoard(work)
	calls := 0
	call := func(agent string, tool any) *linkv1.CallToolResponse {
		t.Helper()
		calls++
		res, err := f.call(t, teamCall(agent, fmt.Sprint(calls), tool))
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	must := func(agent string, tool any) *linkv1.CallToolResponse {
		t.Helper()
		res := call(agent, tool)
		if res.GetRefusal() != nil {
			t.Fatalf("%T: %s", tool, res.GetRefusal().Sentence)
		}
		return res
	}
	sprint := must(testLead, &linkv1.PlanSprintRequest{Name: "Entry point", Goal: "Show the sample."}).GetPlanSprint()
	const lead = "team"
	if err := f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		return work.StartTeam(ctx, tx, testLead, lead, sprint.SprintId, "Sample")
	}); err != nil {
		t.Fatal(err)
	}
	task := must(lead, &linkv1.AddTasksRequest{SprintId: sprint.SprintId, Tasks: []*linkv1.TaskSpec{{
		Kind: linkv1.TaskKind_TASK_KIND_BUILD, Title: "Icon", Brief: "Show the icon.", DoneWhen: "The icon is visible.", Complexity: linkv1.WorkerComplexity_WORKER_COMPLEXITY_MEDIUM, WorkArea: v1.ModelWorkArea_MODEL_WORK_AREA_BACKEND, ComplexityReason: "One small change.",
	}}}).GetAddTasks().Tasks[0].TaskId
	exec("UPDATE projects SET import_request_id='import'")
	start := &linkv1.StartWorkerRequest{TaskId: &task, Role: linkv1.WorkerRole_WORKER_ROLE_BUILDER, InLeadCheckout: outcome == "shared"}
	builder := must(lead, start).GetStartWorker()
	exec("UPDATE agents SET state='working' WHERE id=$1", builder.WorkerId)
	commit := strings.Repeat("d", 40)
	// The correction must still have an independent reviewer on a two-vendor installation.
	checkReplacement := func(next *linkv1.StartWorkerResult) {
		t.Helper()
		wantBuilder, authors, wantReviewer := "anthropic", "anthropic", "openai"
		switch outcome {
		case "observed":
			wantBuilder, authors, wantReviewer = "openai", "openai", "anthropic"
			// Ordinary reviews exclude both assigned authors, including an interrupted first attempt.
		case "failed", "stopped", "blocked", "unnamed", "quota", "forbidden", "owner", "unavailable", "shared", "old_branch", "restarted":
			wantBuilder, authors, wantReviewer = "openai", "anthropic,openai", ""
		case "unknown":
			wantBuilder = "openai"
		}
		if got := next.GetModelResolution().GetSelection().GetVendor(); got != wantBuilder {
			t.Errorf("Replacement vendor = %s, want %s", got, wantBuilder)
		}
		exec("UPDATE agents SET state='working' WHERE id=$1", next.WorkerId)
		head := strings.Repeat("e", 40)
		exec("UPDATE projects SET import_request_id=NULL")
		must(next.WorkerId, &linkv1.FinishTaskRequest{TaskId: task, Outcome: linkv1.TaskOutcome_TASK_OUTCOME_COMPLETE, Summary: "Fixed the icon.", Commit: &head, HeadCommit: &head, TreeId: proto.String(strings.Repeat("b", 40))})
		tasks := must(lead, &linkv1.ListTasksRequest{}).GetListTasks().Tasks
		review := tasks[len(tasks)-1].TaskId
		if err := f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
			r, err := workers.policy.TaskRequest(ctx, tx, review)
			if outcome == "unknown" {
				if !errors.Is(err, modelpolicy.ErrAssignment) {
					t.Errorf("Unidentified contributor allowed review: %v", err)
				}
				return nil
			}
			if err != nil {
				return err
			}
			if got := strings.Join(r.Request.AuthorVendors, ","); got != authors {
				t.Errorf("Review authors = %s, want %s", got, authors)
			}
			res, err := workers.policy.ResolveInTx(ctx, tx, r)
			if err != nil {
				return err
			}
			if got := res.GetSelection().GetVendor(); got != wantReviewer {
				t.Errorf("Reviewer vendor = %q, want %q", got, wantReviewer)
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	switch outcome {
	case "restarted":
		// The same builder went on in its checkout with a model of the other vendor.
		author.SignedIn, reviewer.SignedIn = false, true
		next := &linkv1.StartWorkerResult{WorkerId: builder.WorkerId}
		if err := f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
			r, err := workers.policy.TaskRequest(ctx, tx, task)
			if err != nil {
				return err
			}
			r.AssignmentID, r.LaunchID = "second", "second"
			res, err := workers.policy.ResolveInTx(ctx, tx, r)
			if err != nil {
				return err
			}
			next.ModelResolution = res
			if err = workers.policy.BindAssignment(ctx, tx, builder.WorkerId, "second", res); err != nil {
				return err
			}
			if _, err = tx.Exec(ctx, `UPDATE agents SET start_id='second',model_id=$2,effort_id=$3,sign_in_id=$4,harness=$5 WHERE id=$1`, builder.WorkerId, res.Selection.ModelId, res.Selection.EffortId, res.Placement.SignInId, res.Selection.Harness); err != nil {
				return err
			}
			return workers.policy.Observe(ctx, tx, builder.WorkerId, "second", &v1.ModelObservedSelection{ResolutionId: res.Id, Selection: res.Selection, Placement: res.Placement})
		}); err != nil {
			t.Fatal(err)
		}
		author.SignedIn = true
		checkReplacement(next)
		return
	case "failed", "stopped", "blocked", "committed", "unnamed", "shared", "old_branch":
		ended := "stopped"
		if outcome == "failed" {
			ended = "failed"
		}
		if outcome == "blocked" || outcome == "committed" || outcome == "unnamed" {
			finish := &linkv1.FinishTaskRequest{TaskId: task, Outcome: linkv1.TaskOutcome_TASK_OUTCOME_BLOCKED, Summary: "Waiting for a file."}
			if outcome == "unnamed" {
				finish.HeadCommit = &commit
			} else if outcome == "committed" {
				finish.Commit, finish.HeadCommit = &commit, &commit
			} else {
				// A commit named in a dirty checkout has no runner confirmation.
				finish.UncommittedChanges, finish.Commit = true, &commit
			}
			must(builder.WorkerId, finish)
			if outcome == "blocked" {
				exec("UPDATE agents SET state='idle',start_id='different' WHERE id=$1", builder.WorkerId)
				reason := call(lead, &linkv1.AssignTaskRequest{TaskId: task, WorkerId: builder.WorkerId}).GetRefusal().GetSentence()
				if strings.Contains(reason, commit) || !strings.Contains(reason, "source checkout") || !strings.Contains(reason, "Uncommitted changes") {
					t.Errorf("Wrong advice for a dirty checkout: %q", reason)
				}
			}
		}
		exec("UPDATE agents SET state=$1 WHERE id=$2", ended, builder.WorkerId)
		reviewer.SignedIn = true
		// These cases replace the builder with the other vendor.
		author.QuotaExhausted = outcome == "unnamed" || outcome == "shared" || outcome == "old_branch"
		if outcome == "old_branch" {
			start.Branch = proto.String("lgtm/" + builder.WorkerId)
		}
		next := must(lead, start).GetStartWorker()
		author.QuotaExhausted = false
		if first := workers.starts[len(workers.starts)-1].Task; strings.Contains(first, "Inspect the previous holder's branch lgtm/") != (outcome == "committed") {
			t.Errorf("Wrong branch to reuse: %q", first)
		}
		last := workers.starts[len(workers.starts)-1]
		if outcome == "committed" {
			if last.StartPoint != commit || last.StartPointAgent != builder.WorkerId {
				t.Fatal("The start lost the verified commit.")
			}
		} else if last.StartPoint != "" || last.StartPointAgent != "" {
			t.Fatal("The start used an unverified commit.")
		}
		checkReplacement(next)
		return
	}
	// Only ordinary project tasks receive an individual review.
	exec("UPDATE projects SET import_request_id=NULL")
	must(builder.WorkerId, &linkv1.FinishTaskRequest{TaskId: task, Outcome: linkv1.TaskOutcome_TASK_OUTCOME_COMPLETE, Summary: "Added the icon.", Commit: &commit, HeadCommit: &commit, TreeId: proto.String(strings.Repeat("c", 40))})
	exec("UPDATE agents SET state='idle' WHERE id=$1", builder.WorkerId)
	review := must(lead, &linkv1.ListTasksRequest{}).GetListTasks().Tasks[1].TaskId
	reviewer.SignedIn = true
	reader := must(lead, &linkv1.StartWorkerRequest{Role: linkv1.WorkerRole_WORKER_ROLE_REVIEWER, TaskId: &review}).GetStartWorker()
	exec("UPDATE agents SET state='working' WHERE id=$1", reader.WorkerId)

	// The author's account is unavailable when the verdict tries to wake it.
	author.SignedIn = false
	must(reader.WorkerId, &linkv1.FinishTaskRequest{TaskId: review, Outcome: linkv1.TaskOutcome_TASK_OUTCOME_COMPLETE, Summary: "Fix the icon size.", Verdict: linkv1.ReviewVerdict_REVIEW_VERDICT_CHANGES, Grade: proto.Uint32(4)})
	// Exercise import recovery on the blocked task only after the ordinary review has closed.
	exec("UPDATE projects SET import_request_id='import'")
	if got := must(lead, &linkv1.ReadTaskRequest{TaskId: task}).GetReadTask().Task; got.State != linkv1.TaskState_TASK_STATE_BLOCKED || got.GetHolderAgentId() != builder.WorkerId {
		t.Fatal(got)
	}
	// Restoring the account alone cannot authorize a message.
	author.SignedIn = true
	post := &linkv1.PostRequest{ToAgentIds: []string{builder.WorkerId}, Kind: linkv1.PostKind_POST_KIND_REQUEST, Text: "Fix the icon size.", ActionRequired: true}
	if got := must(lead, post).GetPost().WakeOutcomes[0].Refusal; got != v1.ModelRejectionCode_MODEL_REJECTION_CODE_STALE_BINDING {
		t.Fatal(got)
	}
	assign := &linkv1.AssignTaskRequest{TaskId: task, WorkerId: builder.WorkerId}
	if call(testLead, assign).GetRefusal() == nil || call(testLead, post).GetRefusal() == nil {
		t.Fatal("Another team reached the builder.")
	}
	// Reload the policy from storage, with no in-memory launch state.
	workers.policy = modelpolicy.New(options)
	work.SetModelPolicy(workers.policy)
	must(lead, &linkv1.UpdateTaskRequest{TaskId: task, Brief: proto.String("Fix the icon size.")})
	// The author can only continue on its own verified process.
	if outcome != "return" {
		switch outcome {
		case "replace":
			exec("UPDATE agents SET start_id='different' WHERE id=$1", builder.WorkerId)
		case "quota":
			author.QuotaExhausted = true
		case "forbidden":
			author.Authorized = false
		default:
			// A changed classification blocks the author's assignment. Its commit stays in the work.
			update := &linkv1.UpdateTaskRequest{TaskId: task, ComplexityReason: "Now two components."}
			if outcome == "reclassified" || outcome == "unavailable" {
				// The high-complexity order has Opus in place of Sonnet.
				if outcome == "reclassified" {
					author = placement("original", "claude", "claude-opus-5-6")
				}
				update.Complexity = linkv1.WorkerComplexity_WORKER_COMPLEXITY_HIGH.Enum()
			}
			must(lead, update)
		}
		reason := call(lead, assign).GetRefusal().GetSentence()
		post.Text = "Check the icon size again."
		if got := must(lead, post).GetPost().WakeOutcomes[0].Refusal; got != v1.ModelRejectionCode_MODEL_REJECTION_CODE_STALE_BINDING {
			t.Fatal(got)
		}
		for _, want := range []string{"new builder", "last commit " + commit, "Uncommitted changes", "start_worker", "task_id", "stop_worker", "omit branch and in_lead_checkout", "without asking the owner"} {
			if !strings.Contains(reason, want) {
				t.Errorf("Missing %q in %q", want, reason)
			}
		}
		exec("UPDATE projects SET import_request_id=NULL")
		if other := call(lead, assign).GetRefusal().GetSentence(); !strings.Contains(other, "source checkout") || strings.Contains(other, commit) {
			t.Errorf("The refusal promises a commit that no start uses: %q", other)
		}
		exec("UPDATE projects SET import_request_id='import'")
		noSecondWriter := func() {
			t.Helper()
			if r := call(lead, start); r.GetRefusal().GetKind() != linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_TASK_HELD {
				t.Fatalf("Second writer: %v", r)
			}
		}
		noSecondWriter()
		stopCall := toolCall(testStart, "stop", &linkv1.StopWorkerRequest{WorkerId: builder.WorkerId})
		stopCall.AgentId = lead
		stop, err := f.call(t, stopCall)
		if err != nil || stop.GetStopWorker() == nil {
			t.Fatalf("Unable to stop: %v %v", stop, err)
		}
		exec("UPDATE agents SET state='stopped',holds_folder=true WHERE id=$1", builder.WorkerId)
		noSecondWriter()
		exec("UPDATE agents SET holds_folder=false,resume_mark='with_turn' WHERE id=$1", builder.WorkerId)
		noSecondWriter()
		exec("UPDATE agents SET resume_mark=NULL WHERE id=$1", builder.WorkerId)
		if outcome == "observed" || outcome == "unknown" {
			// The replaced process differed from the requested model.
			saved := &v1.AgentModelSelection{Requested: builder.ModelResolution, ModelDiscrepancy: true}
			if outcome == "observed" {
				saved.Observations = []*v1.ModelObservedSelection{{ResolutionId: builder.ModelResolution.Id, Selection: reader.ModelResolution.Selection}}
			} else {
				unknown := proto.CloneOf(reader.ModelResolution.Selection)
				unknown.CanonicalModel = "unknown"
				saved.Observations = []*v1.ModelObservedSelection{{ResolutionId: builder.ModelResolution.Id, Selection: unknown}}
			}
			data, err := proto.Marshal(saved)
			if err != nil {
				t.Fatal(err)
			}
			exec("UPDATE model_policy_agent_selections SET selection=$1 WHERE agent_id=$2", data, builder.WorkerId)
		}
		if outcome == "owner" || outcome == "initial" || outcome == "newly_available" {
			origin := v1.ModelOrigin_MODEL_ORIGIN_USER_EDIT
			if outcome != "owner" {
				origin = v1.ModelOrigin_MODEL_ORIGIN_INITIAL_FILL
			}
			order := &v1.ModelLadder{Origin: origin, Rungs: []*v1.ModelLadderRung{
				{RungId: "first", Selection: reader.ModelResolution.Selection},
				{RungId: "second", Selection: builder.ModelResolution.Selection},
			}}
			if outcome == "newly_available" {
				order.Rungs = order.Rungs[:1]
			}
			data, err := proto.Marshal(&v1.ServiceSettings{ModelDefaults: &v1.ModelDefaults{
				GroupSlots: []*v1.ModelGroupSlot{{Group: v1.ModelDefaultGroup_MODEL_DEFAULT_GROUP_BUILDERS,
					WorkArea: v1.ModelWorkArea_MODEL_WORK_AREA_BACKEND, Complexity: v1.ModelComplexity_MODEL_COMPLEXITY_MEDIUM, Ladder: order}},
			}})
			if err != nil {
				t.Fatal(err)
			}
			exec("UPDATE service_settings SET settings=$1 WHERE id=1", data)
		}
		replacement := must(lead, start).GetStartWorker()
		last := workers.starts[len(workers.starts)-1]
		if last.StartPoint != commit || last.StartPointAgent != builder.WorkerId || last.TaskID != task || len(workers.messages) != 0 {
			t.Fatalf("Replacement got task %s at %s from %s with %d prior messages.", last.TaskID, last.StartPoint, last.StartPointAgent, len(workers.messages))
		}
		noSecondWriter()
		if got := must(lead, &linkv1.ReadTaskRequest{TaskId: task}).GetReadTask().Task; got.GetHolderAgentId() != replacement.WorkerId {
			t.Fatal(got)
		}
		if outcome == "reclassified" {
			// A replacement that has not yet delivered cannot clear a blocked author.
			if err := f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
				_, err := workers.policy.TaskRequest(ctx, tx, review)
				if !errors.Is(err, modelpolicy.ErrAssignment) {
					t.Fatalf("A new start alone cleared the blocked author: %v", err)
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
		}
		if (outcome == "owner" || outcome == "initial") && replacement.ModelResolution.GetWinningSource().GetScope().GetServiceId() != "service" {
			t.Fatal("The saved order was skipped.")
		}
		checkReplacement(replacement)
		return
	}
	// A model or an account that is no longer allowed holds back the restored assignment.
	allowed := author
	for _, forbid := range []func(){func() { author.Authorized = false }, func() { author.Models = nil }} {
		forbid()
		if call(lead, assign).GetRefusal() == nil {
			t.Fatal("A forbidden model took the correction.")
		}
		author = allowed
	}
	got := must(lead, assign).GetAssignTask()
	if !proto.Equal(got.ModelResolution, builder.ModelResolution) || len(workers.messages) != 1 || !strings.Contains(workers.messages[0], commit) {
		t.Fatalf("Original assignment retained %t, worker messages %q", proto.Equal(got.ModelResolution, builder.ModelResolution), workers.messages)
	}

	post.Text = "Check the icon size on the sample."
	if outcome := must(lead, post).GetPost().WakeOutcomes[0]; outcome.GetValidation().GetBinding().GetAssignmentId() != builder.ModelResolution.AssignmentId {
		t.Fatal(outcome)
	}
	pause := func(outcome linkv1.TaskOutcome, summary string) {
		t.Helper()
		exec("UPDATE agents SET state='working' WHERE id=$1", builder.WorkerId)
		must(builder.WorkerId, &linkv1.FinishTaskRequest{TaskId: task, Outcome: outcome, Summary: summary})
		exec("UPDATE agents SET state='idle' WHERE id=$1", builder.WorkerId)
	}
	pause(linkv1.TaskOutcome_TASK_OUTCOME_BLOCKED, "Waiting for the sample.")
	if got := must(lead, assign).GetAssignTask(); !proto.Equal(got.ModelResolution, builder.ModelResolution) {
		t.Fatal(got)
	}
	pause(linkv1.TaskOutcome_TASK_OUTCOME_HANDOFF, "Return to the queue.")
	reviewer.SignedIn = false
	if got := must(lead, assign).GetAssignTask(); got.ModelResolution.AssignmentId == builder.ModelResolution.AssignmentId {
		t.Fatal("A released claim reused the old assignment.")
	}
	// Changing the task's scope withdraws authority, even for the same process.
	pause(linkv1.TaskOutcome_TASK_OUTCOME_BLOCKED, "The scope changed.")
	must(lead, &linkv1.UpdateTaskRequest{TaskId: task, ComplexityReason: "Now two components."})
	post.Text = "Check the second component."
	if call(lead, assign).GetRefusal() == nil || must(lead, post).GetPost().WakeOutcomes[0].Refusal != v1.ModelRejectionCode_MODEL_REJECTION_CODE_STALE_BINDING {
		t.Fatal("An invalidated assignment accepted a correction or message.")
	}
}
