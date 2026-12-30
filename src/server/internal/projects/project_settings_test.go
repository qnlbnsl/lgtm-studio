package projects_test

import (
	"context"
	"regexp"
	"slices"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest/migrated"
)

const (
	settingsHasAgent      = "The repository already has an agent."
	settingsBranchInvalid = "The branch name is invalid."
	settingsNoProject     = "The project was not found."
	settingsNoMergeTarget = "This project has no merge target."
	settingsArchiveOwn    = "The repository's own project cannot be archived."
	settingsMergeOpen     = "A merge of the project has not ended."
	settingsAgentsLiving  = "An agent of the project has not stopped."
)

var branchNonWord = regexp.MustCompile(`[^a-z0-9]+`)

// wantProjectBranch derives the server's branch of a work project from its name and identifier,
// independently of the server's own code.
func wantProjectBranch(name, projectID string) string {
	words := strings.Fields(name)
	slug := strings.Trim(branchNonWord.ReplaceAllString(strings.ToLower(strings.Join(words[:min(4, len(words))], " ")), "-"), "-")
	slug = strings.TrimRight(slug[:min(40, len(slug))], "-")
	if slug == "" {
		slug = "project"
	}
	digits := strings.ReplaceAll(projectID, "-", "")
	return "lgtm/" + slug + "-" + digits[len(digits)-6:]
}

// leadStart reads the StartAgent that the project's write staged for a lead.
func (f *createProjectFixture) leadStart(t *testing.T, leadID string) *linkv1.StartAgent {
	t.Helper()
	payload := observeCreateProject[[]byte](t, f, `
SELECT c.payload FROM link_commands c JOIN project_test_leads a ON a.start_id = c.id WHERE a.id = $1`, leadID)
	var command linkv1.Command
	if proto.Unmarshal(payload, &command) != nil || command.GetStartAgent() == nil {
		t.Fatal("The lead's staged command must be a StartAgent.")
	}
	return command.GetStartAgent()
}

func (f *createProjectFixture) savedLead(t *testing.T, leadID string) *webv1.Agent {
	t.Helper()
	var lead webv1.Agent
	if proto.Unmarshal(observeCreateProject[[]byte](t, f, "SELECT agent FROM project_test_leads WHERE id = $1", leadID), &lead) != nil {
		t.Fatal("The fixture could not read the lead that Projects passed to Agents.")
	}
	return &lead
}

func runProjectCall[Req, Res any](ctx context.Context, call func(context.Context, *connect.Request[Req]) (*connect.Response[Res], error),
	msg *Req, keys ...string) operationResult {
	req := connect.NewRequest(msg)
	for _, key := range keys {
		req.Header().Add(store.RequestKeyHeader, key)
	}
	res, err := call(ctx, req)
	if res == nil || res.Msg == nil {
		return operationResult{err: err}
	}
	reply, _ := any(res.Msg).(proto.Message)
	return operationResult{reply: reply, err: err}
}

// TestProjectsInWorktrees checks that work projects on one repository and machine each get a
// branch and a worktree of their own, made from the merge target, while the repository's agent
// holds the main checkout.
func TestProjectsInWorktrees(t *testing.T) {
	t.Parallel()
	base := newOperationFixture(t)
	base.approve(t)
	f := newCreateProjectFixture(t, base)
	f.applyLimit(t, f.machine, 8)
	s := f.projectService(t, f.db, f.commands)
	repo := seedSprintFiveRepository(t, f.observer)
	// The main checkout has the higher identifier. The lower folder is added after the repository
	// project, so that only the main checkout rule can select the higher one for a work project.
	main := createProjectFolder{"019ae900-0000-7aba-8000-000000000022", "/work/main", new("main-commit")}
	lower := createProjectFolder{"019ae900-0000-7aba-8000-000000000021", "/work/lower", new("lower-commit")}
	f.insertFolder(t, f.machine, repo, main)

	repositoryMsg := createProjectRequest(f.machine, repo)
	repositoryMsg.Kind = webv1.ProjectKind_PROJECT_KIND_REPOSITORY
	agent := requireCreatedProject(t, runCreateProject(t.Context(), s, repositoryMsg, "repository-agent"))
	if !observeCreateProject[bool](t, f, `
SELECT EXISTS (
    SELECT FROM projects p JOIN repository_folders f ON f.id = p.folder_id
    WHERE p.id = $1 AND p.kind = 'repository' AND p.name = 'sample' AND p.branch IS NULL
      AND p.merge_target IS NULL AND p.folder_id = $2 AND f.held_by_agent_id = $3
)`, agent.GetProjectId(), main.id, agent.GetLeadAgentId()) {
		t.Error("The repository project must carry the repository's name and reserve the main checkout for its agent.")
	}
	if lead := f.savedLead(t, agent.GetLeadAgentId()); lead.GetName() != "Repository agent" ||
		lead.GetRole() != webv1.AgentRole_AGENT_ROLE_PROJECT_LEAD || lead.Branch != nil {
		t.Error("The repository agent must be stored as a lead named Repository agent, without a branch.")
	}
	if start := f.leadStart(t, agent.GetLeadAgentId()); start.GetResolvedPath() != main.path ||
		start.WorktreeBranch != nil || start.WorktreeStartPoint != nil ||
		start.GetToolSet() != linkv1.AgentToolSet_AGENT_TOOL_SET_REPOSITORY {
		t.Error("The repository agent must start in the main checkout itself, with the repository's tool set.")
	}
	t.Run("SecondRepositoryAgentRefused", func(t *testing.T) {
		// Serial. The cases share the project fixture and its database.
		before := f.snapshot(t)
		requireOperationRefusal(t, runCreateProject(t.Context(), s, repositoryMsg, "repository-agent-again"),
			connect.CodeAlreadyExists, settingsHasAgent)
		f.requireUnchanged(t, before)
	})
	t.Run("RepositoryProjectTakesNoMergeTarget", func(t *testing.T) {
		// Serial. The cases share the project fixture and its database.
		msg := proto.CloneOf(repositoryMsg)
		msg.MergeTarget = new("main")
		requireOperationRefusal(t, runCreateProject(t.Context(), s, msg, "repository-target"),
			connect.CodeInvalidArgument, createInvalidChoice)
	})
	f.insertFolder(t, f.machine, repo, lower)

	work := createProjectRequest(f.machine, repo)
	branches := map[string]bool{}
	for i, key := range []string{"work-first", "work-second"} {
		before := f.snapshot(t)
		reply := requireCreatedProject(t, runCreateProject(t.Context(), s, work, key))
		f.requireCommit(t, before, reply, work, key, createName, main)
		branch := wantProjectBranch(createName, reply.GetProjectId())
		if !strings.HasPrefix(branch, "lgtm/review-the-chosen-checkout-") || branches[branch] {
			t.Errorf("Work project %d must get a branch of its own.", i+1)
		}
		branches[branch] = true
	}
	if observeCreateProject[string](t, f, "SELECT held_by_agent_id FROM repository_folders WHERE id = $1", main.id) !=
		agent.GetLeadAgentId() {
		t.Error("The repository agent must keep its hold on the main checkout while work projects start.")
	}

	t.Run("MergeTargetIsTheStartPoint", func(t *testing.T) {
		// Serial. The cases share the project fixture and its database.
		msg := createProjectRequest(f.machine, repo)
		msg.MergeTarget = new("release/1")
		// A project carries only an open line of its repository's plan, so the line comes first.
		msg.PlanGoalId = new(projectMigrationID(t))
		unknown := f.snapshot(t)
		requireOperationRefusal(t, runCreateProject(t.Context(), s, msg, "work-unknown-line"),
			connect.CodeFailedPrecondition, projects.ErrUnknownPlanGoal.Error())
		f.requireUnchanged(t, unknown)
		if err := f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
			line, err := s.SetPlanGoal(ctx, tx, repo, &linkv1.SetPlanGoalRequest{Title: "Release one"})
			msg.PlanGoalId = new(line)
			return err
		}); err != nil {
			t.Fatalf("The line of the plan could not be added: %v", err)
		}
		before := f.snapshot(t)
		reply := requireCreatedProject(t, runCreateProject(t.Context(), s, msg, "work-release"))
		// The write also publishes the repository, whose line then shows the project, so the feed
		// gains one entry more than requireCommit expects of a project without a line.
		if after := f.snapshot(t); after[0] != before[0]+1 || after[6] != before[6]+5 ||
			!observeCreateProject[bool](t, f, `
SELECT EXISTS (SELECT FROM (SELECT topic, key FROM feed ORDER BY position DESC LIMIT 5) AS recent
    WHERE topic = 'repositories' AND key = $1)`, repo) {
			t.Errorf("A project with a line must add one project and publish the repository too. Counts were %v and %v.", before, after)
		}
		if start := f.leadStart(t, reply.GetLeadAgentId()); start.GetWorktreeStartPoint() != "release/1" {
			t.Error("The lead's worktree must start from the chosen merge target.")
		}
		if observeCreateProject[string](t, f, "SELECT plan_goal_id FROM projects WHERE id = $1", reply.GetProjectId()) != msg.GetPlanGoalId() {
			t.Error("The project must keep the line of the plan that it carries.")
		}
	})
	t.Run("InvalidMergeTarget", func(t *testing.T) {
		// Serial. The cases share the project fixture and its database.
		for _, target := range []string{"a..b", "", strings.Repeat("b", 256)} {
			msg := createProjectRequest(f.machine, repo)
			msg.MergeTarget = new(target)
			before := f.snapshot(t)
			requireOperationRefusal(t, runCreateProject(t.Context(), s, msg, "work-invalid-target"),
				connect.CodeInvalidArgument, settingsBranchInvalid)
			f.requireUnchanged(t, before)
		}
	})
	t.Run("UnusableMainBranch", func(t *testing.T) {
		// Serial. The cases share the project fixture and its database.
		// The main branch comes from the folder's facts. A work project without a target of its
		// own takes it as its merge target and its lead's start point.
		defer execProjectMigrationSQL(t, f.observer, "UPDATE repositories SET main_branch = 'main' WHERE id = $1", repo)
		for _, branch := range []string{"a..b", "-main", strings.Repeat("b", 256)} {
			execProjectMigrationSQL(t, f.observer, "UPDATE repositories SET main_branch = $2 WHERE id = $1", repo, branch)
			before := f.snapshot(t)
			requireOperationRefusal(t, runCreateProject(t.Context(), s, createProjectRequest(f.machine, repo), "work-unusable-main"),
				connect.CodeFailedPrecondition, "The repository's main branch is not a valid branch name.")
			f.requireUnchanged(t, before)
		}
	})
	t.Run("InvalidKindAndPlanLine", func(t *testing.T) {
		// Serial. The cases share the project fixture and its database.
		kind := createProjectRequest(f.machine, repo)
		kind.Kind = webv1.ProjectKind(7)
		line := createProjectRequest(f.machine, repo)
		line.PlanGoalId = new("not-an-identifier")
		for _, msg := range []*webv1.CreateProjectRequest{kind, line} {
			requireOperationRefusal(t, runCreateProject(t.Context(), s, msg, "work-invalid-kind"),
				connect.CodeInvalidArgument, createInvalidChoice)
		}
	})
}

const settingsAgentsTable = "CREATE TABLE agents (id text PRIMARY KEY, project_id text NOT NULL, state text NOT NULL, machine_id text, start_id text, writer_closed boolean, idle_release text, resume_mark text, sign_in_renewal text, role text, started_by_agent_id text)"

func TestProjectSettingsPauseSQLite(t *testing.T) {
	t.Parallel()
	db := migrated.OpenSQLite(t, projects.Migrations())
	if err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, settingsAgentsTable); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO project_pauses(project_id,paused_at) VALUES('p',now());
INSERT INTO agents(id,project_id,state,machine_id,start_id,writer_closed,idle_release)
VALUES('a','p','idle','m','s',false,'released')`); err != nil {
			return err
		}
		pause, err := projects.ReadPause(ctx, tx, "p", "")
		if err == nil && (pause.GetAgents() != 1 || pause.GetStopped() != 1) {
			t.Errorf("The released agent is missing from the pause: %v", pause)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

// TestProjectSettingsAndArchive checks UpdateProject and ArchiveProject with their refusals.
func TestProjectSettingsAndArchive(t *testing.T) {
	t.Parallel()
	base := newOperationFixture(t)
	base.approve(t)
	f := newCreateProjectFixture(t, base)
	f.applyLimit(t, f.machine, 4)
	s := f.projectService(t, f.db, f.commands)
	var ended []string
	s.StopPreviews = func(_ context.Context, _ *store.Tx, project string) error {
		ended = append(ended, project)
		return nil
	}
	// The Agents part owns this table on the server. The fixture keeps only what a pause and an archive read.
	execProjectMigrationSQL(t, f.observer, settingsAgentsTable)
	execProjectMigrationSQL(t, f.observer, "CREATE TABLE teams (id text PRIMARY KEY, project_id text NOT NULL, deleted boolean NOT NULL)")
	repo := seedSprintFiveRepository(t, f.observer)
	f.addFolder(t, f.machine, repo, "/work/settings", nil)
	repositoryMsg := createProjectRequest(f.machine, repo)
	repositoryMsg.Kind = webv1.ProjectKind_PROJECT_KIND_REPOSITORY
	agent := requireCreatedProject(t, runCreateProject(t.Context(), s, repositoryMsg, "settings-agent"))
	work := requireCreatedProject(t, runCreateProject(t.Context(), s, createProjectRequest(f.machine, repo), "settings-work"))
	branch := wantProjectBranch(createName, work.GetProjectId())

	t.Run("UpdateMergeTarget", func(t *testing.T) {
		// Serial. The cases share the project fixture and its database.
		msg := &webv1.UpdateProjectRequest{ProjectId: work.GetProjectId(), MergeTarget: "develop"}
		requireOperationRefusal(t, runProjectCall(t.Context(), s.UpdateProject, msg), connect.CodeInvalidArgument)
		result := runProjectCall(t.Context(), s.UpdateProject, msg, "update-develop")
		reply, ok := result.reply.(*webv1.UpdateProjectResponse)
		project := reply.GetProject()
		if result.err != nil || !ok || project.GetId() != work.GetProjectId() || project.GetMergeTarget() != "develop" ||
			project.GetKind() != webv1.ProjectKind_PROJECT_KIND_WORK || project.GetBranch() != branch || project.GetArchived() {
			t.Fatal("UpdateProject must return the work project with its new merge target and its branch.")
		}
		if observeCreateProject[string](t, f, "SELECT merge_target FROM projects WHERE id = $1", work.GetProjectId()) != "develop" {
			t.Error("UpdateProject must store the new merge target.")
		}
		replay := runProjectCall(t.Context(), s.UpdateProject, msg, "update-develop")
		if replay.err != nil || !proto.Equal(replay.reply, reply) {
			t.Error("A replay of UpdateProject must return the original reply.")
		}
	})
	// The reply carries the project's merge, as the watch does (m10 of the conformance review of
	// repositories in full).
	t.Run("UpdateReplyCarriesTheMerge", func(t *testing.T) {
		// Serial. The cases share the project fixture and its database.
		execProjectMigrationSQL(t, f.observer, `
INSERT INTO project_merges (project_id, state, target, requested_at) VALUES ($1, 'waiting', 'develop', now())`, work.GetProjectId())
		defer execProjectMigrationSQL(t, f.observer, "DELETE FROM project_merges WHERE project_id = $1", work.GetProjectId())
		msg := &webv1.UpdateProjectRequest{ProjectId: work.GetProjectId(), MergeTarget: "release"}
		result := runProjectCall(t.Context(), s.UpdateProject, msg, "update-with-merge")
		reply, ok := result.reply.(*webv1.UpdateProjectResponse)
		if result.err != nil || !ok || reply.GetProject().GetMerge().GetState() != webv1.ProjectMergeState_PROJECT_MERGE_STATE_WAITING_FOR_OWNER {
			t.Fatalf("UpdateProject's reply must carry the project's waiting merge, got %v and %v.", reply.GetProject().GetMerge(), result.err)
		}
	})
	t.Run("UpdateRefusals", func(t *testing.T) {
		// Serial. The cases share the project fixture and its database.
		for _, tc := range []struct {
			msg      *webv1.UpdateProjectRequest
			code     connect.Code
			sentence string
		}{
			{&webv1.UpdateProjectRequest{ProjectId: work.GetProjectId(), MergeTarget: "a..b"}, connect.CodeInvalidArgument, settingsBranchInvalid},
			{&webv1.UpdateProjectRequest{ProjectId: agent.GetProjectId(), MergeTarget: "main"}, connect.CodeInvalidArgument, settingsNoMergeTarget},
			{&webv1.UpdateProjectRequest{ProjectId: projectMigrationID(t), MergeTarget: "main"}, connect.CodeNotFound, settingsNoProject},
			{&webv1.UpdateProjectRequest{ProjectId: "not-an-identifier", MergeTarget: "main"}, connect.CodeInvalidArgument, createInvalidChoice},
		} {
			requireOperationRefusal(t, runProjectCall(t.Context(), s.UpdateProject, tc.msg, "update-refused-"+tc.msg.GetMergeTarget()+tc.msg.GetProjectId()),
				tc.code, tc.sentence)
		}
	})
	t.Run("PauseAndResume", func(t *testing.T) {
		// Serial. The cases share the project fixture and its database.
		id, team := work.GetProjectId(), work.GetLeadAgentId()
		first := runProjectCall(t.Context(), s.PauseProject, &webv1.PauseProjectRequest{ProjectId: id}, "pause")
		reply, ok := first.reply.(*webv1.PauseProjectResponse)
		if first.err != nil || !ok || reply.GetPause().GetPausedAt() == nil || reply.GetPause().ByAgentId != nil {
			t.Fatalf("PauseProject returned %v, %v.", first.reply, first.err)
		}
		again := runProjectCall(t.Context(), s.PauseProject, &webv1.PauseProjectRequest{ProjectId: id}, "pause-again")
		if again.err != nil || !proto.Equal(again.reply, reply) {
			t.Fatalf("A repeated pause returned %v, %v, want the first one.", again.reply, again.err)
		}
		if err := f.db.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
			all, err := projects.ListProjectsForTest(ctx, tx)
			if err != nil {
				return err
			}
			for _, p := range all {
				if want := reply.GetPause(); p.Id == id && !proto.Equal(p.GetPause(), want) || p.Id != id && p.Pause != nil {
					t.Errorf("The project %s shows the pause %v.", p.Id, p.Pause)
				}
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		// The pause of one team stands beside the pause of the project.
		if result := runProjectCall(t.Context(), s.PauseProject, &webv1.PauseProjectRequest{ProjectId: id, TeamId: &team}, "pause-team"); result.err != nil {
			t.Fatal(result.err)
		}
		for range 2 {
			key := projectMigrationID(t)
			if result := runProjectCall(t.Context(), s.ResumeProject, &webv1.ResumeProjectRequest{ProjectId: id}, key); result.err != nil {
				t.Fatal(result.err)
			}
		}
		if left := observeCreateProject[string](t, f, "SELECT string_agg(team_id, ',') FROM project_pauses WHERE project_id = $1", id); left != team {
			t.Fatalf("The pauses that stay are %q, want the one of the team.", left)
		}
		unknown := projectMigrationID(t)
		requireOperationRefusal(t, runProjectCall(t.Context(), s.PauseProject, &webv1.PauseProjectRequest{ProjectId: unknown}, "pause-unknown"),
			connect.CodeNotFound, settingsNoProject)
		requireOperationRefusal(t, runProjectCall(t.Context(), s.PauseProject, &webv1.PauseProjectRequest{ProjectId: id, TeamId: &unknown}, "pause-other-team"),
			connect.CodeNotFound, "The team was not found.")
	})
	t.Run("Archive", func(t *testing.T) {
		// Serial. The cases share the project fixture and its database.
		msg := &webv1.ArchiveProjectRequest{ProjectId: work.GetProjectId()}
		execProjectMigrationSQL(t, f.observer, "INSERT INTO agents (id, project_id, state) VALUES ($1, $2, 'idle'), ($3, $2, 'failed')",
			work.GetLeadAgentId(), work.GetProjectId(), projectMigrationID(t))
		requireOperationRefusal(t, runProjectCall(t.Context(), s.ArchiveProject, msg, "archive-living"),
			connect.CodeFailedPrecondition, settingsAgentsLiving)
		requireOperationRefusal(t, runProjectCall(t.Context(), s.ArchiveProject, &webv1.ArchiveProjectRequest{ProjectId: agent.GetProjectId()},
			"archive-repository"), connect.CodeInvalidArgument, settingsArchiveOwn)
		requireOperationRefusal(t, runProjectCall(t.Context(), s.ArchiveProject, &webv1.ArchiveProjectRequest{ProjectId: projectMigrationID(t)},
			"archive-unknown"), connect.CodeNotFound, settingsNoProject)

		execProjectMigrationSQL(t, f.observer, "UPDATE agents SET state = 'stopped' WHERE id = $1", work.GetLeadAgentId())
		// A merge that waits for the owner, runs, or keeps the owner's approval after a refusal
		// stops the archive, because the command center leaves out archived projects (m2 of the
		// second conformance review of repositories in full).
		for _, open := range []struct{ state, approved string }{{"waiting", "false"}, {"merging", "true"}, {"refused", "true"}} {
			execProjectMigrationSQL(t, f.observer, `
INSERT INTO project_merges (project_id, state, target, approved, requested_at, machine_id, operation_id, command_id, refusal)
VALUES ($1, $2, 'main', $3, now(), 'machine', 'operation-' || $2, 'command-' || $2, CASE WHEN $2 = 'refused' THEN 1 END)`,
				work.GetProjectId(), open.state, open.approved)
			requireOperationRefusal(t, runProjectCall(t.Context(), s.ArchiveProject, msg, "archive-merge-"+open.state),
				connect.CodeFailedPrecondition, settingsMergeOpen)
			execProjectMigrationSQL(t, f.observer, "DELETE FROM project_merges WHERE project_id = $1", work.GetProjectId())
		}
		// A merge that ended, or a refusal without an approval, lets the project be archived.
		execProjectMigrationSQL(t, f.observer, `
INSERT INTO project_merges (project_id, state, target, approved, requested_at, refusal) VALUES ($1, 'refused', 'main', false, now(), 1)`,
			work.GetProjectId())
		defer execProjectMigrationSQL(t, f.observer, "DELETE FROM project_merges WHERE project_id = $1", work.GetProjectId())
		result := runProjectCall(t.Context(), s.ArchiveProject, msg, "archive-final")
		reply, ok := result.reply.(*webv1.ArchiveProjectResponse)
		if result.err != nil || !ok || !reply.GetProject().GetArchived() || reply.GetProject().GetId() != work.GetProjectId() {
			t.Fatal("ArchiveProject must archive a work project whose agents are all final.")
		}
		if !slices.Equal(ended, []string{work.GetProjectId()}) {
			t.Errorf("The archive ended the previews of %v, want those of %s.", ended, work.GetProjectId())
		}
		if !observeCreateProject[bool](t, f, `
SELECT p.archived AND NOT EXISTS (SELECT FROM project_pauses WHERE project_id = p.id) AND EXISTS (SELECT FROM feed WHERE topic = 'projects' AND key = p.id)
    AND EXISTS (SELECT FROM feed WHERE topic = 'agents' AND key = '!refresh')
FROM projects p WHERE p.id = $1`, work.GetProjectId()) {
			t.Error("An archive must store the project as archived, and publish the project and a refresh of the agents.")
		}
		again := runProjectCall(t.Context(), s.ArchiveProject, msg, "archive-again")
		if again.err != nil || !again.reply.(*webv1.ArchiveProjectResponse).GetProject().GetArchived() {
			t.Error("Archiving an archived project must return it archived.")
		}
	})
	// An import project is archived and restored like a work project. Archiving one that never
	// finished releases the pending import state, and restoring one beside a live import is refused.
	t.Run("ImportArchiveAndRestore", func(t *testing.T) {
		// Serial. The cases share the project fixture and its database.
		execProjectMigrationSQL(t, f.observer, "CREATE TABLE project_stages (project_id text PRIMARY KEY, phase_id text)")
		first := requireCreatedProject(t, runCreateProject(t.Context(), s, createProjectRequest(f.machine, repo), "settings-import-first"))
		second := requireCreatedProject(t, runCreateProject(t.Context(), s, createProjectRequest(f.machine, repo), "settings-import-second"))
		execProjectMigrationSQL(t, f.observer, "UPDATE projects SET kind = 'import' WHERE id = $1", first.GetProjectId())
		execProjectMigrationSQL(t, f.observer, `
INSERT INTO repository_imports (repository_id, folder_id, state) SELECT repository_id, folder_id, 'importing' FROM projects WHERE id = $1`,
			first.GetProjectId())
		archived := runProjectCall(t.Context(), s.ArchiveProject, &webv1.ArchiveProjectRequest{ProjectId: first.GetProjectId()}, "archive-import")
		if archived.err != nil {
			t.Fatalf("An unfinished import project was not archived: %v", archived.err)
		}
		if observeCreateProject[bool](t, f, "SELECT EXISTS (SELECT FROM repository_imports WHERE repository_id = $1)", repo) {
			t.Error("Archiving an unfinished import must release its pending import state.")
		}
		execProjectMigrationSQL(t, f.observer, "UPDATE projects SET kind = 'import' WHERE id = $1", second.GetProjectId())
		requireOperationRefusal(t, runProjectCall(t.Context(), s.RestoreProject, &webv1.RestoreProjectRequest{ProjectId: first.GetProjectId()}, "restore-import"),
			connect.CodeFailedPrecondition, "This repository already has an import project.")
		execProjectMigrationSQL(t, f.observer, "UPDATE projects SET archived = true WHERE id = $1", second.GetProjectId())
		if restored := runProjectCall(t.Context(), s.RestoreProject, &webv1.RestoreProjectRequest{ProjectId: first.GetProjectId()}, "restore-import-alone"); restored.err != nil {
			t.Fatalf("An import project with no live import beside it was not restored: %v", restored.err)
		}
		if !observeCreateProject[bool](t, f, "SELECT EXISTS (SELECT FROM repository_imports i JOIN projects p ON p.folder_id=i.folder_id AND p.repository_id=i.repository_id WHERE p.id=$1 AND i.state='importing')", first.GetProjectId()) {
			t.Fatal("Restore did not reclaim the unfinished import for its original folder")
		}
		execProjectMigrationSQL(t, f.observer, "UPDATE projects SET import_status=3 WHERE id=$1", first.GetProjectId())
		execProjectMigrationSQL(t, f.observer, "UPDATE repository_imports SET state='ready' WHERE repository_id=$1", repo)
		if result := runProjectCall(t.Context(), s.ArchiveProject, &webv1.ArchiveProjectRequest{ProjectId: first.GetProjectId()}, "archive-partial"); result.err != nil {
			t.Fatal(result.err)
		}
		if observeCreateProject[bool](t, f, "SELECT EXISTS(SELECT FROM repository_imports WHERE repository_id=$1)", repo) {
			t.Error("An archived Partial still blocks the first setup.")
		}
		if result := runProjectCall(t.Context(), s.RestoreProject, &webv1.RestoreProjectRequest{ProjectId: first.GetProjectId()}, "restore-partial"); result.err != nil {
			t.Fatal(result.err)
		}
		execProjectMigrationSQL(t, f.observer, "INSERT INTO repository_imports(repository_id,folder_id,state,commit_id) SELECT repository_id,folder_id,'ready','saved' FROM projects WHERE id=$1 ON CONFLICT(repository_id) DO UPDATE SET state='ready',commit_id='saved'", first.GetProjectId())
		if result := runProjectCall(t.Context(), s.ArchiveProject, &webv1.ArchiveProjectRequest{ProjectId: first.GetProjectId()}, "archive-ready"); result.err != nil {
			t.Fatal(result.err)
		}
		if result := runProjectCall(t.Context(), s.RestoreProject, &webv1.RestoreProjectRequest{ProjectId: first.GetProjectId()}, "restore-ready"); result.err != nil {
			t.Fatal(result.err)
		}
		if !observeCreateProject[bool](t, f, "SELECT EXISTS (SELECT FROM repository_imports WHERE repository_id=$1 AND state='ready' AND commit_id='saved')", repo) {
			t.Fatal("Restore replaced a completed setup")
		}
	})
}
