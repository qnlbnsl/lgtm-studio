package addons

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"

	"path/filepath"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/internal/addonpkg"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest/migrated"
	plugintemplates "github.com/qnlbnsl/lgtm-studio/third_party/lgtm-studio-plugins"
	"google.golang.org/protobuf/proto"
)

func requireOK(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
func openCatalog(t *testing.T, path string) *Service {
	t.Helper()
	db, err := store.OpenSQLite(t.Context(), path)
	requireOK(t, err)
	t.Cleanup(db.Close)
	requireOK(t, db.Migrate(t.Context(), Migrations()))
	return New(db, nil, nil, t.Context(), testFolders{}, nil)
}

type testFolders struct{}

func (testFolders) AddonFolder(ctx context.Context, machine, folder, kind, name string) (*web.Manifest, error) {
	if machine != "selected" {
		return nil, bad("Wrong machine.")
	}
	if kind != "" {
		return addonpkg.CreateTemplate(ctx, folder, kind, name)
	}
	return addonpkg.LoadFolder(ctx, folder)
}
func catalogFor(t *testing.T, s *Service) *state {
	t.Helper()
	d, err := s.snapshot(t.Context())
	requireOK(t, err)
	return d
}

func TestAddonSQLiteRestart(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "local.db")
	s := openCatalog(t, path)
	exerciseAddons(t, s)
	s.db.Close()
	s = openCatalog(t, path)
	checkSaved(t, s)
}

func TestAddonPostgres(t *testing.T) {
	t.Parallel()
	db := migrated.NewStore(t, "addons", Migrations())
	s := New(db, nil, nil, t.Context(), testFolders{}, nil)
	exerciseAddons(t, s)
	checkSaved(t, New(db, nil, nil, t.Context(), nil, nil))
}
func exerciseAddons(t *testing.T, s *Service) {
	ctx := t.Context()
	d := catalogFor(t, s)
	if len(d.catalog.Addons) != 10 {
		t.Fatal("missing shipped add-ons")
	}
	for _, a := range d.catalog.Addons {
		if where := a.GetManifest().GetRun().GetWhere(); where != "" && where != "browser" {
			t.Fatal("a shipped add-on runs outside the window", a.Id, where)
		}
		if a.Id == "studio-chatgpt-voice" {
			if !a.Shipped || !a.Listed || a.Installed != nil {
				t.Fatal("voice providers must be available but opt-in", a.Id)
			}
			continue
		}
		if a.GetInstalled().GetEffective() != "on" || !a.Listed {
			t.Fatal(a.Id)
		}
	}
	_, err := s.SetAddonOn(ctx, connect.NewRequest(&web.SetAddonOnRequest{Id: "studio-recommendations"}))
	requireOK(t, err)
	_, err = s.RemoveAddon(ctx, connect.NewRequest(&web.RemoveAddonRequest{Id: "studio-working-now"}))
	requireOK(t, err)
	_, err = s.CreateCommandCenter(ctx, connect.NewRequest(&web.CreateCommandCenterRequest{Name: "Daily"}))
	requireOK(t, err)
	dir := t.TempDir()
	dest := filepath.Join(dir, "dashboard")
	c, err := s.CreateFromTemplate(ctx, connect.NewRequest(&web.CreateFromTemplateRequest{Name: "Sample dashboard", Kind: "dashboard", Folder: dest, MachineId: "selected"}))
	requireOK(t, err)
	if catalogFor(t, s).find(c.Msg.Id).Installed.Effective != "off" {
		t.Fatal("template ran before editing")
	}
	_, err = s.SetAddonOn(ctx, connect.NewRequest(&web.SetAddonOnRequest{Id: c.Msg.Id, On: true}))
	requireOK(t, err)
	_, err = s.RefreshFolderAddon(ctx, connect.NewRequest(&web.RefreshFolderAddonRequest{Id: c.Msg.Id}))
	requireOK(t, err)
	widget := filepath.Join(dir, "widget")
	_, err = addonpkg.CreateTemplate(ctx, widget, "widget", "Sample widget")
	requireOK(t, err)
	p, err := s.AddAddonFromSource(ctx, connect.NewRequest(&web.AddAddonFromSourceRequest{Folder: &widget, MachineId: proto.String("selected")}))
	requireOK(t, err)
	if p.Msg.Staged.GetDigest() == "" || catalogFor(t, s).find(p.Msg.Id).Installed != nil {
		t.Fatal("source enabled without confirmation")
	}
	req := &web.AddAddonRequest{Id: p.Msg.Id, Approve: proto.String("changed")}
	if _, err = s.AddAddon(ctx, connect.NewRequest(req)); err == nil {
		t.Fatal("invalid approval accepted")
	}
	req.Approve = &p.Msg.Staged.Digest
	_, err = s.AddAddon(ctx, connect.NewRequest(req))
	requireOK(t, err)
	if _, err = s.AddAddon(ctx, connect.NewRequest(req)); err == nil {
		t.Fatal("replayed approval")
	}
	d = catalogFor(t, s)
	if a := d.find(p.Msg.Id); a.Installed.Effective != "on" || strings.Contains(d.catalog.String(), dir) {
		t.Fatal("source not installed or private path exposed")
	}
	checkSaved(t, s)
}
func checkSaved(t *testing.T, s *Service) {
	d := catalogFor(t, s)
	if d.find("studio-recommendations").Installed.Effective != "off" || d.find("studio-working-now").Installed != nil {
		t.Fatal("lost owner choice")
	}
	var own, added bool
	for _, c := range d.centers {
		if c.Name == "Daily" {
			own = true
		}
		if c.Origin == "addon" && c.Name != "Activity" && c.Shown {
			added = true
		}
	}
	if !own || !added {
		t.Fatal("lost a layout", d.centers)
	}
}

func report(t *testing.T, s *Service, state, list string, packages ...*web.AddonPackage) error {
	t.Helper()
	_, err := s.ReportAddonCatalog(t.Context(), connect.NewRequest(&web.ReportAddonCatalogRequest{State: state, List: []byte(list), Packages: packages}))
	return err
}

func TestIndexFailurePreservesCriticalRemoval(t *testing.T) {
	t.Parallel()
	s := openCatalog(t, filepath.Join(t.TempDir(), "local.db"))
	ctx := t.Context()
	requireOK(t, s.change(ctx, func(d *state) error {
		d.Sources["example"] = source{Origin: "index"}
		a := &web.Addon{Id: "example", Manifest: &web.Manifest{Id: "example", Version: "1.0.0"}, Installed: &web.Installation{Desired: "on", Origin: "index"}}
		d.catalog.Addons = append(d.catalog.Addons, a)
		return nil
	}))
	requireOK(t, report(t, s, "missing", ""))
	if catalogFor(t, s).catalog.Index.State != "missing" {
		t.Fatal("a list that was never read is not stale")
	}
	requireOK(t, report(t, s, "current", `{"schema":1,"generated":"2026-12-14T00:00:00Z","recommended":[],"addons":[],"removed":[{"id":"example","level":"critical","reason":"Withdrawn","since":"2026-12-14"}]}`))
	requireOK(t, report(t, s, "missing", ""))
	if catalogFor(t, s).catalog.Index.State != "stale" {
		t.Fatal("lost last good index")
	}
	if report(t, s, "current", "{}") == nil || report(t, s, "", "") == nil {
		t.Fatal("accepted an invalid report")
	}
	requireOK(t, report(t, s, "off", ""))
	if i := catalogFor(t, s).find("example").Installed; i.Desired != "off" || i.Effective != "blocked" {
		t.Fatal("lost critical removal")
	}
	requireOK(t, s.change(ctx, func(d *state) error {
		return d.applyIndex(&addonpkg.Index{Generated: time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC)})
	}))
	if catalogFor(t, s).find("example").Installed.Effective != "off" {
		t.Fatal("silently reactivated")
	}
}

const (
	widgetLink   = "https://github.com/example/widget"
	firstCommit  = "1234567890123456789012345678901234567890"
	secondCommit = "abcdefabcdefabcdefabcdefabcdefabcdefabcd"
)

func widgetPackage(t *testing.T, commit, version string) *web.AddonPackage {
	t.Helper()
	raw, err := plugintemplates.Files.ReadFile("templates/widget/addon.json")
	requireOK(t, err)
	raw = []byte(strings.Replace(string(raw), `"version": "0.1.0"`, `"version": "`+version+`"`, 1))
	return &web.AddonPackage{GitLink: widgetLink, Commit: commit, Sha256: strings.Repeat("a", 64), Manifest: raw}
}

// A listed add-on starts only with the exact package that the list names.
func TestListedAddonNeedsItsPinnedPackage(t *testing.T) {
	t.Parallel()
	s := openCatalog(t, filepath.Join(t.TempDir(), "local.db"))
	ctx := t.Context()
	pack := widgetPackage(t, firstCommit, "0.1.0")
	requireOK(t, report(t, s, "current", fmt.Sprintf(`{"schema":1,"generated":"2026-12-14T00:00:00Z","recommended":[],"addons":[{"source":%q,"tag":"v0.1.0","commit":%q,"sha256":%q,"published":"2026-12-14","manifest":%s}]}`, pack.GitLink, pack.Commit, pack.Sha256, pack.Manifest)))
	add := func(p ...*web.AddonPackage) (*web.AddAddonResponse, error) {
		got, err := s.AddAddon(ctx, connect.NewRequest(&web.AddAddonRequest{Id: "my-widget", Packages: p}))
		if err != nil {
			return nil, err
		}
		return got.Msg, nil
	}
	got, err := add()
	requireOK(t, err)
	if len(got.Needed) != 1 || got.Needed[0].Commit != firstCommit || got.Needed[0].Sha256 != pack.Sha256 || got.Needed[0].GitLink != widgetLink {
		t.Fatal(got)
	}
	other := proto.CloneOf(pack)
	other.Commit = secondCommit
	if got, err = add(other); err != nil || len(got.Needed) != 1 {
		t.Fatal("another revision was accepted", got, err)
	}
	changed := proto.CloneOf(pack)
	changed.Manifest = []byte(strings.Replace(string(pack.Manifest), `"schema": 1`, `"schema": 1, "needs": []`, 1))
	if _, err = add(changed); err == nil {
		t.Fatal("a changed manifest was accepted under the reviewed pin")
	}
	if catalogFor(t, s).find("my-widget").Installed != nil {
		t.Fatal("a refused package was installed")
	}
	got, err = add(pack)
	requireOK(t, err)
	if i := catalogFor(t, s).find("my-widget").Installed; len(got.Needed) != 0 || i.GetEffective() != "on" || i.GetRevision() != firstCommit {
		t.Fatal(got, i)
	}
}

// A newer Git revision waits as an offer, and the approved one stays in use.
func TestGitPackageOffersItsNewRevision(t *testing.T) {
	t.Parallel()
	s := openCatalog(t, filepath.Join(t.TempDir(), "local.db"))
	ctx := t.Context()
	for _, p := range []*web.AddonPackage{
		{GitLink: "https://example.test/a/b", Commit: firstCommit, Sha256: strings.Repeat("a", 64), Manifest: widgetPackage(t, firstCommit, "0.1.0").Manifest},
		{GitLink: widgetLink, Commit: "HEAD", Sha256: strings.Repeat("a", 64), Manifest: widgetPackage(t, firstCommit, "0.1.0").Manifest},
		{GitLink: widgetLink, Commit: firstCommit, Sha256: strings.Repeat("a", 64), Manifest: []byte("{}")},
	} {
		if _, err := s.AddAddonFromSource(ctx, connect.NewRequest(&web.AddAddonFromSourceRequest{Package: p})); err == nil {
			t.Fatal("accepted", p)
		}
	}
	added, err := s.AddAddonFromSource(ctx, connect.NewRequest(&web.AddAddonFromSourceRequest{Package: widgetPackage(t, firstCommit, "0.1.0")}))
	requireOK(t, err)
	id := added.Msg.Id
	_, err = s.AddAddon(ctx, connect.NewRequest(&web.AddAddonRequest{Id: id, Approve: &added.Msg.Staged.Digest}))
	requireOK(t, err)
	// check compares the installed and the offered revision after a report.
	check := func(what, version, revision, offered, offeredRevision string) {
		t.Helper()
		a := catalogFor(t, s).find(id)
		if a.Manifest.Version != version || a.Installed.GetRevision() != revision || a.Offer.GetVersion() != offered || a.Offer.GetRevision() != offeredRevision {
			t.Fatalf("%s left %v", what, a)
		}
	}
	if report(t, s, "off", "", widgetPackage(t, firstCommit, "0.2.0")) == nil {
		t.Fatal("another manifest was accepted for the installed commit")
	}
	requireOK(t, report(t, s, "off", "", widgetPackage(t, firstCommit, "0.1.0")))
	check("The installed commit", "0.1.0", firstCommit, "", "")
	elsewhere := widgetPackage(t, secondCommit, "0.3.0")
	elsewhere.GitLink = "https://github.com/someone/widget"
	requireOK(t, report(t, s, "off", "", widgetPackage(t, secondCommit, "0.2.0"), elsewhere))
	a := catalogFor(t, s).find(id)
	if a.Manifest.Version != "0.1.0" || a.Installed.GetRevision() != firstCommit || a.Offer.GetVersion() != "0.2.0" || a.Offer.GetRevision() != secondCommit {
		t.Fatal("the new revision replaced the approved one", a)
	}
	for _, version := range []string{"0.1.0", "0.3.0"} {
		if report(t, s, "off", "", widgetPackage(t, secondCommit, version)) == nil {
			t.Fatal("another manifest was accepted for the offered commit", version)
		}
	}
	requireOK(t, report(t, s, "off", "", widgetPackage(t, secondCommit, "0.2.0")))
	check("The offered commit", "0.1.0", firstCommit, "0.2.0", secondCommit)
	_, err = s.UpdateAddon(ctx, connect.NewRequest(&web.UpdateAddonRequest{Id: id}))
	requireOK(t, err)
	a = catalogFor(t, s).find(id)
	if a.Manifest.Version != "0.2.0" || a.Installed.GetRevision() != secondCommit || a.Offer != nil {
		t.Fatal(a)
	}
	// A new commit is offered again after the update.
	third := strings.Repeat("c", 40)
	requireOK(t, report(t, s, "off", "", widgetPackage(t, third, "0.3.0")))
	check("The next commit", "0.2.0", secondCommit, "0.3.0", third)
}

func TestCallerScopeAndRevocation(t *testing.T) {
	t.Parallel()
	s := openCatalog(t, filepath.Join(t.TempDir(), "local.db"))
	ctx := t.Context()
	requireOK(t, s.db.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		for _, q := range []string{"CREATE TABLE projects(id TEXT,name TEXT)", "INSERT INTO projects VALUES ('a','Visible'),('b','Private')"} {
			if _, err := tx.Exec(ctx, q); err != nil {
				return err
			}
		}
		return nil
	}))
	created, err := s.CreateMcpCaller(ctx, connect.NewRequest(&web.CreateMcpCallerRequest{Name: "Reader", Permissions: []string{"projects.read"}, ProjectIds: []string{"a"}}))
	requireOK(t, err)
	token := created.Msg.Token
	private, _ := json.Marshal(catalogFor(t, s).privateState)
	if strings.Contains(string(private), token) {
		t.Fatal("raw token stored")
	}
	call := func(name, origin string, want int) string {
		t.Helper()
		body := `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"` + name + `"}}`
		req := httptest.NewRequest("POST", "/mcp", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		w := httptest.NewRecorder()
		s.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("got %d, expected %d", w.Code, want)
		}
		return w.Body.String()
	}
	call("list_projects", "https://example.org", 403)
	if text := call("list_projects", "", 200); !strings.Contains(text, "Visible") || strings.Contains(text, "Private") {
		t.Fatal(text)
	}
	if !strings.Contains(call("list_agents", "", 200), "-32602") {
		t.Fatal("granted unrequested access")
	}
	_, err = s.SetAddonOn(ctx, connect.NewRequest(&web.SetAddonOnRequest{Id: "studio-mcp"}))
	requireOK(t, err)
	call("list_projects", "", 401)
	_, err = s.SetAddonOn(ctx, connect.NewRequest(&web.SetAddonOnRequest{Id: "studio-mcp", On: true}))
	requireOK(t, err)
	call("list_projects", "", 200)
	_, err = s.RevokeMcpCaller(ctx, connect.NewRequest(&web.RevokeMcpCallerRequest{Id: created.Msg.Caller.Id}))
	requireOK(t, err)
	call("list_projects", "", 401)
	token = ""
	call("list_projects", "", 401)
}
