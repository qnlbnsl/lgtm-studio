package addons

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"

	"path/filepath"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/internal/addonpkg"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/addons/packages"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest/migrated"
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
	return New(db, nil, nil, t.Context(), testFolders{}, nil, "off")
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
	s := New(db, nil, nil, t.Context(), testFolders{}, nil, "off")
	exerciseAddons(t, s)
	checkSaved(t, New(db, nil, nil, t.Context(), nil, nil, "off"))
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

func TestIndexFailurePreservesCriticalRemoval(t *testing.T) {
	t.Parallel()
	s := openCatalog(t, filepath.Join(t.TempDir(), "local.db"))
	ctx := t.Context()
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"schema":1,"generated":"2026-12-14T00:00:00Z","recommended":[],"addons":[],"removed":[{"id":"example","level":"critical","reason":"Withdrawn","since":"2026-12-14"}]}`))
	}))
	defer origin.Close()
	s.indexURL = origin.URL
	requireOK(t, s.change(ctx, func(d *state) error {
		d.Sources["example"] = source{Origin: "index"}
		a := &web.Addon{Id: "example", Manifest: &web.Manifest{Id: "example", Version: "1.0.0"}, Installed: &web.Installation{Desired: "on", Origin: "index"}}
		d.catalog.Addons = append(d.catalog.Addons, a)
		return nil
	}))
	requireOK(t, s.refresh(ctx, true))
	origin.Close()
	if err := s.refresh(ctx, true); err == nil {
		t.Fatal("offline reported current")
	}
	if catalogFor(t, s).catalog.Index.State != "stale" {
		t.Fatal("lost last good index")
	}
	s.indexURL = "off"
	requireOK(t, s.refresh(ctx, true))
	if i := catalogFor(t, s).find("example").Installed; i.Desired != "off" || i.Effective != "blocked" {
		t.Fatal("lost critical removal")
	}
	requireOK(t, s.change(ctx, func(d *state) error {
		return d.applyIndex(&packages.Index{Generated: time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC)})
	}))
	if catalogFor(t, s).find("example").Installed.Effective != "off" {
		t.Fatal("silently reactivated")
	}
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
