package projects_test

import (
	"context"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/actions"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/previews"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/requests"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/teams/selection"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/terminals"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/testruns"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
)

const (
	trackInvalidLink   = "The link is not an HTTPS or SSH link to a repository."
	trackHasProject    = "The repository has a project that is not archived."
	trackNotTracked    = "The repository is not tracked."
	trackSettingUp     = "The repository is being set up."
	setupFolderOnHost  = "The repository already has a folder on this machine."
	setupRoot          = "/repositories"
	setupLink          = "git@example.test:owner/tool.git"
	setupFolder        = setupRoot + "/tool"
	setupMessagePrefix = "This repository was just cloned for you."
)

// setupLinkDouble keeps the clone commands in a table of the test, because the Link part does not
// route CloneRepository yet. Starts go to the outbox as in the project tests.
type setupLinkDouble struct {
	*createProjectLinkDouble
}

func (*setupLinkDouble) CurrentRepositoryRoot(context.Context, *store.Tx, string) (string, error) {
	return setupRoot, nil
}

func (d *setupLinkDouble) EnqueueCommand(ctx context.Context, tx *store.Tx, machine string, command *linkv1.Command, ttl time.Duration) (string, error) {
	if command.GetCloneRepository() == nil {
		return d.createProjectLinkDouble.EnqueueCommand(ctx, tx, machine, command, ttl)
	}
	id, err := store.NewID()
	if err != nil {
		return "", err
	}
	payload, err := proto.Marshal(command)
	if err != nil {
		return "", err
	}
	_, err = tx.Exec(ctx, "INSERT INTO project_test_clones (id, machine_id, payload) VALUES ($1, $2, $3)", id, machine, payload)
	return id, err
}

type setupFixture struct {
	*createProjectFixture
	service *projects.Service
}

func newSetupFixture(t *testing.T) *setupFixture {
	t.Helper()
	base := newOperationFixture(t)
	base.approve(t)
	f := newCreateProjectFixture(t, base)
	// A removal of a repository reads the previews, terminals, action runs and test runs.
	if err := f.db.Migrate(t.Context(), setupParts()...); err != nil {
		t.Fatal(err)
	}
	f.applyLimit(t, f.machine, 4)
	execProjectMigrationSQL(t, f.observer,
		"CREATE TABLE project_test_clones (id text PRIMARY KEY, machine_id text NOT NULL, payload bytea NOT NULL)")
	return &setupFixture{createProjectFixture: f, service: f.projectService(t, f.db, &setupLinkDouble{f.commands})}
}

// setupParts names every part that the database of a set-up fixture holds.
func setupParts(more ...store.Migrations) []store.Migrations {
	return append([]store.Migrations{auth.Migrations(), machines.Migrations(), link.Migrations(), projects.Migrations(), workflow.Migrations(),
		requests.Migrations(), agents.Migrations(), previews.Migrations(), terminals.Migrations(), actions.Migrations(), testruns.Migrations()}, more...)
}

func (f *setupFixture) track(t *testing.T, link, key string) *webv1.Repository {
	t.Helper()
	result := runProjectCall(t.Context(), f.service.TrackRepository, &webv1.TrackRepositoryRequest{Link: link}, key)
	reply, ok := result.reply.(*webv1.TrackRepositoryResponse)
	if result.err != nil || !ok || reply.GetRepository() == nil {
		t.Fatalf("TrackRepository of %q must return the repository, got %v.", link, result.err)
	}
	return reply.GetRepository()
}

func (f *setupFixture) setUp(t *testing.T, repository, key string) operationResult {
	t.Helper()
	return runProjectCall(t.Context(), f.service.SetUpRepository, &webv1.SetUpRepositoryRequest{
		RepositoryId: repository, RunnerId: f.machine, Harness: new("claude"), ModelId: new("model"),
	}, key)
}

// clone returns the operation and command of the repository's set-up, and its staged command.
func (f *setupFixture) clone(t *testing.T, repository string) (string, string, *linkv1.CloneRepository) {
	t.Helper()
	var operation, command string
	var payload []byte
	if err := f.observer.QueryRow(t.Context(), `
SELECT s.operation_id, s.command_id, c.payload
FROM repository_setups s JOIN project_test_clones c ON c.id = s.command_id
WHERE s.repository_id = $1`, repository).Scan(&operation, &command, &payload); err != nil {
		t.Fatal("The set-up must store its operation beside a staged CloneRepository.")
	}
	var staged linkv1.Command
	if proto.Unmarshal(payload, &staged) != nil || staged.GetCloneRepository() == nil {
		t.Fatal("The staged command must be a CloneRepository.")
	}
	return operation, command, staged.GetCloneRepository()
}

func (f *setupFixture) apply(t *testing.T, cloned *linkv1.RepositoryCloned) {
	t.Helper()
	if err := f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyRepositoryCloned(ctx, tx, f.machine, cloned)
	}); err != nil {
		t.Fatalf("The clone's report must apply, got %v.", err)
	}
}

func (f *setupFixture) settle(t *testing.T, command string, clone *linkv1.CloneRepository, outcome link.SettlementOutcome) {
	t.Helper()
	settlement := link.Settlement{MachineID: f.machine, Outcome: outcome, Command: &linkv1.Command{
		Id: command, Action: &linkv1.Command_CloneRepository{CloneRepository: clone},
	}}
	if err := f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		return f.service.SettleCloneCommand(ctx, tx, settlement)
	}); err != nil {
		t.Fatal("The settlement of the clone must apply.")
	}
}

func (f *setupFixture) repository(t *testing.T, id string) *webv1.Repository {
	t.Helper()
	var found *webv1.Repository
	if err := f.db.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
		var err error
		found, err = projects.LoadRepositoryForTest(ctx, tx, id)
		return err
	}); err != nil {
		t.Fatal("The fixture could not load the repository's projection.")
	}
	return found
}

func clonedFacts(operation, command string) *linkv1.RepositoryCloned {
	return &linkv1.RepositoryCloned{OperationId: operation, CommandId: command,
		Result: &linkv1.RepositoryCloned_Facts{Facts: &linkv1.FolderFacts{
			ResolvedPath: setupFolder, Name: "tool", MainBranch: "trunk", CheckedOutBranch: new("trunk"),
			FirstCommit: new(rootOf("first-commit")), RootCommits: []string{rootOf("first-commit")}, Clean: true, RemoteOmitted: true,
		}}}
}

func clonedRefusal(operation, command string, refusal linkv1.CloneRefusal) *linkv1.RepositoryCloned {
	return &linkv1.RepositoryCloned{OperationId: operation, CommandId: command,
		Result: &linkv1.RepositoryCloned_Refusal{Refusal: refusal}}
}

// TestTrackAndUntrackRepository checks tracking by link, the match of an equal remote, and the
// refusals of untracking.
func TestTrackAndUntrackRepository(t *testing.T) {
	t.Parallel()
	f := newSetupFixture(t)

	repository := f.track(t, "https://example.test/owner/notes.git", "track-notes")
	if !repository.GetTracked() || repository.GetCloneLink() != "https://example.test/owner/notes.git" ||
		repository.GetName() != "notes" || repository.GetLetters() != "NO" || len(repository.GetFolders()) != 0 || repository.Setup != nil {
		t.Error("A new tracked repository must carry its link and name, and have no folder.")
	}
	if again := f.track(t, "https://EXAMPLE.test/owner/notes.git", "track-notes-again"); again.GetId() != repository.GetId() || again.GetLetters() != "NO" {
		t.Error("A link with an equal remote must return the tracked repository.")
	}

	// A repository that a machine reported is tracked by an equal link, and keeps its folder.
	existing := seedSprintFiveRepository(t, f.observer)
	execProjectMigrationSQL(t, f.observer, "UPDATE repositories SET remote = 'ssh://example.test/owner/tool.git' WHERE id = $1", existing)
	f.addFolder(t, f.machine, existing, "/work/tool", nil)
	if found := f.track(t, setupLink, "track-existing"); found.GetId() != existing || !found.GetTracked() ||
		found.GetCloneLink() != setupLink || len(found.GetFolders()) != 1 || found.GetName() != "sample" {
		t.Error("The short SSH form must match the stored remote, mark it tracked, and keep its link with the user name.")
	}

	for _, link := range []string{"https://owner:secret@example.test/owner/notes.git", "file:///srv/notes"} {
		requireOperationRefusal(t, runProjectCall(t.Context(), f.service.TrackRepository,
			&webv1.TrackRepositoryRequest{Link: link}, "track-invalid"), connect.CodeInvalidArgument, trackInvalidLink)
	}

	untrack := func(id, key string) operationResult {
		return runProjectCall(t.Context(), f.service.UntrackRepository, &webv1.UntrackRepositoryRequest{RepositoryId: id}, key)
	}
	f.addFolder(t, f.machine, existing, "/work/tool-second", nil)
	if result := untrack(existing, "untrack-existing"); result.err != nil {
		t.Fatalf("A repository with folders and no project must be removed, got %v.", result.err)
	}
	if observeCreateProject[bool](t, f.createProjectFixture, `
SELECT EXISTS (SELECT FROM repositories WHERE id = $1)
    OR EXISTS (SELECT FROM repository_folders WHERE repository_id = $1)`, existing) {
		t.Error("Untracking must remove the repository and its folder records.")
	}
	if result := untrack(existing, "untrack-existing"); result.err != nil {
		t.Errorf("Replaying a successful removal must return its receipt, got %v.", result.err)
	}
	untracked := seedSprintFiveRepository(t, f.observer)
	requireOperationRefusal(t, untrack(untracked, "untrack-untracked"), connect.CodeFailedPrecondition, trackNotTracked)
	if result := untrack(repository.GetId(), "untrack-notes"); result.err != nil {
		t.Fatalf("A tracked repository without a folder must be removed, got %v.", result.err)
	}
	if observeCreateProject[bool](t, f.createProjectFixture, "SELECT EXISTS (SELECT FROM repositories WHERE id = $1)", repository.GetId()) {
		t.Error("UntrackRepository must remove the repository.")
	}
	if observeCreateProject[string](t, f.createProjectFixture,
		"SELECT change FROM feed WHERE topic = 'repositories' AND key = $1 ORDER BY position DESC LIMIT 1", repository.GetId()) != "removed" {
		t.Error("UntrackRepository must publish the removal on the repositories watch.")
	}
	if replacement := f.track(t, "https://example.test/owner/notes.git", "track-notes-replacement"); replacement.GetId() == repository.GetId() || replacement.GetLetters() != "NA" {
		t.Error("Tracking a removed repository again must give it a new identifier and new letters.")
	}
}

// TestSetUpRepository checks a set-up from its call through the clone's report to the start of
// the repository's agent, and the refusals and failures on the way.
func TestSetUpRepository(t *testing.T) {
	t.Parallel()
	f := newSetupFixture(t)
	repository := f.track(t, setupLink, "track-tool").GetId()

	reported := seedSprintFiveRepository(t, f.observer)
	requireOperationRefusal(t, f.setUp(t, reported, "setup-untracked"), connect.CodeFailedPrecondition, trackNotTracked)

	execProjectMigrationSQL(t, f.observer, "UPDATE machines SET ready_at = NULL")
	requireOperationRefusal(t, f.setUp(t, repository, "setup-while-starting"), connect.CodeUnavailable, operationUnavailable)
	f.ready(t)
	reply, ok := f.setUp(t, repository, "setup-first").reply.(*webv1.SetUpRepositoryResponse)
	if !ok {
		t.Fatal("SetUpRepository must return its operation at once.")
	}
	operation, command, clone := f.clone(t, repository)
	if reply.GetOperationId() != operation || clone.GetOperationId() != operation || clone.GetCloneLink() != setupLink ||
		clone.GetName() != "tool" || clone.GetExpectedRoot() != setupRoot {
		t.Error("The clone must name the operation, the link with its user name, the folder name and the root.")
	}
	if setup := f.repository(t, repository).GetSetup(); setup.GetRunnerId() != f.machine ||
		setup.GetState() != webv1.RepositorySetupState_REPOSITORY_SETUP_STATE_CLONING || setup.GetStartedAt() == nil {
		t.Error("The repository must show the machine and the state cloning while it clones.")
	}
	requireOperationRefusal(t, f.setUp(t, repository, "setup-twice"), connect.CodeFailedPrecondition, trackSettingUp)
	requireOperationRefusal(t, runProjectCall(t.Context(), f.service.UntrackRepository,
		&webv1.UntrackRepositoryRequest{RepositoryId: repository}, "untrack-cloning"), connect.CodeFailedPrecondition, trackSettingUp)

	// A refused clone leaves the repository tracked with the reason. A late report of another
	// command changes nothing.
	f.apply(t, clonedRefusal(operation, command, linkv1.CloneRefusal_CLONE_REFUSAL_NAME_EXISTS))
	failed := f.repository(t, repository)
	if !failed.GetTracked() || failed.GetSetup().GetState() != webv1.RepositorySetupState_REPOSITORY_SETUP_STATE_FAILED ||
		failed.GetSetup().GetFailure() != webv1.CloneFailureReason_CLONE_FAILURE_REASON_NAME_EXISTS {
		t.Error("A refused clone must leave the repository tracked, with the state failed and the reason.")
	}
	f.apply(t, clonedFacts(operation, projectMigrationID(t)))
	if len(f.repository(t, repository).GetFolders()) != 0 {
		t.Error("A report of another command must not store a folder.")
	}

	// A clone that the machine did not take fails with "not taken".
	f.setUp(t, repository, "setup-second")
	operation, command, clone = f.clone(t, repository)
	f.settle(t, command, clone, link.OutcomeExpired)
	if f.repository(t, repository).GetSetup().GetFailure() != webv1.CloneFailureReason_CLONE_FAILURE_REASON_NOT_TAKEN {
		t.Error("An expired clone must fail with the reason not taken.")
	}

	// A clone whose outcome became unknown still applies its late report.
	f.setUp(t, repository, "setup-third")
	operation, command, clone = f.clone(t, repository)
	f.settle(t, command, clone, link.OutcomeInterrupted)
	if f.repository(t, repository).GetSetup().GetFailure() != webv1.CloneFailureReason_CLONE_FAILURE_REASON_UNKNOWN {
		t.Error("An interrupted clone must fail with the reason unknown.")
	}
	f.apply(t, clonedFacts(operation, command))
	done := f.repository(t, repository)
	if done.Setup != nil || len(done.GetFolders()) != 1 || done.GetFolders()[0].GetResolvedPath() != setupFolder ||
		done.GetMainBranch() != "trunk" || done.GetFirstCommit() != rootOf("first-commit") || !done.GetTracked() {
		t.Error("A clone must store its folder, the main branch and first commit, and clear the set-up.")
	}
	lead := observeCreateProject[string](t, f.createProjectFixture, `
SELECT lead_agent_id FROM projects WHERE repository_id = $1 AND kind = 'repository' AND NOT archived`, repository)
	if start := f.leadStart(t, lead); start.GetResolvedPath() != setupFolder || start.GetModelId() != "model" ||
		start.GetToolSet() != linkv1.AgentToolSet_AGENT_TOOL_SET_REPOSITORY || start.WorktreeBranch != nil ||
		len(start.GetGoal()) <= len(setupMessagePrefix) || start.GetGoal()[:len(setupMessagePrefix)] != setupMessagePrefix {
		t.Error("The repository agent must start in the clone with the setup message and the set-up's choices.")
	}
	if f.savedLead(t, lead).GetName() != "Repository agent" {
		t.Error("The lead of the set-up must be the repository agent.")
	}

	requireOperationRefusal(t, f.setUp(t, repository, "setup-again"), connect.CodeAlreadyExists, setupFolderOnHost)

	// A repository named like a folder that the runner keeps beside its repositories is tracked,
	// and its set-up is refused before a clone is sent (m3 of the second conformance review of
	// repositories in full).
	reserved := f.track(t, "https://example.test/owner/Worktrees.git", "track-reserved").GetId()
	requireOperationRefusal(t, f.setUp(t, reserved, "setup-reserved"), connect.CodeFailedPrecondition, repositoryNameReserved)
	if f.repository(t, reserved).Setup != nil {
		t.Error("A refused set-up must store no set-up.")
	}
}

// TestSetUpRepositoryAgentRefused checks a clone whose repository agent cannot start: the folder
// is stored, and the set-up stays failed with the reason until the agent starts on the folder (m6
// of the conformance review of repositories in full). An unexpected error of the start does the same,
// because the report would never apply otherwise.
func TestSetUpRepositoryAgentRefused(t *testing.T) {
	t.Parallel()
	for name, unexpected := range map[string]bool{"a full machine": false, "an unexpected error": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			setUpWithARefusedAgent(t, unexpected)
		})
	}
}

func setUpWithARefusedAgent(t *testing.T, unexpected bool) {
	f := newSetupFixture(t)
	repository := f.track(t, setupLink, "track-refused").GetId()
	f.setUp(t, repository, "setup-refused")
	operation, command, _ := f.clone(t, repository)
	if unexpected {
		execProjectMigrationSQL(t, f.observer, "ALTER TABLE project_test_leads RENAME TO project_test_leads_gone")
	} else {
		f.applyLimit(t, f.machine, 0)
	}
	f.apply(t, clonedFacts(operation, command))
	refused := f.repository(t, repository)
	if len(refused.GetFolders()) != 1 || refused.GetSetup().GetState() != webv1.RepositorySetupState_REPOSITORY_SETUP_STATE_FAILED ||
		refused.GetSetup().GetFailure() != webv1.CloneFailureReason_CLONE_FAILURE_REASON_AGENT_REFUSED {
		t.Fatalf("A clone whose agent was refused must store its folder and fail the set-up with the reason, got %v.", refused.GetSetup())
	}
	if observeCreateProject[bool](t, f.createProjectFixture,
		"SELECT EXISTS (SELECT FROM projects WHERE repository_id = $1)", repository) {
		t.Fatal("A refused agent must leave no project.")
	}

	if unexpected {
		execProjectMigrationSQL(t, f.observer, "ALTER TABLE project_test_leads_gone RENAME TO project_test_leads")
	}
	f.applyLimit(t, f.machine, 4)
	msg := createProjectRequest(f.machine, repository)
	msg.Kind = webv1.ProjectKind_PROJECT_KIND_REPOSITORY
	requireCreatedProject(t, runCreateProject(t.Context(), f.service, msg, "start-refused-agent"))
	if started := f.repository(t, repository); started.Setup != nil || len(started.GetFolders()) != 1 {
		t.Fatalf("The repository agent's start on the folder must end the failed set-up, got %v.", started.GetSetup())
	}
}

// TestSetUpRepositoryWithoutAnAgent checks the owner's decision of 2026-12-07 that a clone does not
// need an agent. A set-up without a harness clones the repository, stores the folder and starts no
// agent, and the repository's agent starts later on the folder with CreateProject of the kind
// repository.
func TestSetUpRepositoryWithoutAnAgent(t *testing.T) {
	t.Parallel()
	f := newSetupFixture(t)
	repository := f.track(t, setupLink, "track-agentless").GetId()
	bare := func(key string, edit func(*webv1.SetUpRepositoryRequest)) operationResult {
		msg := &webv1.SetUpRepositoryRequest{RepositoryId: repository, RunnerId: f.machine}
		if edit != nil {
			edit(msg)
		}
		return runProjectCall(t.Context(), f.service.SetUpRepository, msg, key)
	}

	// A choice of the agent without a harness, or an empty harness, is refused.
	level := webv1.PermissionLevel_PERMISSION_LEVEL_AUTOMATIC_REVIEW
	for key, edit := range map[string]func(*webv1.SetUpRepositoryRequest){
		"setup-model-alone":  func(m *webv1.SetUpRepositoryRequest) { m.ModelId = new("model") },
		"setup-effort-alone": func(m *webv1.SetUpRepositoryRequest) { m.EffortId = new("high") },
		"setup-level-alone":  func(m *webv1.SetUpRepositoryRequest) { m.PermissionLevel = &level },
		"setup-empty":        func(m *webv1.SetUpRepositoryRequest) { m.Harness = new("") },
	} {
		requireOperationRefusal(t, bare(key, edit), connect.CodeInvalidArgument, "The identifier, turn, or agent choice is invalid.")
	}
	if f.repository(t, repository).Setup != nil {
		t.Fatal("A refused set-up must store no set-up.")
	}

	reply, ok := bare("setup-agentless", nil).reply.(*webv1.SetUpRepositoryResponse)
	if !ok {
		t.Fatal("SetUpRepository without a harness must return its operation at once.")
	}
	operation, command, clone := f.clone(t, repository)
	if reply.GetOperationId() != operation || clone.GetName() != "tool" || clone.GetExpectedRoot() != setupRoot {
		t.Error("A clone without an agent must name the operation, the folder name and the root, as any clone does.")
	}
	if again, ok := bare("setup-agentless", nil).reply.(*webv1.SetUpRepositoryResponse); !ok || again.GetOperationId() != operation {
		t.Error("A replay of the set-up without an agent must return the same operation.")
	}
	if observeCreateProject[bool](t, f.createProjectFixture, `
SELECT harness IS NOT NULL OR model_id IS NOT NULL OR effort_id IS NOT NULL OR permission_level IS NOT NULL
FROM repository_setups WHERE repository_id = $1`, repository) {
		t.Error("A set-up without an agent must store no harness, model, effort or level.")
	}
	if setup := f.repository(t, repository).GetSetup(); setup.GetState() != webv1.RepositorySetupState_REPOSITORY_SETUP_STATE_CLONING {
		t.Error("The repository must show the state cloning while it clones.")
	}

	f.apply(t, clonedFacts(operation, command))
	done := f.repository(t, repository)
	if done.Setup != nil || len(done.GetFolders()) != 1 || done.GetFolders()[0].GetResolvedPath() != setupFolder || done.GetMainBranch() != "trunk" {
		t.Fatalf("A clone without an agent must store its folder and end its set-up, got %v.", done.GetSetup())
	}
	if observeCreateProject[bool](t, f.createProjectFixture, "SELECT EXISTS (SELECT FROM projects WHERE repository_id = $1)", repository) {
		t.Fatal("A clone without an agent must start no agent and make no project.")
	}

	// The person chooses an agent later, and it starts in the clone.
	msg := createProjectRequest(f.machine, repository)
	msg.Kind = webv1.ProjectKind_PROJECT_KIND_REPOSITORY
	requireCreatedProject(t, runCreateProject(t.Context(), f.service, msg, "start-agent-later"))
	lead := observeCreateProject[string](t, f.createProjectFixture, `
SELECT lead_agent_id FROM projects WHERE repository_id = $1 AND kind = 'repository' AND NOT archived`, repository)
	if start := f.leadStart(t, lead); start.GetResolvedPath() != setupFolder || start.GetToolSet() != linkv1.AgentToolSet_AGENT_TOOL_SET_REPOSITORY {
		t.Error("The repository agent that the person starts later must work in the clone.")
	}
	requireOperationRefusal(t, bare("setup-agentless-again", nil), connect.CodeAlreadyExists, setupFolderOnHost)
}

// TestTrackedRepositoryRemoval checks that a machine's removal keeps a tracked repository, fails
// its running set-up, and archives the repository project of a main checkout on the machine.
func TestTrackedRepositoryRemoval(t *testing.T) {
	t.Parallel()
	f := newSetupFixture(t)
	repository := f.track(t, setupLink, "track-removal").GetId()
	f.setUp(t, repository, "setup-removal")
	operation, command, _ := f.clone(t, repository)
	f.apply(t, clonedFacts(operation, command))

	other := f.track(t, "https://example.test/owner/other.git", "track-other").GetId()
	f.setUp(t, other, "setup-other")
	// A tracked repository whose only folder the owner added has no project to keep it.
	bare := f.track(t, "https://example.test/owner/bare.git", "track-bare").GetId()
	f.addFolder(t, f.machine, bare, "/work/bare", nil)

	if err := f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		return f.service.RemoveMachine(ctx, tx, f.machine)
	}); err != nil {
		t.Fatal("The machine's removal must apply.")
	}
	for _, id := range []string{repository, bare} {
		kept := f.repository(t, id)
		if kept == nil || !kept.GetTracked() || len(kept.GetFolders()) != 0 {
			t.Fatal("A tracked repository must stay, without a folder, when its last folder is removed.")
		}
	}
	if observeCreateProject[bool](t, f.createProjectFixture,
		"SELECT EXISTS (SELECT FROM projects WHERE repository_id = $1 AND kind = 'repository' AND NOT archived)", repository) {
		t.Error("The repository project of a removed machine must be archived, so that the repository can be set up again.")
	}
	if f.repository(t, other).GetSetup().GetFailure() != webv1.CloneFailureReason_CLONE_FAILURE_REASON_MACHINE_REMOVED {
		t.Error("A set-up that the removed machine cloned must fail with the reason machine removed.")
	}
}

// TestSetUpRepositoryChecksTheLevelBeforeTheClone holds review M3 of issue 272: the level of the
// repository agent is checked before the clone is queued, with the fixed refusal, and a clone
// whose agent is refused for its level still stores its folder and fails the set-up with the
// reason, so that its report is never stuck.
func TestSetUpRepositoryChecksTheLevelBeforeTheClone(t *testing.T) {
	t.Parallel()
	f := newSetupFixture(t)
	f.agents.levels = map[string]selection.Levels{"codex": {1, 3, 4, 5}, "claude": {1, 2, 3, 4, 5}}
	ask := webv1.PermissionLevel_PERMISSION_LEVEL_ASK_BEFORE_EVERY_CHANGE
	setUp := func(repository, key, harness string) operationResult {
		return runProjectCall(t.Context(), f.service.SetUpRepository, &webv1.SetUpRepositoryRequest{
			RepositoryId: repository, RunnerId: f.machine, Harness: &harness, ModelId: new("model"), PermissionLevel: &ask,
		}, key)
	}

	refused := f.track(t, setupLink, "track-codex").GetId()
	requireOperationRefusal(t, setUp(refused, "setup-codex", "codex"), connect.CodeFailedPrecondition,
		"This harness does not offer that permission level.")
	if f.repository(t, refused).Setup != nil || observeCreateProject[bool](t, f.createProjectFixture,
		"SELECT EXISTS (SELECT FROM project_test_clones)") {
		t.Fatal("A set-up refused for its level must store no set-up and queue no clone.")
	}

	// The description changed after the clone was queued: the report still stores the folder.
	if result := setUp(refused, "setup-claude", "claude"); result.err != nil {
		t.Fatalf("A Claude Code set-up at Ask before every change was refused: %v", result.err)
	}
	operation, command, _ := f.clone(t, refused)
	f.agents.levels["claude"] = selection.Levels{1, 3, 4, 5}
	f.apply(t, clonedFacts(operation, command))
	stored := f.repository(t, refused)
	if len(stored.GetFolders()) != 1 || stored.GetSetup().GetFailure() != webv1.CloneFailureReason_CLONE_FAILURE_REASON_AGENT_REFUSED {
		t.Fatalf("A clone whose agent was refused for its level must store its folder and fail the set-up, got %v.", stored.GetSetup())
	}
}
