package board

import (
	"context"
	"errors"
	"strings"
	"testing"

	"google.golang.org/protobuf/proto"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

func TestImportAfterRefusedPreviews(t *testing.T) {
	t.Parallel()
	t.Run("SQLite", func(t *testing.T) { testImportAfterRefusedPreviews(t, personalWorkflow(t)) })
	t.Run("PostgreSQL", func(t *testing.T) { testImportAfterRefusedPreviews(t, newFixture(t)) })
}

func testImportAfterRefusedPreviews(t *testing.T, f *fixture) {
	guide := f.plan(lead, "The guide")
	f.write("decide after Skip previews", func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, `
 ALTER TABLE projects ADD COLUMN import_session bytea;
 ALTER TABLE projects ADD COLUMN archived boolean DEFAULT false;
 ALTER TABLE agents ADD COLUMN start_id text DEFAULT 'start';
 ALTER TABLE agents ADD COLUMN session_id text DEFAULT 'old';
 ALTER TABLE agents ADD COLUMN run_id text DEFAULT 'run';
 CREATE TABLE import_local_delivery(project_id text,base_commit text,delivered_commit text);
 CREATE TABLE import_github_delivery(project_id text,base_commit text,verified_commit text,previous_basic text);
 CREATE TABLE project_merges(project_id text,published_head text,state text,github_merge_commit text,delivery_phase text DEFAULT '',delivery_error text DEFAULT '',delivery_next timestamptz);
 CREATE TABLE repository_imports(repository_id text,state text);
 CREATE TABLE requests(id text,project_id text,open boolean,closed_at timestamptz,outcome smallint,body bytea,answer bytea);
 CREATE TABLE import_choices(project_id text,kind text,request_id text);
 ALTER TABLE import_options ADD COLUMN verified_source text DEFAULT '';
 ALTER TABLE import_options ADD COLUMN previous_source text DEFAULT '';
 INSERT INTO import_options(project_id) VALUES('p1');
 INSERT INTO import_discovery(project_id,part,state) VALUES('p1','architecture','mapped');
 UPDATE agents SET state='working';
 UPDATE projects SET kind='import' WHERE id='p1';`); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "UPDATE sprints SET phase_id='done',accepted_sha256=$2 WHERE id=$1", guide.SprintId, make([]byte, 32)); err != nil {
			return err
		}
		choice := func(timing web.ImportExtraChoice_Timing) *web.ImportExtras {
			return &web.ImportExtras{Cells: []*web.ImportExtraChoice{{Component: "web", Part: web.ImportPart_IMPORT_PART_INTERFACE, Timing: timing}}}
		}
		later, now := choice(web.ImportExtraChoice_TIMING_AS_YOU_GO), choice(web.ImportExtraChoice_TIMING_NOW)
		state := func(want web.ImportStatus, phase, policy string) {
			t.Helper()
			var status int32
			var at, setup string
			var answers int
			if err := tx.QueryRow(ctx, `SELECT p.import_status,s.phase_id,o.setup_policy,(SELECT count(*) FROM import_choices) FROM projects p
 JOIN project_stages s ON s.project_id=p.id JOIN import_options o ON o.project_id=p.id WHERE p.id='p1'`).Scan(&status, &at, &setup, &answers); err != nil {
				t.Fatal(err)
			}
			if web.ImportStatus(status) != want || at != phase || setup != policy || (answers == 0) != (policy == "") {
				t.Fatalf("got %s in %s with %q and %d answers, want %s in %s with %q", web.ImportStatus(status), at, setup, answers, want, phase, policy)
			}
		}
		finish := func(want web.ImportStatus) {
			t.Helper()
			// Only the owner ends an import that leaves something open.
			if want == web.ImportStatus_IMPORT_STATUS_PARTIAL {
				if _, err := tx.Exec(ctx, "UPDATE projects SET import_end_requested=true WHERE id='p1'"); err != nil {
					t.Fatal(err)
				}
			}
			_, got, err := FinishImport(ctx, tx, "m1", &link.CallToolRequest{AgentId: lead, StartId: "start", RunId: "run", Tool: &link.CallToolRequest_FinishImport{FinishImport: &link.FinishImportRequest{SessionReport: "The guide is delivered."}}})
			if err != nil || got != want {
				t.Fatal(got, want, err)
			}
		}
		// Every case starts where the owner refused previews and everything else was delivered.
		refuse := func() {
			t.Helper()
			if _, err := tx.Exec(ctx, `UPDATE projects SET import_status=1,import_session=NULL,
 import_extras='{"cells":[{"component":"web","part":"IMPORT_PART_INTERFACE","timing":1}]}' WHERE id='p1';
 UPDATE import_options SET setup_policy='skip';
 DELETE FROM import_choices;
 INSERT INTO import_choices VALUES('p1','environment','r');
 UPDATE project_stages SET phase_id='handover',end_result_agreed=true WHERE project_id='p1'`); err != nil {
				t.Fatal(err)
			}
		}
		decide := func(extras *web.ImportExtras, tell bool) {
			t.Helper()
			if got, err := ReconsiderPreviews(ctx, tx, "p1", extras); err != nil || got != tell {
				t.Fatal(got, err)
			}
		}

		refuse()
		finish(web.ImportStatus_IMPORT_STATUS_PARTIAL)
		if err := AcceptImportStart(ctx, tx, lead); err != nil {
			return err
		}
		// Only the decision is open again. The accepted stages stay.
		state(web.ImportStatus_IMPORT_STATUS_IN_PROGRESS, "handover", "skip")
		decide(later, true)
		// The interface waits for later. That is no permission to run the application.
		state(web.ImportStatus_IMPORT_STATUS_IN_PROGRESS, "handover", "skip")
		if _, err := ReconsiderPreviews(ctx, tx, "p1", later); !errors.Is(err, ErrNoPreviewDecision) {
			t.Fatal("the decision was taken twice", err)
		}
		finish(web.ImportStatus_IMPORT_STATUS_COMPLETE)
		if _, err := ReconsiderPreviews(ctx, tx, "p1", now); !errors.Is(err, ErrNoPreviewDecision) {
			t.Fatal("reopened a completed import", err)
		}

		// Only an interface cell on Now takes the refusal back.
		refuse()
		decide(later, true)
		decide(now, true)
		state(web.ImportStatus_IMPORT_STATUS_IN_PROGRESS, "import", "")

		// The lead has ended, and nothing else is outstanding.
		refuse()
		finish(web.ImportStatus_IMPORT_STATUS_PARTIAL)
		decide(later, false)
		state(web.ImportStatus_IMPORT_STATUS_COMPLETE, "handover", "skip")

		// The same cells on Now need a new permission, and the import goes back to its parts.
		refuse()
		finish(web.ImportStatus_IMPORT_STATUS_PARTIAL)
		decide(now, false)
		state(web.ImportStatus_IMPORT_STATUS_PARTIAL, "handover", "")
		if err := AcceptImportStart(ctx, tx, lead); err != nil {
			return err
		}
		state(web.ImportStatus_IMPORT_STATUS_IN_PROGRESS, "import", "")

		refuse()
		decide(now, true)
		state(web.ImportStatus_IMPORT_STATUS_IN_PROGRESS, "import", "")

		// The next delivery starts from the merged pull request and replaces the delivered setup.
		refuse()
		if _, err := tx.Exec(ctx, `INSERT INTO import_github_delivery VALUES('p1','start','verified','');
 INSERT INTO project_merges(project_id,published_head,state,github_merge_commit) VALUES('p1','verified','merged','merge');
 UPDATE import_options SET verified_source='source',previous_source='',refresh_base=''`); err != nil {
			return err
		}
		decide(now, true)
		var base, verified, before, source, refresh string
		if err := tx.QueryRow(ctx, "SELECT base_commit,verified_commit,previous_basic,previous_source,refresh_base FROM import_github_delivery JOIN import_options USING(project_id)").Scan(&base, &verified, &before, &source, &refresh); err != nil {
			return err
		}
		if base != "merge" || verified != "" || before != "verified" || source != "source" || refresh != "merge" {
			t.Fatal("the next delivery repeats the last one", base, verified, before, source, refresh)
		}
		// The machine may not have the merge commit yet, so Studio fetches it for the lead.
		var fetch string
		if err := tx.QueryRow(ctx, "SELECT delivery_phase FROM project_merges").Scan(&fetch); err != nil || fetch != "fetch" {
			t.Fatal("the merge commit is not requested", fetch, err)
		}
		if _, err := tx.Exec(ctx, "UPDATE projects SET import_request_id='request' WHERE id='p1'"); err != nil {
			return err
		}
		b, told := f.board, len(f.told)
		if err := b.ImportMergeFetched(ctx, tx, "p1"); err != nil || len(f.told) != told {
			t.Fatal("announced a commit that the machine does not have", err)
		}
		if _, err := tx.Exec(ctx, "UPDATE project_merges SET delivery_phase='',delivery_error=''"); err != nil {
			return err
		}
		if err := b.ImportMergeFetched(ctx, tx, "p1"); err != nil {
			return err
		}
		if len(f.told) != told+1 || !strings.Contains(f.told[told], "merge the commit merge into the import branch") {
			t.Fatal("the lead does not know which commit to integrate", f.told[told:])
		}
		if _, err := tx.Exec(ctx, "DELETE FROM import_github_delivery; DELETE FROM project_merges; UPDATE import_options SET refresh_base=''; UPDATE projects SET import_request_id=NULL WHERE id='p1'"); err != nil {
			return err
		}

		// Without the map, the decision alone does not complete the import.
		refuse()
		data, err := proto.Marshal(&link.ImportSession{Report: "Report.", Archived: true, Remaining: &link.ImportRemainder{Architecture: true, Cells: now.Cells}})
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "UPDATE projects SET import_status=3,import_session=$1 WHERE id='p1'", data); err != nil {
			return err
		}
		decide(later, false)
		state(web.ImportStatus_IMPORT_STATUS_PARTIAL, "handover", "skip")

		refuse()
		if _, err := tx.Exec(ctx, "UPDATE project_stages SET phase_id='publishing' WHERE project_id='p1'"); err != nil {
			return err
		}
		if _, err := ReconsiderPreviews(ctx, tx, "p1", later); !errors.Is(err, ErrNoPreviewDecision) {
			t.Fatal("changed the selection of a delivery in flight", err)
		}

		refuse()
		if _, err := tx.Exec(ctx, "UPDATE projects SET import_end_requested=true WHERE id='p1'"); err != nil {
			return err
		}
		if _, err := ReconsiderPreviews(ctx, tx, "p1", later); !errors.Is(err, ErrNoPreviewDecision) {
			t.Fatal("changed the selection of an ending import", err)
		}
		return nil
	})
}
