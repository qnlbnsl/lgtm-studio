//go:build archscan

package graph

import (
	"compress/gzip"
	"io"
	"os"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// TestScanFile builds the graph of a real scan. It runs only when LGTM_ARCH_SCAN_FILE names a
// file that holds an ArchitectureScan in the binary form of Protocol Buffers, packed with gzip.
func TestScanFile(t *testing.T) {
	t.Parallel()
	name := os.Getenv("LGTM_ARCH_SCAN_FILE")
	if name == "" {
		t.Fatal("Set LGTM_ARCH_SCAN_FILE to the scan produced by TestScanDirectory.")
	}
	scan := readScanFile(t, name)
	plan := DefaultPlan(scan)
	problems, warnings := CheckPlan(scan, plan)
	for _, p := range problems {
		t.Errorf("the derived plan has a problem at %s: %s", p.Field, p.Message)
	}
	t.Logf("derived plan: %d areas, %d warnings", len(plan.GetAreas()), len(warnings))
	start := time.Now()
	g, err := Build(Input{ID: "scan-file", Scan: scan, Plan: plan})
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("Build took %v", time.Since(start))
	board, err := g.Board("", 0, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("system: %s. %s", board.GetFocus().GetLabel(), board.GetFocus().GetSummary())
	for _, c := range board.GetCards() {
		t.Logf("  card %-28s %-34q files %5d  children %3d  status %v  entry %v  process %q", c.GetId(), c.GetLabel(), c.GetFiles(), c.GetChildren(), c.GetStatus(), c.GetEntryPoint(), c.GetProcess())
	}
	for _, c := range board.GetUses() {
		t.Logf("  uses %-28s %q", c.GetId(), c.GetLabel())
	}
	for _, l := range board.GetLinks() {
		t.Logf("  link %s -> %s: %d connections, %v, crosses a process boundary: %v", l.GetFrom(), l.GetTo(), l.GetConnections(), l.GetBasis(), l.GetCrossesProcess())
	}
	t.Logf("more cards %d, more uses %d, pages %d", board.GetMoreCards(), board.GetMoreUses(), board.GetPages())
	sum := g.Summary()
	t.Logf("counts: %v", sum.GetInfo().GetCounts())
	cov := sum.GetInfo().GetCoverage()
	t.Logf("coverage: %d tracked, %d mapped, %d unassigned, %d gaps", cov.GetFilesTracked(), cov.GetFilesMapped(), cov.GetFilesUnassigned(), len(cov.GetGaps()))
	for _, gap := range cov.GetGaps() {
		t.Logf("  gap %s (%d): %s", gap.GetKind(), gap.GetCount(), gap.GetSentence())
	}
	t.Logf("processes %d, entry points %d, screens %d, flows %d, tour %d, findings %d", len(sum.GetProcesses()), len(sum.GetEntryPoints()), len(sum.GetScreens()), len(sum.GetFlows()), len(sum.GetTour()), len(sum.GetFindings()))
	for _, f := range sum.GetFlows() {
		t.Logf("  flow %s (%s): %d steps: %s", f.GetId(), f.GetOrigin(), len(f.GetSteps()), f.GetTitle())
	}
	// Every card of every board on the way down must open, and every reader must answer.
	seen := 0
	var walk func(id string, depth int)
	walk = func(id string, depth int) {
		b, err := g.Board(id, 0, nil, nil)
		if err != nil {
			t.Fatalf("Board(%q): %v", id, err)
		}
		if len(b.GetCards()) > MaxBoardCards || len(b.GetUsedBy()) > MaxOutsideCards || len(b.GetUses()) > MaxOutsideCards {
			t.Errorf("the board %s is over a limit: %d cards, %d used by, %d uses", id, len(b.GetCards()), len(b.GetUsedBy()), len(b.GetUses()))
		}
		for i, c := range b.GetCards() {
			if _, err := g.Item(c.GetId()); err != nil {
				t.Errorf("Item(%q): %v", c.GetId(), err)
			}
			seen++
			if c.GetChildren() > 0 && (depth < 2 || i < 2) && depth < 8 {
				walk(c.GetId(), depth+1)
			}
		}
	}
	walk("sys", 0)
	t.Logf("opened %d cards", seen)
	for _, kind := range []linkv1.ArchitectureLookupKind{lookOverview, lookFind, lookShow, lookFiles} {
		text := g.Lookup(&linkv1.ArchitectureLookup{Kind: kind, Query: "main", Item: "sys"})
		if len(text) == 0 || len(text) > MaxLookupBytes {
			t.Errorf("the lookup %v has %d bytes", kind, len(text))
		}
	}
	for _, format := range []lgtmv1.ArchitectureExportFormat{lgtmv1.ArchitectureExportFormat_ARCHITECTURE_EXPORT_FORMAT_JSON, lgtmv1.ArchitectureExportFormat_ARCHITECTURE_EXPORT_FORMAT_MARKDOWN, lgtmv1.ArchitectureExportFormat_ARCHITECTURE_EXPORT_FORMAT_HTML} {
		if _, _, data, err := g.Export(format, nil); err != nil || len(data) == 0 {
			t.Errorf("the export %v failed: %v", format, err)
		}
	}
}

// readScanFile reads a scan in the binary form of Protocol Buffers, packed with gzip.
func readScanFile(t *testing.T, name string) *linkv1.ArchitectureScan {
	t.Helper()
	file, err := os.Open(name)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	unpacked, err := gzip.NewReader(file)
	if err != nil {
		t.Fatalf("the file is not packed with gzip: %v", err)
	}
	raw, err := io.ReadAll(unpacked)
	if err != nil {
		t.Fatal(err)
	}
	scan := &linkv1.ArchitectureScan{}
	if err := proto.Unmarshal(raw, scan); err != nil {
		t.Fatalf("the file holds no scan: %v", err)
	}
	return scan
}
