package workflow_test

import (
	"context"
	"crypto/sha256"
	"errors"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machinecalls"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
)

// fakeMachine holds the files of main checkouts in memory and answers the file calls of the
// service stream as the runner does. A read-only machine refuses every change, as today's runner
// refuses a change of a main checkout.
type fakeMachine struct {
	mu              sync.Mutex
	files           map[string][]byte // checkout path + "/" + relative path
	folders         map[string]bool
	online          bool
	offlineMachine  string
	loseDeleteReply func()
	dropOnCleanup   bool
	readOnly        bool
	calls           int
}

func newFakeMachine() *fakeMachine {
	return &fakeMachine{files: map[string][]byte{}, folders: map[string]bool{}, online: true}
}

func callFailed(kind linkv1.CallErrorKind, detail string) machinecalls.Result {
	return machinecalls.Result{Reply: &linkv1.CallReply{Result: &linkv1.CallReply_Error{Error: &linkv1.CallError{Kind: kind, Detail: detail}}}}
}

func (m *fakeMachine) Online(machineID string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.online && machineID != m.offlineMachine
}

func (m *fakeMachine) Call(_ context.Context, machineID string, req machinecalls.Request) (machinecalls.Result, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.calls++
	if !m.online || machineID == m.offlineMachine {
		return machinecalls.Result{}, machinecalls.NotConnected()
	}
	call := req.Call
	root := call.GetCheckoutPath()
	at := func(p string) string { return root + "/" + p }
	changing := func() bool {
		return call.GetWriteFile() != nil || call.GetCreateEntry() != nil || call.GetDeleteEntry() != nil
	}
	if m.readOnly && changing() {
		return callFailed(linkv1.CallErrorKind_CALL_ERROR_KIND_READ_ONLY, "The main checkout is read-only here."), nil
	}
	notFound := callFailed(linkv1.CallErrorKind_CALL_ERROR_KIND_NOT_FOUND, "The path was not found.")
	switch {
	case call.GetReadFile() != nil:
		body, ok := m.files[at(call.GetReadFile().GetPath())]
		if !ok {
			return notFound, nil
		}
		sum := sha256.Sum256(body)
		data := body[min(len(body), int(call.GetReadFile().GetOffset())):]
		data = data[:min(len(data), int(call.GetReadFile().GetLength()))]
		return machinecalls.Result{
			Reply: &linkv1.CallReply{Result: &linkv1.CallReply_ReadFile{ReadFile: &linkv1.FileInfo{Size: uint64(len(body)), Sha256: sum[:]}}},
			Data:  append([]byte(nil), data...),
		}, nil
	case call.GetWriteFile() != nil:
		name := at(call.GetWriteFile().GetPath())
		current, ok := m.files[name]
		if !ok {
			return notFound, nil
		}
		sum := sha256.Sum256(current)
		if string(sum[:]) != string(call.GetWriteFile().GetBaseSha256()) {
			return callFailed(linkv1.CallErrorKind_CALL_ERROR_KIND_CHANGED, "The file changed since you opened it."), nil
		}
		m.files[name] = append([]byte(nil), req.Upload...)
		written := sha256.Sum256(req.Upload)
		return machinecalls.Result{Reply: &linkv1.CallReply{Result: &linkv1.CallReply_WriteFile{WriteFile: &linkv1.WriteFileReply{Sha256: written[:]}}}}, nil
	case call.GetCreateEntry() != nil:
		name := at(call.GetCreateEntry().GetPath())
		if _, ok := m.files[name]; ok || m.folders[name] {
			return callFailed(linkv1.CallErrorKind_CALL_ERROR_KIND_EXISTS, "The path already exists."), nil
		}
		if parent := path.Dir(call.GetCreateEntry().GetPath()); parent != "." && !m.folders[at(parent)] {
			return notFound, nil
		}
		if call.GetCreateEntry().GetKind() == linkv1.EntryKind_ENTRY_KIND_FOLDER {
			m.folders[name] = true
		} else {
			m.files[name] = []byte{}
		}
		return machinecalls.Result{Reply: &linkv1.CallReply{Result: &linkv1.CallReply_CreateEntry{CreateEntry: &linkv1.EntryDone{}}}}, nil
	case call.GetDeleteEntry() != nil:
		if m.dropOnCleanup && strings.HasPrefix(call.GetDeleteEntry().GetPath(), ".lgtm/versions/") {
			m.dropOnCleanup = false
			m.offlineMachine = machineID
			return machinecalls.Result{}, machinecalls.NotConnected()
		}
		name := at(call.GetDeleteEntry().GetPath())
		if _, ok := m.files[name]; !ok {
			return notFound, nil
		}
		delete(m.files, name)
		if m.loseDeleteReply != nil && call.GetDeleteEntry().GetPath() == ".lgtm/build-loop.json" {
			m.loseDeleteReply()
			m.loseDeleteReply = nil
			return machinecalls.Result{}, machinecalls.NotConnected()
		}
		return machinecalls.Result{Reply: &linkv1.CallReply{Result: &linkv1.CallReply_DeleteEntry{DeleteEntry: &linkv1.EntryDone{}}}}, nil
	case call.GetListFolder() != nil:
		folder := at(call.GetListFolder().GetPath())
		if !m.folders[folder] {
			return notFound, nil
		}
		var entries []*linkv1.FolderEntry
		for name := range m.files {
			if path.Dir(name) == folder {
				entries = append(entries, &linkv1.FolderEntry{Name: path.Base(name), Kind: linkv1.EntryKind_ENTRY_KIND_FILE})
			}
		}
		return machinecalls.Result{Reply: &linkv1.CallReply{Result: &linkv1.CallReply_ListFolder{ListFolder: &linkv1.ListFolderReply{Entries: entries}}}}, nil
	}
	return callFailed(linkv1.CallErrorKind_CALL_ERROR_KIND_UNSUPPORTED, "The call is not supported."), nil
}

// file returns a file of a main checkout, or false.
func (m *fakeMachine) file(name string) ([]byte, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	body, ok := m.files[name]
	return body, ok
}

func (m *fakeMachine) set(change func(*fakeMachine)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	change(m)
}

// overridesFixture is a database with stand-ins of the tables of the Projects part that the
// Workflow part reads, a folder of the owner's overrides, and a machine that holds a main checkout.
type overridesFixture struct {
	db        *store.Store
	folder    string
	machine   *fakeMachine
	service   *workflow.Service
	workflows *workflow.Workflows
	keys      int
}

const (
	repoOne      = "repo-one"
	repoTwo      = "repo-two"
	checkoutPath = "/work/repo-one"
)

func newOverridesFixture(t *testing.T, schema string) *overridesFixture {
	t.Helper()
	return newUpgradedOverridesFixture(t, schema, "", nil)
}

// newUpgradedOverridesFixture is newOverridesFixture on a database that holds the rows that old
// stores while the schema is at the migration before the file named from, then migrates.
func newUpgradedOverridesFixture(t *testing.T, schema, from string, old func(context.Context, *store.Tx) error) *overridesFixture {
	t.Helper()
	db, err := store.Open(t.Context(), storetest.NewDatabase(t, schema), store.ConnectionPolicy{})
	if err != nil {
		t.Fatal("The fixture store could not open.")
	}
	t.Cleanup(db.Close)
	if err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `
CREATE TABLE projects (id text PRIMARY KEY, repository_id text NOT NULL, archived boolean NOT NULL DEFAULT false,
    deleted boolean NOT NULL DEFAULT false, kind text, folder_id text, machine_id text, import_request_id text);
CREATE TABLE repository_folders (id text PRIMARY KEY, repository_id text NOT NULL, machine_id text NOT NULL, resolved_path text NOT NULL);
INSERT INTO projects (id, repository_id, archived) VALUES ('p1', '`+repoOne+`', false), ('p2', '`+repoOne+`', false), ('p3', '`+repoTwo+`', false), ('p4', '`+repoTwo+`', true);
INSERT INTO repository_folders VALUES ('f1', '`+repoOne+`', 'machine-1', '`+checkoutPath+`'), ('f2', '`+repoTwo+`', 'machine-1', '/work/repo-two')`)
		return err
	}); err != nil {
		t.Fatalf("The stand-in tables could not be made: %v", err)
	}
	if old != nil {
		if err := db.Migrate(t.Context(), migrationsBefore(t, from)); err != nil {
			t.Fatalf("The schema could not migrate to before %s: %v", from, err)
		}
		if err := db.Write(t.Context(), old); err != nil {
			t.Fatalf("The old rows could not be stored: %v", err)
		}
	}
	if err := db.Migrate(t.Context(), workflow.Migrations()); err != nil {
		t.Fatalf("The schema could not migrate: %v", err)
	}
	f := &overridesFixture{db: db, folder: filepath.Join(t.TempDir(), "overrides"), machine: newFakeMachine()}
	f.service = workflow.NewService(db, workflow.New(f.folder, nil))
	f.workflows = workflow.NewWorkflows(f.service, f.machine, machinecalls.NewReceipts(db))
	return f
}

// keyed wraps a request with a new request key, or with the given one.
func keyed[T any](f *overridesFixture, msg *T, key ...string) *connect.Request[T] {
	req := connect.NewRequest(msg)
	if len(key) == 0 {
		f.keys++
		key = []string{"key-" + itoa(f.keys)}
	}
	req.Header().Set("Lgtm-Request-Key", key[0])
	return req
}

func itoa(n int) string { return strconv.Itoa(n) }

func named(name string) *webv1.Workflow {
	w := proto.CloneOf(workflow.Shipped().Workflow)
	w.Name = name
	return w
}

func scopeOf(scope webv1.WorkflowScope, repository string) (webv1.WorkflowScope, *string) {
	if repository == "" {
		return scope, nil
	}
	return scope, &repository
}

func (f *overridesFixture) save(t *testing.T, scope webv1.WorkflowScope, repository string, base uint32, w *webv1.Workflow, key ...string) (uint32, error) {
	t.Helper()
	s, repo := scopeOf(scope, repository)
	answer, err := f.workflows.SaveWorkflow(t.Context(), keyed(f, &webv1.SaveWorkflowRequest{Scope: s, RepositoryId: repo, BaseVersion: base, Workflow: w}, key...))
	if err != nil {
		return 0, err
	}
	return answer.Msg.GetVersion(), nil
}

func (f *overridesFixture) definition(t *testing.T, scope webv1.WorkflowScope, repository string, version *uint32) (*webv1.GetWorkflowDefinitionResponse, error) {
	t.Helper()
	s, repo := scopeOf(scope, repository)
	answer, err := f.workflows.GetWorkflowDefinition(t.Context(), connect.NewRequest(&webv1.GetWorkflowDefinitionRequest{Scope: s, RepositoryId: repo, Version: version}))
	if err != nil {
		return nil, err
	}
	return answer.Msg, nil
}

func (f *overridesFixture) effective(t *testing.T, project string) workflow.Effective {
	t.Helper()
	var e workflow.Effective
	if err := f.db.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
		var err error
		e, err = f.service.ForProject(ctx, tx, project)
		return err
	}); err != nil {
		t.Fatalf("The effective workflow of %s could not be read: %v", project, err)
	}
	return e
}

func (f *overridesFixture) list(t *testing.T) []*webv1.WorkflowEntry {
	t.Helper()
	answer, err := f.workflows.ListWorkflows(t.Context(), connect.NewRequest(&webv1.ListWorkflowsRequest{}))
	if err != nil {
		t.Fatalf("ListWorkflows failed: %v", err)
	}
	return answer.Msg.GetEntries()
}

func wantRefusal(t *testing.T, what string, err error, code connect.Code, sentence string) {
	t.Helper()
	var ce *connect.Error
	if err == nil || connect.CodeOf(err) != code {
		t.Fatalf("%s returned %v, want %v.", what, err, code)
	}
	if sentence != "" && (!errors.As(err, &ce) || ce.Message() != sentence) {
		t.Fatalf("%s said %q, want %q.", what, err, sentence)
	}
}

// ValidateWorkflow returns every problem of a workflow with its place, not only the first.
func TestValidateWorkflowListsEveryProblem(t *testing.T) {
	t.Parallel()
	workflows := workflow.NewWorkflows(workflow.NewService(nil, workflow.New("", nil)), nil, nil)
	w := named("")
	w.Moves = append(w.Moves, &webv1.WorkflowMove{
		FromPhaseId: w.Phases[0].GetId(), ToPhaseId: "missing", By: webv1.MoveActor_MOVE_ACTOR_LEAD, Label: "Go"})
	answer, err := workflows.ValidateWorkflow(t.Context(), connect.NewRequest(&webv1.ValidateWorkflowRequest{Workflow: w}))
	if err != nil {
		t.Fatal(err)
	}
	var reasons []string
	for _, p := range answer.Msg.GetProblems() {
		reasons = append(reasons, p.GetReason())
	}
	joined := strings.Join(reasons, " | ")
	if len(reasons) < 2 || !strings.Contains(joined, "name") || !strings.Contains(joined, "does not have") {
		t.Fatalf("ValidateWorkflow found %q, want the missing name and the move to a missing phase.", joined)
	}
	answer, err = workflows.ValidateWorkflow(t.Context(), connect.NewRequest(&webv1.ValidateWorkflowRequest{Workflow: workflow.Shipped().Workflow}))
	if err != nil || len(answer.Msg.GetProblems()) != 0 {
		t.Fatalf("The shipped workflow got problems (%v).", err)
	}
}

// The service's override is a file of the owner's folder with its versions beside it. A save
// names the version it edited, a newer version refuses it, a restore is an ordinary save, the
// last 20 versions are kept, and a deletion removes the file and its versions.
func TestServiceOverrideVersions(t *testing.T) {
	t.Parallel()
	f := newOverridesFixture(t, "workflow_service_overrides")
	service := webv1.WorkflowScope_WORKFLOW_SCOPE_SERVICE

	if _, err := f.save(t, service, "", 0, named("")); err == nil {
		t.Fatal("A workflow without a name was saved.")
	} else {
		wantRefusal(t, "A save of a workflow that is not valid", err, connect.CodeInvalidArgument, "The workflow is not valid.")
	}
	if _, err := f.save(t, webv1.WorkflowScope_WORKFLOW_SCOPE_SHIPPED, "", 0, named("Mine")); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("A save of the shipped workflow returned %v, want invalid_argument.", err)
	}

	// The clone of the shipped workflow becomes version 1, a file of the owner's folder.
	v, err := f.save(t, service, "", 0, named("Service loop 1"), "clone-key")
	if err != nil || v != 1 {
		t.Fatalf("The clone got version %d (%v), want 1.", v, err)
	}
	for _, name := range []string{workflow.ServerFile, "versions/build-loop.1.json"} {
		body, err := os.ReadFile(filepath.Join(f.folder, name))
		if err != nil || !strings.Contains(string(body), "Service loop 1") {
			t.Fatalf("The file %s does not hold the save (%v).", name, err)
		}
	}
	if again, err := f.save(t, service, "", 0, named("Service loop 1"), "clone-key"); err != nil || again != 1 {
		t.Fatalf("The same request under the same key got %d (%v), want the receipt's version 1.", again, err)
	}
	if e := f.effective(t, "p3"); e.Source != webv1.WorkflowSource_WORKFLOW_SOURCE_SERVER || e.Workflow.GetName() != "Service loop 1" {
		t.Fatalf("A project used %v %q, want the service's override.", e.Source, e.Workflow.GetName())
	}

	// Two pages edit version 1. The first save makes version 2, and the second is refused.
	if v, err := f.save(t, service, "", 1, named("Service loop 2")); err != nil || v != 2 {
		t.Fatalf("The first page got version %d (%v), want 2.", v, err)
	}
	_, err = f.save(t, service, "", 1, named("Other page"))
	wantRefusal(t, "The second page's save", err, connect.CodeAborted, "The workflow changed since you opened it.")

	// Restoring version 1 is a save of its copy, and makes version 3.
	one := uint32(1)
	old, err := f.definition(t, service, "", &one)
	if err != nil || old.GetWorkflow().GetName() != "Service loop 1" || old.GetVersion() != 1 {
		t.Fatalf("Version 1 read as %q, version %d (%v).", old.GetWorkflow().GetName(), old.GetVersion(), err)
	}
	if v, err := f.save(t, service, "", 2, old.GetWorkflow()); err != nil || v != 3 {
		t.Fatalf("The restore got version %d (%v), want 3.", v, err)
	}
	latest, err := f.definition(t, service, "", nil)
	if err != nil || latest.GetVersion() != 3 || latest.GetWorkflow().GetName() != "Service loop 1" || len(latest.GetVersions()) != 3 {
		t.Fatalf("The latest is version %d %q with %d versions (%v).", latest.GetVersion(), latest.GetWorkflow().GetName(), len(latest.GetVersions()), err)
	}

	// After 21 saves and more, only the last 20 versions are kept beside the file.
	for base := uint32(3); base < 24; base++ {
		if v, err := f.save(t, service, "", base, named("Service loop "+itoa(int(base+1)))); err != nil || v != base+1 {
			t.Fatalf("Save on version %d got %d (%v).", base, v, err)
		}
	}
	kept, err := os.ReadDir(filepath.Join(f.folder, "versions"))
	if err != nil || len(kept) != workflow.KeptVersions {
		t.Fatalf("The versions folder holds %d files (%v), want %d.", len(kept), err, workflow.KeptVersions)
	}
	latest, err = f.definition(t, service, "", nil)
	if err != nil || latest.GetVersion() != 24 || len(latest.GetVersions()) != workflow.KeptVersions || latest.GetVersions()[0].GetVersion() != 24 {
		t.Fatalf("The latest is version %d with %d versions (%v), want 24 with %d, newest first.", latest.GetVersion(), len(latest.GetVersions()), err, workflow.KeptVersions)
	}
	gone := uint32(4)
	_, err = f.definition(t, service, "", &gone)
	wantRefusal(t, "A version that is no longer kept", err, connect.CodeNotFound, "")

	// The list holds the shipped workflow and the service's override with the projects that use it.
	entries := f.list(t)
	if len(entries) != 2 || entries[0].GetScope() != webv1.WorkflowScope_WORKFLOW_SCOPE_SHIPPED || entries[0].GetProjects() != 0 ||
		entries[1].GetScope() != service || entries[1].GetVersion() != 24 || entries[1].GetProjects() != 3 || entries[1].GetSavedAt() == nil {
		t.Fatalf("ListWorkflows answered %v.", entries)
	}

	// Deleting the override removes its file and its versions; its projects use the shipped workflow.
	if _, err := f.workflows.DeleteWorkflow(t.Context(), keyed(f, &webv1.DeleteWorkflowRequest{Scope: service})); err != nil {
		t.Fatalf("DeleteWorkflow failed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(f.folder, workflow.ServerFile)); !os.IsNotExist(err) {
		t.Fatal("The override's file is still there.")
	}
	if left, _ := os.ReadDir(filepath.Join(f.folder, "versions")); len(left) != 0 {
		t.Fatalf("%d version files are still there.", len(left))
	}
	if e := f.effective(t, "p3"); e.Source != webv1.WorkflowSource_WORKFLOW_SOURCE_SHIPPED {
		t.Fatalf("After the deletion a project used %v, want the shipped workflow.", e.Source)
	}
	if entries := f.list(t); len(entries) != 1 || entries[0].GetProjects() != 3 {
		t.Fatalf("After the deletion ListWorkflows answered %v.", entries)
	}
}

func TestDeleteWorkflowReplayPreservesRecreatedOverride(t *testing.T) {
	t.Parallel()
	f := newOverridesFixture(t, "workflow_delete_replay")
	scope := webv1.WorkflowScope_WORKFLOW_SCOPE_SERVICE
	if _, err := f.save(t, scope, "", 0, named("Original loop")); err != nil {
		t.Fatal(err)
	}
	request := &webv1.DeleteWorkflowRequest{Scope: scope}
	const key = "delete-original"
	if _, err := f.workflows.DeleteWorkflow(t.Context(), keyed(f, request, key)); err != nil {
		t.Fatal(err)
	}
	if _, err := f.definition(t, scope, "", nil); connect.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("The first delete left the original override: %v.", err)
	}
	version, err := f.save(t, scope, "", 0, named("Recreated loop"))
	if err != nil || version != 1 {
		t.Fatalf("Recreating the override returned version %d, %v.", version, err)
	}

	// A new handler must replay the same receipt after a server restart.
	f.workflows = workflow.NewWorkflows(f.service, f.machine, machinecalls.NewReceipts(f.db))
	if _, err := f.workflows.DeleteWorkflow(t.Context(), keyed(f, request, key)); err != nil {
		t.Fatalf("Replaying the original delete failed: %v.", err)
	}
	changed := &webv1.DeleteWorkflowRequest{Scope: scope, Folder: proto.String(f.folder)}
	_, err = f.workflows.DeleteWorkflow(t.Context(), keyed(f, changed, key))
	wantRefusal(t, "A different delete under the same key", err, connect.CodeAlreadyExists, "")
	definition, err := f.definition(t, scope, "", nil)
	if err != nil || definition.GetVersion() != version || definition.GetWorkflow().GetName() != "Recreated loop" {
		t.Fatalf("The replay changed the recreated override: %v, %v.", definition, err)
	}
	for _, file := range []string{workflow.OverrideFile, workflow.VersionFile(version)} {
		body, err := os.ReadFile(filepath.Join(f.folder, file))
		if err != nil || !strings.Contains(string(body), "Recreated loop") {
			t.Fatalf("After replay, %s must contain the recreated workflow: %v.", file, err)
		}
	}
}

func TestRepositoryOverrideStaysWithRepositoryProject(t *testing.T) {
	t.Parallel()
	f := newOverridesFixture(t, "workflow_pinned_checkout")
	if err := f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `
INSERT INTO repository_folders VALUES ('f0', 'repo-one', 'machine-0', '/work/other');
UPDATE projects SET kind = 'repository', folder_id = 'f1', machine_id = 'machine-1' WHERE id = 'p1'`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	scope := webv1.WorkflowScope_WORKFLOW_SCOPE_REPOSITORY
	f.machine.set(func(m *fakeMachine) { m.offlineMachine = "machine-0" })
	if _, err := f.save(t, scope, repoOne, 0, named("Pinned")); err != nil {
		t.Fatal(err)
	}
	f.machine.set(func(m *fakeMachine) { m.offlineMachine = "" })
	f.list(t)
	if _, err := f.save(t, scope, repoOne, 1, named("Updated")); err != nil {
		t.Fatalf("Reconnecting the earlier folder lost the repository override: %v", err)
	}
	old, err := f.definition(t, scope, repoOne, proto.Uint32(1))
	if err != nil || old.GetWorkflow().GetName() != "Pinned" {
		t.Fatalf("The pinned checkout lost its first version: %v, %v", old, err)
	}

	f.machine.set(func(m *fakeMachine) { m.offlineMachine = "machine-1" })
	f.list(t)
	latest, err := f.definition(t, scope, repoOne, nil)
	if err != nil || latest.GetWorkflow().GetName() != "Updated" || len(latest.GetVersions()) != 2 {
		t.Fatalf("The offline checkout lost its history: %v, %v", latest, err)
	}
	_, err = f.save(t, scope, repoOne, 2, named("Wrong machine"))
	wantRefusal(t, "Saving while the repository project is offline", err, connect.CodeUnavailable, "")
	_, err = f.workflows.DeleteWorkflow(t.Context(), keyed(f, &webv1.DeleteWorkflowRequest{Scope: scope, RepositoryId: proto.String(repoOne)}))
	wantRefusal(t, "Deleting while the repository project is offline", err, connect.CodeUnavailable, "")

	// Neither an archived project nor a deleted one pins a checkout.
	if err := f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `
UPDATE projects SET archived = true WHERE id = 'p1';
UPDATE projects SET kind = 'repository', deleted = true, folder_id = 'f1', machine_id = 'machine-1' WHERE id = 'p2'`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.save(t, scope, repoOne, 2, named("Fallback")); err != nil {
		t.Fatal(err)
	}
	if body, ok := f.machine.file("/work/other/.lgtm/build-loop.json"); !ok || !strings.Contains(string(body), "Fallback") {
		t.Fatal("The repository without an active project did not use the available folder.")
	}
}

func TestUnpinnedRepositoryKeepsItsCheckout(t *testing.T) {
	t.Parallel()
	f := newOverridesFixture(t, "workflow_unpinned_checkout")
	if err := f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO repository_folders VALUES ('f0', 'repo-one', 'machine-0', '/work/other')`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	scope := webv1.WorkflowScope_WORKFLOW_SCOPE_REPOSITORY
	f.machine.set(func(m *fakeMachine) { m.offlineMachine = "machine-0" })
	if _, err := f.save(t, scope, repoOne, 0, named("First"), "first-save"); err != nil {
		t.Fatal(err)
	}
	f.machine.set(func(m *fakeMachine) { m.offlineMachine = "" })
	f.workflows = workflow.NewWorkflows(f.service, f.machine, machinecalls.NewReceipts(f.db))
	f.list(t)
	if e := f.effective(t, "p1"); e.Source != webv1.WorkflowSource_WORKFLOW_SOURCE_REPOSITORY || e.Workflow.GetName() != "First" {
		t.Fatalf("After reconnecting the other checkout the project used %v, %q", e.Source, e.Workflow.GetName())
	}
	if v, err := f.save(t, scope, repoOne, 0, named("First"), "first-save"); err != nil || v != 1 {
		t.Fatalf("The original save did not replay as version 1: %d, %v", v, err)
	}
	if v, err := f.save(t, scope, repoOne, 1, named("Second")); err != nil || v != 2 {
		t.Fatalf("Updating the unpinned override returned %d, %v", v, err)
	}
	if old, err := f.definition(t, scope, repoOne, proto.Uint32(1)); err != nil || old.GetWorkflow().GetName() != "First" {
		t.Fatalf("The first version was lost: %v, %v", old, err)
	}
	edited, err := workflow.Marshal(named("Manual edit"))
	if err != nil {
		t.Fatal(err)
	}
	f.machine.set(func(m *fakeMachine) { m.files[checkoutPath+"/.lgtm/build-loop.json"] = edited })
	f.list(t)
	f.machine.set(func(m *fakeMachine) { m.offlineMachine = "machine-1" })
	f.list(t)
	if latest, err := f.definition(t, scope, repoOne, nil); err != nil || latest.GetVersion() != 3 || latest.GetWorkflow().GetName() != "Manual edit" {
		t.Fatalf("Losing the original machine lost the import: %v, %v", latest, err)
	}
	_, err = f.save(t, scope, repoOne, 3, named("Wrong checkout"))
	wantRefusal(t, "Saving to another checkout", err, connect.CodeUnavailable, "")
	_, err = f.workflows.DeleteWorkflow(t.Context(), keyed(f, &webv1.DeleteWorkflowRequest{Scope: scope, RepositoryId: proto.String(repoOne)}))
	wantRefusal(t, "Deleting from another checkout", err, connect.CodeUnavailable, "")
	if _, exists := f.machine.file("/work/other/.lgtm/build-loop.json"); exists {
		t.Fatal("A save wrote to the other checkout.")
	}
}

func TestLegacyOverrideWithAmbiguousCheckout(t *testing.T) {
	t.Parallel()
	f := newOverridesFixture(t, "workflow_legacy_checkout")
	scope := webv1.WorkflowScope_WORKFLOW_SCOPE_REPOSITORY
	if _, err := f.save(t, scope, repoOne, 0, named("Legacy")); err != nil {
		t.Fatal(err)
	}
	if err := f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `
UPDATE workflow_overrides SET save_id = 'old-save' WHERE repository_id = 'repo-one';
INSERT INTO repository_folders VALUES ('f0', 'repo-one', 'machine-0', '/work/other')`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	f.list(t)
	if e := f.effective(t, "p1"); e.Workflow.GetName() != "Legacy" {
		t.Fatalf("Checking an ambiguous legacy override lost the stored version: %q", e.Workflow.GetName())
	}
	_, err := f.save(t, scope, repoOne, 1, named("Wrong checkout"))
	wantRefusal(t, "Guessing the checkout on save", err, connect.CodeFailedPrecondition, "")
	_, err = f.workflows.DeleteWorkflow(t.Context(), keyed(f, &webv1.DeleteWorkflowRequest{Scope: scope, RepositoryId: proto.String(repoOne)}))
	wantRefusal(t, "Guessing the checkout on delete", err, connect.CodeFailedPrecondition, "")
}

func TestDeleteWorkflowInterruptedVersionCleanup(t *testing.T) {
	t.Parallel()
	f := newOverridesFixture(t, "workflow_interrupted_cleanup")
	scope := webv1.WorkflowScope_WORKFLOW_SCOPE_REPOSITORY
	if _, err := f.save(t, scope, repoOne, 0, named("Original")); err != nil {
		t.Fatal(err)
	}
	request := keyed(f, &webv1.DeleteWorkflowRequest{Scope: scope, RepositoryId: proto.String(repoOne)})
	f.machine.set(func(m *fakeMachine) { m.dropOnCleanup = true })
	_, err := f.workflows.DeleteWorkflow(t.Context(), request)
	wantRefusal(t, "Disconnecting during cleanup", err, connect.CodeUnavailable, "")
	_, err = f.workflows.DeleteWorkflow(t.Context(), request)
	wantRefusal(t, "Retrying offline", err, connect.CodeUnavailable, "")
	f.machine.set(func(m *fakeMachine) { m.offlineMachine = "" })
	f.workflows = workflow.NewWorkflows(f.service, f.machine, machinecalls.NewReceipts(f.db))
	if _, err := f.workflows.DeleteWorkflow(t.Context(), request); err != nil {
		t.Fatalf("Retrying after reconnect failed: %v", err)
	}
	_, err = f.definition(t, scope, repoOne, nil)
	wantRefusal(t, "Reading the deleted override", err, connect.CodeNotFound, "")
	for _, name := range []string{workflow.OverrideFile, workflow.VersionFile(1)} {
		if _, exists := f.machine.file(checkoutPath + "/.lgtm/" + name); exists {
			t.Fatalf("The retry left %s on the machine.", name)
		}
	}
}

func TestDeleteWorkflowReplayCannotChangeCheckout(t *testing.T) {
	t.Parallel()
	f := newOverridesFixture(t, "workflow_delete_checkout")
	scope := webv1.WorkflowScope_WORKFLOW_SCOPE_REPOSITORY
	if _, err := f.save(t, scope, repoOne, 0, named("Original")); err != nil {
		t.Fatal(err)
	}
	request := keyed(f, &webv1.DeleteWorkflowRequest{Scope: scope, RepositoryId: proto.String(repoOne)})
	f.machine.set(func(m *fakeMachine) { m.dropOnCleanup = true })
	_, err := f.workflows.DeleteWorkflow(t.Context(), request)
	wantRefusal(t, "Disconnecting during cleanup", err, connect.CodeUnavailable, "")

	// The new project points to a different checkout on the same machine.
	if err := f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `
INSERT INTO repository_folders VALUES ('f0', 'repo-one', 'machine-1', '/work/other');
UPDATE projects SET kind = 'repository', folder_id = 'f0', machine_id = 'machine-1' WHERE id = 'p1'`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	const other = "/work/other/.lgtm/versions/build-loop.1.json"
	f.machine.set(func(m *fakeMachine) {
		m.offlineMachine = ""
		m.folders[path.Dir(other)] = true
		m.files[other] = []byte("Other history")
	})
	_, err = f.workflows.DeleteWorkflow(t.Context(), request)
	wantRefusal(t, "Retrying against another checkout", err, connect.CodeAborted, "")
	if body, ok := f.machine.file(other); !ok || string(body) != "Other history" {
		t.Fatal("The retry removed another checkout's history.")
	}
	if latest, err := f.definition(t, scope, repoOne, nil); err != nil || latest.GetWorkflow().GetName() != "Original" {
		t.Fatalf("The retry forgot the original record: %v, %v", latest, err)
	}
}

func TestDeleteWorkflowLostMachineReply(t *testing.T) {
	t.Parallel()
	f := newOverridesFixture(t, "workflow_delete_lost_reply")
	scope := webv1.WorkflowScope_WORKFLOW_SCOPE_REPOSITORY
	request := &webv1.DeleteWorkflowRequest{Scope: scope, RepositoryId: proto.String(repoOne)}
	const file = checkoutPath + "/.lgtm/build-loop.json"
	for _, recreate := range []bool{false, true} {
		if _, err := f.save(t, scope, repoOne, 0, named("Original")); err != nil {
			t.Fatal(err)
		}
		deleteRequest := keyed(f, request)
		f.machine.set(func(m *fakeMachine) {
			m.loseDeleteReply = func() {
				// While the machine call is outstanding, another writer must see
				// the committed receipt and be able to lock both rows immediately.
				if err := f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
					var key string
					return tx.QueryRow(ctx, `
SELECT r.request_key FROM receipts r CROSS JOIN workflow_overrides o
WHERE r.request_key = $1 AND o.scope = 'repository' AND o.repository_id = $2
FOR UPDATE NOWAIT`, deleteRequest.Header().Get(store.RequestKeyHeader), repoOne).Scan(&key)
				}); err != nil {
					t.Fatalf("The delete receipt or override was unavailable during the machine call: %v", err)
				}
			}
		})
		_, err := f.workflows.DeleteWorkflow(t.Context(), deleteRequest)
		wantRefusal(t, "Losing the final delete reply", err, connect.CodeUnavailable, "")
		if _, exists := f.machine.file(file); exists {
			t.Fatal("The machine did not remove the original file.")
		}
		if recreate {
			f.list(t)
			if v, err := f.save(t, scope, repoOne, 0, named("Replacement")); err != nil || v != 1 {
				t.Fatalf("Recreating the override returned version %d, %v.", v, err)
			}
		}
		f.workflows = workflow.NewWorkflows(f.service, f.machine, machinecalls.NewReceipts(f.db))
		if _, err := f.workflows.DeleteWorkflow(t.Context(), deleteRequest); err != nil {
			t.Fatalf("Retrying the delete failed: %v", err)
		}
		got, err := f.definition(t, scope, repoOne, nil)
		if !recreate {
			wantRefusal(t, "Reading the deleted override", err, connect.CodeNotFound, "")
			continue
		}
		if err != nil || got.GetWorkflow().GetName() != "Replacement" || len(got.GetVersions()) != 1 {
			t.Fatalf("The retry lost the replacement's record: %v, %v", got, err)
		}
		for _, name := range []string{file, checkoutPath + "/.lgtm/" + workflow.VersionFile(1)} {
			if body, ok := f.machine.file(name); !ok || !strings.Contains(string(body), "Replacement") {
				t.Fatalf("The retry changed %s.", name)
			}
		}
	}
}

// A repository's override is a file of the .lgtm folder of its main checkout, read and written
// through its machine. It wins over the service's override for that repository only. "Check again"
// (ListWorkflows) reads the file again. A machine that refuses or is offline changes nothing.
func TestRepositoryOverrideThroughMachine(t *testing.T) {
	t.Parallel()
	f := newOverridesFixture(t, "workflow_repository_overrides")
	repository := webv1.WorkflowScope_WORKFLOW_SCOPE_REPOSITORY
	if _, err := f.save(t, webv1.WorkflowScope_WORKFLOW_SCOPE_SERVICE, "", 0, named("Service loop")); err != nil {
		t.Fatal(err)
	}

	// A machine that refuses the change, and a machine that is offline, leave nothing behind.
	f.machine.set(func(m *fakeMachine) { m.readOnly = true })
	_, err := f.save(t, repository, repoOne, 0, named("Repository loop"))
	wantRefusal(t, "A save that the machine refuses", err, connect.CodeFailedPrecondition, "The main checkout is read-only here.")
	f.machine.set(func(m *fakeMachine) { m.readOnly, m.online = false, false })
	_, err = f.save(t, repository, repoOne, 0, named("Repository loop"))
	wantRefusal(t, "A save on an offline machine", err, connect.CodeUnavailable, "The machine is not connected.")
	f.machine.set(func(m *fakeMachine) { m.online = true })
	if e := f.effective(t, "p1"); e.Source != webv1.WorkflowSource_WORKFLOW_SOURCE_SERVER {
		t.Fatalf("After refused saves a project used %v, want the service's override.", e.Source)
	}
	_, err = f.save(t, repository, "missing-repo", 0, named("Repository loop"))
	wantRefusal(t, "A save for an unknown repository", err, connect.CodeNotFound, "")

	// The clone becomes .lgtm/build-loop.json of the main checkout, with its first version beside it.
	if v, err := f.save(t, repository, repoOne, 0, named("Repository loop")); err != nil || v != 1 {
		t.Fatalf("The repository's clone got version %d (%v), want 1.", v, err)
	}
	for _, name := range []string{".lgtm/build-loop.json", ".lgtm/versions/build-loop.1.json"} {
		body, ok := f.machine.file(checkoutPath + "/" + name)
		if !ok || !strings.Contains(string(body), "Repository loop") {
			t.Fatalf("The machine has no %s with the save.", name)
		}
	}
	if e := f.effective(t, "p1"); e.Source != webv1.WorkflowSource_WORKFLOW_SOURCE_REPOSITORY || e.Workflow.GetName() != "Repository loop" {
		t.Fatalf("The repository's project used %v %q, want the repository's override.", e.Source, e.Workflow.GetName())
	}
	if e := f.effective(t, "p3"); e.Source != webv1.WorkflowSource_WORKFLOW_SOURCE_SERVER {
		t.Fatalf("Another repository's project used %v, want the service's override.", e.Source)
	}

	// The owner changes the file by hand. Check again reads it as the next version, and the next
	// sprint gets it; an offline machine keeps the last copy.
	edited := named("Edited by hand")
	body, err := workflow.Marshal(edited)
	if err != nil {
		t.Fatal(err)
	}
	f.machine.set(func(m *fakeMachine) { m.files[checkoutPath+"/.lgtm/build-loop.json"] = body })
	entries := f.list(t)
	var found *webv1.WorkflowEntry
	for _, e := range entries {
		if e.GetScope() == repository && e.GetRepositoryId() == repoOne {
			found = e
		}
	}
	if found == nil || found.GetVersion() != 2 || found.GetName() != "Edited by hand" || found.GetProjects() != 2 {
		t.Fatalf("ListWorkflows answered %v, want the repository's override at version 2 used by 2 projects.", entries)
	}
	if e := f.effective(t, "p2"); e.Workflow.GetName() != "Edited by hand" {
		t.Fatalf("After Check again the project used %q.", e.Workflow.GetName())
	}
	f.machine.set(func(m *fakeMachine) { m.online = false })
	if e := f.effective(t, "p2"); e.Source != webv1.WorkflowSource_WORKFLOW_SOURCE_REPOSITORY {
		t.Fatalf("With the machine offline the project used %v, want the kept copy of the repository's override.", e.Source)
	}
	f.list(t)
	f.machine.set(func(m *fakeMachine) { m.online = true })

	// Deleting the repository's override removes its files; its projects use the service's override.
	if _, err := f.workflows.DeleteWorkflow(t.Context(), keyed(f, &webv1.DeleteWorkflowRequest{Scope: repository, RepositoryId: proto.String(repoOne)})); err != nil {
		t.Fatalf("DeleteWorkflow failed: %v", err)
	}
	f.machine.mu.Lock()
	var left []string
	for name := range f.machine.files {
		if strings.HasPrefix(name, checkoutPath+"/.lgtm/") {
			left = append(left, name)
		}
	}
	f.machine.mu.Unlock()
	if len(left) != 0 {
		t.Fatalf("The machine still holds %v.", left)
	}
	if e := f.effective(t, "p1"); e.Source != webv1.WorkflowSource_WORKFLOW_SOURCE_SERVER {
		t.Fatalf("After the deletion the project used %v, want the service's override.", e.Source)
	}
	if slices.ContainsFunc(f.list(t), func(e *webv1.WorkflowEntry) bool { return e.GetScope() == repository }) {
		t.Fatal("The deleted override is still listed.")
	}
}
