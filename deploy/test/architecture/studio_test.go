package architecture

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// TestArchitectureStudio scans a copy of the committed tree of this repository through the real
// server and runner, and checks the system view, a path across processes, evidence, and the saved
// graph while the runner is offline. It runs only when LGTM_ARCHITECTURE_STUDIO=1, because the
// scan reads several thousand files.
func TestArchitectureStudio(t *testing.T) {
	// Serial. The stacks share the Git command log installed by TestMain.
	if os.Getenv("LGTM_ARCHITECTURE_STUDIO") != "1" {
		t.Skip("Set LGTM_ARCHITECTURE_STUDIO=1 to scan a copy of this repository.")
	}
	root, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	s := startStack(t)
	checkout := filepath.Join(privateFolder(t), "studio")
	git(t, filepath.Dir(checkout), "clone", "--quiet", "--depth=1", "file://"+root, checkout)
	studio := s.addRepository(t, checkout)

	estimate, err := s.arch.EstimateArchitectureAnalysis(t.Context(), connect.NewRequest(&webv1.EstimateArchitectureAnalysisRequest{RepositoryId: studio.id, Checkout: studio.ref()}))
	if err != nil {
		t.Fatalf("The estimate failed (%s: %v).", connect.CodeOf(err), err)
	}
	e := estimate.Msg.GetEstimate()
	t.Logf("Estimate: %d files, %d bytes, scan %d to %d seconds.", e.GetFiles(), e.GetBytes(), e.GetScanSecondsLow(), e.GetScanSecondsHigh())
	if e.GetFiles() < 1000 {
		t.Fatalf("The estimate counts only %d files.", e.GetFiles())
	}

	began := time.Now()
	started := s.start(t, studio, false, requestKey())
	done, seen := s.follow(t, studio.id, 5*time.Minute, func(state *webv1.ArchitectureState) bool {
		return state.GetJob().GetId() == started.GetJob().GetId() && state.GetJob().GetState() != webv1.ArchitectureJobState_ARCHITECTURE_JOB_STATE_RUNNING
	})
	job := done.GetJob()
	t.Logf("The scan went through %v in %s: %d files, warnings %v.", seen, time.Since(began).Round(time.Millisecond), job.GetFilesTotal(), job.GetWarnings())
	if job.GetState() != webv1.ArchitectureJobState_ARCHITECTURE_JOB_STATE_SUCCEEDED || done.GetGraph() == nil {
		s.showLogs(t)
		t.Fatalf("The scan of the repository did not succeed: %v.", job)
	}
	info := done.GetGraph()
	graphID := info.GetId()
	t.Logf("Graph: counts %v, coverage gaps %d.", info.GetCounts(), len(info.GetCoverage().GetGaps()))

	system := s.board(t, graphID, info.GetRootId(), 0)
	t.Logf("System board:\n%s", boardText(system))
	// The website calls the server, and the server sends messages to the runner. Both cross a
	// process boundary that the scan observed.
	crossing := map[string]bool{}
	for _, link := range system.GetLinks() {
		if link.GetCrossesProcess() && link.GetBasis() == webv1.ArchitectureBasis_ARCHITECTURE_BASIS_OBSERVED {
			crossing[link.GetFrom()+" "+link.GetTo()] = true
		}
	}
	for _, want := range []string{"a:frontend a:server", "a:server a:runner"} {
		if !crossing[want] {
			t.Errorf("The system view has no observed link across processes from %s.", strings.Replace(want, " ", " to ", 1))
		}
	}

	// The website calls the Architecture service of the server, and the path between them crosses.
	traced, err := s.arch.TraceArchitecturePath(t.Context(), connect.NewRequest(&webv1.TraceArchitecturePathRequest{
		GraphId: graphID, From: "f:src/client/ui/src/server/architecture.ts", To: "f:src/server/internal/architecture/service.go",
	}))
	if err != nil {
		t.Fatalf("TraceArchitecturePath failed (%s: %v).", connect.CodeOf(err), err)
	}
	t.Logf("Traced %s", flowText(traced.Msg.GetFlow()))
	crossed := false
	for _, step := range traced.Msg.GetFlow().GetSteps() {
		crossed = crossed || step.GetCrossesProcess()
		if step.GetCrossesProcess() && len(step.GetEvidence()) == 0 {
			t.Errorf("A step across processes has no evidence: %v.", step)
		}
	}
	if !crossed {
		t.Fatal("The path from the website's Architecture runner to the server does not cross a process boundary.")
	}
	hits := s.search(t, graphID, "ArchitectureService")
	if len(hits) == 0 {
		t.Fatal("A search for the Architecture service found nothing.")
	}
	data, _, _ := s.export(t, graphID, webv1.ArchitectureExportFormat_ARCHITECTURE_EXPORT_FORMAT_JSON)
	markdown, _, _ := s.export(t, graphID, webv1.ArchitectureExportFormat_ARCHITECTURE_EXPORT_FORMAT_MARKDOWN)
	t.Logf("Exports: JSON %d bytes, Markdown %d bytes.", len(data), len(markdown))
	if !strings.Contains(string(markdown), "Architecture") {
		t.Fatal("The Markdown export says nothing.")
	}

	// The saved graph stays readable while the runner is offline.
	s.stopRunner()
	s.waitOnline(t, false)
	if offline := s.board(t, graphID, info.GetRootId(), 0); len(offline.GetCards()) != len(system.GetCards()) {
		t.Fatal("The saved graph is not readable while the runner is offline.")
	}
	if state := s.state(t, studio.id); state.GetGraph().GetId() != graphID || state.GetFreshness().GetRunnerOnline() {
		t.Fatalf("The reopened page does not show the saved graph with the runner offline: %v.", state.GetFreshness())
	}
}
