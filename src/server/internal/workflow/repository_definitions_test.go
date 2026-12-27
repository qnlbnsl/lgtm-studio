package workflow_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machinecalls"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow/workflowtest"
)

// checkoutMachine answers the machine calls for one checkout from memory.
type checkoutMachine struct {
	files   map[string]string
	commits map[string]map[string]string
	head    string
	// written runs after each write, as another program that edits the checkout.
	// kept is the file that the runner names when it refuses a write.
	kept    string
	written func(path string)
}

func (m *checkoutMachine) Online(string) bool { return true }

func (m *checkoutMachine) commit(id string) {
	m.commits[id], m.head = maps.Clone(m.files), id
}

// checkout takes a commit into the checkout, as a branch switch does.
func (m *checkoutMachine) checkout(id string) {
	m.files, m.head = maps.Clone(m.commits[id]), id
}

func (m *checkoutMachine) Call(_ context.Context, _ string, req machinecalls.Request) (machinecalls.Result, error) {
	failed := func(kind linkv1.CallErrorKind) (machinecalls.Result, error) {
		return machinecalls.Result{Reply: &linkv1.CallReply{Result: &linkv1.CallReply_Error{Error: &linkv1.CallError{Kind: kind}}}}, nil
	}
	at := func(commit string) map[string]string {
		if commit == "" {
			return m.files
		}
		return m.commits[commit]
	}
	reply, data := &linkv1.CallReply{}, []byte(nil)
	switch call := req.Call.GetKind().(type) {
	case *linkv1.MachineCall_GitStatus:
		reply.Result = &linkv1.CallReply_GitStatus{GitStatus: &linkv1.GitStatusReply{Head: m.head}}
	case *linkv1.MachineCall_ListFolder:
		list, seen := &linkv1.ListFolderReply{}, map[string]bool{}
		for path := range at(call.ListFolder.GetCommit()) {
			rest, ok := strings.CutPrefix(path, call.ListFolder.GetPath()+"/")
			if !ok {
				continue
			}
			name, _, folder := strings.Cut(rest, "/")
			if seen[name] {
				continue
			}
			seen[name] = true
			kind := linkv1.EntryKind_ENTRY_KIND_FILE
			if folder {
				kind = linkv1.EntryKind_ENTRY_KIND_FOLDER
			}
			list.Entries = append(list.Entries, &linkv1.FolderEntry{Name: name, Kind: kind})
		}
		reply.Result = &linkv1.CallReply_ListFolder{ListFolder: list}
	case *linkv1.MachineCall_ReadFile:
		text, ok := at(call.ReadFile.GetCommit())[call.ReadFile.GetPath()]
		if !ok {
			return failed(linkv1.CallErrorKind_CALL_ERROR_KIND_NOT_FOUND)
		}
		data = []byte(text)
		reply.Result = &linkv1.CallReply_ReadFile{ReadFile: &linkv1.FileInfo{Size: uint64(len(data))}}
	case *linkv1.MachineCall_CreateEntry:
		if call.CreateEntry.GetKind() == linkv1.EntryKind_ENTRY_KIND_FILE {
			m.files[call.CreateEntry.GetPath()] = ""
		}
	case *linkv1.MachineCall_WriteFile:
		path := call.WriteFile.GetPath()
		var base []byte
		if text, ok := m.files[path]; ok {
			sum := sha256.Sum256([]byte(text))
			base = sum[:]
		}
		if !bytes.Equal(base, call.WriteFile.GetBaseSha256()) {
			refused, err := failed(linkv1.CallErrorKind_CALL_ERROR_KIND_CHANGED)
			refused.Reply.GetError().KeptFile = m.kept
			return refused, err
		}
		m.files[path] = string(req.Upload)
		if m.written != nil {
			m.written(path)
		}
		reply.Result = &linkv1.CallReply_WriteFile{WriteFile: &linkv1.WriteFileReply{}}
	default:
		return machinecalls.Result{}, fmt.Errorf("the call %T is not answered", call)
	}
	return machinecalls.Result{Reply: reply, Data: data}, nil
}

type repositoryFixture struct {
	*suggestionsFixture
	machine *checkoutMachine
	runs    int
}

const (
	scribeManifest = ".lgtm/agents/scribe/agent.yaml"
	scribePrompt   = ".lgtm/agents/scribe/prompt.md"
)

func newRepositoryFixture(t *testing.T, db *store.Store) *repositoryFixture {
	m := &checkoutMachine{files: map[string]string{}, commits: map[string]map[string]string{}}
	f := &repositoryFixture{suggestionsFixture: newSuggestionsFixtureOn(t, db, m), machine: m}
	workflowtest.Exec(t, db, "CREATE TABLE repository_folders (id text PRIMARY KEY, repository_id text NOT NULL, machine_id text NOT NULL, resolved_path text NOT NULL)")
	workflowtest.Exec(t, db, "ALTER TABLE projects ADD COLUMN folder_id text")
	workflowtest.Exec(t, db, "ALTER TABLE projects ADD COLUMN deleted boolean NOT NULL DEFAULT false")
	workflowtest.Exec(t, db, "INSERT INTO repository_folders VALUES ('folder', 'repository', 'machine', '/checkout')")
	m.commit("start")
	return f
}

var (
	ownScribe = agentRef(webv1.DefinitionScope_DEFINITION_SCOPE_REPOSITORY, "repository", "scribe")
	ownNote   = &webv1.DefinitionRef{Kind: webv1.DefinitionKind_DEFINITION_KIND_WORKFLOW, Scope: webv1.DefinitionScope_DEFINITION_SCOPE_REPOSITORY, RepositoryId: "repository", Id: "note"}
)

func (f *repositoryFixture) key(h interface{ Set(string, string) }) {
	f.keys++
	h.Set("Lgtm-Request-Key", fmt.Sprintf("0198c4a5-1111-7000-8000-%012d", f.keys))
}

// edit saves the profile with a prompt, or the workflow with a name, as the editor does: it checks the
// draft, shows the files, and sends what it showed.
func (f *repositoryFixture) edit(ref *webv1.DefinitionRef, base uint32, text string) (uint32, error) {
	f.t.Helper()
	m := f.drafted(ref, base, text)
	f.check(m)
	return f.send(m)
}

func (f *repositoryFixture) drafted(ref *webv1.DefinitionRef, base uint32, text string) *webv1.SaveDefinitionRequest {
	f.t.Helper()
	m := &webv1.SaveDefinitionRequest{Ref: ref}
	m.Base, m.BaseSha256 = f.base(ref, base)
	if ref.GetKind() == webv1.DefinitionKind_DEFINITION_KIND_AGENT {
		m.Definition = &webv1.SaveDefinitionRequest_Profile{Profile: &webv1.AgentProfile{Id: ref.GetId(), Name: "Scribe", Purpose: "Writes notes", Prompt: text,
			Tools: []string{"return_result"}, Permissions: []string{"repository.read", "repository.write", "result.return"}}}
	} else {
		m.Definition = &webv1.SaveDefinitionRequest_Workflow{Workflow: &webv1.Workflow{Version: 1, Id: ref.GetId(), Name: text,
			Agents: []*webv1.WorkflowAgent{{Id: "main", Profile: "scribe", Folder: webv1.AgentFolder_AGENT_FOLDER_OWN, Work: webv1.AgentWork_AGENT_WORK_BUILD,
				WorkArea: webv1.ModelWorkArea_MODEL_WORK_AREA_BACKEND}},
			Steps: []*webv1.WorkflowStep{{Id: "do", Name: "Do", Agent: "main", Instructions: "Do the work."}}}}
	}
	return m
}

// check shows what the save would write, and binds the save to it.
func (f *repositoryFixture) check(m *webv1.SaveDefinitionRequest) *webv1.CheckDefinitionResponse {
	f.t.Helper()
	check := &webv1.CheckDefinitionRequest{Ref: m.GetRef()}
	if p := m.GetProfile(); p != nil {
		check.Definition = &webv1.CheckDefinitionRequest_Profile{Profile: p}
	} else {
		check.Definition = &webv1.CheckDefinitionRequest_Workflow{Workflow: m.GetWorkflow()}
	}
	reply, err := f.page.CheckDefinition(f.t.Context(), connect.NewRequest(check))
	if err != nil || len(reply.Msg.GetProblems()) != 0 {
		f.t.Fatalf("The check gave %v, %v.", reply, err)
	}
	m.FilesSha256 = reply.Msg.GetFilesSha256()
	return reply.Msg
}

func (f *repositoryFixture) send(m *webv1.SaveDefinitionRequest) (uint32, error) {
	req := connect.NewRequest(m)
	f.key(req.Header())
	reply, err := f.page.SaveDefinition(f.t.Context(), req)
	if err != nil {
		return 0, err
	}
	return reply.Msg.GetVersion(), nil
}

func (f *repositoryFixture) mustEdit(ref *webv1.DefinitionRef, base uint32, text string) {
	f.t.Helper()
	if _, err := f.edit(ref, base, text); err != nil {
		f.t.Fatal(err)
	}
}

func (f *repositoryFixture) entry(ref *webv1.DefinitionRef) *webv1.DefinitionEntry {
	f.t.Helper()
	list, err := f.page.ListDefinitions(f.t.Context(), connect.NewRequest(&webv1.ListDefinitionsRequest{RepositoryId: "repository"}))
	if err != nil {
		f.t.Fatal(err)
	}
	for _, e := range list.Msg.GetEntries() {
		if proto.Equal(e.GetRef(), ref) {
			return e
		}
	}
	f.t.Fatalf("The definition %v is not listed.", ref)
	return nil
}

// expect checks the active and the proposed version, 0 for none, and the commit of the proposed one.
func (f *repositoryFixture) expect(when string, ref *webv1.DefinitionRef, active, proposed uint32, commit string) {
	f.t.Helper()
	e := f.entry(ref)
	if e.GetCurrent().GetVersion() != active || e.GetProposed().GetVersion() != proposed || e.GetProposed().GetSourceCommit() != commit {
		f.t.Fatalf("%s, version %d of %s is active and version %d is proposed at %q, want %d and %d at %q.", when, e.GetCurrent().GetVersion(), ref.GetId(),
			e.GetProposed().GetVersion(), e.GetProposed().GetSourceCommit(), active, proposed, commit)
	}
}

func (f *repositoryFixture) decide(ref *webv1.DefinitionRef, version uint32, decision webv1.DefinitionDecision, shown ...*webv1.DefinitionReplacement) error {
	req := connect.NewRequest(&webv1.DecideDefinitionRequest{Ref: ref, Version: version, Decision: decision, Replaces: shown})
	f.key(req.Header())
	_, err := f.page.DecideDefinition(f.t.Context(), req)
	return err
}

func (f *repositoryFixture) open(ref *webv1.DefinitionRef, version uint32) *webv1.GetDefinitionResponse {
	f.t.Helper()
	reply, err := f.page.GetDefinition(f.t.Context(), connect.NewRequest(&webv1.GetDefinitionRequest{Ref: ref, Version: &version}))
	if err != nil {
		f.t.Fatal(err)
	}
	return reply.Msg
}

// approve approves what the page of the version shows now.
func (f *repositoryFixture) approve(ref *webv1.DefinitionRef, version uint32) error {
	f.t.Helper()
	return f.approveShown(ref, version, f.open(ref, version).GetVersion().GetReplaces())
}

// mustReject rejects what the page of the version shows now.
func (f *repositoryFixture) mustReject(ref *webv1.DefinitionRef, version uint32) {
	f.t.Helper()
	if err := f.decide(ref, version, webv1.DefinitionDecision_DEFINITION_DECISION_REJECT, f.open(ref, version).GetVersion().GetReplaces()...); err != nil {
		f.t.Fatal(err)
	}
}

// write writes the files of a proposal as the page showed them.
func (f *repositoryFixture) write(ref *webv1.DefinitionRef, version uint32, shown *webv1.GetDefinitionResponse) error {
	req := connect.NewRequest(&webv1.WriteDefinitionFilesRequest{Ref: ref, Version: version, FilesSha256: shown.GetFilesSha256()})
	f.key(req.Header())
	_, err := f.page.WriteDefinitionFiles(f.t.Context(), req)
	return err
}

func (f *repositoryFixture) approveShown(ref *webv1.DefinitionRef, version uint32, shown []*webv1.DefinitionReplacement) error {
	return f.decide(ref, version, webv1.DefinitionDecision_DEFINITION_DECISION_APPROVE, shown...)
}

func (f *repositoryFixture) mustApprove(ref *webv1.DefinitionRef, version uint32) {
	f.t.Helper()
	if err := f.approve(ref, version); err != nil {
		f.t.Fatal(err)
	}
}

// publish commits the files, reads them, and approves the version.
func (f *repositoryFixture) publish(ref *webv1.DefinitionRef, version uint32, commit string) {
	f.t.Helper()
	f.machine.commit(commit)
	f.reads(commit, 1)
	f.mustApprove(ref, version)
}

func (f *repositoryFixture) reads(commit string, want int) {
	f.t.Helper()
	if problems := f.readsWith(commit, want); len(problems) != 0 {
		f.t.Fatalf("The commit %s has the problems %q.", commit, problems)
	}
}

// readsWith reads a commit and returns its problems.
func (f *repositoryFixture) readsWith(commit string, want int) []string {
	f.t.Helper()
	req := connect.NewRequest(&webv1.ReadRepositoryDefinitionsRequest{RepositoryId: "repository"})
	f.key(req.Header())
	reply, err := f.page.ReadRepositoryDefinitions(f.t.Context(), req)
	if err != nil {
		f.t.Fatal(err)
	}
	if reply.Msg.GetCommit() != commit || len(reply.Msg.GetProposed()) != want {
		f.t.Fatalf("The reading gave %v, want %d proposed definitions of %s.", reply.Msg, want, commit)
	}
	return reply.Msg.GetProblems()
}

// told starts a run of the workflow and returns the text of its agent, or why no run started.
func (f *repositoryFixture) told(workflowID string) (string, error) {
	f.t.Helper()
	f.runs++
	id := fmt.Sprint("run-", f.runs)
	workflowtest.Exec(f.t, f.db, "INSERT INTO projects (id, repository_id, name) VALUES ($1, 'repository', $1)", id)
	if err := f.db.Write(f.t.Context(), func(ctx context.Context, tx *store.Tx) error { return f.service.OpenRun(ctx, tx, id, workflowID) }); err != nil {
		return "", err
	}
	return f.agent("agent-"+id, id, "main"), nil
}

func refused(t *testing.T, what string, err error, code connect.Code) {
	t.Helper()
	if connect.CodeOf(err) != code {
		t.Fatalf("%s was answered with %v, want %v.", what, err, code)
	}
}

const (
	aborted      = connect.CodeAborted
	precondition = connect.CodeFailedPrecondition
)

// A save of a repository's definition is proposed and writes its files. It takes effect when the
// owner approves the version as a commit has it. The active version stays until then, the next save
// replaces only the proposal, and neither another tab's version nor an edit by hand is overwritten.
func TestRepositorySaveIsProposed(t *testing.T) {
	t.Parallel()
	onBothDatabases(t, func(t *testing.T, db *store.Store) {
		f := newRepositoryFixture(t, db)
		for _, c := range []struct {
			ref  *webv1.DefinitionRef
			path string
		}{{ownScribe, scribePrompt}, {ownNote, ".lgtm/workflows/note.json"}} {
			has := func(text string) bool { return strings.Contains(f.machine.files[c.path], text) }
			first := c.ref.GetId() + "-first"
			f.mustEdit(c.ref, 0, "The first text.")
			if !has("The first text.") {
				t.Fatalf("The save did not write its files: %v", f.machine.files)
			}
			f.expect("After the first save", c.ref, 0, 1, "")
			refused(t, "The approval without a commit", f.approve(c.ref, 1), precondition)
			_, err := f.edit(c.ref, 0, "The text of another tab.")
			refused(t, "The save of another tab", err, aborted)
			f.mustEdit(c.ref, 1, "The second text.")
			f.expect("After the second save", c.ref, 0, 2, "")
			refused(t, "The approval of the replaced version", f.approve(c.ref, 1), precondition)
			f.machine.commit(first)
			f.reads(first, 1)
			f.expect("After the commit", c.ref, 0, 2, first)
			f.mustApprove(c.ref, 2)
			f.expect("After the approval", c.ref, 2, 0, "")

			f.mustEdit(c.ref, 2, "The third text.")
			f.expect("After a save over the active version", c.ref, 2, 3, "")
			_, err = f.edit(c.ref, 2, "The text of another tab.")
			refused(t, "The save over the active version of another tab", err, aborted)
			f.reads(first, 0)
			f.expect("After a reading without a new commit", c.ref, 2, 3, "")
			byHand := strings.Replace(f.machine.files[c.path], "The third text.", "A text by hand.", 1)
			f.machine.files[c.path] = byHand
			_, err = f.edit(c.ref, 3, "The fourth text.")
			refused(t, "The save over an edit by hand", err, aborted)
			if f.machine.files[c.path] != byHand {
				t.Fatal("The save changed an edit by hand.")
			}
			f.expect("After the refused save", c.ref, 2, 3, "")
			// The commit has the text by hand, so that text is proposed and not the one of the save.
			f.machine.commit(first + "-by-hand")
			f.reads(first+"-by-hand", 1)
			f.expect("After the commit of the edit by hand", c.ref, 2, 4, first+"-by-hand")
			refused(t, "The approval of the save that no commit has", f.approve(c.ref, 3), precondition)
			// A rejected proposal leaves its files, and the next save replaces them.
			f.mustReject(c.ref, 4)
			f.mustEdit(c.ref, 2, "The fifth text.")
			if !has("The fifth text.") {
				t.Fatal("The save after the rejection did not write its files.")
			}
			f.expect("After the rejection", c.ref, 2, 5, "")
			f.machine.commit(first + "-fifth")
			f.reads(first+"-fifth", 1)
			f.mustApprove(c.ref, 5)
			f.expect("At the end", c.ref, 5, 0, "")
		}
	})
}

// A workflow and the profile that it names, changed in one commit, take effect in one decision that
// names both. When one half does not wait any more, the other half is refused until a commit has the
// wanted state.
func TestWorkflowAndItsProfilesAreApprovedTogether(t *testing.T) {
	t.Parallel()
	onBothDatabases(t, func(t *testing.T, db *store.Store) {
		f := newRepositoryFixture(t, db)
		version := func(ref *webv1.DefinitionRef, version uint32) *webv1.DefinitionVersionRef {
			return &webv1.DefinitionVersionRef{Ref: ref, Version: version}
		}
		f.mustEdit(ownScribe, 0, "The first text.")
		f.mustEdit(ownNote, 0, "The first name")
		f.machine.commit("first")
		f.reads("first", 2)
		for ref, other := range map[*webv1.DefinitionRef]*webv1.DefinitionRef{ownScribe: ownNote, ownNote: ownScribe} {
			got := f.entry(ref).GetProposed().GetReplaces()
			if len(got) != 2 || !proto.Equal(got[0].GetVersion(), version(ref, 1)) || !proto.Equal(got[1].GetVersion(), version(other, 1)) || got[0].GetActive() != nil {
				t.Fatalf("The version of %s goes with %v.", ref.GetId(), got)
			}
		}
		if _, err := f.told("note"); err == nil {
			t.Fatal("A run started with a workflow that nobody approved.")
		}
		shown := f.open(ownNote, 1).GetVersion().GetReplaces()
		refused(t, "The approval that does not name the profile", f.approveShown(ownNote, 1, shown[:1]), aborted)
		other := proto.CloneOf(shown[1])
		other.Version.Version = 2
		refused(t, "The approval that names another version", f.approveShown(ownNote, 1, []*webv1.DefinitionReplacement{shown[0], other}), aborted)
		f.expect("After the refusals", ownNote, 0, 1, "first")
		if err := f.approveShown(ownNote, 1, shown); err != nil {
			t.Fatal(err)
		}
		f.expect("After the approval", ownNote, 1, 0, "")
		f.expect("After the approval", ownScribe, 1, 0, "")

		f.mustEdit(ownScribe, 1, "The second text.")
		f.mustEdit(ownNote, 1, "The second name")
		if text, err := f.told("note"); err != nil || text != "The first text." {
			t.Fatalf("The run while both wait got %q, %v.", text, err)
		}
		f.machine.commit("second")
		f.reads("second", 2)
		f.mustEdit(ownScribe, 2, "The third text.")
		refused(t, "The approval of a workflow whose profile was edited again", f.approve(ownNote, 2), precondition)
		f.machine.commit("third")
		f.reads("third", 2)
		f.mustReject(ownNote, 2)
		refused(t, "The approval of a profile whose workflow was rejected", f.approve(ownScribe, 3), precondition)
		if text, err := f.told("note"); err != nil || text != "The first text." {
			t.Fatalf("The run after the refusals got %q, %v.", text, err)
		}
		// The next commit takes the workflow back, so the profile alone is the change.
		f.machine.files[".lgtm/workflows/note.json"] = f.machine.commits["first"][".lgtm/workflows/note.json"]
		f.machine.commit("fourth")
		f.reads("fourth", 1)
		f.mustApprove(ownScribe, 3)
		if text, err := f.told("note"); err != nil || text != "The third text." {
			t.Fatalf("The run after the approval got %q, %v.", text, err)
		}
	})
}

// A proposed version names the newest commit that has it. When a commit was rewritten without the
// change, or another branch is checked out, the reading ends the proposal, and the change is proposed
// again when a commit has it again. No reading changes the active version.
func TestProposalsFollowTheCheckout(t *testing.T) {
	t.Parallel()
	onBothDatabases(t, func(t *testing.T, db *store.Store) {
		f := newRepositoryFixture(t, db)
		f.mustEdit(ownScribe, 0, "The first text.")
		f.machine.commit("main")
		f.reads("main", 1)
		f.mustApprove(ownScribe, 1)
		f.mustEdit(ownScribe, 1, "The second text.")
		f.machine.commit("draft")
		f.reads("draft", 1)
		f.machine.commit("draft-reworded")
		f.reads("draft-reworded", 1)
		f.expect("After the commit was rewritten", ownScribe, 1, 2, "draft-reworded")
		f.machine.checkout("main")
		f.reads("main", 0)
		f.expect("After the switch to the main branch", ownScribe, 1, 0, "")
		refused(t, "The approval of a version that the checkout does not have", f.approve(ownScribe, 2), precondition)
		f.machine.checkout("draft-reworded")
		f.reads("draft-reworded", 1)
		f.expect("After the switch back", ownScribe, 1, 3, "draft-reworded")
		f.mustApprove(ownScribe, 3)
		f.machine.checkout("main")
		f.reads("main", 1)
		f.expect("After the switch to a branch with the older text", ownScribe, 3, 4, "main")
		if text := f.active(ownScribe); text != "The second text." {
			t.Fatalf("The active text is %q.", text)
		}
		// A new definition of a branch does not wait on another branch either.
		f.mustEdit(ownNote, 0, "The first name")
		f.machine.commit("note")
		f.reads("note", 2)
		f.machine.checkout("main")
		f.reads("main", 1)
		refused(t, "The approval of a workflow that the checkout does not have", f.approve(ownNote, 1), precondition)
	})
}

func (f *repositoryFixture) active(ref *webv1.DefinitionRef) string {
	f.t.Helper()
	reply, err := f.page.GetDefinition(f.t.Context(), connect.NewRequest(&webv1.GetDefinitionRequest{Ref: ref}))
	if err != nil {
		f.t.Fatal(err)
	}
	return reply.Msg.GetProfile().GetPrompt()
}

// An ordinary save over a suggestion that waits keeps the suggestion, and it writes both into the files.
func TestSaveOverASuggestionKeepsIt(t *testing.T) {
	t.Parallel()
	onBothDatabases(t, func(t *testing.T, db *store.Store) {
		f := newRepositoryFixture(t, db)
		f.mustEdit(ownScribe, 0, "The first text.")
		f.machine.commit("first")
		f.reads("first", 1)
		f.mustApprove(ownScribe, 1)
		f.save(ownScribe, suggestion("one"), add("Rule one."))
		if text := f.machine.files[scribePrompt]; text != "The first text." {
			t.Fatalf("The suggestion wrote %q.", text)
		}
		f.mustEdit(ownScribe, 2, "The first text.\n\nRule one. Keep it short.")
		if text := f.machine.files[scribePrompt]; !strings.HasSuffix(text, "Rule one. Keep it short.") {
			t.Fatalf("The save wrote %q.", text)
		}
		if c := f.change(ownScribe, "one"); c.GetState() != proposed {
			t.Fatalf("The suggestion is %v.", c)
		}
		f.machine.commit("second")
		f.reads("second", 1)
		f.mustApprove(ownScribe, 3)
		if c := f.change(ownScribe, "one"); c.GetState() != active {
			t.Fatalf("The suggestion is %v after the approval.", c)
		}
	})
}

// A rejected suggestion that the owner takes back from the history and edits is an ordinary save. It
// waits for a commit like every other change.
func TestEditedRestoreIsProposed(t *testing.T) {
	t.Parallel()
	onBothDatabases(t, func(t *testing.T, db *store.Store) {
		f := newRepositoryFixture(t, db)
		f.mustEdit(ownScribe, 0, "The first text.")
		f.publish(ownScribe, 1, "first")
		f.save(ownScribe, suggestion("one"), add("Rule one."))
		f.mustReject(ownScribe, 2)
		f.mustEdit(ownScribe, 1, f.open(ownScribe, 2).GetProfile().GetPrompt()+" And more.")
		f.expect("After the save", ownScribe, 1, 3, "")
		refused(t, "The approval without a commit", f.approve(ownScribe, 3), precondition)
		if text := f.active(ownScribe); text != "The first text." {
			t.Fatalf("The active text is %q.", text)
		}
	})
}

// A write changes only the files that the page shows as changed, and only over content that Studio
// knows byte by byte. A file that a commit has in a person's own form keeps this form until its
// content changes, and the page then shows what goes away.
func TestWriteKeepsWhatThePageDoesNotShow(t *testing.T) {
	t.Parallel()
	onBothDatabases(t, func(t *testing.T, db *store.Store) {
		f := newRepositoryFixture(t, db)
		const byHand = "version: 1\nname: Scribe\ntools: [return_result]\npermissions: [repository.read, result.return]\n"
		f.machine.files[scribeManifest], f.machine.files[scribePrompt] = byHand, "The first text."
		f.publish(ownScribe, 1, "first")
		const comment = byHand + "# Ask before a new tool.\n"
		f.machine.files[scribeManifest] = comment
		f.save(ownScribe, suggestion("one"), add("Rule one."))
		if files := f.open(ownScribe, 2).GetFiles(); len(files) != 1 || files[0].GetPath() != scribePrompt {
			t.Fatalf("The page shows %v.", files)
		}
		if err := f.write(ownScribe, 2, f.open(ownScribe, 2)); err != nil {
			t.Fatal(err)
		}
		if f.machine.files[scribeManifest] != comment || !strings.HasSuffix(f.machine.files[scribePrompt], "Rule one.") {
			t.Fatalf("The write left %v.", f.machine.files)
		}
		// This save changes the manifest too, over a comment that no commit has. It writes neither file.
		before := maps.Clone(f.machine.files)
		_, err := f.edit(ownScribe, 2, "The second text.")
		refused(t, "The save over a comment", err, aborted)
		if !maps.Equal(before, f.machine.files) {
			t.Fatalf("The refused save left %v.", f.machine.files)
		}
		f.publish(ownScribe, 2, "second")
		m := f.drafted(ownScribe, 2, "The second text.")
		files := f.check(m).GetFiles()
		if _, err := f.send(m); err != nil {
			t.Fatal(err)
		}
		if len(files) != 2 {
			t.Fatalf("The page shows %v, want both files.", files)
		}
		for _, file := range files {
			if file.GetBefore() != before[file.GetPath()] {
				t.Fatalf("The page shows %q as the content before, want %q.", file.GetBefore(), before[file.GetPath()])
			}
			if f.machine.files[file.GetPath()] != file.GetContent() {
				t.Fatalf("The save wrote %q, and the page shows %q.", f.machine.files[file.GetPath()], file.GetContent())
			}
		}
	})
}

// The page compares a proposal with the version in force, also when that one is inherited, and the
// approval names it. A version in force that changed or was revoked since asks for a new review.
func TestApprovalNamesWhatItReplaces(t *testing.T) {
	t.Parallel()
	onBothDatabases(t, func(t *testing.T, db *store.Store) {
		f := newRepositoryFixture(t, db)
		wide := globalAgent("scribe")
		f.mustEdit(wide, 0, "The first text.")
		f.save(ownScribe, suggestion("one"), add("Rule one."))
		if err := f.write(ownScribe, 1, f.open(ownScribe, 1)); err != nil {
			t.Fatal(err)
		}
		f.machine.commit("first")
		f.reads("first", 1)
		shown := f.open(ownScribe, 1)
		if got := shown.GetVersion().GetReplaces(); len(got) != 1 || !proto.Equal(got[0].GetActive().GetRef(), wide) || got[0].GetActive().GetVersion() != 1 ||
			shown.GetActiveProfile().GetPrompt() != "The first text." {
			t.Fatalf("The page compares with %v and %v.", got, shown.GetActiveProfile())
		}
		less := proto.CloneOf(shown.GetActiveProfile())
		less.Permissions = []string{"repository.read", "result.return"}
		save := f.drafted(wide, 1, "")
		save.Definition = &webv1.SaveDefinitionRequest_Profile{Profile: less}
		if _, err := f.send(save); err != nil {
			t.Fatal(err)
		}
		refused(t, "The approval over a global profile that changed", f.approveShown(ownScribe, 1, shown.GetVersion().GetReplaces()), aborted)
		if now := f.open(ownScribe, 1); len(now.GetActiveProfile().GetPermissions()) != 2 || len(now.GetProfile().GetPermissions()) != 3 {
			t.Fatalf("The page compares %v with %v.", now.GetProfile(), now.GetActiveProfile())
		}
		f.mustApprove(ownScribe, 1)

		f.mustEdit(ownScribe, 1, "The second text.")
		f.machine.commit("second")
		f.reads("second", 1)
		stale := f.open(ownScribe, 2).GetVersion().GetReplaces()
		if err := f.decide(ownScribe, 1, webv1.DefinitionDecision_DEFINITION_DECISION_REVOKE); err != nil {
			t.Fatal(err)
		}
		refused(t, "The approval over a revoked version", f.approveShown(ownScribe, 2, stale), aborted)
		if now := f.open(ownScribe, 2).GetVersion().GetReplaces()[0].GetActive(); !proto.Equal(now.GetRef(), wide) || now.GetVersion() != 2 {
			t.Fatalf("After the revocation the page compares with %v.", now)
		}
		f.mustApprove(ownScribe, 2)
	})
}

// The owner decides about one commit and its exact files. When another reading moved the same version to
// a commit with other bytes, the decision that the page sends is refused, for the version itself and for
// one that takes effect with it.
func TestDecisionNamesTheCommitAndTheFiles(t *testing.T) {
	t.Parallel()
	onBothDatabases(t, func(t *testing.T, db *store.Store) {
		f := newRepositoryFixture(t, db)
		f.mustEdit(ownScribe, 0, "The first text.")
		f.mustEdit(ownNote, 0, "The first name")
		f.machine.commit("a")
		f.reads("a", 2)
		scribe, note := f.open(ownScribe, 1).GetVersion().GetReplaces(), f.open(ownNote, 1).GetVersion().GetReplaces()
		if scribe[0].GetSourceCommit() != "a" || len(scribe[0].GetFilesSha256()) != sha256.Size {
			t.Fatalf("The page shows %v.", scribe)
		}
		const reject = webv1.DefinitionDecision_DEFINITION_DECISION_REJECT
		stale := func(when, commit string) {
			t.Helper()
			refused(t, "The approval of the profile "+when, f.approveShown(ownScribe, 1, scribe), aborted)
			refused(t, "The approval of the workflow "+when, f.approveShown(ownNote, 1, note), aborted)
			refused(t, "The rejection "+when, f.decide(ownScribe, 1, reject, scribe...), aborted)
			f.expect("After the refusals "+when, ownScribe, 0, 1, commit)
			f.expect("After the refusals "+when, ownNote, 0, 1, commit)
		}
		// The same content in another form.
		f.machine.files[scribeManifest] += "# A comment that the owner did not read.\n"
		f.machine.commit("b")
		f.reads("b", 2)
		stale("of another commit with other bytes", "b")
		// The same bytes in another commit.
		scribe, note = f.open(ownScribe, 1).GetVersion().GetReplaces(), f.open(ownNote, 1).GetVersion().GetReplaces()
		f.machine.commit("c")
		f.reads("c", 2)
		stale("of another commit with the same bytes", "c")
		// Other bytes with the name of the shown commit.
		scribe = f.open(ownScribe, 1).GetVersion().GetReplaces()
		scribe[0].FilesSha256 = make([]byte, sha256.Size)
		refused(t, "The approval of other bytes", f.approveShown(ownScribe, 1, scribe), aborted)
		refused(t, "The rejection that names nothing", f.decide(ownScribe, 1, reject), aborted)
		f.mustApprove(ownNote, 1)
		f.expect("After the new approval", ownScribe, 1, 0, "")

		// A rejection of a save that a commit has meanwhile is refused too.
		f.mustEdit(ownScribe, 1, "The second text.")
		waiting := f.open(ownScribe, 2).GetVersion().GetReplaces()
		f.machine.commit("d")
		f.reads("d", 1)
		refused(t, "The rejection of a save that a commit has now", f.decide(ownScribe, 2, reject, waiting...), aborted)
		f.mustReject(ownScribe, 2)
	})
}

// A save says what it writes, and it writes only this. A file that is missing or has an older version is
// written too, so the page names it. When the checkout changes after the page showed the files, also in
// a file that the page showed as unchanged, the save and the button for the files write nothing.
func TestWriteIsWhatThePageShowed(t *testing.T) {
	t.Parallel()
	onBothDatabases(t, func(t *testing.T, db *store.Store) {
		f := newRepositoryFixture(t, db)
		f.mustEdit(ownScribe, 0, "The first text.")
		f.publish(ownScribe, 1, "first")
		older := f.machine.files[scribeManifest]
		m := f.drafted(ownScribe, 1, "The second text.")
		m.GetProfile().Purpose = "Writes long notes"
		f.check(m)
		if _, err := f.send(m); err != nil {
			t.Fatal(err)
		}
		saved := maps.Clone(f.machine.files)
		manifest := saved[scribeManifest]
		another := func() *webv1.SaveDefinitionRequest {
			m := f.drafted(ownScribe, 2, "Another text.")
			m.GetProfile().Purpose = "Writes long notes"
			return m
		}
		paths := func(files []*webv1.DefinitionFile) (list []string) {
			for _, file := range files {
				list = append(list, file.GetPath())
			}
			return list
		}
		changes := map[string]func(){
			"is missing":           func() { delete(f.machine.files, scribeManifest) },
			"has an older version": func() { f.machine.files[scribeManifest] = older },
		}
		for name, change := range changes {
			f.machine.files = maps.Clone(saved)
			change()
			before, had := f.machine.files[scribeManifest]
			files := f.check(another()).GetFiles()
			if !slices.Equal(paths(files), []string{scribeManifest, scribePrompt}) || (files[0].Before != nil) != had || files[0].GetBefore() != before || files[0].GetContent() != manifest {
				t.Fatalf("When the manifest %s, the page shows %v.", name, files)
			}
		}
		for name, change := range changes {
			f.machine.files = maps.Clone(saved)
			m := another()
			if got := paths(f.check(m).GetFiles()); !slices.Equal(got, []string{scribePrompt}) {
				t.Fatalf("The page shows %v.", got)
			}
			change()
			before := maps.Clone(f.machine.files)
			_, err := f.send(m)
			refused(t, "The save when the manifest "+name, err, aborted)
			if !maps.Equal(before, f.machine.files) {
				t.Fatalf("When the manifest %s, the refused save left %v.", name, f.machine.files)
			}
			f.expect("After the refused save", ownScribe, 1, 2, "")
		}
		_, err := f.send(another())
		refused(t, "The save without a preview", err, aborted)

		f.machine.files = maps.Clone(saved)
		f.save(ownScribe, suggestion("one"), add("Rule one."))
		for name, change := range changes {
			f.machine.files = maps.Clone(saved)
			shown := f.open(ownScribe, 3)
			if got := paths(shown.GetFiles()); !slices.Equal(got, []string{scribePrompt}) {
				t.Fatalf("The proposal shows %v.", got)
			}
			change()
			before := maps.Clone(f.machine.files)
			refused(t, "The write when the manifest "+name, f.write(ownScribe, 3, shown), aborted)
			if !maps.Equal(before, f.machine.files) {
				t.Fatalf("When the manifest %s, the refused write left %v.", name, f.machine.files)
			}
		}
		if err := f.write(ownScribe, 3, f.open(ownScribe, 3)); err != nil {
			t.Fatal(err)
		}
		if f.machine.files[scribeManifest] != manifest || !strings.HasSuffix(f.machine.files[scribePrompt], "Rule one.") {
			t.Fatalf("The write left %v.", f.machine.files)
		}
		if shown := f.open(ownScribe, 3); len(shown.GetFiles()) != 0 || shown.GetFilesProblem() != "" {
			t.Fatalf("After the write the page still wants to write %v, %q.", shown.GetFiles(), shown.GetFilesProblem())
		}
		f.machine.files[scribePrompt] = "A text by hand."
		if shown := f.open(ownScribe, 3); len(shown.GetFilesSha256()) != 0 || shown.GetFilesProblem() == "" || len(shown.GetFiles()) != 2 {
			t.Fatalf("Over an edit by hand the page shows %v, %q.", shown.GetFiles(), shown.GetFilesProblem())
		}
	})
}

// A person emptied a file that the next version changes. This is an edit like any other, so the page
// names it, and neither a save nor the button for the files writes over it.
func TestWriteKeepsAnEmptiedFile(t *testing.T) {
	t.Parallel()
	onBothDatabases(t, func(t *testing.T, db *store.Store) {
		f := newRepositoryFixture(t, db)
		f.mustEdit(ownScribe, 0, "The first text.")
		f.publish(ownScribe, 1, "first")
		f.save(ownScribe, suggestion("one"), add("Rule one."))
		shown := f.open(ownScribe, 2)
		f.machine.files[scribePrompt] = ""
		refused(t, "The write over an emptied file", f.write(ownScribe, 2, shown), aborted)
		refused(t, "The write after a new preview", f.write(ownScribe, 2, f.open(ownScribe, 2)), aborted)
		m := f.drafted(ownScribe, 2, "Another text.")
		if check := f.check(m); check.GetFilesProblem() == "" {
			t.Fatalf("The page shows %v.", check)
		}
		_, err := f.send(m)
		refused(t, "The save over an emptied file", err, aborted)
		if text, ok := f.machine.files[scribePrompt]; !ok || text != "" {
			t.Fatalf("The emptied file has %q.", text)
		}
	})
}

// The approval of a workflow looks at every profile that it names, as the reviewed commit has it. A
// rejected profile and one that is not valid keep the workflow waiting, also after later commits that
// change neither. A profile without a file in the commit goes on in its version in force, which the
// page names and the approval binds.
func TestWorkflowWaitsForTheProfilesOfItsCommit(t *testing.T) {
	t.Parallel()
	onBothDatabases(t, func(t *testing.T, db *store.Store) {
		f := newRepositoryFixture(t, db)
		f.mustEdit(ownScribe, 0, "The first text.")
		f.mustEdit(ownNote, 0, "The first name")
		f.machine.commit("first")
		f.reads("first", 2)
		f.mustApprove(ownNote, 1)
		blocked := func(when string, version uint32, want func(*webv1.DefinitionBlocker) bool) {
			t.Helper()
			for _, shown := range []*webv1.DefinitionVersion{f.open(ownNote, version).GetVersion(), f.entry(ownNote).GetProposed()} {
				if b := shown.GetBlockers(); len(b) != 1 || !proto.Equal(b[0].GetVersion().GetRef(), ownScribe) || !want(b[0]) {
					t.Fatalf("%s the page names %v.", when, b)
				}
			}
			err := f.approve(ownNote, version)
			refused(t, "The approval "+when, err, precondition)
			if text, err := f.told("note"); err != nil || text != "The first text." || f.entry(ownNote).GetCurrent().GetVersion() != 1 {
				t.Fatalf("%s a run gets %q, %v.", when, text, err)
			}
		}
		unrelated := func(commit string) {
			f.machine.files["README.md"] = "The text of " + commit
			f.machine.commit(commit)
			f.readsWith(commit, 1)
		}
		first := maps.Clone(f.machine.files)

		f.mustEdit(ownScribe, 1, "The second text.")
		f.mustEdit(ownNote, 1, "The second name")
		f.machine.commit("second")
		f.reads("second", 2)
		f.mustReject(ownScribe, 2)
		rejected := func(b *webv1.DefinitionBlocker) bool {
			return b.GetVersion().GetVersion() == 2 && b.GetState() == webv1.DefinitionState_DEFINITION_STATE_REJECTED
		}
		blocked("after the rejection of the profile", 2, rejected)
		unrelated("later")
		blocked("after a later commit with the rejected profile", 2, rejected)

		f.machine.files[scribeManifest] = first[scribeManifest] + "unknown: true\n"
		f.machine.commit("invalid")
		if problems := f.readsWith("invalid", 1); len(problems) != 1 {
			t.Fatalf("The commit has the problems %q.", problems)
		}
		invalid := func(b *webv1.DefinitionBlocker) bool { return strings.Contains(b.GetProblem(), "agents/scribe") }
		blocked("with a profile that is not valid", 2, invalid)
		unrelated("after-invalid")
		blocked("after a later commit with the profile that is not valid", 2, invalid)

		// Back in its approved form, the profile is in force, and the workflow alone is the change.
		f.machine.files[scribeManifest], f.machine.files[scribePrompt] = first[scribeManifest], first[scribePrompt]
		f.machine.commit("restored")
		f.reads("restored", 1)
		if shown := f.open(ownNote, 2).GetVersion(); len(shown.GetBlockers()) != 0 || len(shown.GetReplaces()) != 1 {
			t.Fatalf("After the restore the page shows %v.", shown)
		}
		delete(f.machine.files, scribeManifest)
		delete(f.machine.files, scribePrompt)
		f.machine.commit("without")
		f.reads("without", 1)
		shown := f.open(ownNote, 2).GetVersion()
		if uses := shown.GetReplaces()[0].GetUses(); len(shown.GetBlockers()) != 0 || len(uses) != 1 || !proto.Equal(uses[0].GetRef(), ownScribe) || uses[0].GetVersion() != 1 {
			t.Fatalf("Without a file of the profile the page shows %v.", shown)
		}
		f.mustEdit(globalAgent("scribe"), 0, "The global text.")
		if err := f.decide(ownScribe, 1, webv1.DefinitionDecision_DEFINITION_DECISION_RETIRE); err != nil {
			t.Fatal(err)
		}
		refused(t, "The approval that shows another version of the profile", f.approveShown(ownNote, 2, shown.GetReplaces()), aborted)
		f.mustApprove(ownNote, 2)
		if text, err := f.told("note"); err != nil || text != "The global text." {
			t.Fatalf("The run after the approval got %q, %v.", text, err)
		}
	})
}

// A first version that the owner rejected opens again as the start of a new proposal.
func TestRejectedFirstVersionIsEditedAgain(t *testing.T) {
	t.Parallel()
	onBothDatabases(t, func(t *testing.T, db *store.Store) {
		f := newRepositoryFixture(t, db)
		f.mustEdit(ownScribe, 0, "The first text.")
		f.machine.commit("first")
		f.reads("first", 1)
		f.mustReject(ownScribe, 1)
		reply, err := f.page.GetDefinition(t.Context(), connect.NewRequest(&webv1.GetDefinitionRequest{Ref: ownScribe}))
		if err != nil || reply.Msg.GetProfile().GetPrompt() != "The first text." || reply.Msg.GetBase() != nil {
			t.Fatalf("The rejected version opens as %v, %v.", reply, err)
		}
		m := f.drafted(ownScribe, 0, "The second text.")
		m.Base, m.BaseSha256 = reply.Msg.GetBase(), reply.Msg.GetBaseSha256()
		if files := f.check(m).GetFiles(); len(files) != 1 || files[0].GetBefore() != "The first text." {
			t.Fatalf("The page shows %v.", files)
		}
		if version, err := f.send(m); err != nil || version != 2 {
			t.Fatalf("The save gave %d, %v.", version, err)
		}
		f.publish(ownScribe, 2, "second")
		// An older version is saved over the current one.
		if base := f.open(ownScribe, 1).GetBase(); base.GetVersion() != 2 || !proto.Equal(base.GetRef(), ownScribe) {
			t.Fatalf("The base of an older version is %v.", base)
		}
	})
}

// Another program changes the second file after the check and before its write. The first file is
// written, the change by hand stays, and no version is saved. The refusal names the written file, and
// the next save from a new preview brings the files and the version together.
func TestWriteThatStopsAtTheSecondFile(t *testing.T) {
	t.Parallel()
	onBothDatabases(t, func(t *testing.T, db *store.Store) {
		f := newRepositoryFixture(t, db)
		f.mustEdit(ownScribe, 0, "The first text.")
		f.publish(ownScribe, 1, "first")
		m := f.drafted(ownScribe, 1, "The second text.")
		m.GetProfile().Purpose = "Writes long notes"
		if files := f.check(m).GetFiles(); len(files) != 2 {
			t.Fatalf("The page shows %v.", files)
		}
		f.machine.written = func(path string) {
			if path == scribeManifest {
				f.machine.files[scribePrompt] = "A text by hand."
			}
		}
		const kept = "prompt.md.lgtm-save-1a2b"
		f.machine.kept = kept
		_, err := f.send(m)
		f.machine.written, f.machine.kept = nil, ""
		refused(t, "The save that another program disturbed", err, aborted)
		if !strings.Contains(err.Error(), "wrote "+scribeManifest) || !strings.Contains(err.Error(), "not "+scribePrompt) || !strings.Contains(err.Error(), "in the file "+kept) {
			t.Fatalf("The refusal names the files as %q.", err)
		}
		if f.machine.files[scribePrompt] != "A text by hand." || !strings.Contains(f.machine.files[scribeManifest], "Writes long notes") {
			t.Fatalf("The save left %v.", f.machine.files)
		}
		f.expect("After the disturbed save", ownScribe, 1, 0, "")
		if check := f.check(m); check.GetFilesProblem() == "" {
			t.Fatalf("Over the edit by hand the page shows %v.", check)
		}
		f.machine.files[scribePrompt] = "The first text."
		if files := f.check(m).GetFiles(); len(files) != 1 || files[0].GetPath() != scribePrompt {
			t.Fatalf("The new preview shows %v.", files)
		}
		if version, err := f.send(m); err != nil || version != 2 {
			t.Fatalf("The next save gave %d, %v.", version, err)
		}
		if f.machine.files[scribePrompt] != "The second text." {
			t.Fatalf("The next save left %v.", f.machine.files)
		}
		f.publish(ownScribe, 2, "second")
	})
}

// The first change in a repository names the inherited version that the owner read. The same text in a
// later version of it is another base.
func TestFirstSaveNamesTheInheritedVersion(t *testing.T) {
	t.Parallel()
	onBothDatabases(t, func(t *testing.T, db *store.Store) {
		f := newRepositoryFixture(t, db)
		wide := globalAgent("scribe")
		f.mustEdit(wide, 0, "The first text.")
		draft := f.draft(ownScribe)
		f.mustEdit(wide, 1, "The second text.")
		f.mustEdit(wide, 2, "The first text.")
		_, err := f.page.SaveDefinition(t.Context(), f.request(ownScribe, draft, suggestion("one"), "The first text.\n\nRule one."))
		refused(t, "The save over an older inherited version", err, aborted)
		f.save(ownScribe, suggestion("one"), add("Rule one."))
	})
}

// An ordinary first save in the editor names its base the same way, for a global and for a shipped
// definition. A base that belongs to another scope or has other content refuses it.
func TestOrdinaryFirstSaveNamesTheInheritedVersion(t *testing.T) {
	t.Parallel()
	onBothDatabases(t, func(t *testing.T, db *store.Store) {
		f := newRepositoryFixture(t, db)
		for _, c := range []struct{ own, wide *webv1.DefinitionRef }{
			{ownScribe, globalAgent("scribe")},
			{ownNote, &webv1.DefinitionRef{Kind: ownNote.GetKind(), Scope: webv1.DefinitionScope_DEFINITION_SCOPE_GLOBAL, Id: "note"}},
		} {
			fresh := f.drafted(c.own, 0, "A text.")
			f.check(fresh)
			f.mustEdit(c.wide, 0, "The first text.")
			_, err := f.send(fresh)
			refused(t, "The save that knows no global definition", err, aborted)
			draft := f.drafted(c.own, 0, "A text.")
			f.check(draft)
			if draft.GetBase().GetVersion() != 1 || !proto.Equal(draft.GetBase().GetRef(), c.wide) {
				t.Fatalf("The base is %v.", draft.GetBase())
			}
			f.mustEdit(c.wide, 1, "The second text.")
			_, err = f.send(draft)
			refused(t, "The save over an older global version", err, aborted)
			f.expect("After the refusals", c.wide, 2, 0, "")
			f.mustEdit(c.own, 0, "A text.")
		}
		builder := globalAgent("builder")
		draft := f.drafted(builder, 0, "A text.")
		if draft.GetBase().GetRef().GetScope() != webv1.DefinitionScope_DEFINITION_SCOPE_SHIPPED || len(draft.GetBaseSha256()) != sha256.Size {
			t.Fatalf("The base is %v.", draft.GetBase())
		}
		sum := draft.GetBaseSha256()
		draft.BaseSha256 = make([]byte, sha256.Size)
		_, err := f.send(draft)
		refused(t, "The save over another shipped text", err, aborted)
		draft.BaseSha256 = sum
		if _, err := f.send(draft); err != nil {
			t.Fatal(err)
		}
	})
}

// The chats without a repository have global versions only. A save in the editor, a commit that somebody made
// and a commit that an import takes propose none for a repository, and the other files are still read.
func TestRepositoryHasNoVersionOfAChatWithoutOne(t *testing.T) {
	t.Parallel()
	onBothDatabases(t, func(t *testing.T, db *store.Store) {
		f := newRepositoryFixture(t, db)
		f.mustEdit(ownScribe, 0, "The first text.")
		var want []string
		for _, id := range []string{workflow.ProfileGlobalChat, workflow.ProfileStarterChat} {
			f.mustEdit(globalAgent(id), 0, "The first text.")
			save := f.drafted(agentRef(webv1.DefinitionScope_DEFINITION_SCOPE_REPOSITORY, "repository", id), 0, "A text.")
			shown, err := f.page.CheckDefinition(t.Context(), connect.NewRequest(&webv1.CheckDefinitionRequest{Ref: save.GetRef(),
				Definition: &webv1.CheckDefinitionRequest_Profile{Profile: save.GetProfile()}}))
			if err != nil || !slices.Equal(shown.Msg.GetProblems(), []string{"This agent belongs to no repository."}) || len(shown.Msg.GetFiles()) != 0 {
				t.Errorf("The check of %s gave %v, %v.", id, shown, err)
			}
			save.FilesSha256 = shown.Msg.GetFilesSha256()
			before := maps.Clone(f.machine.files)
			if _, err = f.send(save); connect.CodeOf(err) != connect.CodeInvalidArgument || !maps.Equal(before, f.machine.files) {
				t.Errorf("The save of %s gave %v and left the files %v.", id, err, f.machine.files)
			}
			folder := ".lgtm/agents/" + id
			f.machine.files[folder+"/agent.yaml"], f.machine.files[folder+"/prompt.md"] = f.machine.files[scribeManifest], f.machine.files[scribePrompt]
			want = append(want, folder+": This agent belongs to no repository.")
		}
		f.machine.commit("import")
		number, problems, err := workflow.NewWorkflows(f.service, f.machine, headerCallIDs{}, nil, nil, nil).ReadImport(t.Context(), "repository", "machine", "/checkout", "import")
		slices.Sort(problems)
		if err != nil || number != 1 || !slices.Equal(problems, want) {
			t.Errorf("The import proposed %d definitions with the problems %q, %v.", number, problems, err)
		}
		f.machine.commit("first")
		problems = f.readsWith("first", 1)
		slices.Sort(problems)
		if !slices.Equal(problems, want) {
			t.Errorf("The commit has the problems %q.", problems)
		}
		f.expect("After the reading", ownScribe, 0, 1, "first")
	})
}
