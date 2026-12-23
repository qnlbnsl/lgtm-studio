package labels

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machinecalls"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/requests"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest/migrated"
)

// sentCommand is a command that the part stored for a machine.
type sentCommand struct {
	machineID string
	command   *linkv1.Command
}

type commandsDouble struct {
	mu   sync.Mutex
	sent []sentCommand
}

func (c *commandsDouble) EnqueueCommand(_ context.Context, _ *store.Tx, machineID string, command *linkv1.Command, _ time.Duration) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.sent = append(c.sent, sentCommand{machineID, proto.CloneOf(command)})
	return "command", nil
}

// take returns the commands stored since the last take.
func (c *commandsDouble) take() []sentCommand {
	c.mu.Lock()
	defer c.mu.Unlock()
	sent := c.sent
	c.sent = nil
	return sent
}

// machinesDouble answers machine calls in place of the runners.
type machinesDouble struct {
	mu     sync.Mutex
	online map[string]bool
	calls  []sentCall
	answer func(*linkv1.MachineCall) *linkv1.CallReply
}

type sentCall struct {
	machineID string
	call      *linkv1.MachineCall
}

func (m *machinesDouble) Call(_ context.Context, machineID string, req machinecalls.Request) (machinecalls.Result, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.calls = append(m.calls, sentCall{machineID, proto.CloneOf(req.Call)})
	if m.answer == nil {
		return machinecalls.Result{}, errors.New("The fixture has no answer.")
	}
	return machinecalls.Result{Reply: m.answer(req.Call)}, nil
}

func (m *machinesDouble) Online(machineID string) bool { return m.online[machineID] }

func (m *machinesDouble) took() []sentCall {
	m.mu.Lock()
	defer m.mu.Unlock()
	calls := m.calls
	m.calls = nil
	return calls
}

type callIDsDouble struct{}

func (callIDsDouble) CallID(_ context.Context, header http.Header, _ string, _ proto.Message) (string, error) {
	if header.Get(store.RequestKeyHeader) == "" {
		return "", connect.NewError(connect.CodeInvalidArgument, store.ErrInvalidRequestKey)
	}
	return "0190a000-0000-7000-8000-0000000000c1", nil
}

// fileServiceDouble is the checkouts' FileService, which lists a folder from a fixed table.
type fileServiceDouble struct {
	lgtmv1connect.UnimplementedFileServiceHandler
	folders map[string][]*lgtmv1.FileEntry
}

func (d *fileServiceDouble) ListFolder(_ context.Context, req *connect.Request[lgtmv1.ListFolderRequest]) (*connect.Response[lgtmv1.ListFolderResponse], error) {
	var entries []*lgtmv1.FileEntry
	for _, entry := range d.folders[req.Msg.GetPath()] {
		entries = append(entries, proto.CloneOf(entry))
	}
	return connect.NewResponse(&lgtmv1.ListFolderResponse{Entries: entries}), nil
}

// The fixture holds repository r1 with its main checkout f1 on machine one and f2 on machine two,
// and a project of r1 whose lead works on machine one.
type fixture struct {
	db       *store.Store
	commands *commandsDouble
	machines *machinesDouble
	service  *Service
	files    lgtmv1connect.FileServiceHandler
	inner    *fileServiceDouble
	one, two string
	lead     string
	keys     int
}

const (
	repository = "r1"
	folderOne  = "f1"
	folderTwo  = "f2"
	pathOne    = "/work/shop"
	pathTwo    = "/srv/shop"
)

func newFixture(t *testing.T) *fixture {
	t.Helper()
	db := migrated.NewStore(t, "labels", auth.Migrations(), machines.Migrations(), link.Migrations(), projects.Migrations(),
		agents.Migrations(), requests.Migrations(), Migrations())
	registry := machines.NewRegistry()
	f := &fixture{db: db, commands: &commandsDouble{}, machines: &machinesDouble{online: map[string]bool{}},
		inner: &fileServiceDouble{folders: map[string][]*lgtmv1.FileEntry{}}}
	var err error
	if f.lead, err = store.NewID(); err != nil {
		t.Fatal(err)
	}
	project, start, run := mustID(t), mustID(t), mustID(t)
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		for _, id := range []*string{&f.one, &f.two} {
			machine, err := registry.CreateWaiting(ctx, tx, machines.NewMachine{
				PublicKey: make([]byte, 32), HostName: "Scripted machine", TokenID: mustID(t),
			})
			if err != nil {
				return err
			}
			if err := registry.SetApproved(ctx, tx, machine.ID, machine.ID); err != nil {
				return err
			}
			*id = machine.ID
		}
		statements := []struct {
			sql  string
			args []any
		}{
			{`INSERT INTO repositories (id, name, main_branch, remote_omitted) VALUES ($1, 'Shop', 'main', false)`, []any{repository}},
			{`INSERT INTO repository_folders (id, repository_id, machine_id, resolved_path) VALUES ($1, $2, $3, $4), ($5, $2, $6, $7)`,
				[]any{folderOne, repository, f.one, pathOne, folderTwo, f.two, pathTwo}},
			{`INSERT INTO projects (id, repository_id, folder_id, machine_id, lead_agent_id, name, goal)
VALUES ($1, $2, $3, $4, $5, 'Checkout flow', 'The goal.')`, []any{project, repository, folderOne, f.one, f.lead}},
			{`INSERT INTO agents (id, project_id, machine_id, name, harness, permission_level, state, created_at,
    last_turn, holds_folder, start_id, last_item_number, thread_revision, state_thread_revision, role)
VALUES ($1, $2, $3, 'Project lead', 'claude', 3, 'starting', transaction_timestamp(), 1, false, $4, 1, 1, 1, 'lead')`,
				[]any{f.lead, project, f.one, start}},
			{`INSERT INTO thread_items (agent_id, number, turn, began_at, revision, kind, text)
VALUES ($1, 1, 1, transaction_timestamp(), 1, 'user', 'The goal.')`, []any{f.lead}},
			{`UPDATE agents SET state = 'working', run_id = $2, session_id = 'scripted-session', started_at = transaction_timestamp(),
    active_turn = 1, failure_before_start = false WHERE id = $1`, []any{f.lead, run}},
		}
		for _, statement := range statements {
			if _, err := tx.Exec(ctx, statement.sql, statement.args...); err != nil {
				return err
			}
		}
		return nil
	})
	requestService := requests.NewService(db, nil, registry, nil, nil, t.Context())
	f.service = New(Options{
		Store: db, Commands: f.commands, Machines: f.machines, CallIDs: callIDsDouble{}, Requests: requestService,
		Lock: func(ctx context.Context, tx *store.Tx, machineID string) (bool, error) {
			machine, err := registry.Lock(ctx, tx, machineID)
			if errors.Is(err, machines.ErrNoMachine) {
				return false, nil
			}
			return machine.Approval == machines.ApprovalApproved, err
		},
	})
	f.files = f.service.Files(f.inner)
	return f
}

func mustID(t *testing.T) string {
	t.Helper()
	id, err := store.NewID()
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func (f *fixture) write(t *testing.T, op func(context.Context, *store.Tx) error) {
	t.Helper()
	if err := f.db.Write(t.Context(), op); err != nil {
		t.Fatalf("The fixture's write failed: %v", err)
	}
}

// label sets a label under a new request key.
func (f *fixture) label(t *testing.T, path string, label lgtmv1.FileLabel) error {
	t.Helper()
	f.keys++
	req := connect.NewRequest(&lgtmv1.SetFileLabelRequest{RepositoryId: repository, Path: path, Label: label})
	req.Header().Set(store.RequestKeyHeader, "key-"+strconv.Itoa(f.keys))
	_, err := f.files.SetFileLabel(t.Context(), req)
	return err
}

func requireCode(t *testing.T, err error, code connect.Code, sentence string) {
	t.Helper()
	var ce *connect.Error
	if !errors.As(err, &ce) || ce.Code() != code || (sentence != "" && ce.Message() != sentence) {
		t.Fatalf("The call returned %v, want %v with %q.", err, code, sentence)
	}
}

// requireSent checks that FileLabels of the revision with the paths reached each folder's machine.
func requireSent(t *testing.T, sent []sentCommand, want map[string]string, revision uint64, paths ...*linkv1.LabeledPath) {
	t.Helper()
	if len(sent) != len(want) {
		t.Fatalf("%d commands were stored, want %d: %v", len(sent), len(want), sent)
	}
	for _, s := range sent {
		labels := s.command.GetFileLabels()
		// The machine knows no folder identifiers, so the command names the folder's path too.
		folderPath := map[string]string{folderOne: pathOne, folderTwo: pathTwo}[labels.GetFolderId()]
		if labels == nil || want[s.machineID] != labels.GetFolderId() || labels.GetRevision() != revision ||
			labels.GetCheckoutPath() != folderPath ||
			!slices.EqualFunc(labels.GetPaths(), paths, func(a, b *linkv1.LabeledPath) bool { return proto.Equal(a, b) }) {
			t.Errorf("Machine %s got %v, want folder %s at revision %d with %v.", s.machineID, labels, want[s.machineID], revision, paths)
		}
	}
}

func labelled(path string, label linkv1.FileLabel) *linkv1.LabeledPath {
	return &linkv1.LabeledPath{Path: path, Label: label}
}

// A label belongs to a path of the repository. Each change raises the revision and sends every label
// to each machine that holds a folder of the repository; a label that does not change sends nothing.
// A scratch label asks an online machine whether Git tracks the path, and a tracked path is refused
// with "The file is in Git." Removing a label sends the rest. A call needs a request key, a valid
// path and a known repository.
func TestSetFileLabel(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	both := map[string]string{f.one: folderOne, f.two: folderTwo}

	req := connect.NewRequest(&lgtmv1.SetFileLabelRequest{RepositoryId: repository, Path: "notes/private.md", Label: lgtmv1.FileLabel_FILE_LABEL_PERSONAL})
	if _, err := f.files.SetFileLabel(t.Context(), req); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("A label without a request key returned %v.", err)
	}
	if err := f.label(t, "notes/private.md", lgtmv1.FileLabel_FILE_LABEL_PERSONAL); err != nil {
		t.Fatalf("The personal label was refused: %v", err)
	}
	requireSent(t, f.commands.take(), both, 1, labelled("notes/private.md", linkv1.FileLabel_FILE_LABEL_PERSONAL))
	if err := f.label(t, "notes/private.md", lgtmv1.FileLabel_FILE_LABEL_PERSONAL); err != nil {
		t.Fatalf("The same label again was refused: %v", err)
	}
	if sent := f.commands.take(); len(sent) != 0 {
		t.Errorf("An unchanged label stored %v.", sent)
	}

	// Machine two is online, so it answers whether Git tracks the path.
	f.machines.online[f.two] = true
	f.machines.answer = func(call *linkv1.MachineCall) *linkv1.CallReply {
		entries := map[string][]*linkv1.FolderEntry{
			"":    {{Name: "scratch", Kind: linkv1.EntryKind_ENTRY_KIND_FOLDER, Mark: linkv1.GitMark_GIT_MARK_UNTRACKED}},
			"src": {{Name: "main.go", Kind: linkv1.EntryKind_ENTRY_KIND_FILE, Mark: linkv1.GitMark_GIT_MARK_CLEAN}},
		}[call.GetListFolder().GetPath()]
		return &linkv1.CallReply{Result: &linkv1.CallReply_ListFolder{ListFolder: &linkv1.ListFolderReply{Entries: entries}}}
	}
	requireCode(t, f.label(t, "src/main.go", lgtmv1.FileLabel_FILE_LABEL_SCRATCH), connect.CodeFailedPrecondition, sentenceInGit)
	calls := f.machines.took()
	if len(calls) != 1 || calls[0].machineID != f.two || calls[0].call.GetCheckoutPath() != pathTwo || calls[0].call.GetListFolder().GetPath() != "src" {
		t.Errorf("The tracked check sent %v, want a listing of src in the main checkout of machine two.", calls)
	}
	if sent := f.commands.take(); len(sent) != 0 {
		t.Errorf("A refused label stored %v.", sent)
	}
	if err := f.label(t, "scratch", lgtmv1.FileLabel_FILE_LABEL_SCRATCH); err != nil {
		t.Fatalf("The scratch label on an untracked folder was refused: %v", err)
	}
	requireSent(t, f.commands.take(), both, 2,
		labelled("notes/private.md", linkv1.FileLabel_FILE_LABEL_PERSONAL), labelled("scratch", linkv1.FileLabel_FILE_LABEL_SCRATCH))

	if err := f.label(t, "notes/private.md", lgtmv1.FileLabel_FILE_LABEL_UNSPECIFIED); err != nil {
		t.Fatalf("Removing the label was refused: %v", err)
	}
	requireSent(t, f.commands.take(), both, 3, labelled("scratch", linkv1.FileLabel_FILE_LABEL_SCRATCH))

	requireCode(t, f.label(t, "notes/../secret", lgtmv1.FileLabel_FILE_LABEL_PERSONAL), connect.CodeInvalidArgument, sentencePath)
	requireCode(t, f.label(t, ".git/config", lgtmv1.FileLabel_FILE_LABEL_PERSONAL), connect.CodeInvalidArgument, sentencePath)
	unknown := connect.NewRequest(&lgtmv1.SetFileLabelRequest{RepositoryId: "r9", Path: "a", Label: lgtmv1.FileLabel_FILE_LABEL_PERSONAL})
	unknown.Header().Set(store.RequestKeyHeader, "unknown-repository")
	_, err := f.files.SetFileLabel(t.Context(), unknown)
	requireCode(t, err, connect.CodeNotFound, sentenceNoRepository)

	// Without an online machine, a scratch label cannot be checked.
	f.machines.online[f.two] = false
	requireCode(t, f.label(t, "tmp", lgtmv1.FileLabel_FILE_LABEL_SCRATCH), connect.CodeUnavailable, sentenceNotConnected)
}

// After a Welcome, each folder of the machine whose repository has a revision receives FileLabels
// with the current revision. A machine whose repositories never had labels receives nothing.
func TestLabelsAfterWelcome(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	admit := func(machineID string) []sentCommand {
		t.Helper()
		f.write(t, func(ctx context.Context, tx *store.Tx) error {
			return f.service.streamAdmitted(ctx, tx, link.Admission{MachineID: machineID, Ready: true})
		})
		return f.commands.take()
	}
	if sent := admit(f.two); len(sent) != 0 {
		t.Fatalf("A repository without labels sent %v.", sent)
	}
	if err := f.label(t, "notes", lgtmv1.FileLabel_FILE_LABEL_PERSONAL); err != nil {
		t.Fatal(err)
	}
	f.commands.take()
	requireSent(t, admit(f.two), map[string]string{f.two: folderTwo}, 1, labelled("notes", linkv1.FileLabel_FILE_LABEL_PERSONAL))
}

// A listing gives each entry the label that covers it: its own, or a folder's above it, in every
// checkout of the repository.
func TestListFolderCarriesLabels(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.inner.folders[""] = []*lgtmv1.FileEntry{
		{Name: "notes", Kind: lgtmv1.FileEntryKind_FILE_ENTRY_KIND_FOLDER},
		{Name: "readme.md", Kind: lgtmv1.FileEntryKind_FILE_ENTRY_KIND_FILE, Tracked: true},
	}
	f.inner.folders["notes"] = []*lgtmv1.FileEntry{{Name: "private.md", Kind: lgtmv1.FileEntryKind_FILE_ENTRY_KIND_FILE, Tracked: true}}
	if err := f.label(t, "notes", lgtmv1.FileLabel_FILE_LABEL_PERSONAL); err != nil {
		t.Fatal(err)
	}
	list := func(ref *lgtmv1.CheckoutRef, folder string) map[string]lgtmv1.FileLabel {
		t.Helper()
		res, err := f.files.ListFolder(t.Context(), connect.NewRequest(&lgtmv1.ListFolderRequest{Checkout: ref, Path: folder}))
		if err != nil {
			t.Fatalf("The listing failed: %v", err)
		}
		got := map[string]lgtmv1.FileLabel{}
		for _, entry := range res.Msg.GetEntries() {
			got[entry.GetName()] = entry.GetLabel()
		}
		return got
	}
	worktree := &lgtmv1.CheckoutRef{Place: &lgtmv1.CheckoutRef_AgentId{AgentId: f.lead}}
	main := &lgtmv1.CheckoutRef{Place: &lgtmv1.CheckoutRef_FolderId{FolderId: folderTwo}}
	for _, ref := range []*lgtmv1.CheckoutRef{worktree, main} {
		root := list(ref, "")
		if root["notes"] != lgtmv1.FileLabel_FILE_LABEL_PERSONAL || root["readme.md"] != lgtmv1.FileLabel_FILE_LABEL_UNSPECIFIED {
			t.Errorf("The root of %v lists the labels %v.", ref, root)
		}
		if inside := list(ref, "notes"); inside["private.md"] != lgtmv1.FileLabel_FILE_LABEL_PERSONAL {
			t.Errorf("The folder notes of %v lists the labels %v.", ref, inside)
		}
	}
}

// The tool request_personal_file: a path that is not labelled "Personal" is refused. A personal
// path stores one open request of the action "Personal file" and tells the agent that the owner was
// asked, also when it calls again. After "Allow once" the next call returns the path for the
// runner's copy, once; the call after it asks again. After "Deny" the next call is refused.
func TestRequestPersonalFile(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	if err := f.label(t, "notes", lgtmv1.FileLabel_FILE_LABEL_PERSONAL); err != nil {
		t.Fatal(err)
	}
	call := func(path string) (*linkv1.RequestPersonalFileResult, *agents.WorkerRefusal) {
		t.Helper()
		var result *linkv1.RequestPersonalFileResult
		var refusal *agents.WorkerRefusal
		f.write(t, func(ctx context.Context, tx *store.Tx) error {
			var err error
			result, err = f.service.RequestPersonalFile(ctx, tx, f.one, f.lead, &linkv1.RequestPersonalFileRequest{Path: path})
			if errors.As(err, &refusal) {
				return nil
			}
			return err
		})
		return result, refusal
	}
	openRequests := func() []string {
		t.Helper()
		var ids []string
		err := f.db.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
			rows, err := tx.Query(ctx, `SELECT id FROM requests WHERE open AND action = 8 AND by_tool AND agent_id = $1`, f.lead)
			if err != nil {
				return err
			}
			defer rows.Close()
			for rows.Next() {
				var id string
				if err := rows.Scan(&id); err != nil {
					return err
				}
				ids = append(ids, id)
			}
			return rows.Err()
		})
		if err != nil {
			t.Fatal(err)
		}
		return ids
	}
	closeAs := func(id string, outcome lgtmv1.RequestOutcome) {
		t.Helper()
		f.write(t, func(ctx context.Context, tx *store.Tx) error {
			_, err := tx.Exec(ctx, `UPDATE requests SET open = false, outcome = $2, closed_at = transaction_timestamp() WHERE id = $1`, id, int16(outcome))
			return err
		})
	}

	if _, refusal := call("readme.md"); refusal == nil || refusal.Kind != linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST ||
		refusal.Sentence != sentenceNotPersonal {
		t.Fatalf("A path without the label returned %v.", refusal)
	}
	if _, refusal := call("notes/../x"); refusal == nil || refusal.Sentence != sentencePath {
		t.Fatalf("An invalid path returned %v.", refusal)
	}
	_, refusal := call("notes/private.md")
	asked := sentenceAskedPrefix + "notes/private.md" + sentenceAskedSuffix
	if refusal == nil || refusal.Sentence != asked {
		t.Fatalf("The first call returned %v, want %q.", refusal, asked)
	}
	first := openRequests()
	if len(first) != 1 {
		t.Fatalf("The first call opened %d requests.", len(first))
	}
	if _, refusal := call("notes/private.md"); refusal == nil || refusal.Sentence != asked || len(openRequests()) != 1 {
		t.Fatalf("A call while the owner decides returned %v with %d open requests.", refusal, len(openRequests()))
	}

	closeAs(first[0], lgtmv1.RequestOutcome_REQUEST_OUTCOME_ALLOWED)
	result, refusal := call("notes/private.md")
	if refusal != nil || result.GetCopyPath() != "notes/private.md" {
		t.Fatalf("The call after Allow once returned %v and %v.", result, refusal)
	}
	if _, refusal := call("notes/private.md"); refusal == nil || refusal.Sentence != asked || len(openRequests()) != 1 {
		t.Fatalf("A call after the copy returned %v, want a new request.", refusal)
	}
	closeAs(openRequests()[0], lgtmv1.RequestOutcome_REQUEST_OUTCOME_DENIED)
	if _, refusal := call("notes/private.md"); refusal == nil || refusal.Sentence != sentenceDeniedPrefix+"notes/private.md." {
		t.Fatalf("The call after Deny returned %v.", refusal)
	}
}

// The archive calls reach the folder of the checkout's repository on the checkout's machine: the
// folder itself, or the main checkout on an agent's machine. Each names that attached folder by its
// target, so the runner resolves the archive by the attachment (review of issue 2033). A restore
// carries the identifier of its receipt, and a path that is taken is refused.
func TestArchiveCalls(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	changed := time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC)
	f.machines.answer = func(call *linkv1.MachineCall) *linkv1.CallReply {
		switch {
		case call.GetListArchive() != nil:
			return &linkv1.CallReply{Result: &linkv1.CallReply_ListArchive{ListArchive: &linkv1.ListArchiveReply{
				Files: []*linkv1.ArchivedFile{{Path: "scratch/run.log", Size: 12, ChangedAt: timestamppb.New(changed)}},
			}}}
		case call.GetRestoreArchived().GetPath() == "scratch/taken.log":
			return &linkv1.CallReply{Result: &linkv1.CallReply_Error{Error: &linkv1.CallError{Kind: linkv1.CallErrorKind_CALL_ERROR_KIND_EXISTS}}}
		default:
			return &linkv1.CallReply{Result: &linkv1.CallReply_RestoreArchived{RestoreArchived: &linkv1.EntryDone{}}}
		}
	}
	for ref, want := range map[*lgtmv1.CheckoutRef]sentCall{
		{Place: &lgtmv1.CheckoutRef_FolderId{FolderId: folderTwo}}: {machineID: f.two, call: archiveCall(pathTwo, folderTwo)},
		{Place: &lgtmv1.CheckoutRef_AgentId{AgentId: f.lead}}:      {machineID: f.one, call: archiveCall(pathOne, folderOne)},
	} {
		res, err := f.files.ListArchive(t.Context(), connect.NewRequest(&lgtmv1.ListArchiveRequest{Checkout: ref}))
		if err != nil || len(res.Msg.GetFiles()) != 1 || res.Msg.GetFiles()[0].GetPath() != "scratch/run.log" ||
			!res.Msg.GetFiles()[0].GetChangedAt().AsTime().Equal(changed) {
			t.Fatalf("The archive of %v listed %v: %v", ref, res, err)
		}
		calls := f.machines.took()
		if len(calls) != 1 || calls[0].machineID != want.machineID || calls[0].call.GetCheckoutPath() != want.call.GetCheckoutPath() ||
			!attachedTo(calls[0].call.GetListArchive().GetFolderTarget(), want.call.GetListArchive().GetFolderTarget().GetFolderId()) {
			t.Errorf("The archive of %v was asked as %v, want %v.", ref, calls, want)
		}
	}

	restore := func(path, key string) error {
		req := connect.NewRequest(&lgtmv1.RestoreArchivedRequest{Checkout: &lgtmv1.CheckoutRef{Place: &lgtmv1.CheckoutRef_FolderId{FolderId: folderOne}}, Path: path})
		if key != "" {
			req.Header().Set(store.RequestKeyHeader, key)
		}
		_, err := f.files.RestoreArchived(t.Context(), req)
		return err
	}
	if err := restore("scratch/run.log", ""); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("A restore without a request key returned %v.", err)
	}
	f.machines.took()
	if err := restore("scratch/run.log", "restore-1"); err != nil {
		t.Fatalf("The restore failed: %v", err)
	}
	calls := f.machines.took()
	if len(calls) != 1 || !calls[0].call.GetChanges() || calls[0].call.GetCallId() == "" ||
		calls[0].call.GetRestoreArchived().GetPath() != "scratch/run.log" || calls[0].call.GetCheckoutPath() != pathOne ||
		!attachedTo(calls[0].call.GetRestoreArchived().GetFolderTarget(), folderOne) {
		t.Errorf("The restore sent %v.", calls)
	}
	requireCode(t, restore("scratch/taken.log", "restore-2"), connect.CodeAlreadyExists, sentenceExists)
	requireCode(t, restore("../x", "restore-3"), connect.CodeInvalidArgument, sentencePath)
}

// archiveCall is the list of the archive of the attached folder id at path.
func archiveCall(path, id string) *linkv1.MachineCall {
	return &linkv1.MachineCall{CheckoutPath: path, Kind: &linkv1.MachineCall_ListArchive{ListArchive: &linkv1.ListArchive{
		FolderTarget: &linkv1.FolderTarget{Kind: linkv1.FolderTargetKind_FOLDER_TARGET_KIND_ATTACHED, FolderId: id},
	}}}
}

// attachedTo says whether target names the attached folder id.
func attachedTo(target *linkv1.FolderTarget, id string) bool {
	return target.GetKind() == linkv1.FolderTargetKind_FOLDER_TARGET_KIND_ATTACHED && target.GetFolderId() == id
}
