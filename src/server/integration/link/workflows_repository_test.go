package linktest

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
)

const scribeManifest = `version: 1
name: Scribe
purpose: Writes notes
tools: [return_result]
permissions: [repository.read, repository.write, result.return]
`

const scribeWorkflow = `{"version": 1, "id": "scribe", "name": "Scribe", "agents": [{"id": "main", "profile": "scribe",
  "folder": "AGENT_FOLDER_OWN", "work": "AGENT_WORK_BUILD", "work_area": "MODEL_WORK_AREA_BACKEND"}],
  "steps": [{"id": "do", "name": "Do", "agent": "main", "instructions": "Do the work."}]}
`

func (f *workflowsFixture) writeDefinition(t *testing.T, name, text string) string {
	t.Helper()
	path := filepath.Join(f.checkout, ".lgtm", name)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func workflowGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "git", append([]string{"-c", "user.name=Test", "-c", "user.email=test@invalid"}, args...)...)
	cmd.Dir, cmd.Env = dir, fixtureGitEnv()
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s: %v %s", args[0], err, out)
	}
	return strings.TrimSpace(string(out))
}

func (f *workflowsFixture) commit(t *testing.T, subject string) string {
	t.Helper()
	workflowGit(t, f.checkout, "add", "--all", ".lgtm")
	workflowGit(t, f.checkout, "commit", "--quiet", "-m", subject)
	return workflowGit(t, f.checkout, "rev-parse", "HEAD")
}

func (f *workflowsFixture) readDefinitions(t *testing.T) *webv1.ReadRepositoryDefinitionsResponse {
	t.Helper()
	reply, err := f.flows.ReadRepositoryDefinitions(t.Context(), partThreeBKeyed(&webv1.ReadRepositoryDefinitionsRequest{RepositoryId: f.repositoryID}))
	if err != nil {
		t.Fatalf("The definitions of the repository were not read: %v", err)
	}
	return reply.Msg
}

// The files of a repository never activate a definition, and neither does a save from the website. The
// owner approves each committed revision, and a file that nobody committed is no revision. A save
// writes the repository's files, but never over a change that somebody made there. A global definition
// writes nothing there.
func TestWorkflowDefinitionsOfARepository(t *testing.T) {
	t.Parallel()
	f := newWorkflowsFixture(t)
	f.waitChoice(t)
	f.saveProfile(t, 0, starterProfile("starter", "Work."))
	if got := workflowGit(t, f.checkout, "status", "--porcelain"); got != "" {
		t.Fatalf("A global profile changed the repository's checkout: %s", got)
	}

	f.writeDefinition(t, "agents/scribe/agent.yaml", scribeManifest)
	prompt := f.writeDefinition(t, "agents/scribe/prompt.md", "Write the first text.\n")
	f.writeDefinition(t, "workflows/scribe.json", scribeWorkflow)
	if got := f.readDefinitions(t); len(got.GetProposed()) != 0 {
		t.Fatalf("Files without a commit were proposed: %v", got)
	}
	commit := f.commit(t, "Add a scribe")
	first := f.readDefinitions(t)
	if len(first.GetProposed()) != 2 || len(first.GetProblems()) != 0 || first.GetCommit() != commit {
		t.Fatalf("The commit %s proposes %v.", commit, first)
	}
	start := func() error {
		_, err := f.projects.CreateProject(t.Context(), partThreeBKeyed(&webv1.CreateProjectRequest{RunnerId: f.id, Goal: "Write a note",
			Harness: "claude", SignInId: &f.claudeAccount, WorkflowId: "scribe", RepositoryId: f.repositoryID}))
		return err
	}
	if err := start(); err == nil {
		t.Fatal("A workflow that nobody approved started a project.")
	}
	ref := func(kind webv1.DefinitionKind) *webv1.DefinitionRef {
		return &webv1.DefinitionRef{Kind: kind, Scope: webv1.DefinitionScope_DEFINITION_SCOPE_REPOSITORY, RepositoryId: f.repositoryID, Id: "scribe"}
	}
	profile, flow := ref(webv1.DefinitionKind_DEFINITION_KIND_AGENT), ref(webv1.DefinitionKind_DEFINITION_KIND_WORKFLOW)
	// The workflow and its profile came in one commit, so one decision approves both.
	f.decide(t, flow, 1, webv1.DefinitionDecision_DEFINITION_DECISION_APPROVE)
	project := f.create(t, "scribe", "Write a note", true)
	if text := f.instructionsOf(t, project.GetLeadAgentId()); !strings.Contains(text, "Write the first text.") {
		t.Fatal("The agent did not get the prompt of the approved revision.")
	}

	save := func(base uint32, text string) error {
		_, err := f.save(t, profile, base, &webv1.AgentProfile{Id: "scribe", Name: "Scribe", Purpose: "Writes notes", Prompt: text,
			Tools: []string{"return_result"}, Permissions: []string{"repository.read", "repository.write", "result.return"}}, nil)
		return err
	}
	f.writeDefinition(t, "agents/scribe/prompt.md", "A draft of a person.\n")
	if err := save(1, "Write the text of the website."); connect.CodeOf(err) != connect.CodeAborted {
		t.Fatalf("The save over a person's draft was answered with %v.", err)
	}
	if text, _ := os.ReadFile(prompt); string(text) != "A draft of a person.\n" {
		t.Fatalf("The save changed the person's draft to %q.", text)
	}
	f.commit(t, "Commit the draft")
	if got := f.readDefinitions(t).GetProposed(); len(got) != 1 || got[0].GetProposed().GetVersion() != 2 {
		t.Fatalf("The changed prompt proposes %v, want version 2 of the profile alone.", got)
	}
	f.decide(t, profile, 2, webv1.DefinitionDecision_DEFINITION_DECISION_APPROVE)
	if err := save(2, "Write the text of the website."); err != nil {
		t.Fatalf("The save over the approved revision was refused: %v", err)
	}
	if text, _ := os.ReadFile(prompt); string(text) != "Write the text of the website." {
		t.Fatalf("The save left the file at %q.", text)
	}
	if err := save(2, "Another text."); connect.CodeOf(err) != connect.CodeAborted {
		t.Fatalf("A save over an older version was answered with %v.", err)
	}
	if text := f.instructionsOf(t, f.create(t, "scribe", "While the save waits", true).GetLeadAgentId()); !strings.Contains(text, "A draft of a person.") {
		t.Fatal("A save without a commit took the place of the approved revision.")
	}
	saved := f.commit(t, "Commit the save")
	if got := f.readDefinitions(t).GetProposed(); len(got) != 1 || got[0].GetProposed().GetVersion() != 3 || got[0].GetProposed().GetSourceCommit() != saved {
		t.Fatalf("The commit of the save proposes %v, want version 3.", got)
	}
	f.decide(t, profile, 3, webv1.DefinitionDecision_DEFINITION_DECISION_APPROVE)
	if text := f.instructionsOf(t, f.create(t, "scribe", "After the approval", true).GetLeadAgentId()); !strings.Contains(text, "Write the text of the website.") {
		t.Fatal("The approved save did not reach the next run.")
	}
	if text := f.instructionsOf(t, project.GetLeadAgentId()); !strings.Contains(text, "Write the first text.") {
		t.Fatal("A later revision reached a run that was open.")
	}
}

// One file that is too large is named, and the other files are read. A commit that goes back to an
// earlier text is proposed again, also when the text between them was saved in the website and
// committed.
func TestWorkflowDefinitionsNameALargeFileAndProposeARevert(t *testing.T) {
	t.Parallel()
	f := newWorkflowsFixture(t)
	f.waitChoice(t)
	f.writeDefinition(t, "agents/scribe/agent.yaml", scribeManifest)
	f.writeDefinition(t, "agents/scribe/prompt.md", "The first text.")
	f.writeDefinition(t, "workflows/giant.json", strings.Repeat(" ", 200_000))
	f.commit(t, "Add a scribe")
	// The names and the texts come from the commit, whatever the folder holds beside it.
	f.writeDefinition(t, "agents/ghost/agent.yaml", "name: [")
	giant := filepath.Join(f.checkout, ".lgtm", "workflows", "giant.json")
	if err := os.Remove(giant); err != nil {
		t.Fatal(err)
	}
	got := f.readDefinitions(t)
	workflowGit(t, f.checkout, "checkout", "--", ".lgtm/workflows/giant.json")
	if err := os.RemoveAll(filepath.Join(f.checkout, ".lgtm", "agents", "ghost")); err != nil {
		t.Fatal(err)
	}
	if len(got.GetProposed()) != 1 || got.GetProposed()[0].GetRef().GetId() != "scribe" || len(got.GetProblems()) != 1 || !strings.Contains(got.GetProblems()[0], "giant.json") {
		t.Fatalf("The commit with a large file proposes %v with the problems %q.", got.GetProposed(), got.GetProblems())
	}
	ref := &webv1.DefinitionRef{Kind: webv1.DefinitionKind_DEFINITION_KIND_AGENT, Scope: webv1.DefinitionScope_DEFINITION_SCOPE_REPOSITORY, RepositoryId: f.repositoryID, Id: "scribe"}
	f.decide(t, ref, 1, webv1.DefinitionDecision_DEFINITION_DECISION_APPROVE)
	if _, err := f.save(t, ref, 1, &webv1.AgentProfile{Id: "scribe", Name: "Scribe", Purpose: "Writes notes", Prompt: "The text of the website.",
		Tools: []string{"return_result"}, Permissions: []string{"repository.read", "repository.write", "result.return"}}, nil); err != nil {
		t.Fatal(err)
	}
	// Nobody committed the save, so the commit still has the first text, which is no news.
	if got := f.readDefinitions(t); len(got.GetProposed()) != 0 {
		t.Fatalf("The commit before the save proposes %v.", got.GetProposed())
	}
	f.commit(t, "Save the scribe")
	if got := f.readDefinitions(t); len(got.GetProposed()) != 1 || got.GetProposed()[0].GetProposed().GetVersion() != 2 {
		t.Fatalf("The commit of the save proposes %v, want version 2.", got.GetProposed())
	}
	f.decide(t, ref, 2, webv1.DefinitionDecision_DEFINITION_DECISION_APPROVE)
	workflowGit(t, f.checkout, "revert", "--no-edit", "HEAD")
	revert := workflowGit(t, f.checkout, "rev-parse", "HEAD")
	got = f.readDefinitions(t)
	if len(got.GetProposed()) != 1 || got.GetProposed()[0].GetProposed().GetVersion() != 3 || got.GetProposed()[0].GetProposed().GetSourceCommit() != revert {
		t.Fatalf("The revert proposes %v, want version 3 at %s.", got.GetProposed(), revert)
	}
	f.decide(t, ref, 3, webv1.DefinitionDecision_DEFINITION_DECISION_APPROVE)
	if got := f.readDefinitions(t); len(got.GetProposed()) != 0 {
		t.Fatalf("The approved revert is proposed again: %v", got.GetProposed())
	}
}

// A workflow and its profile that the website saves into a repository are files of the checkout. They
// take effect together, when the owner approves them as a commit has them. The checkout's branch
// decides what waits, a rewritten commit is the same change, and a run that is open keeps its text.
func TestWorkflowSavesInARepositoryTakeEffectTogether(t *testing.T) {
	t.Parallel()
	f := newWorkflowsFixture(t)
	f.waitChoice(t)
	ref := func(kind webv1.DefinitionKind) *webv1.DefinitionRef {
		return &webv1.DefinitionRef{Kind: kind, Scope: webv1.DefinitionScope_DEFINITION_SCOPE_REPOSITORY, RepositoryId: f.repositoryID, Id: "scribe"}
	}
	profile, flow := ref(webv1.DefinitionKind_DEFINITION_KIND_AGENT), ref(webv1.DefinitionKind_DEFINITION_KIND_WORKFLOW)
	save := func(base uint32, text string) {
		t.Helper()
		steps := oneStep("main")
		steps[0].Instructions = "The step of " + text
		if version, err := f.save(t, profile, base, starterProfile("scribe", text), nil); err != nil || version != base+1 {
			t.Fatalf("The save gave %d, %v.", version, err)
		}
		if version, err := f.save(t, flow, base, nil, &webv1.Workflow{Version: 1, Id: "scribe", Name: "Scribe",
			Agents: []*webv1.WorkflowAgent{ownPlace("main", "scribe", nil)}, Steps: steps}); err != nil || version != base+1 {
			t.Fatalf("The save gave %d, %v.", version, err)
		}
	}
	waiting := func(when string, count int, commit string) {
		t.Helper()
		got := f.readDefinitions(t)
		if len(got.GetProposed()) != count || len(got.GetProblems()) != 0 || got.GetCommit() != commit {
			t.Fatalf("%s, the commit %s proposes %v, want %d.", when, commit, got, count)
		}
		for _, e := range got.GetProposed() {
			if e.GetProposed().GetSourceCommit() != commit || len(e.GetProposed().GetReplaces()) != count {
				t.Fatalf("%s, %s waits as %v.", when, e.GetRef().GetId(), e.GetProposed())
			}
		}
	}
	approve := func(version uint32) error {
		_, err := f.flows.DecideDefinition(t.Context(), partThreeBKeyed(&webv1.DecideDefinitionRequest{Ref: flow, Version: version, Decision: webv1.DefinitionDecision_DEFINITION_DECISION_APPROVE}))
		return err
	}
	main := workflowGit(t, f.checkout, "rev-parse", "HEAD")
	save(0, "the first draft")
	if got := workflowGit(t, f.checkout, "status", "--porcelain", "--untracked-files=all"); strings.Count(got, ".lgtm/") != 3 {
		t.Fatalf("The saves left %q in the checkout.", got)
	}
	waiting("Before a commit", 0, main)
	if err := approve(1); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("The approval without a commit gave %v.", err)
	}
	workflowGit(t, f.checkout, "switch", "--quiet", "--create", "drafts")
	waiting("After the commit", 2, f.commit(t, "Add a scribe"))
	workflowGit(t, f.checkout, "switch", "--quiet", "main")
	waiting("On the main branch", 0, main)
	if err := approve(1); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("The approval of a version that the main branch does not have gave %v.", err)
	}
	if _, err := f.projects.CreateProject(t.Context(), partThreeBKeyed(&webv1.CreateProjectRequest{RunnerId: f.id, Goal: "Write a note",
		Harness: "claude", SignInId: &f.claudeAccount, WorkflowId: "scribe", RepositoryId: f.repositoryID})); err == nil {
		t.Fatal("A workflow that nobody approved started a project.")
	}
	workflowGit(t, f.checkout, "merge", "--quiet", "--ff-only", "drafts")
	waiting("After the merge", 2, workflowGit(t, f.checkout, "rev-parse", "HEAD"))
	if err := approve(2); connect.CodeOf(err) != connect.CodeAborted {
		t.Fatalf("The approval that does not name the profile gave %v.", err)
	}
	f.decide(t, flow, 2, webv1.DefinitionDecision_DEFINITION_DECISION_APPROVE)
	told := func(project *webv1.CreateProjectResponse, version uint32, want string) {
		t.Helper()
		if text := f.instructionsOf(t, project.GetLeadAgentId()); !strings.Contains(text, want) {
			t.Fatalf("The agent was not told %q.", want)
		}
		run := f.runOf(t, project.GetProjectId())
		if run.GetWorkflowVersion() != version || run.GetAgents()[0].GetProfileVersion() != version {
			t.Fatalf("The run has version %d of the workflow and %d of the profile, want %d.", run.GetWorkflowVersion(), run.GetAgents()[0].GetProfileVersion(), version)
		}
	}
	older := f.create(t, "scribe", "The older run", true)
	told(older, 2, "the first draft")

	save(2, "the second draft")
	told(f.create(t, "scribe", "While the saves wait", true), 2, "the first draft")
	waiting("After the commit of the edit", 2, f.commit(t, "Edit the scribe"))
	workflowGit(t, f.checkout, "commit", "--quiet", "--amend", "-m", "Edit the scribe in other words")
	waiting("After the commit was rewritten", 2, workflowGit(t, f.checkout, "rev-parse", "HEAD"))
	told(f.create(t, "scribe", "While the commit waits", true), 2, "the first draft")
	f.decide(t, profile, 3, webv1.DefinitionDecision_DEFINITION_DECISION_APPROVE)
	told(f.create(t, "scribe", "After the approval", true), 3, "the second draft")
	told(older, 2, "the first draft")
}

// The main branch of a project's private folder is the project's own. After the writer's work was
// merged into it and the runner started again, the next agent sees that work, and main stays.
func TestWorkflowPrivateFolderKeepsMergedWork(t *testing.T) {
	t.Parallel()
	f := newWorkflowsFixture(t)
	f.saveProfile(t, 0, starterProfile("starter", "Work."))
	f.saveWorkflow(t, 0, &webv1.Workflow{Id: "pair", Name: "Pair", Agents: []*webv1.WorkflowAgent{ownPlace("main", "starter", nil), ownPlace("next", "starter", nil)},
		Steps: []*webv1.WorkflowStep{{Id: "do", Name: "Do", Agent: "main", Instructions: "Do the work."},
			{Id: "more", Name: "More", Agent: "next", After: []string{"do"}, Instructions: "Do more."}}})
	f.plan7 = func(n int, id string, _ *linkv1.StartAgent) sprintSevenConfig {
		config := f.config(id)
		config.Turns = [][]sprintSevenAction{{{Where: "where"}, sevenWait("go"), returnResult("result", "Done."), sevenWait("end")}}
		return config
	}
	project := f.create(t, "pair", "Write a note", false)
	first, _ := f.startAgentOf(t, project.GetLeadAgentId())
	where := f.where(t, first, "where")
	if err := os.WriteFile(filepath.Join(where.Folder, "note.txt"), []byte("merged"), 0o600); err != nil {
		t.Fatal(err)
	}
	workflowGit(t, where.Folder, "add", "note.txt")
	workflowGit(t, where.Folder, "commit", "--quiet", "-m", "Write a note")
	private := filepath.Dir(workflowGit(t, where.Folder, "rev-parse", "--path-format=absolute", "--git-common-dir"))
	workflowGit(t, private, "merge", "--quiet", "--ff-only", where.Branch)
	main := workflowGit(t, private, "rev-parse", "main")

	f.run.stop(t)
	f.run = startRunner(t, f.opts)
	f.leg = f.nextWelcomed(t, "the stream of the runner that started again")
	waitForClient(t, f.page, f.id, webv1.RunnerState_RUNNER_STATE_ONLINE)
	f.release(t, first, "go")
	run := f.waitRun(t, project.GetProjectId(), "the second agent", func(run *webv1.WorkflowRun) bool { return runStep(run, "more").GetAgentId() != "" })
	second, _ := f.startAgentOf(t, runStep(run, "more").GetAgentId())
	next := f.where(t, second, "where")
	if text, err := os.ReadFile(filepath.Join(next.Folder, "note.txt")); err != nil || string(text) != "merged" {
		t.Fatalf("The second agent does not see the merged work: %q, %v", text, err)
	}
	if got := workflowGit(t, private, "rev-parse", "main"); got != main {
		t.Fatalf("The main branch moved from %s to %s.", main, got)
	}
}

// An import reads the profiles and the workflows at the commit that it takes. They wait for the owner,
// a file that is not valid is named, and the import writes nothing into the checkout.
func TestWorkflowDefinitionsAtAnImport(t *testing.T) {
	t.Parallel()
	f := newWorkflowsFixture(t)
	f.waitChoice(t)
	f.writeDefinition(t, "agents/scribe/agent.yaml", scribeManifest)
	prompt := f.writeDefinition(t, "agents/scribe/prompt.md", "Write the first text.\n")
	f.writeDefinition(t, "workflows/scribe.json", scribeWorkflow)
	f.writeDefinition(t, "workflows/broken.json", "{")
	commit := f.commit(t, "Add a scribe")
	folder := scalar[string](t, f.db, "SELECT id FROM repository_folders WHERE repository_id=$1", f.repositoryID)
	files := lgtmv1connect.NewFileServiceClient(copyProjectHTTPClient(f.server.HTTPClient), f.server.URL)
	setup, err := files.RepositorySetup(t.Context(), partThreeBKeyed(&webv1.RepositorySetupRequest{
		Checkout: &webv1.CheckoutRef{Place: &webv1.CheckoutRef_FolderId{FolderId: folder}}, Action: "start_import", Head: commit,
		ExpectedBranch: proto.String("main"), ImportLead: &webv1.ImportLeadChoice{Harness: "claude", SignInId: &f.claudeAccount}}))
	if err != nil {
		t.Fatalf("The import did not start: %v", err)
	}
	if setup.Msg.GetActiveImportProjectId() == "" || setup.Msg.GetProposedDefinitions() != 2 ||
		len(setup.Msg.GetDefinitionProblems()) != 1 || !strings.Contains(setup.Msg.GetDefinitionProblems()[0], "broken.json") {
		t.Fatalf("The import answered project %q, %d waiting definitions and the problems %q.",
			setup.Msg.GetActiveImportProjectId(), setup.Msg.GetProposedDefinitions(), setup.Msg.GetDefinitionProblems())
	}
	list, err := f.flows.ListDefinitions(t.Context(), connect.NewRequest(&webv1.ListDefinitionsRequest{RepositoryId: f.repositoryID}))
	if err != nil {
		t.Fatal(err)
	}
	var waiting int
	for _, entry := range list.Msg.GetEntries() {
		if entry.GetRef().GetRepositoryId() != f.repositoryID {
			continue
		}
		if entry.GetCurrent() != nil || entry.GetProposed().GetSourceCommit() != commit {
			t.Errorf("The definition %s is %v after the import, want one that waits at the commit %s.", entry.GetRef().GetId(), entry, commit)
		}
		waiting++
	}
	if waiting != 2 {
		t.Errorf("%d definitions wait for the owner, want 2.", waiting)
	}
	// The import works on its own branch in its own folder.
	if text, _ := os.ReadFile(prompt); string(text) != "Write the first text.\n" || workflowGit(t, f.checkout, "status", "--porcelain") != "" ||
		workflowGit(t, f.checkout, "rev-parse", "HEAD") != commit {
		t.Error("The import changed the checkout.")
	}
	run := scalar[string](t, f.db, "SELECT workflow_id FROM workflow_runs WHERE project_id=$1", setup.Msg.GetActiveImportProjectId())
	if run != "repository-import" {
		t.Errorf("The import runs the workflow %q.", run)
	}
}

// repositoryRef names a definition of the fixture's repository.
func (f *workflowsFixture) repositoryRef(kind webv1.DefinitionKind, id string) *webv1.DefinitionRef {
	return &webv1.DefinitionRef{Kind: kind, Scope: webv1.DefinitionScope_DEFINITION_SCOPE_REPOSITORY, RepositoryId: f.repositoryID, Id: id}
}

func (f *workflowsFixture) opened(t *testing.T, ref *webv1.DefinitionRef, version uint32) *webv1.GetDefinitionResponse {
	t.Helper()
	reply, err := f.flows.GetDefinition(t.Context(), connect.NewRequest(&webv1.GetDefinitionRequest{Ref: ref, Version: &version}))
	if err != nil {
		t.Fatal(err)
	}
	return reply.Msg
}

// The owner approves one commit with its exact files. After another commit with the same meaning and
// other bytes was read, the approval and the rejection that the open page sends are refused.
func TestWorkflowApprovalNamesTheReviewedCommit(t *testing.T) {
	t.Parallel()
	f := newWorkflowsFixture(t)
	f.waitChoice(t)
	ref := f.repositoryRef(webv1.DefinitionKind_DEFINITION_KIND_AGENT, "scribe")
	if version, err := f.save(t, ref, 0, starterProfile("scribe", "Write the first text."), nil); err != nil || version != 1 {
		t.Fatalf("The save gave %d, %v.", version, err)
	}
	first := f.commit(t, "Add a scribe")
	f.readDefinitions(t)
	page := f.opened(t, ref, 1).GetVersion()
	if page.GetSourceCommit() != first {
		t.Fatalf("The page shows %v.", page)
	}
	f.writeDefinition(t, "agents/scribe/agent.yaml", fileText(filepath.Join(f.checkout, ".lgtm/agents/scribe/agent.yaml"))+"# A comment that the owner did not read.\n")
	second := f.commit(t, "Comment the scribe")
	f.readDefinitions(t)
	for _, decision := range []webv1.DefinitionDecision{webv1.DefinitionDecision_DEFINITION_DECISION_APPROVE, webv1.DefinitionDecision_DEFINITION_DECISION_REJECT} {
		if _, err := f.flows.DecideDefinition(t.Context(), partThreeBKeyed(&webv1.DecideDefinitionRequest{Ref: ref, Version: 1, Decision: decision, Replaces: page.GetReplaces()})); connect.CodeOf(err) != connect.CodeAborted {
			t.Fatalf("The decision %s of the older commit gave %v.", decision, err)
		}
	}
	if now := f.opened(t, ref, 1).GetVersion(); now.GetSourceCommit() != second || now.GetState() != webv1.DefinitionState_DEFINITION_STATE_PROPOSED {
		t.Fatalf("After the refusals the page shows %v.", now)
	}
	f.decide(t, ref, 1, webv1.DefinitionDecision_DEFINITION_DECISION_APPROVE)
}

// Half of a commit starts no run. The owner rejects the new profile of a commit, or its files are not
// valid, and the workflow of the same commit waits, also after an unrelated commit. A run gets the
// approved pair until a commit has the whole change in an accepted form.
func TestWorkflowNeverStartsWithHalfOfACommit(t *testing.T) {
	t.Parallel()
	f := newWorkflowsFixture(t)
	f.waitChoice(t)
	profile, flow := f.repositoryRef(webv1.DefinitionKind_DEFINITION_KIND_AGENT, "scribe"), f.repositoryRef(webv1.DefinitionKind_DEFINITION_KIND_WORKFLOW, "scribe")
	steps := func(text string) string {
		return strings.Replace(scribeWorkflow, "Do the work.", "The step of "+text, 1)
	}
	f.writeDefinition(t, "agents/scribe/agent.yaml", scribeManifest)
	f.writeDefinition(t, "agents/scribe/prompt.md", "The prompt of the first text.")
	f.writeDefinition(t, "workflows/scribe.json", steps("the first text."))
	f.commit(t, "Add a scribe")
	f.readDefinitions(t)
	f.decide(t, flow, 1, webv1.DefinitionDecision_DEFINITION_DECISION_APPROVE)
	told := func(when, step, prompt string) {
		t.Helper()
		project := f.create(t, "scribe", when, true)
		text := f.instructionsOf(t, project.GetLeadAgentId())
		_, start := f.startAgentOf(t, project.GetLeadAgentId())
		if !strings.Contains(text, "The prompt of "+prompt) || !strings.Contains(text+start.GetGoal(), "The step of "+step) {
			t.Fatalf("%s the run starts with %q and %q.", when, start.GetGoal(), text)
		}
	}
	blocked := func(when string, version uint32, problem bool) {
		t.Helper()
		shown := f.opened(t, flow, version).GetVersion()
		if b := shown.GetBlockers(); len(b) != 1 || b[0].GetVersion().GetRef().GetId() != "scribe" || (b[0].GetProblem() != "") != problem {
			t.Fatalf("%s the page names %v.", when, b)
		}
		if _, err := f.flows.DecideDefinition(t.Context(), partThreeBKeyed(&webv1.DecideDefinitionRequest{Ref: flow, Version: version,
			Decision: webv1.DefinitionDecision_DEFINITION_DECISION_APPROVE, Replaces: shown.GetReplaces()})); connect.CodeOf(err) != connect.CodeFailedPrecondition {
			t.Fatalf("%s the approval gave %v.", when, err)
		}
	}
	unrelated := func() {
		t.Helper()
		workflowGit(t, f.checkout, "commit", "--quiet", "--allow-empty", "-m", "An unrelated commit")
		f.readDefinitions(t)
	}
	f.writeDefinition(t, "agents/scribe/prompt.md", "The prompt of the second text.")
	f.writeDefinition(t, "workflows/scribe.json", steps("the second text."))
	f.commit(t, "Change the scribe")
	f.readDefinitions(t)
	f.decide(t, profile, 2, webv1.DefinitionDecision_DEFINITION_DECISION_REJECT)
	blocked("After the rejection", 2, false)
	unrelated()
	blocked("After an unrelated commit", 2, false)

	f.writeDefinition(t, "agents/scribe/agent.yaml", scribeManifest+"unknown: true\n")
	f.commit(t, "Break the scribe")
	if got := f.readDefinitions(t); len(got.GetProblems()) != 1 {
		t.Fatalf("The commit has the problems %q.", got.GetProblems())
	}
	blocked("With files that are not valid", 2, true)
	unrelated()
	blocked("After another unrelated commit", 2, true)
	told("While the change is blocked", "the first text.", "the first text.")

	f.writeDefinition(t, "agents/scribe/agent.yaml", scribeManifest)
	f.writeDefinition(t, "agents/scribe/prompt.md", "The prompt of the third text.")
	f.commit(t, "Repair the scribe")
	f.readDefinitions(t)
	f.decide(t, flow, 2, webv1.DefinitionDecision_DEFINITION_DECISION_APPROVE)
	told("After the approval", "the second text.", "the third text.")
}

// A save writes what the page showed, over the checkout that the page showed. When the manifest, which
// the page showed as unchanged, is removed or replaced before the save, the save is refused and leaves
// the prompt alone too. The files of a proposal follow the same rule.
func TestWorkflowSaveWritesWhatThePageShowed(t *testing.T) {
	t.Parallel()
	f := newWorkflowsFixture(t)
	f.waitChoice(t)
	ref := f.repositoryRef(webv1.DefinitionKind_DEFINITION_KIND_AGENT, "scribe")
	profile := func(text, purpose string) *webv1.AgentProfile {
		p := starterProfile("scribe", text)
		p.Purpose = purpose
		return p
	}
	if _, err := f.save(t, ref, 0, profile("Write the first text.", "Writes notes"), nil); err != nil {
		t.Fatal(err)
	}
	f.commit(t, "Add a scribe")
	f.readDefinitions(t)
	f.decide(t, ref, 1, webv1.DefinitionDecision_DEFINITION_DECISION_APPROVE)
	manifest, prompt := filepath.Join(f.checkout, ".lgtm/agents/scribe/agent.yaml"), filepath.Join(f.checkout, ".lgtm/agents/scribe/prompt.md")
	older := fileText(manifest)
	if _, err := f.save(t, ref, 1, profile("Write the second text.", "Writes long notes"), nil); err != nil {
		t.Fatal(err)
	}
	current := fileText(manifest)
	next := profile("Write the third text.", "Writes long notes")
	check := func() *webv1.CheckDefinitionResponse {
		t.Helper()
		reply, err := f.flows.CheckDefinition(t.Context(), connect.NewRequest(&webv1.CheckDefinitionRequest{Ref: ref, Definition: &webv1.CheckDefinitionRequest_Profile{Profile: next}}))
		if err != nil {
			t.Fatal(err)
		}
		return reply.Msg
	}
	put := func(path, text string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	base := f.opened(t, ref, 2)
	send := func(shown *webv1.CheckDefinitionResponse) (uint32, error) {
		reply, err := f.flows.SaveDefinition(t.Context(), partThreeBKeyed(&webv1.SaveDefinitionRequest{Ref: ref, Base: base.GetBase(), BaseSha256: base.GetBaseSha256(),
			Definition: &webv1.SaveDefinitionRequest_Profile{Profile: next}, FilesSha256: shown.GetFilesSha256()}))
		if err != nil {
			return 0, err
		}
		return reply.Msg.GetVersion(), nil
	}
	for name, drift := range map[string]func(){
		"removed":  func() { _ = os.Remove(manifest) },
		"replaced": func() { put(manifest, older) },
	} {
		put(manifest, current)
		shown := check()
		if len(shown.GetFiles()) != 1 || shown.GetFiles()[0].GetPath() != ".lgtm/agents/scribe/prompt.md" {
			t.Fatalf("The page shows %v.", shown.GetFiles())
		}
		drift()
		before := fileText(manifest)
		if _, err := send(shown); connect.CodeOf(err) != connect.CodeAborted {
			t.Fatalf("The save after the manifest was %s gave %v.", name, err)
		}
		if fileText(manifest) != before || fileText(prompt) != "Write the second text." {
			t.Fatalf("The refused save after the manifest was %s left %q and %q.", name, fileText(manifest), fileText(prompt))
		}
		if again := check(); len(again.GetFiles()) != 2 || again.GetFiles()[0].GetContent() != current {
			t.Fatalf("The new preview shows %v.", again.GetFiles())
		}
	}
	// An emptied file is an edit by hand.
	put(manifest, current)
	put(prompt, "")
	if shown := check(); shown.GetFilesProblem() == "" {
		t.Fatalf("Over an emptied file the page shows %v.", shown)
	} else if _, err := send(shown); connect.CodeOf(err) != connect.CodeAborted || fileText(prompt) != "" {
		t.Fatalf("The save over an emptied file gave %v and %q.", err, fileText(prompt))
	}

	// Another program replaces the prompt after the first of two writes.
	put(prompt, "Write the second text.")
	next = profile("Write the third text.", "Writes the longest notes")
	shown := check()
	if len(shown.GetFiles()) != 2 {
		t.Fatalf("The page shows %v.", shown.GetFiles())
	}
	other := filepath.Join(f.checkout, "other.md")
	put(other, "A text by hand.")
	edited := make(chan error, 1)
	go func() {
		for t.Context().Err() == nil {
			if text := fileText(manifest); text != current && text != "missing" {
				edited <- os.Rename(other, prompt)
				return
			}
		}
		edited <- t.Context().Err()
	}()
	_, err := send(shown)
	if err := <-edited; err != nil {
		t.Fatal(err)
	}
	if connect.CodeOf(err) != connect.CodeAborted || !strings.Contains(err.Error(), "wrote .lgtm/agents/scribe/agent.yaml and not .lgtm/agents/scribe/prompt.md") {
		t.Fatalf("The save that another program disturbed gave %v.", err)
	}
	if fileText(prompt) != "A text by hand." || !strings.Contains(fileText(manifest), "Writes the longest notes") {
		t.Fatalf("The disturbed save left %q and %q.", fileText(manifest), fileText(prompt))
	}
	if now := f.opened(t, ref, 2).GetVersions(); len(now) != 2 {
		t.Fatalf("The disturbed save stored a version: %v", now)
	}
	put(prompt, "Write the second text.")
	shown = check()
	if len(shown.GetFiles()) != 1 || shown.GetFiles()[0].GetPath() != ".lgtm/agents/scribe/prompt.md" {
		t.Fatalf("The new preview shows %v.", shown.GetFiles())
	}
	if version, err := send(shown); err != nil || version != 3 || fileText(prompt) != "Write the third text." {
		t.Fatalf("The next save gave %d, %v and %q.", version, err, fileText(prompt))
	}
	f.commit(t, "Save the scribe")
	f.readDefinitions(t)
	f.decide(t, ref, 3, webv1.DefinitionDecision_DEFINITION_DECISION_APPROVE)
}
