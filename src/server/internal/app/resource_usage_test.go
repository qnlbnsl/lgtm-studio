package app

import (
	"strings"
	"testing"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// Retry a request after a later change. Returning success must not restore
// an old setting, and reusing the key for another scope must fail.
func TestResourceUsageDuringImport(t *testing.T) {
	t.Parallel()
	wholeServers(t, func(t *testing.T, w wholeServer) {
		i := startWholeImport(t, w)
		i.mapped()
		id := i.machine.ID
		set := func(machine, project, level, key string, want connect.Code) {
			t.Helper()
			_, err := w.machines.SetResourceUsage(t.Context(), projectRequest(&web.SetResourceUsageRequest{
				Id: machine, ProjectId: project, Level: level,
			}, key))
			if want == 0 && err != nil || want != 0 && connect.CodeOf(err) != want {
				t.Fatalf("set %q on machine %q, project %q with key %q: got %v, want %v", level, machine, project, key, err, want)
			}
		}
		machineLevel := func(want string) {
			t.Helper()
			var got string
			i.read("SELECT resource_usage FROM machines WHERE id=$1", []any{id}, &got)
			if got != want {
				t.Fatalf("machine has %q, want %q", got, want)
			}
		}

		// The machine defaults to Balanced. A project cannot bypass Extras.
		machineLevel("balanced")
		set(id, "", "", i.key(), connect.CodeInvalidArgument)
		set(id, "", "unlimited", i.key(), connect.CodeInvalidArgument)
		set(id, i.project, "low", i.key(), connect.CodeInvalidArgument)
		set("unknown", "", "low", i.key(), connect.CodeNotFound)
		machineLevel("balanced")
		i.products()
		saved := i.extras(web.ImportExtraChoice_TIMING_NOW, false)
		projectLevel := func(want string) {
			t.Helper()
			var raw string
			i.read("SELECT import_extras FROM projects WHERE id=$1", []any{i.project}, &raw)
			got := new(web.ImportExtras)
			sqliteCheck(t, protojson.Unmarshal([]byte(raw), got))
			expected := proto.CloneOf(saved)
			expected.ResourceUsage = want
			if !proto.Equal(got, expected) {
				t.Fatalf("wanted the same import choices with budget %q, got %v", want, got)
			}
		}
		set(id, i.project, "high", i.key(), connect.CodeInvalidArgument)
		set(id, i.project, "unknown", i.key(), connect.CodeInvalidArgument)
		set(id, "unknown", "low", i.key(), connect.CodeInvalidArgument)
		projectLevel("")
		machineKey := i.key()
		set(id, "", "high", machineKey, 0)
		set(id, "", "maximum", i.key(), 0)
		set(id, "", "high", machineKey, 0)
		set(id, i.project, "high", machineKey, connect.CodeAlreadyExists)
		machineLevel("maximum")
		projectLevel("")
		importKey := i.key()
		set(id, i.project, "high", importKey, 0)
		projectLevel("high")
		paused, err := w.web.PauseProject(t.Context(), projectRequest(&web.PauseProjectRequest{ProjectId: i.project}, i.key()))
		sqliteCheck(t, err)
		if paused.Msg.Pause == nil {
			t.Fatal("project was not paused")
		}
		set(id, i.project, "low", i.key(), 0)
		set(id, i.project, "high", importKey, 0)
		set(id, i.project, "balanced", importKey, connect.CodeAlreadyExists)
		projectLevel("low")
		machineLevel("maximum")
		set(id, "", "balanced", i.key(), 0)
		set(id, i.project, "maximum", i.key(), connect.CodeInvalidArgument)
		projectLevel("low")
		set(id, i.project, "", i.key(), 0)
		projectLevel("")
		i.write("UPDATE projects SET import_end_requested=true WHERE id=$1", i.project)
		set(id, i.project, "low", i.key(), connect.CodeInvalidArgument)
		projectLevel("")
		machineLevel("balanced")
	})
}

// The runner offers three places on six processors. Low allows two.
// A lower cap affects new starts immediately and does not evict active work.
func TestResourceUsageControlsNewStarts(t *testing.T) {
	t.Parallel()
	wholeServers(t, func(t *testing.T, w wholeServer) {
		i := startWholeImport(t, w)
		i.checkouts.site = &importSite{}
		team, tasks := i.pages(3)
		set := func(level string) {
			t.Helper()
			_, err := w.machines.SetResourceUsage(t.Context(), projectRequest(&web.SetResourceUsageRequest{
				Id: i.machine.ID, ProjectId: i.project, Level: level,
			}, i.key()))
			sqliteCheck(t, err)
		}
		for _, task := range tasks[:2] {
			if builder, reason := i.begin(team, buildTask(task)); builder == nil {
				t.Fatalf("builder unexpectedly held: %s", reason)
			}
		}
		set("low")
		if third, reason := i.begin(team, buildTask(tasks[2])); third != nil || !strings.Contains(reason, "resource budget") || i.working() != 2 {
			t.Fatalf("expected two active builders and one waiting on the import budget, got %d active and %q", i.working(), reason)
		}
		set("")
		i.arrives()
		if n := i.working(); n != 3 {
			t.Fatalf("inheriting Balanced did not release the third start: %d active", n)
		}
	})
}

func TestResourceUsageFollowsWorkerMachine(t *testing.T) {
	t.Parallel()
	wholeServers(t, func(t *testing.T, w wholeServer) {
		i := startWholeImport(t, w)
		i.mapped()
		i.products()
		host := i.machine.ID
		_, err := w.machines.RenameRunner(t.Context(), projectRequest(&web.RenameRunnerRequest{Id: host, Name: "Import host"}, i.key()))
		sqliteCheck(t, err)
		target := w.enroll(t).ID
		change := func(machine, project, level string) error {
			_, err := w.machines.SetResourceUsage(t.Context(), projectRequest(&web.SetResourceUsageRequest{Id: machine, ProjectId: project, Level: level}, i.key()))
			return err
		}
		sqliteCheck(t, change(host, "", "low"))
		sqliteCheck(t, change(target, "", "maximum"))
		_, err = w.web.SetProjectSettings(t.Context(), projectRequest(&web.SetProjectSettingsRequest{
			ProjectId: i.project, Settings: &web.ProjectSettings{NewAgentsRunnerId: &target},
		}, i.key()))
		sqliteCheck(t, err)
		i.resourceUsage = "high"
		i.extras(web.ImportExtraChoice_TIMING_NOW, false)
		if err := change(host, i.project, "low"); connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Fatalf("accepted stale host for import: %v", err)
		}
		sqliteCheck(t, change(target, i.project, "balanced"))
		sqliteCheck(t, change(target, "", "balanced"))
		if err := change(target, i.project, "high"); connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Fatalf("accepted a higher budget on the worker machine: %v", err)
		}
	})
}
