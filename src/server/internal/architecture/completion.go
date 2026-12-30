package architecture

import (
	"context"
	"strings"

	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/architecture/graph"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// judge decides how far the analysis of a graph got, by one rule for a submitted plan, a finished
// job, a redraw, a refresh, a late description, a retry, a correction and a reopened graph.
//
// A map that no agent drew claims no analysis: it is a folder map when the agent failed on a first
// analysis, and a scan otherwise. A map with boundaries that an earlier graph lent it stays
// partial. Any other map of the agent is complete when graph.Completion says so: the areas place
// all but less than a tenth of the product code, the scan read every file, every important file and
// route has a current description, and the agents left few of them out. Otherwise it is partial,
// with the cause that stopped it and the counts that are missing now.
func judge(reader graph.Reader, row graphRow) (lgtmv1.ArchitectureAnalysis, string) {
	switch {
	case !row.agentReviewed && row.analysis == lgtmv1.ArchitectureAnalysis_ARCHITECTURE_ANALYSIS_FOLDERS:
		return lgtmv1.ArchitectureAnalysis_ARCHITECTURE_ANALYSIS_FOLDERS, cleanSentence(row.cause, 400)
	case !row.agentReviewed:
		return lgtmv1.ArchitectureAnalysis_ARCHITECTURE_ANALYSIS_SCAN_ONLY, ""
	}
	c := reader.Completion()
	if c.Complete() && !strings.Contains(row.cause, incompleteKeptPlan) {
		return lgtmv1.ArchitectureAnalysis_ARCHITECTURE_ANALYSIS_COMPLETE, ""
	}
	return lgtmv1.ArchitectureAnalysis_ARCHITECTURE_ANALYSIS_PARTIAL, cleanSentence(strings.TrimSpace(row.cause+" "+c.Sentence()), 600)
}

// settle applies judge to a row and describes the graph again in its info. A complete analysis
// forgets the cause that once stopped it.
func settle(reader graph.Reader, row *graphRow, scan *linkv1.ArchitectureScan) error {
	row.analysis, row.incompleteSentence = judge(reader, *row)
	if row.analysis == lgtmv1.ArchitectureAnalysis_ARCHITECTURE_ANALYSIS_COMPLETE {
		row.cause = ""
	}
	info, err := proto.Marshal(infoOf(reader, *row, scan))
	if err != nil {
		return errBuild
	}
	row.info = info
	return nil
}

// keepJudged gives the cache the row of a graph as the write stored it, once the write commits, so
// that a read of the cached graph shows the same analysis as the watch.
func (s *Service) keepJudged(tx interface{ AfterCommit(func()) }, entry *built, row graphRow) {
	tx.AfterCommit(func() {
		// The cache changes entry.used under its lock, so the copy leaves it out.
		s.cache.put(&built{key: entry.key, version: entry.version, reader: entry.reader, scan: entry.scan, previous: entry.previous, row: row})
	})
}

// judgeRules is the version of the rules by which a graph is judged. Raise it when a rule for the
// required items, for an accepted description or for completion changes. Version 1 is of 2026-12-26.
const judgeRules = 1

// ReconcileDatabase judges the saved graphs of earlier rules again, before the server shows them.
// Otherwise a map would stay complete although most of its descriptions do not count any more. A
// graph without its scan cannot be drawn, so it keeps what was true when it was saved.
func (s *Service) ReconcileDatabase(ctx context.Context) error {
	var graphs []graphRow
	err := s.store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		graphs = nil
		rows, err := tx.Query(ctx, `SELECT `+graphColumns+` FROM architecture_graphs WHERE scan IS NOT NULL AND rules < $1 ORDER BY repository_id, seq`, judgeRules)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			row, err := scanGraph(rows)
			if err != nil {
				return err
			}
			graphs = append(graphs, row)
		}
		return rows.Err()
	})
	if err != nil {
		return err
	}
	for _, found := range graphs {
		err := s.store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
			if _, err := lockRepo(ctx, tx, found.repositoryID); err != nil {
				return err
			}
			row, err := readGraph(ctx, tx, found.id)
			if err != nil {
				return err
			}
			entry, err := s.graphFor(ctx, tx, row)
			if err != nil {
				return err
			}
			if err := saveRefusals(ctx, tx, row.repositoryID, "", entry.reader, s.now()); err != nil {
				return err
			}
			if err := settle(entry.reader, &row, entry.scan); err != nil {
				return err
			}
			if err := updateGraphAnalysis(ctx, tx, row); err != nil {
				return err
			}
			// The job that ended with this graph says the same, and offers a retry for what is missing.
			done, required, _ := entry.reader.DescriptionProgress()
			if _, err := tx.Exec(ctx, `
UPDATE architecture_jobs SET analysis = $2, incomplete_sentence = $3, descriptions_done = $4, descriptions_required = $5
WHERE graph_id = $1 AND state <> 1 AND analysis <> 0`,
				row.id, int32(row.analysis), row.incompleteSentence, int64(done), int64(required)); err != nil {
				return err
			}
			s.keepJudged(tx, entry, row)
			return nil
		})
		if isDomain(err) {
			s.log.WarnContext(ctx, "A saved graph could not be judged by the present rules.", "graph", found.id, "error", err)
		} else if err != nil {
			return err
		}
	}
	return nil
}
