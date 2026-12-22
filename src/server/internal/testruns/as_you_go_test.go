package testruns

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

func TestAsYouGoSuites(t *testing.T) {
	t.Parallel()
	checkDeferredSuites(t, newFixture(t, "go_suites"))
}

func TestSQLiteAsYouGoSuites(t *testing.T) {
	t.Parallel()
	db, err := store.OpenSQLite(t.Context(), filepath.Join(t.TempDir(), "suites.db"))
	if err != nil {
		t.Fatal(err)
	}
	checkDeferredSuites(t, newFixtureFromStore(t, db))
}

func stageDeferredTests(t *testing.T, f *fixture, candidate *string, markers ...string) {
	t.Helper()
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO projects(id,repository_id,folder_id,machine_id,lead_agent_id,name,goal,kind,branch,merge_target,import_extras)
 VALUES ('import',$1,'folder',$2,'lead','Import','Import','import','topic','main','{"cells":[{"component":"apps/web","part":"IMPORT_PART_TESTS","timing":"TIMING_AS_YOU_GO"},
  {"component":"Root","part":"IMPORT_PART_TESTS","timing":"TIMING_AS_YOU_GO"},
  {"component":"apps/other","part":"IMPORT_PART_TESTS","timing":"TIMING_SKIP"},
  {"component":"apps/web2","part":"IMPORT_PART_TESTS","timing":"TIMING_NOW"},
  {"component":"apps/web","part":"IMPORT_PART_INTERFACE","timing":"TIMING_NOW"}]}')`, f.repository, f.agentMachine); err != nil {
			return err
		}
		return StageImport(ctx, tx, "import", candidate, markers, nil, "")
	})
}

func checkDeferredSuites(t *testing.T, f *fixture) {
	var proposal string
	candidate := `{"suites":[{"key":"unit","kind":"go","go":{"packages":["./apps/web/..."]}},{"key":"other","kind":"go","go":{"packages":["./apps/other/..."]}},{"key":"now","kind":"go","go":{"packages":["./apps/web2/..."]}},{"key":"lint","kind":"command","paths":["apps/web/scripts/**"],"command":{"whole":"make lint"}}]}`
	stageDeferredTests(t, f, &candidate)
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		for _, file := range []string{"apps/web2/page.go", "apps/other/page.go", "apps/web/../other/page.go", "apps/web/page.go", "apps/web/page.go"} {
			if err := RegisterTaskSuites(ctx, tx, f.project, []string{file}); err != nil {
				return err
			}
			var count int
			if err := tx.QueryRow(ctx, "SELECT count(*) FROM test_proposals").Scan(&count); err != nil {
				return err
			}
			if (file == "apps/web/page.go" && count != 1) || (file != "apps/web/page.go" && count != 0) {
				t.Fatalf("%s gave %d proposals", file, count)
			}
		}
		var text string
		if err := tx.QueryRow(ctx, "SELECT id,definition FROM test_proposals").Scan(&proposal, &text); err != nil {
			return err
		}
		d, err := ParseDefinition(text)
		if err != nil || len(d.Suites) != 1 || d.Suites[0].Key != "unit" {
			t.Fatal(text, err)
		}
		if _, found, err := readApproved(ctx, tx, f.repository); err != nil || found {
			t.Fatal("registration authorized execution", err)
		}
		return nil
	})

	tree := strings.Repeat("d", 40)
	data := []byte("source")
	if _, err := f.upload(t, f.header(tree, data), data); err != nil {
		t.Fatal(err)
	}
	source := &link.TestSource{TreeId: tree, Definition: &candidate, ChangedPathsKnown: true, ChangedPaths: []string{"apps/web/page.go"}}
	for range 2 {
		_, err := f.runTests(t, source)
		var refusal *Refusal
		if !errors.As(err, &refusal) {
			t.Fatal("unapproved request", err)
		}
	}
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		var count, waits int
		if err := tx.QueryRow(ctx, "SELECT count(*),(SELECT count(*) FROM test_agent_waits) FROM test_proposals").Scan(&count, &waits); err != nil {
			return err
		}
		if count != 1 || waits != 1 {
			t.Fatalf("run expanded scope or lost wait: %d proposals, %d waits", count, waits)
		}
		return nil
	})

	if _, err := f.part.DecideTestProposal(t.Context(), request(f, &web.DecideTestProposalRequest{ProposalId: proposal, Approve: true})); err != nil {
		t.Fatal(err)
	}
	if run, err := f.runTests(t, source); err != nil || len(run.GetLegs()) != 1 || run.Legs[0].GetSuiteKey() != "unit" {
		t.Fatal("wrong approved run", run, err)
	}
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		if err := RegisterTaskSuites(ctx, tx, f.project, []string{"apps/web/scripts/check.sh"}); err != nil {
			return err
		}
		var text string
		if err := tx.QueryRow(ctx, "SELECT definition FROM test_proposals WHERE decision IS NULL").Scan(&text); err != nil {
			return err
		}
		d, err := ParseDefinition(text)
		if err != nil || len(d.Suites) != 2 || d.Suites[0].Key != "unit" || d.Suites[1].Key != "lint" {
			t.Fatal("second proposal replaced prior suite", text, err)
		}
		return nil
	})
}

func TestDeferredProposals(t *testing.T) {
	t.Parallel()
	for name, check := range map[string]func(*testing.T, *fixture){
		"unit_first":      func(t *testing.T, f *fixture) { checkCompetingSuites(t, f, "unit") },
		"lint_first":      func(t *testing.T, f *fixture) { checkCompetingSuites(t, f, "lint") },
		"owner_edit":      func(t *testing.T, f *fixture) { checkCompetingSuites(t, f, "owner") },
		"repeat":          func(t *testing.T, f *fixture) { checkRepeatedAddition(t, f, false) },
		"repeat_refresh":  func(t *testing.T, f *fixture) { checkRepeatedAddition(t, f, true) },
		"rejected_file":   checkRejectedFile,
		"preset":          checkDeferredPreset,
		"suite_limit":     func(t *testing.T, f *fixture) { checkDeferredCapacity(t, f, false) },
		"dismissed_limit": func(t *testing.T, f *fixture) { checkDeferredCapacity(t, f, true) },
		"byte_limit":      checkDeferredByteLimit,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			t.Run("SQLite", func(t *testing.T) {
				t.Parallel()
				db, err := store.OpenSQLite(t.Context(), filepath.Join(t.TempDir(), "suites.db"))
				if err != nil {
					t.Fatal(err)
				}
				check(t, newFixtureFromStore(t, db))
			})
			t.Run("PostgreSQL", func(t *testing.T) { check(t, newFixture(t, "deferred")) })
		})
	}
}

func touchTask(t *testing.T, f *fixture, path string) {
	t.Helper()
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		return RegisterTaskSuites(ctx, tx, f.project, []string{path})
	})
}

func approveSettings(t *testing.T, f *fixture, id string) {
	t.Helper()
	if _, err := f.part.DecideTestProposal(t.Context(), request(f, &web.DecideTestProposalRequest{ProposalId: id, Approve: true})); err != nil {
		t.Fatal(err)
	}
}

func approveFile(t *testing.T, f *fixture, text string) {
	t.Helper()
	var id string
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		if err := RegisterDefinition(ctx, tx, f.repository, text); err != nil {
			return err
		}
		return tx.QueryRow(ctx, "SELECT id FROM test_proposals WHERE definition=$1 AND decision IS NULL", text).Scan(&id)
	})
	approveSettings(t, f, id)
}

func checkCompetingSuites(t *testing.T, f *fixture, first string) {
	candidate := `{"suites":[{"key":"unit","kind":"go","go":{"packages":["./apps/web/unit/..."]}},{"key":"lint","kind":"command","paths":["apps/web/scripts/**"],"command":{"whole":"make lint"}}]}`
	stageDeferredTests(t, f, &candidate)
	touchTask(t, f, "apps/web/unit/main.go")
	touchTask(t, f, "apps/web/scripts/check.sh")
	ids := map[string]string{}
	for _, p := range getPresetSettings(t, f).Proposals {
		d, err := ParseDefinition(p.Definition)
		if err != nil || len(d.Suites) != 1 {
			t.Fatal(p, err)
		}
		ids[d.Suites[0].Key] = p.Id
	}
	if len(ids) != 2 {
		t.Fatal(ids)
	}
	waiting := "lint"
	path := "apps/web/scripts/check.sh"
	if first == "lint" {
		waiting, path = "unit", "apps/web/unit/main.go"
	}
	stale := ids[waiting]
	source := uploadPresetSource(t, f, "a")
	source.Definition = &candidate
	source.ChangedPathsKnown = true
	source.ChangedPaths = []string{path}
	awaitingFile(t, f, source)
	if first == "owner" {
		approveFile(t, f, `{"full_run":"before_merge","suites":[{"key":"unit","kind":"command","command":{"whole":"make owned"}}]}`)
	} else {
		approveSettings(t, f, ids[first])
	}
	before := getPresetSettings(t, f).GetDefinition()
	if _, err := f.part.DecideTestProposal(t.Context(), request(f, &web.DecideTestProposalRequest{ProposalId: stale, Approve: true})); err == nil {
		t.Fatal("a stale approval replaced the current settings")
	}
	settings := getPresetSettings(t, f)
	if settings.GetDefinition() != before || len(settings.Proposals) != 1 || settings.Proposals[0].Id == stale {
		t.Fatal("expected a fresh review", settings)
	}
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		var id string
		if err := tx.QueryRow(ctx, `SELECT w.proposal_id FROM test_agent_waits w JOIN import_suite_registrations r ON w.proposal_id=r.proposal_id WHERE w.agent_id=$1 AND r.suite_key=$2`, f.agent, waiting).Scan(&id); err != nil {
			return err
		}
		if id != settings.Proposals[0].Id || len(f.notices) != 0 {
			t.Fatal("wait lost or released too soon", id, f.notices)
		}
		return nil
	})
	approveSettings(t, f, settings.Proposals[0].Id)
	if len(f.notices) != 1 {
		t.Fatal("missing approval notice", f.notices)
	}
	touchTask(t, f, "apps/web/unit/main.go")
	touchTask(t, f, "apps/web/scripts/check.sh")
	settings = getPresetSettings(t, f)
	d, err := ParseDefinition(settings.GetDefinition())
	if err != nil || len(settings.Proposals) != 0 || len(d.Suites) != 2 || d.Suites[0].Key == d.Suites[1].Key {
		t.Fatal(settings, err)
	}
	if run, err := f.runTests(t, source); err != nil || len(run.GetLegs()) != 2 {
		t.Fatal("the next run lost a suite", run, err)
	}
	if first == "owner" && (d.FullRun != "before_merge" || !strings.Contains(settings.GetDefinition(), "make owned")) {
		t.Fatal("owner settings replaced", settings)
	}
}

func checkRejectedFile(t *testing.T, f *fixture) {
	candidate := selectedUnitDefinition
	stageDeferredTests(t, f, &candidate)
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		return RegisterDefinition(ctx, tx, f.repository, candidate)
	})
	proposals := getPresetSettings(t, f).Proposals
	if len(proposals) != 1 {
		t.Fatal(proposals)
	}
	if _, err := f.part.DecideTestProposal(t.Context(), request(f, &web.DecideTestProposalRequest{ProposalId: proposals[0].Id})); err != nil {
		t.Fatal(err)
	}
	touchTask(t, f, "apps/web/main.go")
	source := uploadPresetSource(t, f, "b")
	source.Definition = &candidate
	source.ChangedPathsKnown = true
	source.ChangedPaths = []string{"apps/web/main.go"}
	awaitingFile(t, f, source)
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		var proposals, registrations, waits int
		err := tx.QueryRow(ctx, `SELECT count(*), (SELECT count(*) FROM import_suite_registrations),
 (SELECT count(*) FROM test_agent_waits) FROM test_proposals`).Scan(&proposals, &registrations, &waits)
		if err != nil || proposals != 1 || registrations != 0 || waits != 0 {
			t.Fatal("a rejected file became a pending addition", proposals, registrations, waits, err)
		}
		return nil
	})
}

func checkRepeatedAddition(t *testing.T, f *fixture, refresh bool) {
	const unit = `{"suites":[{"key":"unit","kind":"go"}]}`
	const file = "apps/web/scripts/check.sh"
	candidate := `{"suites":[{"key":"unit","kind":"go"},{"key":"lint","kind":"command","paths":["apps/web/scripts/**"],"command":{"whole":"make lint"}}]}`
	stageDeferredTests(t, f, &candidate)
	onlyProposal := func() *web.TestProposal {
		t.Helper()
		settings := getPresetSettings(t, f)
		if len(settings.Proposals) != 1 || settings.Proposals[0].Definition != candidate || settings.Proposals[0].GetError() != "" {
			t.Fatal("expected one review of the exact two-suite definition", settings)
		}
		return settings.Proposals[0]
	}
	touchTask(t, f, file)
	first := onlyProposal()
	approveSettings(t, f, first.Id)
	if refresh {
		// Changing the base while lint is pending must also handle a historical union.
		approveFile(t, f, `{"full_run":"before_merge","suites":[{"key":"unit","kind":"go"}]}`)
		touchTask(t, f, file)
	}
	approveFile(t, f, unit)
	if !refresh {
		// Seeing the same checkout again alone must not revive a decided file.
		f.write(t, func(ctx context.Context, tx *store.Tx) error {
			return RegisterDefinition(ctx, tx, f.repository, candidate)
		})
		if settings := getPresetSettings(t, f); len(settings.Proposals) != 0 {
			t.Fatal("ordinary file registration repeated a decision", settings)
		}
		touchTask(t, f, file)
	}
	next := onlyProposal()
	if next.Id == first.Id || next.Sha256 != first.Sha256 {
		t.Fatal("expected a fresh decision for the same bytes", first, next)
	}
	if _, err := f.part.DecideTestProposal(t.Context(), request(f, &web.DecideTestProposalRequest{ProposalId: first.Id, Approve: true})); err == nil {
		t.Fatal("the previous approval was still actionable")
	}
	touchTask(t, f, file)
	source := uploadPresetSource(t, f, "d")
	source.Definition = &candidate
	source.ChangedPathsKnown = true
	source.ChangedPaths = []string{file}
	if run, err := f.runTests(t, source); err != nil || len(run.GetLegs()) != 1 || run.Legs[0].SuiteKey != "unit" {
		t.Fatal("only unit was approved", run, err)
	}
	if onlyProposal().Id != next.Id {
		t.Fatal("a repeated touch replaced the pending decision")
	}
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		var old, registered string
		err := tx.QueryRow(ctx, `SELECT decision, (SELECT proposal_id FROM import_suite_registrations
 WHERE import_id='import' AND suite_key='lint') FROM test_proposals WHERE id=$1`, first.Id).Scan(&old, &registered)
		if err != nil || old != "approved" || registered != next.Id {
			t.Fatal("lost history or stale registration", old, registered, err)
		}
		return nil
	})
	if refresh {
		if _, err := f.part.DecideTestProposal(t.Context(), request(f, &web.DecideTestProposalRequest{ProposalId: next.Id})); err != nil {
			t.Fatal(err)
		}
		touchTask(t, f, file)
		if settings := getPresetSettings(t, f); settings.GetDefinition() != unit || len(settings.Proposals) != 0 {
			t.Fatal("a rejected addition came back", settings)
		}
		return
	}
	approveSettings(t, f, next.Id)
	if run, err := f.runTests(t, source); err != nil || len(run.GetLegs()) != 2 {
		t.Fatal("the new approval did not restore lint", run, err)
	}
}

func checkDeferredPreset(t *testing.T, f *fixture) {
	stageDeferredTests(t, f, nil, "go.mod")
	touchTask(t, f, "main.go")
	source := uploadPresetSource(t, f, "e", "go.mod")
	source.ChangedPathsKnown = true
	run := func(approved bool) {
		t.Helper()
		f.write(t, func(ctx context.Context, tx *store.Tx) error {
			result, err := f.part.RunTests(ctx, tx, f.agentMachine, f.agent, f.start, &link.RunTestsRequest{Scope: link.TestScope_TEST_SCOPE_ALL, Source: source})
			if approved {
				if err != nil || len(result.GetLegs()) != 1 || result.Legs[0].SuiteKey != "go" {
					t.Fatal(result, err)
				}
				return nil
			}
			var refusal *Refusal
			if !errors.As(err, &refusal) || refusal.Kind != link.ToolRefusalKind_TOOL_REFUSAL_KIND_NO_TEST_DEFINITION {
				t.Fatal("preset bypassed review", result, err)
			}
			var waits, runs int
			if err := tx.QueryRow(ctx, `SELECT count(*),(SELECT count(*) FROM test_runs) FROM test_agent_waits w JOIN import_suite_registrations r ON r.proposal_id=w.proposal_id WHERE r.suite_key='go'`).Scan(&waits, &runs); err != nil {
				return err
			}
			if waits != 1 || runs != 0 {
				t.Fatal(waits, runs)
			}
			return nil
		})
	}
	run(false)
	source.ChangedPaths = []string{"docs/readme.md"}
	run(false)
	settings := getPresetSettings(t, f)
	if settings.Definition != nil || len(settings.Proposals) != 1 {
		t.Fatal(settings)
	}
	approveSettings(t, f, settings.Proposals[0].Id)
	run(true)
}

func checkDeferredCapacity(t *testing.T, f *fixture, dismiss bool) {
	var suites []string
	for i := range suiteLimit {
		suites = append(suites, fmt.Sprintf(`{"key":"old%d","kind":"go"}`, i))
	}
	definition := func(n int) string { return `{"suites":[` + strings.Join(suites[:n], ",") + `]}` }
	approveFile(t, f, definition(suiteLimit))
	candidate := selectedUnitDefinition
	stageDeferredTests(t, f, &candidate)
	touchTask(t, f, "apps/web/main.go")
	touchTask(t, f, "apps/web/main.go")
	settings := getPresetSettings(t, f)
	if settings.GetDefinition() != definition(suiteLimit) || len(settings.Proposals) != 1 || !strings.Contains(settings.Proposals[0].GetError(), "16") {
		t.Fatal(settings)
	}
	if _, err := f.part.DecideTestProposal(t.Context(), request(f, &web.DecideTestProposalRequest{ProposalId: settings.Proposals[0].Id, Approve: true})); err == nil {
		t.Fatal("accepted an oversized union")
	}
	if dismiss {
		if _, err := f.part.DecideTestProposal(t.Context(), request(f, &web.DecideTestProposalRequest{ProposalId: settings.Proposals[0].Id})); err != nil {
			t.Fatal(err)
		}
	}
	approveFile(t, f, definition(suiteLimit-1))
	touchTask(t, f, "apps/web/main.go")
	settings = getPresetSettings(t, f)
	if len(settings.Proposals) != 1 || settings.Proposals[0].GetError() != "" {
		t.Fatal(settings)
	}
	approveSettings(t, f, settings.Proposals[0].Id)
	d, err := ParseDefinition(getPresetSettings(t, f).GetDefinition())
	if err != nil || len(d.Suites) != suiteLimit || !slices.ContainsFunc(d.Suites, func(s Suite) bool { return s.Key == "unit" }) {
		t.Fatal(d, err)
	}
}

func checkDeferredByteLimit(t *testing.T, f *fixture) {
	var suites []string
	for i := range 4 {
		suites = append(suites, fmt.Sprintf(`{"key":"old%d","kind":"command","command":{"whole":"%s"}}`, i, strings.Repeat("x", 4000)))
	}
	current := `{"suites":[` + strings.Join(suites, ",") + `]}`
	approveFile(t, f, current)
	candidate := `{"suites":[{"key":"lint","kind":"command","command":{"whole":"` + strings.Repeat("y", 512) + `"}}]}`
	stageDeferredTests(t, f, &candidate)
	touchTask(t, f, "apps/web/page.go")
	settings := getPresetSettings(t, f)
	if settings.GetDefinition() != current || len(settings.Proposals) != 1 || !strings.Contains(settings.Proposals[0].GetError(), "16 KiB") {
		t.Fatal("missing byte limit warning")
	}
}
