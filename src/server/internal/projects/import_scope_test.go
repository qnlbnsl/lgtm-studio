package projects

import (
	"context"
	"slices"
	"testing"

	"google.golang.org/protobuf/proto"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
)

func TestImportScopeChoice(t *testing.T) {
	t.Parallel()
	body, err := proto.Marshal(&webv1.QuestionAsked{Questions: []*webv1.Question{{
		Text: "A private explanation", Options: []*webv1.QuestionOption{{Label: "App"}, {Label: "Library"}},
	}}})
	if err != nil {
		t.Fatal(err)
	}
	for _, outcome := range []webv1.RequestOutcome{
		webv1.RequestOutcome_REQUEST_OUTCOME_UNSPECIFIED,
		webv1.RequestOutcome_REQUEST_OUTCOME_TURN_ENDED,
		webv1.RequestOutcome_REQUEST_OUTCOME_ANSWERED,
	} {
		choice, err := importScopeChoice("products", outcome, body)
		if err != nil || choice.Answered != (outcome == webv1.RequestOutcome_REQUEST_OUTCOME_ANSWERED) ||
			!slices.Equal(choice.ProductLabels, []string{"App", "Library"}) {
			t.Fatalf("%s: %v, %v", outcome, choice, err)
		}
	}
	choice, err := importScopeChoice("coverage", webv1.RequestOutcome_REQUEST_OUTCOME_ANSWERED, nil)
	if err != nil || !choice.Answered || len(choice.ProductLabels) != 0 {
		t.Fatalf("coverage: %v, %v", choice, err)
	}
}

// Neither a request identifier on ordinary work nor its absence on an import
// overrides the project kind. The project read has no closed-request cutoff.
func TestImportDiscoveryUsesKindAndRetainsScope(t *testing.T) {
	t.Parallel()
	db, err := store.Open(t.Context(), storetest.NewDatabase(t, "import_scope"), store.ConnectionPolicy{})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	body, err := proto.Marshal(&webv1.QuestionAsked{Questions: []*webv1.Question{{
		Options: []*webv1.QuestionOption{{Label: "App"}, {Label: "Library"}},
	}}})
	if err != nil {
		t.Fatal(err)
	}
	err = db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, `CREATE TABLE projects(id text, import_start_commit text, import_scope_ready boolean, import_extras text, import_status smallint, import_end_requested boolean, import_finalized boolean DEFAULT false);
INSERT INTO projects VALUES('p','original',true,'{}',3,false);
CREATE TABLE import_local_delivery(project_id text, base_branch text);
CREATE TABLE import_github_delivery(project_id text, repository text);
CREATE TABLE import_discovery(project_id text, part text, state text, worker_id text, detail text, job_id text, single_product boolean DEFAULT false, waived boolean DEFAULT false);
CREATE TABLE requests(project_id text, id text, outcome smallint, body bytea, open boolean DEFAULT false);
CREATE TABLE import_choices(project_id text, kind text, request_id text);
INSERT INTO import_discovery VALUES('p','products','reported','worker','','',false,false), ('p','tests','failed','','The report is missing.','',false,true);
INSERT INTO import_choices VALUES('p','products','answer'), ('p','environment','replacement');
INSERT INTO requests VALUES('p','replacement',9,NULL), ('p','old',7,NULL);`); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, "INSERT INTO requests VALUES('p','answer',$1,$2)", int16(webv1.RequestOutcome_REQUEST_OUTCOME_ANSWERED), body)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	project := &webv1.Project{Id: "p", Kind: webv1.ProjectKind_PROJECT_KIND_IMPORT}
	work := &webv1.Project{Id: "p", Kind: webv1.ProjectKind_PROJECT_KIND_WORK, ImportRequestId: "answer"}
	err = db.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
		if err := attachDiscovery(ctx, tx, work); err != nil {
			return err
		}
		return attachDiscovery(ctx, tx, project)
	})
	if err != nil {
		t.Fatal(err)
	}
	if project.ImportStatus != webv1.ImportStatus_IMPORT_STATUS_PARTIAL || work.ImportStatus != webv1.ImportStatus_IMPORT_STATUS_UNSPECIFIED || project.ImportScopeReady || len(work.ImportChoices)+len(work.ImportDiscovery) != 0 || len(project.ImportDiscovery) != 2 || !project.ImportDiscoverySettled || !project.ImportDiscovery[1].Waived || project.ImportDiscovery[1].Detail == "" ||
		len(project.ImportChoices) != 2 || project.ImportChoices[0].Answered || !project.ImportChoices[1].Answered ||
		!slices.Equal(project.ImportChoices[1].ProductLabels, []string{"App", "Library"}) {
		t.Fatalf("work %v, import %v", work, project)
	}
	// Extras decides about the tests, so an earlier question about them that closed needs no other one.
	err = db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, "UPDATE import_choices SET kind='testing' WHERE kind='environment'")
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	read := func() *webv1.Project {
		t.Helper()
		again := &webv1.Project{Id: "p", Kind: webv1.ProjectKind_PROJECT_KIND_IMPORT}
		if err := db.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error { return attachDiscovery(ctx, tx, again) }); err != nil {
			t.Fatal(err)
		}
		return again
	}
	if !read().ImportScopeReady {
		t.Fatal("The closed question about tests holds the scope.")
	}
	// A part without its report holds the scope until the owner goes on without it.
	err = db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, "UPDATE import_discovery SET waived=false")
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if again := read(); again.ImportScopeReady || again.ImportDiscoverySettled {
		t.Fatal("A failed explorer passed the discovery.")
	}
	if err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, "UPDATE projects SET import_status=1,import_end_requested=true WHERE id='p'")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if err := db.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
		return attachDiscovery(ctx, tx, project)
	}); err != nil || !project.ImportEndRequested || project.ImportStatus != webv1.ImportStatus_IMPORT_STATUS_IN_PROGRESS {
		t.Fatal("Missing pending end in the project watch", err, project)
	}
}
