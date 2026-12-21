package requests

import (
	"context"
	"errors"
	"strings"
	"testing"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
	"google.golang.org/protobuf/proto"
)

func TestExtrasPathsAndAnswers(t *testing.T) {
	e := &web.ImportExtras{Path: web.ImportExtras_PATH_CHOOSE_NOW}
	msg := &web.FinishImportExtrasRequest{Extras: e}
	if !validExtras(msg) || extrasAnswer("testing", e).Options[0] != 0 || extrasAnswer("coverage", e).Options[0] != 3 {
		t.Fatal("empty Choose now lost")
	}
	e.Path = web.ImportExtras_PATH_SKIP
	if !validExtras(msg) || extrasAnswer("previews", e).GetText() != "No previews up front." {
		t.Fatal("skip lost")
	}
	e.Path = web.ImportExtras_PATH_AS_YOU_GO
	msg.TestsAsYouGo = true
	if !validExtras(msg) || extrasAnswer("testing", e).Options[0] != 0 {
		t.Fatal("first use authorized execution")
	}
	e.Cells = []*web.ImportExtraChoice{{Component: "apps/web", Part: web.ImportPart_IMPORT_PART_INTERFACE, Selected: true}, {Component: "services/web", Part: web.ImportPart_IMPORT_PART_INTERFACE}}
	if validExtras(msg) {
		t.Fatal("deferred work must not enable up-front cells")
	}
	e.Path = web.ImportExtras_PATH_CHOOSE_NOW
	msg.TestsAsYouGo = false
	if !validExtras(msg) {
		t.Fatal("valid selection refused")
	}
	a := extrasAnswer("coverage", e)
	if a.GetText() != "apps/web" || a.Options[0] != 2 {
		t.Fatal(a)
	}
	if preview := extrasAnswer("previews", e); len(preview.Options) > 0 || !strings.Contains(preview.GetText(), "sample data") {
		t.Fatal(preview)
	}
	if extrasAnswer("design_source", e).Options[0] != 1 || extrasAnswer("products", e) != nil || extrasAnswer("environment", e) != nil {
		t.Fatal("wrong scope")
	}
	e.Suites = []string{"untrusted"}
	if validExtras(msg) {
		t.Fatal("caller set server-owned suite keys")
	}
	e.Suites = nil
	e.Cells = append(e.Cells, e.Cells[0])
	if validExtras(msg) {
		t.Fatal("duplicate cell accepted")
	}
}

func TestFinishImportExtrasRollsBackAndSettlesSerialQuestions(t *testing.T) {
	f := newFixture(t)
	lead := f.agent(t, "", levelAsk)
	storetest.Exec(t, f.observer, `CREATE TABLE project_stages(project_id text PRIMARY KEY, phase_id text NOT NULL)`)
	storetest.Exec(t, f.observer, `INSERT INTO project_stages VALUES($1,'define')`, f.project)
	storetest.Exec(t, f.observer, `UPDATE projects SET kind='import',branch='import',merge_target='main',import_start_commit='head',import_extras_inventory='{"head":"head","components":[{"name":"apps/web"},{"name":"legacy"}]}' WHERE id=$1`, f.project)
	storetest.Exec(t, f.observer, `CREATE TABLE test_definitions(repository_id text PRIMARY KEY,definition text,sha256 bytea)`)
	storetest.Exec(t, f.observer, `INSERT INTO import_options(project_id,test_definition) VALUES($1,'{"suites":[{"key":"web","kind":"go","go":{"packages":["./apps/web/..."]}}]}')`, f.project)
	var delivery error
	var sent int
	f.service.SetAgentMessages(func(context.Context, *store.Tx, string, string, string, string) error {
		if delivery == nil {
			sent++
		}
		return delivery
	})
	ask := func(kind string) (string, error) {
		return f.askOwner(t, lead, &link.AskOwnerRequest{ImportChoice: kind, Question: "What should this import include?"})
	}
	msg := &web.FinishImportExtrasRequest{ProjectId: f.project, Extras: &web.ImportExtras{Path: web.ImportExtras_PATH_SKIP}}
	finish := func() error {
		return f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
			got, err := f.service.finishExtras(ctx, tx, msg)
			if err == nil && !proto.Equal(got.Extras, msg.Extras) {
				t.Fatalf("wrong committed reply %v", got)
			}
			return err
		})
	}
	if err := finish(); err == nil {
		t.Fatal("accepted Extras before product discovery")
	}
	if _, err := ask("coverage"); err == nil {
		t.Fatal("asked about scope before products")
	}
	product, err := f.askOwner(t, lead, &link.AskOwnerRequest{Question: "Which product is active?", ImportChoice: "products", Options: []*link.QuestionOption{{Label: "Site", Description: "Current build.", ComponentPaths: []string{"apps/web"}}, {Label: "Legacy", Description: "Retired.", ComponentPaths: []string{"legacy"}}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := finish(); err == nil {
		t.Fatal("accepted Extras before product confirmation")
	}
	choose := func() *web.AnswerRequestRequest {
		return &web.AnswerRequestRequest{Answer: &web.AnswerRequestRequest_Answers{Answers: &web.QuestionAnswers{Answers: []*web.QuestionAnswer{{Options: []uint32{0}}}}}}
	}
	f.answer(t, "products", product, choose())
	storetest.Exec(t, f.observer, `INSERT INTO import_choices(project_id,kind,request_id) VALUES($1,'testing',$2)`, f.project, newID(t))
	if err := finish(); !errors.Is(err, errNotWaiting) {
		t.Fatal("Finish must wait for a replacement for the missing testing question", err)
	}
	sent = 0
	id, err := ask("testing")
	if err != nil {
		t.Fatal(err)
	}
	for i := range uint32(3) {
		standalone := choose()
		standalone.GetAnswers().Answers[0].Options[0] = i
		f.requireRefused(t, id, standalone, errNotOffered)
	}
	delivery = errors.New("delivery failed")
	if err := finish(); err == nil {
		t.Fatal("lost delivery error")
	}
	if !storetest.Scalar[bool](t, f.observer, `SELECT p.import_extras='' AND o.testing='' AND r.open FROM projects p JOIN import_options o ON o.project_id=p.id JOIN requests r ON r.project_id=p.id WHERE r.id=$1`, id) {
		t.Fatal("partial write")
	}
	delivery = nil
	if err := finish(); err != nil {
		t.Fatal(err)
	}
	if err := finish(); err != nil || sent != 1 {
		t.Fatal("repeat changed the outcome", sent, err)
	}
	f.requireClosed(t, id, web.RequestOutcome_REQUEST_OUTCOME_ANSWERED)
	if _, err := ask("testing"); err == nil || !strings.Contains(err.Error(), "read_import_extras") {
		t.Fatal("lead did not get saved decision", err)
	}
	msg.Extras.Path = web.ImportExtras_PATH_CHOOSE_NOW
	if err := finish(); err == nil {
		t.Fatal("a conflicting retry changed the decision")
	}
}

func TestSingleProductExtrasInventory(t *testing.T) {
	f := newFixture(t)
	lead := f.agent(t, "", levelAsk)
	storetest.Exec(t, f.observer, `CREATE TABLE project_stages(project_id text PRIMARY KEY, phase_id text NOT NULL)`)
	storetest.Exec(t, f.observer, `INSERT INTO project_stages VALUES($1,'define')`, f.project)
	storetest.Exec(t, f.observer, `UPDATE projects SET kind='import',branch='import',merge_target='main',import_start_commit='head',
	import_extras_inventory='{"head":"head","components":[{"name":"apps/web","tests":2},{"name":"packages/ui","screens":1}]}' WHERE id=$1`, f.project)
	storetest.Exec(t, f.observer, `INSERT INTO import_discovery(project_id,part,single_product) VALUES($1,'products',true)`, f.project)
	if _, err := f.askOwner(t, lead, &link.AskOwnerRequest{Question: "Which screens?", ImportChoice: "coverage"}); err != nil {
		t.Fatal(err)
	}
	_, err := f.askOwner(t, lead, &link.AskOwnerRequest{Question: "Which products?", ImportChoice: "products", Options: []*link.QuestionOption{
		{Label: "Site", Description: "Current build.", ComponentPaths: []string{"apps/web"}},
		{Label: "Kit", Description: "Shared components.", ComponentPaths: []string{"packages/ui"}},
	}})
	if err == nil || !strings.Contains(err.Error(), "already waiting") {
		t.Fatal("the open coverage question must prevent a competing checklist", err)
	}
	err = f.db.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
		got, err := readExtrasInventory(ctx, tx, f.project)
		if err != nil {
			return err
		}
		if got.ProductsPending || strings.Join(got.ComponentPaths, ",") != "apps/web,packages/ui" || len(got.GetInventory().GetComponents()) != 2 {
			t.Fatalf("missing single-product components: %v", got)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestExtrasInventoryRequiresEveryCell(t *testing.T) {
	inv := &web.RepositoryInventory{Components: []*web.ArchitectureComponent{{Name: "packages/widgets", HasInterfaceComponents: true}}}
	cell := &web.ImportExtraChoice{Component: "packages/widgets", Part: web.ImportPart_IMPORT_PART_INTERFACE}
	if matchesInventory(inv, nil) || !matchesInventory(inv, []*web.ImportExtraChoice{cell}) {
		t.Fatal("lost the excluded component library")
	}
	cell.Component = "apps/other"
	if matchesInventory(inv, []*web.ImportExtraChoice{cell}) {
		t.Fatal("accepted a different product")
	}
}

func TestConfirmedPaths(t *testing.T) {
	options := []*web.QuestionOption{
		{ComponentPaths: []string{"apps/web", "packages/widgets"}},
		{ComponentPaths: []string{"apps/old", "packages/widgets"}},
	}
	r := &web.Request{Body: &web.Request_Question{Question: &web.QuestionAsked{ImportChoice: "products", Questions: []*web.Question{{Options: options}}}}}
	if confirmedPaths(r) != nil {
		t.Fatal("unanswered products were treated as resolved")
	}
	r.Answer = &web.RequestAnswer{Answer: &web.RequestAnswer_Answers{Answers: &web.QuestionAnswers{Answers: []*web.QuestionAnswer{{Options: []uint32{0}}}}}}
	got := confirmedPaths(r)
	if got == nil || strings.Join(got.ComponentPaths, ",") != "apps/web,packages/widgets" || strings.Join(got.SharedPaths, ",") != "packages/widgets" {
		t.Fatal(got)
	}
	r.Answer.GetAnswers().Answers[0] = &web.QuestionAnswer{Text: proto.String("See my notes.")}
	if got = confirmedPaths(r); got == nil || len(got.ComponentPaths) != 0 {
		t.Fatal("a text answer must settle Products without authorizing components", got)
	}
}

func TestNestedProductSelectionUsesOnlyTheChosenSibling(t *testing.T) {
	inv := &web.RepositoryInventory{Components: []*web.ArchitectureComponent{
		{Name: "clients", Tests: 7, Screens: 3, Subpaths: []*web.ImportSubpath{
			{Name: "clients/web", Tests: 2}, {Name: "clients/mobile", Tests: 5, Screens: 3},
		}},
		{Name: "shared", HasInterfaceComponents: true},
	}}
	r := &web.Request{Body: &web.Request_Question{Question: &web.QuestionAsked{ImportChoice: "products", Questions: []*web.Question{{Options: []*web.QuestionOption{
		{ComponentPaths: []string{"clients/web", "shared"}}, {ComponentPaths: []string{"clients/mobile", "shared"}},
	}}}}}, Answer: &web.RequestAnswer{Answer: &web.RequestAnswer_Answers{Answers: &web.QuestionAnswers{Answers: []*web.QuestionAnswer{{Options: []uint32{0}}}}}}}
	choice := confirmedPaths(r)
	if !selectProductPaths(inv, choice.ComponentPaths) || len(inv.Components) != 2 || len(inv.Estimates) != 1 ||
		inv.Estimates[0].Component != "clients/web" || inv.Estimates[0].Count != 2 || strings.Join(choice.SharedPaths, ",") != "shared" {
		t.Fatal(inv, choice)
	}
	cells := []*web.ImportExtraChoice{{Component: "clients/web", Part: web.ImportPart_IMPORT_PART_TESTS, Selected: true}, {Component: "shared", Part: web.ImportPart_IMPORT_PART_INTERFACE}}
	if !matchesInventory(inv, cells) {
		t.Fatal("the web folder disappeared")
	}
	for _, path := range []string{"clients", "clients/mobile"} {
		cells[0].Component = path
		if matchesInventory(inv, cells) {
			t.Fatal("authorized an excluded path", path)
		}
	}
}
