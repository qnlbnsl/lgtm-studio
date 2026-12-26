package board

import (
	"context"
	"slices"
	"strings"
	"testing"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// The choice of these imports: the site now, the admin pages later, the tests of the site and the API now.
const approvalExtras = `{"suites":["unit"],"cells":[
 {"component":"src/site","part":"IMPORT_PART_INTERFACE","timing":"TIMING_NOW"},
 {"component":"src/site/admin","part":"IMPORT_PART_INTERFACE","timing":"TIMING_AS_YOU_GO"},
 {"component":"src/site","part":"IMPORT_PART_TESTS","timing":"TIMING_NOW"},
 {"component":"src/api","part":"IMPORT_PART_TESTS","timing":"TIMING_SKIP"}]}`

const approvalInventory = `{"head":"original","components":[{"name":"src/site","screens":12,"tests":4,"subpaths":[{"name":"src/site/admin","screens":3}]},
 {"name":"src/api","tests":9},{"name":"src/legacy","screens":2,"tests":2},{"name":"design"}]}`

const approvalSuites = `{"suites":[{"key":"unit","kind":"go"},{"key":"e2e","kind":"playwright"}]}`

const siteStatement = "The site in `src/site` is in OpenPencil with sample data from `src/api`.\n- [design-edit:design/site.fig] The drawing holds each screen.\n- [screens:12] Each screen opens.\n- [components:linked] Each component links to its source."

func approvalFixture(t *testing.T, f *fixture) {
	t.Helper()
	f.write("prepare a direct import", func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, `ALTER TABLE projects ADD COLUMN import_deliverables text;
 CREATE TABLE requests(id text, project_id text, open boolean, outcome smallint, agent_id text, kind text);
 CREATE TABLE import_choices(project_id text,kind text,request_id text);
 CREATE TABLE mockup_revisions(scope text,revision bigint,record bytea);
 DELETE FROM project_stages WHERE project_id='p1';
 INSERT INTO import_discovery(project_id,part,state) VALUES('p1','products','reported');`); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE projects SET import_start_commit='original',import_request_id='import',import_deliverables='["The guide describes the repository"]',
 import_extras=$1,import_extras_inventory=$2 WHERE id='p1'`, approvalExtras, approvalInventory); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "INSERT INTO import_options(project_id,setup_policy,test_definition) VALUES('p1','manual',$1)", approvalSuites); err != nil {
			return err
		}
		_, err := f.board.EnterFirstPhase(ctx, tx, "p1")
		return err
	})
}

func bothStores(t *testing.T, run func(*testing.T, *fixture)) {
	t.Helper()
	t.Run("SQLite", func(t *testing.T) { t.Parallel(); run(t, personalWorkflow(t)) })
	t.Run("PostgreSQL", func(t *testing.T) { t.Parallel(); run(t, newFixture(t)) })
}

func (f *fixture) confirmScope(req *link.WriteEndResultRequest) *link.WriteEndResultResult {
	f.t.Helper()
	req.ImportScopeReady = true
	return must(f, "confirm the scope", func(ctx context.Context, tx *store.Tx) (*link.WriteEndResultResult, error) {
		return f.board.WriteEndResult(ctx, tx, lead, req)
	})
}

func (f *fixture) importStage() *web.ProjectStage {
	f.t.Helper()
	return must(f, "read the stage", func(ctx context.Context, tx *store.Tx) (*web.ProjectStage, error) {
		stage, _, err := loadStage(ctx, tx, "p1")
		return stage, err
	})
}

func guide(text string) *link.StatementSpec {
	return &link.StatementSpec{Number: new(uint32(1)), Text: text}
}

func TestSavedExtrasStartTheImport(t *testing.T) {
	t.Parallel()
	bothStores(t, func(t *testing.T, f *fixture) {
		approvalFixture(t, f)
		f.told = nil
		result := f.confirmScope(&link.WriteEndResultRequest{Statements: []*link.StatementSpec{
			guide("The guide in `.lgtm/repository.md` describes `src/site`, `src/api` and `src/legacy`.\n- It lists the install command and the suites `unit` and `e2e`."),
			{Text: siteStatement},
			{Text: "The tests of `src/site` are matched to the suite `unit`."},
			{Text: "The product code stays unchanged.", Exclusion: true},
		}})
		if !result.ApprovedByExtras || len(result.OwnerDecides) > 0 {
			t.Fatalf("The saved Extras did not approve the requirements: %v", result)
		}
		stage := f.importStage()
		if er := stage.EndResult; stage.PhaseId != "import" || !er.Agreed || !er.AgreedByExtras || er.GetAgreedRevision() != result.Revision || len(er.ApprovalReasons) > 0 {
			t.Fatalf("The import holds %v.", stage)
		}
		var sprints int
		f.write("count the assignments", func(ctx context.Context, tx *store.Tx) error {
			return tx.QueryRow(ctx, "SELECT count(*) FROM sprints WHERE project_id='p1' AND phase_id='queued'").Scan(&sprints)
		})
		if sprints != 3 {
			t.Fatalf("The import has %d assignments.", sprints)
		}
		if len(f.told) != 1 || !strings.Contains(f.told[0], "The Extras that the owner saved approve revision 2") || !strings.Contains(f.told[0], "sprint_id=") {
			t.Fatalf("The lead heard %q.", f.told)
		}
		// Another confirmation and the owner's approval find a started import.
		if _, err := call(f, func(ctx context.Context, tx *store.Tx) (*link.WriteEndResultResult, error) {
			return f.board.WriteEndResult(ctx, tx, lead, &link.WriteEndResultRequest{ImportScopeReady: true})
		}); err == nil {
			t.Fatal("The import started twice.")
		}
		// The owner can reopen the requirements. The approval of Extras is spent, so the owner decides again.
		f.write("reopen the requirements", func(ctx context.Context, tx *store.Tx) error { return f.board.reopenEndResult(ctx, tx, "p1") })
		if er := f.importStage().EndResult; er.Agreed || er.AgreedByExtras {
			t.Fatalf("The reopened requirements hold %v.", er)
		}
		f.write("agree again", func(ctx context.Context, tx *store.Tx) error {
			return f.board.AgreeEndResult(ctx, tx, "p1", result.Revision)
		})
		if er := f.importStage().EndResult; !er.Agreed || er.AgreedByExtras {
			t.Fatalf("The owner's own agreement holds %v.", er)
		}
	})
}

// Everything outside the choice waits, and the owner reads the reason beside the approval.
func TestRequirementsOutsideExtrasWait(t *testing.T) {
	t.Parallel()
	site := &link.StatementSpec{Text: siteStatement}
	for name, test := range map[string]struct {
		statements []*link.StatementSpec
		before     string
		want       string
	}{
		"a part for later": {[]*link.StatementSpec{site, {Text: "- [screens:3] The admin pages in `src/site/admin` open."}}, "",
			"Statement 3 includes the user interface of src/site/admin, which Extras do not import now."},
		"a component outside the products": {[]*link.StatementSpec{{Text: siteStatement + "\n- [screen:old] The page in `src/legacy` opens."}}, "",
			"Statement 2 includes the user interface of src/legacy, which Extras do not hold."},
		"screens without a path": {[]*link.StatementSpec{site, {Text: "- [screens:4] Four more pages open."}}, "",
			"Statement 3 names no user interface that Extras import now."},
		"skipped tests": {[]*link.StatementSpec{site, {Text: "The tests of `src/api` are matched to suites."}}, "",
			"Statement 3 includes the tests of src/api, which Extras do not import now."},
		"a suite that was not chosen": {[]*link.StatementSpec{site, {Text: "The tests of `src/site` are matched to `e2e`."}}, "",
			"Statement 3 uses the test suite e2e, which the owner did not choose."},
		"a guide that runs a suite": {[]*link.StatementSpec{guide("The guide describes the repository.\n- Run `e2e` before the handover."), site}, "",
			"Statement 1 uses the test suite e2e, which the owner did not choose."},
		"an installation": {[]*link.StatementSpec{{Text: siteStatement + "\n- Install the missing packages first."}}, "",
			"Statement 2 installs packages, which the owner has not permitted."},
		"a tool of the machine": {[]*link.StatementSpec{{Text: siteStatement + "\n- Run brew install chromium."}}, "UPDATE import_options SET setup_policy='prepare' WHERE project_id='p1'",
			"Statement 2 installs a tool on the machine."},
		"refused previews": {[]*link.StatementSpec{site}, "UPDATE import_options SET setup_policy='skip' WHERE project_id='p1'",
			"Statement 2 needs the running application, which the owner has not permitted."},
		"product work": {[]*link.StatementSpec{guide("The guide describes the repository.\n- Refactor the site into smaller files."), site}, "",
			"Statement 1 asks for work that is no part of an import."},
		"unknown work": {[]*link.StatementSpec{site, {Text: "The team keeps a list of its meetings."}}, "", "Statement 3 names no part of the import."},
		"a proposal":   {[]*link.StatementSpec{site, addition("Add a search to the guide.")}, "", "Statement 3 is a proposal."},
		"an exclusion of chosen work": {[]*link.StatementSpec{site, {Text: "The settings pages of `src/site` stay out.", Exclusion: true}}, "",
			"Statement 3 excludes work on src/site, which Extras import now."},
		"chosen work that is missing": {[]*link.StatementSpec{guide("The guide describes the repository.")}, "", "No statement delivers the user interface of src/site."},
		"a scan of another commit": {[]*link.StatementSpec{site}, "UPDATE projects SET import_start_commit='other' WHERE id='p1'",
			"Studio cannot check statement 2 without the scan of the starting commit."},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			bothStores(t, func(t *testing.T, f *fixture) {
				approvalFixture(t, f)
				if test.before != "" {
					f.write("change the choice", func(ctx context.Context, tx *store.Tx) error { _, err := tx.Exec(ctx, test.before); return err })
				}
				f.told = nil
				result := f.confirmScope(&link.WriteEndResultRequest{Statements: test.statements})
				if result.ApprovedByExtras || !slices.Contains(result.OwnerDecides, test.want) {
					t.Fatalf("The lead heard %q, want %q.", result.OwnerDecides, test.want)
				}
				stage := f.importStage()
				if stage.PhaseId != "define" || stage.EndResult.Agreed || !slices.Equal(stage.EndResult.ApprovalReasons, result.OwnerDecides) || len(f.told) > 0 {
					t.Fatalf("The import holds %v and the lead heard %q.", stage, f.told)
				}
				// The owner decides this one.
				if name == "a proposal" {
					return
				}
				f.write("approve by hand", func(ctx context.Context, tx *store.Tx) error {
					return f.board.AgreeEndResult(ctx, tx, "p1", result.Revision)
				})
				if stage := f.importStage(); stage.PhaseId != "import" || stage.EndResult.AgreedByExtras {
					t.Fatalf("The approval left %v.", stage)
				}
			})
		})
	}
}

// A draft that is not confirmed, an ended import and an open question start nothing.
func TestSavedExtrasNeedACurrentConfirmation(t *testing.T) {
	t.Parallel()
	bothStores(t, func(t *testing.T, f *fixture) {
		approvalFixture(t, f)
		write := func(confirm bool) (*link.WriteEndResultResult, error) {
			return call(f, func(ctx context.Context, tx *store.Tx) (*link.WriteEndResultResult, error) {
				return f.board.WriteEndResult(ctx, tx, lead, &link.WriteEndResultRequest{ImportScopeReady: confirm, Statements: []*link.StatementSpec{guide("The guide describes the repository."), {Text: siteStatement}}})
			})
		}
		exec := func(sql string) {
			t.Helper()
			f.write("change the import", func(ctx context.Context, tx *store.Tx) error { _, err := tx.Exec(ctx, sql); return err })
		}
		waits := func(what string) {
			t.Helper()
			if stage := f.importStage(); stage.PhaseId != "define" || stage.EndResult.Agreed {
				t.Fatalf("%s started the import: %v", what, stage)
			}
		}
		if result, err := write(false); err != nil || result.ApprovedByExtras || len(result.OwnerDecides) > 0 {
			t.Fatalf("A draft gave %v and %v.", result, err)
		}
		waits("A draft")
		exec("DELETE FROM end_result_statements WHERE number=2; INSERT INTO requests(id,project_id,agent_id,kind,open) VALUES('q','p1','lead-1','question',true)")
		if _, err := write(true); err == nil || !strings.Contains(err.Error(), "open question") {
			t.Fatalf("The open question gave %v.", err)
		}
		waits("An open question")
		exec("UPDATE requests SET open=false; UPDATE projects SET import_end_requested=true WHERE id='p1'")
		if result, err := write(true); err != nil || result.ApprovedByExtras || len(result.OwnerDecides) != 1 {
			t.Fatalf("The ended import gave %v and %v.", result, err)
		}
		waits("An ended import")
	})
}
