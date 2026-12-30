package architecture

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// stable returns the bytes of a scan without the fields that differ between two runs.
func stable(t testing.TB, scan *linkv1.ArchitectureScan) []byte {
	t.Helper()
	copied := proto.Clone(scan).(*linkv1.ArchitectureScan)
	copied.ScannedAt, copied.Seconds, copied.FilesReused = nil, 0, 0
	out, err := proto.MarshalOptions{Deterministic: true}.Marshal(copied)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func paths(scan *linkv1.ArchitectureScan) []string {
	out := make([]string, 0, len(scan.GetFiles()))
	for _, file := range scan.GetFiles() {
		out = append(out, file.GetPath())
	}
	return out
}

func gapOf(scan *linkv1.ArchitectureScan, kind, word string) *linkv1.ArchitectureScanGap {
	for _, gap := range scan.GetGaps() {
		if gap.GetKind() == kind && strings.Contains(gap.GetSentence(), word) {
			return gap
		}
	}
	return nil
}

func callFrom(scan *linkv1.ArchitectureScan, symbol string) *linkv1.ArchitectureScanRemoteCall {
	for _, call := range scan.GetRemoteCalls() {
		if call.GetSymbol() == symbol {
			return call
		}
	}
	return nil
}

func TestScanListsTrackedFilesOnly(t *testing.T) {
	t.Parallel()
	root := shopFixture(t)
	scan := scanFixture(t, root, Options{})
	listed := paths(scan)
	if !slices.IsSorted(listed) {
		t.Error("the files are not in path order")
	}
	for _, absent := range []string{"build/ignored.go", "debug.log", "untracked.go"} {
		if slices.Contains(listed, absent) {
			t.Errorf("%s is ignored or untracked, and the scan lists it", absent)
		}
	}
	for _, present := range []string{".env", ".gitignore", "cmd/shopd/main.go", "docs/latest.md", "internal/api/linked.go", "web/public/logo.png", "deploy/tls/server.pem"} {
		if !slices.Contains(listed, present) {
			t.Errorf("%s is tracked, and the scan does not list it", present)
		}
	}
	packed, err := proto.Marshal(scan)
	if err != nil {
		t.Fatal(err)
	}
	for _, word := range []string{"IgnoredByGit", "UntrackedFile", "OutsideTheCheckout"} {
		if bytes.Contains(packed, []byte(word)) {
			t.Errorf("the scan holds %q, which is only in a file that it must not read", word)
		}
	}
	if scan.GetVersion() != ScanVersion || scan.GetRevision() == "" || scan.GetBranch() != "main" || scan.GetDirty() || scan.GetPartial() {
		t.Errorf("version %d revision %q branch %q dirty %v partial %v", scan.GetVersion(), scan.GetRevision(), scan.GetBranch(), scan.GetDirty(), scan.GetPartial())
	}
	if len(scan.GetFingerprint()) != 64 {
		t.Errorf("fingerprint = %q", scan.GetFingerprint())
	}
	if scan.GetScannedAt() == nil {
		t.Error("the scan has no time")
	}
}

func TestScanNeverOpensAPrivateFile(t *testing.T) {
	t.Parallel()
	root := shopFixture(t)
	log := &openLog{}
	scan := scanFixture(t, root, Options{open: log.open, StateDir: t.TempDir()})
	for _, name := range []string{".env", "deploy/tls/server.pem"} {
		file := fileOf(scan, name)
		if file == nil {
			t.Fatalf("%s is not listed", name)
		}
		if file.GetCategory() != catPrivate || file.GetSkipped() != skipPrivate {
			t.Errorf("%s: category %v, skipped %q", name, file.GetCategory(), file.GetSkipped())
		}
		if len(file.GetSymbols()) != 0 || file.GetDoc() != "" || file.GetLines() != 0 || file.GetProcess() != "" {
			t.Errorf("%s has content in the scan: %v", name, file)
		}
		if log.count(name) != 0 {
			t.Errorf("the scan opened %s %d times", name, log.count(name))
		}
	}
	if log.total() == 0 {
		t.Fatal("the log of opened files is empty, so it proves nothing")
	}
	packed, err := proto.Marshal(scan)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(packed, []byte(privateMarker)) || bytes.Contains(packed, []byte("db.shop.dev")) {
		t.Error("the scan holds text of a private file")
	}
	// The environment file holds a Go program. No process and no entry point may come from it.
	for _, entry := range scan.GetEntryPoints() {
		if entry.GetPath() == ".env" {
			t.Error("the environment file became an entry point")
		}
	}

	// A private file that changed is still not opened, neither by the scan nor by the probe.
	writeFile(t, root, ".env", "SHOP_DATABASE="+privateMarker+"-changed\n")
	log.reset()
	again := scanFixture(t, root, Options{open: log.open})
	if log.count(".env") != 0 {
		t.Errorf("the scan opened the changed environment file %d times", log.count(".env"))
	}
	if !again.GetDirty() || !slices.Contains(again.GetDirtyPaths(), ".env") {
		t.Errorf("the changed environment file is not dirty: %v", again.GetDirtyPaths())
	}
	if hash := fileOf(again, ".env").GetHash(); !strings.HasPrefix(hash, "stat:") {
		t.Errorf("the hash of the changed private file is %q, want a name from its size and its time", hash)
	}
	log.reset()
	if _, err := probe(t.Context(), root, "", &linkv1.ArchitectureProbe{}, log.open); err != nil {
		t.Fatal(err)
	}
	if log.total() != 0 {
		t.Errorf("the probe opened %v", log.opened)
	}
	// The files of the cache hold no text of a private file either.
}

func TestScanListsSymbolicLinksAndNeverFollowsThem(t *testing.T) {
	t.Parallel()
	root := shopFixture(t)
	log := &openLog{}
	scan := scanFixture(t, root, Options{open: log.open})
	for _, name := range []string{"docs/latest.md", "internal/api/linked.go"} {
		file := fileOf(scan, name)
		if file == nil || file.GetSkipped() != skipUnreadable {
			t.Errorf("%s: %v", name, file)
			continue
		}
		if len(file.GetSymbols()) != 0 || file.GetDoc() != "" {
			t.Errorf("the link %s has content: %v", name, file)
		}
		if log.count(name) != 0 {
			t.Errorf("the scan opened the link %s", name)
		}
	}
	gap := gapOf(scan, "unread", "symbolic link")
	if gap == nil || gap.GetCount() != 2 || !slices.Equal(gap.GetPaths(), []string{"docs/latest.md", "internal/api/linked.go"}) {
		t.Errorf("the gap of the links is %v", gap)
	}
	// The package api must not gain the file outside the checkout as one of its files.
	routes := fileOf(scan, "cmd/shopd/main.go")
	for _, imp := range routes.GetImports() {
		if slices.Contains(imp.GetFiles(), "internal/api/linked.go") {
			t.Error("an import leads to a symbolic link")
		}
	}
}

func TestScanSkipsBinaryAndLargeFiles(t *testing.T) {
	t.Parallel()
	root := shopFixture(t)
	writeFile(t, root, "internal/api/huge.go", "package api\n\n// "+strings.Repeat("x", 6000)+"\nfunc Huge() {}\n")
	gitIn(t, root, "add", "internal/api/huge.go")
	gitIn(t, root, "commit", "-q", "-m", "A large file")
	log := &openLog{}
	scan := scanFixture(t, root, Options{open: log.open, Limits: &linkv1.ArchitectureLimits{MaxFileBytes: 4096}})

	picture := fileOf(scan, "web/public/logo.png")
	if picture.GetCategory() != catAsset || picture.GetSkipped() != skipBinary || log.count("web/public/logo.png") != 0 {
		t.Errorf("the picture: %v, opened %d times", picture, log.count("web/public/logo.png"))
	}
	blob := fileOf(scan, "web/src/lib/blob.js")
	if blob.GetSkipped() != skipBinary || len(blob.GetSymbols()) != 0 {
		t.Errorf("the file with a zero byte: %v", blob)
	}
	if gap := gapOf(scan, "unread", "binary content"); gap == nil || !slices.Contains(gap.GetPaths(), "web/src/lib/blob.js") {
		t.Errorf("no gap for the file with binary content: %v", scan.GetGaps())
	}
	huge := fileOf(scan, "internal/api/huge.go")
	if huge.GetSkipped() != skipTooLarge || huge.GetBytes() < 6000 || len(huge.GetSymbols()) != 0 || log.count("internal/api/huge.go") != 0 {
		t.Errorf("the large file: %v, opened %d times", huge, log.count("internal/api/huge.go"))
	}
	gap := gapOf(scan, "too_large", "4096")
	if gap == nil || !slices.Equal(gap.GetPaths(), []string{"internal/api/huge.go"}) {
		t.Errorf("the gap of the large file is %v", gap)
	}
	// One file beyond the limit for a file is a gap. The scan did not stop, so it is not partial.
	if scan.GetPartial() {
		t.Error("a scan that skipped one large file is partial")
	}
}

func TestScanStopsAtItsBudgetOfFiles(t *testing.T) {
	t.Parallel()
	root := shopFixture(t)
	scan := scanFixture(t, root, Options{Limits: &linkv1.ArchitectureLimits{MaxFiles: 6}})
	read, budget := 0, 0
	for _, file := range scan.GetFiles() {
		switch file.GetSkipped() {
		case skipBudget:
			budget++
		case "", skipUnsupported, skipBinary:
			if file.GetCategory() != catAsset {
				read++
			}
		}
	}
	if read != 6 {
		t.Errorf("the scan read %d files, want 6", read)
	}
	gap := gapOf(scan, "budget", "limit of 6 files")
	if gap == nil || int(gap.GetCount()) != budget || budget == 0 {
		t.Errorf("the gap of the budget is %v, and %d files were left", gap, budget)
	}
	if len(gap.GetPaths()) > maxGapPaths {
		t.Errorf("the gap lists %d paths", len(gap.GetPaths()))
	}
	if !scan.GetPartial() {
		t.Error("a scan beyond its budget is not partial")
	}
	// Every tracked file is still listed, and product code is read before documents.
	if len(scan.GetFiles()) != len(scanFixture(t, root, Options{}).GetFiles()) {
		t.Error("the budget removed files from the list")
	}
	for _, file := range scan.GetFiles() {
		if file.GetCategory() == catDocumentation && file.GetSkipped() == "" && file.GetLines() > 0 {
			t.Errorf("the document %s was read before the code was", file.GetPath())
		}
	}

	bytesOnly := scanFixture(t, root, Options{Limits: &linkv1.ArchitectureLimits{MaxTotalBytes: 2000}})
	if gapOf(bytesOnly, "budget", "2000 bytes") == nil || !bytesOnly.GetPartial() {
		t.Errorf("a limit of bytes gave the gaps %v", bytesOnly.GetGaps())
	}
}

func TestScanStopsAtItsLimitOfTime(t *testing.T) {
	t.Parallel()
	root := shopFixture(t)
	slow := func(handle *os.Root, name string) (*os.File, error) {
		time.Sleep(300 * time.Millisecond)
		return handle.Open(name)
	}
	scan := scanFixture(t, root, Options{open: slow, Limits: &linkv1.ArchitectureLimits{MaxSeconds: 1}})
	gap := gapOf(scan, "time", "1 seconds")
	if gap == nil || gap.GetCount() == 0 {
		t.Fatalf("no gap for the time: %v", scan.GetGaps())
	}
	if !scan.GetPartial() {
		t.Error("a scan that ran out of time is not partial")
	}
	if len(scan.GetFiles()) < 40 {
		t.Errorf("only %d files are listed", len(scan.GetFiles()))
	}
}

func TestScanDistinguishesEmptyCheckoutFromUntrackedFolder(t *testing.T) {
	t.Parallel()
	root := shopFixture(t)
	nested := filepath.Join(root, "empty")
	if err := os.Mkdir(nested, 0755); err != nil {
		t.Fatal(err)
	}
	if _, err := Scan(t.Context(), nested, Options{}); !errors.Is(err, ErrNotCheckout) {
		t.Fatalf("an untracked folder inherited its parent repository: %v", err)
	}
	gitIn(t, nested, "init", "-q")
	if _, err := Scan(t.Context(), nested, Options{}); err != nil {
		t.Fatalf("empty checkout: %v", err)
	}
}

func TestScanEndsWhenItsContextEnds(t *testing.T) {
	t.Parallel()
	root := shopFixture(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Scan(ctx, root, Options{}); !errors.Is(err, context.Canceled) {
		t.Errorf("a cancelled scan returned %v", err)
	}
	if _, err := Scan(t.Context(), t.TempDir(), Options{}); !errors.Is(err, ErrNotCheckout) {
		t.Errorf("a folder without Git returned %v", err)
	}
	if _, err := Scan(t.Context(), filepath.Join(t.TempDir(), "missing"), Options{}); !errors.Is(err, ErrNotCheckout) {
		t.Errorf("a missing folder returned %v", err)
	}
}

func TestScanIsTheSameForTheSameCheckout(t *testing.T) {
	t.Parallel()
	root := shopFixture(t)
	first := stable(t, scanFixture(t, root, Options{}))
	for range 3 {
		if again := stable(t, scanFixture(t, root, Options{})); !bytes.Equal(first, again) {
			t.Fatal("two scans of one checkout differ")
		}
	}
	state := t.TempDir()
	cold := scanFixture(t, root, Options{StateDir: state})
	warm := scanFixture(t, root, Options{StateDir: state})
	if warm.GetFilesReused() == 0 {
		t.Fatal("the second scan reused nothing")
	}
	if !bytes.Equal(first, stable(t, cold)) || !bytes.Equal(first, stable(t, warm)) {
		t.Error("a scan from the cache differs from a scan without one")
	}
	// Another copy of the same commit at another path gives the same scan.
	other := stable(t, scanFixture(t, shopFixture(t), Options{}))
	if !bytes.Equal(first, other) {
		t.Error("the path of the checkout changed the scan")
	}
}

func TestScanJoinsCallsWithEndpoints(t *testing.T) {
	t.Parallel()
	scan := scanFixture(t, shopFixture(t), Options{})
	t.Logf("\n%s", summarize(scan, true))

	// A remote call that the contract declares and a Go type handles.
	place := endpointOf(scan, "rpc /shop.v1.OrderService/PlaceOrder")
	if place == nil {
		t.Fatalf("no endpoint for PlaceOrder: %v", scan.GetEndpoints())
	}
	if place.GetPath() != "internal/rpc/order_service.go" || place.GetSymbol() != "PlaceOrder" || place.GetDeclaredPath() != "proto/shop/v1/shop.proto" || place.GetDeclaredLine() != 12 {
		t.Errorf("PlaceOrder: %v", place)
	}
	if place.GetProcess() != "shopd" || place.GetDoc() != "Place one order." {
		t.Errorf("PlaceOrder: process %q, doc %q", place.GetProcess(), place.GetDoc())
	}
	// A declared call that nothing handles stays, without a handler.
	if watch := endpointOf(scan, "rpc /shop.v1.OrderService/WatchOrders"); watch == nil || watch.GetPath() != "" || watch.GetDeclaredPath() == "" {
		t.Errorf("WatchOrders: %v", watch)
	}
	// The generated file with the same method names is no handler.
	for _, endpoint := range scan.GetEndpoints() {
		if strings.HasPrefix(endpoint.GetPath(), "gen/") || strings.HasPrefix(endpoint.GetPath(), "vendor/") {
			t.Errorf("an endpoint is answered by generated or vendored code: %v", endpoint)
		}
		if endpoint.GetAddress() == "/vendored/never" {
			t.Error("an address of vendored code is an endpoint")
		}
	}

	restock := callFrom(scan, "Restock")
	if restock == nil || restock.GetEndpointId() != place.GetId() || restock.GetMatch() != matchExact || restock.GetProcess() != "shop-agent" {
		t.Errorf("the call of Restock: %v", restock)
	}
	found := callFrom(scan, "Found")
	if found == nil || found.GetEndpointId() != "http POST /api/orders" || found.GetMatch() != matchExact {
		t.Errorf("the call of Found: %v", found)
	}
	returned := callFrom(scan, "Returned")
	if returned == nil || returned.GetEndpointId() != "http DELETE /api/orders/{id}" || returned.GetMatch() != matchPattern {
		t.Errorf("the call of Returned: %v", returned)
	}
	lost := callFrom(scan, "Lost")
	if lost == nil || lost.GetEndpointId() != "" || lost.GetMatch() != matchNone {
		t.Errorf("the call of Lost reaches nothing in the checkout: %v", lost)
	}
	mail := callFrom(scan, "OrderPlaced")
	if mail == nil || mail.GetHost() != "api.mailer.dev" || mail.GetEndpointId() != "" {
		t.Errorf("the call to the mail host: %v", mail)
	}

	// The typed messages of the server reach the function of the agent that handles them.
	reindex := endpointOf(scan, "message shop.v1.WorkerCall.reindex")
	if reindex == nil || reindex.GetPath() != "internal/agent/agent.go" || reindex.GetSymbol() != "dispatch" || reindex.GetProcess() != "shop-agent" || reindex.GetDeclaredPath() != "proto/shop/v1/shop.proto" {
		t.Errorf("the arm reindex: %v", reindex)
	}
	if send := callFrom(scan, "SendReindex"); send == nil || send.GetEndpointId() != reindex.GetId() || send.GetMatch() != matchExact || send.GetProcess() != "shopd" {
		t.Errorf("the call of SendReindex: %v", send)
	}
	if ping := endpointOf(scan, "message shop.v1.WorkerCall.ping"); ping == nil || ping.GetSymbol() != "dispatch" {
		t.Errorf("the arm ping, which a getter check handles: %v", ping)
	}
	// An arm that nothing sends and nothing handles is an ordinary field.
	if endpointOf(scan, "message shop.v1.WorkerCall.unused") != nil {
		t.Error("the unused arm is an endpoint")
	}
	if endpointOf(scan, "command migrate") == nil || endpointOf(scan, "command version") == nil {
		t.Errorf("the commands of shopd are missing: %v", scan.GetEndpoints())
	}
	ids := map[string]bool{}
	for _, endpoint := range scan.GetEndpoints() {
		if ids[endpoint.GetId()] {
			t.Errorf("two endpoints have the identifier %q", endpoint.GetId())
		}
		ids[endpoint.GetId()] = true
	}
}

func TestScanFindsStoresAndExternals(t *testing.T) {
	t.Parallel()
	scan := scanFixture(t, shopFixture(t), Options{})
	orders := storeOf(scan, "table orders")
	if orders == nil || orders.GetKind() != "table" || orders.GetName() != "orders" {
		t.Fatalf("the table orders: %v (all: %v)", orders, scan.GetStores())
	}
	if orders.GetDefinedPath() != "internal/store/migrations/001_init.sql" || orders.GetDefinedLine() != 7 {
		t.Errorf("orders is defined at %s:%d", orders.GetDefinedPath(), orders.GetDefinedLine())
	}
	var reads, writes int
	for _, access := range orders.GetAccesses() {
		if access.GetWrite() {
			writes++
		} else {
			reads++
		}
		if access.GetPath() == "" || access.GetLine() == 0 {
			t.Errorf("an access without a place: %v", access)
		}
	}
	if reads == 0 || writes == 0 || int(orders.GetAccessCount()) != len(orders.GetAccesses()) {
		t.Errorf("orders: %d reads, %d writes, count %d", reads, writes, orders.GetAccessCount())
	}
	if storeOf(scan, "table customers") == nil || storeOf(scan, "table payments") == nil {
		t.Errorf("the stores are %v", scan.GetStores())
	}
	// A table that only a test names, and one that only a document names, are no stores.
	for _, absent := range []string{"table test_only_table", "table imaginary_table"} {
		if storeOf(scan, absent) != nil {
			t.Errorf("%q is a store", absent)
		}
	}

	driver := externalOf(scan, "go:github.com/jackc/pgx/v5")
	if driver == nil || driver.GetKind() != "package" || driver.GetName() != "github.com/jackc/pgx/v5" || driver.GetDevelopmentOnly() || driver.GetUseCount() != 1 {
		t.Errorf("the database driver: %v", driver)
	}
	if host := externalOf(scan, "host:api.mailer.dev"); host == nil || host.GetKind() != "host" || len(host.GetUses()) != 1 || host.GetUses()[0].GetPath() != "internal/notify/notify.go" {
		t.Errorf("the mail host: %v", host)
	}
	if program := externalOf(scan, "program:lpr"); program == nil || program.GetKind() != "program" {
		t.Errorf("the printer program: %v", program)
	}
	for _, external := range scan.GetExternals() {
		if strings.Contains(external.GetId(), "net/http") || strings.Contains(external.GetId(), "example.com/shop") {
			t.Errorf("%q is no package outside the repository", external.GetId())
		}
	}
}

func TestScanFindsProcessesAndTheirFiles(t *testing.T) {
	t.Parallel()
	scan := scanFixture(t, shopFixture(t), Options{})
	server := processOf(scan, "shopd")
	if server == nil || server.GetKind() != "server" || server.GetEntryPath() != "cmd/shopd/main.go" || server.GetEntryLine() == 0 {
		t.Fatalf("the server: %v (all: %v)", server, scan.GetProcesses())
	}
	agent := processOf(scan, "shop-agent")
	if agent == nil || agent.GetKind() != "client" || agent.GetEntryPath() != "cmd/shop-agent/main.go" {
		t.Errorf("the agent: %v", agent)
	}
	if web := processOf(scan, "web"); web == nil || web.GetKind() != "website" || web.GetEntryPath() != "web/src/main.tsx" || web.GetFolder() != "web" {
		t.Errorf("the website: %v", web)
	}
	websites := 0
	for _, process := range scan.GetProcesses() {
		if process.GetKind() == "website" {
			websites++
		}
	}
	if websites != 1 {
		t.Errorf("the one website is %d processes: %v", websites, scan.GetProcesses())
	}
	for name, want := range map[string]string{
		"internal/api/routes.go":  "shopd",
		"internal/store/store.go": "shopd",
		"internal/link/send.go":   "shopd",
		"internal/agent/agent.go": "shop-agent",
		"cmd/shop-agent/main.go":  "shop-agent",
		"web/src/lib/api.ts":      "web",
		"gen/shopv1/shop.pb.go":   "",
		"legacy/old_api.go":       "",
		"README.md":               "",
	} {
		if got := fileOf(scan, name).GetProcess(); got != want {
			t.Errorf("%s belongs to %q, want %q", name, got, want)
		}
	}
	if !slices.Contains(fileOf(scan, "cmd/shopd/main.go").GetHints(), hintEntry) {
		t.Error("the entry file of the server lacks the hint entry")
	}
	if !slices.Contains(fileOf(scan, "legacy/old_api.go").GetHints(), hintDeprecated) {
		t.Error("the retired file lacks the hint deprecated")
	}
	kinds := map[string]int{}
	for _, entry := range scan.GetEntryPoints() {
		kinds[entry.GetKind()+" "+entry.GetPath()]++
	}
	if kinds["program cmd/shopd/main.go"] != 1 || kinds["server cmd/shopd/main.go"] != 1 || kinds["program cmd/shop-agent/main.go"] != 1 {
		t.Errorf("the entry points are %v", kinds)
	}
	var module *linkv1.ArchitectureScanPackage
	for _, pkg := range scan.GetPackages() {
		if pkg.GetEcosystem() == "go" {
			module = pkg
		}
	}
	if module == nil || module.GetName() != "example.com/shop" || module.GetManifest() != "go.mod" || module.GetId() == "" {
		t.Fatalf("the packages are %v", scan.GetPackages())
	}
	if got := fileOf(scan, "internal/api/routes.go").GetPackage(); got != module.GetId() {
		t.Errorf("routes.go is in the package %q", got)
	}
}

func TestScanResolvesImportsAndReferences(t *testing.T) {
	t.Parallel()
	scan := scanFixture(t, shopFixture(t), Options{})
	main := fileOf(scan, "cmd/shopd/main.go")
	leads := map[string][]string{}
	for _, imp := range main.GetImports() {
		leads[imp.GetSpec()] = imp.GetFiles()
		if imp.GetUnresolved() {
			t.Errorf("the import %s is unresolved", imp.GetSpec())
		}
	}
	if !slices.Equal(leads["example.com/shop/internal/api"], []string{"internal/api/orders.go", "internal/api/routes.go"}) {
		t.Errorf("the import of api leads to %v", leads["example.com/shop/internal/api"])
	}
	if !slices.Equal(leads["example.com/shop/internal/store"], []string{"internal/store/store.go"}) {
		t.Errorf("the import of store leads to %v, want the one file that is no test", leads["example.com/shop/internal/store"])
	}
	// main calls api.Register, which routes.go defines.
	found := false
	for _, reference := range main.GetReferences() {
		if reference.GetName() == "Register" && reference.GetFile() == "internal/api/routes.go" && !reference.GetByName() {
			found = true
		}
	}
	if !found {
		t.Errorf("no reference from main to api.Register: %v", main.GetReferences())
	}
	// A function of the same package in another file.
	routes := fileOf(scan, "internal/api/routes.go")
	sibling := false
	for _, reference := range routes.GetReferences() {
		if reference.GetFile() == "internal/api/orders.go" {
			sibling = true
		}
	}
	if !sibling {
		t.Errorf("no reference from routes.go to the handlers in orders.go: %v", routes.GetReferences())
	}
	shop := fileOf(scan, "proto/shop/v1/shop.proto")
	for _, imp := range shop.GetImports() {
		switch imp.GetSpec() {
		case "shop/v1/money.proto":
			if !slices.Equal(imp.GetFiles(), []string{"proto/shop/v1/money.proto"}) {
				t.Errorf("money.proto leads to %v", imp.GetFiles())
			}
		case "google/protobuf/timestamp.proto":
			if imp.GetExternal() != "proto:google/protobuf" {
				t.Errorf("timestamp.proto leads to %q", imp.GetExternal())
			}
		}
	}
	if doc := fileOf(scan, "internal/api/routes.go").GetDoc(); doc != "Package api answers the web addresses of the shop." {
		t.Errorf("the sentence of routes.go is %q", doc)
	}
	if title := fileOf(scan, "docs/architecture.md").GetDoc(); title != "How the shop is built" {
		t.Errorf("the title of the document is %q", title)
	}
	if signature := fileOf(scan, "internal/api/routes.go").GetSignature(); signature == "" {
		t.Error("a parsed file has no signature")
	}
}

func TestScanNamesWhatItCannotRead(t *testing.T) {
	t.Parallel()
	scan := scanFixture(t, shopFixture(t), Options{})
	if AnalyzerFor(LangPython) == nil {
		gap := gapOf(scan, "unsupported_language", "python")
		if gap == nil || gap.GetCount() != 2 || !slices.Contains(gap.GetPaths(), "worker/worker.py") {
			t.Errorf("the gap of Python is %v", gap)
		}
		if worker := fileOf(scan, "worker/worker.py"); worker.GetSkipped() != skipUnsupported || worker.GetLines() == 0 || worker.GetLanguage() != LangPython {
			t.Errorf("worker.py: %v", worker)
		}
	}
	for _, gap := range scan.GetGaps() {
		if gap.GetSentence() == "" || !strings.HasSuffix(gap.GetSentence(), ".") || len(gap.GetPaths()) > maxGapPaths {
			t.Errorf("the gap %v is no sentence or lists too many paths", gap)
		}
	}
}

func TestScanScreensTheSentencesOfComments(t *testing.T) {
	t.Parallel()
	root := shopFixture(t)
	screen := func(text []byte) ([]byte, error) {
		return bytes.ReplaceAll(text, []byte("web addresses"), []byte("[masked]")), nil
	}
	scan := scanFixture(t, root, Options{Screen: screen})
	if doc := fileOf(scan, "internal/api/routes.go").GetDoc(); doc != "Package api answers the [masked] of the shop." {
		t.Errorf("the sentence was not screened: %q", doc)
	}
	refuse := func([]byte) ([]byte, error) { return nil, errors.New("refused") }
	scan = scanFixture(t, root, Options{Screen: refuse})
	if doc := fileOf(scan, "internal/api/routes.go").GetDoc(); doc != "" {
		t.Errorf("a sentence that the filter refused stayed: %q", doc)
	}
}

func TestPackShrinksAResultToItsLimit(t *testing.T) {
	t.Parallel()
	scan := scanFixture(t, shopFixture(t), Options{})
	whole, err := Pack(scan, 0)
	if err != nil {
		t.Fatal(err)
	}
	back, err := Unpack(whole)
	if err != nil {
		t.Fatal(err)
	}
	if !proto.Equal(scan, back) {
		t.Error("a packed scan does not unpack to itself")
	}
	small, err := Pack(scan, len(whole)*2/3)
	if err != nil {
		t.Fatalf("the scan does not fit two thirds of its size: %v", err)
	}
	if len(small) > len(whole)*2/3 {
		t.Errorf("the packed scan has %d bytes, more than its limit", len(small))
	}
	cut, err := Unpack(small)
	if err != nil {
		t.Fatal(err)
	}
	if !cut.GetPartial() || gapOf(cut, "budget", "result") == nil {
		t.Errorf("a shortened result does not say so: partial %v, gaps %v", cut.GetPartial(), cut.GetGaps())
	}
	if len(cut.GetFiles()) != len(scan.GetFiles()) {
		t.Error("a shortened result lost files from its list")
	}
	if _, err := Pack(scan, 64); err == nil {
		t.Error("a scan fits 64 bytes")
	}
	if _, err := Unpack([]byte("not gzip")); err == nil {
		t.Error("text unpacked as a scan")
	}
}

func TestScanRunsNoProgramOfTheRepository(t *testing.T) {
	t.Parallel()
	root := shopFixture(t)
	base := filepath.Dir(root)
	marker := filepath.Join(base, "a-program-ran")
	bait := filepath.Join(base, "bait.sh")
	if err := os.WriteFile(bait, []byte("#!/bin/sh\ntouch '"+marker+"'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	// The settings of the checkout name a program for the file system monitor and for the pager,
	// and the checkout has a hook. Plain Git would start them.
	gitIn(t, root, "config", "core.fsmonitor", bait)
	gitIn(t, root, "config", "core.pager", bait)
	for _, hook := range []string{"post-index-change", "pre-commit", "post-checkout"} {
		if err := os.WriteFile(filepath.Join(root, ".git", "hooks", hook), []byte("#!/bin/sh\ntouch '"+marker+"'\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	gitIn(t, root, "status", "--porcelain")
	if _, err := os.Stat(marker); err != nil {
		t.Log("plain Git did not start the bait on this machine, so the test proves less")
	}
	_ = os.Remove(marker)

	writeFile(t, root, "README.md", "# Shop\n\nEdited.\n")
	state := t.TempDir()
	scan := scanFixture(t, root, Options{StateDir: state})
	if _, err := probe(t.Context(), root, state, &linkv1.ArchitectureProbe{Fingerprint: scan.GetFingerprint()}, openTracked); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(marker); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the scan started a program that the checkout names: %v", err)
	}
	// The scan wrote nothing into the checkout: no file, and no change of the index.
	status := gitIn(t, root, "-c", "core.fsmonitor=false", "status", "--porcelain", "--ignored")
	for _, line := range strings.Split(strings.TrimSpace(status), "\n") {
		switch strings.TrimSpace(line) {
		case "M README.md", "?? untracked.go", "!! build/", "!! debug.log":
		default:
			t.Errorf("the checkout has the unexpected change %q", line)
		}
	}
}

// smallCheckout commits a few files into a new repository.
func smallCheckout(t *testing.T, files map[string]string) string {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for name, content := range files {
		writeFile(t, root, name, content)
	}
	gitIn(t, root, "init", "-q", "-b", "main")
	gitIn(t, root, "add", "-A")
	gitIn(t, root, "commit", "-q", "-m", "A small program")
	return root
}

func TestAProductFileNeverUsesADefinitionOfATestFile(t *testing.T) {
	t.Parallel()
	root := smallCheckout(t, map[string]string{
		"go.mod":       "module example.com/small\n\ngo 1.24\n",
		"a/run.go":     "package a\n\ntype sink interface {\n\tShutdown()\n\tFlushAll()\n}\n\n// Run uses a sink.\nfunc Run(s sink) {\n\ts.Shutdown()\n\ts.FlushAll()\n\tprepare()\n\tonlyInTests()\n}\n",
		"a/real.go":    "package a\n\ntype real struct{}\n\nfunc (real) FlushAll() {}\n\nfunc prepare() {}\n",
		"a/a_test.go":  "package a\n\nimport \"testing\"\n\ntype fake struct{}\n\nfunc (fake) Shutdown() {}\n\nfunc (fake) FlushAll() {}\n\nfunc onlyInTests() {}\n\nfunc prepare2() {}\n\nfunc TestRun(t *testing.T) {\n\tRun(fake{})\n\tprepare()\n}\n",
		"a/b_test.go":  "package a\n\nfunc helper() { onlyInTests() }\n",
		"cmd/tool.go":  "package main\n\nfunc main() {}\n",
		"README.md":    "# Small\n",
		"a/zz_test.go": "package a\n",
	})
	scan := scanFixture(t, root, Options{})
	targets := map[string]string{}
	for _, reference := range fileOf(scan, "a/run.go").GetReferences() {
		targets[reference.GetName()] = reference.GetFile()
		if strings.HasSuffix(reference.GetFile(), "_test.go") {
			t.Errorf("run.go uses %s of the test file %s", reference.GetName(), reference.GetFile())
		}
	}
	// The method that a product file and a test file both define leads to the product file.
	if targets["FlushAll"] != "a/real.go" || targets["prepare"] != "a/real.go" {
		t.Errorf("the references of run.go are %v", targets)
	}
	// The names that only test files define lead nowhere.
	if _, found := targets["Shutdown"]; found {
		t.Errorf("Shutdown is defined only in a test file, and run.go leads to %s", targets["Shutdown"])
	}
	if _, found := targets["onlyInTests"]; found {
		t.Errorf("onlyInTests is defined only in a test file, and run.go leads to %s", targets["onlyInTests"])
	}
	// A test file may use both.
	fromTest := map[string]string{}
	for _, reference := range fileOf(scan, "a/b_test.go").GetReferences() {
		fromTest[reference.GetName()] = reference.GetFile()
	}
	if fromTest["onlyInTests"] != "a/a_test.go" {
		t.Errorf("the references of the test file are %v", fromTest)
	}
}

func TestOnlyProgramsOfTheProductAreProcesses(t *testing.T) {
	t.Parallel()
	root := smallCheckout(t, map[string]string{
		"go.mod":                    "module example.com/small\n\ngo 1.24\n",
		"cmd/smalld/main.go":        "package main\n\nfunc main() {}\n",
		"scripts/release/main.go":   "package main\n\nfunc main() {}\n",
		"tools/gen/main.go":         "package main\n\nfunc main() {}\n",
		"deploy/test/relay/main.go": "package main\n\nfunc main() {}\n",
		"hack/fix.go":               "package main\n\nfunc main() {}\n",
		"internal/mockups/serve.go": "package mockups\n\n// Serve answers.\nfunc Serve() {}\n",
	})
	scan := scanFixture(t, root, Options{})
	if len(scan.GetProcesses()) != 1 || scan.GetProcesses()[0].GetId() != "smalld" {
		t.Errorf("the processes are %v, want the one program of the product", scan.GetProcesses())
	}
	// A tool stays an entry point, with the hint script on its file.
	entries := map[string]bool{}
	for _, entry := range scan.GetEntryPoints() {
		entries[entry.GetPath()] = true
	}
	for _, name := range []string{"scripts/release/main.go", "tools/gen/main.go", "deploy/test/relay/main.go", "hack/fix.go"} {
		if !entries[name] {
			t.Errorf("%s is no entry point: %v", name, scan.GetEntryPoints())
		}
		file := fileOf(scan, name)
		if !slices.Contains(file.GetHints(), hintScript) || file.GetProcess() != "" {
			t.Errorf("%s: hints %v, process %q", name, file.GetHints(), file.GetProcess())
		}
	}
	if file := fileOf(scan, "internal/mockups/serve.go"); file.GetCategory() != catCode || len(file.GetHints()) != 0 {
		t.Errorf("the product package mockups: category %v, hints %v", file.GetCategory(), file.GetHints())
	}
}

func TestReadingPublishesBoundedImportFacts(t *testing.T) {
	t.Parallel()
	var sawEntry, sawImport bool
	var mu sync.Mutex
	scanFixture(t, shopFixture(t), Options{Progress: func(p Progress) {
		if p.Step != StepReading || p.Preview == nil {
			return
		}
		mu.Lock()
		defer mu.Unlock()
		if len(p.Preview.Files) > 12 {
			t.Error("too many preview files")
		}
		for _, file := range p.Preview.Files {
			if len(file.Imports) > 2 || file.Path == ".env" {
				t.Errorf("unexpected preview: %v", file)
			}
			sawEntry = sawEntry || file.EntryPoint
			sawImport = sawImport || len(file.Imports) > 0
		}
	}})
	if !sawEntry || !sawImport {
		t.Fatalf("entry %t, import %t", sawEntry, sawImport)
	}
}

func TestScanUsesOnlySourceContracts(t *testing.T) {
	t.Parallel()
	const live = "src/v1/link.proto"
	const draft = ".plans/v1/link.proto"
	root := smallCheckout(t, map[string]string{
		"src/tests.ts":         "import { TestService } from './api/tests'",
		"src/test.js":          "import { test } from 'node:test'",
		"docs/specs/readme.md": "# Guide",
		live:                   "package shop.v1; message WorkerCall { oneof kind { Ping ping = 1; } }",
		draft:                  "package shop.v1; message WorkerCall { oneof kind { Ping ping = 1; Old old = 2; } }",
		"docs/old.proto":       "service Old { rpc Obsolete(Request) returns (Response); }",
		"api.proto":            `import "v1/link.proto";`,
		"send.go": `package shop
import "shop/v1"
func Ping() { send(&v1.WorkerCall_Ping{Ping: nil}) }
func Old() { send(&v1.WorkerCall_Old{Old: nil}) }
`,
	})
	opts := Options{StateDir: t.TempDir()}
	for pass := range 2 {
		scan := scanFixture(t, root, opts)
		if pass == 1 && scan.FilesReused == 0 {
			t.Fatal("the second scan read no cached files")
		}
		for name, want := range map[string]linkv1.ArchitectureFileCategory{
			"src/tests.ts": catCode, "src/test.js": catTest, "docs/specs/readme.md": catDocumentation,
			live: catCode, draft: catDocumentation,
		} {
			if got := fileOf(scan, name).GetCategory(); got != want {
				t.Errorf("%s has category %v, want %v", name, got, want)
			}
		}
		if imports := fileOf(scan, "api.proto").GetImports(); len(imports) != 1 || !slices.Equal(imports[0].Files, []string{live}) {
			t.Errorf("import resolved to %v", imports)
		}
		if len(scan.Endpoints) != 1 || scan.Endpoints[0].DeclaredPath != live {
			t.Errorf("endpoints = %v", scan.Endpoints)
		}
		if call := callFrom(scan, "Ping"); call == nil || call.EndpointId != "message shop.v1.WorkerCall.ping" {
			t.Errorf("live call = %v", call)
		}
		if call := callFrom(scan, "Old"); call == nil || call.EndpointId != "" || call.Match != matchNone {
			t.Errorf("draft-only call = %v", call)
		}
	}
}

func TestScanServiceNamesAndDrafts(t *testing.T) {
	t.Parallel()
	for _, plans := range []string{"proto/acme/plans/v1/plans.proto", ".plans/unused.proto"} {
		root := smallCheckout(t, map[string]string{
			plans:                          "package acme.plans.v1; service PlanService { rpc List(PlanRequest) returns (Plans); }",
			"proto/orders.proto":           "package acme.orders.v1; service OrderService { rpc List(OrderRequest) returns (Orders); }",
			"client.ts":                    "export function plans() { return clients.plans.list({}) }\nexport function orders() { return clients.orders.list({}) }",
			"internal/docs/spec/render.go": "package spec\nimport \"net/http\"\nfunc Register() { http.HandleFunc(\"/render\", render) }",
		})
		scan := scanFixture(t, root, Options{})
		want := "rpc /acme.plans.v1.PlanService/List"
		if strings.HasPrefix(plans, ".") {
			want = ""
		}
		for symbol, id := range map[string]string{"plans": want, "orders": "rpc /acme.orders.v1.OrderService/List"} {
			if call := callFrom(scan, symbol); call == nil || call.EndpointId != id {
				t.Errorf("%s: %s = %v, want %q", plans, symbol, call, id)
			}
		}
		if ep := endpointOf(scan, "http /render"); ep == nil {
			t.Errorf("the product route is missing: %s", endpointIDs(scan))
		}
	}
}

func TestScanContractEvidence(t *testing.T) {
	t.Parallel()
	const service = "service Catalog { rpc Read(Request) returns (Response); }"
	root := smallCheckout(t, map[string]string{
		"api.proto":                   `import "plans/public.proto";`,
		"src/client.ts":               `import "../docs/client.proto";`,
		"docs/client.proto":           "service Client { rpc Load(Request) returns (Result); }",
		"src/client.test.ts":          `import "../drafts/unused.proto";`,
		"plans/public.proto":          `import "docs/types.proto";`,
		"docs/types.proto":            service,
		".planning/internal.proto":    "service Generated { rpc Get(Query) returns (Result); }",
		"gen/internal.pb.go":          "// Code generated by protoc-gen-go. DO NOT EDIT.\n// source: .planning/internal.proto\npackage generated",
		"docs/example.proto":          `import "drafts/unused.proto";`,
		"drafts/unused.proto":         "service Unused { rpc Post(Query) returns (Result); }",
		".plans/trial/shop.proto":     "service Trial { rpc Buy(Query) returns (Result); }",
		".plans/trial/gen/shop.pb.go": "// source: .plans/trial/shop.proto\npackage trial",
		"docs/gen/unused.pb.go":       "// source: drafts/unused.proto\npackage example",
		"drafts/gen/unused.pb.go":     "// source: drafts/unused.proto\npackage draft",
	})
	opts := Options{StateDir: t.TempDir()}
	for range 2 {
		scan := scanFixture(t, root, opts)
		for _, name := range []string{"plans/public.proto", "docs/types.proto", "docs/client.proto", ".planning/internal.proto"} {
			if got := fileOf(scan, name).GetCategory(); got != catCode {
				t.Errorf("%s = %s", name, got)
			}
		}
		for _, name := range []string{".plans/trial/shop.proto", "drafts/unused.proto"} {
			if got := fileOf(scan, name).GetCategory(); got != catDocumentation {
				t.Errorf("%s = %s", name, got)
			}
		}
		want := map[string]string{
			"rpc /Catalog/Read":  "docs/types.proto",
			"rpc /Client/Load":   "docs/client.proto",
			"rpc /Generated/Get": ".planning/internal.proto",
		}
		if len(scan.Endpoints) != len(want) {
			t.Errorf("endpoints = %v", scan.Endpoints)
		}
		for id, name := range want {
			if got := endpointOf(scan, id).GetDeclaredPath(); got != name {
				t.Errorf("%s declared by %q, want %q", id, got, name)
			}
		}
	}
}

func TestScanServiceAcrossPackages(t *testing.T) {
	t.Parallel()
	const live = "rpc /shop.v1.Shop/GetOrder"
	for _, tc := range []struct{ service, want string }{
		{"Shop", live},
		{"OtherShop", ""},
	} {
		root := smallCheckout(t, map[string]string{
			"api/shop.proto":    "package shop.v1; service Shop { rpc GetOrder(Request) returns (Order); }",
			"drafts/shop.proto": "package shop.v0; service " + tc.service + " { rpc GetOrder(Request) returns (Order); }",
			"client.ts":         "export function load() { return client.getOrder({}) }",
		})
		scan := scanFixture(t, root, Options{})
		if call := callFrom(scan, "load"); call == nil || call.EndpointId != tc.want {
			t.Errorf("draft service %s: call = %v, want %q", tc.service, call, tc.want)
		}
	}
}
