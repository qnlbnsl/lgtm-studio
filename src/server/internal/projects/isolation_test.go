package projects_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// setMachineIsolation stores a probe of the fixture's machine, or removes it for nil.
func (f *createProjectFixture) setMachineIsolation(t *testing.T, isolation *linkv1.Isolation) {
	t.Helper()
	if isolation == nil {
		execProjectMigrationSQL(t, f.observer, "UPDATE machines SET isolation = NULL, isolation_at = NULL WHERE id = $1", f.machine)
		return
	}
	if err := f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		return f.registry.ApplyIsolation(ctx, tx, f.machine, isolation, time.Now())
	}); err != nil {
		t.Fatal("The fixture could not store the machine's isolation.")
	}
}

// TestCreateProjectNeedsIsolation checks rule 38 of part 12: a machine whose last reported
// isolation is absent or not "Works" gets failed_precondition, names the machine, and nothing is
// written. A machine whose probe works gets its project.
func TestCreateProjectNeedsIsolation(t *testing.T) {
	t.Parallel()
	base := newOperationFixture(t)
	base.approve(t)
	f := newCreateProjectFixture(t, base)
	f.applyLimit(t, f.machine, 4)
	s := f.projectService(t, f.db, f.commands)
	repo := seedSprintFiveRepository(t, f.observer)
	f.addFolder(t, f.machine, repo, "/work/isolation", nil)
	msg := createProjectRequest(f.machine, repo)

	for _, tc := range []struct {
		name      string
		isolation *linkv1.Isolation
	}{
		{"Absent", nil},
		{"Missing", &linkv1.Isolation{Kind: linkv1.IsolationKind_ISOLATION_KIND_BUBBLEWRAP, State: linkv1.IsolationState_ISOLATION_STATE_MISSING}},
		{"Refused", &linkv1.Isolation{Kind: linkv1.IsolationKind_ISOLATION_KIND_SEATBELT, State: linkv1.IsolationState_ISOLATION_STATE_REFUSED}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Serial. The cases share the project fixture and its database.
			f.setMachineIsolation(t, tc.isolation)
			before := f.snapshot(t)
			requireOperationRefusal(t, runCreateProject(t.Context(), s, msg, "isolation-"+tc.name),
				connect.CodeFailedPrecondition, "Isolation unavailable on Operation fixture")
			f.requireUnchanged(t, before)
		})
	}
	f.setMachineIsolation(t, &linkv1.Isolation{Kind: linkv1.IsolationKind_ISOLATION_KIND_BUBBLEWRAP,
		State: linkv1.IsolationState_ISOLATION_STATE_WORKS, Version: new("0.11.0")})
	requireCreatedProject(t, runCreateProject(t.Context(), s, msg, "isolation-works"))
}

func TestCreateProjectChecksCodexIsolationBeforeSaving(t *testing.T) {
	t.Parallel()
	base := newOperationFixture(t)
	base.approve(t)
	f := newCreateProjectFixture(t, base)
	f.applyLimit(t, f.machine, 4)
	s := f.projectService(t, f.db, f.commands)
	repo := seedSprintFiveRepository(t, f.observer)
	folder := f.addFolder(t, f.machine, repo, "/work/isolation", nil)
	msg := createProjectRequest(f.machine, repo)
	msg.Harness = "codex"
	msg.PermissionLevel = new(webv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY)
	probe := &linkv1.Isolation{Kind: linkv1.IsolationKind_ISOLATION_KIND_SEATBELT,
		State: linkv1.IsolationState_ISOLATION_STATE_WORKS}
	f.setMachineIsolation(t, probe)
	before := f.snapshot(t)
	requireOperationRefusal(t, runCreateProject(t.Context(), s, msg, "codex-refused"), connect.CodeFailedPrecondition,
		"Isolation unavailable on Operation fixture. Studio could not verify that Codex can run at this permission level. If Codex is still installing, retry after setup finishes. Otherwise, choose another machine.")
	f.requireUnchanged(t, before)
	probe.CodexExternalSandbox = true
	f.setMachineIsolation(t, probe)
	reply := requireCreatedProject(t, runCreateProject(t.Context(), s, msg, "codex-external"))
	f.requireCommit(t, before, reply, msg, "codex-external", createName, folder)

	probe.CodexExternalSandbox = false
	probe.NestedHarnesses = []string{"codex"}
	f.setMachineIsolation(t, probe)
	requireCreatedProject(t, runCreateProject(t.Context(), s, msg, "codex-nested"))
}

// TestProjectReadOnlyFolders checks rules 51a, 51b and 51d of part 12: the owner saves a project's
// read-only folders through UpdateProject, the project shows them cleaned and without repeats, a
// forbidden path is refused with invalid_argument and its path, and an absent list keeps them.
func TestProjectReadOnlyFolders(t *testing.T) {
	t.Parallel()
	base := newOperationFixture(t)
	base.approve(t)
	f := newCreateProjectFixture(t, base)
	f.applyLimit(t, f.machine, 4)
	f.setMachineIsolation(t, &linkv1.Isolation{Kind: linkv1.IsolationKind_ISOLATION_KIND_BUBBLEWRAP,
		State: linkv1.IsolationState_ISOLATION_STATE_WORKS})
	s := f.projectService(t, f.db, f.commands)
	repo := seedSprintFiveRepository(t, f.observer)
	f.addFolder(t, f.machine, repo, "/work/folders", nil)
	project := requireCreatedProject(t, runCreateProject(t.Context(), s, createProjectRequest(f.machine, repo), "folders-project"))

	update := func(key string, msg *webv1.UpdateProjectRequest) operationResult {
		msg.ProjectId = project.GetProjectId()
		return runProjectCall(t.Context(), s.UpdateProject, msg, key)
	}
	got := update("folders-save", &webv1.UpdateProjectRequest{ReadOnlyFolders: &webv1.ReadOnlyFolders{
		Paths: []string{"~/.cargo/", "/opt//tools", "~/.cargo"}}})
	reply, ok := got.reply.(*webv1.UpdateProjectResponse)
	want := []string{"~/.cargo", "/opt/tools"}
	if got.err != nil || !ok || strings.Join(reply.GetProject().GetReadOnlyFolders(), "|") != strings.Join(want, "|") {
		t.Fatalf("The saved project must show the folders %v, got %v and %v.", want, reply.GetProject().GetReadOnlyFolders(), got.err)
	}
	if reply.GetProject().GetMergeTarget() == "" {
		t.Error("A change of the folders alone must keep the merge target.")
	}

	for i, path := range []string{"/", "~/", "~", "relative/folder", "/opt/../etc", "~/.cargo/../.ssh",
		"~/.local/state/lgtm-client", "~/.local/state/lgtm-client/keys", "/srv/sample/.local/state/lgtm-client/x",
		"/opt/" + strings.Repeat("a", 1020), "/opt/\x00"} {
		refused := update("folders-refused-"+string(rune('a'+i)), &webv1.UpdateProjectRequest{
			ReadOnlyFolders: &webv1.ReadOnlyFolders{Paths: []string{"/usr/share", path}}})
		var refusal *connect.Error
		if refused.reply != nil || refused.err == nil || !asConnectError(refused.err, &refusal) ||
			refusal.Code() != connect.CodeInvalidArgument || !strings.HasPrefix(refusal.Message(), "The read-only folder is not allowed: ") {
			t.Errorf("The folder %q must be refused with invalid_argument and its path, got %v.", path, refused.err)
		}
	}
	tooMany := make([]string, 17)
	for i := range tooMany {
		tooMany[i] = "/opt/tool" + string(rune('a'+i))
	}
	requireOperationRefusal(t, update("folders-too-many", &webv1.UpdateProjectRequest{ReadOnlyFolders: &webv1.ReadOnlyFolders{Paths: tooMany}}),
		connect.CodeInvalidArgument, "A project has at most 16 read-only folders.")

	// An update of the merge target alone keeps the folders, and a start of the project's agents
	// reads them as they are now.
	if got := update("folders-keep", &webv1.UpdateProjectRequest{MergeTarget: "main"}); got.err != nil {
		t.Fatalf("A change of the merge target must succeed, got %v.", got.err)
	}
	var stored []string
	if err := f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		var err error
		stored, err = projects.ReadOnlyFolders(ctx, tx, project.GetProjectId())
		return err
	}); err != nil || strings.Join(stored, "|") != strings.Join(want, "|") {
		t.Errorf("The folders that a start carries must be %v after a change of the merge target, got %v.", want, stored)
	}

	// An empty list clears the folders.
	got = update("folders-clear", &webv1.UpdateProjectRequest{ReadOnlyFolders: &webv1.ReadOnlyFolders{}})
	if reply, ok := got.reply.(*webv1.UpdateProjectResponse); got.err != nil || !ok || len(reply.GetProject().GetReadOnlyFolders()) != 0 {
		t.Errorf("An empty list must clear the folders, got %v.", got.err)
	}
}

func asConnectError(err error, target **connect.Error) bool {
	refusal, ok := err.(*connect.Error)
	if ok {
		*target = refusal
	}
	return ok
}
