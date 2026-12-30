package modelpolicy

import (
	"context"
	"errors"
	"slices"
	"testing"

	v1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	md "github.com/qnlbnsl/lgtm-studio/src/server/modeldefaults"
	"google.golang.org/protobuf/proto"
)

func TestReviewContextRequiresVerifiedAuthorsAndIndependentReviewer(t *testing.T) {
	t.Parallel()
	s, db := fixture(t)
	err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `CREATE TABLE tasks(id text PRIMARY KEY,project_id text,kind integer,complexity integer,work_area integer,required_capabilities integer[] DEFAULT '{}',complexity_reason text,classification_revision bigint DEFAULT 1,tests_task_id text,paired_build_task_id text,subject_task_id text,files text[] DEFAULT '{}',whole_flow_review boolean DEFAULT false,read_only_boundary boolean DEFAULT false,state text DEFAULT 'claimed',holder_agent_id text,outcome text,completed_by_agent_id text,depends_on text[] DEFAULT '{}');
INSERT INTO tasks(id,project_id,kind,complexity,work_area,complexity_reason,subject_task_id) VALUES('subject','project',1,2,4,'A bounded implementation.',NULL),('review','project',3,2,4,'Review the implementation.','subject'),('independent','project',3,2,4,'Another independent review.','subject')`)
		if err != nil {
			return err
		}
		// A separately observed reviewer supplies additional-review evidence. Its author constraint
		// is deliberately explicit here; production derives that constraint from the subject.
		bind := func(agent, task, kind string, authors []string) (*v1.ModelResolution, error) {
			r, err := s.ResolveInTx(ctx, tx, ResolveRequest{Request: md.Request{ProjectID: "project", Key: md.Key{Kind: md.Kind(kind), Area: md.Area("backend"), Complexity: md.Medium}, RunMode: "acp", AuthorVendors: authors, ReviewedSubjectID: "subject"}, TaskID: task, LaunchID: agent, AssignmentID: agent})
			if err != nil {
				return nil, err
			}
			if r.Selection == nil {
				t.Fatalf("The review fixture did not resolve: %v", r)
			}
			if err = s.BindAssignment(ctx, tx, agent, agent+"-start", r); err != nil {
				return nil, err
			}
			return r, s.Observe(ctx, tx, agent, agent+"-start", &v1.ModelObservedSelection{ResolutionId: r.Id, Selection: proto.CloneOf(r.Selection), Placement: proto.CloneOf(r.Placement)})
		}
		if _, err = bind("author", "subject", string(md.Builder), nil); err != nil {
			return err
		}
		if _, err = bind("independent-agent", "independent", string(md.Reviewer), []string{"anthropic"}); err != nil {
			return err
		}
		request, err := s.TaskRequest(ctx, tx, "review")
		if err != nil {
			return err
		}
		if !slices.Equal(request.Request.AuthorVendors, []string{"openai"}) || !slices.Equal(request.Request.AdditionalReviewerVendors, []string{"openai"}) {
			t.Fatalf("The review did not derive its observed provider evidence: %v", request.Request)
		}
		// An ended attempt can follow a write, so it never proves that a worker wrote nothing. Only a
		// start that was cancelled because its worktree was refused leaves the check (issue 2567).
		replacement, err := s.ResolveInTx(ctx, tx, ResolveRequest{Request: md.Request{ProjectID: "project", Key: md.Key{Kind: md.Builder, Area: md.Area("backend"), Complexity: md.Medium}, RunMode: "acp"}, TaskID: "subject", LaunchID: "replacement", AssignmentID: "replacement"})
		if err != nil {
			return err
		}
		if err = s.BindAssignment(ctx, tx, "replacement", "replacement-start", replacement); err != nil {
			return err
		}
		refused := func(why string) {
			t.Helper()
			if _, err := s.TaskRequest(ctx, tx, "review"); !errors.Is(err, ErrAssignment) {
				t.Fatalf("A review passed with %s: %v", why, err)
			}
		}
		if _, err = tx.Exec(ctx, `CREATE TABLE agents(id text PRIMARY KEY, project_id text, state text)`); err != nil {
			return err
		}
		refused("an author whose start is open")
		if err = s.CancelUnworkedStart(ctx, tx, "replacement", "replacement-start"); err != nil {
			return err
		}
		refused("a start that was cancelled before its attempt ended")
		if _, err = s.EndAttempt(ctx, tx, replacement.Id); err != nil {
			return err
		}
		refused("an unobserved author whose attempt ended")
		if err = s.CancelUnworkedStart(ctx, tx, "replacement", "another-start"); err != nil {
			return err
		}
		refused("another start cancelled")
		if _, err = tx.Exec(ctx, "UPDATE model_policy_agent_selections SET agent_id='gone' WHERE agent_id='replacement'"); err != nil {
			return err
		}
		if err = s.CancelUnworkedStart(ctx, tx, "replacement", "replacement-start"); err != nil {
			return err
		}
		refused("an author without a stored selection")
		if _, err = tx.Exec(ctx, "UPDATE model_policy_agent_selections SET agent_id='replacement' WHERE agent_id='gone'"); err != nil {
			return err
		}
		if err = s.CancelUnworkedStart(ctx, tx, "replacement", "replacement-start"); err != nil {
			return err
		}
		got, err := s.TaskRequest(ctx, tx, "review")
		if err != nil || !slices.Equal(got.Request.AuthorVendors, []string{"openai"}) {
			t.Fatalf("A refused worktree blocked the review: %v %v", got.Request.AuthorVendors, err)
		}
		// A blocked author waits for a verified replacement. A cancelled or unverified one is none.
		for _, state := range []string{"cancelled", "active"} {
			if _, err = tx.Exec(ctx, "UPDATE model_policy_assignments SET state=CASE agent_id WHEN 'author' THEN 'blocked' ELSE $1 END WHERE task_id='subject'", state); err != nil {
				return err
			}
			refused("a blocked author and a replacement that is " + state)
		}
		if _, err = tx.Exec(ctx, "UPDATE model_policy_assignments SET state='blocked' WHERE task_id='subject'"); err != nil {
			return err
		}
		if _, err = s.TaskRequest(ctx, tx, "review"); err == nil {
			t.Fatal("A blocked author disappeared from the reviewed artifact's eligibility check.")
		}
		if _, err = bind("adhoc-author", "", string(md.Builder), nil); err != nil {
			return err
		}
		adHoc := md.Request{ProjectID: "project", Key: md.Key{Kind: md.Reviewer, Area: md.Any, Complexity: md.Medium}, ReviewedSubjectID: "adhoc-author"}
		if err = s.ReviewContext(ctx, tx, &adHoc, ""); err != nil {
			return err
		}
		if !slices.Equal(adHoc.AuthorVendors, []string{"openai"}) {
			t.Fatal("The ad hoc review lost its observed author provider.")
		}
		// A review of an open round uses the saved assignment of its
		// opening lead and also checks every contributor to this sprint.
		if _, err = tx.Exec(ctx, `
INSERT INTO agents (id,project_id) VALUES ('adhoc-author','project');
ALTER TABLE tasks ADD COLUMN sprint_id text DEFAULT 'sprint', ADD COLUMN series_id text, ADD COLUMN round integer;
CREATE TABLE review_series(id text PRIMARY KEY, sprint_id text, project_id text);
CREATE TABLE review_rounds(series_id text, number integer, author_assignment_id text, closed_at timestamptz);
INSERT INTO review_series VALUES ('series','sprint','project');
INSERT INTO review_rounds VALUES ('series',1,'adhoc-author',NULL);
INSERT INTO tasks(id,project_id,kind,complexity,work_area,complexity_reason,series_id,round)
VALUES ('round-review','project',3,2,4,'Verify a saved round.','series',1)`); err != nil {
			return err
		}
		if _, err = s.TaskRequest(ctx, tx, "round-review"); err == nil {
			t.Fatal("A round ignored a blocked contributor.")
		}
		if _, err = tx.Exec(ctx, "UPDATE tasks SET sprint_id='other' WHERE id='subject'"); err != nil {
			return err
		}
		round, err := s.TaskRequest(ctx, tx, "round-review")
		if err != nil {
			return err
		}
		if round.ReviewedSubjectID != "round:series:1" || !slices.Equal(round.Request.AuthorVendors, []string{"openai"}) {
			t.Fatal("The round lost its subject or its lead's observed vendor.")
		}
		round.Request.ReviewedSubjectID = "round:series:2"
		if err = s.ReviewContext(ctx, tx, &round.Request, "round-review"); err == nil {
			t.Fatal("A different round authorized this review.")
		}
		if _, err = tx.Exec(ctx, "UPDATE review_rounds SET closed_at=transaction_timestamp()"); err != nil {
			return err
		}
		if _, err = s.TaskRequest(ctx, tx, "round-review"); err == nil {
			t.Fatal("A closed round authorized another reviewer.")
		}
		adHoc.ProjectID = "another-project"
		if err = s.ReviewContext(ctx, tx, &adHoc, ""); err == nil {
			t.Fatal("An ad hoc review borrowed an assignment from another project.")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
