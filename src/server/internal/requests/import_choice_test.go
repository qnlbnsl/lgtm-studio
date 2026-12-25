package requests

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
	"google.golang.org/protobuf/proto"
)

func TestImportScopeChoices(t *testing.T) {
	t.Parallel()
	options := []*linkv1.QuestionOption{{Label: "Legacy", Description: "Retired site."}, {Label: "Site", Description: "Current build."}}
	products := []*linkv1.QuestionOption{{Label: "Legacy", Description: "Retired site.", ComponentPaths: []string{"legacy", "./shared/"}},
		{Label: "Site", Description: "Current build.", ComponentPaths: []string{"web/src"}}}
	makeForm := func(r *linkv1.AskOwnerRequest) *linkv1.QuestionAsked {
		return &linkv1.QuestionAsked{Questions: []*linkv1.Question{{Text: "Choose", Options: r.Options, OwnText: true}}}
	}
	for _, r := range []*linkv1.AskOwnerRequest{
		{ImportChoice: "products", Options: products, ActiveProducts: []string{"Site"}},
		{ImportChoice: "environment"},
	} {
		form := makeForm(r)
		if err := shapeImportForm(r, form); err != nil {
			t.Fatal(err)
		}
		data, err := proto.Marshal(form)
		if err != nil {
			t.Fatal(err)
		}
		var view webv1.QuestionAsked
		if err = proto.Unmarshal(data, &view); err != nil {
			t.Fatal(err)
		}
		if view.ImportChoice != r.ImportChoice || view.Questions[0].Multiple != (r.ImportChoice == "products") {
			t.Fatalf("unexpected question: %v", view.String())
		}
		switch r.ImportChoice {
		case "products":
			if !view.Questions[0].OwnText || len(view.Questions[0].Options) != 2 ||
				!slices.Equal(view.Questions[0].Options[0].ComponentPaths, []string{"legacy", "shared"}) {
				t.Fatal("product answer or normalized component paths lost")
			}
			if len(view.SuggestedOptions) != 1 || view.SuggestedOptions[0] != 1 {
				t.Fatal("retired product included or active product omitted")
			}
		case "environment":
			choices := view.Questions[0].Options
			if len(choices) != 3 || len(view.SuggestedOptions) != 0 || view.Questions[0].OwnText ||
				!strings.Contains(choices[0].Description, "installs") || !strings.Contains(choices[1].Description, "without installing") || !strings.Contains(choices[2].Description, "stays off") {
				t.Fatalf("preview and installation permissions are unclear: %v", choices)
			}
		}
	}
	for _, r := range []*linkv1.AskOwnerRequest{
		{ImportChoice: "products"},
		{ImportChoice: "products", Options: products[1:]},
		{ImportChoice: "products", Options: products, ActiveProducts: []string{"Unknown"}},
		{ImportChoice: "products", Options: products, ActiveProducts: []string{"Site", "Site"}},
		{ImportChoice: "products", Options: options},
		{ImportChoice: "products", Options: []*linkv1.QuestionOption{products[0], products[0]}},
		{ImportChoice: "products", Options: []*linkv1.QuestionOption{{Label: "A", Description: "Site", ComponentPaths: []string{"../x"}}, products[1]}},
		{ImportChoice: "products", Options: []*linkv1.QuestionOption{{Label: "A", Description: "Site", ComponentPaths: []string{"/abs"}}, products[1]}},
		{ImportChoice: "products", Options: []*linkv1.QuestionOption{{Label: "A", Description: "Site", ComponentPaths: []string{"web/.git/index"}}, products[1]}},
		{ImportChoice: "products", Options: []*linkv1.QuestionOption{{Label: "A", Description: "Site", ComponentPaths: []string{"a", "a/"}}, products[1]}},
		{ImportChoice: "environment", Options: options},
		{ImportChoice: "environment", Recommendation: proto.String("Prepare")},
		{ImportChoice: "environment", Grant: 1},
		{ImportChoice: "environment", ActiveProducts: []string{"Site"}},
		{ImportChoice: "unsupported"},
	} {
		if shapeImportForm(r, makeForm(r)) == nil {
			t.Fatalf("accepted invalid scope request: %s", r)
		}
	}
}

// Extras records the decisions about tests, coverage, design and previews. A question about one of them
// would wait beside Extras without an answer of its own.
func TestLeadAsksNothingThatExtrasDecides(t *testing.T) {
	t.Parallel()
	for _, kind := range []string{"testing", "coverage", "design_source", "previews"} {
		req := &linkv1.AskOwnerRequest{ImportChoice: kind}
		form := &linkv1.QuestionAsked{Questions: []*linkv1.Question{{Text: "Which suites?"}}}
		if err := shapeImportForm(req, form); err == nil || !strings.Contains(err.Error(), "in Extras") {
			t.Errorf("The choice %s got %v.", kind, err)
		}
	}
}

// The owner's import choices come after the architecture map. Only a complete map or the owner's own
// decision to go on without it opens them.
func TestImportChoicesWaitForTheMap(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	lead := f.agent(t, "", levelAsk)
	storetest.Exec(t, f.observer, `CREATE TABLE project_stages(project_id text PRIMARY KEY, phase_id text NOT NULL)`)
	storetest.Exec(t, f.observer, `INSERT INTO project_stages VALUES($1,'define')`, f.project)
	storetest.Exec(t, f.observer, `UPDATE projects SET kind='import',branch='import',merge_target='main',import_start_commit='head',import_extras_inventory='{"head":"head","components":[{"name":"web"},{"name":"legacy"}]}' WHERE id=$1`, f.project)
	storetest.Exec(t, f.observer, `CREATE TABLE test_definitions(repository_id text PRIMARY KEY,definition text,sha256 bytea)`)
	storetest.Exec(t, f.observer, `INSERT INTO import_options(project_id) VALUES($1)`, f.project)
	storetest.Exec(t, f.observer, `INSERT INTO import_discovery(project_id,part,state,single_product) VALUES($1,'architecture','pending',false),($1,'products','reported',true)`, f.project)
	products := func() error {
		_, err := f.askOwner(t, lead, &linkv1.AskOwnerRequest{ImportChoice: "products", Question: "Which products are active?", Options: []*linkv1.QuestionOption{
			{Label: "Site", Description: "Current.", ComponentPaths: []string{"web"}}, {Label: "Legacy", Description: "Retired.", ComponentPaths: []string{"legacy"}}}})
		return err
	}
	finish := func() error {
		return f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
			_, err := f.service.finishExtras(ctx, tx, &webv1.FinishImportExtrasRequest{ProjectId: f.project, Extras: &webv1.ImportExtras{}})
			return err
		})
	}
	for _, state := range []string{"pending", "working", "partial", "failed", "interrupted", "blocked"} {
		storetest.Exec(t, f.observer, `UPDATE import_discovery SET state=$2 WHERE project_id=$1 AND part='architecture'`, f.project, state)
		if err := products(); err == nil || !strings.Contains(err.Error(), "architecture map") {
			t.Fatalf("The lead asked while the map was %s: %v", state, err)
		}
		if err := finish(); !errors.Is(err, errNotWaiting) {
			t.Fatalf("Extras closed while the map was %s: %v", state, err)
		}
	}
	for _, state := range []string{"mapped", "reused", "skipped"} {
		storetest.Exec(t, f.observer, `UPDATE import_discovery SET state=$2 WHERE project_id=$1 AND part='architecture'`, f.project, state)
		if err := products(); err != nil {
			t.Fatalf("The map is %s and the lead got %v.", state, err)
		}
		storetest.Exec(t, f.observer, `DELETE FROM import_choices WHERE project_id=$1`, f.project)
	}
	if _, err := f.askOwner(t, lead, &linkv1.AskOwnerRequest{ImportChoice: "environment", Question: "May the site run?"}); err == nil || !strings.Contains(err.Error(), "Finish in Extras") {
		t.Fatalf("The preview permission came before Extras: %v", err)
	}
}

func TestOrdinaryQuestionRejectsComponentPaths(t *testing.T) {
	t.Parallel()
	req := &linkv1.AskOwnerRequest{Question: "Which site?", Options: []*linkv1.QuestionOption{{Label: "Site", ComponentPaths: []string{"site"}}}}
	if checkAsk(req) == nil {
		t.Fatal("ordinary option accepted product paths")
	}
	req.Options[0].ComponentPaths = nil
	if err := checkAsk(req); err != nil {
		t.Fatal(err)
	}
}

func TestProductsChecklistRevisesSingleProduct(t *testing.T) {
	t.Parallel()
	db, err := store.OpenSQLite(t.Context(), filepath.Join(t.TempDir(), "products.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	if err := db.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	err = db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, `CREATE TABLE projects(id text,lead_agent_id text,import_start_commit text,deleted boolean,archived boolean,import_extras text,kind text,import_extras_inventory text);
CREATE TABLE project_stages(project_id text,phase_id text);
CREATE TABLE import_options(project_id text,parts text);
CREATE TABLE import_discovery(project_id text,part text,single_product boolean,state text DEFAULT 'reported');
CREATE TABLE import_choices(project_id text,kind text,request_id text);
CREATE TABLE requests(id text,project_id text,open boolean,outcome integer);
INSERT INTO projects VALUES('p','lead','head',false,false,'{}','import','{"head":"head","components":[{"name":"clients","subpaths":[{"name":"clients/web","tests":2},{"name":"clients/mobile","tests":1}]}]}');
INSERT INTO project_stages VALUES('p','define');
INSERT INTO import_discovery(project_id,part,single_product) VALUES('p','products',true);`); err != nil {
			return err
		}
		req := &linkv1.AskOwnerRequest{ImportChoice: "products", Options: []*linkv1.QuestionOption{
			{Label: "Site", Description: "Runs on the web.", ComponentPaths: []string{"clients/web"}},
			{Label: "Client", Description: "Runs on the desktop.", ComponentPaths: []string{"clients/mobile"}},
		}}
		form := &linkv1.QuestionAsked{Questions: []*linkv1.Question{{Options: req.Options}}}
		if err := importForm(ctx, tx, "p", "lead", req, form); err == nil {
			t.Fatal("a revised checklist cannot replace confirmed Extras")
		}
		if _, err := tx.Exec(ctx, "UPDATE projects SET import_extras=''"); err != nil {
			return err
		}
		for _, invalid := range []string{"clients/missing", "clients"} {
			req.Options[1].ComponentPaths[0] = invalid
			if err := importForm(ctx, tx, "p", "lead", req, form); err == nil {
				t.Fatalf("posted a checklist for %s", invalid)
			}
		}
		req.Options[1].ComponentPaths[0] = "clients/mobile"
		var single bool
		if err := tx.QueryRow(ctx, "SELECT single_product FROM import_discovery").Scan(&single); err != nil || !single {
			t.Fatal("a refused checklist cleared the single-product finding", err)
		}
		if err := importForm(ctx, tx, "p", "lead", req, form); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, "SELECT single_product FROM import_discovery").Scan(&single); err != nil {
			return err
		}
		if single {
			t.Fatal("the accepted checklist left the single-product flag set")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestPreviewEnvironmentDecisionAfterFinish(t *testing.T) {
	t.Parallel()
	db, err := store.OpenSQLite(t.Context(), filepath.Join(t.TempDir(), "preview.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	err = db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, `CREATE TABLE projects(id text,lead_agent_id text,import_start_commit text,deleted boolean,archived boolean,import_extras text);
CREATE TABLE project_stages(project_id text,phase_id text);
CREATE TABLE import_options(project_id text,parts text,setup_policy text);
CREATE TABLE import_discovery(project_id text,part text,single_product boolean,detail text);
CREATE TABLE import_choices(project_id text,kind text,request_id text);
CREATE TABLE requests(id text,project_id text,open boolean,outcome integer);
INSERT INTO projects VALUES('p','lead','head',false,false,'{"cells":[{"component":"web","part":"IMPORT_PART_INTERFACE","timing":"TIMING_NOW"}]}');
INSERT INTO project_stages VALUES('p','define');
INSERT INTO import_options VALUES('p','interface','');
INSERT INTO import_discovery VALUES('p','products',true,''),('p','dependencies',false,'')`); err != nil {
			return err
		}
		req := &linkv1.AskOwnerRequest{ImportChoice: "environment"}
		form := &linkv1.QuestionAsked{Questions: []*linkv1.Question{{Text: "The site is already prepared."}}}
		if err := importForm(ctx, tx, "p", "lead", req, form); err != nil {
			return err
		}
		for index, want := range []string{"prepare", "manual", "skip"} {
			if _, err := tx.Exec(ctx, "UPDATE import_options SET setup_policy=''"); err != nil {
				return err
			}
			answer := &webv1.AnswerRequestRequest{Answer: &webv1.AnswerRequestRequest_Answers{Answers: &webv1.QuestionAnswers{Answers: []*webv1.QuestionAnswer{{Options: []uint32{uint32(index)}}}}}}
			if err := saveImportAnswer(ctx, tx, stored{projectID: "p"}, form, answer); err != nil {
				return err
			}
			var got string
			if err := tx.QueryRow(ctx, "SELECT setup_policy FROM import_options").Scan(&got); err != nil || got != want {
				t.Fatalf("option %d saved %q, want %q: %v", index, got, want, err)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestNineProductsSurviveTheSavedAnswer(t *testing.T) {
	t.Parallel()
	req := &linkv1.AskOwnerRequest{Question: "Which products?", ImportChoice: "products"}
	var chosen []uint32
	for i := range 9 {
		label := fmt.Sprintf("product-%d", i)
		req.Options = append(req.Options, &linkv1.QuestionOption{Label: label, Description: "Active.", ComponentPaths: []string{"clients/" + label}})
		req.ActiveProducts = append(req.ActiveProducts, label)
		chosen = append(chosen, uint32(i))
	}
	if err := checkAsk(req); err != nil {
		t.Fatal(err)
	}
	form := &linkv1.QuestionAsked{Questions: []*linkv1.Question{{Options: req.Options}}}
	if err := shapeImportForm(req, form); err != nil || !slices.Equal(form.SuggestedOptions, chosen) {
		t.Fatal(form, err)
	}
	body, err := proto.Marshal(form)
	if err != nil {
		t.Fatal(err)
	}
	row := stored{kind: questionKind, byTool: true, body: body}
	msg := &webv1.AnswerRequestRequest{Answer: &webv1.AnswerRequestRequest_Answers{Answers: &webv1.QuestionAnswers{Answers: []*webv1.QuestionAnswer{{Options: chosen}}}}}
	outcome, answer, _, _, err := judgeAnswer(row, msg, 0)
	if err != nil {
		t.Fatal(err)
	}
	row.outcome = int16(outcome)
	row.answer, err = proto.Marshal(answer)
	if err != nil {
		t.Fatal(err)
	}
	view, err := row.public()
	if err != nil {
		t.Fatal(err)
	}
	got := confirmedPaths(view)
	if got == nil || len(got.ComponentPaths) != 9 || got.ComponentPaths[8] != "clients/product-8" {
		t.Fatal(got)
	}
	ordinary := &linkv1.AskOwnerRequest{Question: req.Question}
	for _, option := range req.Options {
		ordinary.Options = append(ordinary.Options, &linkv1.QuestionOption{Label: option.Label})
	}
	if checkAsk(ordinary) == nil {
		t.Fatal("ordinary questions must still stop at eight")
	}
	req.Options = make([]*linkv1.QuestionOption, 33)
	if err := checkAsk(req); err == nil || !strings.Contains(err.Error(), "32") {
		t.Fatal("missing Products limit", err)
	}
}
