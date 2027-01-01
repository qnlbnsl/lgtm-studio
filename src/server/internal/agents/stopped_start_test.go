package agents

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	v1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/board"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/chats"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/modelpolicy"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/settings"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
	md "github.com/qnlbnsl/lgtm-studio/src/server/modeldefaults"
)

// stoppedStartFixture is a lead with a build task and the review of it, under the model policy.
type stoppedStartFixture struct {
	db                     *store.Store
	service                *Service
	machine, lead, project string
	exhausted              string
	// account is the Studio sign-in of Claude Code. Empty means the machine's own sign-in.
	account string
}

// eachStoppedStart runs a case on PostgreSQL and on SQLite, which personal mode uses.
func eachStoppedStart(t *testing.T, check func(*testing.T, *stoppedStartFixture)) {
	parts := []store.Migrations{auth.Migrations(), machines.Migrations(), link.Migrations(), projects.Migrations(), Migrations(), workflow.Migrations(),
		chats.Migrations(), settings.Migrations(), modelpolicy.Migrations(), board.Migrations(), {Part: "signins", Files: os.DirFS("../signins/migrations")}}
	codex, claude := map[string][]string{"gpt-6.1-sol": {"medium", "high"}}, map[string][]string{"claude-sonnet-5-5": {"medium", "high"}}
	t.Run("PostgreSQL", func(t *testing.T) {
		t.Parallel()
		w := newWorkersFixture(t, 16)
		if err := w.db.Migrate(t.Context(), parts...); err != nil {
			t.Fatal(err)
		}
		w.selectionDescription(t, "codex", codex, "gpt-6.1-sol")
		w.selectionDescription(t, "claude", claude, "claude-sonnet-5-5")
		storetest.Exec(t, w.observer, "UPDATE link_connections SET start_agent_policy_version=1 WHERE machine_id=$1", w.connected)
		f := &stoppedStartFixture{db: w.db, service: w.service, machine: w.connected, lead: w.leadReport.agent, project: w.leadReport.project}
		f.prepare(t)
		check(t, f)
	})
	t.Run("SQLite", func(t *testing.T) {
		t.Parallel()
		w, lead := sqliteImportLead(t)
		if err := w.db.Migrate(t.Context(), parts...); err != nil {
			t.Fatal(err)
		}
		setupImportPolicyMachine(t, w)
		f := &stoppedStartFixture{db: w.db, service: w.service, machine: w.machine, lead: lead}
		f.write(t, func(ctx context.Context, tx *store.Tx) error {
			return tx.QueryRow(ctx, `UPDATE projects SET import_request_id=NULL,kind='work',branch='topic',merge_target='main'
    WHERE lead_agent_id=$1 RETURNING id`, lead).Scan(&f.project)
		})
		f.prepare(t)
		check(t, f)
	})
}

func (f *stoppedStartFixture) write(t *testing.T, op func(context.Context, *store.Tx) error) {
	t.Helper()
	var inner error
	err := f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		if _, inner = f.service.registry.Lock(ctx, tx, f.machine); inner == nil {
			inner = op(ctx, tx)
		}
		return inner
	})
	if inner != nil || err != nil {
		t.Fatal(inner, err)
	}
}

func (f *stoppedStartFixture) exec(t *testing.T, sql string, args ...any) {
	t.Helper()
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, sql, args...)
		return err
	})
}

func (f *stoppedStartFixture) prepare(t *testing.T) {
	t.Helper()
	place := func(harness, model string) md.Placement {
		signIn := "local:" + f.machine + ":" + harness
		if harness == "claude" && f.account != "" {
			signIn = f.account
		}
		return md.Placement{MachineID: f.machine, SignInID: signIn, CredentialRevision: 1, Harness: harness, RunMode: "acp",
			EligibleMachine: true, SignedIn: true, Authorized: true, QuotaExhausted: harness == f.exhausted,
			Models: []md.AdvertisedModel{{ModelID: model, Canonical: model, Efforts: []string{"medium", "high"}, Tiers: []string{"standard"}}}}
	}
	f.service.SetModelPolicy(modelpolicy.New(modelpolicy.Options{Store: f.db, RequireRunnerPolicy: true, Inventory: func(context.Context, modelpolicy.Querier) (modelpolicy.Inventory, error) {
		return modelpolicy.Inventory{Revision: "snapshot", Placements: []md.Placement{place("codex", "gpt-6.1-sol"), place("claude", "claude-sonnet-5-5")}}, nil
	}}))
	f.exec(t, `INSERT INTO sprints(id,project_id,repository_id,number,name,goal,priority,phase_id,lane,rank,depends_on,plan,workflow_sha256)
 VALUES('sprint',$1,(SELECT repository_id FROM projects WHERE id=$1),1,'Parser','Repair it.',1,'build',1,1,$2,'',$3)`, f.project, []string{}, make([]byte, 32))
	for number, id := range []string{"build", "review"} {
		kind, subject := linkv1.TaskKind_TASK_KIND_BUILD, (*string)(nil)
		if id == "review" {
			kind, subject = linkv1.TaskKind_TASK_KIND_REVIEW, proto.String("build")
		}
		f.exec(t, `INSERT INTO tasks(id,project_id,sprint_id,number,title,brief,kind,files,depends_on,done_when,complexity,work_area,complexity_reason,state,added_by_owner,files_changed,subject_task_id)
 VALUES($1,$2,'sprint',$3,'Parser','Repair the parser.',$4,$5,$5,'',$6,$7,'A bounded parser change.','queued',false,$5,$8)`,
			id, f.project, number+1, int32(kind), []string{}, int32(linkv1.WorkerComplexity_WORKER_COMPLEXITY_MEDIUM), int32(v1.ModelWorkArea_MODEL_WORK_AREA_BACKEND), subject)
	}
}

func TestImportReplacementReviewRefusal(t *testing.T) {
	eachStoppedStart(t, func(t *testing.T, f *stoppedStartFixture) {
		f.exec(t, "UPDATE projects SET kind='import',branch='topic',merge_target='main',import_request_id='import' WHERE id=$1", f.project)
		f.exec(t, `INSERT INTO project_stages(project_id,repository_id,phase_id,end_result_agreed,workflow_sha256)
SELECT project_id,repository_id,'import',true,workflow_sha256 FROM sprints WHERE id='sprint'`)
		for i, exhausted := range []string{"codex", "claude"} {
			f.exhausted = exhausted
			w := f.builder(t)
			report := f.started(t, w)
			f.exec(t, `INSERT INTO task_events(task_id,number,kind,agent_id,by_owner,outcome)
VALUES('build',$1,5,$2,false,1)`, i+1, w.ID)
			f.exec(t, "UPDATE model_policy_assignments SET state='completed' WHERE agent_id=$1", w.ID)
			f.stop(t, report, linkv1.AgentReportReason_AGENT_REPORT_REASON_STOPPED)
		}
		for _, check := range []struct {
			exhausted string
			want      error
		}{{"claude", errWorkerUsageLimit}, {"", errWorkerAskSameVendor}} {
			f.exhausted = check.exhausted
			f.write(t, func(ctx context.Context, tx *store.Tx) error {
				_, err := f.service.StartWorker(ctx, tx, f.machine, WorkerStart{
					LeadID: f.lead, Role: v1.AgentRole_AGENT_ROLE_REVIEWER, Task: workerTestTask, TaskID: "review",
					InLeadCheckout: true, PermissionLevel: v1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY, Review: &ReviewChoice{SubjectVendor: "openai"},
				})
				if !errors.Is(err, check.want) {
					t.Fatalf("With %q exhausted the lead saw %v, want %v", check.exhausted, err, check.want)
				}
				return nil
			})
		}
	})
}

func (f *stoppedStartFixture) start(t *testing.T, role v1.AgentRole, task string) (worker StartedWorker, err error) {
	t.Helper()
	request := WorkerStart{LeadID: f.lead, Role: role, Task: workerTestTask, InLeadCheckout: true, TaskID: task}
	if role == v1.AgentRole_AGENT_ROLE_REVIEWER {
		request.PermissionLevel = v1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY
	}
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		if worker, err = f.service.StartWorker(ctx, tx, f.machine, request); err != nil {
			return nil
		}
		// The dispatch of the start makes its attempt uncertain.
		_, failed := tx.Exec(ctx, "UPDATE model_policy_attempts SET state='uncertain' WHERE resolution_id=$1", worker.Resolution.Id)
		return failed
	})
	return worker, err
}

func (f *stoppedStartFixture) builder(t *testing.T) StartedWorker {
	t.Helper()
	worker, err := f.start(t, v1.AgentRole_AGENT_ROLE_BUILDER, "build")
	if err != nil {
		t.Fatal(err)
	}
	return worker
}

// report returns the worker as the subject of the reports of its machine.
func (f *stoppedStartFixture) report(t *testing.T, worker StartedWorker) reportLead {
	return reportLead{machine: f.machine, agent: worker.ID, start: worker.StartID, run: recordsID(t)}
}

func (f *stoppedStartFixture) started(t *testing.T, worker StartedWorker) reportLead {
	t.Helper()
	report := f.report(t, worker)
	started := report.started(report.run)
	started.ModelId, started.EffortId = proto.String(worker.ModelID), proto.String(worker.EffortID)
	started.ObservedSelection = &v1.ModelObservedSelection{ResolutionId: worker.Resolution.Id, Selection: proto.CloneOf(worker.Resolution.Selection), Placement: proto.CloneOf(worker.Resolution.Placement)}
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyAgentStarted(ctx, tx, f.machine, started)
	})
	return report
}

func (f *stoppedStartFixture) stop(t *testing.T, report reportLead, reason linkv1.AgentReportReason) {
	t.Helper()
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		return f.service.StopWorker(ctx, tx, f.machine, f.lead, report.agent)
	})
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyAgentEnded(ctx, tx, f.machine, report.ended(report.run, reason))
	})
}

func (f *stoppedStartFixture) expect(t *testing.T, worker StartedWorker, assignment, attempt string) {
	t.Helper()
	var agent, gotAssignment, gotAttempt string
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		return tx.QueryRow(ctx, `SELECT a.state,p.state,o.state FROM agents a JOIN model_policy_assignments p ON p.agent_id=a.id
    JOIN model_policy_attempts o ON o.resolution_id=p.resolution_id WHERE a.id=$1`, worker.ID).Scan(&agent, &gotAssignment, &gotAttempt)
	})
	if agent != "stopped" || gotAssignment != assignment || gotAttempt != attempt {
		t.Fatalf("The agent is %s with the assignment %s and the attempt %s, want stopped, %s and %s.", agent, gotAssignment, gotAttempt, assignment, attempt)
	}
}

func (f *stoppedStartFixture) finishBuild(t *testing.T) {
	t.Helper()
	f.started(t, f.builder(t))
	f.exec(t, "UPDATE tasks SET state='done' WHERE id='build'")
}

func (f *stoppedStartFixture) reviewStarts(t *testing.T) {
	t.Helper()
	if _, err := f.start(t, v1.AgentRole_AGENT_ROLE_REVIEWER, "review"); err != nil {
		t.Fatalf("The review was refused: %v", err)
	}
}

// reviewRefused requires a refusal that names the agent in the way and tells the reader to do nothing.
func (f *stoppedStartFixture) reviewRefused(t *testing.T, worker StartedWorker) {
	t.Helper()
	_, err := f.start(t, v1.AgentRole_AGENT_ROLE_REVIEWER, "review")
	var refusal *WorkerRefusal
	if !errors.As(err, &refusal) || !strings.Contains(refusal.Sentence, worker.Name+" ("+worker.ID+")") {
		t.Fatalf("The review was answered with %v, want a refusal that names %s (%s).", err, worker.Name, worker.ID)
	}
}

// agedStart is the creation of a start whose limit on the machine is near.
const agedStart = "transaction_timestamp() - interval '101 seconds'"

// A stop that ends a start before its agent could work leaves no author behind (issue 2748).
func TestStopDuringStartReleasesTheAssignment(t *testing.T) {
	t.Parallel()
	const stopped = linkv1.AgentReportReason_AGENT_REPORT_REASON_STOPPED
	t.Run("builder", func(t *testing.T) {
		t.Parallel()
		eachStoppedStart(t, func(t *testing.T, f *stoppedStartFixture) {
			first := f.builder(t)
			f.stop(t, f.report(t, first), stopped)
			f.expect(t, first, "cancelled", "ended")
			f.finishBuild(t)
			f.reviewStarts(t)
		})
	})
	t.Run("reviewer", func(t *testing.T) {
		t.Parallel()
		eachStoppedStart(t, func(t *testing.T, f *stoppedStartFixture) {
			f.finishBuild(t)
			reviewer, err := f.start(t, v1.AgentRole_AGENT_ROLE_REVIEWER, "review")
			if err != nil {
				t.Fatal(err)
			}
			f.stop(t, f.report(t, reviewer), stopped)
			f.expect(t, reviewer, "cancelled", "ended")
			f.reviewStarts(t)
		})
	})
	t.Run("started builder stays an author", func(t *testing.T) {
		t.Parallel()
		eachStoppedStart(t, func(t *testing.T, f *stoppedStartFixture) {
			first := f.builder(t)
			f.stop(t, f.started(t, first), stopped)
			f.expect(t, first, "active", "started")
		})
	})
	t.Run("end near the limit of a start proves nothing", func(t *testing.T) {
		t.Parallel()
		eachStoppedStart(t, func(t *testing.T, f *stoppedStartFixture) {
			first := f.builder(t)
			f.exec(t, "UPDATE link_commands SET created_at="+agedStart+" WHERE id=$1", first.StartID)
			f.stop(t, f.report(t, first), stopped)
			f.expect(t, first, "active", "uncertain")
			f.finishBuild(t)
			f.reviewRefused(t, first)
		})
	})
	t.Run("restart of the runner proves nothing", func(t *testing.T) {
		t.Parallel()
		eachStoppedStart(t, func(t *testing.T, f *stoppedStartFixture) {
			first := f.builder(t)
			f.stop(t, f.report(t, first), linkv1.AgentReportReason_AGENT_REPORT_REASON_RUNNER_RESTARTED)
			f.expect(t, first, "active", "uncertain")
			f.finishBuild(t)
			f.reviewRefused(t, first)
		})
	})
}
