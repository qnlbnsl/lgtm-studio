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
		// A worker whose start failed wrote nothing, so it is no author (issue 2567). Until its attempt
		// has ended, or once it has reported a process, it keeps its place in the check.
		unstarted, err := s.ResolveInTx(ctx, tx, ResolveRequest{Request: md.Request{ProjectID: "project", Key: md.Key{Kind: md.Builder, Area: md.Area("backend"), Complexity: md.Medium}, RunMode: "acp"}, TaskID: "subject", LaunchID: "unstarted", AssignmentID: "unstarted"})
		if err != nil {
			return err
		}
		if err = s.BindAssignment(ctx, tx, "unstarted", "unstarted-start", unstarted); err != nil {
			return err
		}
		if _, err = s.TaskRequest(ctx, tx, "review"); !errors.Is(err, ErrAssignment) {
			t.Fatalf("A review ignored an author whose start is still open: %v", err)
		}
		for _, state := range []string{"prepared", "uncertain", "started", "exhausted"} {
			if _, err = tx.Exec(ctx, "UPDATE model_policy_attempts SET state=$2 WHERE resolution_id=$1", unstarted.Id, state); err != nil {
				return err
			}
			if _, err = s.TaskRequest(ctx, tx, "review"); !errors.Is(err, ErrAssignment) {
				t.Fatalf("A review ignored an unverified author with the attempt %s: %v", state, err)
			}
		}
		for _, state := range []string{"refused", "ended"} {
			if _, err = tx.Exec(ctx, "UPDATE model_policy_attempts SET state=$2 WHERE resolution_id=$1", unstarted.Id, state); err != nil {
				return err
			}
			got, err := s.TaskRequest(ctx, tx, "review")
			if err != nil || !slices.Equal(got.Request.AuthorVendors, []string{"openai"}) {
				t.Fatalf("A worker that never started blocked the review with the attempt %s: %v %v", state, got.Request.AuthorVendors, err)
			}
		}
		if _, err = tx.Exec(ctx, "UPDATE model_policy_assignments SET state='cancelled' WHERE agent_id='author'"); err != nil {
			return err
		}
		if _, err = s.TaskRequest(ctx, tx, "review"); !errors.Is(err, ErrAssignment) {
			t.Fatalf("A review started without any verified author: %v", err)
		}
		if _, err = tx.Exec(ctx, "UPDATE model_policy_assignments SET state='completed' WHERE agent_id='author'"); err != nil {
			return err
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
CREATE TABLE agents(id text PRIMARY KEY, project_id text);
INSERT INTO agents VALUES ('adhoc-author','project');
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
