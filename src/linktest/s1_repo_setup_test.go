package linktest

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/servertest"
)

// The paired checks P5, P6 and the mounted part of P8 of stage 1, part 5.

// repositorySetupMessage is the whole first input of the repository agent of a set-up: its
// inspection prompt alone, without the steps of its project's phase (issue 1894, review round 1).
const repositorySetupMessage = "This repository was just cloned for you. Read the repository. " +
	"Introduce its instructions file in the conversation and summarise it as material awaiting approval. " +
	"Point to Approve, Refuse and Open file in the conversation. Opening the file does not approve it. " +
	"Find out how it is built and how its tests run, and run its tests when that is safe. " +
	"Then report what you found. Do not change, add or remove any file."

// P5. TrackRepository stores a repository with no folder. UntrackRepository removes it. A second
// tracked repository is set up on a machine: the clone appears in the repository folder, the folder
// is stored, and the repository agent starts in it with the setup message. UntrackRepository then
// removes the repository, stops its agent and leaves the clone on the disk. A clone into an
// existing name is refused, and the repository stays tracked with the state "failed".
//
// The "remote" is a bare repository on the same disk. Git's rewriting of a link in the client's own
// Git settings points the HTTPS link at it. The client runs as a subprocess, because only then are
// its home folder and its Git settings its own.
func TestS1RepoTrackAndSetUp(t *testing.T) {
	const first = "https://example.invalid/fixture/first.git"
	const widget = "https://example.invalid/fixture/widget.git"
	const taken = "https://example.invalid/fixture/taken.git"
	f := newS1RepoFixture(t, lifecycleOptions{process: true})
	bare, bareHead := s1RepoBareRemote(t)
	settings := "[url \"" + bare + "\"]\n\tinsteadOf = " + widget + "\n"
	if os.WriteFile(filepath.Join(f.opts.Getenv("HOME"), ".gitconfig"), []byte(settings), 0o600) != nil {
		t.Fatal("Could not write the client's own Git settings.")
	}

	// Track and untrack a repository on no machine.
	tracked := f.track(t, first)
	if !tracked.GetTracked() || len(tracked.GetFolders()) != 0 || tracked.GetCloneLink() != first || tracked.GetName() != "first" {
		t.Fatalf("TrackRepository stored %v, want a tracked repository named first with its link and no folder.", tracked)
	}
	if _, err := f.projects.UntrackRepository(t.Context(), s1RepoKeyed(&webv1.UntrackRepositoryRequest{RepositoryId: tracked.GetId()})); err != nil {
		t.Fatalf("UntrackRepository refused a tracked repository without a folder (%s).", connect.CodeOf(err))
	}
	waitFor(t, sprintSixWait, "the untracked repository to leave the watch", func() bool {
		return !slices.ContainsFunc(f.repositories.all(), func(repository *webv1.Repository) bool {
			return repository.GetId() == tracked.GetId()
		})
	})

	// Set up a tracked repository on the machine.
	repository := f.track(t, widget).GetId()
	if f.setUp(t, repository) == "" {
		t.Fatal("SetUpRepository returned no operation.")
	}
	clone := filepath.Join(sprintSevenRealPath(t, f.root), "widget")
	stored := f.repository(t, repository, "the cloned repository's folder", func(repository *webv1.Repository) bool {
		return len(repository.GetFolders()) == 1 && repository.Setup == nil
	})
	if folder := stored.GetFolders()[0]; folder.GetClientId() != f.id || folder.GetResolvedPath() != clone || !stored.GetTracked() {
		t.Fatalf("The set-up stored the folder %s on %s, want the clone in the machine's repository folder.",
			filepath.Base(folder.GetResolvedPath()), folder.GetClientId())
	}
	if head := sprintSevenGit(t, clone, "rev-parse", "HEAD"); head != bareHead {
		t.Fatal("The clone does not hold the remote's commit.")
	}
	project := f.projectsSeen.waitItem(t, "the repository project of the set-up", func(project *webv1.Project) bool {
		return project.GetRepositoryId() == repository && project.GetKind() == webv1.ProjectKind_PROJECT_KIND_REPOSITORY
	})
	agent := project.GetLeadAgentId()
	_, start := f.startAgentOf(t, agent)
	if sprintSevenRealPath(t, start.GetResolvedPath()) != clone || start.WorktreeBranch != nil ||
		start.GetToolSet() != linkv1.AgentToolSet_AGENT_TOOL_SET_REPOSITORY ||
		start.GetGoal() != repositorySetupMessage {
		t.Fatalf("The repository agent started with the goal %q in %s, want the setup message alone in the clone.",
			start.GetGoal(), filepath.Base(start.GetResolvedPath()))
	}
	f.log.wait(t, sprintSixWait, "the repository agent to answer the setup message", agent, func(agent *webv1.Agent) bool {
		return agent.GetRole() == webv1.AgentRole_AGENT_ROLE_REPOSITORY_AGENT && sprintFiveIdle(agent)
	})

	// The owner removes the set-up repository (issue 1537). The removal stops the repository agent
	// and archives its project in the same step, the repository leaves the watch, and the clone
	// stays on the machine's disk.
	if _, err := f.projects.UntrackRepository(t.Context(), s1RepoKeyed(&webv1.UntrackRepositoryRequest{RepositoryId: repository})); err != nil {
		t.Fatalf("UntrackRepository refused a set-up repository whose only project is its own (%s).", sprintSevenErr(err))
	}
	f.log.wait(t, sprintSixWait, "the repository agent to stop with its repository", agent, func(agent *webv1.Agent) bool {
		return agent.GetState() == webv1.AgentState_AGENT_STATE_STOPPED
	})
	f.project(t, project.GetId(), "the archived project of the removed repository", (*webv1.Project).GetArchived)
	waitFor(t, sprintSixWait, "the removed repository to leave the watch", func() bool {
		return !slices.ContainsFunc(f.repositories.all(), func(listed *webv1.Repository) bool { return listed.GetId() == repository })
	})
	if head := sprintSevenGit(t, clone, "rev-parse", "HEAD"); head != bareHead {
		t.Fatal("The removal of the repository changed its clone on the machine's disk.")
	}

	// A clone into a name that exists is refused, and the repository stays tracked.
	if os.Mkdir(filepath.Join(f.root, "taken"), 0o700) != nil {
		t.Fatal("Could not make the folder that the clone must not replace.")
	}
	refused := f.track(t, taken).GetId()
	f.setUp(t, refused)
	failed := f.repository(t, refused, "the failed set-up", func(repository *webv1.Repository) bool {
		return repository.GetSetup().GetState() == webv1.RepositorySetupState_REPOSITORY_SETUP_STATE_FAILED
	})
	if failed.GetSetup().GetFailure() != webv1.CloneFailureReason_CLONE_FAILURE_REASON_NAME_EXISTS || !failed.GetTracked() ||
		len(failed.GetFolders()) != 0 {
		t.Fatalf("The set-up into an existing name failed with %s, want name exists with the repository still tracked.",
			failed.GetSetup().GetFailure())
	}
	if entries, err := os.ReadDir(filepath.Join(f.root, "taken")); err != nil || len(entries) != 0 {
		t.Fatal("The refused clone changed the folder of the existing name.")
	}
}

// track tracks a repository by its link, and returns it.
func (f *s1RepoFixture) track(t *testing.T, link string) *webv1.Repository {
	t.Helper()
	reply, err := f.projects.TrackRepository(t.Context(), s1RepoKeyed(&webv1.TrackRepositoryRequest{Link: link}))
	if err != nil {
		t.Fatalf("TrackRepository refused a link to a repository (%s).", connect.CodeOf(err))
	}
	return reply.Msg.GetRepository()
}

// setUp sets up a tracked repository on the fixture's machine with Claude Code, and returns the
// operation.
func (f *s1RepoFixture) setUp(t *testing.T, repositoryID string) string {
	t.Helper()
	reply, err := f.projects.SetUpRepository(t.Context(), s1RepoKeyed(&webv1.SetUpRepositoryRequest{
		RepositoryId: repositoryID, ClientId: f.id, Harness: new("claude")}))
	if err != nil {
		t.Fatalf("SetUpRepository refused a tracked repository (%s).", connect.CodeOf(err))
	}
	return reply.Msg.GetOperationId()
}

// s1RepoBareRemote makes a bare repository with one commit on main, and returns its path and commit.
func s1RepoBareRemote(t *testing.T) (string, string) {
	t.Helper()
	source, _, _ := gitCheckout(t)
	parent, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal("Could not resolve the folder of the remote.")
	}
	bare := filepath.Join(parent, "widget.git")
	sprintSevenGit(t, parent, "clone", "--quiet", "--bare", source, bare)
	return bare, sprintSevenGit(t, bare, "rev-parse", "main")
}

// P6. ReadBaseBranch returns the latest commits of the main checkout's base branch. The repository
// agent adds three lines to the plan. A project created from an open line links to it, and the line
// shows the project.
func TestS1RepoBaseBranchAndPlan(t *testing.T) {
	const agentGoal = "Keep the plan of this repository"
	titles := []string{"Import the customer list", "Send the welcome email", "Archive old invoices"}
	f := newS1RepoFixture(t, lifecycleOptions{})
	s1RepoWriteCommit(t, f.checkout, "first.txt", "the first change\n")
	s1RepoWriteCommit(t, f.checkout, "second.txt", "the second change\n")
	f.setTurns(func(start *linkv1.StartAgent, again bool) [][]sprintNineAction {
		if again || openingGoal(start) != agentGoal {
			return nil
		}
		turn := make([]sprintNineAction, 0, len(titles)+2)
		for index, title := range titles {
			turn = append(turn, nineCall(sprintSevenCall{Tool: "set_plan_goal", Result: "line-" + string(rune('a'+index)),
				Arguments: map[string]any{"title": title, "state": "open"}}))
		}
		return [][]sprintNineAction{append(turn, nineCall(sprintSevenCall{Tool: "list_plan", Result: "plan"}),
			nineText("the repository agent wrote the plan"))}
	})
	_, _, agentStart := f.repositoryAgent(t, agentGoal)

	// The base branch's latest commits, newest first.
	reply, err := f.projects.ReadBaseBranch(t.Context(), s1RepoKeyed(&webv1.ReadBaseBranchRequest{RepositoryId: f.repositoryID}))
	if err != nil {
		t.Fatalf("ReadBaseBranch refused a repository with a main checkout (%s).", connect.CodeOf(err))
	}
	want := strings.Split(sprintSevenGit(t, f.checkout, "log", "--format=%H %s", "-n", "20", "main"), "\n")
	got := make([]string, 0, len(reply.Msg.GetCommits()))
	for _, commit := range reply.Msg.GetCommits() {
		got = append(got, commit.GetCommit()+" "+commit.GetSubject())
	}
	if reply.Msg.GetBranchMissing() || !slices.Equal(got, want) {
		t.Fatalf("ReadBaseBranch returned %v, want the base branch's commits %v.", got, want)
	}

	// The repository agent's three lines.
	ids := make([]string, 0, len(titles))
	for index := range titles {
		id := s1RepoText(f.fields(t, agentStart, "line-"+string(rune('a'+index))), "goal_id")
		if id == "" {
			t.Fatal("set_plan_goal answered no line.")
		}
		ids = append(ids, id)
	}
	lines, _ := f.fields(t, agentStart, "plan")["lines"].([]any)
	if len(lines) != len(titles) {
		t.Fatalf("list_plan returned %v, want the three lines.", lines)
	}
	for index, entry := range lines {
		line, _ := entry.(map[string]any)
		if s1RepoText(line, "goal_id") != ids[index] || s1RepoText(line, "title") != titles[index] || s1RepoText(line, "state") != "open" {
			t.Fatalf("list_plan's line %d is %v, want the open line %q.", index+1, line, titles[index])
		}
	}

	// A project from the first open line links to it, and the line shows the project.
	projectID, _ := f.create(t, &webv1.CreateProjectRequest{Goal: titles[0], PlanGoalId: &ids[0]})
	if project := f.project(t, projectID, "the project of the plan's line", func(*webv1.Project) bool { return true }); project.GetPlanGoalId() != ids[0] {
		t.Fatalf("The project carries the line %q, want %q.", project.GetPlanGoalId(), ids[0])
	}
	f.repository(t, f.repositoryID, "the plan whose first line shows the project", func(repository *webv1.Repository) bool {
		plan := repository.GetPlan()
		if len(plan) != len(titles) {
			return false
		}
		for index, line := range plan {
			linked := index == 0
			if line.GetId() != ids[index] || line.GetTitle() != titles[index] ||
				line.GetState() != webv1.PlanGoalState_PLAN_GOAL_STATE_OPEN || (line.GetProjectId() == projectID) != linked ||
				(line.ProjectId != nil) != linked {
				return false
			}
		}
		return true
	})
}

// The mounted part of P8. The server lists the ConnectionService, the owner's list of GitHub
// accounts answers, and a token above its limit is refused before GitHub is asked. The rest of P8,
// against a stand-in of GitHub's API, is TestS1RepoGitHubAccounts.
func TestS1RepoGitHubMounted(t *testing.T) {
	requirePostgres(t)
	server := servertest.Start(t, servertest.Options{Password: fixturePassword})
	server.Clients(t) // signs in through the fixture's cookie jar
	client := copyProjectHTTPClient(server.HTTPClient)
	discovered, err := lgtmv1connect.NewSessionServiceClient(client, server.URL).GetServer(t.Context(), connect.NewRequest(&webv1.GetServerRequest{}))
	if err != nil || !slices.Contains(discovered.Msg.GetServices(), lgtmv1connect.ConnectionServiceName) {
		t.Fatalf("GetServer did not list %s (%s).", lgtmv1connect.ConnectionServiceName, sprintSevenErr(err))
	}
	connections := lgtmv1connect.NewConnectionServiceClient(client, server.URL)
	accounts, err := connections.ListGitHubAccounts(t.Context(), connect.NewRequest(&webv1.ListGitHubAccountsRequest{}))
	if err != nil || len(accounts.Msg.GetAccounts()) != 0 {
		t.Fatalf("ListGitHubAccounts of a new server answered %v (%s), want no account.", accounts, sprintSevenErr(err))
	}
	_, err = connections.ConnectGitHub(t.Context(), s1RepoKeyed(&webv1.ConnectGitHubRequest{Token: strings.Repeat("x", 1025)}))
	if connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("ConnectGitHub with a token above 1 kibibyte answered %s, want invalid_argument.", sprintSevenErr(err))
	}
}
