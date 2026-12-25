package architecture

import (
	"context"
	"strings"
	"testing"
	"time"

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
		}, "No reviewed boundaries"},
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
			if err := f.svc.reconcileImport(ctx, tx, id); err != nil {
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
