package board

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/acceptance"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/importscope"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

func TestImportTaskTitle(t *testing.T) {
	t.Parallel()
	proposal := []string{"Record design sources: file, contract, tokens and flows", "Mockups project: website screens with sample data"}
	for _, tc := range []struct {
		number     int
		goal, want string
	}{
		{1, "The design file and contract are recorded alongside their sources.", "Record design sources"},
		{2, "The screens are served against a sample dataset.", "Mockups project"},
		{4, "Verify sample data. The test must include empty states.", "Verify sample data"},
		{5, "Read DESIGN.md: check the component states.", "Read DESIGN.md"},
	} {
		if got := importTaskTitle(proposal, tc.number, tc.goal); got != tc.want {
			t.Errorf("task %d: got %q, want %q", tc.number, got, tc.want)
		}
	}
	for _, title := range []string{strings.Repeat("資料", 64), strings.Repeat("a long description ", 7)} {
		got := importTaskTitle([]string{title}, 1, "Detailed requirement")
		if !utf8.ValidString(got) || utf8.RuneCountInString(got) > 42 || len(strings.Fields(got)) > 7 || got == "" {
			t.Fatalf("unbounded title %q", got)
		}
	}
}

func TestDeliverableTitle(t *testing.T) {
	t.Parallel()
	proposal := []string{"The guide describes the repository"}
	const sentence = "The entry, first-run and global screens of src/client are captured.\n- Expected change: the drawing gains one section."
	for _, tc := range []struct {
		number                 int
		goal, assignment, want string
	}{
		{1, "The repository has a guide.", "Repository guide", "The guide describes the repository"},
		{4, sentence, "Entry, first-run and global screens", "Entry, first-run and global screens"},
		{4, sentence, "", "The entry"},
		{5, "Capture dialogs: both themes.", "Renamed", "Capture dialogs"},
	} {
		if got := deliverableTitle(proposal, tc.number, tc.goal, tc.assignment); got != tc.want {
			t.Errorf("deliverable %d: got %q, want %q", tc.number, got, tc.want)
		}
	}
}

func TestScreenTarget(t *testing.T) {
	t.Parallel()
	for goal, want := range map[string]uint32{
		"- [screens:33] Each screen opens.":                            33,
		"- [screens:1] The inventory covers the actual screens.":       0,
		"- [screen:home] Verify Home.\n- [screen:inbox] Verify Inbox.": 2,
		"- [components:linked] Each dialog links to its screen.":       0,
	} {
		if got := screenTarget(acceptance.Checks("draft", goal, "")); got != want {
			t.Errorf("%q: got %d screens, want %d", goal, got, want)
		}
	}
}

func TestImportTaskKeepsRenameAfterRequirementEdit(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.write("prepare an import and change a queued requirement", func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, `ALTER TABLE projects ADD COLUMN import_deliverables text;
UPDATE projects SET import_request_id='import',import_deliverables='["Record design sources: file, tokens and flows"]' WHERE id='p1'`); err != nil {
			return err
		}
		if err := seedImport(ctx, tx, "p1"); err != nil {
			return err
		}
		p, _, err := readProject(ctx, tx, "p1")
		if err != nil {
			return err
		}
		stage, _, err := readStage(ctx, tx, "p1")
		if err != nil {
			return err
		}
		if _, err := f.board.prepareImportAssignments(ctx, tx, p, stage); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE sprints SET name='Catalog artwork' WHERE project_id='p1';
UPDATE end_result_statements SET text='Include the revised artwork and tokens.' WHERE project_id='p1'`); err != nil {
			return err
		}
		summary, err := f.board.prepareImportAssignments(ctx, tx, p, stage)
		if err != nil {
			return err
		}
		var name, goal string
		if err := tx.QueryRow(ctx, "SELECT name,goal FROM sprints WHERE project_id='p1'").Scan(&name, &goal); err != nil {
			return err
		}
		if name != "Catalog artwork" || !strings.Contains(summary, "1. Record design sources") || strings.Contains(summary, name) || goal != "Include the revised artwork and tokens." {
			t.Fatal("the task lost its rename or the new requirement")
		}
		return nil
	})
}

// publishRefusal is a reason of the publisher for the owner.
type publishRefusal string

func (r publishRefusal) Error() string         { return string(r) }
func (r publishRefusal) OwnerSentence() string { return string(r) }

func TestImportNeedsIndependentReviewAndDelivery(t *testing.T) {
	t.Parallel()
	for _, scenario := range []string{"local", "handover", "publishing", "fast-forward", "retry-local", "github", "github-offline", "personal", "personal-handover", "personal-github", "personal-github-offline", "personal-fast-forward", "personal-retry-local"} {
		t.Run(scenario, func(t *testing.T) {
			t.Parallel()
			delivery := scenario
			var f *fixture
			if strings.HasPrefix(delivery, "personal") {
				f = personalWorkflow(t)
				delivery = strings.TrimPrefix(delivery, "personal-")
				if delivery == "personal" {
					delivery = "local"
				}
			} else {
				f = newFixture(t)
			}
			f.write("review and deliver", func(ctx context.Context, tx *store.Tx) error {
				_, err := tx.Exec(ctx, `
 ALTER TABLE projects ADD COLUMN import_deliverables text;
 ALTER TABLE projects ADD COLUMN archived boolean DEFAULT false;
 ALTER TABLE agents ADD COLUMN branch text;
 ALTER TABLE agents ADD COLUMN worktree_path text;
 ALTER TABLE agents ADD COLUMN holds_folder boolean DEFAULT false;
 UPDATE projects SET import_request_id='import',import_deliverables='["Capture the app"]' WHERE id='p1';
 DELETE FROM project_stages WHERE project_id='p1';
 CREATE TABLE agent_waiting_notices(lead_id text);
 CREATE TABLE requests(id text,project_id text,open boolean);
 CREATE TABLE import_github_delivery(project_id text PRIMARY KEY,verified_commit text,base_commit text);
 CREATE TABLE project_merges(project_id text,published_head text,state text,github_merge_commit text,delivery_phase text DEFAULT '',delivery_error text DEFAULT '',delivery_next timestamptz);
 CREATE TABLE import_local_delivery(project_id text PRIMARY KEY);
 ALTER TABLE projects ADD COLUMN folder_id text DEFAULT 'original';
 CREATE TABLE repository_imports(repository_id text PRIMARY KEY,state text,folder_id text,commit_id text DEFAULT '');
 INSERT INTO repository_imports(repository_id,state,folder_id) VALUES('r1','importing','original');
 UPDATE agents SET role='team_lead',worktree_path='/team' WHERE id='builder-1';
 UPDATE agents SET role='reviewer' WHERE id='builder-2';`)
				if err != nil {
					t.Fatal(err)
				}
				b := f.board
				if _, err := b.EnterFirstPhase(ctx, tx, "p1"); err != nil {
					t.Fatal(err)
				}
				if _, err := b.WriteEndResult(ctx, tx, "lead-1", &linkv1.WriteEndResultRequest{
					Statements: []*linkv1.StatementSpec{
						{Number: new(uint32(1)), Text: "Changed title"},
						addition("Write a portable Studio settings file. Add .lgtm/studio.json and merge into the base branch."),
					},
				}); err == nil || !strings.Contains(err.Error(), "Studio creates") {
					t.Fatal("accepted a setup proposal or failed to tell the lead how to correct it", err)
				}
				// No owner response or partial write should be needed after the rejected batch.
				if err = b.AgreeEndResult(ctx, tx, "p1", 1); err != nil {
					t.Fatal(err)
				}
				var sprint string
				if err = tx.QueryRow(ctx, "SELECT id FROM sprints WHERE project_id='p1'").Scan(&sprint); err != nil {
					t.Fatal(err)
				}
				before := len(f.told)
				if _, err = tx.Exec(ctx, "INSERT INTO requests VALUES ('asked','p1',true)"); err != nil {
					t.Fatal(err)
				}
				if err = b.ContinueImport(ctx, tx, "lead-1"); err != nil || len(f.told) != before {
					t.Fatal("advanced with an open question", err)
				}
				if _, err = tx.Exec(ctx, "UPDATE requests SET open=false"); err != nil {
					t.Fatal(err)
				}
				if err = b.ContinueImport(ctx, tx, "lead-1"); err != nil || len(f.told) != before+1 {
					t.Fatal("missed idle lead", err)
				}
				if _, err = tx.Exec(ctx, "INSERT INTO thread_items(agent_id,text) VALUES('lead-1',$1)", strings.TrimPrefix(f.told[before], "lead-1: ")); err != nil {
					t.Fatal(err)
				}
				if err = b.ContinueImport(ctx, tx, "lead-1"); err != nil || len(f.told) != before+1 {
					t.Fatal("repeat wake", err)
				}
				if err = b.StartTeam(ctx, tx, "lead-1", "builder-1", sprint, ""); err != nil {
					t.Fatal(err)
				}
				if err = b.ContinueImport(ctx, tx, lead); err != nil || len(f.told) != before+1 {
					t.Fatal("a healthy team triggered a lead reminder", err)
				}
				advanceImport(t, b, ctx, tx, sprint, "decompose", "One app view")
				advanceImport(t, b, ctx, tx, sprint, "execute", "Solo: A single existing page needs registration.")
				var lastPost string
				reviewStarts := 0
				submit := func(previous string) {
					advanceImport(t, b, ctx, tx, sprint, "collect", "Checked the single page.")
					before := len(f.told)
					if _, err := b.MoveSprint(ctx, tx, "builder-1", &linkv1.MoveSprintRequest{SprintId: sprint, ToPhaseId: "verify", Output: "Local mockup commit"}); err != nil {
						t.Fatal(err)
					}
					if len(f.told) != before+1 || !strings.HasPrefix(f.told[before], lead+": ") || !strings.Contains(f.told[before], importReviewerStart("builder-1")) || !strings.Contains(f.told[before], "1. Capture the app") {
						t.Fatal("missing review instructions on submission")
					}
					handoffs := len(f.told)
					project, _, err := readProject(ctx, tx, "p1")
					if err != nil {
						t.Fatal(err)
					}
					if err = b.importHandoff(ctx, tx, project, sprint, "verify", builder1, lead, "Duplicate"); err != nil {
						t.Fatal(err)
					}
					if err := b.ContinueImport(ctx, tx, "lead-1"); err != nil {
						t.Fatal(err)
					}
					if len(f.told) != handoffs {
						t.Fatal("Verification repeated after the lead finished")
					}
					reminder := f.told[len(f.told)-1]
					for _, part := range []string{"awaiting independent review", "reviewed_subject_id builder-1", "permission_level read_only", "work_area", "complexity_reason", "Omit read_only_boundary"} {
						if !strings.Contains(reminder, part) {
							t.Fatalf("missing %q in review reminder %q", part, reminder)
						}
					}
					var post string
					if err := tx.QueryRow(ctx, "SELECT id FROM posts WHERE project_id='p1' AND event_key LIKE 'import/%/verify/%' ORDER BY sequence DESC LIMIT 1").Scan(&post); err != nil {
						t.Fatal(err)
					}
					if lastPost != "" {
						if ok, err := PendingDelivery(ctx, tx, lastPost, lead); err != nil || ok || lastPost == post {
							t.Fatal("Old verification returned", err)
						}
					}
					lastPost = post
					if ok, err := PendingDelivery(ctx, tx, post, lead); err != nil || !ok {
						t.Fatal("missing verification action", err)
					}
					r, err := PrepareImportReview(ctx, tx, "lead-1", "builder-1")
					if err != nil || r.Sprint != sprint || r.Previous != previous || !strings.Contains(r.Brief, "Capture the app") {
						t.Fatalf("review missing %v %v", err, r)
					}
					if err = r.Bind(ctx, tx, "builder-2"); err != nil {
						t.Fatal(err)
					}
					// Reopening a reviewer is a new attempt even when its
					// previous brief and submitted evidence match exactly.
					reviewStarts++
					start := fmt.Sprintf("review-%d", reviewStarts)
					if _, err := tx.Exec(ctx, "UPDATE agents SET start_id=$1 WHERE id='builder-2'", start); err != nil {
						t.Fatal(err)
					}
					for range 2 {
						if err := b.Opening(ctx, tx, lead, builder2, "", ""); err != nil {
							t.Fatal(err)
						}
					}
					var launches, distinct int
					if err := tx.QueryRow(ctx, `SELECT count(*),count(distinct text) FROM posts WHERE project_id='p1'
                        AND event_key LIKE 'launch/%' AND text LIKE 'Verify deliverable %' AND NOT action_required`).Scan(&launches, &distinct); err != nil || launches != reviewStarts || distinct != reviewStarts || len(f.told) != handoffs {
						t.Fatal("Expected one distinct record per reviewer launch without an extra prompt", launches, distinct, err)
					}
					if ok, err := PendingDelivery(ctx, tx, post, lead); err != nil || ok {
						t.Fatal("stale verification after binding a reviewer", err)
					}
				}
				child, _, err := insertTask(ctx, tx, "p1", sprint, build("Check sample", []string{"sample.go"}), nil, false)
				if err != nil {
					t.Fatal(err)
				}
				if _, err = b.MoveSprint(ctx, tx, "builder-1", &linkv1.MoveSprintRequest{SprintId: sprint, ToPhaseId: "collect", Output: "Ready"}); err == nil {
					t.Fatal("submitted an import with unfinished work")
				}
				if _, err = tx.Exec(ctx, "UPDATE tasks SET state='dropped' WHERE id=$1", child); err != nil {
					t.Fatal(err)
				}
				submit("")
				if _, _, err := insertTask(ctx, tx, "p1", sprint, build("Late work", []string{"late.go"}), nil, false); err == nil {
					t.Fatal("added work during verification")
				}
				good := fmt.Sprintf(`{"pass":true,"checks":[{"id":"%s","evidence":"Examined every requested sample state."}],"findings":[]}`, acceptance.Checks("sprint/"+sprint, "Capture the app", "")[0].Id)
				if handled, err := b.ApplyImportReview(ctx, tx, "builder-1", good); err != nil || handled {
					t.Fatal("the author was able to review their own work", err)
				}
				before = len(f.told)
				if handled, err := b.ApplyImportReview(ctx, tx, "builder-2", `{"pass":false,"checks":[],"findings":["4 error pages"]}`); err != nil || !handled {
					t.Fatal("review not processed", err)
				}
				if err = b.ContinueImport(ctx, tx, lead); err != nil || len(f.told) != before+1 || !strings.HasPrefix(f.told[before], builder1+": ") {
					t.Fatal("repair belongs to the team lead alone", err, f.told[before:])
				}
				if _, err := b.MoveProject(ctx, tx, "lead-1", &linkv1.MoveProjectRequest{ToPhaseId: "delivery"}); err == nil {
					t.Fatal("failed review bypassed")
				}
				if handled, err := b.ApplyImportReview(ctx, tx, "builder-2", good); err != nil || handled {
					t.Fatal("stale result accepted", err)
				}
				submit("builder-2")
				before = len(f.told)
				if handled, err := b.ApplyImportReview(ctx, tx, "builder-2", good); err != nil || !handled {
					t.Fatal("review not applied", err)
				}
				if len(f.told) != before+1 || !strings.HasPrefix(f.told[before], lead+": ") {
					t.Fatal("expected one delivery handoff", f.told[before:])
				}
				if _, err = b.UpdateSprint(ctx, tx, "lead-1", &linkv1.UpdateSprintRequest{SprintId: sprint, Goal: new("Just open the site")}); err == nil {
					t.Fatal("a lead replaced an agreed requirement")
				}
				wantBase := strings.Repeat("c", 40)
				if _, err := tx.Exec(ctx, "UPDATE projects SET import_start_commit=$1 WHERE id='p1'", wantBase); err != nil {
					return err
				}
				if delivery == "local" {
					if _, err = tx.Exec(ctx, "UPDATE sprints SET accepted_sha256=NULL WHERE id=$1", sprint); err != nil {
						return err
					}
					if _, err = b.MoveProject(ctx, tx, "lead-1", &linkv1.MoveProjectRequest{ToPhaseId: "delivery"}); err == nil || !strings.Contains(err.Error(), "independent review") {
						t.Fatal("invalidated result did not block delivery", err)
					}
					before = len(f.told)
					for range 2 {
						if err = b.ContinueImport(ctx, tx, "lead-1"); err != nil {
							t.Fatal("Reopening the review failed", err)
						}
					}
					if len(f.told) != before+1 || !strings.HasPrefix(f.told[before], lead+": ") {
						t.Fatal("expected one renewed verification handoff", f.told[before:])
					}
					r, err := PrepareImportReview(ctx, tx, "lead-1", "builder-1")
					if err != nil || r.Sprint != sprint || !strings.Contains(r.Brief, "Local mockup commit") {
						t.Fatal("submission unavailable for recheck", err)
					}
					if err = r.Bind(ctx, tx, "builder-2"); err != nil {
						return err
					}
					if handled, err := b.ApplyImportReview(ctx, tx, "builder-2", good); !handled || err != nil {
						t.Fatal("recheck failed", err)
					}
				}
				head := strings.Repeat("a", 40)
				published := false
				automatic := delivery == "fast-forward" || delivery == "retry-local"
				attempts := 0
				if automatic {
					if _, err := tx.Exec(ctx, "INSERT INTO import_local_delivery(project_id) VALUES('p1')"); err != nil {
						return err
					}
					b.SetLocalImportDelivery(func(_ context.Context, _ *store.Tx, project, verified string) (bool, error) {
						attempts++
						if project != "p1" || verified != strings.Repeat("a", 40) {
							t.Fatal("delivery targeted an unverified revision")
						}
						return delivery == "fast-forward" || attempts == 2, nil
					})
				}
				if strings.HasPrefix(delivery, "github") {
					if _, err := tx.Exec(ctx, "INSERT INTO import_github_delivery(project_id) VALUES('p1')"); err != nil {
						return err
					}
				}
				b.SetImportDelivery(func(context.Context, *store.Tx, string, bool) (string, string, error) { return head, "", nil }, func(context.Context, *store.Tx, string, string) error {
					if delivery == "github-offline" {
						return publishRefusal("No account.")
					}
					published = true
					return nil
				})
				if delivery == "local" || delivery == "handover" {
					wantBase = strings.Repeat("b", 40)
					if _, err := tx.Exec(ctx, "UPDATE projects SET import_checked_commit=$1 WHERE id='p1'", wantBase); err != nil {
						return err
					}
				}
				if delivery == "handover" {
					wantBase = "refreshed"
					if _, err := tx.Exec(ctx, `INSERT INTO import_options(project_id,refresh_base) VALUES('p1','refreshed');
 INSERT INTO import_discovery(project_id,part,state) VALUES('p1','architecture','working')`); err != nil {
						return err
					}
					if _, err := b.MoveProject(ctx, tx, "lead-1", &linkv1.MoveProjectRequest{ToPhaseId: "delivery"}); err == nil || !strings.Contains(err.Error(), "has no result yet") {
						t.Fatal("delivered before the map", err)
					}
					before = len(f.told)
					// A map without a result waits for the owner's decision in every state that lacks one.
					for _, state := range []string{"working", "pending", "partial", "failed", "interrupted", "blocked"} {
						if _, err := tx.Exec(ctx, "UPDATE import_discovery SET state=$1 WHERE part='architecture'", state); err != nil {
							return err
						}
						if _, err := b.MoveProject(ctx, tx, "lead-1", &linkv1.MoveProjectRequest{ToPhaseId: "delivery"}); err == nil || !strings.Contains(err.Error(), "refreshed Architecture map") {
							t.Fatalf("delivered with a map that is %s: %v", state, err)
						}
						if err := b.ContinueImport(ctx, tx, lead); err != nil || len(f.told) != before {
							t.Fatalf("prompted for delivery with a map that is %s: %v", state, err)
						}
						if _, err := tx.Exec(ctx, "UPDATE import_discovery SET waived=true WHERE part='architecture'"); err != nil {
							return err
						}
						if base, waiting, err := pendingImportRefresh(ctx, tx, "p1"); err != nil || waiting || base != "refreshed" {
							t.Fatalf("the refresh waits although the owner goes on without a map that is %s: %v", state, err)
						}
						if _, err := tx.Exec(ctx, "UPDATE import_discovery SET waived=false WHERE part='architecture'"); err != nil {
							return err
						}
					}
					if _, err := tx.Exec(ctx, "UPDATE import_discovery SET state='mapped' WHERE part='architecture'"); err != nil {
						return err
					}
					// GitHub merged the last delivery, and the machine still fetches the merge commit.
					if _, err := tx.Exec(ctx, `INSERT INTO import_github_delivery(project_id,base_commit) VALUES('p1','refreshed');
 INSERT INTO project_merges(project_id,state,github_merge_commit,delivery_phase,delivery_error) VALUES('p1','merged','refreshed','fetching','The machine is away.')`); err != nil {
						return err
					}
					if _, err := b.MoveProject(ctx, tx, "lead-1", &linkv1.MoveProjectRequest{ToPhaseId: "delivery"}); err == nil || !strings.Contains(err.Error(), "fetching the merge commit refreshed from GitHub. The machine is away.") {
						t.Fatal("delivered before the merge commit arrived", err)
					}
					if err := b.ContinueImport(ctx, tx, lead); err != nil || len(f.told) != before {
						t.Fatal("prompted for delivery before the merge commit arrived", err)
					}
					if _, err := tx.Exec(ctx, "UPDATE project_merges SET delivery_phase='',delivery_error=''"); err != nil {
						return err
					}
					if err := b.ContinueImport(ctx, tx, lead); err != nil || len(f.told) != before+1 || !strings.Contains(f.told[before], "merge the commit refreshed into the import branch") {
						t.Fatal("the lead does not know which commit to integrate", err, f.told[before:])
					}
					if _, err := tx.Exec(ctx, "DELETE FROM import_github_delivery; DELETE FROM project_merges"); err != nil {
						return err
					}
					before = len(f.told)
					if err := b.ContinueImport(ctx, tx, lead); err != nil || len(f.told) != before+1 || !strings.Contains(f.told[before], "move_project") {
						t.Fatal("the idle lead needs a reminder to reconcile the guide", err, f.told[before:])
					}
					if _, err := tx.Exec(ctx, "INSERT INTO thread_items(agent_id,text) VALUES('lead-1',$1)", strings.TrimPrefix(f.told[before], "lead-1: ")); err != nil {
						return err
					}
					if err := b.ContinueImport(ctx, tx, lead); err != nil || len(f.told) != before+1 {
						t.Fatal("repeated the refresh reminder", err)
					}
					if current, _, err := readStage(ctx, tx, "p1"); err != nil || current.PhaseID != "import" {
						t.Fatal("delivered before the guide", err)
					}
				}
				if delivery == "local" {
					if err = b.ContinueImport(ctx, tx, "lead-1"); err != nil {
						t.Fatal(err)
					}
				} else if _, err := b.MoveProject(ctx, tx, "lead-1", &linkv1.MoveProjectRequest{ToPhaseId: "delivery"}); err != nil {
					t.Fatal(err)
				}
				var verifiedBase string
				if err := tx.QueryRow(ctx, "SELECT delivery_base FROM studio_history WHERE repository_id='r1' AND commit_id=$1", head).Scan(&verifiedBase); err != nil || verifiedBase != wantBase {
					t.Fatal("missing verification history", verifiedBase, err)
				}
				if delivery == "handover" {
					var refresh string
					if err := tx.QueryRow(ctx, "SELECT refresh_base FROM import_options WHERE project_id='p1'").Scan(&refresh); err != nil || refresh != "" {
						t.Fatal("verified delivery left the refresh pending", refresh, err)
					}
				}
				var problem string
				wantProblem := map[string]string{"github-offline": "No account.", "retry-local": "The local merge could not finish. The verified import is still on its branch."}[delivery]
				if err := tx.QueryRow(ctx, "SELECT delivery_problem FROM project_stages WHERE project_id='p1'").Scan(&problem); err != nil || problem != wantProblem {
					t.Fatalf("The delivery was refused with %q, want %q: %v", problem, wantProblem, err)
				}
				if delivery == "github" || delivery == "github-offline" {
					var saved string
					if err := tx.QueryRow(ctx, "SELECT verified_commit FROM import_github_delivery WHERE project_id='p1'").Scan(&saved); err != nil || saved != head {
						t.Fatal("Missing verified head", err)
					}
					current, _, err := readStage(ctx, tx, "p1")
					if delivery == "github-offline" {
						if _, err := b.ownerMoveProject(ctx, tx, "p1", "handover"); err == nil {
							t.Fatal("GitHub confirmation bypassed")
						}
						if published || current.PhaseID != "delivery" || err != nil {
							t.Fatal("Lost verification without GitHub credentials", err)
						}
						return nil
					}
					if !published || current.PhaseID != "publishing" || err != nil {
						t.Fatal("Merge was not queued", err)
					}
					if _, err := tx.Exec(ctx, "INSERT INTO project_merges(project_id,delivery_error) VALUES('p1','The base changed.')"); err != nil {
						return err
					}
					if err := b.ImportBlocked(ctx, tx, "p1"); err != nil {
						return err
					}
					if err := tx.QueryRow(ctx, "SELECT delivery_problem FROM project_stages WHERE project_id='p1'").Scan(&problem); err != nil || problem != "The base changed." {
						t.Fatalf("The refusal of GitHub became %q: %v", problem, err)
					}
					current, _, err = readStage(ctx, tx, "p1")
					if err != nil || current.PhaseID != "delivery" {
						t.Fatal("A blocked push should return to delivery")
					}
					published = false
					if _, err := b.ownerMoveProject(ctx, tx, "p1", "publishing"); err != nil || !published {
						t.Fatal("Could not retry the same verified commit", err)
					}
					if err := b.ImportPublished(ctx, tx, "p1", head); err != nil {
						return err
					}
					current, _, err = readStage(ctx, tx, "p1")
					if current.PhaseID != "handover" || err != nil {
						t.Fatal("Not handed over after merge", err)
					}
					return nil
				}
				var localState string
				wantState := "importing"
				if delivery == "fast-forward" {
					wantState = "ready"
				}
				if err := tx.QueryRow(ctx, "SELECT state FROM repository_imports WHERE repository_id='r1'").Scan(&localState); err != nil || localState != wantState || published {
					t.Fatal("Unexpected repository setup state before finish_import", localState, err)
				}
				if automatic {
					if attempts != 1 {
						t.Fatal("expected exactly one automatic delivery attempt")
					}
					if delivery == "retry-local" {
						var commit string
						if err := tx.QueryRow(ctx, "SELECT commit_id FROM repository_imports WHERE repository_id='r1'").Scan(&commit); err != nil || commit != "" {
							t.Fatal("Unmerged setup was marked saved", commit, err)
						}
						head = strings.Repeat("b", 40)
						if _, err := b.ownerMoveProject(ctx, tx, "p1", "handover"); err == nil || attempts != 1 {
							t.Fatal("changed branch passed review")
						}
						head = strings.Repeat("a", 40)
						if _, err := b.ownerMoveProject(ctx, tx, "p1", "handover"); err != nil || attempts != 2 {
							t.Fatalf("local retry failed: %v", err)
						}
					}
					current, _, err := readStage(ctx, tx, "p1")
					if err != nil || current.PhaseID != "handover" || published {
						t.Fatalf("failed local completion %v %v", current, err)
					}
					var folder, commit string
					if err := tx.QueryRow(ctx, "SELECT folder_id,commit_id FROM repository_imports WHERE repository_id='r1' AND state='ready'").Scan(&folder, &commit); err != nil || folder != "original" || commit != head {
						t.Fatal("Local handover lost the verified setup", folder, commit, err)
					}
					return nil
				}
				if delivery == "local" {
					return nil
				}
				if _, err := b.MoveProject(ctx, tx, "lead-1", &linkv1.MoveProjectRequest{ToPhaseId: delivery}); err == nil {
					t.Fatal("agent could choose delivery")
				}
				head = strings.Repeat("b", 40)
				if _, err := b.ownerMoveProject(ctx, tx, "p1", delivery); err == nil || published {
					t.Fatal("branch changed")
				}
				head = strings.Repeat("a", 40)
				if _, err := b.ownerMoveProject(ctx, tx, "p1", delivery); err != nil {
					t.Fatal(err)
				}
				if published != (delivery == "publishing") {
					t.Fatal("wrong delivery")
				}
				if published {
					stage, _, err := readStage(ctx, tx, "p1")
					if err != nil || stage.PhaseID != "publishing" {
						t.Fatal("marked delivered before PR existed")
					}
					if err = b.ImportPublished(ctx, tx, "p1", head); err != nil {
						t.Fatal(err)
					}
				}
				var state string
				if err = tx.QueryRow(ctx, "SELECT state FROM repository_imports WHERE repository_id='r1'").Scan(&state); err != nil || state != "importing" {
					t.Fatal("Delivery ended the import without the session report.", err)
				}
				return nil
			})
		})
	}
}

func TestImportVerdictRejectsMissingEvidence(t *testing.T) {
	t.Parallel()
	for _, s := range []string{"all good", `{"pass":true}`, `{"pass":true,"evidence":"yes","findings":[]}`, `{"pass":true,"required":1,"passed":1,"findings":["missing"],"evidence":"oops"}`, `{"pass":true,"required":1,"passed":1,"findings":[],"evidence":"checked","unchecked":4}`} {
		if pass, _, _ := reviewVerdict(acceptance.Checks("s", "Check all", ""), s); pass {
			t.Errorf("accepted %q", s)
		}
	}
}

func TestImportRegistrationStatements(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ item, tag, seed, outcome string }{
		{importscope.Design, "[design:*]", "The design record includes", "Studio lists the agreed design source."},
		{importscope.Screens, "[screens:1]", "The inventory covers", "Studio lists the agreed screens with realistic sample data."},
		{importscope.Screens, "[components:linked]", "Each component follows", "Each component links to its source, interactive demo and screens."},
	} {
		seeded := importStatement(tc.item)
		revised := preserveRegistration(seeded, "The app reflects the agreed design.")
		if strings.HasPrefix(seeded, "Record ") || !strings.Contains(seeded, tc.tag+" "+tc.seed) || !strings.Contains(revised, tc.tag+" "+tc.outcome) {
			t.Fatalf("Missing acceptance outcome for %s: %s / %s", tc.tag, seeded, revised)
		}
	}
}

func TestImportRetainsConcreteRegistration(t *testing.T) {
	t.Parallel()
	old := "Design and screens.\n- [design:app.fig] Record the file.\n- [screens:37] Include each screen.\n- [screen:home] Include Home."
	changed := preserveRegistration(old, "Use the current app.")
	for _, tag := range []string{"[design:app.fig]", "[screens:37]", "[screen:home]"} {
		if !strings.Contains(changed, tag) {
			t.Fatal("lost", tag)
		}
	}
	if got := preserveRegistration("- [design:*] Register.\n- [screens:1] Verify.", old); got != old {
		t.Fatal(got)
	}
}

func TestComponentCoverage(t *testing.T) {
	t.Parallel()
	if !strings.Contains(preserveRegistration("- [components:linked] Reuse controls.", "Record the screen."), "[components:linked]") {
		t.Fatal("the component check disappeared from the draft")
	}
	record := &linkv1.RecordMocksRequest{Screens: []*linkv1.MockScreenRecord{{Id: "home", Path: "home.html"}, {Id: "team", Path: "team.html"}}}
	if acceptance.ComponentCoverage(record, true, nil) == "" {
		t.Fatal("an inventory of captures passed")
	}
	button := &linkv1.MockComponentRecord{Id: "button", Real: true, SourcePath: "src/button.tsx", DemoPath: "demo.html", ScreenIds: []string{"home"}}
	record.Components = []*linkv1.MockComponentRecord{button}
	if acceptance.ComponentCoverage(record, true, nil) == "" {
		t.Fatal("unlinked screen passed")
	}
	button.ScreenIds = append(button.ScreenIds, "team")
	if why := acceptance.ComponentCoverage(record, true, nil); why != "" {
		t.Fatal(why)
	}
	button.DemoPath = "home.html"
	if acceptance.ComponentCoverage(record, true, nil) == "" {
		t.Fatal("screen masqueraded as demo")
	}
	button.DemoPath = "demo.html"
	button.SourcePath = ""
	if acceptance.ComponentCoverage(record, true, nil) == "" {
		t.Fatal("missing source passed")
	}
}

func TestImportProgressIdentifiesDependentSprint(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.write("import handoff", func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `
 ALTER TABLE projects ADD COLUMN import_deliverables text;
 ALTER TABLE projects ADD COLUMN archived boolean DEFAULT false;
 UPDATE projects SET import_request_id='import',import_deliverables='["Record pages: workspace","Record pages: project"]' WHERE id='p1';
 DELETE FROM project_stages WHERE project_id='p1';
 UPDATE agents SET role='team_lead' WHERE id='builder-1';
 UPDATE agents SET role='reviewer' WHERE id='builder-2';`)
		if err != nil {
			return err
		}
		b := f.board
		if _, err = b.EnterFirstPhase(ctx, tx, "p1"); err != nil {
			return err
		}
		if err = b.AgreeEndResult(ctx, tx, "p1", 1); err != nil {
			return err
		}
		var first, second, goal string
		if err = tx.QueryRow(ctx, `SELECT a.id,b.id,a.goal FROM sprints a JOIN sprints b ON b.project_id=a.project_id
		 WHERE a.project_id='p1' AND a.number=1 AND b.number=2 AND a.name=b.name`).Scan(&first, &second, &goal); err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, "UPDATE sprints SET depends_on=ARRAY[$1::text] WHERE id=$2", first, second); err != nil {
			return err
		}
		if err = b.StartTeam(ctx, tx, "lead-1", "builder-1", first, ""); err != nil {
			return err
		}
		if msg, err := pendingImportStep(ctx, tx, "p1"); err != nil || strings.Contains(msg, second) {
			t.Fatal("premature handoff", msg, err)
		}
		advanceImport(t, b, ctx, tx, first, "decompose", "One workspace")
		advanceImport(t, b, ctx, tx, first, "execute", "Solo: A single workspace is indivisible.")
		advanceImport(t, b, ctx, tx, first, "collect", "Checked workspace.")
		if _, err = b.MoveSprint(ctx, tx, "builder-1", &linkv1.MoveSprintRequest{SprintId: first, ToPhaseId: "verify", Output: "Recorded workspace pages."}); err != nil {
			return err
		}
		review, err := PrepareImportReview(ctx, tx, "lead-1", "builder-1")
		if err != nil {
			return err
		}
		if err = review.Bind(ctx, tx, "builder-2"); err != nil {
			return err
		}
		answer := fmt.Sprintf(`{"pass":true,"checks":[{"id":"%s","evidence":"Opened each requested workspace page with its data."}],"findings":[]}`, acceptance.Checks("sprint/"+first, goal, "")[0].Id)
		if handled, err := b.ApplyImportReview(ctx, tx, "builder-2", answer); !handled || err != nil {
			t.Fatal("review not applied", err)
		}
		next := "sprint_id " + second
		if msg := f.told[len(f.told)-1]; !strings.Contains(msg, next) {
			t.Fatal("handoff omitted next assignment", msg)
		}
		if _, err = b.MoveProject(ctx, tx, "lead-1", &linkv1.MoveProjectRequest{ToPhaseId: "delivery"}); err == nil || !strings.Contains(err.Error(), next) {
			t.Fatal("missing pending sprint", err)
		}
		if _, err = PrepareImportReview(ctx, tx, "lead-1", "builder-1"); err == nil || !strings.Contains(err.Error(), next) {
			t.Fatal("allowed redundant review", err)
		}
		return nil
	})
}

func advanceImport(t *testing.T, b *Board, ctx context.Context, tx *store.Tx, id, to, output string) {
	t.Helper()
	if _, err := b.MoveSprint(ctx, tx, "builder-1", &linkv1.MoveSprintRequest{SprintId: id, ToPhaseId: to, Output: output}); err != nil {
		t.Fatalf("moving to %s: %v", to, err)
	}
}

func TestManualImportBlocked(t *testing.T) {
	for name, fixture := range map[string]func(*testing.T) *fixture{"SQLite": personalWorkflow, "PostgreSQL": newFixture} {
		t.Run(name, func(t *testing.T) {
			f := fixture(t)
			f.write("decline manual publication", func(ctx context.Context, tx *store.Tx) error {
				if _, err := tx.Exec(ctx, `CREATE TABLE import_github_delivery(project_id text);
 CREATE TABLE project_merges(project_id text,delivery_error text);
 UPDATE projects SET kind='import',import_request_id='request' WHERE id='p1';
 UPDATE project_stages SET phase_id='publishing' WHERE project_id='p1'`); err != nil {
					return err
				}
				if err := f.board.ImportBlocked(ctx, tx, "p1"); err != nil {
					return err
				}
				var phase string
				if err := tx.QueryRow(ctx, "SELECT phase_id FROM project_stages WHERE project_id='p1'").Scan(&phase); err != nil {
					return err
				}
				if phase != "delivery" {
					t.Errorf("Manual publication stranded in %s", phase)
				}
				return nil
			})
		})
	}
}

func TestImportVerdictAtEndOfProse(t *testing.T) {
	t.Parallel()
	checks := acceptance.Checks("s", "- Open dialog.", "")
	result := fmt.Sprintf(`{"checks":[{"id":"%s","evidence":"Observed {dialog} with a \"}\" button."}],"findings":[],"pass":true}`, checks[0].Id)
	for _, prefix := range []string{
		"", "Verified. ", "Verified.", "The `dialog` reads \"OK\". ",
		"First sentence. Second sentence! ", "Example:\n```json\n{}\n```\nConfirmed. ",
		"It’s open.\n", "I checked `{dialog}`. ", "Example: `" + result + "`. Verified. ",
		"A 13\" laptop.\n", "The code is in a `<pre>` block.\n", "The <code> element is styled.\n",
		"I check the '90s sample.\n", "Example: `\n", "He said “\n", "Example: `\nVerified. ",
		"    ", "\t", "> quoted\n", "\n~~~json\n", "```json\n", "<pre>\n", "<blockquote>\n",
		"**Verdict:** ", "(final) ", "/p/{id} works. ", result + " ",
	} {
		if pass, why, retry := reviewVerdict(checks, prefix+result+" \r\n"); !pass || retry {
			t.Errorf("%q: %s", prefix, why)
		}
	}
	for _, answer := range []string{
		result + "\nMore", result + " later", "Verified. " + result + ".",
		"~~~json\nVerified. " + result, "```json\nVerdict: " + result,
		"`" + result + "`", "Example: `value " + result, "He said “yes. " + result,
		"Quote: \"" + result + "\"", "Quoted: '" + result, "Quoted: \"" + result,
	} {
		if pass, _, retry := reviewVerdict(checks, answer); pass || !retry {
			t.Errorf("accepted %q", answer)
		}
	}
}
