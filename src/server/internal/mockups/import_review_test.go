package mockups

import (
	"context"
	"fmt"
	"strings"
	"testing"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/board"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest/migrated"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
)

func TestImportReviewWorkersAreBoundToTheCandidate(t *testing.T) {
	db := migrated.OpenSQLite(t, projects.Migrations())
	s := new(Service)
	s.StartImportReviewer = func(ctx context.Context, tx *store.Tx, machine string, r agents.WorkerStart) (agents.StartedWorker, error) {
		if r.InLeadCheckout || r.Review.StartPoint != "tip" || r.Review.SubjectAgent != "lead" || r.LeadID != "lead" || machine != "runner" {
			t.Fatal("review did not use isolated tip")
		}
		if r.AssignmentLabel == "Import review · queued" {
			return agents.StartedWorker{}, &agents.NoPlace{Reason: "capacity"}
		}
		_, err := tx.Exec(ctx, "INSERT INTO agents(id,project_id,started_by_agent_id,role) VALUES($1,'p','lead','reviewer')", r.AssignmentLabel)
		return agents.StartedWorker{ID: r.AssignmentLabel, ProjectID: "p"}, err
	}
	if err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, `CREATE TABLE thread_items(agent_id TEXT,turn INTEGER,kind TEXT,note_kind INTEGER);
 CREATE TABLE agent_waiting_notices(lead_id TEXT, worker_id TEXT);
 CREATE TABLE agents(id TEXT PRIMARY KEY, project_id TEXT, started_by_agent_id TEXT,role TEXT,state TEXT DEFAULT 'working',active_turn INTEGER DEFAULT 1,cancel_requested_turn INTEGER,last_turn INTEGER DEFAULT 1,resume_mark TEXT,owner_stopped_start TEXT,start_id TEXT DEFAULT 'start');
  INSERT INTO repositories(id,name,main_branch,remote_omitted) VALUES ('repo','Example','main',true);
  INSERT INTO projects(id,repository_id,folder_id,machine_id,lead_agent_id,name,goal,kind,branch,merge_target,import_request_id,import_start_commit)
  VALUES('p','repo','folder','runner','lead','Import','Goal','import','lead','main','request','source');
  INSERT INTO import_candidate_reviews(project_id,commit_id,input_key,scope_revision,manifest) VALUES('p','tip','input','scope','frozen');`); err != nil {
			return err
		}
		progress := &link.ImportReviewProgress{Commit: "tip", Manifest: "frozen", Assignments: []*link.ImportReviewAssignment{{Id: "1", Area: "guide", Reviewer: "a", Brief: "Inspect guide"}, {Id: "2", Area: "integration", Reviewer: "b", Brief: "Inspect flow"}}}
		if err := s.startReviewers(ctx, tx, "p", "lead", "runner", progress); err != nil {
			return err
		}
		progress.Assignments = append(progress.Assignments, &link.ImportReviewAssignment{Id: "3", Area: "queued"})
		if err := s.startReviewers(ctx, tx, "p", "lead", "runner", progress); err != nil {
			t.Fatalf("existing reviewers still occupy both places: %v", err)
		}
		progress.Assignments = progress.Assignments[:2]
		saved := mockRevision{number: 1, record: &link.RecordMocksRequest{
			Screens: []*link.MockScreenRecord{{Id: "home", Kind: link.ScreenKind_SCREEN_KIND_PHONE, Path: "home.html",
				States: []*link.MockStateRecord{{Name: "open", Path: "open.html"}}}},
			Components: []*link.MockComponentRecord{{Id: "button", DemoPath: "button.html"}},
		}}
		reviewer := "Import review · integration"
		payload := fmt.Sprintf("[%q]", strings.Repeat("à", recordPageBytes))
		progress.Assignments[1].Evidence = []byte(payload)
		encoded, err := proto.Marshal(progress)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "UPDATE import_candidate_reviews SET pending=$1", encoded); err != nil {
			return err
		}
		req := &link.ReadDesignRecordRequest{Kind: "review_evidence"}
		var joined strings.Builder
		for {
			page, err := assignmentEvidencePage(ctx, tx, "p", reviewer, req)
			if err != nil {
				return err
			}
			joined.WriteString(page.Fragment)
			if page.NextCursor == nil {
				break
			}
			req.Cursor = page.NextCursor
		}
		if req.Cursor == nil || joined.String() != payload {
			t.Fatal("missing or changed evidence pages")
		}
		for _, other := range []string{"foreign", "Import review · guide"} {
			if _, err := assignmentEvidencePage(ctx, tx, "p", other, req); err == nil {
				t.Fatal("read outside assignment", other)
			}
		}
		req.Cursor = nil
		pages, token, turn, err := candidateSweep(ctx, tx, "p", reviewer, saved)
		if err != nil || turn != 1 || token == "" || len(pages) != 3 || pages[0].Viewport != "phone" || pages[1].State != "open" || pages[2].Target != "demo:button" {
			t.Fatal("candidate sweep coverage", pages, turn, err)
		}
		saved.number++
		if _, changed, _, err := candidateSweep(ctx, tx, "p", reviewer, saved); err != nil || changed == token {
			t.Fatal("stale cursor", err)
		}
		if _, _, _, err := candidateSweep(ctx, tx, "p", "Import review · guide", saved); err == nil {
			t.Fatal("sweep outside assigned area")
		}
		if lead, handled, err := s.ImportReviewReply(ctx, tx, "foreign", true); err != nil || handled || lead != "" {
			t.Fatal("foreign writer", err)
		}
		for _, a := range progress.Assignments {
			var worker string
			if err := tx.QueryRow(ctx, "SELECT worker_id FROM import_review_workers WHERE assignment_id=$1", a.Id).Scan(&worker); err != nil {
				return err
			}
			if lead, handled, err := s.ImportReviewReply(ctx, tx, worker, false); err != nil || !handled || lead != "" {
				t.Fatal("cancelled prior turn consumed the active assignment", lead, err)
			}
			if _, err := tx.Exec(ctx, `UPDATE agents SET active_turn=NULL WHERE id=$1`, worker); err != nil {
				return err
			}
			saved, err := protojson.Marshal(&link.SubmitImportReviewRequest{Assignment: a.Id, Candidate: "frozen", Commit: "tip", Approved: proto.Bool(false), Findings: []*link.ImportReviewFinding{{Output: "guide", Key: "source", Detail: "answer-" + a.Id}}})
			if err != nil {
				return err
			}
			if _, err = tx.Exec(ctx, "UPDATE import_review_workers SET answer=$2 WHERE worker_id=$1", worker, string(saved)); err != nil {
				return err
			}
			lead, handled, err := s.ImportReviewReply(ctx, tx, worker, true)
			if err != nil || !handled || (lead == "lead") != (a.Id == "2") {
				t.Fatal(lead, handled, err)
			}
		}
		if _, err := assignmentEvidencePage(ctx, tx, "p", reviewer, req); err == nil {
			t.Fatal("read after answer")
		}
		if _, _, _, err := candidateSweep(ctx, tx, "p", reviewer, saved); err == nil {
			t.Fatal("completed reviewer can still inspect a candidate")
		}
		var count int
		if err := tx.QueryRow(ctx, "SELECT count(*) FROM import_review_workers WHERE answer IS NOT NULL").Scan(&count); err != nil || count != 2 {
			t.Fatal("lost result", err)
		}
		if _, err := tx.Exec(ctx, "UPDATE agents SET owner_stopped_start=start_id WHERE id=$1", reviewer); err != nil {
			return err
		}
		complete, err := reviewAnswers(ctx, tx, "p", "frozen")
		if err != nil || len(complete) != 2 || complete[1].Stopped {
			t.Fatal("stopping a completed reviewer invalidated the answer", err)
		}
		if _, err := tx.Exec(ctx, "UPDATE agents SET owner_stopped_start=NULL WHERE id=$1", reviewer); err != nil {
			return err
		}
		if complete[1].GetVerdict().GetFindings()[0].Detail != "answer-2" {
			t.Fatal("wrong recorded finding", complete)
		}
		if _, err := tx.Exec(ctx, `UPDATE import_review_workers SET answer=NULL;
        UPDATE agents SET state='idle',active_turn=NULL;
        UPDATE agents SET state='failed', resume_mark='with_turn' WHERE id='Import review · integration'`); err != nil {
			return err
		}
		if err := s.startReviewers(ctx, tx, "p", "lead", "runner", progress); err != nil {
			return err
		}
		var idle, resuming bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM import_review_workers WHERE area='integration' AND answer IS NULL),
        EXISTS(SELECT 1 FROM import_review_workers WHERE area='guide' AND answer='')`).Scan(&resuming, &idle); err != nil || !idle || !resuming {
			t.Fatal("wrong recovery for failed or resuming reviewer", idle, resuming, err)
		}
		if _, err := tx.Exec(ctx, `UPDATE import_review_workers SET answer=NULL, reminded=true WHERE area='guide';
 INSERT INTO agent_waiting_notices VALUES('Import review · guide','Import review · guide')`); err != nil {
			return err
		}
		if err := s.startReviewers(ctx, tx, "p", "lead", "runner", progress); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, "SELECT answer IS NULL FROM import_review_workers WHERE area='guide'").Scan(&idle); err != nil || !idle {
			t.Fatal("closed an assignment before its queued reminder reached the reviewer", err)
		}
		if _, err := tx.Exec(ctx, `DELETE FROM agent_waiting_notices;
 INSERT INTO thread_items VALUES ('Import review · integration',1,'note',3);
 UPDATE agents SET state='idle',resume_mark=NULL WHERE id='Import review · integration'`); err != nil {
			return err
		}
		if err := s.startReviewers(ctx, tx, "p", "lead", "runner", progress); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `SELECT answer IS NULL FROM import_review_workers WHERE area='integration'`).Scan(&resuming); err != nil || !resuming {
			t.Fatal("quota wait lost the review assignment", err)
		}
		if _, err := tx.Exec(ctx, "UPDATE import_candidate_reviews SET last_wait=$1", board.ImportReviewStoppedWait); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE import_review_workers SET answer=NULL;
   UPDATE agents SET state='failed',resume_mark=NULL;
   UPDATE agents SET state='stopped',owner_stopped_start=start_id WHERE id='Import review · integration'`); err != nil {
			return err
		}
		if err := s.startReviewers(ctx, tx, "p", "lead", "runner", progress); err != nil {
			return err
		}
		if lead, _, err := s.ImportReviewReply(ctx, tx, "Import review · integration", false); err != nil || lead != "lead" {
			t.Fatal("owner stop left the lead asleep", lead, err)
		}
		var wait string
		if err := tx.QueryRow(ctx, "SELECT last_wait FROM import_candidate_reviews").Scan(&wait); err != nil || wait != board.ImportReviewStoppedWait {
			t.Fatal("a pending stop may wake the lead twice", err)
		}
		var stopped, failed bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM import_review_workers WHERE area='integration' AND answer IS NULL),
    EXISTS(SELECT 1 FROM import_review_workers WHERE area='guide' AND answer='')`).Scan(&stopped, &failed); err != nil || !stopped || !failed {
			t.Fatal(stopped, failed, err)
		}
		if _, _, err := s.ImportReviewReply(ctx, tx, reviewer, true); err != nil {
			return err
		}
		answers, err := reviewAnswers(ctx, tx, "p", "frozen")
		if err != nil || len(answers) != 2 || answers[0].Stopped || !answers[1].Stopped || answers[1].Verdict != nil {
			t.Fatal("a stopped reviewer acquired a verdict", answers, err)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestRepeatedPartsAreBoundToTheCandidate(t *testing.T) {
	progress := new(web.GetImportProgressResponse)
	for i := range 60 {
		progress.UnresolvedFamilies = append(progress.UnresolvedFamilies, &web.ImportUnresolvedFamily{Id: fmt.Sprint(i), Reason: "repeated", Source: "button", Screens: []string{"home", "panel"}})
	}
	e, err := reviewRepeatEvidence(progress)
	if err != nil || e["groups"] != "60" || len(e) != 26 || !strings.Contains(e["1 0"], "button") {
		t.Fatal(e, err)
	}
	progress.UnresolvedFamilies[59].Screens[0] = "changed"
	next, err := reviewRepeatEvidence(progress)
	if err != nil || e["composition"] == next["composition"] {
		t.Fatal("a changed repeat outside of the examples did not invalidate the manifest", err)
	}
}
