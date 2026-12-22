package architecture_test

import (
	"fmt"
	"os"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/qnlbnsl/lgtm-studio/src/client/internal/architecture"
	// The analyzers of the other languages register themselves, as they do in the client. A test
	// file outside the package can import them, and every test of this folder then runs with them.
	_ "github.com/qnlbnsl/lgtm-studio/src/client/internal/architecture/langs"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// summarize writes the counts of a scan and its links between processes as lines of text.
func summarize(scan *linkv1.ArchitectureScan, detail bool) string {
	var out strings.Builder
	categories := map[string]int{}
	skipped := map[string]int{}
	languages := map[string]int{}
	var symbols, imports, references, unresolved, withProcess int
	for _, file := range scan.GetFiles() {
		categories[strings.TrimPrefix(file.GetCategory().String(), "ARCHITECTURE_FILE_CATEGORY_")]++
		if file.GetSkipped() != "" {
			skipped[file.GetSkipped()]++
		}
		if file.GetLanguage() != "" {
			languages[file.GetLanguage()]++
		}
		symbols += len(file.GetSymbols())
		imports += len(file.GetImports())
		references += len(file.GetReferences())
		for _, imp := range file.GetImports() {
			if imp.GetUnresolved() {
				unresolved++
			}
		}
		if file.GetProcess() != "" {
			withProcess++
		}
	}
	counts := func(title string, values map[string]int) {
		names := make([]string, 0, len(values))
		for name := range values {
			names = append(names, name)
		}
		sort.Strings(names)
		fmt.Fprintf(&out, "%s:", title)
		for _, name := range names {
			fmt.Fprintf(&out, " %s=%d", strings.ToLower(name), values[name])
		}
		out.WriteString("\n")
	}
	fmt.Fprintf(&out, "revision %s branch %s dirty %v partial %v seconds %d reused %d\n", scan.GetRevision(), scan.GetBranch(), scan.GetDirty(), scan.GetPartial(), scan.GetSeconds(), scan.GetFilesReused())
	fmt.Fprintf(&out, "files %d with a process %d symbols %d imports %d (unresolved %d) references %d\n", len(scan.GetFiles()), withProcess, symbols, imports, unresolved, references)
	counts("categories", categories)
	counts("languages", languages)
	counts("skipped", skipped)
	kinds, handled := map[string]int{}, map[string]int{}
	for _, endpoint := range scan.GetEndpoints() {
		kind := strings.TrimPrefix(endpoint.GetKind().String(), "ARCHITECTURE_ENDPOINT_KIND_")
		kinds[kind]++
		if endpoint.GetPath() != "" {
			handled[kind]++
		}
	}
	counts("endpoints", kinds)
	counts("endpoints with a handler", handled)
	calls, matched, crossing := map[string]int{}, map[string]int{}, map[string]int{}
	processOfEndpoint := map[string]string{}
	for _, endpoint := range scan.GetEndpoints() {
		processOfEndpoint[endpoint.GetId()] = endpoint.GetProcess()
	}
	for _, call := range scan.GetRemoteCalls() {
		kind := strings.TrimPrefix(call.GetKind().String(), "ARCHITECTURE_ENDPOINT_KIND_")
		calls[kind]++
		if call.GetEndpointId() != "" {
			matched[kind+" "+call.GetMatch()]++
			from, to := call.GetProcess(), processOfEndpoint[call.GetEndpointId()]
			if from != "" && to != "" && from != to {
				crossing[from+" -> "+to+" ("+strings.ToLower(kind)+")"]++
			}
		}
	}
	counts("remote calls", calls)
	counts("matched", matched)
	fmt.Fprintf(&out, "stores %d externals %d packages %d entry points %d screens %d\n", len(scan.GetStores()), len(scan.GetExternals()), len(scan.GetPackages()), len(scan.GetEntryPoints()), len(scan.GetScreens()))
	out.WriteString("processes:\n")
	for _, process := range scan.GetProcesses() {
		fmt.Fprintf(&out, "  %-28s %-8s %s:%d folder %s\n", process.GetId(), process.GetKind(), process.GetEntryPath(), process.GetEntryLine(), process.GetFolder())
	}
	out.WriteString("calls that cross a process boundary:\n")
	names := make([]string, 0, len(crossing))
	for name := range crossing {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		fmt.Fprintf(&out, "  %s: %d\n", name, crossing[name])
	}
	out.WriteString("gaps:\n")
	for _, gap := range scan.GetGaps() {
		fmt.Fprintf(&out, "  %s (%d): %s\n", gap.GetKind(), gap.GetCount(), gap.GetSentence())
	}
	if detail {
		out.WriteString("stores:\n")
		for _, store := range scan.GetStores() {
			fmt.Fprintf(&out, "  %s defined %s:%d uses %d\n", store.GetId(), store.GetDefinedPath(), store.GetDefinedLine(), store.GetAccessCount())
		}
		out.WriteString("externals:\n")
		for _, external := range scan.GetExternals() {
			fmt.Fprintf(&out, "  %s uses %d development %v\n", external.GetId(), external.GetUseCount(), external.GetDevelopmentOnly())
		}
		out.WriteString("endpoints:\n")
		for _, endpoint := range scan.GetEndpoints() {
			fmt.Fprintf(&out, "  %s -> %s:%d %s [%s] declared %s:%d\n", endpoint.GetId(), endpoint.GetPath(), endpoint.GetLine(), endpoint.GetSymbol(), endpoint.GetProcess(), endpoint.GetDeclaredPath(), endpoint.GetDeclaredLine())
		}
		out.WriteString("remote calls:\n")
		for _, call := range scan.GetRemoteCalls() {
			fmt.Fprintf(&out, "  %s:%d %s %s %s [%s] -> %q (%s) host %s\n", call.GetPath(), call.GetLine(), call.GetSymbol(), call.GetMethod(), call.GetAddress(), call.GetProcess(), call.GetEndpointId(), call.GetMatch(), call.GetHost())
		}
		out.WriteString("entry points:\n")
		for _, entry := range scan.GetEntryPoints() {
			fmt.Fprintf(&out, "  %s %s:%d %s (%s)\n", entry.GetKind(), entry.GetPath(), entry.GetLine(), entry.GetSymbol(), entry.GetLabel())
		}
		out.WriteString("packages:\n")
		for _, pkg := range scan.GetPackages() {
			fmt.Fprintf(&out, "  %s %s %s %s\n", pkg.GetId(), pkg.GetEcosystem(), pkg.GetName(), pkg.GetManifest())
		}
	}
	return out.String()
}

// TestScanDirectory scans the folder that LGTM_ARCH_SCAN_DIR names and logs a summary. It is
// skipped without that variable. With LGTM_ARCH_SCAN_OUT it writes the compressed scan there, and
// with LGTM_ARCH_SCAN_DETAIL it also logs every endpoint, call, store and external. With
// LGTM_ARCH_SCAN_STATE it keeps its cache in that folder, so that a second run shows the reuse.
func TestScanDirectory(t *testing.T) {
	t.Parallel()
	dir := os.Getenv("LGTM_ARCH_SCAN_DIR")
	if dir == "" {
		t.Skip("LGTM_ARCH_SCAN_DIR is not set")
	}
	started := time.Now()
	scan, err := architecture.Scan(t.Context(), dir, architecture.Options{StateDir: os.Getenv("LGTM_ARCH_SCAN_STATE")})
	if err != nil {
		t.Fatalf("scan of %s: %v", dir, err)
	}
	elapsed := time.Since(started)
	packed, err := architecture.Pack(scan, 0)
	if err != nil {
		t.Fatalf("pack: %v", err)
	}
	if out := os.Getenv("LGTM_ARCH_SCAN_OUT"); out != "" {
		if err := os.WriteFile(out, packed, 0o600); err != nil {
			t.Fatalf("write %s: %v", out, err)
		}
	}
	t.Logf("scan of %s in %.1f seconds, %d bytes compressed, analyzers for %s\n%s", dir, elapsed.Seconds(), len(packed), strings.Join(architecture.Languages(), ", "), summarize(scan, os.Getenv("LGTM_ARCH_SCAN_DETAIL") != ""))
}

// TestScanFixtureSummary logs the summary of the fixture, for a person who reads the test output.
func TestScanFixtureSummary(t *testing.T) {
	t.Parallel()
	scan, err := architecture.Scan(t.Context(), architecture.ShopFixture(t), architecture.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("\n%s", summarize(scan, true))
}
