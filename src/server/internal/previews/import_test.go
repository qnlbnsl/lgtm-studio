package previews

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/internal/testtime"
	serverlink "github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machinecalls"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest/migrated"
)

// previewSelection imports the interface of one of three applications now.
const previewSelection = `{"cells":[{"component":"web","part":"IMPORT_PART_INTERFACE","timing":"TIMING_NOW"},
 {"component":"admin","part":"IMPORT_PART_INTERFACE","timing":"TIMING_SKIP"},{"component":"docs","part":"IMPORT_PART_INTERFACE","timing":"TIMING_AS_YOU_GO"},
 {"component":"api","part":"IMPORT_PART_TESTS","timing":"TIMING_NOW"}]}`

func TestManagedImportPreview(t *testing.T) {
	t.Parallel()
	t.Run("Connect", func(t *testing.T) {
		t.Parallel()
		testManagedImportPreview(t, newFixture(t))
	})
	t.Run("Personal", func(t *testing.T) {
		t.Parallel()
		testManagedImportPreview(t, personalPreviewFixture(t))
	})
}

func testManagedImportPreview(t *testing.T, f *fixture) {
	f.service.options.ImportSetup = true
	f.apply(func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `ALTER TABLE projects ADD COLUMN import_request_id text DEFAULT 'request';
        ALTER TABLE projects ADD COLUMN machine_id text DEFAULT '`+desk+`';
        ALTER TABLE projects ADD COLUMN import_start_commit text DEFAULT 'head';
        ALTER TABLE projects ADD COLUMN import_extras_inventory text DEFAULT '{"head":"head","components":[{"name":"web","packageManifests":["web/ui/package.json","web/admin/package.json"],"workspaceLockfiles":["pnpm-lock.yaml"]},{"name":"static"}]}';
        ALTER TABLE projects ADD COLUMN import_checked_commit text DEFAULT '';
        ALTER TABLE projects ADD COLUMN import_extras text DEFAULT '`+previewSelection+`';
        ALTER TABLE agents ADD COLUMN project_id text DEFAULT 'p1';
        ALTER TABLE agents ADD COLUMN started_by_agent_id text;
        ALTER TABLE agents ADD COLUMN role text DEFAULT 'lead';
        ALTER TABLE agents ADD COLUMN state text DEFAULT 'working';
        ALTER TABLE agents ADD COLUMN permission_level int DEFAULT 3;
        CREATE TABLE project_stages(project_id text PRIMARY KEY,phase_id text);
        CREATE TABLE teams(id text,project_id text,deleted boolean,sprint_ids text[]);
        CREATE TABLE sprints(id text,project_id text,phase_id text);
        INSERT INTO project_stages VALUES ('p1','define');
        CREATE TABLE import_options(project_id text PRIMARY KEY,setup_policy text,promoted boolean);
        INSERT INTO import_options VALUES ('p1','',false)`)
		return err
	})
	msg := &link.StartImportPreviewRequest{Name: "Catalog", Command: "npm run dev", Port: 3100, Component: "web"}
	call := func(policy, machine, agent string) *link.CallToolResponse {
		t.Helper()
		var reply *link.CallToolResponse
		f.apply(func(ctx context.Context, tx *store.Tx) error {
			if _, err := tx.Exec(ctx, "UPDATE import_options SET setup_policy=$1", policy); err != nil {
				return err
			}
			var err error
			reply, err = f.service.StartImportPreview(ctx, tx, machine, &link.CallToolRequest{AgentId: agent, Tool: &link.CallToolRequest_StartImportPreview{StartImportPreview: msg}})
			return err
		})
		return reply
	}
	for _, policy := range []string{"", "skip", "unknown"} {
		if call(policy, desk, lead).GetRefusal() == nil {
			t.Fatal("Started without permission", policy)
		}
	}
	if call("prepare", laptop, lead).GetRefusal() == nil || call("prepare", desk, "worker").GetRefusal() == nil || len(f.link.sent()) != 0 {
		t.Fatal("Started outside the lead checkout")
	}
	f.service.options.ImportSetup = false
	for _, policy := range []string{"prepare", "manual"} {
		if got := call(policy, desk, lead); got.GetRefusal().GetSentence() != "Managed import previews are not configured." || got.GetRefusal().GetPreviewFailure() != nil {
			t.Fatal("unexpected refusal on an unconfigured server", got)
		}
	}
	if len(f.link.sent()) != 0 || len(f.list(place{projectID: "p1"})) != 0 {
		t.Fatal("unconfigured server created a preview")
	}
	f.service.options.ImportSetup = true
	// The permission covers only the interface cells on Now, so no other application starts.
	for _, component := range []string{"", "admin", "docs", "api", "web/admin", "."} {
		msg.Component = component
		if got := call("prepare", desk, lead).GetRefusal().GetSentence(); !strings.Contains(got, `"web"`) {
			t.Errorf("The launch for the component %q got the refusal %q.", component, got)
		}
	}
	if len(f.link.sent()) != 0 {
		t.Fatal("started an application outside the selection")
	}
	msg.Component = "web"
	first := call("prepare", desk, lead).GetStartImportPreview()
	second := call("prepare", desk, lead).GetStartImportPreview()
	sent := f.link.sent()
	if first.GetState() != "starting" || second.GetPreviewId() != first.GetPreviewId() || len(sent) != 1 {
		t.Fatalf("Unexpected replies %v %v (%d commands)", first, second, len(sent))
	}
	preview := sent[0].command.GetRunPreview()
	checkScope := func(run *link.RunPreview) {
		t.Helper()
		if run.ComponentPath != "web" || !run.PreparePackages || len(run.WorkspaceLockfiles) != 1 || run.WorkspaceLockfiles[0] != "pnpm-lock.yaml" {
			t.Fatalf("lost approved package scope: %v", run)
		}
		if strings.Join(run.PackageManifests, ",") != "web/ui/package.json,web/admin/package.json" {
			t.Error("the launch lost a package", run)
		}
	}
	checkScope(preview)
	if preview.SourceCommit != "head" {
		t.Fatal("the preview names no source commit", preview)
	}
	if !preview.GetPreparePackages() || preview.CheckoutPath != "/work/trees/lead" || sent[0].machineID != desk || preview.Command != msg.Command || preview.GetFolderTarget().GetKind() != link.FolderTargetKind_FOLDER_TARGET_KIND_WORKTREE {
		t.Fatalf("Wrong execution scope: %v", preview)
	}
	check := func(want web.PreviewFailureReason) {
		t.Helper()
		f.apply(func(ctx context.Context, tx *store.Tx) error {
			failure, err := ImportFailure(ctx, tx, "p1")
			if err != nil {
				return err
			}
			if failure.GetReason() != want || want != 0 && (failure.Sentence == "" || failure.Sentence == "The port is in use.") {
				t.Fatalf("unexpected import failure %v", failure)
			}
			other, err := ImportFailure(ctx, tx, "p2")
			if other != nil {
				t.Fatal("cross-project failure", other)
			}
			return err
		})
	}
	f.observe(desk, first.PreviewId, link.PreviewRunState_PREVIEW_RUN_STATE_FAILED, "The port is in use.")
	check(web.PreviewFailureReason_PREVIEW_FAILURE_REASON_PORT_IN_USE)
	if got := f.list(place{projectID: "p1"})[0].GetImportFailure(); got.GetReason() != web.PreviewFailureReason_PREVIEW_FAILURE_REASON_PORT_IN_USE || got.Sentence != "Another process is using preview port 3100." {
		t.Fatalf("wrong Import center reason: %v", got)
	}
	failure := call("prepare", desk, lead).GetStartImportPreview()
	if got := failure.GetPreviewFailure(); got.GetReason() != web.PreviewFailureReason_PREVIEW_FAILURE_REASON_PORT_IN_USE || got.PreviewId != first.PreviewId || got.Sentence != "Another process is using preview port 3100." {
		t.Fatal("launcher lost the Import center reason", failure)
	}
	if failure.GetState() != "failed" || failure.GetDiagnostic() != "The port is in use." || len(f.link.sent()) != 1 {
		t.Fatalf("status lost the diagnostic or restarted the preview: %v", failure)
	}
	msg.RetryFailed = true
	if retry := call("prepare", desk, lead).GetStartImportPreview(); retry.GetState() != "starting" || retry.GetPreviewFailure().GetReason() != web.PreviewFailureReason_PREVIEW_FAILURE_REASON_PORT_IN_USE || len(f.link.sent()) != 2 {
		t.Fatal("explicit retry did not start", retry)
	}
	checkScope(f.link.sent()[1].command.GetRunPreview())
	check(web.PreviewFailureReason_PREVIEW_FAILURE_REASON_PORT_IN_USE)
	f.observe(desk, first.PreviewId, link.PreviewRunState_PREVIEW_RUN_STATE_RUNNING, "")
	check(0)
	msg.Command = "npm run other"
	if call("prepare", desk, lead).GetRefusal() == nil || len(f.link.sent()) != 2 {
		t.Fatal("Overwrote an existing preview")
	}
	msg.Name, msg.Port = "Existing app", 3200
	manual := call("manual", desk, lead).GetStartImportPreview()
	if manual.GetState() != "starting" || len(f.link.sent()) != 3 || f.link.sent()[2].command.GetRunPreview().GetPreparePackages() {
		t.Fatal("manual launch must run without installation", manual)
	}
	f.apply(func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, "UPDATE previews SET state='failed' WHERE id=$1", manual.PreviewId)
		return err
	})
	if _, err := f.service.StartPreview(t.Context(), connect.NewRequest(&web.StartPreviewRequest{Id: manual.PreviewId})); err != nil {
		t.Fatal(err)
	}
	if len(f.link.sent()) != 4 || f.link.sent()[3].command.GetRunPreview().GetPreparePackages() {
		t.Fatal("manual restart requested installation")
	}
	// The owner's restart checks the selection again, and so does the next launch of the lead.
	selection := func(value string) {
		f.apply(func(ctx context.Context, tx *store.Tx) error {
			_, err := tx.Exec(ctx, "UPDATE projects SET import_extras=$1", value)
			return err
		})
	}
	f.apply(func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, "UPDATE previews SET state='failed' WHERE id=$1", manual.PreviewId)
		return err
	})
	for _, value := range []string{"", `{}`, strings.Replace(previewSelection, "TIMING_NOW", "TIMING_SKIP", 1)} {
		selection(value)
		if _, err := f.service.StartPreview(t.Context(), connect.NewRequest(&web.StartPreviewRequest{Id: manual.PreviewId})); connect.CodeOf(err) != connect.CodeFailedPrecondition {
			t.Errorf("With the selection %q, the restart got %v.", value, err)
		}
		if call("prepare", desk, lead).GetRefusal() == nil {
			t.Errorf("With the selection %q, the lead launched the application.", value)
		}
	}
	if len(f.link.sent()) != 4 {
		t.Fatal("started an application without a selection")
	}
	// Another component never takes over the preview of the first one.
	selection(strings.Replace(previewSelection, "TIMING_SKIP", "TIMING_NOW", 1))
	msg.Component = "admin"
	if got := call("manual", desk, lead).GetRefusal().GetSentence(); got != errNameTaken.Error() || len(f.link.sent()) != 4 {
		t.Errorf("Another component of the same preview got %q.", got)
	}
	msg.Component = "web"
	selection(previewSelection)
	// A preview that the owner defines belongs to no cell, so its start installs nothing.
	own, err := f.save(&web.SavePreviewRequest{ProjectId: "p1", Name: "Own", Command: "npm start", Port: 3205})
	if err != nil {
		t.Fatal(err)
	}
	call("prepare", desk, "worker")
	if _, err := f.service.StartPreview(t.Context(), connect.NewRequest(&web.StartPreviewRequest{Id: own.GetId()})); err != nil {
		t.Fatal(err)
	}
	if got := f.link.sent(); len(got) != 5 || got[4].command.GetRunPreview().GetPreparePackages() {
		t.Fatal("the owner's own preview installed packages")
	}
	msg.Name, msg.Port = "Offline", 3210
	f.link.online[desk] = false
	if got := call("manual", desk, lead).GetStartImportPreview(); got.GetState() != "failed" || len(f.link.sent()) != 5 {
		t.Fatal(got)
	}
	check(web.PreviewFailureReason_PREVIEW_FAILURE_REASON_DISCONNECTED)
	f.link.online[desk] = true
	msg.Name, msg.Port = "Replacement", 3211
	replacement := call("manual", desk, lead).GetStartImportPreview()
	check(web.PreviewFailureReason_PREVIEW_FAILURE_REASON_DISCONNECTED)
	f.observe(desk, replacement.PreviewId, link.PreviewRunState_PREVIEW_RUN_STATE_RUNNING, "")
	check(0)

	// The import now covers another commit. The running application still shows the earlier one.
	f.apply(func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, "UPDATE projects SET import_checked_commit='refreshed'")
		return err
	})
	before := len(f.link.sent())
	old := call("manual", desk, lead).GetStartImportPreview()
	sent = f.link.sent()
	if len(sent) != before+1 || sent[before].command.GetStopPreview().GetPreviewId() != replacement.PreviewId || old.GetDiagnostic() == "" {
		t.Fatal("kept an application that runs the earlier source", old)
	}
	f.observe(desk, replacement.PreviewId, link.PreviewRunState_PREVIEW_RUN_STATE_STOPPED, "")
	if next := call("prepare", desk, lead).GetStartImportPreview(); next.GetState() != "starting" || next.PreviewId != replacement.PreviewId {
		t.Fatal(next)
	}
	sent = f.link.sent()
	checkScope(sent[len(sent)-1].command.GetRunPreview())
	if got := sent[len(sent)-1].command.GetRunPreview().GetSourceCommit(); got != "refreshed" {
		t.Fatal("started without the new source commit", got)
	}
	if again := call("prepare", desk, lead).GetStartImportPreview(); again.GetState() != "starting" || len(f.link.sent()) != len(sent) {
		t.Fatal("a status check restarted the preview", again)
	}

	// The owner's restart binds the preview as well.
	f.observe(desk, replacement.PreviewId, link.PreviewRunState_PREVIEW_RUN_STATE_FAILED, "It exited.")
	f.apply(func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, "UPDATE projects SET import_checked_commit='latest'")
		return err
	})
	if _, err := f.service.StartPreview(t.Context(), connect.NewRequest(&web.StartPreviewRequest{Id: replacement.PreviewId})); err != nil {
		t.Fatal(err)
	}
	sent = f.link.sent()
	checkScope(sent[len(sent)-1].command.GetRunPreview())
	if got := sent[len(sent)-1].command.GetRunPreview().GetSourceCommit(); got != "latest" {
		t.Fatal("restarted without the new source commit", got)
	}
	f.apply(func(ctx context.Context, tx *store.Tx) error {
		if err := f.service.settleRun(ctx, tx, serverlink.Settlement{MachineID: desk, Command: sent[len(sent)-1].command, Outcome: serverlink.OutcomeFailed, RunnerTooOld: true}); err != nil {
			return err
		}
		failure, err := ImportFailure(ctx, tx, "p1")
		if !strings.Contains(failure.GetSentence(), "runner on this machine needs an update") {
			t.Errorf("Import center reported %v", failure)
		}
		return err
	})
	selection(strings.ReplaceAll(previewSelection, "web", "static"))
	msg.Name, msg.Port, msg.Component = "Static", 3321, "static"
	if got := call("prepare", desk, lead).GetStartImportPreview(); got.GetState() != "starting" || f.link.sent()[len(sent)].command.GetRunPreview().PreparePackages {
		t.Error("package-free preview requested preparation", got)
	}
	selection(strings.ReplaceAll(previewSelection, "web", "src/client"))
	f.apply(func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE projects SET import_extras_inventory='{"head":"head","components":[{"name":"src/client","packageManifests":["src/client/ui/package.json"],"workspaceLockfiles":["pnpm-lock.yaml"]}]}'`)
		return err
	})
	msg.Name, msg.Port, msg.Component = "Client", 3322, "src/client"
	if got := call("prepare", desk, lead).GetStartImportPreview(); got.GetState() != "starting" {
		t.Fatal(got)
	}
	raw, err := os.ReadFile("../../../contracts/testdata/preview-package.json")
	if err != nil {
		t.Fatal(err)
	}
	expected := new(link.RunPreview)
	if err := protojson.Unmarshal(raw, expected); err != nil {
		t.Fatal(err)
	}
	actual := proto.CloneOf(f.link.sent()[len(sent)+1].command.GetRunPreview())
	actual.PreviewId, actual.CheckoutPath, actual.SourceCommit, actual.Command, actual.Port, actual.FolderTarget = "", "", "", "", 0, nil
	if !proto.Equal(actual, expected) {
		t.Errorf("scope sent to the runner: %v", actual)
	}

	// The runner reports a memory stop as an exit. The requesting agent can
	// read the diagnostic, then retry the same preview and clear the failure.
	id := f.link.sent()[len(sent)+1].command.GetRunPreview().PreviewId
	f.observe(desk, id, link.PreviewRunState_PREVIEW_RUN_STATE_RUNNING, "")
	report := &link.PreviewObserved{PreviewId: id, State: link.PreviewRunState_PREVIEW_RUN_STATE_FAILED,
		FailureReason: web.PreviewFailureReason_PREVIEW_FAILURE_REASON_EXITED,
		Error:         "The preview exceeded its memory limit of 4 GiB."}
	if !serverlink.ValidPreviewObserved(report) {
		t.Fatal(report)
	}
	f.apply(func(ctx context.Context, tx *store.Tx) error {
		return f.service.applyObserved(ctx, tx, desk, &link.Event{Report: &link.Event_PreviewObserved{PreviewObserved: report}})
	})
	msg.RetryFailed = false
	status := call("prepare", desk, lead).GetStartImportPreview()
	if status.GetState() != "failed" || status.GetDiagnostic() != report.Error || status.GetPreviewFailure().GetReason() != report.FailureReason {
		t.Fatal(status)
	}
	msg.RetryFailed = true
	if retry := call("prepare", desk, lead).GetStartImportPreview(); retry.GetPreviewId() != id || retry.GetState() != "starting" {
		t.Fatal(retry)
	}
	f.observe(desk, id, link.PreviewRunState_PREVIEW_RUN_STATE_RUNNING, "")
	check(0)

	// The lead and its checkout still look active when the import ends.
	f.apply(func(ctx context.Context, tx *store.Tx) error {
		return f.service.StopProject(ctx, tx, "p1")
	})
	f.observe(desk, id, link.PreviewRunState_PREVIEW_RUN_STATE_STOPPED, "")
	before = len(f.link.sent())
	for _, change := range []string{"import_end_requested=true", "import_end_requested=false,import_status=3", "import_status=2", "import_status=4"} {
		f.apply(func(ctx context.Context, tx *store.Tx) error {
			_, err := tx.Exec(ctx, "UPDATE projects SET "+change+" WHERE id='p1'")
			return err
		})
		if _, err := f.service.StartPreview(t.Context(), connect.NewRequest(&web.StartPreviewRequest{Id: id})); connect.CodeOf(err) != connect.CodeFailedPrecondition {
			t.Errorf("The manual restart with %s returned %v.", change, err)
		}
		if call("prepare", desk, lead).GetRefusal() == nil || len(f.link.sent()) != before {
			t.Errorf("The import still allowed a launch with %s.", change)
		}
	}
}

// The previews of a project end with its import, its archive or its deletion. The previews of another
// project, and those of an import in progress, keep running.
func TestPreviewsEndWithTheirProject(t *testing.T) {
	t.Parallel()
	t.Run("Connect", func(t *testing.T) {
		t.Parallel()
		testPreviewsEndWithTheirProject(t, newFixture(t))
	})
	t.Run("Personal", func(t *testing.T) {
		t.Parallel()
		testPreviewsEndWithTheirProject(t, personalPreviewFixture(t))
	})
}

func testPreviewsEndWithTheirProject(t *testing.T, f *fixture) {
	exec := func(sql string, args ...any) {
		t.Helper()
		f.apply(func(ctx context.Context, tx *store.Tx) error {
			_, err := tx.Exec(ctx, sql, args...)
			return err
		})
	}
	exec("UPDATE projects SET kind='import'")
	exec("INSERT INTO projects(id,lead_agent_id) VALUES('p2',$1)", lead)
	start := func(id string) error {
		_, err := f.service.StartPreview(t.Context(), connect.NewRequest(&web.StartPreviewRequest{Id: id}))
		return err
	}
	running := func(project, name string) string {
		t.Helper()
		saved, err := f.save(&web.SavePreviewRequest{ProjectId: project, Name: name, Command: "pnpm dev", Port: 5173})
		if err != nil {
			t.Fatal(err)
		}
		if err := start(saved.GetId()); err != nil {
			t.Fatal(err)
		}
		f.observe(desk, saved.GetId(), link.PreviewRunState_PREVIEW_RUN_STATE_RUNNING, "")
		return saved.GetId()
	}
	// stops runs a write and returns the previews that it asked the desk to stop.
	stops := func(write func(context.Context, *store.Tx) error) map[string]bool {
		t.Helper()
		before := len(f.link.sent())
		f.apply(write)
		asked := make(map[string]bool)
		for _, sent := range f.link.sent()[before:] {
			id := sent.command.GetStopPreview().GetPreviewId()
			if sent.machineID != desk || id == "" || asked[id] {
				t.Fatalf("The write sent %v.", sent)
			}
			asked[id] = true
		}
		return asked
	}
	end := func(ctx context.Context, tx *store.Tx) error { return f.service.StopProject(ctx, tx, "p1") }
	reconnect := func(ctx context.Context, tx *store.Tx) error {
		return f.service.streamAdmitted(ctx, tx, serverlink.Admission{MachineID: desk, Ready: true})
	}

	team, own, other := running("p1", "Team"), running("p1", "Own"), running("p2", "Other")
	exec("INSERT INTO import_preview_launches(preview_id,agent_id,checkout,launch_id,sprint_id) VALUES($1,'team','/work/trees/team','launch','sprint')", team)
	if got := stops(reconnect); len(got) != 0 {
		t.Fatalf("A reconnection stopped the previews %v of an import in progress.", got)
	}

	exec("UPDATE projects SET import_status=3 WHERE id='p1'")
	if got := stops(end); len(got) != 2 || !got[team] || !got[own] {
		t.Fatalf("The end of the import stopped %v, want %s and %s.", got, team, own)
	}
	if state, _ := f.state(team); state != web.PreviewState_PREVIEW_STATE_RUNNING {
		t.Fatalf("Before the machine's report the preview is %v.", state)
	}
	// The machine was away and did not take the stop.
	if got := stops(reconnect); len(got) != 1 || !got[team] {
		t.Fatalf("The reconnection stopped %v, want the managed preview %s.", got, team)
	}
	for _, id := range []string{team, own} {
		f.observe(desk, id, link.PreviewRunState_PREVIEW_RUN_STATE_STOPPED, "")
		if state, _ := f.state(id); state != web.PreviewState_PREVIEW_STATE_STOPPED {
			t.Fatalf("After the machine's report the preview is %v.", state)
		}
	}
	// The stop at the end is no failure that a later session of the import has to repair.
	for _, preview := range f.list(place{projectID: "p1"}) {
		if preview.GetImportFailure() != nil {
			t.Fatalf("The ended import shows %v.", preview.GetImportFailure())
		}
	}

	// The owner looks at the result again after the import.
	if err := start(own); err != nil {
		t.Fatal(err)
	}
	if got := stops(reconnect); len(got) != 0 {
		t.Fatalf("A reconnection stopped the previews %v that the owner started.", got)
	}
	for _, change := range []string{"archived=true", "archived=false,deleted=true"} {
		exec("UPDATE projects SET " + change + " WHERE id='p1'")
		if got := stops(end); len(got) != 1 || !got[own] {
			t.Fatalf("The project with %s stopped %v, want %s.", change, got, own)
		}
		if got := stops(reconnect); len(got) != 1 || !got[own] {
			t.Fatalf("The reconnection of the project with %s stopped %v, want %s.", change, got, own)
		}
	}
	f.observe(desk, own, link.PreviewRunState_PREVIEW_RUN_STATE_STOPPED, "")
	wantCode(t, start(own), connect.CodeFailedPrecondition, errNoCheckout.Error())
	if state, _ := f.state(other); state != web.PreviewState_PREVIEW_STATE_RUNNING {
		t.Fatalf("The preview of another project is %v.", state)
	}
}

func TestImportTeamBrowserAccess(t *testing.T) {
	t.Parallel()
	for _, policy := range []string{"prepare", "manual"} {
		t.Run("Connect/"+policy, func(t *testing.T) {
			t.Parallel()
			testImportTeamBrowserAccess(t, newFixture(t), policy)
		})
		t.Run("Personal/"+policy, func(t *testing.T) {
			t.Parallel()
			testImportTeamBrowserAccess(t, personalPreviewFixture(t), policy)
		})
	}
}

func personalPreviewFixture(t *testing.T) *fixture {
	db := migrated.OpenSQLite(t, Migrations())
	return fixtureOnStore(t, db)
}

func setupImportTeam(f *fixture, policy string) {
	f.service.options.ImportSetup = true
	f.apply(func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `ALTER TABLE projects ADD COLUMN import_request_id text DEFAULT 'request';
        ALTER TABLE projects ADD COLUMN machine_id text DEFAULT '`+desk+`';
        ALTER TABLE projects ADD COLUMN import_start_commit text DEFAULT 'head';
        ALTER TABLE projects ADD COLUMN import_extras_inventory text DEFAULT '{"head":"head","components":[{"name":"web","packageManifests":["web/ui/package.json","web/admin/package.json"],"workspaceLockfiles":["pnpm-lock.yaml"]},{"name":"static"}]}';
        ALTER TABLE projects ADD COLUMN import_checked_commit text DEFAULT '';
        ALTER TABLE projects ADD COLUMN import_extras text DEFAULT '`+previewSelection+`';
        ALTER TABLE agents ADD COLUMN project_id text DEFAULT 'p1';
        ALTER TABLE agents ADD COLUMN role text DEFAULT 'lead';
        ALTER TABLE agents ADD COLUMN state text DEFAULT 'working';
        ALTER TABLE agents ADD COLUMN start_id text DEFAULT 'start';
        ALTER TABLE agents ADD COLUMN started_by_agent_id text;
        ALTER TABLE agents ADD COLUMN permission_level int DEFAULT 3;
        CREATE TABLE project_stages(project_id text PRIMARY KEY,phase_id text);
        INSERT INTO project_stages VALUES ('p1','import');
        CREATE TABLE import_options(project_id text PRIMARY KEY,setup_policy text,promoted boolean);
        INSERT INTO import_options VALUES ('p1','',false);
        CREATE TABLE teams(id text,project_id text,deleted boolean,sprint_ids text[]);
        INSERT INTO teams VALUES('team','p1',false,ARRAY['sprint']);
        CREATE TABLE sprints(id text,project_id text,phase_id text);
        INSERT INTO sprints VALUES('sprint','p1','verify');
        CREATE TABLE tasks(id text,sprint_id text,holder_agent_id text,state text,last_event_number int,project_id text,kind int,read_only_boundary boolean);
        INSERT INTO tasks VALUES('work','sprint','builder','claimed',1,'p1',1,false);
        CREATE TABLE import_candidate_reviews(project_id text,manifest text,problem text,verdict text);
        INSERT INTO import_candidate_reviews VALUES ('p1','candidate','','');
        CREATE TABLE import_review_workers(worker_id text,project_id text,manifest text,assignment_id text,area text,answer text);
        INSERT INTO import_review_workers VALUES ('review','p1','candidate','one','interface',NULL),('unrelated','p1','stale','two','integration',NULL);
        INSERT INTO agents(id,machine_id,role,started_by_agent_id,branch,worktree_path) VALUES
        ('team','`+desk+`','team_lead','`+lead+`','lgtm/team','/work/trees/team'),
        ('builder','`+desk+`','builder','team',NULL,NULL),
        ('review','`+desk+`','reviewer','`+lead+`',NULL,NULL),
        ('unrelated','`+desk+`','reviewer','`+lead+`',NULL,NULL)`)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, "UPDATE import_options SET setup_policy=$1", policy)
		return err
	})
}

func testImportTeamBrowserAccess(t *testing.T, f *fixture, policy string) {
	setupImportTeam(f, policy)
	name, port := "Demo", uint32(3100)
	start := func(agent string) *link.StartImportPreviewResult {
		t.Helper()
		var result *link.StartImportPreviewResult
		f.apply(func(ctx context.Context, tx *store.Tx) error {
			reply, err := f.service.StartImportPreview(ctx, tx, desk, &link.CallToolRequest{AgentId: agent, Tool: &link.CallToolRequest_StartImportPreview{StartImportPreview: &link.StartImportPreviewRequest{Name: name, Command: "npm run dev", Port: port, Component: "web"}}})
			result = reply.GetStartImportPreview()
			return err
		})
		return result
	}
	if start("builder") != nil || start("review") != nil {
		t.Fatal("worker launched a command")
	}
	id := start("team").GetPreviewId()
	if id == "" || start(lead) != nil || f.link.sent()[0].command.GetRunPreview().CheckoutPath != "/work/trees/team" {
		t.Fatal("wrong preview scope")
	}
	if f.link.sent()[0].command.GetRunPreview().GetPreparePackages() != (policy == "prepare") {
		t.Fatal("team launch did not honor the preparation choice", policy)
	}
	var pending Launch
	f.apply(func(ctx context.Context, tx *store.Tx) error {
		var err error
		pending, err = ImportLaunch(ctx, tx, id, "builder")
		if !errors.Is(err, ErrImportStarting) || pending.ID == "" {
			t.Fatal("startup state not visible to authorized caller", err)
		}
		if _, err = ImportLaunch(ctx, tx, id, "unrelated"); err == nil || errors.Is(err, ErrImportStarting) {
			t.Fatal("startup state exposed to another team")
		}
		return nil
	})
	// An intermediate read of a still-starting preview must survive the
	// store's error sanitization and keep waiting until cancellation.
	waitCtx, cancel := context.WithTimeout(t.Context(), testtime.Prompt(t, 550*time.Millisecond))
	defer cancel()
	if err := WaitImportLaunch(waitCtx, f.db, id, "builder", pending); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal("startup wait ended before the next status", err)
	}
	f.apply(func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, "UPDATE previews SET state='failed' WHERE id=$1", id); err != nil {
			return err
		}
		const exited = web.PreviewFailureReason_PREVIEW_FAILURE_REASON_EXITED
		if _, err := tx.Exec(ctx, "UPDATE import_preview_launches SET failure_reason=$1 WHERE preview_id=$2", int32(exited), id); err != nil {
			return err
		}
		if _, err := ImportLaunch(ctx, tx, id, "builder"); !errors.Is(err, pgx.ErrNoRows) {
			t.Fatal("failed launch granted browser access", err)
		}
		stale := pending
		stale.ID = "previous"
		for _, tc := range []struct {
			agent    string
			expected *Launch
			want     web.PreviewFailureReason
		}{
			{"builder", &pending, exited}, {lead, nil, exited}, {"unrelated", nil, 0}, {"builder", &stale, 0},
		} {
			failure, err := FailedImportLaunch(ctx, tx, id, tc.agent, tc.expected)
			if err != nil || failure.GetReason() != tc.want {
				t.Fatal("failure visibility", tc.agent, failure, err)
			}
		}
		if _, err := tx.Exec(ctx, "UPDATE import_preview_launches SET failure_reason=0 WHERE preview_id=$1", id); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "UPDATE previews SET state='running' WHERE id=$1", id); err != nil {
			return err
		}
		for _, agent := range []string{"team", "builder", "review", lead} {
			launch, err := ImportLaunch(ctx, tx, id, agent)
			if err != nil || launch.ID == "" {
				t.Fatalf("%s: %v", agent, err)
			}
		}
		if _, err := ImportLaunch(ctx, tx, id, "unrelated"); !errors.Is(err, pgx.ErrNoRows) {
			t.Fatal("stale review access", err)
		}
		original, err := ImportLaunch(ctx, tx, id, "review")
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "UPDATE import_review_workers SET assignment_id='replacement',area='integration' WHERE worker_id='review'"); err != nil {
			return err
		}
		if replacement, err := ImportLaunch(ctx, tx, id, "review"); err != nil || replacement.Assignment == original.Assignment {
			t.Fatal("new assignment did not get its own preview session", replacement, err)
		}
		for _, change := range []string{
			"UPDATE import_review_workers SET area='guide' WHERE worker_id='review'",
			"UPDATE import_review_workers SET area='integration',answer='done' WHERE worker_id='review'",
			"UPDATE import_review_workers SET answer=NULL; UPDATE import_candidate_reviews SET verdict='approved'",
		} {
			if _, err := tx.Exec(ctx, change); err != nil {
				return err
			}
			if _, err := ImportLaunch(ctx, tx, id, "review"); !errors.Is(err, pgx.ErrNoRows) {
				t.Fatal("inactive review access", change, err)
			}
		}
		return nil
	})

	if err := WaitImportLaunch(t.Context(), f.db, id, "builder", pending); err != nil {
		t.Fatal("failed to observe ready event", err)
	}
	var active Launch
	f.apply(func(ctx context.Context, tx *store.Tx) error {
		var err error
		active, err = ImportLaunch(ctx, tx, id, "builder")
		return err
	})
	f.apply(func(ctx context.Context, tx *store.Tx) error {
		const broken = web.PreviewFailureReason_PREVIEW_FAILURE_REASON_SCRIPT
		stale := active
		stale.ID = "stale"
		if _, err := RecordImportPage(ctx, tx, id, "builder", stale, broken); !errors.Is(err, pgx.ErrNoRows) {
			t.Fatal("stale observation accepted", err)
		}
		const outage = web.PreviewFailureReason_PREVIEW_FAILURE_REASON_BROWSER
		for _, tc := range []struct {
			reason, stored web.PreviewFailureReason
		}{{broken, broken}, {outage, broken}, {0, 0}, {outage, 0}} {
			issue, err := RecordImportPage(ctx, tx, id, "builder", active, tc.reason)
			if err != nil {
				return err
			}
			if issue.GetReason() != tc.reason {
				t.Fatal("page gate", tc, issue)
			}
			issue, err = ImportFailure(ctx, tx, "p1")
			if err != nil {
				return err
			}
			if issue.GetReason() != tc.stored || tc.stored != 0 && issue.GetSprintId() != "sprint" {
				t.Fatal("lead gate", tc, issue)
			}
		}
		return nil
	})
	calls := 0
	f.link.answer = func(req machinecalls.Request) (machinecalls.Result, error) {
		calls++
		exchange := req.Call.GetHttpExchange()
		if exchange.GetPreviewId() != id || exchange.GetTarget() != "/main.js?module" || exchange.GetMethod() != "GET" {
			t.Fatal("wrong preview", exchange)
		}
		return machinecalls.Result{Reply: &link.CallReply{Result: &link.CallReply_HttpExchange{HttpExchange: &link.HttpResponseHead{Status: 200}}}, Data: []byte("ready")}, nil
	}
	page := f.service.ImportPage(id, active.ID, "builder", active.Assignment)
	fetch := func(method string) int {
		rec := httptest.NewRecorder()
		page.ServeHTTP(rec, httptest.NewRequest(method, "/main.js?module", nil))
		return rec.Code
	}
	if fetch(http.MethodGet) != 200 || fetch(http.MethodPost) == 200 || calls != 1 {
		t.Fatal("expected exactly one authorized read")
	}
	f.apply(func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, "UPDATE tasks SET last_event_number=2")
		return err
	})
	if err := WaitImportLaunch(t.Context(), f.db, id, "builder", pending); err == nil {
		t.Fatal("stale assignment survived startup")
	}
	if fetch(http.MethodGet) == 200 || calls != 1 {
		t.Fatal("stale assignment still reached the runner")
	}
	f.apply(func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, "UPDATE tasks SET state='done'"); err != nil {
			return err
		}
		if _, err := ImportLaunch(ctx, tx, id, "builder"); err == nil {
			t.Fatal("released claim retained browser access")
		}
		rec, err := readRecord(ctx, tx, id, true)
		if err != nil {
			return err
		}
		if path, got, err := f.service.restartCheckout(ctx, tx, rec); err != nil || got.Folder != "web" || got.Prepare != (policy == "prepare") || path != "/work/trees/team" {
			t.Fatalf("managed checkout: %q %v %v", path, got, err)
		}
		_, err = tx.Exec(ctx, `INSERT INTO agents(id,machine_id,role,started_by_agent_id,branch,worktree_path)
 SELECT 'replacement',machine_id,role,started_by_agent_id,branch,worktree_path FROM agents WHERE id='team';
 INSERT INTO teams VALUES('replacement','p1',false,ARRAY['sprint'])`)
		return err
	})
	if start("replacement") != nil {
		t.Fatal("took over from a living team")
	}
	f.apply(func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, "UPDATE agents SET state='stopped' WHERE id='team'")
		return err
	})
	if start("replacement").GetPreviewId() != id {
		t.Fatal("replacement lost the same assignment preview")
	}
	f.apply(func(ctx context.Context, tx *store.Tx) error {
		if _, err := ImportLaunch(ctx, tx, id, "replacement"); err != nil {
			t.Fatal(err)
		}
		_, err := tx.Exec(ctx, `UPDATE sprints SET phase_id='done';
 INSERT INTO sprints VALUES('other','p1','execute');
 INSERT INTO teams VALUES ('other-team','p1',false,ARRAY['other'])`)
		return err
	})
	want := web.PreviewFailureReason_PREVIEW_FAILURE_REASON_STOPPED
	if policy == "manual" {
		f.observe(desk, id, link.PreviewRunState_PREVIEW_RUN_STATE_FAILED, "The port is in use.")
		want = web.PreviewFailureReason_PREVIEW_FAILURE_REASON_PORT_IN_USE
	} else {
		f.observe(desk, id, link.PreviewRunState_PREVIEW_RUN_STATE_STOPPED, "")
	}
	f.apply(func(ctx context.Context, tx *store.Tx) error {
		if failure, err := ImportFailure(ctx, tx, "p1"); err != nil || failure != nil {
			t.Fatal("finished sprint paused the import", failure, err)
		}
		if _, err := tx.Exec(ctx, `UPDATE sprints SET phase_id='collect' WHERE id='sprint';
 UPDATE agents SET state='stopped' WHERE id='replacement';
 INSERT INTO agents(id,machine_id,role,started_by_agent_id,branch,worktree_path)
 SELECT 'new-team',machine_id,role,started_by_agent_id,'lgtm/new','/work/trees/new' FROM agents WHERE id='team';
 INSERT INTO teams VALUES('new-team','p1',false,ARRAY['sprint'])`); err != nil {
			return err
		}
		if failure, err := AssignmentFailure(ctx, tx, "p1", "other-team"); err != nil || failure != nil {
			t.Fatal("unrelated team blocked", failure, err)
		}
		if failure, err := AssignmentFailure(ctx, tx, "p1", "new-team"); err != nil || failure.GetReason() != want {
			t.Fatal("reopened sprint lost its blocker", failure, err)
		}
		return nil
	})
	if start("new-team") != nil {
		t.Fatal("transferred a launch across worktrees")
	}
	name, port = "Reopened", 3101
	next := start("new-team").GetPreviewId()
	if next == "" {
		t.Fatal("replacement could not launch a fresh preview")
	}
	f.apply(func(ctx context.Context, tx *store.Tx) error {
		if failure, err := ImportFailure(ctx, tx, "p1"); err != nil || failure.GetPreviewId() != id {
			t.Fatal("queued replacement cleared the failure", failure, err)
		}
		return nil
	})
	f.observe(desk, next, link.PreviewRunState_PREVIEW_RUN_STATE_RUNNING, "")
	f.apply(func(ctx context.Context, tx *store.Tx) error {
		if failure, err := ImportFailure(ctx, tx, "p1"); err != nil || failure != nil {
			t.Fatal("healthy replacement left the sprint blocked", failure, err)
		}
		// The old process can outlive its lead. A broken page on that
		// launch must also be recoverable by a replacement team.
		launch, err := ImportLaunch(ctx, tx, next, "new-team")
		if err != nil {
			return err
		}
		if _, err := RecordImportPage(ctx, tx, next, "new-team", launch, web.PreviewFailureReason_PREVIEW_FAILURE_REASON_DOCUMENT); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `UPDATE agents SET state='stopped' WHERE id='new-team';
 UPDATE agents SET state='working' WHERE id='team'`)
		return err
	})
	name, port = "Recovered", 3102
	recovered := start("team").GetPreviewId()
	opened, err := f.service.OpenPreview(t.Context(), connect.NewRequest(&web.OpenPreviewRequest{Id: next}))
	if err != nil {
		t.Fatal(err)
	}
	f.observe(desk, recovered, link.PreviewRunState_PREVIEW_RUN_STATE_RUNNING, "")
	// The old failure is superseded. No stop was sent for its running site.
	if _, err := f.service.OpenPreview(t.Context(), connect.NewRequest(&web.OpenPreviewRequest{Id: next, FrameId: opened.Msg.Frame.Id})); err != nil {
		t.Fatal("failure replacement closed the existing viewer", err)
	}
	again, err := f.service.OpenPreview(t.Context(), connect.NewRequest(&web.OpenPreviewRequest{Id: next}))
	if err != nil {
		t.Fatal("failed to open a still running site", err)
	}
	f.display.Release(again.Msg.Frame.Id)
	f.display.Release(opened.Msg.Frame.Id)
	f.apply(func(ctx context.Context, tx *store.Tx) error {
		if failure, err := ImportFailure(ctx, tx, "p1"); err != nil || failure != nil {
			t.Fatal("former team's page failure blocked a healthy replacement", failure, err)
		}
		if _, err := tx.Exec(ctx, "UPDATE import_options SET setup_policy='skip'"); err != nil {
			return err
		}
		if _, err := ImportLaunch(ctx, tx, recovered, "team"); err == nil {
			t.Fatal("policy change did not revoke access")
		}
		return nil
	})
}
