package board

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/importscope"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/modelpolicy"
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

const (
	screensOf = web.ImportPart_IMPORT_PART_INTERFACE
	testsOf   = web.ImportPart_IMPORT_PART_TESTS
)

func cell(component string, part web.ImportPart) *link.StatementCell {
	return &link.StatementCell{Component: component, Part: part}
}

func cells(list ...*link.StatementCell) *link.StatementScope {
	return &link.StatementScope{Cells: list}
}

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

// guide also documents the tests that the owner imports now, as the lead's instructions ask for.
func guide(text string) *link.StatementSpec {
	scope := cells(cell("src/site", testsOf))
	scope.Guide = true
	return &link.StatementSpec{Number: new(uint32(1)), Text: text, Scope: scope}
}

func site(text string) *link.StatementSpec {
	return &link.StatementSpec{Text: text, Scope: cells(cell("src/site", screensOf))}
}

func (f *fixture) exec(sql string) {
	f.t.Helper()
	f.write("change the import", func(ctx context.Context, tx *store.Tx) error { _, err := tx.Exec(ctx, sql); return err })
}

func TestSavedExtrasStartTheImport(t *testing.T) {
	t.Parallel()
	bothStores(t, func(t *testing.T, f *fixture) {
		approvalFixture(t, f)
		f.told = nil
		result := f.confirmScope(&link.WriteEndResultRequest{Statements: []*link.StatementSpec{
			guide("The guide in `.lgtm/repository.md` describes the repository."),
			site(siteStatement),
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
		if sprints != 2 {
			t.Fatalf("The import has %d assignments.", sprints)
		}
		if len(f.told) != 1 || !strings.Contains(f.told[0], "The Extras that the owner saved approve revision 2") || !strings.Contains(f.told[0], "sprint_id=") {
			t.Fatalf("The lead heard %q.", f.told)
		}
		// Another confirmation finds a started import.
		if _, err := call(f, func(ctx context.Context, tx *store.Tx) (*link.WriteEndResultResult, error) {
			return f.board.WriteEndResult(ctx, tx, lead, &link.WriteEndResultRequest{ImportScopeReady: true})
		}); err == nil {
			t.Fatal("The import started twice.")
		}
		// An addition that the owner accepts is the owner's own agreement.
		added := must(f, "propose an addition", func(ctx context.Context, tx *store.Tx) (*link.WriteEndResultResult, error) {
			return f.board.WriteEndResult(ctx, tx, lead, &link.WriteEndResultRequest{Statements: []*link.StatementSpec{addition("Add a search to the guide.")}})
		})
		if er := f.importStage().EndResult; !er.AgreedByExtras {
			t.Fatal("A proposal alone changed the agreement.")
		}
		f.write("accept the addition", func(ctx context.Context, tx *store.Tx) error {
			return f.board.agreeEndResult(ctx, tx, &web.AgreeEndResultRequest{ProjectId: "p1", Revision: added.Revision, AcceptNumbers: []uint32{4}})
		})
		if er := f.importStage().EndResult; !er.Agreed || er.AgreedByExtras || er.GetAgreedRevision() != added.Revision {
			t.Fatalf("The accepted addition holds %v.", er)
		}
		// The owner can reopen the requirements, and then decides again.
		f.write("reopen the requirements", func(ctx context.Context, tx *store.Tx) error { return f.board.reopenEndResult(ctx, tx, "p1") })
		if er := f.importStage().EndResult; er.Agreed || er.AgreedByExtras {
			t.Fatalf("The reopened requirements hold %v.", er)
		}
		f.write("agree again", func(ctx context.Context, tx *store.Tx) error {
			return f.board.AgreeEndResult(ctx, tx, "p1", added.Revision)
		})
		if er := f.importStage().EndResult; !er.Agreed || er.AgreedByExtras {
			t.Fatalf("The owner's own agreement holds %v.", er)
		}
	})
}

// A changed choice about refused previews takes the confirmation of the scope back during the work.
// The owner still decides about a proposal, which has no confirmation of its own after Define.
func TestImportProposalNeedsNoConfirmationAfterDefine(t *testing.T) {
	t.Parallel()
	bothStores(t, func(t *testing.T, f *fixture) {
		approvalFixture(t, f)
		f.confirmScope(&link.WriteEndResultRequest{Statements: []*link.StatementSpec{guide("The guide describes the repository."), site(siteStatement)}})
		f.exec("UPDATE projects SET import_scope_ready=false WHERE id='p1'")
		proposal := addition("The guide has a search.")
		proposal.Scope = &link.StatementScope{Guide: true}
		revision := must(f, "propose an addition", func(ctx context.Context, tx *store.Tx) (*link.WriteEndResultResult, error) {
			return f.board.WriteEndResult(ctx, tx, lead, &link.WriteEndResultRequest{Statements: []*link.StatementSpec{proposal}})
		}).Revision
		if err := f.decideProposals(revision, []uint32{3}, nil); err != nil {
			t.Fatalf("The owner could not accept the proposal: %v", err)
		}
		if stage := f.importStage(); stage.PhaseId != "import" || !stage.EndResult.Agreed || stage.EndResult.Statements[2].Pending {
			t.Fatalf("The import holds %v.", stage)
		}
	})
}

// The approval of a revision fails after the phase Import, so the requirements stay agreed there.
func TestImportRequirementsStayAgreedAfterTheWork(t *testing.T) {
	t.Parallel()
	bothStores(t, func(t *testing.T, f *fixture) {
		approvalFixture(t, f)
		f.confirmScope(&link.WriteEndResultRequest{Statements: []*link.StatementSpec{guide("The guide describes the repository."), site(siteStatement)}})
		for _, phase := range []string{"delivery", "publishing", "handover"} {
			f.exec("UPDATE project_stages SET phase_id='" + phase + "' WHERE project_id='p1'")
			_, err := call(f, func(ctx context.Context, tx *store.Tx) (string, error) {
				return "", f.board.reopenEndResult(ctx, tx, "p1")
			})
			if refused := (ownerError{}); !errors.As(err, &refused) || refused.sentence != "The import has already left the phase Import, so its requirements cannot be reopened." {
				t.Fatalf("Reopening in %s gave %v.", phase, err)
			}
			if er := f.importStage().EndResult; !er.Agreed || !er.AgreedByExtras {
				t.Fatalf("The refused reopening in %s left %v.", phase, er)
			}
		}
	})
}

// The owner's change of a stuck requirement also replaces the approval that Extras gave.
func TestOwnerDecisionReplacesTheApprovalOfExtras(t *testing.T) {
	t.Parallel()
	bothStores(t, func(t *testing.T, f *fixture) {
		approvalFixture(t, f)
		f.confirmScope(&link.WriteEndResultRequest{Statements: []*link.StatementSpec{guide("The guide describes the repository."), site(siteStatement)}})
		f.write("change a requirement", func(ctx context.Context, tx *store.Tx) error {
			return f.board.DecideStatement(ctx, tx, "p1", 2, false, "The site has ten screens.")
		})
		if er := f.importStage().EndResult; !er.Agreed || er.AgreedByExtras {
			t.Fatalf("The changed requirement holds %v.", er)
		}
	})
}

// The plan of a real import with its declared scope. Its prose names installations, suites and components
// in many ways, and none of them matters here.
func TestRealPlanStartsByItself(t *testing.T) {
	t.Parallel()
	raw, err := os.ReadFile("testdata/import-plan.txt")
	if err != nil {
		t.Fatal(err)
	}
	extras, rest, _ := strings.Cut(string(raw), "\n=== statement\n")
	texts := strings.Split(strings.TrimSpace(rest), "\n=== statement\n")
	chosen, err := importscope.DecodeExtras(extras)
	if err != nil || len(texts) != 5 {
		t.Fatal(len(texts), err)
	}
	inventory := &web.RepositoryInventory{Head: "original"}
	for _, name := range importscope.NowPaths(chosen, testsOf) {
		inventory.Components = append(inventory.Components, &web.ArchitectureComponent{Name: name})
	}
	scan, err := protojson.Marshal(inventory)
	if err != nil {
		t.Fatal(err)
	}
	plan := func() []*link.StatementSpec {
		scopes := []*link.StatementScope{{Guide: true}, {OriginalDesign: true}, {}, {}, {Cells: []*link.StatementCell{cell("src/client", screensOf)}}}
		for _, name := range importscope.NowPaths(chosen, testsOf) {
			scopes[0].Cells = append(scopes[0].Cells, cell(name, testsOf))
		}
		for _, name := range importscope.NowPaths(chosen, screensOf) {
			scopes[2].Cells = append(scopes[2].Cells, cell(name, screensOf))
			scopes[3].Cells = append(scopes[3].Cells, cell(name, screensOf))
		}
		var specs []*link.StatementSpec
		for i, text := range texts {
			specs = append(specs, &link.StatementSpec{Text: text, Scope: scopes[i]})
		}
		specs[0].Number = new(uint32(1))
		return specs
	}
	bothStores(t, func(t *testing.T, f *fixture) {
		approvalFixture(t, f)
		f.write("use the choice of the real import", func(ctx context.Context, tx *store.Tx) error {
			if _, err := tx.Exec(ctx, "UPDATE projects SET import_extras=$1,import_extras_inventory=$2 WHERE id='p1'", extras, string(scan)); err != nil {
				return err
			}
			_, err := tx.Exec(ctx, "UPDATE import_options SET setup_policy='prepare' WHERE project_id='p1'")
			return err
		})
		if result := f.confirmScope(&link.WriteEndResultRequest{Statements: plan()}); !result.ApprovedByExtras {
			t.Fatalf("The plan waits: %v", result)
		}
		if stage := f.importStage(); stage.PhaseId != "import" || !stage.EndResult.AgreedByExtras {
			t.Fatalf("The import holds %v.", stage)
		}
	})
}

// What the lead declares outside the choice, and every proposal, waits for the owner.
func TestScopeBeyondExtrasWaits(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		more *link.StatementSpec
		want string
	}{
		"a part for later": {&link.StatementSpec{Text: "The admin pages open.", Scope: cells(cell("src/site/admin", screensOf))},
			"Statement 3 includes the user interface of src/site/admin, which Extras do not import now."},
		"skipped tests": {&link.StatementSpec{Text: "The tests are matched to suites.", Scope: cells(cell("src/site", testsOf), cell("src/api", testsOf))},
			"Statement 3 includes the tests of src/api, which Extras do not import now."},
		"a component outside the products": {&link.StatementSpec{Text: "The old page opens.", Scope: cells(cell("src/legacy", screensOf))},
			"Statement 3 includes the user interface of src/legacy, which Extras do not hold."},
		"a proposal": {addition("Add a search to the guide."), "Statement 3 is a proposal."},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			bothStores(t, func(t *testing.T, f *fixture) {
				approvalFixture(t, f)
				f.told = nil
				result := f.confirmScope(&link.WriteEndResultRequest{Statements: []*link.StatementSpec{guide("The guide describes the repository."), site(siteStatement), proto.CloneOf(test.more)}})
				if result.ApprovedByExtras || !slices.Equal(result.OwnerDecides, []string{test.want}) {
					t.Fatalf("The lead heard %q, want %q.", result.OwnerDecides, test.want)
				}
				stage := f.importStage()
				if stage.PhaseId != "define" || stage.EndResult.Agreed || !slices.Equal(stage.EndResult.ApprovalReasons, result.OwnerDecides) || len(f.told) > 0 {
					t.Fatalf("The import holds %v and the lead heard %q.", stage, f.told)
				}
				if s := stage.EndResult.Statements; s[0].OutsideExtras || s[1].OutsideExtras || s[2].OutsideExtras == s[2].Proposed {
					t.Fatalf("The statements hold %v.", s)
				}
				approval := &web.AgreeEndResultRequest{ProjectId: "p1", Revision: result.Revision}
				if test.more.Proposed {
					approval.AcceptNumbers = []uint32{3}
				}
				f.write("approve by hand", func(ctx context.Context, tx *store.Tx) error { return f.board.agreeEndResult(ctx, tx, approval) })
				if stage := f.importStage(); stage.PhaseId != "import" || stage.EndResult.AgreedByExtras {
					t.Fatalf("The approval left %v.", stage)
				}
				// The briefs name what the owner approved beyond Extras.
				limits := must(f, "read the limits", func(ctx context.Context, tx *store.Tx) (string, error) { return importLimits(ctx, tx, "p1") })
				if !strings.Contains(limits, "approved beyond Extras: 3\n") {
					t.Fatal(limits)
				}
				// Reopened requirements name again what Extras do not hold.
				f.write("reopen the requirements", func(ctx context.Context, tx *store.Tx) error { return f.board.reopenEndResult(ctx, tx, "p1") })
				if er := f.importStage().EndResult; er.Agreed || (len(er.ApprovalReasons) == 0) != test.more.Proposed {
					t.Fatalf("The reopened requirements hold %v.", er)
				}
			})
		})
	}
}

// An incomplete declaration is the lead's to correct. The tool refuses it and nothing changes.
func TestIncompleteScopeIsRefused(t *testing.T) {
	t.Parallel()
	whole := guide("The guide describes the repository.")
	for name, test := range map[string]struct {
		before string
		write  *link.WriteEndResultRequest
		want   string
	}{
		"the guide is removed": {"", &link.WriteEndResultRequest{RemoveNumbers: []uint32{1}, Statements: []*link.StatementSpec{
			{Text: siteStatement, Scope: cells(cell("src/site", screensOf), cell("src/site", testsOf))}}}, "No statement covers the repository guide."},
		"the guide is excluded": {"", &link.WriteEndResultRequest{Statements: []*link.StatementSpec{{Number: new(uint32(1)), Text: "No guide.", Exclusion: true},
			{Text: siteStatement, Scope: cells(cell("src/site", screensOf), cell("src/site", testsOf))}}}, "No statement covers the repository guide."},
		"a chosen part is missing":  {"", &link.WriteEndResultRequest{Statements: []*link.StatementSpec{whole}}, "No statement covers the user interface of src/site, which Extras import now."},
		"chosen tests are missing":  {"", &link.WriteEndResultRequest{Statements: []*link.StatementSpec{site(siteStatement)}}, "No statement covers the tests of src/site, which Extras import now."},
		"a statement declares none": {"", &link.WriteEndResultRequest{Statements: []*link.StatementSpec{whole, site(siteStatement), {Text: "The team keeps a list of its meetings."}}}, "statements[3] declares no scope."},
		"an exclusion with a scope": {"", &link.WriteEndResultRequest{Statements: []*link.StatementSpec{whole, {Text: "The site stays out.", Exclusion: true, Scope: cells(cell("src/site", screensOf))}}},
			"statements[2] is an exclusion, which declares no scope."},
		"a scan of another commit":         {"UPDATE projects SET import_start_commit='other' WHERE id='p1'", &link.WriteEndResultRequest{}, "The scan of the starting commit is missing"},
		"an earlier draft without a scope": {"UPDATE end_result_statements SET scope='' WHERE project_id='p1'", &link.WriteEndResultRequest{Statements: []*link.StatementSpec{site(siteStatement)}}, "Statement 1 declares no scope."},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			bothStores(t, func(t *testing.T, f *fixture) {
				approvalFixture(t, f)
				if test.before != "" {
					f.exec(test.before)
				}
				req := proto.CloneOf(test.write)
				req.ImportScopeReady = true
				_, err := call(f, func(ctx context.Context, tx *store.Tx) (*link.WriteEndResultResult, error) {
					return f.board.WriteEndResult(ctx, tx, lead, req)
				})
				if err == nil || !strings.Contains(err.Error(), test.want) {
					t.Fatalf("The lead heard %v, want %q.", err, test.want)
				}
				if stage := f.importStage(); stage.PhaseId != "define" || stage.EndResult.Revision != 1 || len(stage.EndResult.Statements) != 1 || len(stage.EndResult.ApprovalReasons) > 0 {
					t.Fatalf("The refused write left %v.", stage)
				}
			})
		})
	}
}

// Every brief of an import carries the saved choice, and says that it wins over the requirement.
func TestImportBriefsCarryTheLimits(t *testing.T) {
	t.Parallel()
	bothStores(t, func(t *testing.T, f *fixture) {
		approvalFixture(t, f)
		f.exec("ALTER TABLE agents ADD COLUMN branch text; ALTER TABLE agents ADD COLUMN holds_folder boolean DEFAULT false; ALTER TABLE agents ADD COLUMN resume_mark text; ALTER TABLE projects ADD COLUMN archived boolean DEFAULT false")
		f.confirmScope(&link.WriteEndResultRequest{Statements: []*link.StatementSpec{guide("Install the missing packages and run `e2e`."), site(siteStatement)}})
		f.write("read the briefs", func(ctx context.Context, tx *store.Tx) error {
			var sprint string
			if err := tx.QueryRow(ctx, "SELECT id FROM sprints WHERE project_id='p1' AND number=1").Scan(&sprint); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, "UPDATE sprints SET name='Renamed sprint' WHERE id=$1", sprint); err != nil {
				return err
			}
			team, err := TeamBrief(ctx, tx, sprint, "")
			if err != nil {
				return err
			}
			opening, err := importOpening(ctx, tx, stageRow{ProjectID: "p1", PhaseID: "import"}, "")
			if err != nil {
				return err
			}
			for role, text := range map[string]string{"team lead": team, "import lead": opening} {
				if strings.Contains(text, "Renamed sprint") || !strings.Contains(text, "The guide describes the repository") {
					t.Errorf("The %s lost the original deliverable title", role)
				}
				for _, rule := range []string{"two linked pages", "second page is visible", "false_positive", "before handoff", "both themes"} {
					if !strings.Contains(text, rule) {
						t.Errorf("The %s lacks %q", role, rule)
					}
				}
			}
			// The brief of a task, of its reviewer and of the import reviewer use the same text.
			shared, err := importPreviewInstructions(ctx, tx, "p1")
			if err != nil {
				return err
			}
			for _, brief := range []string{team, shared} {
				for _, want := range []string{"User interface now: src/site\n", "Tests now: src/site\n", "Test suites to run: unit\n", "approved beyond Extras: none\n", "Preview permission: Run with existing packages", "win over the text of every requirement"} {
					if !strings.Contains(brief, want) {
						t.Errorf("The brief lacks %q: %s", want, brief)
					}
				}
			}
			// Only the permission to prepare lets a builder install the packages for its own checks (issue
			// 2715), and only those of the interface paths on Now. Without it, no builder waits for its
			// lead to run a check.
			for policy, install := range map[string]bool{"prepare": true, "manual": false, "skip": false, "": false} {
				if _, err := tx.Exec(ctx, "UPDATE import_options SET setup_policy=$1 WHERE project_id='p1'", policy); err != nil {
					return err
				}
				team, err := TeamBrief(ctx, tx, sprint, "")
				if err != nil {
					return err
				}
				shared, err := importPreviewInstructions(ctx, tx, "p1")
				if err != nil {
					return err
				}
				for _, brief := range []string{team, shared} {
					if strings.Contains(brief, "the builder installs exactly these once in its own worktree") != install ||
						strings.Contains(brief, "covers only the packages of the paths under User interface now.") != install ||
						strings.Contains(brief, `--filter "{./FOLDER}..." --fail-if-no-match`) != install ||
						strings.Contains(brief, "--workspace=./FOLDER --include-workspace-root=false") != install ||
						strings.Contains(brief, "Never install a whole workspace") != install ||
						strings.Contains(brief, "No builder waits for them.") == install {
						t.Errorf("The permission %q gives the wrong rule for packages: %s", policy, brief)
					}
				}
			}
			return nil
		})
	})
}

// A draft that is not confirmed, an ended import and an open question start nothing.
func TestSavedExtrasNeedACurrentConfirmation(t *testing.T) {
	t.Parallel()
	bothStores(t, func(t *testing.T, f *fixture) {
		approvalFixture(t, f)
		write := func(confirm bool) (*link.WriteEndResultResult, error) {
			return call(f, func(ctx context.Context, tx *store.Tx) (*link.WriteEndResultResult, error) {
				return f.board.WriteEndResult(ctx, tx, lead, &link.WriteEndResultRequest{ImportScopeReady: confirm, Statements: []*link.StatementSpec{guide("The guide describes the repository."), site(siteStatement)}})
			})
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
		f.exec("DELETE FROM end_result_statements WHERE number=2; INSERT INTO requests(id,project_id,agent_id,kind,open) VALUES('q','p1','lead-1','question',true)")
		if _, err := write(true); err == nil || !strings.Contains(err.Error(), "open question") {
			t.Fatalf("The open question gave %v.", err)
		}
		waits("An open question")
		f.exec("UPDATE requests SET open=false; UPDATE projects SET import_end_requested=true WHERE id='p1'")
		if result, err := write(true); err != nil || result.ApprovedByExtras || len(result.OwnerDecides) != 1 {
			t.Fatalf("The ended import gave %v and %v.", result, err)
		}
		waits("An ended import")
	})
}

func TestImportDeliverableIdentity(t *testing.T) {
	t.Parallel()
	bothStores(t, func(t *testing.T, f *fixture) {
		approvalFixture(t, f)
		f.write("match chat and pending approvals", func(ctx context.Context, tx *store.Tx) error {
			write := func(req *link.WriteEndResultRequest) *link.WriteEndResultResult {
				result, err := f.board.WriteEndResult(ctx, tx, lead, req)
				if err != nil {
					t.Fatal(err)
				}
				return result
			}
			result := write(&link.WriteEndResultRequest{Statements: []*link.StatementSpec{addition("Record drawings: all pages."), addition("Capture dialogs: both themes.")}})
			if len(result.Deliverables) != 3 || result.Deliverables[2].Title != "Capture dialogs" {
				t.Fatal(result)
			}
			for i := range maxEarlierWordings + 2 {
				edit := addition(fmt.Sprintf("Revised dialog requirement %d.", i))
				edit.Number = new(uint32(3))
				write(&link.WriteEndResultRequest{Statements: []*link.StatementSpec{edit}})
			}
			result = write(&link.WriteEndResultRequest{RemoveNumbers: []uint32{2}})
			er, err := loadEndResult(ctx, tx, "p1")
			if err != nil {
				return err
			}
			if len(result.Deliverables) != 2 || !er.Statements[1].Removed || er.Statements[1].DeliverableTitle != "Record drawings" {
				t.Fatal(result, er)
			}
			d := result.Deliverables[1]
			if d.Statement != 3 || d.Number != 3 || er.Statements[2].DeliverableNumber != 3 || er.Statements[2].DeliverableTitle != d.Title || d.Title != "Capture dialogs" {
				t.Fatal(result, er)
			}
			return nil
		})
	})
}

func TestImportReviewAndPermissionSelectSameSubmission(t *testing.T) {
	t.Parallel()
	bothStores(t, func(t *testing.T, f *fixture) {
		f.write("review two submissions of one team", func(ctx context.Context, tx *store.Tx) error {
			if _, err := tx.Exec(ctx, `ALTER TABLE projects ADD COLUMN import_deliverables text;
 ALTER TABLE projects ADD COLUMN archived boolean DEFAULT false;
 ALTER TABLE agents ADD COLUMN assignment_sprint_id text;
 ALTER TABLE agents ADD COLUMN created_at timestamptz;
 UPDATE projects SET import_request_id='import',import_deliverables='["Record pages: workspace","Check artwork"]' WHERE id='p1';
 DELETE FROM project_stages WHERE project_id='p1';
 UPDATE agents SET role='team_lead' WHERE id='builder-1'`); err != nil {
				return err
			}
			b := f.board
			if _, err := b.EnterFirstPhase(ctx, tx, "p1"); err != nil {
				return err
			}
			if err := b.AgreeEndResult(ctx, tx, "p1", 1); err != nil {
				return err
			}
			var first, second string
			if err := tx.QueryRow(ctx, "SELECT a.id,b.id FROM sprints a JOIN sprints b ON a.project_id=b.project_id WHERE a.number=1 AND b.number=2").Scan(&first, &second); err != nil {
				return err
			}
			if err := b.StartTeam(ctx, tx, lead, builder1, first, ""); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, "UPDATE teams SET sprint_ids=ARRAY[$1::text,$2::text] WHERE id='builder-1'", second, first); err != nil {
				return err
			}
			for _, id := range []string{second, first} {
				if _, err := tx.Exec(ctx, "UPDATE sprints SET phase_id='verify',name='Renamed' WHERE id=$1", id); err != nil {
					return err
				}
				if _, err := tx.Exec(ctx, "INSERT INTO sprint_outputs(sprint_id,number,phase_id,text,by_owner) VALUES ($1,1,'collect',$2,false)", id, "Evidence "+id); err != nil {
					return err
				}
			}
			out := new(web.GetImportProgressResponse)
			if err := importReviewProgress(ctx, tx, "p1", out); err != nil {
				return err
			}
			if len(out.Reviews) != 2 || out.Reviews[0].Title != "Record pages" || out.Reviews[1].Title != "Check artwork" {
				t.Fatal(out)
			}
			for i, id := range []string{first, second} {
				r, err := PrepareImportReview(ctx, tx, lead, builder1)
				if err != nil {
					return err
				}
				ask := &modelpolicy.ReviewAsk{Lead: lead, Subject: builder1, WorkArea: web.ModelWorkArea_MODEL_WORK_AREA_BACKEND, Complexity: link.WorkerComplexity_WORKER_COMPLEXITY_MEDIUM}
				work, err := b.askedWork(ctx, tx, ask)
				label := fmt.Sprintf("%d. %s", i+1, out.Reviews[i].Title)
				if err != nil || r.Sprint != id || !strings.Contains(r.Brief, "Evidence "+id) || r.Label != label || ask.Sprint != id || ask.Statement != int32(i+1) || ask.Label != label || work == "" || work != r.Work {
					t.Fatal(r.Sprint, r.Label, ask, err)
				}
				if _, err := tx.Exec(ctx, "UPDATE sprints SET phase_id='done' WHERE id=$1", id); err != nil {
					return err
				}
			}
			return nil
		})
	})
}
