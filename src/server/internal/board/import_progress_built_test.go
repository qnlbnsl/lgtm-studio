package board

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"google.golang.org/protobuf/proto"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

func TestProgressBuiltInterface(t *testing.T) {
	t.Parallel()
	t.Run("SQLite", func(t *testing.T) { testProgressBuiltInterface(t, personalWorkflow(t)) })
	t.Run("PostgreSQL", func(t *testing.T) { testProgressBuiltInterface(t, newFixture(t)) })
}

// The numbers of issue 2718: every component state is captured and none passed its checks, and the
// pages of the website and the desktop program are built without a capture.
func testProgressBuiltInterface(t *testing.T, f *fixture) {
	kit := f.plan(lead, "Components").SprintId
	website := f.plan(lead, "Website").SprintId
	desktop := f.plan(lead, "Desktop").SprintId
	f.write("measure the built interface", func(ctx context.Context, tx *store.Tx) error {
		exec := func(sql string, args ...any) {
			t.Helper()
			if _, err := tx.Exec(ctx, sql, args...); err != nil {
				t.Fatal(sql, err)
			}
		}
		exec(`CREATE TABLE requests(id text,project_id text,open boolean,outcome smallint,body bytea,answer bytea);
 CREATE TABLE import_choices(project_id text,kind text,request_id text);
 CREATE TABLE mockup_revisions(scope text,revision bigint,record bytea);
 CREATE TABLE design_file_revisions(repository_id text,revision integer,record bytea,content_digest bytea,design_path text);
 INSERT INTO import_options(project_id,setup_policy) VALUES('p1','manual');
 UPDATE projects SET import_extras='{"cells":[{"component":"src/client","part":"IMPORT_PART_INTERFACE","timing":1},
 {"component":"src/later","part":"IMPORT_PART_INTERFACE","timing":2}]}' WHERE id='p1';` + progressItems)
		for i := range 64 {
			exec(`INSERT INTO ui_items(repository_id,cell,item_key,source_path,component_name,design_path,node_id,snapshot,capture,checked,placement_ok,interaction_ok,visual_ok,route)
 VALUES('r1','src/client',$1,$2,$3,'design.fig',$1,'snapshot',$4,$5,false,true,true,'')`, fmt.Sprintf("state-%d", i), fmt.Sprintf("src/client/part-%d.tsx", i%17), fmt.Sprintf("Part%d", i%17), []byte("capture"), i < 24)
		}
		screens := func(prefix string, count int) string {
			var ids []string
			for i := range count {
				ids = append(ids, fmt.Sprintf("%s-%d", prefix, i))
			}
			return strings.Join(ids, ",")
		}
		inventory := func(sprint, ids string) {
			exec("UPDATE sprints SET goal=$2 WHERE id=$1", sprint, "- [screens:1] Import the screens.")
			exec("INSERT INTO sprint_outputs(sprint_id,number,phase_id,text,by_owner) VALUES($1,1,'inventory',$2,false)", sprint, "Screens: "+ids+"\nScreen path: "+ids+" = src/client")
		}
		inventory(website, screens("page", 42))
		inventory(desktop, screens("window", 3))
		exec("UPDATE sprints SET goal=$2 WHERE id=$1", kit, "- [components:standalone] Each component has a demo.")
		exec("INSERT INTO sprint_outputs(sprint_id,number,phase_id,text,by_owner) VALUES($1,1,'inventory',$2,false)", kit, "Screens: none\nComponents: part-3, part-4")
		tasks := func(sprint string, kind web.TaskKind, state string, first, count int) {
			for i := range count {
				exec(`INSERT INTO tasks(id,project_id,sprint_id,number,title,brief,kind,files,depends_on,done_when,complexity,state,added_by_owner)
 VALUES($1,'p1',$2,$3,'Settings pages','Work.',$4,$6,$6,'',1,$5,false)`, fmt.Sprintf("%s-%d", sprint, first+i), sprint, first+i, int32(kind), state, []string{})
			}
		}
		const work, review = web.TaskKind_TASK_KIND_BUILD, web.TaskKind_TASK_KIND_REVIEW
		tasks(kit, work, stateDone, 1, 13)
		tasks(kit, review, stateDone, 14, 13)
		tasks(kit, review, stateQueued, 27, 1)
		tasks(website, work, stateDone, 1, 18)
		tasks(website, work, stateQueued, 19, 3)
		tasks(website, review, stateDone, 22, 17)
		tasks(website, review, stateQueued, 39, 3)
		tasks(website, work, stateDropped, 42, 2)
		tasks(desktop, work, stateDone, 1, 9)
		tasks(desktop, review, stateDone, 10, 9)
		tasks(desktop, review, stateQueued, 19, 1)

		read := func() *web.GetImportProgressResponse {
			t.Helper()
			out := new(web.GetImportProgressResponse)
			if err := importProgress(ctx, tx, "p1", out); err != nil {
				t.Fatal(err)
			}
			return out
		}
		out := read()
		var components, captured, unknown int
		for _, part := range out.Parts {
			switch {
			case part.ComponentId != "":
				components += int(part.ComponentsBuilt.GetCount())
				captured += int(part.ComponentsRecorded.GetCount())
			case part.ScreensBuilt == nil || part.ScreensBuilt.TotalKnown || part.ScreensBuilt.Count != 0:
				t.Fatal("a screen without any record must stay unknown", part)
			default:
				unknown++
			}
		}
		if components != 64 || captured != 64 || unknown != 45 || out.ComponentsVerified.Count != 0 || out.ScreensRecorded.Count != 0 {
			t.Fatal(components, captured, unknown, out.ComponentsVerified, out.ScreensRecorded)
		}
		// Every assignment stays named, so that the first step on the website never loses its finished tasks.
		// The reviews and the dropped tasks build nothing, and the components have their own record.
		assignments := func(moment string, out *web.GetImportProgressResponse) {
			t.Helper()
			want := &web.GetImportProgressResponse{BuildWork: []*web.ImportBuildWork{
				{SprintId: kit, Component: "src/client"},
				{SprintId: website, Component: "src/client", Tasks: measure(18, 21, true)},
				{SprintId: desktop, Component: "src/client", Tasks: measure(9, 9, true)},
			}}
			if got := (&web.GetImportProgressResponse{BuildWork: out.BuildWork}); !proto.Equal(got, want) {
				t.Error(moment, "got", got, "want", want)
			}
		}
		assignments("before any page is recorded", out)

		// A sample page in the mockup record proves its own screen, and a demo proves its component.
		record, err := proto.Marshal(&link.RecordMocksRequest{
			Screens:    []*link.MockScreenRecord{{Id: "window-0", Path: "design/window-0.html"}, {Id: "window-1"}},
			Components: []*link.MockComponentRecord{{Id: "part-3", SourcePath: "src/client/part-3.tsx", DemoPath: "design/part-3.html"}, {Id: "part-4", SourcePath: "src/client/part-4.tsx"}},
		})
		if err != nil {
			return err
		}
		exec("INSERT INTO mockup_revisions VALUES('project:p1',1,$1)", record)
		exec("UPDATE ui_items SET capture=NULL,node_id='' WHERE item_key IN ('state-3','state-4')")
		built := map[string]*web.ImportMeasure{}
		for _, part := range read().Parts {
			built[part.ScreenId+part.ComponentId] = part.ScreensBuilt
			if part.ComponentId != "" {
				built[part.ComponentId] = part.ComponentsBuilt
			}
		}
		for id, want := range map[string]*web.ImportMeasure{
			"window-0": measure(1, 1, true), "window-1": measure(0, 1, false),
			"state-3": measure(1, 1, true), "state-4": measure(0, 1, true), "state-5": measure(1, 1, true),
		} {
			if !proto.Equal(built[id], want) {
				t.Errorf("%s is built %v, want %v", id, built[id], want)
			}
		}

		// The pages arrive one by one, first those of the finished desktop sprint and then all others.
		pages := new(link.RecordMocksRequest)
		for i, id := range strings.Split(screens("window", 3)+","+screens("page", 42), ",") {
			pages.Screens = append(pages.Screens, &link.MockScreenRecord{Id: id, Path: "design/" + id + ".html"})
			if i > 3 && i < 44 {
				continue
			}
			if record, err = proto.Marshal(pages); err != nil {
				return err
			}
			exec("UPDATE mockup_revisions SET record=$1", record)
			out := read()
			var count int
			for _, part := range out.Parts {
				count += int(part.ScreensBuilt.GetCount())
			}
			if count != i+1 {
				t.Error("built", count, "screens after page", i+1)
			}
			assignments("after "+id, out)
		}
		return nil
	})
}
