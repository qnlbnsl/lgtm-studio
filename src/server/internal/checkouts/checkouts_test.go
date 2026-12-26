package checkouts

import (
	"bytes"
	"context"
	"errors"
	"strconv"
	"sync"
	"testing"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machinecalls"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest/migrated"
)

// fakeMachines answers the machine calls in place of the runners.
type fakeMachines struct {
	mu      sync.Mutex
	online  map[string]bool
	calls   []machineCall
	answer  func(machineCall) (machinecalls.Result, error)
	notices []string
}

type machineCall struct {
	machineID string
	req       machinecalls.Request
}

func (f *fakeMachines) Call(_ context.Context, machineID string, req machinecalls.Request) (machinecalls.Result, error) {
	f.mu.Lock()
	call := machineCall{machineID, req}
	f.calls = append(f.calls, call)
	answer := f.answer
	f.mu.Unlock()
	if answer == nil {
		return machinecalls.Result{}, errors.New("The fixture has no answer.")
	}
	return answer(call)
}

func (f *fakeMachines) Online(machineID string) bool { return f.online[machineID] }

func (f *fakeMachines) SendNotice(_ context.Context, _ *store.Tx, machineID, leadID, workerID, text string) error {
	f.notices = append(f.notices, machineID+" "+leadID+": "+text)
	return nil
}

func (f *fakeMachines) took() []machineCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]machineCall(nil), f.calls...)
}

func reply(result *linkv1.CallReply) func(machineCall) (machinecalls.Result, error) {
	return func(machineCall) (machinecalls.Result, error) { return machinecalls.Result{Reply: result}, nil }
}

func refusal(kind linkv1.CallErrorKind, detail string) func(machineCall) (machinecalls.Result, error) {
	return reply(&linkv1.CallReply{Result: &linkv1.CallReply_Error{Error: &linkv1.CallError{Kind: kind, Detail: detail}}})
}

// The fixture holds repository r1 with its main checkout f1 on machine m1, and work project p1 with
// its lead, a team lead, a worker of the team lead, and a stopped worker.
type fixture struct {
	t        *testing.T
	db       *store.Store
	machines *fakeMachines
	files    *fileService
	git      *gitService
	keys     int
}

const (
	lead      = "0190a000-0000-7000-8000-000000000001"
	teamLead  = "0190a000-0000-7000-8000-000000000002"
	worker    = "0190a000-0000-7000-8000-000000000003"
	stopped   = "0190a000-0000-7000-8000-000000000004"
	machine   = "0190a000-0000-7000-8000-0000000000aa"
	mainCheck = "f1"
)

func newFixture(t *testing.T) *fixture {
	db := migrated.NewStore(t, "checkouts")
	statements := []string{`
CREATE TABLE repositories (id text PRIMARY KEY, name text NOT NULL, main_branch text NOT NULL, scratch boolean NOT NULL DEFAULT false);
CREATE TABLE repository_folders (id text PRIMARY KEY, repository_id text NOT NULL, machine_id text NOT NULL,
    resolved_path text NOT NULL);
CREATE TABLE machines (id text PRIMARY KEY, host_name text NOT NULL, name text NOT NULL DEFAULT '');
CREATE TABLE projects (id text PRIMARY KEY, repository_id text NOT NULL, folder_id text NOT NULL,
    machine_id text NOT NULL, lead_agent_id text NOT NULL, name text NOT NULL, branch text, kind text,
    merge_target text, archived boolean NOT NULL DEFAULT false, deleted boolean NOT NULL DEFAULT false);
CREATE TABLE agents (id text PRIMARY KEY, project_id text NOT NULL, machine_id text NOT NULL, name text NOT NULL,
    role text NOT NULL, started_by_agent_id text, branch text, worktree_path text, state text NOT NULL);
CREATE TABLE teams (id text PRIMARY KEY, project_id text NOT NULL, sprint_ids text[] NOT NULL,
    deleted boolean NOT NULL DEFAULT false);
CREATE TABLE tasks (id text PRIMARY KEY, sprint_id text NOT NULL, state text NOT NULL);
INSERT INTO repositories VALUES ('r1', 'shop', 'main');
INSERT INTO tasks VALUES ('t1', 's1', 'queued'), ('t2', 's2', 'claimed')`,
		`INSERT INTO repository_folders VALUES ('f1', 'r1', $1, '/work/shop')`,
		`INSERT INTO machines VALUES ($1, 'host-one', 'Desk')`,
		`INSERT INTO projects VALUES ('p1', 'r1', 'f1', $1, $2, 'Checkout flow', 'lgtm/checkout-flow', 'work', 'main', false)`,
		`INSERT INTO agents VALUES
    ($2, 'p1', $1, 'Project lead', 'lead', NULL, 'lgtm/checkout-flow', '/work/trees/lead', 'idle'),
    ($3, 'p1', $1, 'Team lead 1', 'team_lead', $2, 'lgtm/checkout-flow-team-1', '/work/trees/team-1', 'idle'),
    ($4, 'p1', $1, 'Builder 1', 'builder', $3, 'lgtm/checkout-flow-builder-1', '/work/trees/builder-1', 'idle'),
    ($5, 'p1', $1, 'Builder 2', 'builder', $2, 'lgtm/checkout-flow-builder-2', '/work/trees/builder-2', 'stopped')`,
		`INSERT INTO teams VALUES ($1, 'p1', ARRAY['s1'])`,
	}
	args := [][]any{nil, {machine}, {machine}, {machine, lead}, {machine, lead, teamLead, worker, stopped}, {teamLead}}
	if err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		for i, sql := range statements {
			if _, err := tx.Exec(ctx, sql, args[i]...); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatalf("The stand-in tables could not be made: %v", err)
	}
	machines := &fakeMachines{online: map[string]bool{machine: true}}
	service := New(db, machines, machinecalls.NewReceipts(db), machines)
	return &fixture{t: t, db: db, machines: machines, files: &fileService{Service: service}, git: &gitService{Service: service}}
}

func (f *fixture) exec(sql string, args ...any) {
	f.t.Helper()
	if err := f.db.Write(f.t.Context(), func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, sql, args...)
		return err
	}); err != nil {
		f.t.Fatal(err)
	}
}

// keyed wraps a changing request with a new request key.
func keyed[T any](f *fixture, msg *T) *connect.Request[T] {
	f.keys++
	req := connect.NewRequest(msg)
	req.Header().Set("Lgtm-Request-Key", "key-"+strconv.Itoa(f.keys))
	return req
}

func agentRef(id string) *lgtmv1.CheckoutRef {
	return &lgtmv1.CheckoutRef{Place: &lgtmv1.CheckoutRef_AgentId{AgentId: id}}
}

func folderRef(id string) *lgtmv1.CheckoutRef {
	return &lgtmv1.CheckoutRef{Place: &lgtmv1.CheckoutRef_FolderId{FolderId: id}}
}

func wantCode(t *testing.T, err error, code connect.Code, sentence string) {
	t.Helper()
	var ce *connect.Error
	if !errors.As(err, &ce) || ce.Code() != code || (sentence != "" && ce.Message() != sentence) {
		t.Fatalf("The call ended with %v, want %v with %q.", err, code, sentence)
	}
}

// A project's checkouts are its lead's worktree, the worktrees of its team leads and workers that
// exist, and the main checkout of its repository, which is read-only. Each names its parent.
func TestListCheckoutsOfAProject(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	res, err := f.files.ListCheckouts(t.Context(), connect.NewRequest(&lgtmv1.ListCheckoutsRequest{ProjectId: "p1"}))
	if err != nil {
		t.Fatal(err)
	}
	type row struct {
		kind     lgtmv1.CheckoutKind
		parent   string
		readOnly bool
	}
	got := map[string]row{}
	for _, c := range res.Msg.GetCheckouts() {
		key := c.GetRef().GetAgentId() + c.GetRef().GetFolderId()
		got[key] = row{c.GetKind(), c.GetParentRef(), c.GetReadOnly()}
		if c.GetRunnerId() != machine || c.GetRunnerName() != "Desk" || !c.GetOnline() || c.GetProjectId() != "p1" {
			t.Fatalf("Checkout %s names the wrong machine or project: %v", key, c)
		}
	}
	want := map[string]row{
		lead:      {lgtmv1.CheckoutKind_CHECKOUT_KIND_PROJECT, "main", false},
		teamLead:  {lgtmv1.CheckoutKind_CHECKOUT_KIND_TEAM, "lgtm/checkout-flow", false},
		worker:    {lgtmv1.CheckoutKind_CHECKOUT_KIND_WORKER, "lgtm/checkout-flow-team-1", false},
		mainCheck: {lgtmv1.CheckoutKind_CHECKOUT_KIND_MAIN, "", true},
	}
	if len(got) != len(want) {
		t.Fatalf("The project lists %d checkouts, want %d: %v", len(got), len(want), got)
	}
	for key, w := range want {
		if got[key] != w {
			t.Fatalf("Checkout %s is %v, want %v.", key, got[key], w)
		}
	}

	repo, err := f.files.ListCheckouts(t.Context(), connect.NewRequest(&lgtmv1.ListCheckoutsRequest{RepositoryId: "r1"}))
	if err != nil || len(repo.Msg.GetCheckouts()) != 1 || repo.Msg.GetCheckouts()[0].GetRef().GetFolderId() != mainCheck {
		t.Fatalf("The repository lists %v and %v, want its main checkout only.", repo, err)
	}
}

// A path is relative, uses `/`, and holds no empty, `.`, `..` or `.git` element and no zero byte.
// A broken path and an unknown checkout are refused before any machine call.
func TestPathsAndCheckoutsAreChecked(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	for _, path := range []string{"../x", "a//b", "a/./b", "/etc/passwd", ".git/config", "src/.git", "a\x00b", "a/"} {
		_, err := f.files.ListFolder(t.Context(), connect.NewRequest(&lgtmv1.ListFolderRequest{Checkout: agentRef(lead), Path: path}))
		wantCode(t, err, connect.CodeInvalidArgument, "The path is not valid.")
	}
	_, err := f.files.ListFolder(t.Context(), connect.NewRequest(&lgtmv1.ListFolderRequest{Checkout: agentRef("0190a000-0000-7000-8000-0000000000ff")}))
	wantCode(t, err, connect.CodeNotFound, "")
	_, err = f.files.ListFolder(t.Context(), connect.NewRequest(&lgtmv1.ListFolderRequest{Checkout: folderRef("f9")}))
	wantCode(t, err, connect.CodeNotFound, "")
	if calls := f.machines.took(); len(calls) != 0 {
		t.Fatalf("A refused call reached the machine: %v", calls)
	}

	// A valid read of the main checkout reaches its machine with the folder's path.
	f.machines.answer = reply(&linkv1.CallReply{Result: &linkv1.CallReply_ListFolder{ListFolder: &linkv1.ListFolderReply{
		Entries: []*linkv1.FolderEntry{{Name: "src", Kind: linkv1.EntryKind_ENTRY_KIND_FOLDER, Mark: linkv1.GitMark_GIT_MARK_MODIFIED}}}}})
	res, err := f.files.ListFolder(t.Context(), connect.NewRequest(&lgtmv1.ListFolderRequest{Checkout: folderRef(mainCheck), Path: "docs/notes"}))
	if err != nil || len(res.Msg.GetEntries()) != 1 || res.Msg.GetEntries()[0].GetMark() != lgtmv1.FileMark_FILE_MARK_MODIFIED {
		t.Fatalf("The listing of the main checkout is %v and %v.", res, err)
	}
	call := f.machines.took()[0]
	if call.machineID != machine || call.req.Call.GetCheckoutPath() != "/work/shop" || call.req.Call.GetChanges() ||
		call.req.Call.GetListFolder().GetPath() != "docs/notes" {
		t.Fatalf("The machine received %v.", call)
	}
}

// The main checkout refuses every change with "The main checkout is read-only here.", before any
// machine call.
func TestMainCheckoutIsReadOnly(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	const sentence = "The main checkout is read-only here."
	_, err := f.files.WriteFile(t.Context(), keyed(f, &lgtmv1.WriteFileRequest{Checkout: folderRef(mainCheck), Path: "a.txt", BaseSha256: make([]byte, 32), Text: "x"}))
	wantCode(t, err, connect.CodeFailedPrecondition, sentence)
	_, err = f.files.CreateEntry(t.Context(), keyed(f, &lgtmv1.CreateEntryRequest{Checkout: folderRef(mainCheck), Path: "b.txt", Kind: lgtmv1.FileEntryKind_FILE_ENTRY_KIND_FILE}))
	wantCode(t, err, connect.CodeFailedPrecondition, sentence)
	_, err = f.files.DeleteEntry(t.Context(), keyed(f, &lgtmv1.DeleteEntryRequest{Checkout: folderRef(mainCheck), Path: "b.txt"}))
	wantCode(t, err, connect.CodeFailedPrecondition, sentence)
	_, err = f.git.CommitChanges(t.Context(), keyed(f, &lgtmv1.CommitChangesRequest{Checkout: folderRef(mainCheck), Message: "m"}))
	wantCode(t, err, connect.CodeFailedPrecondition, sentence)
	_, err = f.git.StageFiles(t.Context(), keyed(f, &lgtmv1.StageFilesRequest{Checkout: folderRef(mainCheck), All: true}))
	wantCode(t, err, connect.CodeFailedPrecondition, sentence)
	if calls := f.machines.took(); len(calls) != 0 {
		t.Fatalf("A change of the main checkout reached the machine: %v", calls)
	}
}

// A save carries the text and the digest the owner opened, as a changing call under the receipt's
// identifier, and the agent of the worktree hears of it. A file that changed since is refused.
// Creating, renaming and deleting tell the agent too, and their refusals have their sentences.
func TestChangesTellTheAgentAndRefusalsMap(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.machines.answer = reply(&linkv1.CallReply{Result: &linkv1.CallReply_WriteFile{WriteFile: &linkv1.WriteFileReply{Sha256: bytes.Repeat([]byte{7}, 32)}}})
	base := bytes.Repeat([]byte{1}, 32)
	res, err := f.files.WriteFile(t.Context(), keyed(f, &lgtmv1.WriteFileRequest{Checkout: agentRef(worker), Path: "src/a.go", BaseSha256: base, Text: "package a\n"}))
	if err != nil || !bytes.Equal(res.Msg.GetSha256(), bytes.Repeat([]byte{7}, 32)) {
		t.Fatalf("The save returned %v and %v.", res, err)
	}
	call := f.machines.took()[0].req
	write := call.Call.GetWriteFile()
	if !call.Call.GetChanges() || len(call.Call.GetCallId()) != 36 || call.Call.GetCheckoutPath() != "/work/trees/builder-1" ||
		write.GetPath() != "src/a.go" || !bytes.Equal(write.GetBaseSha256(), base) || write.GetSize() != 10 || string(call.Upload) != "package a\n" {
		t.Fatalf("The machine received the save as %v.", call)
	}

	f.machines.answer = reply(&linkv1.CallReply{Result: &linkv1.CallReply_CreateEntry{CreateEntry: &linkv1.EntryDone{}}})
	if _, err := f.files.CreateEntry(t.Context(), keyed(f, &lgtmv1.CreateEntryRequest{Checkout: agentRef(worker), Path: "docs", Kind: lgtmv1.FileEntryKind_FILE_ENTRY_KIND_FOLDER})); err != nil {
		t.Fatal(err)
	}
	f.machines.answer = reply(&linkv1.CallReply{Result: &linkv1.CallReply_MoveEntry{MoveEntry: &linkv1.EntryDone{}}})
	if _, err := f.files.RenameEntry(t.Context(), keyed(f, &lgtmv1.RenameEntryRequest{Checkout: agentRef(worker), FromPath: "src/a.go", ToPath: "docs/a.go"})); err != nil {
		t.Fatal(err)
	}
	f.machines.answer = reply(&linkv1.CallReply{Result: &linkv1.CallReply_DeleteEntry{DeleteEntry: &linkv1.EntryDone{}}})
	if _, err := f.files.DeleteEntry(t.Context(), keyed(f, &lgtmv1.DeleteEntryRequest{Checkout: agentRef(worker), Path: "docs", ExpectedEntries: 1})); err != nil {
		t.Fatal(err)
	}
	wantNotices := []string{
		machine + " " + worker + ": The owner changed src/a.go.",
		machine + " " + worker + ": The owner created docs.",
		machine + " " + worker + ": The owner renamed src/a.go to docs/a.go.",
		machine + " " + worker + ": The owner deleted docs.",
	}
	if len(f.machines.notices) != len(wantNotices) {
		t.Fatalf("The agent heard %q, want %q.", f.machines.notices, wantNotices)
	}
	for i := range wantNotices {
		if f.machines.notices[i] != wantNotices[i] {
			t.Fatalf("The agent heard %q, want %q.", f.machines.notices, wantNotices)
		}
	}

	f.machines.answer = refusal(linkv1.CallErrorKind_CALL_ERROR_KIND_CHANGED, "The file changed.")
	_, err = f.files.WriteFile(t.Context(), keyed(f, &lgtmv1.WriteFileRequest{Checkout: agentRef(worker), Path: "src/a.go", BaseSha256: base, Text: "x"}))
	wantCode(t, err, connect.CodeAborted, "The file changed since you opened it.")
	f.machines.answer = refusal(linkv1.CallErrorKind_CALL_ERROR_KIND_EXISTS, "Exists.")
	_, err = f.files.CreateEntry(t.Context(), keyed(f, &lgtmv1.CreateEntryRequest{Checkout: agentRef(worker), Path: "docs", Kind: lgtmv1.FileEntryKind_FILE_ENTRY_KIND_FILE}))
	wantCode(t, err, connect.CodeAlreadyExists, "The path already exists.")
	f.machines.answer = refusal(linkv1.CallErrorKind_CALL_ERROR_KIND_FOLDER_CHANGED, "Changed.")
	_, err = f.files.DeleteEntry(t.Context(), keyed(f, &lgtmv1.DeleteEntryRequest{Checkout: agentRef(worker), Path: "docs", ExpectedEntries: 3}))
	wantCode(t, err, connect.CodeAborted, "The folder changed since you opened it.")
	f.machines.answer = refusal(linkv1.CallErrorKind_CALL_ERROR_KIND_OUTSIDE, "Outside.")
	_, err = f.files.RenameEntry(t.Context(), keyed(f, &lgtmv1.RenameEntryRequest{Checkout: agentRef(worker), FromPath: "a", ToPath: "link/b"}))
	wantCode(t, err, connect.CodeInvalidArgument, "The path is not valid.")
	if len(f.machines.notices) != len(wantNotices) {
		t.Fatalf("A refused change sent a notice: %q", f.machines.notices)
	}
}

// The blockers of an integration are a working agent of the team, a claimed or reviewed task of
// its sprints, a working project lead, and a change in the lead's worktree. IntegrateTeam with a
// blocker is refused, and without one merges the team's branch into the lead's worktree without
// fast-forward, and the lead hears of it.
func TestIntegrationBlockers(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	status := func(changes ...*linkv1.GitChange) func(machineCall) (machinecalls.Result, error) {
		return func(call machineCall) (machinecalls.Result, error) {
			if call.req.Call.GetGitStatus() == nil {
				return machinecalls.Result{Reply: &linkv1.CallReply{Result: &linkv1.CallReply_GitMergeRef{GitMergeRef: &linkv1.GitMergeReply{
					Outcome: linkv1.GitMergeOutcome_GIT_MERGE_OUTCOME_MERGED, Commit: "c0ffee"}}}}, nil
			}
			return machinecalls.Result{Reply: &linkv1.CallReply{Result: &linkv1.CallReply_GitStatus{GitStatus: &linkv1.GitStatusReply{Changes: changes}}}}, nil
		}
	}
	check := func() []string {
		t.Helper()
		res, err := f.git.CheckIntegration(t.Context(), connect.NewRequest(&lgtmv1.CheckIntegrationRequest{TeamId: teamLead}))
		if err != nil {
			t.Fatal(err)
		}
		return res.Msg.GetBlockers()
	}

	f.machines.answer = status()
	if blockers := check(); len(blockers) != 0 {
		t.Fatalf("An idle team has blockers %q.", blockers)
	}
	f.exec(`UPDATE agents SET state = 'working' WHERE id IN ($1, $2)`, worker, lead)
	f.exec(`UPDATE tasks SET state = 'review' WHERE id = 't1'`)
	f.machines.answer = status(&linkv1.GitChange{Path: "a.go", Index: " ", Worktree: "M"})
	if blockers := check(); len(blockers) != 4 {
		t.Fatalf("The team has blockers %q, want four.", blockers)
	}
	_, err := f.git.IntegrateTeam(t.Context(), keyed(f, &lgtmv1.IntegrateTeamRequest{TeamId: teamLead}))
	wantCode(t, err, connect.CodeFailedPrecondition, "The team cannot be integrated yet.")

	f.exec(`UPDATE agents SET state = 'idle'`)
	f.exec(`UPDATE tasks SET state = 'done' WHERE id = 't1'`)
	f.machines.answer = status()
	before := len(f.machines.took())
	res, err := f.git.IntegrateTeam(t.Context(), keyed(f, &lgtmv1.IntegrateTeamRequest{TeamId: teamLead}))
	if err != nil || res.Msg.GetResult().GetOutcome() != lgtmv1.GitMergeOutcome_GIT_MERGE_OUTCOME_MERGED {
		t.Fatalf("The integration returned %v and %v.", res, err)
	}
	var merge *machinecalls.Request
	for _, call := range f.machines.took()[before:] {
		if call.req.Call.GetGitMergeRef() != nil {
			merge = &call.req
		}
	}
	if merge == nil || merge.Call.GetCheckoutPath() != "/work/trees/lead" || !merge.Call.GetChanges() ||
		merge.Call.GetGitMergeRef().GetRef() != "lgtm/checkout-flow-team-1" || !merge.Call.GetGitMergeRef().GetNoFastForward() {
		t.Fatalf("The machine received the integration as %v.", merge)
	}
	if n := len(f.machines.notices); n != 1 || f.machines.notices[0][:len(machine)+1+len(lead)] != machine+" "+lead {
		t.Fatalf("The lead heard %q, want one notice of the integration.", f.machines.notices)
	}
}
