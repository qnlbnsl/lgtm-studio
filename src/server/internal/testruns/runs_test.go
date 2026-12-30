package testruns

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest/migrated"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
)

// fakeCommands answers every machine as online and keeps the queued commands.
type fakeCommands struct {
	mu      sync.Mutex
	offline map[string]bool
	memory  map[string]*uint32
	loadAge time.Duration
	queued  map[string][]*linkv1.Command
}

func (c *fakeCommands) Presence(_ context.Context, _ machines.Querier, ids []string) (map[string]machines.Presence, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := map[string]machines.Presence{}
	for _, id := range ids {
		if !c.offline[id] {
			out[id] = machines.Presence{Held: true, FactsReceived: true, MemoryPercent: c.memory[id], LoadAt: new(time.Now().Add(-c.loadAge))}
		}
	}
	return out, nil
}

func (c *fakeCommands) EnqueueCommand(_ context.Context, _ *store.Tx, machineID string, action *linkv1.Command, _ time.Duration) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.queued[machineID] = append(c.queued[machineID], action)
	return store.NewID()
}

func (c *fakeCommands) take(machineID string) []*linkv1.Command {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := c.queued[machineID]
	delete(c.queued, machineID)
	return out
}

type fixture struct {
	store    *store.Store
	part     *Part
	commands *fakeCommands
	keys     int
	notices  []string

	repository, project, agent, start, agentMachine string
}

func newFixture(t *testing.T, schema string) *fixture {
	t.Helper()
	return newFixtureFromStore(t, migrated.NewStore(t, schema, fixtureMigrations()...))
}

// newSQLiteFixture is newFixture on a local database.
func newSQLiteFixture(t *testing.T) *fixture {
	t.Helper()
	return newFixtureFromStore(t, migrated.OpenSQLite(t, fixtureMigrations()...))
}

func fixtureMigrations() []store.Migrations {
	return []store.Migrations{auth.Migrations(), machines.Migrations(), link.Migrations(), projects.Migrations(), workflow.Migrations(),
		agents.Migrations(), Migrations()}
}

func newFixtureFromStore(t *testing.T, s *store.Store) *fixture {
	t.Helper()
	t.Cleanup(s.Close)
	if err := s.Migrate(t.Context(), fixtureMigrations()...); err != nil {
		t.Fatalf("Applying the migrations failed: %v", err)
	}
	commands := &fakeCommands{offline: map[string]bool{}, queued: map[string][]*linkv1.Command{}}
	f := &fixture{store: s, commands: commands}
	f.part = New(Options{Store: s, Registry: machines.NewRegistry(), Commands: commands,
		Limits: Limits{OnlineWait: time.Hour}})
	f.part.SetNotice(func(_ context.Context, _ *store.Tx, machineID, agentID, text string) error {
		f.notices = append(f.notices, text)
		return nil
	})
	f.agentMachine = f.addMachine(t, "workstation", "Linux", "amd64", false)
	f.repository, f.project, f.agent, f.start = newID(t), newID(t), newID(t), newID(t)
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO repositories (id, name, main_branch, remote_omitted) VALUES ($1, 'repo', 'main', false)`, f.repository); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
INSERT INTO projects (id, repository_id, folder_id, machine_id, lead_agent_id, name, goal, kind, merge_target, branch)
VALUES ($1, $2, $3, $4, $5, 'work', 'goal', 'work', 'main', 'work')`, f.project, f.repository, newID(t), f.agentMachine, f.agent); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `
INSERT INTO agents (id, project_id, machine_id, name, harness, permission_level, state, start_id, run_id,
    active_turn, last_turn, holds_folder, last_item_number, thread_revision, state_thread_revision)
VALUES ($1, $2, $3, 'Lead', 'claude', 3, 'idle', $4, $5, NULL, 1, true, 1, 1, 1)`, f.agent, f.project, f.agentMachine, f.start, newID(t))
		return err
	})
	return f
}

func newID(t *testing.T) string {
	t.Helper()
	id, err := store.NewID()
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func (f *fixture) write(t *testing.T, write func(context.Context, *store.Tx) error) {
	t.Helper()
	if err := f.store.Write(t.Context(), write); err != nil {
		var failure *store.Error
		if errors.As(err, &failure) {
			t.Fatalf("The write failed: %v (state %s, constraint %q)", err, failure.SQLState, failure.Constraint)
		}
		t.Fatalf("The write failed: %v", err)
	}
}

// addMachine stores an approved machine. A runner has the role "Tests" with the tool go.
func (f *fixture) addMachine(t *testing.T, name, system, arch string, runner bool) string {
	t.Helper()
	id := newID(t)
	facts, err := proto.Marshal(&linkv1.Facts{Os: system, Arch: &arch, Cores: 8, MemoryBytes: 16 << 30})
	if err != nil {
		t.Fatal(err)
	}
	version := "go1.23.1"
	tools, err := proto.Marshal(&linkv1.TestToolsFound{Tools: []*linkv1.TestTool{{Name: "go", Version: &version}}})
	if err != nil {
		t.Fatal(err)
	}
	f.keys++
	key := make([]byte, 32)
	key[0], key[1] = byte(f.keys), byte(len(name))
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `
INSERT INTO machines (id, public_key, host_name, name, approval, state_revision, token_id, facts, harnesses_scanned,
    runs_agents, runs_tests, test_slots, test_tools, test_memory_cap)
VALUES ($1, $2, $3, $3, 'approved', 1, $4, $5, true, NOT $6, $6, CASE WHEN $6 THEN 1 ELSE 0 END,
    CASE WHEN $6 THEN $7::bytea END, CASE WHEN $6 THEN true END)`, id, key, name, "token-"+id, facts, runner, tools)
		return err
	})
	return id
}

func (f *fixture) header(tree string, data []byte) *linkv1.TestSourceHeader {
	sum := sha256.Sum256(data)
	return &linkv1.TestSourceHeader{
		Owner:  &linkv1.TestSourceHeader_Agent{Agent: &linkv1.AgentStartRef{AgentId: f.agent, StartId: f.start}},
		TreeId: tree, SizeBytes: uint64(len(data)), Sha256: sum[:],
	}
}

// upload stores a source through the link's call, in pieces of 32 KiB.
func (f *fixture) upload(t *testing.T, header *linkv1.TestSourceHeader, data []byte) (bool, error) {
	t.Helper()
	rest := data
	return f.part.StoreTestSource(t.Context(), f.agentMachine, header, func() ([]byte, bool, error) {
		if len(rest) == 0 {
			return nil, false, nil
		}
		piece := rest[:min(len(rest), link.TestSourceChunkLimit)]
		rest = rest[len(piece):]
		return piece, true, nil
	})
}

// runTests calls run_tests as the agent, in a write of the agent's machine. As the link does, it
// keeps a refusal and a part's RPC error across the write.
func (f *fixture) runTests(t *testing.T, source *linkv1.TestSource) (*linkv1.RunTestsResult, error) {
	t.Helper()
	var result *linkv1.RunTestsResult
	var kept error
	err := f.store.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		var err error
		result, err = f.part.RunTests(ctx, tx, f.agentMachine, f.agent, f.start, &linkv1.RunTestsRequest{Source: source})
		var refusal *Refusal
		var rpc *connect.Error
		if errors.As(err, &refusal) {
			// A refusal is a reply, and its write commits.
			kept = err
			return nil
		}
		if errors.As(err, &rpc) {
			kept = err
		}
		return err
	})
	if kept != nil {
		return nil, kept
	}
	return result, err
}

func request[T any](f *fixture, msg *T) *connect.Request[T] {
	f.keys++
	req := connect.NewRequest(msg)
	req.Header().Set(store.RequestKeyHeader, fmt.Sprintf("key-%d", f.keys))
	return req
}

func (f *fixture) report(t *testing.T, machineID string, apply func(context.Context, *store.Tx, string, *linkv1.Event) error, event *linkv1.Event) {
	t.Helper()
	f.write(t, func(ctx context.Context, tx *store.Tx) error { return apply(ctx, tx, machineID, event) })
}

func (f *fixture) run(t *testing.T, id string) *lgtmv1.TestRun {
	t.Helper()
	reply, err := f.part.GetTestRun(t.Context(), connect.NewRequest(&lgtmv1.GetTestRunRequest{RunId: id}))
	if err != nil {
		t.Fatalf("GetTestRun failed: %v", err)
	}
	return reply.Msg.GetRun()
}

const goDefinition = `{"suites":[{"key":"unit","kind":"go","needs":{"tools":["go>=1.22"]}},
{"key":"mac","kind":"go","os":["macos"]}]}`

// TestRunToNotice proves the path of a run: without an approved definition the file becomes a
// proposal and run_tests is refused; after approval a leg with no fitting runner ends as "No
// machine fits" with its need, the other leg is listed and run as one part on the lister, and the
// run's end reaches the agent.
func TestRunToNotice(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "testruns_flow")
	runnerID := f.addMachine(t, "runner", "Linux", "amd64", true)
	data := []byte(strings.Repeat("source", 1000))
	tree := strings.Repeat("a", 40)
	if _, err := f.upload(t, f.header(tree, data), data); err != nil {
		t.Fatalf("Storing the source failed: %v", err)
	}
	definition := goDefinition
	source := &linkv1.TestSource{TreeId: tree, Definition: &definition}

	_, err := f.runTests(t, source)
	var refusal *Refusal
	if !errors.As(err, &refusal) || refusal.Kind != linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_NO_TEST_DEFINITION {
		t.Fatalf("run_tests without a definition returned %v, want the refusal NO_TEST_DEFINITION.", err)
	}
	settings, err := f.part.GetTestSettings(t.Context(), connect.NewRequest(&lgtmv1.GetTestSettingsRequest{RepositoryId: f.repository}))
	if err != nil || len(settings.Msg.GetProposals()) != 1 {
		t.Fatalf("The settings are %v, %v, want one proposal.", settings, err)
	}
	proposal := settings.Msg.GetProposals()[0]
	awaitingFile(t, f, source)
	req := request(f, &lgtmv1.DecideTestProposalRequest{ProposalId: proposal.GetId(), Approve: true})
	for range 2 {
		if _, err := f.part.DecideTestProposal(t.Context(), req); err != nil {
			t.Fatalf("Approving the proposal failed: %v", err)
		}
	}
	if len(f.notices) != 1 || !strings.Contains(f.notices[0], "approved") {
		t.Fatal(f.notices)
	}
	f.notices = nil

	result, err := f.runTests(t, source)
	if err != nil {
		t.Fatalf("run_tests failed: %v", err)
	}
	if len(result.GetLegs()) != 2 || result.GetLegs()[0].GetState() != "waiting" || result.GetLegs()[1].GetState() != "no_machine_fits" {
		t.Fatalf("The legs are %v, want unit waiting and mac without a machine.", result.GetLegs())
	}
	run := f.run(t, result.GetRunId())
	if unmet := run.GetLegs()[1].GetUnmet(); len(unmet) != 1 || unmet[0].GetKind() != lgtmv1.TestNeedKind_TEST_NEED_KIND_OS {
		t.Fatalf("The mac leg's needs are %v.", unmet)
	}

	if err := f.part.pass(t.Context()); err != nil {
		t.Fatal(err)
	}
	if queued := f.commands.take(f.agentMachine); len(queued) != 0 {
		t.Fatalf("A machine without the role Tests got %v.", queued)
	}
	list := f.commands.take(runnerID)
	if len(list) != 1 || list[0].GetListTests() == nil {
		t.Fatalf("The runner got %v, want one ListTests.", list)
	}
	listJob := list[0].GetListTests().GetJobId()

	// The runner fetches the source that its job names.
	var fetched []byte
	if err := f.part.SendTestSource(t.Context(), runnerID, listJob, tree, func(part *linkv1.GetTestSourceResponse) error {
		fetched = append(fetched, part.GetData()...)
		return nil
	}); err != nil || string(fetched) != string(data) {
		t.Fatalf("Fetching the source returned %d bytes and %v.", len(fetched), err)
	}
	if err := f.part.SendTestSource(t.Context(), f.agentMachine, listJob, tree, func(*linkv1.GetTestSourceResponse) error { return nil }); connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Fatalf("Another machine fetched the source: %v.", err)
	}

	f.report(t, runnerID, f.part.testsListed, &linkv1.Event{Report: &linkv1.Event_TestsListed{TestsListed: &linkv1.TestsListed{
		JobId: listJob, Page: 0, Pages: 1, ItemCount: 2, Items: []string{"pkg/TestA", "pkg/TestB"},
	}}})
	if err := f.part.pass(t.Context()); err != nil {
		t.Fatal(err)
	}
	parts := f.commands.take(runnerID)
	if len(parts) != 1 || parts[0].GetRunTestPart() == nil || len(parts[0].GetRunTestPart().GetItems()) != 2 ||
		parts[0].GetRunTestPart().GetListJobId() != listJob {
		t.Fatalf("The runner got %v, want one part with both items for its own list.", parts)
	}
	partJob := parts[0].GetRunTestPart().GetJobId()
	output := "--- FAIL: TestB"
	f.report(t, runnerID, f.part.testResults, &linkv1.Event{Report: &linkv1.Event_TestResults{TestResults: &linkv1.TestResults{
		JobId: partJob, Results: []*linkv1.TestItemResult{
			{Item: "pkg/TestA", Outcome: linkv1.TestItemOutcome_TEST_ITEM_OUTCOME_PASSED, DurationMilliseconds: 30},
			{Item: "pkg/TestB", Outcome: linkv1.TestItemOutcome_TEST_ITEM_OUTCOME_FAILED, DurationMilliseconds: 40, Output: &output},
		},
	}}})
	f.report(t, runnerID, f.part.testPartEnded, &linkv1.Event{Report: &linkv1.Event_TestPartEnded{TestPartEnded: &linkv1.TestPartEnded{
		JobId: partJob, ResultCount: 2, WallMilliseconds: 90,
	}}})

	run = f.run(t, result.GetRunId())
	if run.GetState() != lgtmv1.TestRunState_TEST_RUN_STATE_FAILED || run.GetItemsFailed() != 1 || run.GetLegs()[0].GetState() != lgtmv1.TestLegState_TEST_LEG_STATE_FAILED {
		t.Fatalf("The run is %v with legs %v, want failed.", run.GetState(), run.GetLegs())
	}
	if err := f.part.pass(t.Context()); err != nil {
		t.Fatal(err)
	}
	if len(f.notices) != 1 || !strings.Contains(f.notices[0], "failed") || !strings.Contains(f.notices[0], "pkg/TestB") {
		t.Fatalf("The agent heard %q.", f.notices)
	}
	if err := f.part.pass(t.Context()); err != nil || len(f.notices) != 1 {
		t.Fatalf("The notice was sent %d times (%v).", len(f.notices), err)
	}
}

// TestChecksBeforeFullRuns proves rule 40: a queued job of a check goes before a queued job of a
// full run, even when the full run is older.
func TestChecksBeforeFullRuns(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "testruns_order")
	runnerID := f.addMachine(t, "runner", "Linux", "amd64", true)
	data := []byte("source")
	tree := strings.Repeat("b", 40)
	if _, err := f.upload(t, f.header(tree, data), data); err != nil {
		t.Fatal(err)
	}
	definition := `{"suites":[{"key":"unit","kind":"go"}]}`
	sum := sha256.Sum256([]byte(definition))
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO test_definitions (repository_id, definition, sha256) VALUES ($1, $2, $3)`, f.repository, definition, sum[:])
		return err
	})
	// An older full run of the owner, made as sprint 2 will make it.
	fullID := newID(t)
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, `
INSERT INTO test_runs (id, repository_id, class, scope, tree_id, with_changes, source_bytes, source_sha256, definition,
    definition_sha256, definition_differs, state, created_at)
VALUES ($1, $2, 'full', 2, $3, false, 6, $4, $5, $6, false, 'queued', clock_timestamp() - interval '1 minute')`,
			fullID, f.repository, tree, sum[:], definition, sum[:]); err != nil {
			return err
		}
		_, err := f.part.makeLegs(ctx, tx, fullID, f.repository, []Suite{{Key: "unit", Kind: "go", OS: []string{"linux"}}}, nil)
		return err
	})
	check, err := f.runTests(t, &linkv1.TestSource{TreeId: tree})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.part.pass(t.Context()); err != nil {
		t.Fatal(err)
	}
	sent := f.commands.take(runnerID)
	if len(sent) != 1 || sent[0].GetListTests().GetRunId() != check.GetRunId() {
		t.Fatalf("The runner got %v first, want the check %s.", sent, check.GetRunId())
	}
}

// Tool calls run inside a savepoint. The agent must see a refusal while the
// owner gets one proposal, even if a later call submits the same tree again.
func TestFirstToolSubmissionKeepsProposal(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "testruns_first_submission")
	tree := strings.Repeat("b", 40)
	data := []byte("source")
	if _, err := f.upload(t, f.header(tree, data), data); err != nil {
		t.Fatal(err)
	}
	definition := goDefinition
	req := &linkv1.CallToolRequest{AgentId: f.agent, StartId: f.start, Tool: &linkv1.CallToolRequest_RunTests{
		RunTests: &linkv1.RunTestsRequest{Source: &linkv1.TestSource{TreeId: tree, Definition: &definition}},
	}}
	for range 2 {
		f.write(t, func(ctx context.Context, tx *store.Tx) error {
			return tx.Savepoint(ctx, func(child *store.Tx) error {
				reply, err := f.part.CallTool(ctx, child, f.agentMachine, req)
				if err != nil {
					return err
				}
				if reply.GetRefusal().GetKind() != linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_NO_TEST_DEFINITION {
					return errors.New("the test tool did not refuse the unapproved definition")
				}
				return nil
			})
		})
	}
	settings, err := f.part.GetTestSettings(t.Context(), connect.NewRequest(&lgtmv1.GetTestSettingsRequest{RepositoryId: f.repository}))
	if err != nil {
		t.Fatal(err)
	}
	proposals := settings.Msg.GetProposals()
	if len(proposals) != 1 || proposals[0].GetDefinition() != definition || settings.Msg.GetDefinition() != "" {
		t.Fatal("the first tool submissions must leave one proposal awaiting approval")
	}
}

// The settings name what no approved machine fits before a run is asked for. A machine that joins
// clears it.
func TestSettingsShowPendingMachines(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "testruns_pending")
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO test_definitions (repository_id, definition, sha256) VALUES ($1, $2, sha256(convert_to($2, 'UTF8')))`,
			f.repository, goDefinition)
		return err
	})
	check := func(want string) {
		t.Helper()
		settings, err := f.part.GetTestSettings(t.Context(), connect.NewRequest(&lgtmv1.GetTestSettingsRequest{RepositoryId: f.repository}))
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, p := range settings.Msg.GetPending() {
			got = append(got, p.GetSuiteKey()+" on "+p.GetOs()+" needs "+p.GetNeeds()[0].GetValue())
		}
		if strings.Join(got, ", ") != want {
			t.Fatalf("The pending parts are %q, want %q.", strings.Join(got, ", "), want)
		}
	}
	check("unit on linux needs linux, mac on macos needs macos")
	f.addMachine(t, "runner", "Linux", "amd64", true)
	check("mac on macos needs macos")
}
