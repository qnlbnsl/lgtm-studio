package architecture

import (
	"bytes"
	"compress/gzip"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// readCount counts the files that a scan read or took from its cache.
func readCount(scan *linkv1.ArchitectureScan) uint32 {
	var count uint32
	for _, file := range scan.GetFiles() {
		switch file.GetSkipped() {
		case "", skipUnsupported:
			count++
		case skipBinary:
			// A picture is never opened. A source file with binary content was opened to find that out.
			if file.GetCategory() != catAsset {
				count++
			}
		}
	}
	return count
}

func TestSecondScanReusesTheFactsOfEveryFile(t *testing.T) {
	t.Parallel()
	root := shopFixture(t)
	state := t.TempDir()
	log := &openLog{}
	first := scanFixture(t, root, Options{StateDir: state, open: log.open})
	if first.GetFilesReused() != 0 {
		t.Fatalf("the first scan reused %d files", first.GetFilesReused())
	}
	if log.count("internal/api/routes.go") != 1 {
		t.Fatalf("the first scan opened routes.go %d times", log.count("internal/api/routes.go"))
	}

	log.reset()
	second := scanFixture(t, root, Options{StateDir: state, open: log.open})
	if second.GetFilesReused() == 0 || second.GetFilesReused() != readCount(first) {
		t.Errorf("the second scan reused %d files, and the first read %d", second.GetFilesReused(), readCount(first))
	}
	for name := range log.opened {
		// The resolvers read manifests again, and nothing else is opened.
		if base := filepath.Base(name); base != "go.mod" && base != "package.json" && base != "index.html" && base != "go.work" && !strings.HasSuffix(base, ".toml") && !strings.HasSuffix(base, ".txt") && !strings.HasSuffix(base, ".json") {
			t.Errorf("the second scan opened %s", name)
		}
	}
	if !bytes.Equal(stable(t, first), stable(t, second)) {
		t.Error("the scan from the cache differs from the first scan")
	}

	// A scan that is told to ignore the cache reads every file again.
	log.reset()
	third := scanFixture(t, root, Options{StateDir: state, IgnoreCache: true, open: log.open})
	if third.GetFilesReused() != 0 || log.count("internal/api/routes.go") != 1 {
		t.Errorf("a scan without the cache reused %d files and opened routes.go %d times", third.GetFilesReused(), log.count("internal/api/routes.go"))
	}
}

func TestAnEditRescansOneFile(t *testing.T) {
	t.Parallel()
	root := shopFixture(t)
	state := t.TempDir()
	first := scanFixture(t, root, Options{StateDir: state})
	if endpointOf(first, "http GET /api/stock") != nil {
		t.Fatal("the fixture already answers /api/stock")
	}
	routes := filepath.Join(root, "internal", "api", "routes.go")
	content, err := os.ReadFile(routes)
	if err != nil {
		t.Fatal(err)
	}
	edited := strings.Replace(string(content), `	mux.HandleFunc("GET /api/orders", h.listOrders)`, `	mux.HandleFunc("GET /api/orders", h.listOrders)
	mux.HandleFunc("GET /api/stock", h.listOrders)`, 1)
	if edited == string(content) {
		t.Fatal("the edit changed nothing")
	}
	if err := os.WriteFile(routes, []byte(edited), 0o644); err != nil {
		t.Fatal(err)
	}

	log := &openLog{}
	second := scanFixture(t, root, Options{StateDir: state, open: log.open})
	if second.GetFilesReused() != readCount(first)-1 {
		t.Errorf("the scan after one edit reused %d files, want %d", second.GetFilesReused(), readCount(first)-1)
	}
	// The edited file is opened once to name its content and once to read it.
	if got := log.count("internal/api/routes.go"); got != 2 {
		t.Errorf("the scan opened the edited file %d times, want 2", got)
	}
	for _, name := range []string{"internal/api/orders.go", "internal/store/store.go", "cmd/shopd/main.go", "proto/shop/v1/shop.proto"} {
		if log.count(name) != 0 {
			t.Errorf("the scan opened %s, which did not change", name)
		}
	}
	if endpointOf(second, "http GET /api/stock") == nil {
		t.Errorf("the new address is missing after the edit: %v", second.GetEndpoints())
	}
	if !second.GetDirty() || !slices.Equal(second.GetDirtyPaths(), []string{"internal/api/routes.go"}) {
		t.Errorf("dirty %v, paths %v", second.GetDirty(), second.GetDirtyPaths())
	}
	if second.GetFingerprint() == first.GetFingerprint() {
		t.Error("the fingerprint did not change with the content")
	}
	if fileOf(second, "internal/api/routes.go").GetHash() == fileOf(first, "internal/api/routes.go").GetHash() {
		t.Error("the hash of the edited file did not change")
	}
	if fileOf(second, "internal/api/orders.go").GetHash() != fileOf(first, "internal/api/orders.go").GetHash() {
		t.Error("the hash of an unchanged file changed")
	}

	// The scan from the cache is the scan that a client without a cache makes of the same tree.
	if fresh := scanFixture(t, root, Options{}); !bytes.Equal(stable(t, fresh), stable(t, second)) {
		t.Error("the scan after an edit differs from a scan without the cache")
	}

	// Putting the old content back reuses the facts that the first scan kept for it.
	if err := os.WriteFile(routes, content, 0o644); err != nil {
		t.Fatal(err)
	}
	third := scanFixture(t, root, Options{StateDir: state})
	if third.GetFingerprint() != first.GetFingerprint() || third.GetDirty() {
		t.Errorf("the tree is as it was, and the scan says dirty %v with another fingerprint", third.GetDirty())
	}
}

// cacheText returns every byte that the cache of a state folder holds, with compressed files unpacked.
func cacheText(t *testing.T, state string) []byte {
	t.Helper()
	var all bytes.Buffer
	err := filepath.WalkDir(state, func(name string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		content, err := os.ReadFile(name)
		if err != nil {
			return err
		}
		all.WriteString(name)
		all.Write(content)
		if reader, err := gzip.NewReader(bytes.NewReader(content)); err == nil {
			plain, _ := io.ReadAll(reader)
			all.Write(plain)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return all.Bytes()
}

func TestCacheHoldsNoPrivateTextAndNoPathOfTheMachine(t *testing.T) {
	t.Parallel()
	root := shopFixture(t)
	state := t.TempDir()
	scanFixture(t, root, Options{StateDir: state})
	text := cacheText(t, state)
	if len(text) < 1000 {
		t.Fatalf("the cache holds only %d bytes", len(text))
	}
	if bytes.Contains(text, []byte(privateMarker)) {
		t.Error("the cache holds text of a private file")
	}
	// The folder of a checkout is named by a hash of its path, and no file holds the path.
	entries, err := os.ReadDir(filepath.Join(state, "architecture"))
	if err != nil || len(entries) != 1 {
		t.Fatalf("the cache folders are %v (%v)", entries, err)
	}
	if entries[0].Name() != checkoutKey(root) {
		t.Errorf("the cache folder is %q, want %q", entries[0].Name(), checkoutKey(root))
	}
	if bytes.Contains(text[len(state):], []byte(filepath.Dir(root))) {
		t.Error("the cache holds the path of the checkout")
	}
	err = filepath.WalkDir(filepath.Join(state, "architecture"), func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if perm := info.Mode().Perm(); perm&0o077 != 0 {
			t.Errorf("%s has the mode %o, which others can read", name, perm)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestCacheKeepsOnlyTheNewestRecordsAndResults(t *testing.T) {
	t.Parallel()
	root := shopFixture(t)
	state := t.TempDir()
	for i := range keptRecords + 3 {
		writeFile(t, root, "README.md", fmt.Sprintf("# Shop\n\nRevision %d of the text.\n", i))
		scanFixture(t, root, Options{StateDir: state})
	}
	folder := filepath.Join(state, "architecture", checkoutKey(root))
	entries, err := os.ReadDir(folder)
	if err != nil {
		t.Fatal(err)
	}
	records := 0
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), "records-") {
			records++
		}
	}
	if records != keptRecords {
		t.Errorf("the cache keeps %d lists of file records, want %d", records, keptRecords)
	}
}

func TestProbeComparesTheCheckoutWithAnEarlierScan(t *testing.T) {
	t.Parallel()
	root := shopFixture(t)
	state := t.TempDir()

	before, err := probe(t.Context(), root, state, &linkv1.ArchitectureProbe{}, openTracked)
	if err != nil {
		t.Fatal(err)
	}
	if before.GetCompared() || before.GetFilesCached() != 0 || before.GetChangedFiles() != 0 {
		t.Errorf("a probe before any scan: %v", before)
	}

	log := &openLog{}
	scan := scanFixture(t, root, Options{StateDir: state})
	if before.GetFingerprint() != scan.GetFingerprint() || before.GetRevision() != scan.GetRevision() || int(before.GetFiles()) != len(scan.GetFiles()) || before.GetBranch() != "main" || before.GetDirty() {
		t.Errorf("the probe and the scan disagree: %v", before)
	}
	var total uint64
	for _, file := range scan.GetFiles() {
		total += file.GetBytes()
	}
	if before.GetBytes() != total {
		t.Errorf("the probe counts %d bytes, and the files of the scan have %d", before.GetBytes(), total)
	}

	same, err := probe(t.Context(), root, state, &linkv1.ArchitectureProbe{Fingerprint: scan.GetFingerprint()}, log.open)
	if err != nil {
		t.Fatal(err)
	}
	if !same.GetCompared() || same.GetChangedFiles() != 0 || len(same.GetChangedPaths()) != 0 {
		t.Errorf("a probe of an unchanged checkout: %v", same)
	}
	if same.GetFilesCached() != readCount(scan) {
		t.Errorf("the probe counts %d cached files, and the scan read %d", same.GetFilesCached(), readCount(scan))
	}
	if log.total() != 0 {
		t.Errorf("the probe of a clean checkout opened %v", log.opened)
	}

	// One file edited, one added and one removed.
	writeFile(t, root, "internal/store/store.go", "package store\n\n// Open was removed.\n")
	writeFile(t, root, "internal/store/new.go", "package store\n")
	gitIn(t, root, "add", "internal/store/new.go")
	if err := os.Remove(filepath.Join(root, "docs", "architecture.md")); err != nil {
		t.Fatal(err)
	}
	writeFile(t, root, "untracked_too.go", "package main\n")
	log.reset()
	changed, err := probe(t.Context(), root, state, &linkv1.ArchitectureProbe{Fingerprint: scan.GetFingerprint()}, log.open)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"docs/architecture.md", "internal/store/new.go", "internal/store/store.go"}
	if !changed.GetCompared() || changed.GetChangedFiles() != 3 || !slices.Equal(changed.GetChangedPaths(), want) {
		t.Errorf("the probe after three changes: %v", changed)
	}
	if !changed.GetDirty() || changed.GetFingerprint() == scan.GetFingerprint() || int(changed.GetFiles()) != len(scan.GetFiles()) {
		t.Errorf("the probe after three changes: dirty %v, files %d", changed.GetDirty(), changed.GetFiles())
	}
	// The probe names the content of the one modified file and reads nothing else.
	if log.total() != 1 || log.count("internal/store/store.go") != 1 {
		t.Errorf("the probe opened %v, want the modified file once", log.opened)
	}
	if changed.GetFilesCached() != same.GetFilesCached()-2 {
		t.Errorf("the probe counts %d cached files after the changes, want %d", changed.GetFilesCached(), same.GetFilesCached()-2)
	}

	// A fingerprint that the client does not hold, and one that is no fingerprint.
	for _, fingerprint := range []string{strings.Repeat("0", 64), "../../../etc/passwd", "records", ""} {
		unknown, err := probe(t.Context(), root, state, &linkv1.ArchitectureProbe{Fingerprint: fingerprint}, openTracked)
		if err != nil {
			t.Fatal(err)
		}
		if unknown.GetCompared() || len(unknown.GetChangedPaths()) != 0 {
			t.Errorf("a probe against %q compared: %v", fingerprint, unknown)
		}
	}
	if _, err := probe(t.Context(), t.TempDir(), state, &linkv1.ArchitectureProbe{}, openTracked); err == nil {
		t.Error("a probe of a folder without Git gave no error")
	}
}

func TestProbeListsAtMostTwentyChangedPaths(t *testing.T) {
	t.Parallel()
	root := shopFixture(t)
	state := t.TempDir()
	scan := scanFixture(t, root, Options{StateDir: state})
	for i := range 27 {
		writeFile(t, root, fmt.Sprintf("extra/file%02d.go", i), "package extra\n")
	}
	gitIn(t, root, "add", "extra")
	reply, err := probe(t.Context(), root, state, &linkv1.ArchitectureProbe{Fingerprint: scan.GetFingerprint()}, openTracked)
	if err != nil {
		t.Fatal(err)
	}
	if reply.GetChangedFiles() != 27 || len(reply.GetChangedPaths()) != maxProbePaths || reply.GetChangedPaths()[0] != "extra/file00.go" {
		t.Errorf("changed %d, listed %v", reply.GetChangedFiles(), reply.GetChangedPaths())
	}
}
