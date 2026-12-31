package mockups

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/importlimits"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/board"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machinecalls"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest/migrated"
	"google.golang.org/protobuf/proto"
)

func TestRecordInParts(t *testing.T) {
	t.Parallel()
	checkRecordInParts(t, migrated.NewStore(t, "record_parts", agents.Migrations(), projects.Migrations(), board.Migrations(), Migrations()))
}

func TestSQLiteRecordInParts(t *testing.T) {
	t.Parallel()
	db := migrated.OpenSQLite(t, agents.Migrations(), projects.Migrations(), board.Migrations(), Migrations())
	checkRecordInParts(t, db)
}

// partScreens makes the screens from one number up to another, with the button that each one uses.
func partScreens(commit string, from, to int) *link.RecordMocksRequest {
	button := &link.MockComponentRecord{Id: "button", Name: "Button", SourcePath: "src/button.tsx", DemoPath: "mock/button.html"}
	record := &link.RecordMocksRequest{Commit: commit, Components: []*link.MockComponentRecord{button}}
	for i := from; i < to; i++ {
		id := fmt.Sprintf("screen-%d", i)
		button.ScreenIds = append(button.ScreenIds, id)
		record.Screens = append(record.Screens, &link.MockScreenRecord{Id: id, Name: id, Kind: link.ScreenKind_SCREEN_KIND_DESKTOP, Path: "mock/" + id + ".html"})
	}
	return record
}

func checkRecordInParts(t *testing.T, db *store.Store) {
	const project = "import"
	missing, during := "", func() {}
	inspected := false
	s := New(Options{Machines: designMachineFunc(func(_ string, req machinecalls.Request) machinecalls.Result {
		during()
		objects := &link.ResolvedObjects{}
		if slices.Contains(req.Call.GetResolveObjects().GetPaths(), "computed.js") {
			if req.Call.GetResolveObjects().PreviewDependencies {
				t.Fatal("raw files must use their Git object identity")
			}
			inspected = true
		}
		for _, path := range req.Call.GetResolveObjects().GetPaths() {
			object := strings.Repeat("c", 40)
			if path == missing {
				object = ""
			}
			objects.Objects = append(objects.Objects, object)
		}
		return machinecalls.Result{Reply: &link.CallReply{Result: &link.CallReply_ResolveObjects{ResolveObjects: objects}}}
	})})
	err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, `
INSERT INTO repositories(id,name,main_branch,remote_omitted) VALUES ('repo','Example','main',true);
INSERT INTO projects(id,repository_id,folder_id,machine_id,lead_agent_id,name,goal,import_request_id) VALUES ('import','repo','folder','machine','lead','Import','Goal','request');`); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO sprints(id,project_id,repository_id,number,name,goal,priority,phase_id,lane,rank,depends_on,plan,workflow_sha256)
 VALUES ('sprint','import','repo',1,'Screens','- [screens:66] [components:linked] Record every screen.',1,'collect',1,1,$1,'',$2)`, []string{}, make([]byte, 32)); err != nil {
			return err
		}
		c := caller{target: target{projectID: project, repositoryID: "repo"}, place: place{machine: "machine", agent: "lead", checkout: "/import"}}
		send := func(req *link.RecordMocksRequest) (*link.RecordMocksResult, string) {
			t.Helper()
			reply, err := fixtureSteps(ctx, tx, func(ctx context.Context) (*link.CallToolResponse, error) {
				return s.recordMocks(ctx, tx, designWork{c: c}, req)
			})
			if err != nil {
				t.Fatal(err)
			}
			return reply.GetRecordMocks(), reply.GetRefusal().GetSentence()
		}
		saved := func() *link.RecordMocksRequest {
			t.Helper()
			last, err := selectMock(ctx, tx, c.target.key(), "", 0)
			if err != nil {
				t.Fatal(err)
			}
			return last.record
		}
		first, second := strings.Repeat("a", 40), strings.Repeat("b", 40)
		if _, why := send(partScreens(first, 0, 66)); !strings.Contains(why, "add_to_record") {
			t.Fatalf("66 screens in one call: %q", why)
		}
		site := &link.MockPreviewSite{Command: "node serve.mjs", Port: 4311}
		initial := partScreens(first, 0, 64)
		initial.PreviewSite = site
		if result, why := send(initial); result.GetRevision() != 1 {
			t.Fatal(why)
		}
		// Use the complete canonical encoding saved by the board after a pass.
		if _, err := tx.Exec(ctx, "INSERT INTO import_preview_passes(sprint_id,evidence) VALUES('sprint',$1)", []byte(`{"Version":1,"Submission":1,"Revision":1,"Scope":null,"Requirements":[0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0],"Items":[{"Target":"screen:screen-1","State":"","Viewport":"desktop","Entry":"mock/screen-1.html","Submission":1,"Revision":1,"Files":{"computed.js":"cccccccccccccccccccccccccccccccccccccccc","mock/screen-1.html":"cccccccccccccccccccccccccccccccccccccccc"},"Changed":false},{"Target":"screen:screen-2","State":"","Viewport":"desktop","Entry":"old.html","Submission":1,"Revision":1,"Files":{"app-111.js":"cccccccccccccccccccccccccccccccccccccccc","old.html":"cccccccccccccccccccccccccccccccccccccccc"},"Changed":false}]}`)); err != nil {
			return err
		}
		last := partScreens(second, 64, 66)
		last.AddToRecord = true
		missing = "mock/screen-3.html"
		if _, why := send(last); why != errMissingPath.Error() || len(saved().Screens) != 64 {
			t.Fatalf("a kept screen left the commit: %q", why)
		}
		missing = "app-111.js" // Only the second state depended on this removed bundle.
		if result, why := send(last); result.GetRevision() != 2 || len(result.ChangedScreens) != 0 {
			t.Fatal(result, why)
		}
		var matched []byte
		if err := tx.QueryRow(ctx, "SELECT matched_indices FROM import_preview_passes WHERE sprint_id='sprint' AND matched_revision=2").Scan(&matched); err != nil || !inspected || string(matched) != "[0]" {
			t.Fatalf("missing comparison of dynamic script: %v %v %q", err, inspected, matched)
		}
		record := saved()
		if !proto.Equal(record.PreviewSite, site) || len(record.Screens) != 66 || record.Commit != second || record.AddToRecord || len(record.Components) != 1 || len(record.Components[0].ScreenIds) != 66 {
			t.Fatalf("the parts lost entries: %d screens, %d links", len(record.Screens), len(record.Components[0].ScreenIds))
		}

		// The record round trips through the committed setup.
		data, err := portableIndex(nil, record)
		if err != nil {
			return err
		}
		var pages []string
		for _, screen := range record.Screens {
			pages = append(pages, screen.Path)
		}
		if index, err := readPortable(data, second, "", pages); err != nil || len(index.Mockups.Screens) != 66 || !proto.Equal(index.Mockups.PreviewSite, site) {
			t.Fatal("the saved setup lost the record", err)
		}

		// A correction replaces its own entry. A part of another team that lands meanwhile stays.
		during = func() {
			during = func() {}
			other := proto.CloneOf(record)
			other.Screens = append(other.Screens, &link.MockScreenRecord{Id: "other", Name: "Other", Kind: link.ScreenKind_SCREEN_KIND_PHONE, Path: "mock/other.html"})
			other.Components[0].ScreenIds = append(other.Components[0].ScreenIds, "other")
			if _, err := saveMocks(ctx, tx, c, other, map[string]string{}); err != nil {
				t.Fatal(err)
			}
		}
		fix := partScreens(second, 5, 6)
		fix.AddToRecord, fix.Screens[0].Name = true, "Corrected"
		if result, why := send(fix); result.GetRevision() != 4 {
			t.Fatal(result, why)
		}
		record = saved()
		if len(record.Screens) != 67 || record.Screens[5].Name != "Corrected" || record.Screens[66].Id != "other" || len(record.Components[0].ScreenIds) != 67 {
			t.Fatalf("lost the other part: %d screens, %v", len(record.Screens), record.Screens[5])
		}

		// Fill the record to one below the limit and cross it through the real merge path.
		const limit = importlimits.Screens
		if _, err := saveMocks(ctx, tx, c, partScreens(second, 0, limit-1), map[string]string{}); err != nil {
			t.Fatal(err)
		}
		last = partScreens(second, limit-1, limit)
		last.AddToRecord = true
		if result, why := send(last); result == nil || len(saved().Screens) != limit {
			t.Fatalf("At the limit: %q", why)
		}
		full := saved()
		over := partScreens(second, limit, limit+1)
		over.AddToRecord = true
		if _, why := send(over); why != errRecordSize.Error() || !proto.Equal(full, saved()) {
			t.Fatalf("Beyond the limit: %q", why)
		}

		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestCorrectionKeepsAgreedStates(t *testing.T) {
	t.Parallel()
	t.Run("PostgreSQL", func(t *testing.T) {
		t.Parallel()
		checkCorrectedStates(t, migrated.NewStore(t, "corrected_states", agents.Migrations(), projects.Migrations(), board.Migrations(), Migrations()))
	})
	t.Run("SQLite", func(t *testing.T) {
		t.Parallel()
		db := migrated.OpenSQLite(t, agents.Migrations(), projects.Migrations(), board.Migrations(), Migrations())
		checkCorrectedStates(t, db)
	})
}

func checkCorrectedStates(t *testing.T, db *store.Store) {
	during := func() {}
	s := New(Options{Machines: designMachineFunc(func(_ string, req machinecalls.Request) machinecalls.Result {
		during()
		objects := &link.ResolvedObjects{}
		for range req.Call.GetResolveObjects().GetPaths() {
			objects.Objects = append(objects.Objects, strings.Repeat("c", 40))
		}
		return machinecalls.Result{Reply: &link.CallReply{Result: &link.CallReply_ResolveObjects{ResolveObjects: objects}}}
	})})
	if err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, `
INSERT INTO repositories(id,name,main_branch,remote_omitted) VALUES ('repo','Example','main',true);
INSERT INTO projects(id,repository_id,folder_id,machine_id,lead_agent_id,name,goal,import_request_id) VALUES ('import','repo','folder','machine','lead','Import','Goal','request');
INSERT INTO projects(id,repository_id,folder_id,machine_id,lead_agent_id,name,goal) VALUES ('work','repo','folder','machine','other','Work','Goal')`); err != nil {
			return err
		}
		project := "import"
		// A state is a name, or a new name and the earlier one after an arrow. A path can follow after @.
		send := func(add bool, screens map[string][]string) string {
			t.Helper()
			req := &link.RecordMocksRequest{Commit: strings.Repeat("a", 40), AddToRecord: add,
				OmittedStates: []*link.MockOmittedState{{ScreenId: "home", Name: "Invented"}}}
			for _, id := range slices.Sorted(maps.Keys(screens)) {
				screen := &link.MockScreenRecord{Id: id, Name: id, Kind: link.ScreenKind_SCREEN_KIND_DESKTOP, Path: "mock/" + id + ".html"}
				for _, state := range screens[id] {
					state, path, _ := strings.Cut(state, "@")
					name, from, _ := strings.Cut(state, "<-")
					screen.States = append(screen.States, &link.MockStateRecord{Name: name, RenamedFrom: from, Path: "mock/" + id + "-" + cmp.Or(path, name) + ".html"})
				}
				req.Screens = append(req.Screens, screen)
			}
			c := caller{target: target{projectID: project, repositoryID: "repo"}, place: place{machine: "machine", agent: "lead", checkout: "/import"}}
			reply, err := fixtureSteps(ctx, tx, func(ctx context.Context) (*link.CallToolResponse, error) {
				return s.recordMocks(ctx, tx, designWork{c: c}, req)
			})
			if err != nil {
				t.Fatal(err)
			}
			return reply.GetRefusal().GetSentence()
		}
		expect := func(what string, omitted ...string) {
			t.Helper()
			last, err := selectMock(ctx, tx, target{projectID: project, repositoryID: "repo"}.key(), "", 0)
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, state := range last.record.OmittedStates {
				got = append(got, state.ScreenId+"/"+state.Name)
			}
			slices.Sort(got)
			if !slices.Equal(got, omitted) {
				t.Fatalf("%s: omitted states %q, want %q", what, got, omitted)
			}
		}
		record := func(add bool, screens map[string][]string) {
			t.Helper()
			if why := send(add, screens); why != "" {
				t.Fatal(why)
			}
		}
		record(false, map[string][]string{"home": {"Ready", "Empty"}, "cart": {"Ready", "Full"}})
		expect("the first record")
		record(true, map[string][]string{"home": {"Ready"}})
		expect("a part without a state", "home/Empty")
		record(true, map[string][]string{"home": {"Ready", "Busy"}})
		expect("a later part", "home/Empty")
		record(false, map[string][]string{"home": {"Ready", "Busy"}})
		expect("a record without a screen", "cart/Full", "cart/Ready", "home/Empty")
		record(true, map[string][]string{"home": {"Ready", "Busy", "Nothing yet<-Empty"}})
		expect("a rename", "cart/Full", "cart/Ready")
		record(true, map[string][]string{"home": {"Ready", "Busy", "Nothing yet<-Empty"}, "cart": {"Ready", "Full"}})
		expect("the same record again")
		// A rename must not make one state out of two.
		if why := send(true, map[string][]string{"home": {"Ready<-Busy", "Nothing yet"}}); !strings.Contains(why, `"Ready"`) {
			t.Fatal("merged two agreed states by a rename", why)
		}
		expect("a refused rename")
		if why := send(true, map[string][]string{"home": {"Ready", "One<-Busy", "Two<-Busy", "Nothing yet"}}); why == "" {
			t.Fatal("gave one agreed state two new names")
		}
		// A state that another team records during the lookup of the paths stays agreed.
		during = func() {
			during = func() {}
			record(true, map[string][]string{"home": {"Ready", "Busy", "Nothing yet", "Late"}})
		}
		record(false, map[string][]string{"home": {"Ready", "Busy", "Nothing yet"}, "cart": {"Ready", "Full"}})
		expect("a state that arrived meanwhile", "home/Late")
		// A name that only changes its case at the same path is the same state.
		record(false, map[string][]string{"home": {"Ready", "Busy", "Nothing yet", "Late"}, "cart": {"Ready", "Full"}, "list": {"Empty@page", "Error"}})
		expect("the record before a spelling correction")
		record(true, map[string][]string{"list": {"empty@page", "Error"}})
		expect("a spelling correction")
		record(true, map[string][]string{"list": {"empty<-Empty@page", "Error"}})
		expect("the correction with its earlier name")
		// At another path, or with several candidates, the agent has to name the earlier state. The
		// refusal saves nothing, so the call that it asks for works.
		unclear := func(what string, states ...string) {
			t.Helper()
			if why := send(true, map[string][]string{"list": states}); !strings.Contains(why, "renamed_from") {
				t.Fatal("saved an unclear correction:", what, why)
			}
			expect(what)
		}
		unclear("another path", "Empty@other", "Error")
		record(true, map[string][]string{"list": {"Empty<-empty@other", "Error"}})
		expect("a named correction")
		unclear("two new names", "empty@other", "EMPTY@other", "Error")
		record(true, map[string][]string{"list": {"Empty@other", "empty@other", "Error"}})
		expect("two distinct states")
		unclear("two earlier names", "EMPTY@other", "Error")
		record(true, map[string][]string{"list": {"EMPTY<-empty@other", "Error"}})
		expect("one of two distinct states", "list/Empty")
		record(true, map[string][]string{"list": {"EMPTY@other", "Empty@other", "Error"}})
		expect("the other state again")
		// The committed setup keeps its form.
		last, err := selectMock(ctx, tx, "project:import", "", 0)
		if err != nil {
			return err
		}
		if data, err := portableIndex(nil, last.record); err != nil || strings.Contains(string(data), "omitted") || strings.Contains(string(data), "renamed") {
			t.Fatal("the setup holds the history of the record", err)
		}
		// Other projects correct their mockups freely.
		project = "work"
		record(false, map[string][]string{"home": {"Ready", "Empty"}})
		record(false, map[string][]string{"home": {"Ready"}})
		expect("an ordinary project")
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestPartKeepsRepeatedNamesVisible(t *testing.T) {
	t.Parallel()
	part := partScreens(strings.Repeat("a", 40), 0, 1)
	part.Screens = append(part.Screens, proto.CloneOf(part.Screens[0]))
	saved := partScreens(part.Commit, 0, 2)
	merged := addEntries(saved.Screens, part.Screens, (*link.MockScreenRecord).GetId, nil)
	if len(merged) != 3 || !slices.ContainsFunc(merged[2:], func(s *link.MockScreenRecord) bool { return s.Id == "screen-0" }) {
		t.Fatal("hid a repeated identifier", merged)
	}
}
