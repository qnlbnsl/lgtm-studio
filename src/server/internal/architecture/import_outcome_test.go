package architecture

import (
	"context"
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
		return tx.QueryRow(ctx, `SELECT state, job_id, screen_paths FROM import_discovery WHERE project_id = $1`, project).Scan(&state, &job, &screens)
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

// decide sends the owner's decision about the map of an import.
func (f *fixture) decide(project string, decision lgtmv1.ImportMapDecision) error {
	_, err := f.svc.DecideImportMap(f.t.Context(), connect.NewRequest(&lgtmv1.DecideImportMapRequest{ProjectId: project, Decision: decision}))
	return err
}

// importNotices counts what the lead of an import hears.
type importNotices struct{ told int }

func (n *importNotices) ArchitectureReady(context.Context, *store.Tx, string) error {
	n.told++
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
	retryMap   = lgtmv1.ImportMapDecision_IMPORT_MAP_DECISION_RETRY
	withoutMap = lgtmv1.ImportMapDecision_IMPORT_MAP_DECISION_WITHOUT_MAP
)

// TestTheOwnerDecidesAboutAMapThatDidNotComplete checks on SQLite and PostgreSQL that every ended state
// of an import's map can be retried, that the owner can go on without the map, and that a map that runs
// or is complete refuses both.
func TestTheOwnerDecidesAboutAMapThatDidNotComplete(t *testing.T) {
	t.Parallel()
	onBothStores(t, ownerDecidesAboutTheMap)
}

func ownerDecidesAboutTheMap(t *testing.T, f *fixture) {
	f.stop()
	models, notices := &plannedModels{machine: f.machine}, new(importNotices)
	f.importModels = models
	f.limits.Tick = time.Hour
	f.restart()
	f.svc.importNotices = notices
	const head = "rev1"
	project := f.addImport("failed", jobRow{revision: head})
	set := func(state, phase, lead string) {
		t.Helper()
		f.write(func(ctx context.Context, tx *store.Tx) error {
			for _, step := range []struct {
				sql string
				arg string
			}{
				{`UPDATE import_discovery SET state=$2,detail='The reason.',job_id='' WHERE project_id=$1`, state},
				{`UPDATE project_stages SET phase_id=$2 WHERE project_id=$1`, phase},
				{`UPDATE agents SET state=$2 WHERE id=(SELECT lead_agent_id FROM projects WHERE id=$1)`, lead},
			} {
				if _, err := tx.Exec(ctx, step.sql, project, step.arg); err != nil {
					return err
				}
			}
			return nil
		})
	}
	detail := func() (text string) {
		f.write(func(ctx context.Context, tx *store.Tx) error {
			return tx.QueryRow(ctx, "SELECT detail FROM import_discovery WHERE project_id=$1", project).Scan(&text)
		})
		return text
	}
	stopJob := func() {
		t.Helper()
		_, job, _ := f.importPart(project)
		f.cancel(job)
		f.idle()
	}
	// A retry starts for each ended state, although no scan was kept, and also when the lead is stopped.
	for _, state := range []string{"failed", "interrupted", "blocked", "partial", "skipped"} {
		set(state, "define", "stopped")
		if err := f.decide(project, retryMap); err != nil {
			t.Fatalf("The retry of a map that is %s got %v.", state, err)
		}
		now, job, _ := f.importPart(project)
		if now != "working" || detail() != "" || f.job(job).checkoutPath != "/work/import" {
			t.Fatalf("The map that was %s is %s with the job %s.", state, now, job)
		}
		// A second click starts nothing.
		if err := f.decide(project, retryMap); err != nil {
			t.Fatal(err)
		}
		if _, again, _ := f.importPart(project); again != job {
			t.Fatal("A second click started another analysis.")
		}
		if err := f.decide(project, withoutMap); code(err) != connect.CodeFailedPrecondition {
			t.Fatalf("A running map was left out: %v", err)
		}
		stopJob()
	}
	// After Define the worktree holds the import's own commits, so the map reads the watched checkout.
	set("failed", "import", "idle")
	if err := f.decide(project, retryMap); err != nil {
		t.Fatal(err)
	}
	if now, job, _ := f.importPart(project); now != "working" || f.job(job).checkoutPath == "/work/import" {
		t.Fatalf("The later map is %s on %s.", now, f.job(job).checkoutPath)
	}
	stopJob()
	// A runner that stays away keeps the reason, and the owner can still go on.
	set("failed", "define", "idle")
	f.hub.set(func(h *fakeHub) { h.offline[f.machine] = true })
	if err := f.decide(project, retryMap); code(err) != connect.CodeUnavailable {
		t.Fatalf("A retry without the runner got %v.", err)
	}
	if now, _, _ := f.importPart(project); now != "failed" || detail() != "The reason." {
		t.Fatalf("The map is %s and says %q.", now, detail())
	}
	for _, state := range []string{"failed", "interrupted", "blocked", "partial", "pending"} {
		set(state, "define", "idle")
		notices.told = 0
		for range 2 {
			if err := f.decide(project, withoutMap); err != nil {
				t.Fatalf("The import with a map that is %s got %v.", state, err)
			}
		}
		if now, _, _ := f.importPart(project); now != "skipped" || detail() != "The reason." || notices.told != 1 {
			t.Fatalf("The map that was %s is %s, says %q and told the lead %d times.", state, now, detail(), notices.told)
		}
	}
	f.hub.set(func(h *fakeHub) { delete(h.offline, f.machine) })
	for _, state := range []string{"mapped", "reused"} {
		set(state, "define", "idle")
		if a, b := f.decide(project, withoutMap), f.decide(project, retryMap); code(a) != connect.CodeFailedPrecondition || code(b) != connect.CodeFailedPrecondition {
			t.Fatalf("A map that is %s got %v and %v.", state, a, b)
		}
	}
	// A refusal of the model choice ends the wait with its reason.
	models.refuse = store.NewDomainError("The account has no model for the map.")
	set("failed", "define", "idle")
	if err := f.decide(project, retryMap); err != nil {
		t.Fatal(err)
	}
	if now, _, _ := f.importPart(project); now != "blocked" || detail() != "The account has no model for the map." {
		t.Fatalf("The map is %s and says %q.", now, detail())
	}
	if err := f.decide(newID(t), retryMap); code(err) != connect.CodeNotFound {
		t.Fatalf("An unknown import got %v.", err)
	}
}
