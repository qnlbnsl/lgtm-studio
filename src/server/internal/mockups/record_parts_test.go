package mockups

import (
	"context"
	"fmt"
	"path/filepath"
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
	db, err := store.OpenSQLite(t.Context(), filepath.Join(t.TempDir(), "parts.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	if err := db.Migrate(t.Context(), agents.Migrations(), projects.Migrations(), board.Migrations(), Migrations()); err != nil {
		t.Fatal(err)
	}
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
	s := New(Options{Machines: designMachineFunc(func(_ string, req machinecalls.Request) machinecalls.Result {
		during()
		objects := &link.ResolvedObjects{}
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
			reply, err := s.recordMocks(ctx, tx, c, req)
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
		if result, why := send(partScreens(first, 0, 64)); result.GetRevision() != 1 {
			t.Fatal(why)
		}
		last := partScreens(second, 64, 66)
		last.AddToRecord = true
		missing = "mock/screen-3.html"
		if _, why := send(last); why != errMissingPath.Error() || len(saved().Screens) != 64 {
			t.Fatalf("a kept screen left the commit: %q", why)
		}
		missing = ""
		if result, why := send(last); result.GetRevision() != 2 || len(result.ChangedScreens) != 0 {
			t.Fatal(result, why)
		}
		record := saved()
		if len(record.Screens) != 66 || record.Commit != second || record.AddToRecord || len(record.Components) != 1 || len(record.Components[0].ScreenIds) != 66 {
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
		if index, err := readPortable(data, second, "", pages); err != nil || len(index.Mockups.Screens) != 66 {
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

		// The combined record has a limit of its own, and a part beyond it changes nothing.
		for from := 100; from < 100+importlimits.Screens; from += 64 {
			part := partScreens(second, from, from+64)
			part.AddToRecord = true
			_, why := send(part)
			if want := len(record.Screens)+64 > importlimits.Screens; want != (why == errRecordSize.Error()) {
				t.Fatalf("%d screens: %q", len(record.Screens), why)
			} else if want && len(saved().Screens) != len(record.Screens) {
				t.Fatal("a refused part changed the record")
			}
			record = saved()
		}
		return nil
	})
	if err != nil {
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
