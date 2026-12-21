package langs

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/qnlbnsl/lgtm-studio/src/client/internal/architecture"
)

// fixtureRepo reads the files of the fixture application of the engine that this package
// analyzes, or skips the test when the fixture is not in the checkout.
func fixtureRepo(t *testing.T) *fakeRepo {
	t.Helper()
	root := filepath.Join("..", "testdata", "shop")
	if _, err := os.Stat(root); err != nil {
		t.Skipf("the fixture application is not in this checkout: %v", err)
	}
	files := map[string]string{}
	err := filepath.WalkDir(root, func(name string, entry os.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		relative, err := filepath.Rel(root, name)
		if err != nil {
			return err
		}
		relative = filepath.ToSlash(relative)
		language := architecture.LanguageOf(relative)
		base := filepath.Base(relative)
		if _, mine := Resolvers()[language]; !mine && language != architecture.LangShell && base != "package.json" && base != "requirements.txt" && base != "index.html" && !strings.HasSuffix(base, ".css") {
			return nil
		}
		content, err := os.ReadFile(name)
		if err != nil {
			return err
		}
		files[relative] = string(content)
		return nil
	})
	if err != nil {
		t.Fatalf("reading the fixture: %v", err)
	}
	if len(files) == 0 {
		t.Skip("the fixture holds no file of the languages of this package")
	}
	return newRepo(files)
}

func TestFixtureWebsite(t *testing.T) {
	t.Parallel()
	repo := fixtureRepo(t)
	for _, name := range repo.Files() {
		if facts := repo.Facts(name); facts != nil {
			checkFacts(t, name, facts)
		}
	}
	need := func(name string) *architecture.FileFacts {
		t.Helper()
		facts := repo.Facts(name)
		if facts == nil {
			t.Skipf("the fixture has no %s", name)
		}
		return facts
	}
	api := need("web/src/lib/api.ts")
	if api.Doc == "" {
		t.Errorf("the calls of the website have no sentence")
	}
	wantImport(t, api, "./client", "", "createClient")
	wantSymbol(t, api, "Order", "interface", true)
	wantSymbol(t, api, "listOrders", "function", true)
	if list := wantCall(t, api, "http", "GET", "/api/orders"); list.Symbol != "listOrders" {
		t.Errorf("the list is called in %q", list.Symbol)
	}
	wantCall(t, api, "http", "POST", "/api/orders")
	if cancel := wantCall(t, api, "http", "DELETE", "/api/orders/:x"); cancel.Symbol != "cancelOrder" {
		t.Errorf("the cancel is called in %q", cancel.Symbol)
	}
	place := wantCall(t, api, "rpc", "", "orders.placeOrder")
	wantKeys(t, "orders.placeOrder", place.Keys, architecture.RPCServiceKey("OrderService", "placeOrder"), architecture.RPCStemKey("orders", "placeOrder"), architecture.RPCMethodKey("placeOrder"))

	main := need("web/src/main.tsx")
	if entry := wantEntry(t, main, "program"); entry.Label != "App" {
		t.Errorf("the start of the website is %+v", *entry)
	}
	wantImport(t, main, "./screens/Orders", "", "Orders")
	wantImport(t, main, "./styles.css", "")
	wantSymbol(t, main, "App", "component", false)

	orders := need("web/src/screens/Orders.tsx")
	wantScreen(t, orders, "", "Orders")
	if screen := wantSymbol(t, orders, "Orders", "component", true); screen.Doc == "" {
		t.Errorf("the screen of the orders has no sentence")
	}
	wantUse(t, orders, "Orders", "../lib/api", "listOrders")
	wantUse(t, orders, "Orders", "../lib/api", "cancelOrder")
	checkout := need("web/src/screens/Checkout.tsx")
	wantScreen(t, checkout, "", "Checkout")
	wantStore(t, checkout, "browser", "localStorage:shop.lastCustomer", true)
	if test := repo.Facts("web/src/screens/Orders.test.tsx"); test != nil {
		wantHint(t, test, "test")
		if len(test.Screens) != 0 || len(test.Entries) != 0 {
			t.Errorf("the test of a screen is a screen: %+v", test)
		}
	}

	packages := npm.Prepare(repo)
	var web *architecture.PackageFact
	for at := range packages {
		if packages[at].Folder == "web" {
			web = &packages[at]
		}
	}
	if web == nil {
		t.Fatalf("the package of the website is missing: %+v", packages)
	}
	if web.Name != "shop-web" || web.Manifest != "web/package.json" || len(web.Entries) != 1 || web.Entries[0].Path != "web/src/main.tsx" || web.Entries[0].Kind != "website" {
		t.Errorf("the package of the website is %+v", *web)
	}
	resolutions := []struct {
		from, spec string
		files      []string
		external   string
	}{
		{"web/src/main.tsx", "./screens/Orders", []string{"web/src/screens/Orders.tsx"}, ""},
		{"web/src/main.tsx", "./styles.css", []string{"web/src/styles.css"}, ""},
		{"web/src/screens/Orders.tsx", "../lib/api", []string{"web/src/lib/api.ts"}, ""},
		{"web/src/lib/api.ts", "./client", []string{"web/src/lib/client.ts"}, ""},
		{"web/src/main.tsx", "preact", nil, "npm:preact"},
		{"web/src/screens/Orders.tsx", "preact/hooks", nil, "npm:preact"},
		{"web/vite.config.ts", "vite", nil, "npm:vite"},
	}
	for _, c := range resolutions {
		if !repo.Has(c.from) {
			continue
		}
		got := npm.Resolve(repo, c.from, architecture.Import{Spec: c.spec})
		if !slices.Equal(got.Files, c.files) || got.External != c.external || got.Unresolved {
			t.Errorf("%s from %s leads to %+v, want %v %q", c.spec, c.from, got, c.files, c.external)
		}
	}
	// Every import of the website resolves to a file or to a package from outside.
	for _, name := range repo.Files() {
		facts := repo.Facts(name)
		if facts == nil || !strings.HasPrefix(name, "web/") {
			continue
		}
		for _, imp := range facts.Imports {
			if got := npm.Resolve(repo, name, imp); got.Unresolved || len(got.Files) == 0 && got.External == "" {
				t.Errorf("%s: the import %s leads to %+v", name, imp.Spec, got)
			}
		}
	}
}

func TestFixtureWorker(t *testing.T) {
	t.Parallel()
	repo := fixtureRepo(t)
	worker := repo.Facts("worker/worker.py")
	if worker == nil {
		t.Skip("the fixture has no worker of Python")
	}
	if worker.Doc != "The worker of the shop." {
		t.Errorf("the sentence of the worker is %q", worker.Doc)
	}
	wantImport(t, worker, "requests", "requests")
	wantImport(t, worker, "tasks", "", "unpaid_orders")
	if remind := wantSymbol(t, worker, "remind", "function", true); remind.Doc == "" {
		t.Errorf("remind has no sentence")
	}
	if order := wantCall(t, worker, "http", "GET", "/api/orders/:x"); order.Symbol != "remind" || order.Host != "" {
		t.Errorf("the call of the worker to the server is %+v", *order)
	}
	if notice := wantCall(t, worker, "http", "POST", "/services/notify"); notice.Host != "hooks.chatter.dev" {
		t.Errorf("the notice goes to %q", notice.Host)
	}
	wantExternal(t, worker, "host", "hooks.chatter.dev")
	wantEntry(t, worker, "program")
	wantUse(t, worker, "main", "tasks", "unpaid_orders")

	if tasks := repo.Facts("worker/tasks.py"); tasks != nil {
		wantStore(t, tasks, "table", "orders", false)
		wantStore(t, tasks, "table", "customers", true)
		if unpaid := wantSymbol(t, tasks, "unpaid_orders", "function", true); unpaid.Doc == "" {
			t.Errorf("unpaid_orders has no sentence")
		}
	}
	if test := repo.Facts("worker/test_tasks.py"); test != nil {
		wantHint(t, test, "test")
	}

	packages := python.Prepare(repo)
	found := false
	for _, fact := range packages {
		if fact.Folder != "worker" {
			continue
		}
		found = true
		if fact.Ecosystem != "python" || len(fact.Entries) != 1 || fact.Entries[0].Path != "worker/worker.py" || fact.Entries[0].Kind != "worker" {
			t.Errorf("the package of the worker is %+v", fact)
		}
	}
	if !found {
		t.Errorf("the package of the worker is missing: %+v", packages)
	}
	if got := python.Resolve(repo, "worker/worker.py", architecture.Import{Spec: "tasks", Names: []string{"unpaid_orders"}}); !slices.Equal(got.Files, []string{"worker/tasks.py"}) {
		t.Errorf("the tasks of the worker lead to %+v", got)
	}
	if got := python.Resolve(repo, "worker/worker.py", architecture.Import{Spec: "requests"}); got.External != "python:requests" {
		t.Errorf("requests leads to %+v", got)
	}
	if got := python.Resolve(repo, "worker/worker.py", architecture.Import{Spec: "time"}); got.External != "python:stdlib" {
		t.Errorf("time leads to %+v", got)
	}
	if got := python.Resolve(repo, "worker/tasks.py", architecture.Import{Spec: "psycopg"}); got.External != "python:psycopg" {
		t.Errorf("psycopg leads to %+v", got)
	}

	if script := repo.Facts("scripts/release.sh"); script != nil {
		wantHint(t, script, "script")
		if script.Doc == "" {
			t.Errorf("the release script has no sentence")
		}
	}
}
