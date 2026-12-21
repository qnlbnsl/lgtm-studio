package graph

import (
	"compress/gzip"
	"fmt"
	"io"
	"os"
	"runtime"
	"sync"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// largeScan generates the scan of a repository of services. Each service has packages, each
// package has files, and each file has definitions, imports and uses of definitions in other
// files. The same numbers always give the same scan.
func largeScan(services, packages, files, symbols int) *linkv1.ArchitectureScan {
	scan := &linkv1.ArchitectureScan{Version: 1, Revision: revision, Branch: "main"}
	seed := uint32(12345)
	next := func(n int) int {
		seed = seed*1664525 + 1013904223
		return int(seed>>8) % n
	}
	path := func(s, p, f int) string { return fmt.Sprintf("svc%02d/pkg%02d/file%02d.go", s, p, f) }
	for s := 0; s < services; s++ {
		process := ""
		if s < 8 {
			process = fmt.Sprintf("svc%02d", s)
			scan.Processes = append(scan.Processes, &linkv1.ArchitectureScanProcess{Id: process, Name: "service " + itoa(s), Kind: "server", EntryPath: path(s, 0, 0), EntryLine: 1, Folder: process})
			scan.EntryPoints = append(scan.EntryPoints, &linkv1.ArchitectureScanEntryPoint{Kind: "server", Path: path(s, 0, 0), Line: 1, Symbol: "Handler0", Label: "service " + itoa(s)})
		}
		for p := 0; p < packages; p++ {
			for f := 0; f < files; f++ {
				category := catCode
				name := path(s, p, f)
				if f == files-1 && p%4 == 0 {
					category = catTest
					name = fmt.Sprintf("svc%02d/pkg%02d/file%02d_test.go", s, p, f)
				}
				file := scanFile(name, category, "go", process, uint32(40+symbols*12))
				for y := 0; y < symbols; y++ {
					kind, sym := "function", fmt.Sprintf("Handler%d", y)
					if y%3 == 1 {
						kind, sym = "type", fmt.Sprintf("Record%d", y)
					}
					file.Symbols = append(file.Symbols, scanSymbol(sym, kind, uint32(10+y*12), uint32(20+y*12), y%2 == 0, ""))
				}
				// Four imports: two inside the service, one in the next service, one in the first.
				targets := [][3]int{{s, next(packages), next(files)}, {s, next(packages), next(files)}, {(s + 1) % services, next(packages), next(files)}, {0, next(packages), next(files)}}
				for i, tg := range targets {
					to := path(tg[0], tg[1], tg[2])
					if to == name {
						continue
					}
					file.Imports = append(file.Imports, scanImport(fmt.Sprintf("repo/svc%02d/pkg%02d", tg[0], tg[1]), uint32(3+i), to))
					for r := 0; r < 4 && symbols > 0; r++ {
						from := uint32(next(symbols))
						file.References = append(file.References, scanReference(from, uint32(10+int(from)*12+1+r), to, fmt.Sprintf("Handler%d", 2*next((symbols+1)/2))))
					}
				}
				scan.Files = append(scan.Files, file)
				if f == 0 && p%5 == 0 {
					id := fmt.Sprintf("http GET /s%d/p%d", s, p)
					scan.Endpoints = append(scan.Endpoints, &linkv1.ArchitectureScanEndpoint{Id: id, Kind: epHTTP, Method: "GET", Address: fmt.Sprintf("/s%d/p%d", s, p), Path: name, Line: 10, Symbol: "Handler0", Process: process})
					caller := path((s+3)%services, next(packages), next(files))
					scan.RemoteCalls = append(scan.RemoteCalls, &linkv1.ArchitectureScanRemoteCall{Kind: epHTTP, Path: caller, Line: 15, Method: "GET", Address: fmt.Sprintf("/s%d/p%d", s, p), EndpointId: id, Match: "exact"})
				}
			}
		}
		store := &linkv1.ArchitectureScanStore{Id: fmt.Sprintf("table t%02d", s), Kind: "table", Name: fmt.Sprintf("t%02d", s)}
		for a := 0; a < 6; a++ {
			store.Accesses = append(store.Accesses, &linkv1.ArchitectureScanAccess{Path: path(s, next(packages), next(files)), Line: uint32(12 + a), Write: a%2 == 0})
		}
		store.AccessCount = uint32(len(store.Accesses))
		scan.Stores = append(scan.Stores, store)
	}
	// The paths were made in order, apart from the test files, which sort after their neighbours.
	sortFiles(scan)
	return scan
}

func sortFiles(scan *linkv1.ArchitectureScan) {
	files := scan.Files
	for i := 1; i < len(files); i++ {
		for j := i; j > 0 && files[j].Path < files[j-1].Path; j-- {
			files[j], files[j-1] = files[j-1], files[j]
		}
	}
}

// fastest runs a function several times and returns the shortest time, so that one pause of the
// machine does not fail a target.
func fastest(times int, run func()) time.Duration {
	best := time.Duration(1 << 62)
	for i := 0; i < times; i++ {
		start := time.Now()
		run()
		if d := time.Since(start); d < best {
			best = d
		}
	}
	return best
}

func TestLargeRepositoryMeetsTheTimeTargets(t *testing.T) {
	// Serial. The timing check sets the process CPU limit.
	if testing.Short() {
		t.Skip("The large scan is skipped in short mode.")
	}
	// The targets hold for a repository of 6,500 files, 60,000 definitions and 100,000 uses.
	scan := largeScan(13, 50, 10, 10)
	symbols, references := 0, 0
	for _, f := range scan.GetFiles() {
		symbols += len(f.GetSymbols())
		references += len(f.GetReferences())
	}
	if len(scan.GetFiles()) != 6500 || symbols < 60000 || references < 100000 {
		t.Fatalf("the scan has %d files, %d definitions and %d uses", len(scan.GetFiles()), symbols, references)
	}
	defer runtime.GOMAXPROCS(runtime.GOMAXPROCS(2))

	var g *Graph
	build := fastest(3, func() {
		var err error
		if g, err = Build(Input{ID: "large", Scan: scan}); err != nil {
			t.Fatal(err)
		}
	})
	counts := g.Info().GetCounts()
	t.Logf("Build: %v for %d files, %d definitions, %d observed connections", build, counts.GetFiles(), counts.GetSymbols(), counts.GetObservedConnections())

	// Walk the boards from the system down to one file, and read a sample of items.
	var boards, items []string
	var walk func(id string, depth int)
	walk = func(id string, depth int) {
		boards = append(boards, id)
		b, err := g.Board(id, 0, nil, nil)
		if err != nil {
			t.Fatalf("Board(%q): %v", id, err)
		}
		for i, c := range b.GetCards() {
			if i < 3 {
				items = append(items, c.GetId())
			}
			if c.GetChildren() > 0 && i < 2 && depth < 6 {
				walk(c.GetId(), depth+1)
			}
		}
	}
	walk("sys", 0)
	items = append(items, "sys", "t:table t00", "e:http GET /s0/p0", "f:svc00/pkg00/file00.go", "s:svc00/pkg00/file00.go#Handler0")
	var slowBoard, slowItem time.Duration
	var slowBoardID, slowItemID string
	for _, id := range boards {
		if d := fastest(3, func() { _, _ = g.Board(id, 0, nil, nil) }); d > slowBoard {
			slowBoard, slowBoardID = d, id
		}
	}
	for _, id := range items {
		d := fastest(3, func() {
			if _, err := g.Item(id); err != nil {
				t.Fatalf("Item(%q): %v", id, err)
			}
		})
		if d > slowItem {
			slowItem, slowItemID = d, id
		}
	}
	t.Logf("Board: slowest of %d is %v (%s)", len(boards), slowBoard, slowBoardID)
	t.Logf("Item: slowest of %d is %v (%s)", len(items), slowItem, slowItemID)

	lookups := []*linkv1.ArchitectureLookup{
		{Kind: lookOverview}, {Kind: lookOverview, Query: "tree"}, {Kind: lookOverview, Query: "connections"}, {Kind: lookOverview, Query: "endpoints"},
		{Kind: lookFind, Query: "Handler4"}, {Kind: lookShow, Item: "sys"}, {Kind: lookShow, Item: "svc00"}, {Kind: lookShow, Item: "svc00/pkg00/file00.go"},
		{Kind: lookPath, Item: "svc05/pkg10/file03.go", To: "table t00"}, {Kind: lookFiles, Item: ""}, {Kind: lookFiles, Item: "svc03", Page: 2},
	}
	var slowLookup time.Duration
	var slowLookupKind string
	for _, l := range lookups {
		var text string
		d := fastest(3, func() { text = g.Lookup(l) })
		if len(text) == 0 || len(text) > MaxLookupBytes {
			t.Errorf("the lookup %v has %d bytes", l, len(text))
		}
		if d > slowLookup {
			slowLookup, slowLookupKind = d, l.String()
		}
	}
	t.Logf("Lookup: slowest of %d is %v (%s)", len(lookups), slowLookup, slowLookupKind)
	search := fastest(3, func() { g.Search("handler", nil) })
	path := fastest(3, func() { g.Path("svc05/pkg10/file03.go", "table t00") })
	t.Logf("Search: %v. Path: %v.", search, path)

	if raceEnabled {
		t.Log("The race detector is on, so the times are logged and not judged.")
	} else {
		if build > 3*time.Second {
			t.Errorf("Build took %v, the target is 3 s", build)
		}
		if slowBoard > 30*time.Millisecond {
			t.Errorf("Board(%s) took %v, the target is 30 ms", slowBoardID, slowBoard)
		}
		if slowItem > 30*time.Millisecond {
			t.Errorf("Item(%s) took %v, the target is 30 ms", slowItemID, slowItem)
		}
		if slowLookup > 100*time.Millisecond {
			t.Errorf("Lookup(%s) took %v, the target is 100 ms", slowLookupKind, slowLookup)
		}
	}

	// Many readers may use one graph at the same time.
	var wg sync.WaitGroup
	for w := 0; w < 8; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			for i := 0; i < 20; i++ {
				id := boards[(w+i)%len(boards)]
				if _, err := g.Board(id, 0, nil, nil); err != nil {
					t.Errorf("Board(%q): %v", id, err)
				}
				_, _ = g.Item(items[(w+i)%len(items)])
				g.Search("record", nil)
				g.Lookup(lookups[(w+i)%len(lookups)])
				g.Path("svc01/pkg01/file01.go", "table t02")
				_ = g.Summary()
			}
		}(w)
	}
	wg.Wait()
}

// TestScanFile builds the graph of a real scan. It runs only when LGTM_ARCH_SCAN_FILE names a
// file that holds an ArchitectureScan in the binary form of Protocol Buffers, packed with gzip.
func TestScanFile(t *testing.T) {
	t.Parallel()
	name := os.Getenv("LGTM_ARCH_SCAN_FILE")
	if name == "" {
		t.Skip("LGTM_ARCH_SCAN_FILE is not set.")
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
