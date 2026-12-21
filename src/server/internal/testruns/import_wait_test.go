package testruns

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

func markImport(t *testing.T, f *fixture) {
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, "UPDATE projects SET import_request_id=$2, import_deliverables='[\"Verify configured test suites\"]' WHERE id=$1", f.project, newID(t))
		return err
	})
}
func awaitingFile(t *testing.T, f *fixture, source *linkv1.TestSource) {
	t.Helper()
	run, err := f.runTests(t, source)
	var refusal *Refusal
	if run != nil || !errors.As(err, &refusal) || refusal.Kind != linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_NO_TEST_DEFINITION {
		t.Fatalf("expected no fallback run, got %v %v", run, err)
	}
}

func TestPresetNoticeUsesRecordedSource(t *testing.T) {
	f := newFixture(t, "preset_notice")
	source := uploadPresetSource(t, f, "a", "go.mod")
	file := goDefinition
	source.Definition = &file
	run := runWithPreset(t, f, source)
	id := getPresetSettings(t, f).Proposals[0].Id
	if _, err := f.part.DecideTestProposal(t.Context(), request(f, &lgtmv1.DecideTestProposalRequest{ProposalId: id, Approve: true})); err != nil {
		t.Fatal(err)
	}
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		text, err := runAccount(ctx, tx, run.Id, false)
		if !strings.Contains(text, "built-in preset") {
			t.Errorf("wrong reported source %s", text)
		}
		return err
	})
}


func TestExistingImportRecoversOriginalProposal(t *testing.T) {
	f := newFixture(t, "import_upgrade")
	source := uploadPresetSource(t, f, "a", "go.mod")
	file := goDefinition
	source.Definition = &file
	// Reproduce the old path, which ran a preset despite the pending file.
	runWithPreset(t, f, source)
	markImport(t, f)
	sql, err := embeddedMigrations.ReadFile("migrations/0012_import_test_waits.sql")
	if err != nil {
		t.Fatal(err)
	}
	start := strings.Index(string(sql), "INSERT INTO test_import_waits")
	backfill, _, _ := strings.Cut(string(sql)[start:], ";")
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, backfill)
		return err
	})
	p := getPresetSettings(t, f).Proposals
	if len(p) != 1 || len(p[0].WaitingImportProjectIds) != 1 || p[0].WaitingImportProjectIds[0] != f.project {
		t.Fatalf("missing original wait: %v", p)
	}
}

func TestImportRegistersSettingsWithoutRunning(t *testing.T) {
	f := newFixture(t, "import_health")
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, "UPDATE projects SET import_request_id=$2, import_deliverables='[\"Record design sources\"]' WHERE id=$1", f.project, newID(t)); err != nil {
			return err
		}
		for range 2 {
			if err := RegisterDefinition(ctx, tx, f.repository, goDefinition); err != nil {
				return err
			}
		}
		return nil
	})
	source := uploadPresetSource(t, f, "a", "go.mod")
	file := goDefinition
	source.Definition = &file
	run, err := f.runTests(t, source)
	var refusal *Refusal
	if run != nil || !errors.As(err, &refusal) || refusal.Kind != linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST {
		t.Fatal(run, err)
	}
	proposals := getPresetSettings(t, f).Proposals
	if len(proposals) != 1 || proposals[0].Definition != file || len(proposals[0].WaitingImportProjectIds) != 0 || proposals[0].RunId != "" {
		t.Fatal(proposals)
	}
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		var n int
		if err := tx.QueryRow(ctx, "SELECT count(*) FROM test_runs WHERE repository_id=$1", f.repository).Scan(&n); err != nil {
			return err
		}
		if n != 0 {
			t.Fatalf("import started %d runs", n)
		}
		return nil
	})
}

func TestSQLiteImportValidatesSettings(t *testing.T) {
	s, err := store.OpenSQLite(t.Context(), filepath.Join(t.TempDir(), "studio.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	f := newFixtureFromStore(t, s)
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		return RegisterDefinition(ctx, tx, f.repository, "{}")
	})
	proposals := getPresetSettings(t, f).Proposals
	if len(proposals) != 1 || proposals[0].GetError() == "" || len(proposals[0].WaitingImportProjectIds) != 0 {
		t.Fatalf("invalid settings should remain for review in Tests: %v", proposals)
	}
	if err := f.part.pass(t.Context()); err != nil || len(f.notices) != 0 {
		t.Fatal(err, f.notices)
	}
}
