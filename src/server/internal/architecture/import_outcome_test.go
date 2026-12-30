package architecture

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"google.golang.org/protobuf/proto"
)

// TestAnImportIsJudgedByTheGraphOfItsOwnJob checks the end of an import's analysis on SQLite and
// PostgreSQL. The import's job is judged by the graph that this job saved, never by the newest graph
// of the repository: a complete graph of the job maps the import although a later manual analysis
// left a partial graph, and a partial graph of the job leaves the import partial although a later
// manual analysis is complete. A partial graph reports its own sentence, and a folder map, a scan
// without an agent and a graph of another revision or of a dirty checkout never map the import.
func TestAnImportIsJudgedByTheGraphOfItsOwnJob(t *testing.T) {
	t.Parallel()
	t.Run("sqlite", func(t *testing.T) {
		t.Parallel()
		importIsJudgedByTheGraphOfItsOwnJob(t, newFixture(t))
	})
	t.Run("postgres", func(t *testing.T) {
		t.Parallel()
		importIsJudgedByTheGraphOfItsOwnJob(t, newPostgresFixture(t))
	})
}

func importIsJudgedByTheGraphOfItsOwnJob(t *testing.T, f *fixture) {
	const head = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	complete := lgtmv1.ArchitectureAnalysis_ARCHITECTURE_ANALYSIS_COMPLETE
	partial := lgtmv1.ArchitectureAnalysis_ARCHITECTURE_ANALYSIS_PARTIAL
	seq := int64(0)
	// saved writes a succeeded job and the graph that it saved, and returns the job's identifier.
	saved := func(mutate func(*graphRow)) string {
		t.Helper()
		seq++
		jobID, graphID := newID(t), newID(t)
		info := &lgtmv1.ArchitectureGraphInfo{Revision: head, AgentReviewed: true}
		g := graphRow{
			id: graphID, repositoryID: f.repo, seq: seq, jobID: jobID, revision: head, fingerprint: "fp", createdAt: time.Now().UTC(),
			agentReviewed: true, folderID: f.folder, machineID: f.machine, hasPlan: true, hasScan: true, analysis: complete,
		}
		if mutate != nil {
			mutate(&g)
		}
		if g.info == nil {
			info.Revision = g.revision
			g.info, _ = proto.Marshal(info)
		}
		plan, scan := []byte("plan"), []byte("scan")
		if !g.hasPlan {
			plan = nil
		}
		if !g.hasScan {
			scan = nil
		}
		now := time.Now().UTC()
		f.write(func(ctx context.Context, tx *store.Tx) error {
			if err := insertJob(ctx, tx, jobRow{
				id: jobID, repositoryID: f.repo, state: lgtmv1.ArchitectureJobState_ARCHITECTURE_JOB_STATE_SUCCEEDED,
				stage: lgtmv1.ArchitectureJobStage_ARCHITECTURE_JOB_STAGE_SCANNING, folderID: f.folder, machineID: f.machine,
				useAgent: g.agentReviewed, startedAt: now, updatedAt: now, graphID: graphID, revision: g.revision,
			}); err != nil {
				return err
			}
			return insertGraph(ctx, tx, g, plan, scan)
		})
		return jobID
	}
	outcome := func(jobID string) (string, string) {
		t.Helper()
		var state, detail string
		f.write(func(ctx context.Context, tx *store.Tx) error {
			var err error
			state, detail, err = importJobOutcome(ctx, tx, jobID, head)
			return err
		})
		return state, detail
	}

	// The import's job saved a complete graph, and a manual analysis then saved a partial one.
	importJob := saved(nil)
	saved(func(g *graphRow) {
		g.analysis, g.incompleteSentence = partial, "The manual run described 3 of 9 files."
	})
	if state, detail := outcome(importJob); state != "mapped" {
		t.Errorf("A complete graph of the import's job was judged %s (%s) after a later partial manual graph.", state, detail)
	}

	// The import's job saved a partial graph with good boundaries, and a manual analysis then
	// saved a complete one. The import stays partial and says what the agent left undone.
	importJob = saved(func(g *graphRow) {
		g.analysis, g.incompleteSentence = partial, "The agent described 250 of 450 files and routes."
	})
	saved(nil)
	if state, detail := outcome(importJob); state != "partial" || detail != "The agent described 250 of 450 files and routes." {
		t.Errorf("A partial graph of the import's job was judged %s (%q) after a later complete manual graph.", state, detail)
	}

	for name, c := range map[string]struct {
		mutate func(*graphRow)
		says   string
	}{
		"folder map": {func(g *graphRow) {
			g.agentReviewed, g.hasPlan = false, false
			g.analysis, g.incompleteSentence = lgtmv1.ArchitectureAnalysis_ARCHITECTURE_ANALYSIS_FOLDERS, "The agent gave no boundaries."
		}, "The agent gave no boundaries."},
		"scan only": {func(g *graphRow) {
			g.agentReviewed, g.hasPlan, g.analysis = false, false, lgtmv1.ArchitectureAnalysis_ARCHITECTURE_ANALYSIS_SCAN_ONLY
		}, "No reviewed boundaries"},
		"another revision": {func(g *graphRow) { g.revision = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb" }, "another revision"},
		"dirty checkout": {func(g *graphRow) {
			g.info, _ = proto.Marshal(&lgtmv1.ArchitectureGraphInfo{Revision: head, AgentReviewed: true, Dirty: true})
		}, "uncommitted changes"},
		"partial without a sentence": {func(g *graphRow) { g.analysis = partial }, "not complete"},
	} {
		if state, detail := outcome(saved(c.mutate)); state != "partial" || !strings.Contains(detail, c.says) {
			t.Errorf("%s: the import was judged %s (%q), want partial saying %q.", name, state, detail, c.says)
		}
	}

	// A job that saved no graph, or whose graph is gone, leaves the import partial.
	f.write(func(ctx context.Context, tx *store.Tx) error {
		return insertJob(ctx, tx, jobRow{id: "no-graph", repositoryID: f.repo, state: lgtmv1.ArchitectureJobState_ARCHITECTURE_JOB_STATE_SUCCEEDED,
			stage: lgtmv1.ArchitectureJobStage_ARCHITECTURE_JOB_STAGE_SCANNING, folderID: f.folder, machineID: f.machine,
			startedAt: time.Now().UTC(), updatedAt: time.Now().UTC()})
	})
	if state, _ := outcome("no-graph"); state != "partial" {
		t.Errorf("A job without a graph was judged %s.", state)
	}
}

// TestABlueprintNeverCountsAsTheMapOfAnImport checks on SQLite and PostgreSQL that a planned
// blueprint never satisfies an import. A repository with only a blueprint has no newest graph, so an
// import cannot reuse it. A succeeded blueprint job saved no graph, so an import that waited on it
// stays partial. Beside a scanned graph, the newest graph is still the scanned one.
func TestABlueprintNeverCountsAsTheMapOfAnImport(t *testing.T) {
	t.Parallel()
	t.Run("sqlite", func(t *testing.T) {
		t.Parallel()
		blueprintNeverCountsAsTheMapOfAnImport(t, newFixture(t))
	})
	t.Run("postgres", func(t *testing.T) {
		t.Parallel()
		blueprintNeverCountsAsTheMapOfAnImport(t, newPostgresFixture(t))
	})
}

func blueprintNeverCountsAsTheMapOfAnImport(t *testing.T, f *fixture) {
	const head = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	now := time.Now().UTC()
	jobID := newID(t)
	f.write(func(ctx context.Context, tx *store.Tx) error {
		if err := insertJob(ctx, tx, jobRow{
			id: jobID, repositoryID: f.repo, state: lgtmv1.ArchitectureJobState_ARCHITECTURE_JOB_STATE_SUCCEEDED,
			stage: lgtmv1.ArchitectureJobStage_ARCHITECTURE_JOB_STAGE_PLANNING, folderID: f.folder, machineID: f.machine,
			useAgent: true, blueprint: true, startedAt: now, updatedAt: now, revision: head,
		}); err != nil {
			return err
		}
		return insertBlueprint(ctx, tx, &blueprintRow{id: newID(t), repositoryID: f.repo, jobID: jobID, createdAt: now,
			specification: "# Corner bakery\n## Shop website\n", plan: []byte("plan")})
	})
	newest := func() (graphRow, bool) {
		t.Helper()
		var g graphRow
		var exists bool
		f.write(func(ctx context.Context, tx *store.Tx) error {
			var err error
			g, exists, err = newestGraph(ctx, tx, f.repo)
			return err
		})
		return g, exists
	}
	if g, exists := newest(); exists {
		t.Fatalf("A repository with only a blueprint has a newest graph %s, which an import could reuse.", g.id)
	}
	var state, detail string
	f.write(func(ctx context.Context, tx *store.Tx) error {
		var err error
		state, detail, err = importJobOutcome(ctx, tx, jobID, head)
		return err
	})
	if state != "partial" {
		t.Errorf("An import that waited on a blueprint job was judged %s (%q), want partial.", state, detail)
	}

	scanned := newID(t)
	info, _ := proto.Marshal(&lgtmv1.ArchitectureGraphInfo{Revision: head, AgentReviewed: true})
	f.write(func(ctx context.Context, tx *store.Tx) error {
		return insertGraph(ctx, tx, graphRow{id: scanned, repositoryID: f.repo, seq: 1, jobID: newID(t), revision: head, fingerprint: "fp",
			createdAt: now, agentReviewed: true, folderID: f.folder, machineID: f.machine, info: info,
			analysis: lgtmv1.ArchitectureAnalysis_ARCHITECTURE_ANALYSIS_COMPLETE}, []byte("plan"), []byte("scan"))
	})
	if g, exists := newest(); !exists || g.id != scanned {
		t.Errorf("Beside a blueprint, the newest graph is %q (exists %v), want the scanned graph %s.", g.id, exists, scanned)
	}
}

// addImport saves an import in Define whose Architecture part has a state and a job. The parts of the
// agents and of the board own two of the tables. An import reads only these columns of them.
func (f *fixture) addImport(state string, job jobRow) (project string) {
	f.t.Helper()
	project = newID(f.t)
	lead := newID(f.t)
	f.write(func(ctx context.Context, tx *store.Tx) error {
		for _, step := range []struct {
			sql  string
			args []any
		}{
			{`CREATE TABLE IF NOT EXISTS agents (id text PRIMARY KEY, worktree_path text, state text)`, nil},
			{`CREATE TABLE IF NOT EXISTS project_stages (project_id text PRIMARY KEY, phase_id text)`, nil},
			{`INSERT INTO agents VALUES ($1, '/work/import', 'starting')`, []any{lead}},
			{`INSERT INTO project_stages VALUES ($1, 'define')`, []any{project}},
			{`INSERT INTO projects (id, repository_id, folder_id, machine_id, lead_agent_id, name, goal, kind, merge_target, branch)
 VALUES ($1, $2, $3, $4, $5, 'Import', 'goal', 'import', 'main', 'import')`, []any{project, f.repo, f.folder, f.machine, lead}},
			{`UPDATE projects SET import_start_commit = $2, import_status = 1 WHERE id = $1`, []any{project, job.revision}},
			{`INSERT INTO import_discovery (project_id, part, state, job_id) VALUES ($1, 'architecture', $2, $3)`, []any{project, state, job.id}},
		} {
			if _, err := tx.Exec(ctx, step.sql, step.args...); err != nil {
				return err
			}
		}
		return nil
	})
	return project
}

// importPart reads the Architecture part of an import.
func (f *fixture) importPart(project string) (state, job, screens string) {
	f.t.Helper()
	f.write(func(ctx context.Context, tx *store.Tx) error {
		return tx.QueryRow(ctx, `SELECT state, job_id, screen_paths FROM import_discovery WHERE project_id = $1 AND part = 'architecture'`, project).Scan(&state, &job, &screens)
	})
	return state, job, screens
}

// withImports restarts the service with the part of the imports.
func (f *fixture) withImports() {
	f.stop()
	f.importModels = stubImportModels{}
	f.restart()
}

// TestARetryCompletesTheMapOfAnImport checks on SQLite and PostgreSQL that an import whose agent could
// not start takes the map of a retry. An analysis that is no retry stays apart from the import.
func TestARetryCompletesTheMapOfAnImport(t *testing.T) {
	t.Parallel()
	onBothStores(t, func(t *testing.T, f *fixture) {
		f.withImports()
		retryCompletesTheMapOfAnImport(t, f, "partial")
	})
}

// TestAQuickRetryReachesTheImport checks a retry that comes before the import has read the end of its
// first job. The import must wait for the retry, and must not keep the first failure.
func TestAQuickRetryReachesTheImport(t *testing.T) {
	t.Parallel()
	onBothStores(t, func(t *testing.T, f *fixture) {
		// The service reads the imports once at its start and then not again in this test.
		f.limits.Tick = time.Hour
		f.withImports()
		retryCompletesTheMapOfAnImport(t, f, "working")
	})
}

func retryCompletesTheMapOfAnImport(t *testing.T, f *fixture, before string) {
	f.chats.startErr = store.NewDomainError("The account has no session.")
	failed := f.ended(f.startJob(true, false).GetId())
	project := f.addImport(before, failed)
	f.chats.mu.Lock()
	f.chats.startErr = nil
	f.chats.mu.Unlock()
	reply, err := f.retry()
	if err != nil {
		t.Fatal(err)
	}
	id := reply.GetJob().GetId()
	if state, job, _ := f.importPart(project); state != "working" || job != id || f.job(id).checkoutPath != "/work/import" {
		t.Fatalf("The import is %s with the job %s, and the retry %s reads %s.", state, job, id, f.job(id).checkoutPath)
	}
	f.planning(id)
	if result := f.submit(f.agentNow(), goodPlan()); !result.GetAccepted() {
		t.Fatalf("The plan was refused: %v", result)
	}
	f.ended(id)
	f.reconciled()
	if state, job, _ := f.importPart(project); state != "mapped" || job != id {
		t.Fatalf("The import is %s with the job %s after the retry %s.", state, job, id)
	}
	// The map is settled, so a later analysis does not take it back.
	f.idle()
	later := f.startJob(true, false)
	if state, job, _ := f.importPart(project); state != "mapped" || job != id {
		t.Fatalf("A later analysis %s left the import %s with the job %s.", later.GetId(), state, job)
	}
}

// reconciled lets the service read the imports once.
func (f *fixture) reconciled() {
	f.t.Helper()
	if err := f.svc.reconcileImports(f.t.Context()); err != nil {
		f.t.Fatal(err)
	}
}

// TestARetryOfTheDescriptionsKeepsTheScanOfAnImport checks a map whose first job was cancelled while
// it described the parts. The retry finishes the graph of the first job. The import must find that
// graph's scan, because its screens guard the original pages.
func TestARetryOfTheDescriptionsKeepsTheScanOfAnImport(t *testing.T) {
	t.Parallel()
	onBothStores(t, retryOfTheDescriptionsKeepsTheScan)
}

func retryOfTheDescriptionsKeepsTheScan(t *testing.T, f *fixture) {
	f.withImports()
	scan, paths := largeScan(3)
	f.engine.mu.Lock()
	f.engine.described = paths
	f.engine.mu.Unlock()
	scan.Screens = []*linkv1.ArchitectureScanScreen{{Path: paths[0]}}
	f.hub.set(func(h *fakeHub) { h.next = scan })
	first := f.startJob(true, false).GetId()
	f.planning(first)
	if result := f.submit(f.agentNow(), goodPlan()); !result.GetAccepted() {
		t.Fatalf("The plan was refused: %v", result)
	}
	f.until("the job describes", func() bool { return f.job(first).describing() })
	f.cancel(first)
	cancelled := f.ended(first)
	project := f.addImport("interrupted", cancelled)
	reply, err := f.retry()
	if err != nil {
		t.Fatal(err)
	}
	id := reply.GetJob().GetId()
	if state, job, _ := f.importPart(project); state != "working" || job != id {
		t.Fatalf("The import is %s with the job %s.", state, job)
	}
	f.until("the agent is reached", func() bool { return f.job(id).describingStartedAt != nil })
	f.describe(f.agentNow(), batch(paths)...)
	f.turnEnds(f.agentNow(), f.machine)
	if ended := f.ended(id); ended.graphID != cancelled.graphID {
		t.Fatalf("The retry saved the graph %s and not %s.", ended.graphID, cancelled.graphID)
	}
	f.reconciled()
	if state, job, screens := f.importPart(project); state != "mapped" || job != first || !strings.Contains(screens, paths[0]) {
		t.Fatalf("The import is %s with the job %s and the screens %s.", state, job, screens)
	}
	// A map without its scan guards no page, so it never completes an import.
	f.write(func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, `UPDATE import_discovery SET state = 'working', job_id = $2 WHERE project_id = $1`, project, id); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `UPDATE architecture_graphs SET scan = NULL WHERE id = $1`, cancelled.graphID)
		return err
	})
	f.reconciled()
	if state, _, _ := f.importPart(project); state != "partial" {
		t.Fatalf("A map without its scan is %s.", state)
	}
}

// decide sends the owner's decision about one part of the discovery of an import.
func (f *fixture) decide(project, part string, decision lgtmv1.ImportDiscoveryDecision) error {
	return f.decideAttempt(project, part, decision, "")
}

func (f *fixture) decideAttempt(project, part string, decision lgtmv1.ImportDiscoveryDecision, attempt string) error {
	_, err := f.svc.DecideImportDiscovery(f.t.Context(), connect.NewRequest(&lgtmv1.DecideImportDiscoveryRequest{ProjectId: project, Part: part, Decision: decision, Attempt: attempt}))
	return err
}

// importNotices keeps what the lead of an import hears.
type importNotices struct{ told []string }

func (n *importNotices) ArchitectureReady(context.Context, *store.Tx, string) error {
	n.told = append(n.told, "map")
	return nil
}

func (n *importNotices) DiscoveryDecided(_ context.Context, _ *store.Tx, _, part string, retry bool) error {
	n.told = append(n.told, fmt.Sprintf("%s retry=%t", part, retry))
	return nil
}

// plannedModels chooses one account for the map of an import, or refuses.
type plannedModels struct {
	machine string
	refuse  error
}

func (m *plannedModels) ImportArchitecture(context.Context, *store.Tx, string, string) (*lgtmv1.ModelResolution, error) {
	if m.refuse != nil {
		return nil, m.refuse
	}
	return &lgtmv1.ModelResolution{Selection: &lgtmv1.ModelSelection{Harness: "claude", ModelId: "opus", EffortId: "high"},
		Placement: &lgtmv1.ModelPlacement{MachineId: m.machine, SignInId: "account"}}, nil
}

const (
	tryAgain = lgtmv1.ImportDiscoveryDecision_IMPORT_DISCOVERY_DECISION_RETRY
	goOn     = lgtmv1.ImportDiscoveryDecision_IMPORT_DISCOVERY_DECISION_GO_ON
)

// TestTheOwnerDecidesAboutAPartWithoutAResult checks on SQLite and PostgreSQL that every ended part of
// an import's discovery can be tried again, that the owner can go on without it, and that a part with a
// result refuses both.
func TestTheOwnerDecidesAboutAPartWithoutAResult(t *testing.T) {
	t.Parallel()
	onBothStores(t, ownerDecidesAboutAPart)
}

func ownerDecidesAboutAPart(t *testing.T, f *fixture) {
	f.stop()
	models, notices := &plannedModels{machine: f.machine}, new(importNotices)
	f.importModels = models
	f.limits.Tick = time.Hour
	f.restart()
	f.svc.importNotices = notices
	const mapped = "architecture"
	project := f.addImport("failed", jobRow{revision: "rev1"})
	write := func(steps ...[]any) {
		t.Helper()
		f.write(func(ctx context.Context, tx *store.Tx) error {
			for _, step := range steps {
				if _, err := tx.Exec(ctx, step[0].(string), append([]any{project}, step[1:]...)...); err != nil {
					return err
				}
			}
			return nil
		})
	}
	write([]any{"INSERT INTO import_discovery(project_id,part,state) VALUES($1,'tests','pending')"})
	set := func(part, state, phase, lead string) {
		t.Helper()
		notices.told = nil
		write([]any{"UPDATE import_discovery SET state=$2,detail='The reason.',job_id='',waived=false WHERE project_id=$1 AND part=$3", state, part},
			[]any{"UPDATE project_stages SET phase_id=$2 WHERE project_id=$1", phase},
			[]any{"UPDATE agents SET state=$2 WHERE id=(SELECT lead_agent_id FROM projects WHERE id=$1)", lead})
	}
	read := func(part string) (state, detail string, waived bool) {
		f.write(func(ctx context.Context, tx *store.Tx) error {
			return tx.QueryRow(ctx, "SELECT state,detail,waived FROM import_discovery WHERE project_id=$1 AND part=$2", project, part).Scan(&state, &detail, &waived)
		})
		return state, detail, waived
	}
	stopJob := func() {
		t.Helper()
		_, job, _ := f.importPart(project)
		f.cancel(job)
		f.idle()
	}
	// A retry of the map starts for each ended state, although no scan was kept, and also when the lead is stopped.
	for _, state := range []string{"failed", "interrupted", "blocked", "partial"} {
		set(mapped, state, "define", "stopped")
		if err := f.decide(project, mapped, tryAgain); err != nil {
			t.Fatalf("The retry of a map that is %s got %v.", state, err)
		}
		now, job, _ := f.importPart(project)
		if _, detail, _ := read(mapped); now != "working" || detail != "" || f.job(job).checkoutPath != "/work/import" {
			t.Fatalf("The map that was %s is %s with the job %s.", state, now, job)
		}
		// A second click starts nothing.
		if err := f.decide(project, mapped, tryAgain); err != nil {
			t.Fatal(err)
		}
		if _, again, _ := f.importPart(project); again != job {
			t.Fatal("A second click started another analysis.")
		}
		stopJob()
	}
	// After Define the worktree holds the import's own commits, so the map reads the watched checkout.
	set(mapped, "failed", "import", "idle")
	if err := f.decide(project, mapped, tryAgain); err != nil {
		t.Fatal(err)
	}
	if now, job, _ := f.importPart(project); now != "working" || f.job(job).checkoutPath == "/work/import" {
		t.Fatalf("The later map is %s on %s.", now, f.job(job).checkoutPath)
	}
	stopJob()
	// The lead starts every explorer, so a retry of one goes to the lead.
	for _, state := range []string{"failed", "interrupted", "blocked"} {
		set("tests", state, "define", "idle")
		if err := f.decide(project, "tests", tryAgain); err != nil {
			t.Fatal(err)
		}
		if now, detail, _ := read("tests"); now != "pending" || detail != "" || !slices.Equal(notices.told, []string{"tests retry=true"}) {
			t.Fatalf("The explorer that was %s is %s, says %q and the lead heard %q.", state, now, detail, notices.told)
		}
	}
	// A retry replaces the owner's decision to go on without this result.
	for _, part := range []string{mapped, "tests"} {
		set(part, "blocked", "define", "idle")
		if err := f.decide(project, part, goOn); err != nil {
			t.Fatal(err)
		}
		if err := f.decide(project, part, tryAgain); err != nil {
			t.Fatal(err)
		}
		var state, revision string
		var waived bool
		f.write(func(ctx context.Context, tx *store.Tx) error {
			return tx.QueryRow(ctx, "SELECT state,waived,waived_commit FROM import_discovery WHERE project_id=$1 AND part=$2", project, part).Scan(&state, &waived, &revision)
		})
		want := "pending"
		if part == mapped {
			want = "working"
		}
		if state != want || waived || revision != "" {
			t.Errorf("The retry of %s is %s with waived=%t and waived_commit=%q.", part, state, waived, revision)
		}
		if part == mapped {
			stopJob()
		}
	}
	// A refused retry preserves the reason and the owner's earlier waiver.
	set(mapped, "failed", "define", "idle")
	if err := f.decide(project, mapped, goOn); err != nil {
		t.Fatal(err)
	}
	f.hub.set(func(h *fakeHub) { h.offline[f.machine] = true })
	if err := f.decide(project, mapped, tryAgain); code(err) != connect.CodeUnavailable {
		t.Fatalf("A retry without the machine got %v.", err)
	}
	if now, detail, waived := read(mapped); now != "failed" || detail != "The reason." || !waived {
		t.Fatalf("The map is %s and says %q with waived=%t.", now, detail, waived)
	}
	for _, part := range []string{mapped, "tests"} {
		for _, state := range []string{"failed", "interrupted", "blocked", "partial", "pending", "working"} {
			set(part, state, "define", "idle")
			for range 2 {
				if err := f.decide(project, part, goOn); err != nil {
					t.Fatalf("The import with %s that is %s got %v.", part, state, err)
				}
			}
			var revision string
			f.write(func(ctx context.Context, tx *store.Tx) error {
				return tx.QueryRow(ctx, "SELECT waived_commit FROM import_discovery WHERE project_id=$1 AND part=$2", project, part).Scan(&revision)
			})
			if revision != "rev1" {
				t.Fatalf("The decision about %s belongs to the revision %q.", part, revision)
			}
			if now, detail, waived := read(part); now != state || !waived || detail != "The reason." || !slices.Equal(notices.told, []string{part + " retry=false"}) {
				t.Fatalf("The part %s that was %s is %s, says %q and the lead heard %q.", part, state, now, detail, notices.told)
			}
		}
		// After Define only the map can still lack a result, because a resumed import repeats it.
		set(part, "failed", "import", "idle")
		err := f.decide(project, part, goOn)
		if _, _, waived := read(part); waived != (part == mapped) || (err == nil) != waived || err != nil && code(err) != connect.CodeFailedPrecondition {
			t.Fatalf("After Define the decision about %s got %v, and waived is %t.", part, err, waived)
		}
	}
	// A map that waits says why, and once.
	set(mapped, "pending", "define", "idle")
	f.reconciled()
	if now, detail, _ := read(mapped); now != "pending" || detail != "The machine is not connected." {
		t.Fatalf("The map is %s and says %q.", now, detail)
	}
	f.hub.set(func(h *fakeHub) { delete(h.offline, f.machine) })
	for part, states := range map[string][]string{mapped: {"mapped", "reused"}, "tests": {"reported"}} {
		for _, state := range states {
			set(part, state, "define", "idle")
			if a, b := f.decide(project, part, goOn), f.decide(project, part, tryAgain); code(a) != connect.CodeFailedPrecondition || code(b) != connect.CodeFailedPrecondition {
				t.Fatalf("The part %s that is %s got %v and %v.", part, state, a, b)
			}
		}
	}
	// A refusal of the model choice ends the wait with its reason.
	models.refuse = store.NewDomainError("The account has no model for the map.")
	set(mapped, "failed", "define", "idle")
	if err := f.decide(project, mapped, tryAgain); err != nil {
		t.Fatal(err)
	}
	if now, detail, _ := read(mapped); now != "blocked" || detail != "The account has no model for the map." {
		t.Fatalf("The map is %s and says %q.", now, detail)
	}
	for _, unknown := range [][2]string{{newID(t), mapped}, {project, "interface"}} {
		if err := f.decide(unknown[0], unknown[1], tryAgain); code(err) != connect.CodeNotFound {
			t.Fatalf("The unknown part %v got %v.", unknown, err)
		}
	}
}

func TestEndedImportCannotStartMap(t *testing.T) {
	onBothStores(t, func(t *testing.T, f *fixture) {
		f.stop()
		f.svc.importModels = stubImportModels{}
		id := newID(t)
		f.write(func(ctx context.Context, tx *store.Tx) error {
			if _, err := tx.Exec(ctx, `CREATE TABLE agents(id text,state text,worktree_path text);
 CREATE TABLE project_stages(project_id text,phase_id text);
 INSERT INTO agents VALUES('lead','working','/import')`); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `INSERT INTO projects(id,repository_id,folder_id,machine_id,lead_agent_id,name,goal,kind,branch,merge_target,import_start_commit,import_status)
 VALUES ($1,$2,$3,$4,'lead','Import','goal','import','topic','main','base',3)`, id, f.repo, f.folder, f.machine); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, "INSERT INTO project_stages VALUES ($1,'define')", id); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, "INSERT INTO import_discovery(project_id,part) VALUES ($1,'architecture')", id); err != nil {
				return err
			}
			if err := f.svc.reconcileImport(ctx, tx, f.repo, id, false); err != nil {
				return err
			}
			var state string
			if err := tx.QueryRow(ctx, "SELECT state FROM import_discovery WHERE project_id=$1", id).Scan(&state); err != nil {
				return err
			}
			if state != "pending" {
				t.Errorf("Ended session dispatched map: %s", state)
			}
			return nil
		})
	})
}

func TestOnlyOwnedImportMapStopsItsChat(t *testing.T) {
	onBothStores(t, func(t *testing.T, f *fixture) {
		job := f.startJob(true, false)
		f.planning(job.Id)
		project := newID(t)
		f.write(func(ctx context.Context, tx *store.Tx) error {
			if _, err := tx.Exec(ctx, `INSERT INTO projects(id,repository_id,folder_id,machine_id,lead_agent_id,name,goal,kind,branch,merge_target) VALUES($1,$2,$3,$4,'lead','Import','goal','import','topic','main')`, project, f.repo, f.folder, f.machine); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, "INSERT INTO import_discovery(project_id,part,state,job_id) VALUES($1,'architecture','reused',$2)", project, job.Id); err != nil {
				return err
			}
			if err := f.svc.CancelImport(ctx, tx, project); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, "UPDATE import_discovery SET state='working'"); err != nil {
				return err
			}
			if err := f.svc.CancelImport(ctx, tx, project); err != nil {
				return err
			}
			if len(f.chats.interrupted()) != 0 {
				t.Fatal("Stopped an unrelated job")
			}
			if _, err := tx.Exec(ctx, "UPDATE architecture_jobs SET import_project=$1 WHERE id=$2", project, job.Id); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, "CREATE TABLE agents(id text,state text); INSERT INTO agents VALUES('lead','working')"); err != nil {
				return err
			}
			for _, state := range []string{"working", "starting", "failed", "stopped", "idle"} {
				if _, err := tx.Exec(ctx, "UPDATE agents SET state=$1", state); err != nil {
					return err
				}
				if active, err := importJobActive(ctx, tx, job.Id); err != nil || !active {
					t.Errorf("A temporary lead state %s cancelled the map: %v", state, err)
				}
			}
			return f.svc.CancelImport(ctx, tx, project)
		})
		if f.job(job.Id).state != jobCancelled || len(f.chats.interrupted()) != 1 {
			t.Fatal("Import job and chat must stop together")
		}
	})
}
