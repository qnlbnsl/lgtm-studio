package workflow_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"maps"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machinecalls"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow/workflowtest"
)

// checkoutMachine answers the machine calls for one checkout from memory.
type checkoutMachine struct {
	files   map[string]string
	commits map[string]map[string]string
	head    string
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
		if before := sha256.Sum256([]byte(m.files[path])); !bytes.Equal(before[:], call.WriteFile.GetBaseSha256()) {
			return failed(linkv1.CallErrorKind_CALL_ERROR_KIND_CHANGED)
		}
		m.files[path] = string(req.Upload)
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

const scribePrompt = ".lgtm/agents/scribe/prompt.md"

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

// edit saves the profile with a prompt, or the workflow with a name, as the editor does.
func (f *repositoryFixture) edit(ref *webv1.DefinitionRef, base uint32, text string) (uint32, error) {
	m := &webv1.SaveDefinitionRequest{Ref: ref, BaseVersion: base}
	if ref.GetKind() == webv1.DefinitionKind_DEFINITION_KIND_AGENT {
		m.Definition = &webv1.SaveDefinitionRequest_Profile{Profile: &webv1.AgentProfile{Id: ref.GetId(), Name: "Scribe", Purpose: "Writes notes", Prompt: text,
			Tools: []string{"return_result"}, Permissions: []string{"repository.read", "repository.write", "result.return"}}}
	} else {
		m.Definition = &webv1.SaveDefinitionRequest_Workflow{Workflow: &webv1.Workflow{Version: 1, Id: ref.GetId(), Name: text,
			Agents: []*webv1.WorkflowAgent{{Id: "main", Profile: "scribe", Folder: webv1.AgentFolder_AGENT_FOLDER_OWN, Work: webv1.AgentWork_AGENT_WORK_BUILD,
				WorkArea: webv1.ModelWorkArea_MODEL_WORK_AREA_BACKEND}},
			Steps: []*webv1.WorkflowStep{{Id: "do", Name: "Do", Agent: "main", Instructions: "Do the work."}}}}
	}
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
	req := connect.NewRequest(&webv1.ReadRepositoryDefinitionsRequest{RepositoryId: "repository"})
	f.key(req.Header())
	reply, err := f.page.ReadRepositoryDefinitions(f.t.Context(), req)
	if err != nil {
		f.t.Fatal(err)
	}
	if reply.Msg.GetCommit() != commit || len(reply.Msg.GetProposed()) != want || len(reply.Msg.GetProblems()) != 0 {
		f.t.Fatalf("The reading gave %v, want %d proposed definitions of %s.", reply.Msg, want, commit)
	}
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
			if err := f.decide(c.ref, 4, webv1.DefinitionDecision_DEFINITION_DECISION_REJECT); err != nil {
				t.Fatal(err)
			}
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
		if err := f.decide(ownNote, 2, webv1.DefinitionDecision_DEFINITION_DECISION_REJECT); err != nil {
			t.Fatal(err)
		}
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
		f.mustEdit(ownScribe, 2, "The first text.\n\nRule one, in short.")
		if text := f.machine.files[scribePrompt]; !strings.HasSuffix(text, "Rule one, in short.") {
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
		if err := f.decide(ownScribe, 2, webv1.DefinitionDecision_DEFINITION_DECISION_REJECT); err != nil {
			t.Fatal(err)
		}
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
		const manifest = ".lgtm/agents/scribe/agent.yaml"
		const byHand = "version: 1\nname: Scribe\ntools: [return_result]\npermissions: [repository.read, result.return]\n"
		f.machine.files[manifest], f.machine.files[scribePrompt] = byHand, "The first text."
		f.publish(ownScribe, 1, "first")
		const comment = byHand + "# Ask before a new tool.\n"
		f.machine.files[manifest] = comment
		f.save(ownScribe, suggestion("one"), add("Rule one."))
		if files := f.open(ownScribe, 2).GetFiles(); len(files) != 1 || files[0].GetPath() != scribePrompt {
			t.Fatalf("The page shows %v.", files)
		}
		write := func(version uint32) error {
			req := connect.NewRequest(&webv1.WriteDefinitionFilesRequest{Ref: ownScribe, Version: version})
			f.key(req.Header())
			_, err := f.page.WriteDefinitionFiles(t.Context(), req)
			return err
		}
		if err := write(2); err != nil {
			t.Fatal(err)
		}
		if f.machine.files[manifest] != comment || !strings.HasSuffix(f.machine.files[scribePrompt], "Rule one.") {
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
		f.mustEdit(ownScribe, 2, "The second text.")
		for _, file := range f.open(ownScribe, 3).GetFiles() {
			if file.GetBefore() != before[file.GetPath()] {
				t.Fatalf("The page shows %q as the content before, want %q.", file.GetBefore(), before[file.GetPath()])
			}
			if f.machine.files[file.GetPath()] != file.GetContent() {
				t.Fatalf("The save wrote %q, and the page shows %q.", f.machine.files[file.GetPath()], file.GetContent())
			}
		}
		if len(f.open(ownScribe, 3).GetFiles()) != 2 {
			t.Fatalf("The page shows %v, want both files.", f.open(ownScribe, 3).GetFiles())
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
		req := connect.NewRequest(&webv1.WriteDefinitionFilesRequest{Ref: ownScribe, Version: 1})
		f.key(req.Header())
		if _, err := f.page.WriteDefinitionFiles(t.Context(), req); err != nil {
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
		save := connect.NewRequest(&webv1.SaveDefinitionRequest{Ref: wide, BaseVersion: 1, Definition: &webv1.SaveDefinitionRequest_Profile{Profile: less}})
		f.key(save.Header())
		if _, err := f.page.SaveDefinition(t.Context(), save); err != nil {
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
