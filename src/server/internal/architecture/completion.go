package architecture

import (
	"strings"

	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/architecture/graph"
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
		fresh := *entry
		fresh.row = row
		s.cache.put(&fresh)
	})
}
