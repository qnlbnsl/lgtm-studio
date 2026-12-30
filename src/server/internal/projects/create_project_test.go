package projects_test

import (
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"net"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/foldertarget"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/requests"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/teams/selection"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow/workflowtest"
)

const (
	createInvalidChoice = "The identifier, turn, or agent choice is invalid."
	createInvalidGoal   = "The goal or message is invalid."
	createNoRepository  = "The repository was not found."
	createStartGate     = "The machine is checking its running agents."
	createNoFolder      = "The repository has no usable folder on this machine."
	createFolderHeld    = "A lead already holds this folder."
	createCapacity      = "The machine has reached its agent limit."
	createHarness       = "This harness cannot start a lead yet."
	createChoice        = "The selected agent choice is not available on this machine."
	createGoal          = "  Review\tthe\nchosen  checkout before writing anything.  "
	createName          = "Review the chosen checkout"
)

type createProjectFixture struct {
	*operationFixture
	commands *createProjectLinkDouble
	agents   *createProjectAgentsDouble
}

func newCreateProjectFixture(t *testing.T, f *operationFixture) *createProjectFixture {
	t.Helper()
	// CreateProject reads the owner's permission settings, which the Requests part stores. A
	// migration names every part that the database already holds.
	if err := f.db.Migrate(t.Context(), auth.Migrations(), machines.Migrations(), link.Migrations(),
		projects.Migrations(), workflow.Migrations(), requests.Migrations()); err != nil {
		t.Fatal("The create project fixture could not apply the migration of the Requests part.")
	}
	// These fixture tables model the joined Agents writes until Agents item 1 is built.
	execProjectMigrationSQL(t, f.observer, `
CREATE TABLE project_test_leads (
    id text PRIMARY KEY, machine_id text NOT NULL, agent bytea NOT NULL,
    state integer NOT NULL, holds_folder boolean NOT NULL, start_id text UNIQUE,
    created_at timestamptz NOT NULL
);
CREATE TABLE project_test_items (
    agent_id text NOT NULL REFERENCES project_test_leads(id), number bigint NOT NULL,
    turn bigint NOT NULL, goal text NOT NULL, began_at timestamptz NOT NULL,
    PRIMARY KEY (agent_id, number)
);
CREATE TABLE project_test_stops (project_id text NOT NULL);`)
	return &createProjectFixture{
		operationFixture: f,
		commands:         &createProjectLinkDouble{state: f.state, currentInventory: true, readyMachine: f.machine},
		agents:           &createProjectAgentsDouble{},
	}
}

func (f *createProjectFixture) projectService(t *testing.T, db *store.Store, commands projects.CommandLink) *projects.Service {
	t.Helper()
	service := f.service(t, db, commands)
	service.SetAgentLifecycle(f.agents)
	service.SetProjectBaseCheckForTest(func(context.Context, string, string) error { return nil })
	return service
}

func (f *createProjectFixture) applyLimit(t *testing.T, machine string, limit uint32) {
	t.Helper()
	if err := f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		if err := f.registry.ApplyFacts(ctx, tx, machine, &linkv1.Facts{Os: "Linux", AgentLimit: limit}); err != nil {
			return err
		}
		// From stage 2, part 12, a machine runs agents only when its sandbox works.
		return f.registry.ApplyIsolation(ctx, tx, machine, &linkv1.Isolation{
			Kind: linkv1.IsolationKind_ISOLATION_KIND_BUBBLEWRAP, State: linkv1.IsolationState_ISOLATION_STATE_WORKS}, time.Now())
	}); err != nil {
		t.Fatal("The machine fixture could not apply its agent limit.")
	}
}

// createProjectAgentsDouble writes its lead, user item, binding and feed references in the supplied transaction.
type createProjectAgentsDouble struct {
	rejectChoices bool
	defaultEffort string
	// levels are the levels that each harness's description offers. A harness without an entry
	// has no description.
	levels map[string]selection.Levels
	// steps keeps the steps that each lead's first item holds apart from its goal (issue 1967).
	mu    sync.Mutex
	steps map[string]*webv1.PhaseSteps
	// noMapTools is the answer of the Agents part's decision on the map tools, turned around so
	// that the zero value offers them. mapAsks are the projects that it was asked for.
	noMapTools bool
	mapAsks    []string
}

func (d *createProjectAgentsDouble) MapToolsAtStart(_ context.Context, _ machines.Querier, projectID string) (bool, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.mapAsks = append(d.mapAsks, projectID)
	return !d.noMapTools, nil
}

// askedForMapTools reports whether the decision on the map tools was asked for the project.
func (d *createProjectAgentsDouble) askedForMapTools(projectID string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return slices.Contains(d.mapAsks, projectID)
}

func (d *createProjectAgentsDouble) OfferedLevels(_ context.Context, _ *store.Tx, _, harness string) (selection.Levels, error) {
	return d.levels[harness], nil
}

// itemSteps returns the steps that the first item of a lead holds apart from its goal.
func (d *createProjectAgentsDouble) itemSteps(leadID string) *webv1.PhaseSteps {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.steps[leadID]
}

func (*createProjectAgentsDouble) CountHeldLeads(ctx context.Context, tx *store.Tx, machine string) (uint32, error) {
	var count uint32
	err := tx.QueryRow(ctx, `
SELECT count(*) FROM project_test_leads WHERE machine_id = $1 AND (holds_folder OR state NOT IN ($2, $3))`,
		machine, int32(webv1.AgentState_AGENT_STATE_FAILED), int32(webv1.AgentState_AGENT_STATE_STOPPED)).Scan(&count)
	return count, err
}

func (d *createProjectAgentsDouble) CreateLead(ctx context.Context, tx *store.Tx, lead *webv1.Agent, goal string, steps *webv1.PhaseSteps) error {
	d.mu.Lock()
	if d.steps == nil {
		d.steps = map[string]*webv1.PhaseSteps{}
	}
	d.steps[lead.GetId()] = steps
	d.mu.Unlock()
	validModel := lead.ModelId == nil || lead.GetModelId() == "model" || lead.GetModelId() == strings.Repeat("m", 128)
	validEffort := lead.EffortId == nil || lead.GetEffortId() == "effort" || lead.GetEffortId() == strings.Repeat("e", 128)
	if d.rejectChoices || !validModel || !validEffort {
		return projects.ErrLeadChoiceUnavailable
	}
	if lead.EffortId == nil && d.defaultEffort != "" {
		lead.EffortId = proto.String(d.defaultEffort)
	}
	encoded, err := proto.Marshal(lead)
	if err != nil {
		return err
	}
	var created time.Time
	if err := tx.QueryRow(ctx, `
INSERT INTO project_test_leads (id, machine_id, agent, state, holds_folder, created_at)
VALUES ($1, $2, $3, $4, $5, transaction_timestamp()) RETURNING created_at`,
		lead.GetId(), lead.GetRunnerId(), encoded, int32(lead.GetState()), lead.GetHoldsFolder()).Scan(&created); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `
INSERT INTO project_test_items (agent_id, number, turn, goal, began_at) VALUES ($1, 1, 1, $2, $3)`,
		lead.GetId(), goal, created); err != nil {
		return err
	}
	if err := tx.RecordOnce(store.ChangeRef{Topic: "agents", Key: lead.GetId(), Change: store.Saved}); err != nil {
		return err
	}
	return tx.RecordOnce(store.ChangeRef{Topic: "agent_thread", Scope: lead.GetId(), Key: "1/1", Change: store.Saved})
}

func (*createProjectAgentsDouble) BindLeadStart(ctx context.Context, tx *store.Tx, agentID, startID string) error {
	tag, err := tx.Exec(ctx, "UPDATE project_test_leads SET start_id = $2 WHERE id = $1", agentID, startID)
	if err == nil && tag.RowsAffected() != 1 {
		return errors.New("The fixture could not bind exactly one lead to its start.")
	}
	return err
}

func (*createProjectAgentsDouble) PauseAgents(_ context.Context, _ *store.Tx, _, _ string, record func() error) error {
	return record()
}

func (*createProjectAgentsDouble) ActOnStall(context.Context, store.Request, *webv1.ActOnStalledWorkRequest) (*webv1.ActOnStalledWorkResponse, error) {
	return &webv1.ActOnStalledWorkResponse{}, nil
}

func (*createProjectAgentsDouble) ResumePausedAgents(_ context.Context, _ *store.Tx, _, _ string, clear func() error) error {
	return clear()
}

// StopProjectAgents records the stop in the supplied transaction, so a refused write undoes it.
func (*createProjectAgentsDouble) StopProjectAgents(ctx context.Context, tx *store.Tx, projectID string) error {
	_, err := tx.Exec(ctx, "INSERT INTO project_test_stops (project_id) VALUES ($1)", projectID)
	return err
}

// createProjectLinkDouble uses signed-stream presence and writes the staged start to the real outbox table.
// Its start gate opens only for readyMachine, the machine chosen for the start.
type createProjectLinkDouble struct {
	state            *link.State
	readyMachine     string
	currentInventory bool
	cleanupPending   bool
	beforeReadiness  func(context.Context, *store.Tx) error
	closedEnqueue    *atomic.Bool
	outboxFault      *atomic.Pointer[store.Error]
}

func (d *createProjectLinkDouble) Presence(ctx context.Context, tx machines.Querier, ids []string) (map[string]machines.Presence, error) {
	return d.state.Presence(ctx, tx, ids)
}

func (d *createProjectLinkDouble) AllowAgentStart(ctx context.Context, tx *store.Tx, machine string) (bool, error) {
	if d.beforeReadiness != nil {
		if err := d.beforeReadiness(ctx, tx); err != nil {
			return false, err
		}
	}
	return machine == d.readyMachine && d.currentInventory && !d.cleanupPending, nil
}

func (d *createProjectLinkDouble) EnqueueCommand(ctx context.Context, tx *store.Tx, machine string, command *linkv1.Command, ttl time.Duration) (string, error) {
	start := command.GetStartAgent()
	if start == nil {
		return d.state.EnqueueCommand(ctx, tx, machine, command, ttl)
	}
	if d.closedEnqueue != nil {
		d.closedEnqueue.Store(true)
		return "", link.ErrAgentStartsNotReady
	}
	id, err := store.NewID()
	if err != nil {
		return "", err
	}
	payload, err := proto.Marshal(command)
	if err != nil {
		return "", err
	}
	_, err = tx.Exec(ctx, `
INSERT INTO link_commands (id, machine_id, action, payload, created_at, expires_at)
VALUES ($1, $2, 'start_agent', $3, transaction_timestamp(), transaction_timestamp() + $4::bigint * interval '1 microsecond')`,
		id, machine, payload, ttl.Microseconds())
	if err != nil {
		var fault *store.Error
		if d.outboxFault != nil && errors.As(err, &fault) {
			d.outboxFault.Store(fault)
		}
		return "", err
	}
	return id, tx.RecordOnce(store.ChangeRef{Topic: "machine_outbox", Key: machine, Change: store.Saved})
}

type createProjectFolder struct {
	id, path string
	commit   *string
}

func (f *createProjectFixture) addFolder(t *testing.T, machine, repository, path string, commit *string) createProjectFolder {
	t.Helper()
	folder := createProjectFolder{projectMigrationID(t), path, commit}
	f.insertFolder(t, machine, repository, folder)
	return folder
}

func (f *createProjectFixture) insertFolder(t *testing.T, machine, repository string, folder createProjectFolder) {
	t.Helper()
	execProjectMigrationSQL(t, f.observer, `
INSERT INTO repository_folders (id, repository_id, machine_id, resolved_path, first_commit, root_commits)
VALUES ($1, $2, $3, $4, $5, $6)`, folder.id, repository, machine, folder.path, folder.commit, folder.roots())
}

// roots returns the root commits that the folder's row holds: its first commit, or none.
func (folder createProjectFolder) roots() []string {
	if folder.commit == nil {
		return []string{}
	}
	return []string{*folder.commit}
}

func (f *createProjectFixture) snapshot(t *testing.T) [7]int64 {
	t.Helper()
	counts := observeCreateProject[[]int64](t, f, `
SELECT ARRAY[(SELECT count(*) FROM projects), (SELECT count(*) FROM repository_folders WHERE held_by_agent_id IS NOT NULL),
    (SELECT count(*) FROM project_test_leads), (SELECT count(*) FROM project_test_items),
    (SELECT count(*) FROM link_commands), (SELECT count(*) FROM receipts), (SELECT count(*) FROM feed)]`)
	return [7]int64(counts)
}

func observeCreateProject[V any](t *testing.T, f *createProjectFixture, sql string, args ...any) V {
	t.Helper()
	var value V
	if err := f.observer.QueryRow(t.Context(), sql, args...).Scan(&value); err != nil {
		t.Fatal("The independent observer could not read the project fixture state.")
	}
	return value
}

func (f *createProjectFixture) requireUnchanged(t *testing.T, before [7]int64) {
	t.Helper()
	if f.snapshot(t) != before {
		t.Fatal("The project, hold, lead, item, outbox, receipt or feed changed after a refusal or replay.")
	}
}

func createProjectRequest(machine, repository string) *webv1.CreateProjectRequest {
	return &webv1.CreateProjectRequest{RunnerId: machine, RepositoryId: repository, Goal: createGoal, Harness: "claude"}
}

func runCreateProject(ctx context.Context, service *projects.Service, msg *webv1.CreateProjectRequest, keys ...string) operationResult {
	req := connect.NewRequest(msg)
	for _, key := range keys {
		req.Header().Add(store.RequestKeyHeader, key)
	}
	return invokeCreateProject(ctx, service, req)
}

func invokeCreateProject(ctx context.Context, service *projects.Service, req *connect.Request[webv1.CreateProjectRequest]) operationResult {
	res, err := service.CreateProject(ctx, req)
	if res == nil || res.Msg == nil {
		return operationResult{err: err}
	}
	return operationResult{reply: res.Msg, err: err}
}

func requireCreatedProject(t *testing.T, result operationResult) *webv1.CreateProjectResponse {
	t.Helper()
	reply, ok := result.reply.(*webv1.CreateProjectResponse)
	if result.err != nil || !ok || reply.GetProjectId() == "" || reply.GetLeadAgentId() == "" {
		t.Fatal("A fresh or replayed project write must return both identifiers.")
	}
	if !operationUUID.MatchString(reply.GetProjectId()) || !operationUUID.MatchString(reply.GetLeadAgentId()) ||
		reply.GetProjectId() == reply.GetLeadAgentId() {
		t.Fatal("The project write must allocate distinct canonical version 7 identifiers.")
	}
	return reply
}

func (f *createProjectFixture) readCreateReceipt(t *testing.T, key string) *webv1.CreateProjectResponse {
	t.Helper()
	owner := sha256.Sum256([]byte("owner"))
	data := observeCreateProject[[]byte](t, f, `
SELECT reply FROM receipts
WHERE request_key = $1 AND principal_hash = $2 AND fingerprint_version = 1 AND NOT held`, key, owner[:])
	var receipt webv1.CreateProjectResponse
	if proto.Unmarshal(data, &receipt) != nil || len(receipt.ProtoReflect().GetUnknown()) != 0 {
		t.Fatal("The keyed receipt must encode only the creation reply.")
	}
	return &receipt
}

func (f *createProjectFixture) requireCommit(t *testing.T, before [7]int64, reply *webv1.CreateProjectResponse,
	msg *webv1.CreateProjectRequest, key, name string, folder createProjectFolder) {
	t.Helper()
	after := f.snapshot(t)
	// From stage 1 a work project holds no folder: its lead works in a worktree of its own.
	for i, want := range [6]int64{1, 0, 1, 1, 1, 1} {
		if after[i] != before[i]+want {
			t.Errorf("A commit must add one project, lead, item, outbox row and receipt, and no hold. Counts before and after were %v and %v.", before[:6], after[:6])
			break
		}
	}
	projectID, leadID := reply.GetProjectId(), reply.GetLeadAgentId()
	branch := wantProjectBranch(name, projectID)
	mergeTarget := msg.GetMergeTarget()
	if msg.MergeTarget == nil {
		mergeTarget = observeCreateProject[string](t, f, "SELECT main_branch FROM repositories WHERE id = $1", msg.GetRepositoryId())
	}
	if !observeCreateProject[bool](t, f, `
SELECT EXISTS (
    SELECT FROM projects p JOIN repository_folders f ON f.id = p.folder_id
    WHERE p.id = $1 AND p.lead_agent_id = $2 AND p.repository_id = $3 AND p.machine_id = $4
      AND p.folder_id = $5 AND p.name = $6 AND p.goal = $7 AND p.branch = $8 AND p.kind = 'work'
      AND p.merge_target = $9 AND NOT p.archived AND f.held_by_agent_id IS DISTINCT FROM $2
)`, projectID, leadID, msg.GetRepositoryId(), msg.GetRunnerId(), folder.id, name, msg.GetGoal(), branch, mergeTarget) {
		t.Error("The work project must preserve its selection, goal and name, carry the server's branch and its merge target, and hold no folder.")
	}
	if !observeCreateProject[bool](t, f, `
SELECT EXISTS (
    SELECT FROM project_test_leads a JOIN project_test_items i ON i.agent_id = a.id
    WHERE a.id = $1 AND i.number = 1 AND i.turn = 1 AND i.goal = $2 AND i.began_at = a.created_at
)`, leadID, msg.GetGoal()) {
		t.Error("The lead must have exactly the saved goal as user item one of turn one.")
	}
	permission := webv1.PermissionLevel_PERMISSION_LEVEL_AUTOMATIC_REVIEW
	if msg.PermissionLevel != nil {
		permission = msg.GetPermissionLevel()
	}
	savedLead := observeCreateProject[[]byte](t, f, "SELECT agent FROM project_test_leads WHERE id = $1", leadID)
	var lead webv1.Agent
	if proto.Unmarshal(savedLead, &lead) != nil || lead.GetId() != leadID || lead.GetProjectId() != projectID ||
		lead.GetRunnerId() != msg.GetRunnerId() || lead.GetRole() != webv1.AgentRole_AGENT_ROLE_PROJECT_LEAD ||
		lead.GetName() != "Project lead" || lead.GetState() != webv1.AgentState_AGENT_STATE_STARTING ||
		lead.GetBranch() != branch ||
		!lead.GetHoldsFolder() || lead.ActiveTurn != nil || lead.StartedAt != nil ||
		lead.GetPermissionLevel() != permission || lead.GetHarness() != msg.GetHarness() ||
		!reflect.DeepEqual(lead.ModelId, msg.ModelId) || !reflect.DeepEqual(lead.EffortId, msg.EffortId) {
		t.Error("Projects must pass a starting, held project lead with the exact normalized choices to Agents.")
	}
	payload := observeCreateProject[[]byte](t, f, `
SELECT c.payload FROM link_commands c JOIN project_test_leads a ON a.start_id = c.id
WHERE c.action = 'start_agent' AND a.id = $1 AND c.machine_id = $2 AND c.outcome IS NULL
  AND c.attempt = 1 AND NOT c.dispatched AND c.expires_at - c.created_at = interval '5 minutes'`, leadID, msg.GetRunnerId())
	var command linkv1.Command
	wantStart := &linkv1.StartAgent{
		AgentId: leadID, Harness: msg.GetHarness(), ResolvedPath: folder.path, FirstCommit: folder.commit,
		// The start names the folder by the root commits that were stored when it was attached
		// (issues 1718 and 2033).
		FolderTarget: foldertarget.Attached(folder.id, folder.roots()),
		Goal:         msg.GetGoal(), ModelId: msg.ModelId, EffortId: msg.EffortId,
		PermissionLevel: linkv1.PermissionLevel(linkv1.PermissionLevel_value[permission.String()]),
		// From link revision 4 a new lead's start names turn 1 as the turn that opens it.
		OpeningTurn: 1,
		// From sprint 7 a lead's start offers LGTM Studio's tools.
		ToolSet: linkv1.AgentToolSet_AGENT_TOOL_SET_LEAD,
		// Since 2026-12-18 a lead may read the saved Architecture map with the owner's consent, and
		// since 2026-12-19 the start carries the decision of the Agents part (issue 2447).
		MapTools: !f.agents.noMapTools,
		// From stage 1 a work project's lead starts in a new worktree on the project's branch.
		WorktreeBranch: new(branch), WorktreeStartPoint: new(mergeTarget), TestBaseBranch: mergeTarget,
	}
	if proto.Unmarshal(payload, &command) != nil || !proto.Equal(command.GetStartAgent(), wantStart) {
		t.Error("The bound start must carry the exact selected checkout, optional evidence, permission, choices and goal.")
	}
	if !f.agents.askedForMapTools(projectID) {
		t.Error("The start of the lead did not ask the Agents part whether the new project's lead gets the map tools.")
	}
	if !proto.Equal(f.readCreateReceipt(t, key), reply) {
		t.Error("The receipt and response must carry the same project and lead identifiers.")
	}
	if !observeCreateProject[bool](t, f, `
SELECT count(*) = 4
FROM (SELECT topic, scope, key, change FROM feed ORDER BY position DESC LIMIT 4) AS recent
WHERE change = 'saved' AND (topic, scope, key) IN (
    ('projects', '', $1), ('agents', '', $2), ('agent_thread', $2, '1/1'), ('machine_outbox', '', $3)
)`, projectID, leadID, msg.GetRunnerId()) || after[6] != before[6]+4 {
		t.Error("The commit must publish one global project save with the lead, first item and outbox references.")
	}
}

// TestCreateProjectStartsTheLeadWithTheMapToolsOfTheAgentsDecision checks that the start of a new
// lead carries the Agents part's decision on the map tools, which follows the project and the
// owner's consent, and not the tool set of a lead (issue 2447). The decision itself is tested in
// the Agents part and through the assembled application.
func TestCreateProjectStartsTheLeadWithTheMapToolsOfTheAgentsDecision(t *testing.T) {
	t.Parallel()
	base := newOperationFixture(t)
	base.approve(t)
	f := newCreateProjectFixture(t, base)
	f.applyLimit(t, f.machine, 2)
	f.agents.noMapTools = true
	repo := seedSprintFiveRepository(t, f.observer)
	folder := f.addFolder(t, f.machine, repo, "/work/no-map", new("saved-commit"))
	s := f.projectService(t, f.db, f.commands)
	msg := createProjectRequest(f.machine, repo)
	const key = "project-without-map-tools"
	before := f.snapshot(t)
	reply := requireCreatedProject(t, runCreateProject(t.Context(), s, msg, key))
	f.requireCommit(t, before, reply, msg, key, createName, folder)
}

func TestCreateProjectAtomicReplay(t *testing.T) {
	t.Parallel()
	base := newOperationFixture(t)
	base.approve(t)
	f := newCreateProjectFixture(t, base)
	f.applyLimit(t, f.machine, 2)
	repo := seedSprintFiveRepository(t, f.observer)
	folder := f.addFolder(t, f.machine, repo, "/work/replay", new("saved-commit"))
	s := f.projectService(t, f.db, f.commands)
	msg := createProjectRequest(f.machine, repo)
	msg.ModelId, msg.EffortId = new("model"), new("effort")
	const key = "project-replay-fixture"
	before := f.snapshot(t)

	// Drop the service response after commit and take the original identities from the observer.
	requireCreatedProject(t, runCreateProject(t.Context(), s, msg, key))
	original := f.readCreateReceipt(t, key)
	f.requireCommit(t, before, original, msg, key, createName, folder)

	t.Run("MultibyteNameAndExplicitPermission", func(t *testing.T) {
		// Serial. The cases share the project fixture and its database.
		repo := seedSprintFiveRepository(t, f.observer)
		folder := f.addFolder(t, f.machine, repo, "/work/multibyte", nil)
		msg := createProjectRequest(f.machine, repo)
		msg.Goal = "ab " + strings.Repeat("界", 60) + " tail"
		msg.EffortId = new("effort")
		msg.PermissionLevel = new(webv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY)
		const key = "project-multibyte-fixture"
		before := f.snapshot(t)
		reply := requireCreatedProject(t, runCreateProject(t.Context(), s, msg, key))
		f.requireCommit(t, before, reply, msg, key, "ab "+strings.Repeat("界", 24), folder)
	})
	committed := f.snapshot(t)
	f.disconnect(t)
	f.db.Close()
	db := openOperationStore(t, f.config)
	f.agents.rejectChoices = true
	f.commands.state = link.NewState(db, f.registry, link.NewHub())
	f.commands.currentInventory = false
	s = f.projectService(t, db, f.commands)
	offline := f.snapshot(t)
	if offline[0] != committed[0] || offline[4] != committed[4] {
		t.Fatal("Disconnecting the machine changed a committed project or command.")
	}

	retry := proto.CloneOf(msg)
	retry.ProtoReflect().SetUnknown(protowire.AppendVarint(protowire.AppendTag(nil, 101, protowire.VarintType), 1))
	req := connect.NewRequest(retry)
	req.Header().Add(store.RequestKeyHeader, key)
	req.Header().Set("Authorization", "Bearer replay-fixture")
	req.Header().Set("Cookie", "fixture_session=changed")
	if !proto.Equal(requireCreatedProject(t, invokeCreateProject(t.Context(), s, req)), original) {
		t.Fatal("The reopened store did not replay the original identifiers.")
	}

	// A fingerprint without one of the changed fields would replay the original reply instead.
	otherMachine, otherRepository := projectMigrationID(t), projectMigrationID(t)
	for _, change := range []func(*webv1.CreateProjectRequest){
		func(copy *webv1.CreateProjectRequest) {
			copy.PermissionLevel = new(webv1.PermissionLevel_PERMISSION_LEVEL_AUTOMATIC_REVIEW)
		},
		func(copy *webv1.CreateProjectRequest) { copy.Goal += " " },
		func(copy *webv1.CreateProjectRequest) { copy.ModelId, copy.EffortId = new("mode"), new("leffort") },
		func(copy *webv1.CreateProjectRequest) { copy.EffortId = nil },
		// Each of these fields alone changes the request, so the reused key must conflict.
		func(copy *webv1.CreateProjectRequest) { copy.RunnerId = otherMachine },
		func(copy *webv1.CreateProjectRequest) { copy.RepositoryId = otherRepository },
		func(copy *webv1.CreateProjectRequest) { copy.Harness = "codex" },
		func(copy *webv1.CreateProjectRequest) { copy.ModelId = new("mode") },
		func(copy *webv1.CreateProjectRequest) { copy.WorkArea = webv1.ModelWorkArea_MODEL_WORK_AREA_BACKEND },
		func(copy *webv1.CreateProjectRequest) { copy.ModelOverrides = &webv1.ScopedModelOverrides{} },
	} {
		changed := proto.CloneOf(msg)
		change(changed)
		requireOperationRefusal(t, runCreateProject(t.Context(), s, changed, key), connect.CodeAlreadyExists, operationConflict)
	}
	other := operationCall{machine: f.machine, path: "/work/replay"}
	requireOperationRefusal(t, other.run(t.Context(), s, key), connect.CodeAlreadyExists, operationConflict)
	f.requireUnchanged(t, offline)
}

func TestCreateProjectRollbackAfterLead(t *testing.T) {
	t.Parallel()
	base := newOperationFixture(t)
	base.approve(t)
	f := newCreateProjectFixture(t, base)
	f.applyLimit(t, f.machine, 1)
	repo := seedSprintFiveRepository(t, f.observer)
	folder := f.addFolder(t, f.machine, repo, "/work/rollback", nil)
	s := f.projectService(t, f.db, f.commands)
	msg := createProjectRequest(f.machine, repo)
	const key = "project-rollback-fixture"

	var outboxFault atomic.Pointer[store.Error]
	f.commands.outboxFault = &outboxFault
	execProjectMigrationSQL(t, f.observer, `
CREATE FUNCTION project_test_fail_start() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.action = 'start_agent' THEN
        IF NOT EXISTS (
            SELECT FROM project_test_leads a JOIN project_test_items i ON i.agent_id = a.id
            WHERE a.machine_id = NEW.machine_id AND i.number = 1 AND i.turn = 1
        ) THEN
            RAISE EXCEPTION 'The fixture lead and goal were absent before enqueue.' USING ERRCODE = '23514';
        END IF;
        RAISE EXCEPTION 'The fixture refused the start insert.'
            USING ERRCODE = TG_ARGV[0], CONSTRAINT = 'project_test_outbox_fault';
    END IF;
    RETURN NEW;
END;
$$;`)
	before := f.snapshot(t)
	for _, tc := range []struct {
		name, sqlState, constraint, sentence string
		code                                 connect.Code
	}{
		{"OutboxConstraint", "23514", "project_test_outbox_fault", operationDatabase, connect.CodeUnavailable},
		{"RetryableRollback", "40001", "", "The database was busy, and the request was rolled back.", connect.CodeAborted},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Serial. The cases share the project fixture and its database.
			execProjectMigrationSQL(t, f.observer, `
CREATE TRIGGER project_test_fail_start BEFORE INSERT ON link_commands
    FOR EACH ROW EXECUTE FUNCTION project_test_fail_start('`+tc.sqlState+`')`)
			defer execProjectMigrationSQL(t, f.observer, "DROP TRIGGER project_test_fail_start ON link_commands")
			outboxFault.Store(nil)
			ctx, cancel := context.WithTimeout(t.Context(), 2*storetest.ObservationTimeout)
			defer cancel()
			requireOperationRefusal(t, runCreateProject(ctx, s, msg, key), tc.code, tc.sentence)
			fault := outboxFault.Load()
			if fault == nil || fault.SQLState != tc.sqlState || fault.Constraint != tc.constraint {
				t.Error("Enqueue did not reach the injected outbox fault after creating the lead and item.")
			}
			f.requireUnchanged(t, before)
		})
	}

	reply := requireCreatedProject(t, runCreateProject(t.Context(), s, msg, key))
	f.requireCommit(t, before, reply, msg, key, createName, folder)
}

func TestCreateProjectPreconditions(t *testing.T) {
	t.Parallel()
	t.Run("MalformedInputs", testCreateProjectMalformedInputs)
	t.Run("SelectionAndAdmission", testCreateProjectSelectionAndAdmission)
	t.Run("ValidBoundariesAndPermissions", testCreateProjectValidBoundaries)
}

func testCreateProjectMalformedInputs(t *testing.T) {
	t.Parallel()
	// Malformed requests must be refused before Projects needs a database.
	service := projects.NewService(nil, nil, nil, nil, nil, t.Context())
	valid := createProjectRequest("019ae900-0000-7aba-8000-000000000001", "019ae900-0000-7aba-8000-000000000002")
	for _, tc := range []struct {
		name   string
		change func(*webv1.CreateProjectRequest)
		want   string
	}{
		{"MalformedMachine", func(m *webv1.CreateProjectRequest) { m.RunnerId = "invalid" }, createInvalidChoice},
		{"UppercaseMachine", func(m *webv1.CreateProjectRequest) { m.RunnerId = strings.ToUpper(m.RunnerId) }, createInvalidChoice},
		{"WrongRepositoryVersion", func(m *webv1.CreateProjectRequest) { m.RepositoryId = "019ae900-0000-4aba-8000-000000000002" }, createInvalidChoice},
		{"WrongRepositoryVariant", func(m *webv1.CreateProjectRequest) { m.RepositoryId = "019ae900-0000-7aba-c000-000000000002" }, createInvalidChoice},
		{"BlankGoal", func(m *webv1.CreateProjectRequest) { m.Goal = " \t\u2003\n" }, createInvalidGoal},
		{"GoalWithZeroByte", func(m *webv1.CreateProjectRequest) { m.Goal = "a\x00b" }, createInvalidGoal},
		{"MalformedGoal", func(m *webv1.CreateProjectRequest) { m.Goal = "a\xffb" }, createInvalidGoal},
		{"OversizedGoal", func(m *webv1.CreateProjectRequest) { m.Goal = strings.Repeat("é", 16384) + "a" }, createInvalidGoal},
		{"ImportKind", func(m *webv1.CreateProjectRequest) { m.Kind = webv1.ProjectKind_PROJECT_KIND_IMPORT }, createInvalidChoice},
		{"EmptyHarness", func(m *webv1.CreateProjectRequest) { m.Harness = "" }, createInvalidChoice},
		{"MalformedHarness", func(m *webv1.CreateProjectRequest) { m.Harness = "claude\xff" }, createInvalidChoice},
		{"HarnessWithZeroByte", func(m *webv1.CreateProjectRequest) { m.Harness = "cla\x00ude" }, createInvalidChoice},
		{"OversizedHarness", func(m *webv1.CreateProjectRequest) { m.Harness = strings.Repeat("é", 16) + "a" }, createInvalidChoice},
		{"EmptyModel", func(m *webv1.CreateProjectRequest) { m.ModelId = new("") }, createInvalidChoice},
		{"MalformedModel", func(m *webv1.CreateProjectRequest) { m.ModelId = new("model\xff") }, createInvalidChoice},
		{"ModelWithZeroByte", func(m *webv1.CreateProjectRequest) { m.ModelId = new("model\x00") }, createInvalidChoice},
		{"OversizedModel", func(m *webv1.CreateProjectRequest) { m.ModelId = new(strings.Repeat("é", 64) + "a") }, createInvalidChoice},
		{"EmptyEffort", func(m *webv1.CreateProjectRequest) { m.EffortId = new("") }, createInvalidChoice},
		{"MalformedEffort", func(m *webv1.CreateProjectRequest) { m.EffortId = new("effort\xff") }, createInvalidChoice},
		{"EffortWithZeroByte", func(m *webv1.CreateProjectRequest) { m.EffortId = new("effort\x00") }, createInvalidChoice},
		{"OversizedEffort", func(m *webv1.CreateProjectRequest) { m.EffortId = new(strings.Repeat("é", 64) + "a") }, createInvalidChoice},
		{"ExplicitUnspecified", func(m *webv1.CreateProjectRequest) {
			m.PermissionLevel = new(webv1.PermissionLevel_PERMISSION_LEVEL_UNSPECIFIED)
		}, createInvalidChoice},
		{"UnknownPermission", func(m *webv1.CreateProjectRequest) { m.PermissionLevel = new(webv1.PermissionLevel(99)) }, createInvalidChoice},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Serial. The cases share the project fixture and its database.
			msg := proto.CloneOf(valid)
			tc.change(msg)
			requireOperationRefusal(t, runCreateProject(t.Context(), service, msg, "validation-fixture"), connect.CodeInvalidArgument, tc.want)
		})
	}
	for _, tc := range []struct {
		name string
		keys []string
	}{
		{"MissingKey", nil},
		{"EmptyKey", []string{""}},
		{"RepeatedKey", []string{"fixture", "fixture"}},
		{"DifferentKeys", []string{"fixture", "other-fixture"}},
		{"EmptyAndNonemptyKeys", []string{"", "fixture"}},
		{"OversizedKey", []string{strings.Repeat("é", 128) + "a"}},
		{"KeyWithZeroByte", []string{"fixture\x00"}},
		{"MalformedKey", []string{"fixture\xff"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Serial. The cases share the project fixture and its database.
			requireOperationRefusal(t, runCreateProject(t.Context(), service, proto.CloneOf(valid), tc.keys...),
				connect.CodeInvalidArgument, operationInvalidKey)
		})
	}
}

func testCreateProjectSelectionAndAdmission(t *testing.T) {
	t.Parallel()
	base := newOperationFixture(t)
	f := newCreateProjectFixture(t, base)
	repo := seedSprintFiveRepository(t, f.observer)
	valid := createProjectRequest(f.machine, repo)
	missing := projectMigrationID(t)
	const key = "project-admission-fixture"
	s := f.projectService(t, f.db, f.commands)
	refuse := func(t *testing.T, msg *webv1.CreateProjectRequest, code connect.Code, sentence string) {
		t.Helper()
		before := f.snapshot(t)
		requireOperationRefusal(t, runCreateProject(t.Context(), s, msg, key), code, sentence)
		f.requireUnchanged(t, before)
	}

	t.Run("MissingMachineBeforeRepository", func(t *testing.T) {
		// Serial. The cases share the project fixture and its database.
		refuse(t, createProjectRequest(missing, missing), connect.CodeNotFound, operationUnknown)
	})
	t.Run("MissingRepositoryBeforeApproval", func(t *testing.T) {
		// Serial. The cases share the project fixture and its database.
		refuse(t, createProjectRequest(f.machine, missing), connect.CodeNotFound, createNoRepository)
	})
	t.Run("UnapprovedBeforeStartGate", func(t *testing.T) {
		// Serial. The cases share the project fixture and its database.
		f.commands.currentInventory = false
		refuse(t, valid, connect.CodeUnavailable, operationUnavailable)
	})
	base.approveStarting(t)
	t.Run("FirstStartBeforeStartGate", func(t *testing.T) {
		// Serial. The cases share the project fixture and its database.
		refuse(t, valid, connect.CodeUnavailable, operationUnavailable)
	})
	base.ready(t)
	t.Run("OfflineBeforeStartGate", func(t *testing.T) {
		// Serial. The cases share the project fixture and its database.
		online := f.commands.state
		f.commands.state = link.NewState(f.db, f.registry, link.NewHub())
		defer func() { f.commands.state = online }()
		refuse(t, valid, connect.CodeUnavailable, operationUnavailable)
	})
	t.Run("MissingInventoryBeforeFolder", func(t *testing.T) {
		// Serial. The cases share the project fixture and its database.
		refuse(t, valid, connect.CodeUnavailable, createStartGate)
	})
	t.Run("StaleInventoryBeforeFolder", func(t *testing.T) {
		// Serial. The cases share the project fixture and its database.
		f.applyLimit(t, f.machine, 1)
		refuse(t, valid, connect.CodeUnavailable, createStartGate)
	})
	f.commands.currentInventory = true
	t.Run("StartGateOfAnotherMachine", func(t *testing.T) {
		// Serial. The cases share the project fixture and its database.
		f.commands.readyMachine = missing
		defer func() { f.commands.readyMachine = f.machine }()
		refuse(t, valid, connect.CodeUnavailable, createStartGate)
	})
	t.Run("UnknownStartCleanupBeforeFolder", func(t *testing.T) {
		// Serial. The cases share the project fixture and its database.
		f.commands.cleanupPending = true
		defer func() { f.commands.cleanupPending = false }()
		refuse(t, valid, connect.CodeUnavailable, createStartGate)
	})
	t.Run("FolderOnAnotherMachineDoesNotQualify", func(t *testing.T) {
		// Serial. The cases share the project fixture and its database.
		f.addFolder(t, missing, repo, "/work/other-machine", new("other-machine-commit"))
		f.applyLimit(t, f.machine, 0)
		defer f.applyLimit(t, f.machine, 1)
		refuse(t, valid, connect.CodeFailedPrecondition, createNoFolder)
	})

	// Insert the higher identifier first so that insertion order cannot select the folder.
	lower := createProjectFolder{"019ae900-0000-7aba-8000-000000000011", "/work/lower", new("lower-commit")}
	higher := createProjectFolder{"019ae900-0000-7aba-8000-000000000012", "/work/higher", new("higher-commit")}
	f.insertFolder(t, f.machine, repo, higher)
	f.insertFolder(t, f.machine, repo, lower)
	for _, tc := range []struct {
		name   string
		path   string
		commit *string
	}{
		{"RelativeFirstFolder", "work/lower", lower.commit},
		{"NoncanonicalFirstFolder", "/work/./lower", lower.commit},
		{"BlankFirstCommit", lower.path, new("")},
		{"OversizedFirstCommit", lower.path, new(strings.Repeat("c", 129))},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Serial. The cases share the project fixture and its database.
			const update = "UPDATE repository_folders SET resolved_path = $2, first_commit = $3 WHERE id = $1"
			execProjectMigrationSQL(t, f.observer, update, lower.id, tc.path, tc.commit)
			defer execProjectMigrationSQL(t, f.observer, update, lower.id, lower.path, lower.commit)
			refuse(t, valid, connect.CodeFailedPrecondition, createNoFolder)
		})
	}
	// From stage 1 only a repository project reserves its folder, so only it is refused a held one.
	t.Run("HeldFirstFolderBeforeCapacity", func(t *testing.T) {
		// Serial. The cases share the project fixture and its database.
		f.applyLimit(t, f.machine, 0)
		holder := projectMigrationID(t)
		execProjectMigrationSQL(t, f.observer, "UPDATE repository_folders SET held_by_agent_id = $2 WHERE id = $1", lower.id, holder)
		defer execProjectMigrationSQL(t, f.observer, "UPDATE repository_folders SET held_by_agent_id = NULL WHERE id = $1", lower.id)
		repository := proto.CloneOf(valid)
		repository.Kind = webv1.ProjectKind_PROJECT_KIND_REPOSITORY
		refuse(t, repository, connect.CodeAlreadyExists, createFolderHeld)
		refuse(t, valid, connect.CodeResourceExhausted, createCapacity)
	})
	unsupported := proto.CloneOf(valid)
	unsupported.Harness = "unknown"
	t.Run("MissingCapacityBeforeHarness", func(t *testing.T) {
		// Serial. The cases share the project fixture and its database.
		execProjectMigrationSQL(t, f.observer, "UPDATE machines SET facts = NULL WHERE id = $1", f.machine)
		refuse(t, unsupported, connect.CodeResourceExhausted, createCapacity)
	})
	t.Run("ZeroCapacityBeforeHarness", func(t *testing.T) {
		// Serial. The cases share the project fixture and its database.
		f.applyLimit(t, f.machine, 0)
		refuse(t, unsupported, connect.CodeResourceExhausted, createCapacity)
	})
	f.applyLimit(t, f.machine, 1)
	t.Run("UnsupportedHarnessBeforeUnavailableChoice", func(t *testing.T) {
		// Serial. The cases share the project fixture and its database.
		f.agents.rejectChoices = true
		defer func() { f.agents.rejectChoices = false }()
		refuse(t, unsupported, connect.CodeFailedPrecondition, createHarness)
	})
	t.Run("UnavailableHarnessDescription", func(t *testing.T) {
		// Serial. The cases share the project fixture and its database.
		f.agents.rejectChoices = true
		defer func() { f.agents.rejectChoices = false }()
		refuse(t, valid, connect.CodeFailedPrecondition, createChoice)
	})
	t.Run("UnavailableModel", func(t *testing.T) {
		// Serial. The cases share the project fixture and its database.
		msg := proto.CloneOf(valid)
		msg.ModelId = new("unavailable-model")
		refuse(t, msg, connect.CodeFailedPrecondition, createChoice)
	})
	t.Run("UnavailableEffortForDefaultModel", func(t *testing.T) {
		// Serial. The cases share the project fixture and its database.
		msg := proto.CloneOf(valid)
		msg.EffortId = new("unavailable-effort")
		refuse(t, msg, connect.CodeFailedPrecondition, createChoice)
	})
	t.Run("MissingReadFailsClosed", func(t *testing.T) {
		// Serial. The cases share the project fixture and its database.
		// The embedded interface intentionally exposes only the original two methods.
		commands := struct{ projects.CommandLink }{f.commands}
		before := f.snapshot(t)
		result := runCreateProject(t.Context(), f.projectService(t, f.db, commands), valid, key)
		if result.reply != nil || result.err == nil {
			t.Error("A command dependency without the readiness read must refuse creation.")
		}
		f.requireUnchanged(t, before)
	})
	t.Run("EnqueueReadinessClosesAfterPreflight", func(t *testing.T) {
		// Serial. The cases share the project fixture and its database.
		var reached atomic.Bool
		f.commands.closedEnqueue = &reached
		defer func() { f.commands.closedEnqueue = nil }()
		refuse(t, valid, connect.CodeUnavailable, createStartGate)
		if !reached.Load() {
			t.Error("The closed gate must be observed at enqueue after allowing preflight.")
		}
	})
	t.Run("AppliedLimitAbove64", func(t *testing.T) {
		// Serial. The cases share the project fixture and its database.
		f.applyLimit(t, f.machine, 65)
		defer f.applyLimit(t, f.machine, 1)
		execProjectMigrationSQL(t, f.observer, `
INSERT INTO project_test_leads (id, machine_id, agent, state, holds_folder, created_at)
SELECT 'capacity-' || n, $1, ''::bytea, $2, true, transaction_timestamp()
FROM generate_series(1, 64) AS n`, f.machine, int32(webv1.AgentState_AGENT_STATE_STARTING))
		defer execProjectMigrationSQL(t, f.observer, "DELETE FROM project_test_leads WHERE id LIKE 'capacity-%'")
		// With one free slot the request reaches the harness check.
		refuse(t, unsupported, connect.CodeFailedPrecondition, createHarness)
		f.applyLimit(t, f.machine, 64)
		refuse(t, valid, connect.CodeResourceExhausted, createCapacity)
	})
	t.Run("FinalLeadCountsUntilRelease", func(t *testing.T) {
		// Serial. The cases share the project fixture and its database.
		holder := projectMigrationID(t)
		execProjectMigrationSQL(t, f.observer, `
INSERT INTO project_test_leads (id, machine_id, agent, state, holds_folder, created_at)
VALUES ($1, $2, ''::bytea, $3, true, transaction_timestamp())`,
			holder, f.machine, int32(webv1.AgentState_AGENT_STATE_FAILED))
		execProjectMigrationSQL(t, f.observer, "UPDATE repository_folders SET held_by_agent_id = $2 WHERE id = $1", higher.id, holder)
		refuse(t, valid, connect.CodeResourceExhausted, createCapacity)
		execProjectMigrationSQL(t, f.observer, "UPDATE repository_folders SET held_by_agent_id = NULL WHERE id = $1", higher.id)
		execProjectMigrationSQL(t, f.observer, "UPDATE project_test_leads SET holds_folder = false WHERE id = $1", holder)
		before := f.snapshot(t)
		reply := requireCreatedProject(t, runCreateProject(t.Context(), s, valid, key))
		f.requireCommit(t, before, reply, valid, key, createName, lower)
	})
}

func testCreateProjectValidBoundaries(t *testing.T) {
	t.Parallel()
	base := newOperationFixture(t)
	base.approve(t)
	f := newCreateProjectFixture(t, base)
	levels := []webv1.PermissionLevel{
		webv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY,
		webv1.PermissionLevel_PERMISSION_LEVEL_ASK_BEFORE_EVERY_CHANGE,
		webv1.PermissionLevel_PERMISSION_LEVEL_EDIT_WITHOUT_ASKING,
		webv1.PermissionLevel_PERMISSION_LEVEL_AUTOMATIC_REVIEW,
		webv1.PermissionLevel_PERMISSION_LEVEL_FULL_ACCESS,
	}
	f.applyLimit(t, f.machine, uint32(len(levels)+2))
	s := f.projectService(t, f.db, f.commands)
	for i, level := range levels {
		t.Run(level.String(), func(t *testing.T) {
			// Serial. The cases share the project fixture and its database.
			repo := seedSprintFiveRepository(t, f.observer)
			msg := createProjectRequest(f.machine, repo)
			msg.PermissionLevel = new(level)
			path, name, key := "/work/"+level.String(), createName, "fixture-"+level.String()
			var commit *string
			if i == 0 {
				msg.Goal = strings.Repeat("é", 16384)
				msg.ModelId, msg.EffortId = new(strings.Repeat("m", 128)), new(strings.Repeat("e", 128))
				path = "/" + strings.Repeat("p", 8191)
				name = strings.Repeat("é", 24)
				key = strings.Repeat("k", 256)
				commit = new(strings.Repeat("c", 128))
			}
			folder := f.addFolder(t, f.machine, repo, path, commit)
			before := f.snapshot(t)
			reply := requireCreatedProject(t, runCreateProject(t.Context(), s, msg, key))
			f.requireCommit(t, before, reply, msg, key, name, folder)
		})
	}
	for _, harness := range []string{"antigravity", "cursor"} {
		t.Run(harness, func(t *testing.T) {
			// Serial. The cases share the project fixture and its database.
			repo := seedSprintFiveRepository(t, f.observer)
			msg := createProjectRequest(f.machine, repo)
			msg.Harness = harness
			folder := f.addFolder(t, f.machine, repo, "/work/"+harness, nil)
			key := "fixture-" + harness
			before := f.snapshot(t)
			reply := requireCreatedProject(t, runCreateProject(t.Context(), s, msg, key))
			f.requireCommit(t, before, reply, msg, key, createName, folder)
		})
	}
}

func awaitCreateProjectBoundary[V any](t *testing.T, task *storetest.Task[operationResult], name string, events <-chan V) V {
	t.Helper()
	select {
	case v := <-events:
		return v
	case <-task.Done():
		t.Fatalf("CreateProject returned before reaching %s.", name)
	case <-time.After(storetest.ObservationTimeout):
		t.Fatalf("CreateProject did not reach %s before the fixture deadline.", name)
	}
	var zero V
	return zero
}

func TestCreateProjectMachineLock(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name      string
		different bool
		refusal   connect.Code
		sentence  string
	}{
		// From stage 1 a second work project on the same folder is limited only by the machine's slots.
		{"SameFolder", false, connect.CodeResourceExhausted, createCapacity},
		{"DifferentRepositoriesOneSlot", true, connect.CodeResourceExhausted, createCapacity},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			base := newOperationFixture(t)
			base.approve(t)
			f := newCreateProjectFixture(t, base)
			f.applyLimit(t, f.machine, 1)
			firstRepository := seedSprintFiveRepository(t, f.observer)
			firstFolder := f.addFolder(t, f.machine, firstRepository, "/work/first-race", new("first-root"))
			secondRepository := firstRepository
			if tc.different {
				secondRepository = seedSprintFiveRepository(t, f.observer)
				f.addFolder(t, f.machine, secondRepository, "/work/second-race", new("second-root"))
			}

			gate, release := storetest.Signal(t)
			defer release()
			blockerPID := make(chan int32, 1)
			firstLink := *f.commands
			firstLink.beforeReadiness = func(ctx context.Context, tx *store.Tx) error {
				var pid int32
				if err := tx.QueryRow(ctx, "SELECT pg_backend_pid()").Scan(&pid); err != nil {
					return err
				}
				blockerPID <- pid
				select {
				case <-gate:
					return nil
				case <-ctx.Done():
					return ctx.Err()
				}
			}

			waiterPID := make(chan int32, 1)
			config := f.config.Copy()
			config.ConnConfig.Tracer = operationQueryTrace(func(_ context.Context, conn *pgx.Conn, query pgx.TraceQueryStartData) {
				if strings.HasPrefix(strings.ToLower(query.SQL), "begin") {
					select {
					case waiterPID <- int32(conn.PgConn().PID()):
					default:
					}
				}
			})
			waiterDB := openOperationStore(t, config)
			firstService := f.projectService(t, f.db, &firstLink)
			secondService := f.projectService(t, waiterDB, f.commands)
			firstMsg := createProjectRequest(f.machine, firstRepository)
			secondMsg := createProjectRequest(f.machine, secondRepository)
			const firstKey, secondKey = "project-lock-first", "project-lock-second"
			before := f.snapshot(t)
			ctx, cancel := context.WithTimeout(t.Context(), 3*storetest.ObservationTimeout)
			defer cancel()
			first := storetest.Start(t, func() operationResult {
				return runCreateProject(ctx, firstService, firstMsg, firstKey)
			})
			blocker := awaitCreateProjectBoundary(t, first, "the parked admission read", blockerPID)
			rejectProjectMigrationSQL(t, f.observer, "55P03", "SELECT id FROM machines WHERE id = $1 FOR UPDATE NOWAIT", f.machine)

			second := storetest.Start(t, func() operationResult {
				return runCreateProject(ctx, secondService, secondMsg, secondKey)
			})
			waiter := awaitCreateProjectBoundary(t, second, "the competing transaction", waiterPID)
			storetest.WaitOnRow(t, f.observer, waiter, blocker)
			f.requireUnchanged(t, before)
			release()
			reply := requireCreatedProject(t, first.Wait(t))
			requireOperationRefusal(t, second.Wait(t), tc.refusal, tc.sentence)
			f.requireCommit(t, before, reply, firstMsg, firstKey, createName, firstFolder)
		})
	}
}

func TestCreateProjectCheckoutEvidence(t *testing.T) {
	t.Parallel()
	report := newReportFixture(t, reportControls{})
	f := newCreateProjectFixture(t, report.operationFixture)
	service := f.projectService(t, f.db, f.commands)
	machine := report.machine
	var repository *string
	for _, tc := range []struct {
		name, key, path string
		commit          *string
	}{
		// A checkout joins the repository under the rule of identity (issue 2033), so the second one
		// holds the same history.
		{"First", "checkout-evidence-first", "/work/first-origin", new("first-origin-commit")},
		{"SameHistory", "checkout-evidence-same", "/work/second-origin", new("first-origin-commit")},
		{"Absent", "checkout-evidence-absent", "/work/unborn-origin", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Serial. The cases share the project fixture and its database.
			if repository != nil {
				peer := report.registerPeer(t, "Checkout evidence machine "+tc.name)
				report.open(t, peer, 0)
				machine = peer.ID
				f.commands.readyMachine = machine
			}
			f.applyLimit(t, machine, 1)
			var mark uint64
			_, attached := applyRepositoryAdd(t, report, machine, repositoryStreamID(t, report, machine), &mark, repository, tc.path,
				repositoryOrigin{remote: new("https://example.test/shared.git"), first: tc.commit})
			if repository == nil {
				repository = new(attached.GetRepository().GetId())
			}
			if attached.GetRepository().GetId() != *repository ||
				attached.GetRepository().GetFirstCommit() != rootOf("first-origin-commit") {
				t.Fatal("The fixture must attach each checkout to the same repository and preserve its original baseline.")
			}
			folder := createProjectFolder{attached.GetFolder().GetId(), tc.path, repositoryOrigin{first: tc.commit}.firstCommit()}
			msg := createProjectRequest(machine, *repository)
			before := f.snapshot(t)
			reply := requireCreatedProject(t, runCreateProject(t.Context(), service, msg, tc.key))
			f.requireCommit(t, before, reply, msg, tc.key, createName, folder)
		})
	}
}

// createProjectCommitBarrier holds the dropped COMMIT reply away from Store until the observer has read the commit.
type createProjectCommitBarrier struct {
	*operationCommitWire
	arrived chan<- struct{}
	release <-chan struct{}
}

func (c *createProjectCommitBarrier) Read(buffer []byte) (int, error) {
	wasDropped := c.dropped.Load()
	n, err := c.operationCommitWire.Read(buffer)
	if !wasDropped && errors.Is(err, io.ErrUnexpectedEOF) && c.dropped.Load() {
		c.arrived <- struct{}{}
		<-c.release
	}
	return n, err
}

func TestCreateProjectUnconfirmedCommit(t *testing.T) {
	t.Parallel()
	base := newOperationFixture(t)
	base.approve(t)
	f := newCreateProjectFixture(t, base)
	f.applyLimit(t, f.machine, 1)
	repo := seedSprintFiveRepository(t, f.observer)
	folder := f.addFolder(t, f.machine, repo, "/work/unconfirmed", new("saved-commit"))
	msg := createProjectRequest(f.machine, repo)
	const key = "project-unconfirmed-fixture"

	config := f.config.Copy()
	var armed, dropped atomic.Bool
	arrived := make(chan struct{}, 1)
	gate, release := storetest.Signal(t)
	defer release()
	dial := config.ConnConfig.DialFunc
	config.ConnConfig.DialFunc = func(ctx context.Context, network, address string) (net.Conn, error) {
		conn, err := dial(ctx, network, address)
		if err != nil {
			return nil, err
		}
		return &createProjectCommitBarrier{
			operationCommitWire: &operationCommitWire{Conn: conn, armed: &armed, dropped: &dropped},
			arrived:             arrived,
			release:             gate,
		}, nil
	}
	db := openOperationStore(t, config)
	s := f.projectService(t, db, f.commands)
	before := f.snapshot(t)
	armed.Store(true)
	task := storetest.Start(t, func() operationResult {
		return runCreateProject(t.Context(), s, msg, key)
	})
	awaitCreateProjectBoundary(t, task, "the dropped database commit acknowledgement", arrived)
	original := f.readCreateReceipt(t, key)
	f.requireCommit(t, before, original, msg, key, createName, folder)
	committed := f.snapshot(t)
	release()
	requireOperationRefusal(t, task.Wait(t), connect.CodeUnavailable, operationUncertain)

	db.Close()
	s = f.projectService(t, openOperationStore(t, f.config), f.commands)
	replay := requireCreatedProject(t, runCreateProject(t.Context(), s, msg, key))
	if !proto.Equal(replay, original) {
		t.Fatal("A retry after the unconfirmed commit must recover the original project and lead.")
	}
	f.requireUnchanged(t, committed)
}

func TestCreateProjectStartsWithResolvedEffort(t *testing.T) {
	t.Parallel()
	base := newOperationFixture(t)
	base.approve(t)
	f := newCreateProjectFixture(t, base)
	f.applyLimit(t, f.machine, 2)
	f.agents.defaultEffort = "resolved"
	repo := seedSprintFiveRepository(t, f.observer)
	f.addFolder(t, f.machine, repo, "/work/resolved-effort", nil)
	s := f.projectService(t, f.db, f.commands)
	reply := requireCreatedProject(t, runCreateProject(t.Context(), s, createProjectRequest(f.machine, repo), "resolved-effort"))
	payload := observeCreateProject[[]byte](t, f, `
SELECT c.payload FROM link_commands c JOIN project_test_leads a ON a.start_id = c.id WHERE a.id = $1`, reply.GetLeadAgentId())
	var command linkv1.Command
	if err := proto.Unmarshal(payload, &command); err != nil {
		t.Fatal(err)
	}
	if got := command.GetStartAgent().GetEffortId(); got != f.agents.defaultEffort {
		t.Fatalf("The first start has effort %q, want %q.", got, f.agents.defaultEffort)
	}
}

// TestCreateProjectLeadLevelFromSettings checks that a request that names no level gives the lead
// the lead level of the owner's permission settings, and that a named level wins over it.
func TestCreateProjectLeadLevelFromSettings(t *testing.T) {
	t.Parallel()
	base := newOperationFixture(t)
	base.approve(t)
	f := newCreateProjectFixture(t, base)
	f.applyLimit(t, f.machine, 4)
	s := f.projectService(t, f.db, f.commands)
	create := func(t *testing.T, key string, level *webv1.PermissionLevel) (webv1.PermissionLevel, linkv1.PermissionLevel) {
		t.Helper()
		repo := seedSprintFiveRepository(t, f.observer)
		f.addFolder(t, f.machine, repo, "/work/"+key, nil)
		msg := createProjectRequest(f.machine, repo)
		msg.PermissionLevel = level
		reply := requireCreatedProject(t, runCreateProject(t.Context(), s, msg, key))
		var lead webv1.Agent
		if proto.Unmarshal(observeCreateProject[[]byte](t, f, "SELECT agent FROM project_test_leads WHERE id = $1",
			reply.GetLeadAgentId()), &lead) != nil {
			t.Fatal("The saved lead could not be decoded.")
		}
		var command linkv1.Command
		if proto.Unmarshal(observeCreateProject[[]byte](t, f, `
SELECT c.payload FROM link_commands c JOIN project_test_leads a ON a.start_id = c.id WHERE a.id = $1`,
			reply.GetLeadAgentId()), &command) != nil {
			t.Fatal("The lead's start could not be decoded.")
		}
		return lead.GetPermissionLevel(), command.GetStartAgent().GetPermissionLevel()
	}

	// Without stored settings, the default lead level is automatic review.
	if lead, start := create(t, "level-default", nil); lead != webv1.PermissionLevel_PERMISSION_LEVEL_AUTOMATIC_REVIEW ||
		start != linkv1.PermissionLevel_PERMISSION_LEVEL_AUTOMATIC_REVIEW {
		t.Errorf("Without settings the lead got %v and its start %v, want automatic review.", lead, start)
	}
	execProjectMigrationSQL(t, f.observer, `
INSERT INTO permission_settings (id, lead_level, worker_level, rules_answer) VALUES (1, $1, $2, true)`,
		int32(webv1.PermissionLevel_PERMISSION_LEVEL_EDIT_WITHOUT_ASKING), int32(webv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY))
	if lead, start := create(t, "level-settings", nil); lead != webv1.PermissionLevel_PERMISSION_LEVEL_EDIT_WITHOUT_ASKING ||
		start != linkv1.PermissionLevel_PERMISSION_LEVEL_EDIT_WITHOUT_ASKING {
		t.Errorf("With the settings' lead level, the lead got %v and its start %v, want edit without asking.", lead, start)
	}
	named := webv1.PermissionLevel_PERMISSION_LEVEL_FULL_ACCESS
	if lead, start := create(t, "level-named", &named); lead != named ||
		start != linkv1.PermissionLevel_PERMISSION_LEVEL_FULL_ACCESS {
		t.Errorf("With a named level, the lead got %v and its start %v, want full access.", lead, start)
	}
}

// createStagesDouble stands in for the Board's part of a new project. It checks that the entry
// into the first phase runs before the lead is stored, and that the queued start is reported after
// the lead's start is bound, and it records the order of both calls.
type createStagesDouble struct {
	t         *testing.T
	workflows *workflow.Service
	steps     string
	calls     []string
}

func (d *createStagesDouble) BeginProject(ctx context.Context, tx *store.Tx, projectID, leadID, _ string) (*webv1.PhaseSteps, error) {
	var leads int
	if err := tx.QueryRow(ctx, `
SELECT count(*) FROM project_test_leads l JOIN projects p ON p.lead_agent_id = l.id WHERE p.id = $1`, projectID).Scan(&leads); err != nil {
		return nil, err
	}
	if leads != 0 {
		d.t.Errorf("The Board's entry ran after the lead of %s was stored.", projectID)
	}
	if err := d.workflows.OpenRun(ctx, tx, projectID, ""); err != nil {
		return nil, err
	}
	if _, _, err := d.workflows.AssignFirst(ctx, tx, projectID, leadID); err != nil {
		return nil, err
	}
	d.calls = append(d.calls, "enter")
	if d.steps == "" {
		return nil, nil
	}
	return &webv1.PhaseSteps{PhaseName: "1 Define", Text: d.steps}, nil
}

func (d *createStagesDouble) FirstStartQueued(ctx context.Context, tx *store.Tx, projectID, agentID, startID string, turn int64) error {
	var bound bool
	if err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT FROM project_test_leads WHERE id = $1 AND start_id = $2)", agentID, startID).Scan(&bound); err != nil {
		return err
	}
	if !bound || turn != 1 {
		d.t.Errorf("The queued start was reported with turn %d before the lead's start was bound (%t).", turn, bound)
	}
	d.calls = append(d.calls, "queued")
	return nil
}

func (d *createStagesDouble) CancelWaiting(context.Context, *store.Tx, string) error { return nil }

func (d *createStagesDouble) EndProject(context.Context, *store.Tx, string) error { return nil }

func (d *createStagesDouble) FirstStartWaits(ctx context.Context, tx *store.Tx, projectID, agentID, machineID string, start []byte, reason string) error {
	d.calls = append(d.calls, "waits")
	return d.workflows.EnqueueFirst(ctx, tx, projectID, agentID, machineID, start, reason)
}

// firstPhaseFixture is a machine with a folder and a service whose Board's part is the double.
func firstPhaseFixture(t *testing.T, steps string) (*createProjectFixture, *projects.Service, string, *createStagesDouble) {
	t.Helper()
	base := newOperationFixture(t)
	base.approve(t)
	f := newCreateProjectFixture(t, base)
	f.applyLimit(t, f.machine, 4)
	repo := seedSprintFiveRepository(t, f.observer)
	f.addFolder(t, f.machine, repo, "/work/first-phase", nil)
	s := f.projectService(t, f.db, f.commands)
	if err := f.db.Migrate(t.Context(), auth.Migrations(), machines.Migrations(), link.Migrations(),
		projects.Migrations(), workflow.Migrations(), requests.Migrations()); err != nil {
		t.Fatal(err)
	}
	workflowtest.RoleTexts(t, f.db)
	workflowtest.OtherWork(t, f.db)
	workflowtest.Exec(t, f.db, `CREATE TABLE sprints (id text PRIMARY KEY, phase_id text);
CREATE TABLE project_stages (project_id text PRIMARY KEY, phase_id text);
CREATE TABLE agents (id text PRIMARY KEY, holds_folder boolean NOT NULL, started_by_agent_id text, resume_mark text)`)
	stages := &createStagesDouble{t: t, workflows: workflow.NewService(f.db), steps: steps}
	s.SetProjectStages(stages)
	return f, s, repo, stages
}

// leadInput reads the goal of a lead's start and its first thread item.
func (f *createProjectFixture) leadInput(t *testing.T, leadID string) (startGoal, item string) {
	t.Helper()
	payload := observeCreateProject[[]byte](t, f, `
SELECT c.payload FROM link_commands c JOIN project_test_leads a ON a.start_id = c.id WHERE a.id = $1`, leadID)
	var command linkv1.Command
	if err := proto.Unmarshal(payload, &command); err != nil {
		t.Fatal(err)
	}
	return command.GetStartAgent().GetGoal(),
		observeCreateProject[string](t, f, "SELECT goal FROM project_test_items WHERE agent_id = $1 AND number = 1", leadID)
}

// TestCreateProjectEntersFirstPhase covers issue 1894. The write that creates a work project enters
// the first phase after the project's row and before its lead, and reports the queued start after
// the start is bound. The lead's start carries the goal and then the steps, and the project keeps
// the owner's goal. The lead's first thread item holds the goal, and the steps with the phase's
// name apart from it (issue 1967).
func TestCreateProjectEntersFirstPhase(t *testing.T) {
	t.Parallel()
	const steps = "The project entered 1 Define."
	f, s, repo, stages := firstPhaseFixture(t, steps)
	request := createProjectRequest(f.machine, repo)
	reply := requireCreatedProject(t, runCreateProject(t.Context(), s, request, "first-phase"))
	if !slices.Equal(stages.calls, []string{"enter", "queued"}) {
		t.Fatalf("The Board's part was called %q, want the entry and then the queued start.", stages.calls)
	}
	want := request.GetGoal() + "\n\n" + steps
	if start, item := f.leadInput(t, reply.GetLeadAgentId()); start != want || item != request.GetGoal() {
		t.Fatalf("The lead's start carries %q and its first item %q, want the goal and the steps, and the goal alone.", start, item)
	}
	if got := f.agents.itemSteps(reply.GetLeadAgentId()); got.GetPhaseName() != "1 Define" || got.GetText() != steps {
		t.Fatalf("The lead's first item holds the steps %v, want the steps of 1 Define apart from the goal.", got)
	}
	if got := observeCreateProject[string](t, f, "SELECT goal FROM projects WHERE id = $1", reply.GetProjectId()); got != request.GetGoal() {
		t.Fatalf("The project's goal is %q, want the owner's goal.", got)
	}
}

// Issue 1894, review round 1, finding 8. A start that is refused after the entry into the first
// phase never reports a queued start, so the Board records no change for it.
func TestCreateProjectRefusedStartReportsNoQueuedStart(t *testing.T) {
	t.Parallel()
	f, s, repo, stages := firstPhaseFixture(t, "The project entered 1 Define.")
	f.agents.rejectChoices = true
	if result := runCreateProject(t.Context(), s, createProjectRequest(f.machine, repo), "refused-start"); result.err == nil {
		t.Fatal("The start with an unavailable choice was accepted.")
	}
	if !slices.Equal(stages.calls, []string{"enter"}) {
		t.Fatalf("The Board's part was called %q for a refused start, want the entry only.", stages.calls)
	}
}

// Issue 1894, review round 1, finding 1. Nothing is cut from the lead's first input: the largest
// goal whose input fits the limit of a start's goal is accepted, and a goal one byte longer is
// refused as a goal over its limit.
func TestCreateProjectRefusesAGoalWithoutRoomForTheSteps(t *testing.T) {
	t.Parallel()
	steps := "The project entered 1 Define.\n\nThe steps of 1 Define:\n" + strings.Repeat("s", 1000)
	f, s, repo, _ := firstPhaseFixture(t, steps)
	largest := strings.Repeat("g", 32_768-len(steps)-2)
	request := createProjectRequest(f.machine, repo)
	request.Goal = largest + "g"
	result := runCreateProject(t.Context(), s, request, "goal-too-long")
	if connect.CodeOf(result.err) != connect.CodeInvalidArgument || !strings.Contains(result.err.Error(), "The goal or message is invalid.") {
		t.Fatalf("A goal one byte over the room for the steps returned %v, want the refusal of an input over its limit.", result.err)
	}
	request.Goal = largest
	reply := requireCreatedProject(t, runCreateProject(t.Context(), s, request, "goal-fits"))
	if start, _ := f.leadInput(t, reply.GetLeadAgentId()); start != largest+"\n\n"+steps || len(start) != 32_768 {
		t.Fatalf("The largest goal that fits gave a first input of %d bytes, want the whole input of 32,768 bytes.", len(start))
	}
}

// Issue 1894, review round 1, finding 4. A repository project enters its first phase too, and its
// agent hears its own goal alone, which for a set-up is the inspection of the new checkout.
func TestCreateRepositoryProjectKeepsItsGoalAlone(t *testing.T) {
	t.Parallel()
	f, s, repo, stages := firstPhaseFixture(t, "The project entered 1 Define.")
	request := createProjectRequest(f.machine, repo)
	request.Kind = webv1.ProjectKind_PROJECT_KIND_REPOSITORY
	reply := requireCreatedProject(t, runCreateProject(t.Context(), s, request, "repository-agent"))
	if !slices.Equal(stages.calls, []string{"enter", "queued"}) {
		t.Fatalf("The Board's part was called %q, want the entry and then the queued start.", stages.calls)
	}
	if start, item := f.leadInput(t, reply.GetLeadAgentId()); start != request.GetGoal() || item != request.GetGoal() {
		t.Fatalf("The repository agent's start carries %q and its first item %q, want its goal alone.", start, item)
	}
}

// TestCreateProjectRefusesALevelThatTheHarnessDoesNotOffer holds issue 272: Codex does not offer
// "Ask before every change" (owner, 2026-12-05). A Codex lead at that level is refused with the
// statement, whether the request names the level or the settings' lead level gives it, and nothing
// is stored. The rule never gives the lead another level. Claude Code still starts at that level.
func TestCreateProjectRefusesALevelThatTheHarnessDoesNotOffer(t *testing.T) {
	t.Parallel()
	base := newOperationFixture(t)
	base.approve(t)
	f := newCreateProjectFixture(t, base)
	f.applyLimit(t, f.machine, 4)
	s := f.projectService(t, f.db, f.commands)
	ask := webv1.PermissionLevel_PERMISSION_LEVEL_ASK_BEFORE_EVERY_CHANGE
	request := func(key, harness string, level *webv1.PermissionLevel) *webv1.CreateProjectRequest {
		repo := seedSprintFiveRepository(t, f.observer)
		f.addFolder(t, f.machine, repo, "/work/"+key, nil)
		msg := createProjectRequest(f.machine, repo)
		msg.Harness, msg.PermissionLevel = harness, level
		return msg
	}
	refused := func(key string, msg *webv1.CreateProjectRequest) {
		t.Helper()
		before := f.snapshot(t)
		requireOperationRefusal(t, runCreateProject(t.Context(), s, msg, key), connect.CodeFailedPrecondition,
			"This harness does not offer that permission level.")
		f.requireUnchanged(t, before)
	}

	// The levels come from the machine's description of Codex, as the runner's profile reports
	// them (review M5): Codex offers no "Ask before every change".
	f.setMachineIsolation(t, &linkv1.Isolation{Kind: linkv1.IsolationKind_ISOLATION_KIND_BUBBLEWRAP,
		State: linkv1.IsolationState_ISOLATION_STATE_WORKS, NestedHarnesses: []string{"codex"}})
	f.agents.levels = map[string]selection.Levels{"codex": {1, 3, 4, 5}, "claude": {1, 2, 3, 4, 5}}
	refused("codex-named", request("codex-named", "codex", &ask))
	execProjectMigrationSQL(t, f.observer, `
INSERT INTO permission_settings (id, lead_level, worker_level, rules_answer) VALUES (1, $1, $2, true)`,
		int32(ask), int32(webv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY))
	refused("codex-settings", request("codex-settings", "codex", nil))
	requireCreatedProject(t, runCreateProject(t.Context(), s, request("claude-settings", "claude", nil), "claude-settings"))
	// Without a description, this rule refuses nothing: the runner refuses the level at the start.
	delete(f.agents.levels, "codex")
	requireCreatedProject(t, runCreateProject(t.Context(), s, request("codex-unknown", "codex", &ask), "codex-unknown"))
}
