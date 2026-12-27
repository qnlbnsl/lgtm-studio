package modelpolicy

import (
	"context"
	"testing"

	v1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	md "github.com/qnlbnsl/lgtm-studio/src/server/modeldefaults"
	"google.golang.org/protobuf/proto"
)

func TestPostWakeRetainsEachRecipientAndOriginalAuthor(t *testing.T) {
	t.Parallel()
	s, db := fixture(t)
	err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, "CREATE TABLE posts(id text PRIMARY KEY,project_id text);INSERT INTO posts VALUES('post','project'),('reply','project')"); err != nil {
			return err
		}
		bind := func(agent, start, assignment string) (*v1.ModelContinuationBinding, error) {
			r, err := s.ResolveInTx(ctx, tx, ResolveRequest{Request: md.Request{ProjectID: "project", Key: md.Key{Kind: md.ProjectLead, Area: md.None, Complexity: md.ComplexityNone}, RunMode: "acp"}, LaunchID: assignment, AssignmentID: assignment})
			if err != nil {
				return nil, err
			}
			if err = s.BindAssignment(ctx, tx, agent, start, r); err != nil {
				return nil, err
			}
			if err = s.Observe(ctx, tx, agent, start, &v1.ModelObservedSelection{ResolutionId: r.Id, Selection: proto.CloneOf(r.Selection), Placement: proto.CloneOf(r.Placement)}); err != nil {
				return nil, err
			}
			return s.Binding(ctx, tx, agent)
		}
		author, err := bind("author", "author-start", "author-assignment")
		if err != nil {
			return err
		}
		other, err := bind("other", "other-start", "other-assignment")
		if err != nil {
			return err
		}
		if err = s.SavePostAuthor(ctx, tx, "post", "author", author); err != nil {
			return err
		}
		if _, err = bind("author", "new-start", "new-assignment"); err != nil {
			return err
		}
		saved, err := s.PostAuthor(ctx, tx, "post")
		if err != nil {
			return err
		}
		if !proto.Equal(saved, author) {
			t.Fatal("reply rebound the original author")
		}
		stale, err := s.SaveWake(ctx, tx, "reply", "author", saved)
		if err != nil {
			return err
		}
		valid, err := s.SaveWake(ctx, tx, "reply", "other", other)
		if err != nil {
			return err
		}
		if stale.Refusal == 0 || valid.Refusal != 0 || valid.Validation == nil {
			t.Fatalf("per-recipient outcomes: stale=%v valid=%v", stale, valid)
		}
		// Going offline defers validation only for the exact retained assignment.
		s.options.Online = func(string) bool { return false }
		stale, err = s.SaveWake(ctx, tx, "reply", "author", saved)
		if err != nil {
			return err
		}
		pending, err := s.SaveWake(ctx, tx, "reply", "other", other)
		if err != nil {
			return err
		}
		if stale.Refusal == 0 || pending.Refusal != 0 || pending.Validation != nil || !proto.Equal(pending.Binding, other) {
			t.Fatalf("offline outcomes: stale=%v pending=%v", stale, pending)
		}
		s.options.Online = func(string) bool { return true }
		if _, err = bind("other", "new-other-start", "new-other-assignment"); err != nil {
			return err
		}
		dispatch, err := s.ValidateWake(ctx, tx, "reply", "other")
		if err != nil {
			return err
		}
		if dispatch.Refusal == 0 {
			t.Fatal("queued wake acquired the newer assignment")
		}
		outcomes, err := s.WakeOutcomes(ctx, tx, "reply")
		if err != nil {
			return err
		}
		if len(outcomes) != 2 {
			t.Fatalf("lost durable outcomes: %v", outcomes)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestContinuationChecksActualMachineAccountRevisionAndMode(t *testing.T) {
	t.Parallel()
	s, db := fixture(t)
	s.options.ProcessBinding = nil
	err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, `CREATE TABLE agents(id text PRIMARY KEY,start_id text,machine_id text,harness text,model_id text,effort_id text,sign_in_id text,sign_in_revision bigint,start_mode integer); INSERT INTO agents VALUES('agent','start','machine','codex','gpt-6.1-sol','medium','local',1,1)`); err != nil {
			return err
		}
		r, err := s.ResolveInTx(ctx, tx, ResolveRequest{Request: md.Request{ProjectID: "project", Key: md.Key{Kind: md.ProjectLead, Area: md.None, Complexity: md.ComplexityNone}, RunMode: "acp"}, LaunchID: "launch", AssignmentID: "assignment"})
		if err != nil {
			return err
		}
		if err = s.BindAssignment(ctx, tx, "agent", "start", r); err != nil {
			return err
		}
		if err = s.Observe(ctx, tx, "agent", "start", &v1.ModelObservedSelection{ResolutionId: r.Id, Selection: proto.CloneOf(r.Selection), Placement: proto.CloneOf(r.Placement)}); err != nil {
			return err
		}
		b, err := s.Binding(ctx, tx, "agent")
		if err != nil {
			return err
		}
		if _, err = s.ValidateContinuation(ctx, tx, b); err != nil {
			return err
		}
		for _, mutation := range []string{"machine_id='other'", "sign_in_id='other'", "sign_in_revision=2", "start_mode=2", "model_id='gpt-6-luna'", "start_id='other'"} {
			err := tx.Savepoint(ctx, func(child *store.Tx) error {
				if _, err := child.Exec(ctx, "UPDATE agents SET "+mutation); err != nil {
					return err
				}
				if _, err := s.ValidateContinuation(ctx, child, b); err == nil {
					t.Errorf("accepted changed process %s", mutation)
				}
				return ErrAssignment
			})
			if err != ErrAssignment {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// A blocked task stays with its worker until the lead decides, so the lead can reach the worker and
// the worker can finish it. No other holder or state gains that, and no start does (issue 2568).
func TestContinuationReachesTheHolderOfABlockedTask(t *testing.T) {
	t.Parallel()
	s, db := fixture(t)
	err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, `CREATE TABLE tasks(id text PRIMARY KEY,project_id text,kind integer,complexity integer,work_area integer,required_capabilities integer[] DEFAULT '{}',complexity_reason text,classification_revision bigint DEFAULT 1,tests_task_id text,paired_build_task_id text,subject_task_id text,files text[] DEFAULT '{}',state text,holder_agent_id text,read_only_boundary boolean DEFAULT false);
INSERT INTO tasks(id,project_id,kind,complexity,work_area,complexity_reason,state,holder_agent_id) VALUES('task','project',1,2,4,'Build the feature.','claimed','worker')`); err != nil {
			return err
		}
		req, err := s.TaskRequest(ctx, tx, "task")
		if err != nil {
			return err
		}
		req.LaunchID, req.AssignmentID = "launch", "assignment"
		r, err := s.ResolveInTx(ctx, tx, req)
		if err != nil {
			return err
		}
		if err = s.BindAssignment(ctx, tx, "worker", "start", r); err != nil {
			return err
		}
		if err = s.Observe(ctx, tx, "worker", "start", &v1.ModelObservedSelection{ResolutionId: r.Id, Selection: proto.CloneOf(r.Selection), Placement: proto.CloneOf(r.Placement)}); err != nil {
			return err
		}
		b, err := s.Binding(ctx, tx, "worker")
		if err != nil {
			return err
		}
		for _, tc := range []struct {
			state, holder string
			reached       bool
		}{{"claimed", "worker", true}, {"blocked", "worker", true}, {"blocked", "other", false}, {"queued", "worker", false}, {"review", "worker", false}, {"done", "worker", false}} {
			if _, err := tx.Exec(ctx, "UPDATE tasks SET state=$1,holder_agent_id=$2", tc.state, tc.holder); err != nil {
				return err
			}
			if _, err := s.ValidateContinuation(ctx, tx, b); (err == nil) != tc.reached {
				t.Errorf("A message to the worker of a %s task held by %s gave %v.", tc.state, tc.holder, err)
			}
			if err := s.CheckCompletion(ctx, tx, "worker", "task"); (err == nil) != tc.reached {
				t.Errorf("A finish of a %s task held by %s gave %v.", tc.state, tc.holder, err)
			}
			if err := s.checkTaskBinding(ctx, tx, r, "worker", "claimed"); (err == nil) != (tc.state == "claimed") {
				t.Errorf("A start for a %s task gave %v.", tc.state, err)
			}
			if _, err := s.ResumeTaskRequest(ctx, tx, "worker", "task"); (err == nil) != (tc.state == "claimed") {
				t.Errorf("A resume for a %s task gave %v.", tc.state, err)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
