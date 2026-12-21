package testruns

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

func TestAsYouGoSuites(t *testing.T) {
	checkDeferredSuites(t, newFixture(t, "go_suites"))
}

func TestSQLiteAsYouGoSuites(t *testing.T) {
	db, err := store.OpenSQLite(t.Context(), filepath.Join(t.TempDir(), "suites.db"))
	if err != nil {
		t.Fatal(err)
	}
	checkDeferredSuites(t, newFixtureFromStore(t, db))
}

func checkDeferredSuites(t *testing.T, f *fixture) {
	var proposal string
	candidate := `{"suites":[{"key":"unit","kind":"go","go":{"packages":["./apps/web/..."]}},{"key":"other","kind":"go","go":{"packages":["./apps/other/..."]}},{"key":"lint","kind":"command","paths":["apps/web/scripts/**"],"command":{"whole":"make lint"}}]}`
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO projects(id,repository_id,folder_id,machine_id,lead_agent_id,name,goal,kind,branch,merge_target,import_extras,import_tests_as_you_go)
 VALUES ('import',$1,'folder',$2,'lead','Import','Import','import','topic','main','{"path":"PATH_AS_YOU_GO","cells":[{"component":"apps/web","part":"IMPORT_PART_TESTS"}]}',true)`, f.repository, f.agentMachine); err != nil {
			return err
		}
		if err := StageImport(ctx, tx, "import", &candidate, nil, nil, ""); err != nil {
			return err
		}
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
