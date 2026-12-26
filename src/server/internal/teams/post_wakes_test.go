package teams_test

import (
	"context"
	"path/filepath"
	"slices"
	"testing"

	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	v1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/board"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/modelpolicy"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/settings"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/teams"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/teams/roles"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
	md "github.com/qnlbnsl/lgtm-studio/src/server/modeldefaults"
)

func TestImportPostWakes(t *testing.T) {
	t.Parallel()
	t.Run("Connect", func(t *testing.T) {
		t.Parallel()
		testImportPostWakes(t, newBoardToolsFixture(t, &fakeWorkers{}))
	})
	t.Run("Personal", func(t *testing.T) {
		t.Parallel()
		db, err := store.OpenSQLite(t.Context(), filepath.Join(t.TempDir(), "posts.db"))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(db.Close)
		if err := db.Migrate(t.Context()); err != nil {
			t.Fatal(err)
		}
		testImportPostWakes(t, boardToolsFixtureOn(t, db, &fakeWorkers{}))
	})
}

func testImportPostWakes(t *testing.T, f toolsFixture) {
	const teamLead = "import-team-lead"
	if err := f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, `
CREATE TABLE repositories(id text PRIMARY KEY);
INSERT INTO repositories VALUES ('r1');
UPDATE projects SET import_request_id='import' WHERE id='p1'`); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `
INSERT INTO agents (id, project_id, machine_id, name, role, started_by_agent_id, harness, model_id, effort_id, state) VALUES
    ($1, 'p1', $2, 'Team lead', 'team_lead', $3, 'codex', 'gpt-6.1-sol', 'medium', 'working'),
    ($4, 'p1', $2, 'Builder', 'builder', $1, 'codex', 'gpt-6.1-sol', 'medium', 'working')`, teamLead, testMachine, testLead, testWorker)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if err := f.db.Migrate(t.Context(), teams.Migrations(), workflow.Migrations(), roles.Migrations(), board.Migrations(), settings.Migrations(), modelpolicy.Migrations()); err != nil {
		t.Fatal(err)
	}
	policy := modelpolicy.New(modelpolicy.Options{Store: f.db,
		ProcessBinding: func(context.Context, modelpolicy.Querier, string, string, *v1.ModelResolution) error { return nil },
		Inventory: func(context.Context, modelpolicy.Querier) (modelpolicy.Inventory, error) {
			return modelpolicy.Inventory{Revision: "snapshot", Placements: []md.Placement{{
				MachineID: testMachine, SignInID: "local", CredentialRevision: 1, Harness: "codex", RunMode: "acp",
				EligibleMachine: true, SignedIn: true, Authorized: true,
				Models: []md.AdvertisedModel{{ModelID: "gpt-6.1-sol", Canonical: "gpt-6.1-sol", Efforts: []string{"medium", "high"}, Tiers: []string{"standard"}}},
			}}}, nil
		},
	})
	work := board.New(f.db, nil, workflow.NewService(f.db))
	work.SetModelPolicy(policy)
	var wakes []string
	work.SetWake(func(_ context.Context, _ *store.Tx, _, agent, _, _, _ string) (bool, error) {
		wakes = append(wakes, agent)
		return true, nil
	})
	f.part.SetBoard(work)

	bind := func(agent, assignment string) {
		t.Helper()
		key := md.Key{Kind: md.TeamLead, Area: md.None, Complexity: md.ComplexityNone}
		if agent == testWorker {
			key = md.Key{Kind: md.Builder, Area: "backend", Complexity: md.Medium}
		}
		if err := f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
			r, err := policy.ResolveInTx(ctx, tx, modelpolicy.ResolveRequest{Request: md.Request{ProjectID: "p1", Key: key, RunMode: "acp"}, LaunchID: assignment, AssignmentID: assignment})
			if err != nil {
				return err
			}
			if err := policy.BindAssignment(ctx, tx, agent, assignment, r); err != nil {
				return err
			}
			return policy.Observe(ctx, tx, agent, assignment, &v1.ModelObservedSelection{ResolutionId: r.Id, Selection: r.Selection, Placement: r.Placement})
		}); err != nil {
			t.Fatal(err)
		}
	}
	post := func(req *linkv1.CallToolRequest) *linkv1.PostResult {
		t.Helper()
		res, err := f.call(t, req)
		if err != nil || res.GetPost().GetPostId() == "" || len(res.GetPost().WakeOutcomes) != 1 {
			t.Fatalf("Post failed: %v, %v", res, err)
		}
		return res.GetPost()
	}
	bind(testWorker, "builder")
	unbound := boardCall(testWorker, "unbound", &linkv1.PostRequest{ToLead: true, Kind: linkv1.PostKind_POST_KIND_QUESTION, Text: "Is the preview ready?", NeedsReply: true})
	saved := post(unbound)
	if len(saved.WokenAgentIds) != 0 || saved.WakeOutcomes[0].Refusal == 0 {
		t.Fatalf("The unassigned lead received a turn: %v", saved)
	}
	bind(teamLead, "lead")
	if retry := post(unbound); !proto.Equal(retry, saved) {
		t.Fatalf("Retrying a refused wake acquired a new assignment: %v", retry)
	}
	ask := boardCall(testWorker, "ask", &linkv1.PostRequest{ToLead: true, Kind: linkv1.PostKind_POST_KIND_QUESTION, Text: "How can I check the demo?", NeedsReply: true})
	question := post(ask)
	if !slices.Equal(question.WokenAgentIds, []string{teamLead}) || question.WakeOutcomes[0].GetValidation().GetBinding().GetAssignmentId() != "lead" {
		t.Fatalf("The question did not wake the assigned team lead: %v", question)
	}
	reply := post(boardCall(teamLead, "reply", &linkv1.PostRequest{ReplyToPostId: &question.PostId, Kind: linkv1.PostKind_POST_KIND_ANSWER, Text: "Use the team preview."}))
	if !slices.Equal(reply.WokenAgentIds, []string{testWorker}) || reply.WakeOutcomes[0].GetValidation().GetBinding().GetAssignmentId() != "builder" {
		t.Fatalf("The reply did not wake the original builder: %v", reply)
	}

	// The lead answered the open question without asking for another reply.
	// Acknowledging the answer or adding to the closed question stays on the board.
	for _, target := range []string{reply.PostId, question.PostId} {
		sender := testWorker
		if target == question.PostId {
			sender = teamLead
		}
		note := boardCall(sender, "ack-"+target, &linkv1.PostRequest{
			ReplyToPostId: &target, Kind: linkv1.PostKind_POST_KIND_NOTE, Text: "Understood.",
		})
		res, err := f.call(t, note)
		if err != nil || res.GetPost().GetPostId() == "" || len(res.GetPost().GetWokenAgentIds()) != 0 || len(res.GetPost().GetWakeOutcomes()) != 0 {
			t.Fatalf("Expected a saved acknowledgement without a wake: %v, %v", res, err)
		}
	}

	notices := teams.NewNotices(nil)
	notices.SetImportBoard(work)
	if err := f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		for turn := int64(1); turn <= 277; turn++ {
			if err := notices.WorkerChanged(ctx, tx, agents.WorkerChange{Kind: agents.WorkerTurnEnded, WorkerID: teamLead, LeadID: testLead, Turn: turn, Outcome: linkv1.TurnOutcome_TURN_OUTCOME_FINISHED}); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	bind(teamLead, "next-lead")
	if retry := post(ask); !proto.Equal(retry, question) {
		t.Fatalf("The retry lost the original receipt: %v", retry)
	}
	stale := proto.CloneOf(ask)
	stale.CallId = "stale"
	stale.GetPost().Continuations = []*v1.ModelContinuationBinding{question.WakeOutcomes[0].Binding}
	if refused := post(stale); len(refused.WokenAgentIds) != 0 || refused.WakeOutcomes[0].Refusal == 0 {
		t.Fatalf("An explicit stale binding was replaced: %v", refused)
	}
	bind(testWorker, "next-builder")
	late, err := f.call(t, boardCall(teamLead, "late", &linkv1.PostRequest{ReplyToPostId: &question.PostId, Kind: linkv1.PostKind_POST_KIND_ANSWER, Text: "Late comment.", NeedsReply: true}))
	if err != nil || late.GetPost() == nil || len(late.GetPost().WakeOutcomes) != 0 {
		t.Fatalf("A late answer started another request %v", late)
	}
	if !slices.Equal(wakes, []string{teamLead, testWorker}) {
		t.Fatalf("Unexpected wake deliveries: %v", wakes)
	}
}

func TestPassiveAndCompetingReplies(t *testing.T) {
	t.Parallel()
	db, err := store.OpenSQLite(t.Context(), filepath.Join(t.TempDir(), "posts.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	if err = db.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	f := boardToolsFixtureOn(t, db, &fakeWorkers{})
	if err = db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO agents (id, project_id, machine_id, name, role, started_by_agent_id, harness, model_id, effort_id, state) VALUES ($1,'p1',$2,'Builder','builder',$3,'codex',NULL,NULL,'working')`, testWorker, testMachine, testLead)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if err = db.Migrate(t.Context(), teams.Migrations(), workflow.Migrations(), roles.Migrations(), board.Migrations(), settings.Migrations()); err != nil {
		t.Fatal(err)
	}
	work := board.New(db, nil, nil)
	var wakes []string
	work.SetWake(func(_ context.Context, _ *store.Tx, _, agent, _, _, _ string) (bool, error) {
		wakes = append(wakes, agent)
		return true, nil
	})
	f.part.SetBoard(work)
	post := func(id string, r *linkv1.PostRequest) string {
		author := testLead
		if r.ToLead {
			author = testWorker
		}
		result, err := f.call(t, boardCall(author, id, r))
		if err != nil || result.GetPost() == nil {
			t.Fatalf("%s failed %v %v", id, result, err)
		}
		return result.GetPost().PostId
	}
	q := post("question", &linkv1.PostRequest{ToLead: true, Kind: linkv1.PostKind_POST_KIND_QUESTION, Text: "Which branch?", NeedsReply: true})
	post("ack", &linkv1.PostRequest{ReplyToPostId: &q, Kind: linkv1.PostKind_POST_KIND_NOTE, Text: "Checking.", NeedsReply: true})
	if !slices.Equal(wakes, []string{testLead}) {
		t.Fatalf("Acknowledgement interrupted work: %v", wakes)
	}
	for _, id := range []string{"first", "second"} {
		post(id, &linkv1.PostRequest{ReplyToPostId: &q, Kind: linkv1.PostKind_POST_KIND_ANSWER, Text: "Use dev."})
	}
	if !slices.Equal(wakes, []string{testLead, testWorker}) {
		t.Fatalf("Wrong recipients: %v", wakes)
	}
}
