package requests

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/importscope"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
	"google.golang.org/protobuf/proto"
)

func TestExtrasPathsAndAnswers(t *testing.T) {
	t.Parallel()
	e := &web.ImportExtras{}
	msg := &web.FinishImportExtrasRequest{Extras: e}
	if !validExtras(msg) || extrasAnswer("testing", e).Options[0] != 0 || extrasAnswer("coverage", e).Options[0] != 3 {
		t.Fatal("empty grid lost")
	}
	e.Cells = []*web.ImportExtraChoice{
		{Component: "apps/web", Part: web.ImportPart_IMPORT_PART_TESTS, Timing: web.ImportExtraChoice_TIMING_AS_YOU_GO},
		{Component: "services/web", Part: web.ImportPart_IMPORT_PART_INTERFACE, Timing: web.ImportExtraChoice_TIMING_SKIP},
	}
	if !validExtras(msg) || extrasAnswer("previews", e).GetText() != "No previews up front." || extrasAnswer("testing", e).Options[0] != 0 {
		t.Fatal("deferred or skipped cells authorized execution")
	}
	ui := &web.ImportExtraChoice{Component: "apps/web", Part: web.ImportPart_IMPORT_PART_INTERFACE}
	e.Cells = append(e.Cells, ui)
	for _, invalid := range []web.ImportExtraChoice_Timing{0, 4, -1} {
		ui.Timing = invalid
		if validExtras(msg) {
			t.Fatal("invalid timing accepted", invalid)
		}
	}
	ui.Timing = web.ImportExtraChoice_TIMING_NOW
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
	t.Parallel()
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
	// An import that asked about its suites before Extras owned that decision still holds the question.
	earlier := func() string {
		id, err := f.askOwner(t, lead, &link.AskOwnerRequest{Question: "What should Studio do with these test suites?"})
		if err != nil {
			t.Fatal(err)
		}
		body, err := proto.Marshal(&link.QuestionAsked{ImportChoice: "testing", SuggestedOptions: []uint32{1}, Questions: []*link.Question{{Text: "Which suites?",
			Options: []*link.QuestionOption{{Label: "Discover only"}, {Label: "Configure testing"}, {Label: "Configure and run"}}}}})
		if err != nil {
			t.Fatal(err)
		}
		storetest.Exec(t, f.observer, `UPDATE requests SET body=$2 WHERE id=$1`, id, body)
		storetest.Exec(t, f.observer, `INSERT INTO import_choices(project_id,kind,request_id) VALUES($1,'testing',$2)`, f.project, id)
		return id
	}
	msg := &web.FinishImportExtrasRequest{ProjectId: f.project, Extras: &web.ImportExtras{}}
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
	sent = 0
	id := earlier()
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
	if _, err := ask("testing"); err == nil || !strings.Contains(err.Error(), "in Extras") {
		t.Fatal("The lead asked about the suites twice", err)
	}
	msg.Extras.Cells = []*web.ImportExtraChoice{{Component: "apps/web", Part: web.ImportPart_IMPORT_PART_TESTS, Timing: web.ImportExtraChoice_TIMING_NOW}}
	if err := finish(); err == nil {
		t.Fatal("a conflicting retry changed the decision")
	}
}

func TestSingleProductExtrasInventory(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	lead := f.agent(t, "", levelAsk)
	storetest.Exec(t, f.observer, `CREATE TABLE project_stages(project_id text PRIMARY KEY, phase_id text NOT NULL)`)
	storetest.Exec(t, f.observer, `INSERT INTO project_stages VALUES($1,'define')`, f.project)
	storetest.Exec(t, f.observer, `UPDATE projects SET kind='import',branch='import',merge_target='main',import_start_commit='head',
	import_extras_inventory='{"head":"head","components":[{"name":"apps/web","tests":2},{"name":"packages/ui","screens":1}]}' WHERE id=$1`, f.project)
	storetest.Exec(t, f.observer, `INSERT INTO import_options(project_id) VALUES($1)`, f.project)
	storetest.Exec(t, f.observer, `INSERT INTO import_discovery(project_id,part,single_product) VALUES($1,'products',true)`, f.project)
	open, err := f.askOwner(t, lead, &link.AskOwnerRequest{Question: "Which screens?"})
	if err != nil {
		t.Fatal(err)
	}
	storetest.Exec(t, f.observer, `INSERT INTO import_choices(project_id,kind,request_id) VALUES($1,'coverage',$2)`, f.project, open)
	_, err = f.askOwner(t, lead, &link.AskOwnerRequest{Question: "Which products?", ImportChoice: "products", Options: []*link.QuestionOption{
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
	t.Parallel()
	inv := &web.RepositoryInventory{Components: []*web.ArchitectureComponent{{Name: "packages/widgets", HasInterfaceComponents: true}}}
	cell := &web.ImportExtraChoice{Component: "packages/widgets", Part: web.ImportPart_IMPORT_PART_INTERFACE, Timing: web.ImportExtraChoice_TIMING_SKIP}
	offer := &web.GetImportExtrasInventoryResponse{Inventory: inv, AllowedParts: []web.ImportPart{web.ImportPart_IMPORT_PART_INTERFACE}}
	msg := &web.FinishImportExtrasRequest{Extras: &web.ImportExtras{Cells: []*web.ImportExtraChoice{cell}}}
	if matchesInventory(offer, &web.FinishImportExtrasRequest{Extras: &web.ImportExtras{}}) || !matchesInventory(offer, msg) {
		t.Fatal("lost the excluded component library")
	}
	cell.Component = "apps/other"
	if matchesInventory(offer, msg) {
		t.Fatal("accepted a different product")
	}
}

func TestConfirmedPaths(t *testing.T) {
	t.Parallel()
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
	t.Parallel()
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
	cells := []*web.ImportExtraChoice{{Component: "clients/web", Part: web.ImportPart_IMPORT_PART_TESTS, Timing: web.ImportExtraChoice_TIMING_NOW}, {Component: "shared", Part: web.ImportPart_IMPORT_PART_INTERFACE, Timing: web.ImportExtraChoice_TIMING_SKIP}}
	offer := &web.GetImportExtrasInventoryResponse{Inventory: inv, AllowedParts: []web.ImportPart{web.ImportPart_IMPORT_PART_TESTS, web.ImportPart_IMPORT_PART_INTERFACE}}
	finish := &web.FinishImportExtrasRequest{Extras: &web.ImportExtras{Cells: cells}}
	if !matchesInventory(offer, finish) {
		t.Fatal("the web folder disappeared")
	}
	for _, path := range []string{"clients", "clients/mobile"} {
		cells[0].Component = path
		if matchesInventory(offer, finish) {
			t.Fatal("authorized an excluded path", path)
		}
	}
}

func TestProductsDirectAndNestedGroups(t *testing.T) {
	t.Parallel()
	inv := &web.RepositoryInventory{Components: []*web.ArchitectureComponent{
		{Name: "src", Tests: 2},
		{Name: "src/web", Tests: 5, Subpaths: []*web.ImportSubpath{
			{Name: "src/web/pages"}, {Name: "src/web/pages/admin"},
		}},
	}}
	options := []*link.QuestionOption{{ComponentPaths: []string{"src"}}, {ComponentPaths: []string{"src/web"}}}
	if err := validateProductPaths(inv, options); err != nil {
		t.Fatal(err)
	}
	for i, c := range inv.Components {
		selected := proto.CloneOf(inv)
		if !selectProductPaths(selected, options[i].ComponentPaths) || len(selected.Components) != 1 ||
			selected.Components[0].Name != c.Name || len(selected.Estimates) != 1 || selected.Estimates[0].Count != c.Tests {
			t.Fatalf("choosing %s returned %v", c.Name, selected)
		}
		const tests = web.ImportPart_IMPORT_PART_TESTS
		offer := &web.GetImportExtrasInventoryResponse{Inventory: selected, AllowedParts: []web.ImportPart{tests}}
		cell := &web.ImportExtraChoice{Component: c.Name, Part: tests, Timing: web.ImportExtraChoice_TIMING_NOW}
		finish := &web.FinishImportExtrasRequest{Extras: &web.ImportExtras{Cells: []*web.ImportExtraChoice{cell}}}
		if !matchesInventory(offer, finish) {
			t.Fatal("Finish refused", c.Name)
		}
		cell.Component = inv.Components[1-i].Name
		if matchesInventory(offer, finish) {
			t.Fatal("Finish included", cell.Component)
		}
	}
	options[1].ComponentPaths[0] = "src/web/pages/admin"
	if err := validateProductPaths(inv, options); err != nil {
		t.Fatal(err)
	}
	for _, parent := range []string{"src/web", "src/web/pages"} {
		options[0].ComponentPaths[0] = parent
		if validateProductPaths(inv, options) == nil {
			t.Fatal("accepted overlapping paths under", parent)
		}
	}
}

func TestTargetedExtrasFinish(t *testing.T) {
	t.Parallel()
	db, err := store.OpenSQLite(t.Context(), filepath.Join(t.TempDir(), "extras.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	if err := db.Migrate(t.Context(), machines.Migrations()); err != nil {
		t.Fatal(err)
	}
	s := &Service{registry: machines.NewRegistry()}
	err = db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		machine, err := s.registry.CreateWaiting(ctx, tx, machines.NewMachine{PublicKey: make([]byte, 32), HostName: "Laptop", TokenID: newID(t)})
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
CREATE TABLE projects(id text, machine_id text, lead_agent_id text, kind text, deleted boolean, archived boolean,
 import_start_commit text, import_extras_inventory text, import_extras text, repository_id text);
CREATE TABLE project_stages(project_id text,phase_id text);
CREATE TABLE import_options(project_id text,parts text,testing text,test_definition text,prior_definition text);
CREATE TABLE test_definitions(repository_id text,definition text,sha256 blob);
CREATE TABLE import_discovery(project_id text,part text,single_product boolean,state text DEFAULT 'reported');
CREATE TABLE import_choices(project_id text,kind text,request_id text);
CREATE TABLE requests(id text,project_id text,open boolean,outcome integer);
INSERT INTO project_stages VALUES('p','define');
INSERT INTO import_options VALUES('p','','','','');
INSERT INTO import_discovery(project_id,part,single_product) VALUES('p','products',true);`); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO projects VALUES('p',$1,'lead','import',false,false,'head',
 '{"head":"head","components":[{"name":"web","tests":2,"screens":1}]}','','repo')`, machine.ID); err != nil {
			return err
		}
		const tests, ui = web.ImportPart_IMPORT_PART_TESTS, web.ImportPart_IMPORT_PART_INTERFACE
		for _, tc := range []struct {
			parts   string
			allowed []web.ImportPart
		}{
			{"", []web.ImportPart{tests, ui}},
			{"guide,tests", []web.ImportPart{tests}},
			{"interface", []web.ImportPart{ui}},
			{"guide", nil},
		} {
			if _, err := tx.Exec(ctx, "UPDATE import_options SET parts=$1", tc.parts); err != nil {
				return err
			}
			inv, err := readExtrasInventory(ctx, tx, "p")
			if err != nil || !slices.Equal(inv.AllowedParts, tc.allowed) {
				t.Fatalf("parts %q: %v, %v", tc.parts, inv, err)
			}
			choice := &web.FinishImportExtrasRequest{Extras: &web.ImportExtras{}}
			for _, part := range tc.allowed {
				choice.Extras.Cells = append(choice.Extras.Cells, &web.ImportExtraChoice{Component: "web", Part: part, Timing: web.ImportExtraChoice_TIMING_AS_YOU_GO})
			}
			if !matchesInventory(inv, choice) {
				t.Fatal("refused allowed cells", tc.parts)
			}
			for _, part := range []web.ImportPart{tests, ui} {
				if slices.Contains(tc.allowed, part) {
					continue
				}
				for _, timing := range []web.ImportExtraChoice_Timing{web.ImportExtraChoice_TIMING_NOW, web.ImportExtraChoice_TIMING_AS_YOU_GO, web.ImportExtraChoice_TIMING_SKIP} {
					bad := proto.CloneOf(choice)
					bad.Extras.Cells = append(bad.Extras.Cells, &web.ImportExtraChoice{Component: "web", Part: part, Timing: timing})
					if matchesInventory(inv, bad) {
						t.Fatal("accepted excluded cell", tc.parts, part, timing)
					}
				}
			}
		}
		msg := &web.FinishImportExtrasRequest{ProjectId: "p", Extras: &web.ImportExtras{Cells: []*web.ImportExtraChoice{{Component: "web", Part: tests, Timing: web.ImportExtraChoice_TIMING_AS_YOU_GO}}}}
		if _, err := s.finishExtras(ctx, tx, msg); !errors.Is(err, errNotOffered) {
			t.Fatal("guide accepted deferred tests", err)
		}
		msg.Extras.Cells = nil
		if _, err = s.finishExtras(ctx, tx, msg); err != nil {
			return err
		}
		// A second import combines all three timings and pins only the Now suite.
		if _, err := tx.Exec(ctx, `
INSERT INTO projects SELECT 'mix',machine_id,lead_agent_id,kind,deleted,archived,import_start_commit,
 '{"head":"head","components":[{"name":"web","tests":2,"screens":1},{"name":"api","tests":1},{"name":"kit","tests":2}]}','',repository_id FROM projects WHERE id='p';
INSERT INTO project_stages VALUES('mix','define');
INSERT INTO import_discovery(project_id,part,single_product) VALUES('mix','products',true);
INSERT INTO import_options VALUES('mix','','','{"suites":[
 {"key":"web","kind":"go","go":{"packages":["./web"]}},
 {"key":"api","kind":"go","go":{"packages":["./api"]}},
 {"key":"kit","kind":"go","go":{"packages":["./kit"]}}]}','');`); err != nil {
			return err
		}
		msg = &web.FinishImportExtrasRequest{ProjectId: "mix", Extras: &web.ImportExtras{Cells: []*web.ImportExtraChoice{
			{Component: "web", Part: tests, Timing: web.ImportExtraChoice_TIMING_NOW},
			{Component: "web", Part: ui, Timing: web.ImportExtraChoice_TIMING_AS_YOU_GO},
			{Component: "api", Part: tests, Timing: web.ImportExtraChoice_TIMING_AS_YOU_GO},
			{Component: "kit", Part: tests, Timing: web.ImportExtraChoice_TIMING_SKIP},
		}}}
		for range 2 {
			result, err := s.finishExtras(ctx, tx, msg)
			if err != nil || !slices.Equal(result.GetExtras().GetSuites(), []string{"web"}) {
				t.Fatal("mixed baseline", result, err)
			}
			var raw string
			if err := tx.QueryRow(ctx, "SELECT import_extras FROM projects WHERE id='mix'").Scan(&raw); err != nil {
				return err
			}
			saved, err := importscope.DecodeExtras(raw)
			if err != nil || !proto.Equal(saved, result.Extras) || len(saved.Cells) != 4 {
				t.Fatal("saved choices", saved, err)
			}
		}
		msg.Extras.Cells[2].Timing = web.ImportExtraChoice_TIMING_NOW
		if _, err := s.finishExtras(ctx, tx, msg); !errors.Is(err, errNotWaiting) {
			t.Fatal("retry changed the timing", err)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
