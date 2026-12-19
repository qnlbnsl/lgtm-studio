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
	t.Run("sqlite", func(t *testing.T) { importIsJudgedByTheGraphOfItsOwnJob(t, newFixture(t)) })
	t.Run("postgres", func(t *testing.T) { importIsJudgedByTheGraphOfItsOwnJob(t, newPostgresFixture(t)) })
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
