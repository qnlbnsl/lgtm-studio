package linktest

import (
	"errors"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
)

// G1: the owner adds a preview with a name, a command, a port and a machine, changes its command,
// and removes another. A duplicate name is refused.
func TestStageTwoRestG1PreviewsAreKept(t *testing.T) {
	t.Parallel()
	f := newRestGFixture(t, false)
	watch := f.watchPreviews(t, &webv1.WatchPreviewsRequest{RepositoryId: f.repositoryID})
	watch.until(t, 10*time.Second, "the empty list of previews", func(list []*webv1.Preview) bool { return len(list) == 0 })

	website := f.save(t, &webv1.SavePreviewRequest{RepositoryId: f.repositoryID, Name: "Website",
		Command: "pnpm dev", Port: 5173, RunnerId: f.id})
	docs := f.save(t, &webv1.SavePreviewRequest{RepositoryId: f.repositoryID, Name: "Docs",
		Command: "pnpm docs", Port: 5174, RunnerId: f.id})
	if website.GetId() == "" || website.GetName() != "Website" || website.GetCommand() != "pnpm dev" ||
		website.GetPort() != 5173 || website.GetRunnerId() != f.id || website.GetRepositoryId() != f.repositoryID ||
		website.GetState() != webv1.PreviewState_PREVIEW_STATE_STOPPED {
		t.Errorf("The saved preview is %v, want Website with its command, port, machine and the stopped state.", website)
	}

	_, err := f.previews.SavePreview(t.Context(), s1RepoKeyed(&webv1.SavePreviewRequest{RepositoryId: f.repositoryID,
		Name: "Website", Command: "pnpm other", Port: 5175, RunnerId: f.id}))
	restARequireError(t, err, connect.CodeAlreadyExists, "Another preview has this name.")

	changed := f.save(t, &webv1.SavePreviewRequest{Id: website.GetId(), Name: "Website",
		Command: "pnpm dev --host 127.0.0.1", Port: 5173, RunnerId: f.id})
	if changed.GetId() != website.GetId() || changed.GetCommand() != "pnpm dev --host 127.0.0.1" {
		t.Errorf("The changed preview is %v, want the same preview with the new command.", changed)
	}
	restAChange(t, "remove the preview Docs", f.previews.RemovePreview, &webv1.RemovePreviewRequest{Id: docs.GetId()})

	list := watch.until(t, 10*time.Second, "the list with only the changed preview", func(list []*webv1.Preview) bool {
		return len(list) == 1 && list[0].GetId() == website.GetId() && list[0].GetCommand() == "pnpm dev --host 127.0.0.1"
	})
	if got := list[0]; got.GetName() != "Website" || got.GetPort() != 5173 || got.GetRunnerId() != f.id || got.GetRunnerName() == "" {
		t.Errorf("The kept preview is %v, want its name, port and machine with the machine's name.", got)
	}
}

// G2: Start runs the stand-in product. The preview goes from starting to running. The frame shows
// the product's page and its scripts and styles by absolute paths, reloads, and opens in a new
// tab. Stop ends the process group. A product that exits shows failed with its output. A runner
// restart reports it stopped.
//
// The check builds the runner, the stand-in and the stand-in product, starts a project lead, and
// waits for the product's delayed start, a stop and a runner restart, which together can pass 20
// seconds on a loaded host.
func TestStageTwoRestG2PreviewRunsAndShows(t *testing.T) {
	t.Parallel()
	f := newRestGFixture(t, true)
	product := buildRestGProduct(t)
	lead, project, worktree := f.lead(t, "Show the product.")
	where := restGPlace{projectID: project}
	preview, record, watch := f.runningPreview(t, product, where, "Product")
	if states := watch.states(preview.GetId()); !slices.Equal(states, []webv1.PreviewState{
		webv1.PreviewState_PREVIEW_STATE_STOPPED, webv1.PreviewState_PREVIEW_STATE_STARTING, webv1.PreviewState_PREVIEW_STATE_RUNNING,
	}) {
		t.Errorf("The preview showed the states %v, want stopped, starting and running.", states)
	}
	if preview.GetStartedAt() == nil || preview.GetError() != "" || preview.GetBranch() == "" {
		t.Errorf("The running preview is %v, want its start time and branch and no error.", preview)
	}
	processes := restGReadProcesses(t, record)
	if want, err := filepath.EvalSymlinks(worktree); err != nil || processes.Folder != want {
		t.Errorf("The product runs in %q, want the worktree %q of the project lead %s.", processes.Folder, want, lead)
	}

	frame := f.open(t, preview.GetId())
	restGFrameAddress(t, frame.GetUrl(), f.server.URL)
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	tab := restGBrowser(jar)
	status, header, page := restGGet(t, tab, frame.GetUrl(), nil)
	if status != http.StatusOK || !strings.Contains(page, `href="/static/style.css"`) ||
		!strings.Contains(page, `src="/static/app.js"`) || !strings.HasPrefix(header.Get("Content-Type"), "text/html") {
		t.Errorf("The frame answered %d with %q, want the product's page that loads /static/app.js and /static/style.css.", status, page)
	}
	if restGFrameCookie(t, jar, frame.GetUrl()) == "" {
		t.Error("The frame's first request did not give the page the frame's cookie.")
	}
	for _, asset := range []struct{ path, body, media string }{
		{"/static/app.js", restGScript, "text/javascript"},
		{"/static/style.css", restGStyle, "text/css"},
	} {
		status, header, body := restGGet(t, tab, restGAt(t, frame.GetUrl(), asset.path), nil)
		if status != http.StatusOK || body != asset.body || !strings.HasPrefix(header.Get("Content-Type"), asset.media) {
			t.Errorf("%s answered %d, %q and %q, want the product's %s.", asset.path, status, header.Get("Content-Type"), body, asset.media)
		}
	}
	// A reload is a request of the page with the frame's cookie and without the key.
	if status, _, again := restGGet(t, tab, restGAt(t, frame.GetUrl(), "/"), nil); status != http.StatusOK || again != page {
		t.Errorf("The reload answered %d, want the same page.", status)
	}
	// A new tab opens the frame's address in a page that has no cookie of the frame yet.
	newTab := restGBrowser(nil)
	if status, _, opened := restGGet(t, newTab, frame.GetUrl(), nil); status != http.StatusOK || opened != page {
		t.Errorf("The frame's address in a new tab answered %d, want the product's page.", status)
	}

	restAChange(t, "stop the preview", f.previews.StopPreview, &webv1.StopPreviewRequest{Id: preview.GetId()})
	watch.state(t, 10*time.Second, preview.GetId(), webv1.PreviewState_PREVIEW_STATE_STOPPED)
	waitFor(t, 20*time.Second, "the stopped product and its child to end", func() bool {
		return restGGone(processes.PID) && restGGone(processes.Child)
	})
	// The frame's port is closed or answers 404 once the preview stopped.
	if response, err := restGBrowser(jar).Get(restGAt(t, frame.GetUrl(), "/")); err == nil {
		_ = response.Body.Close()
		if response.StatusCode != http.StatusNotFound {
			t.Errorf("The frame of a stopped preview answered %d, want 404 or a closed port.", response.StatusCode)
		}
	}

	broken := f.save(t, &webv1.SavePreviewRequest{ProjectId: project, Name: "Broken",
		Command: product.failing(), Port: restGFreePort(t), RunnerId: f.id})
	restAChange(t, "start the broken preview", f.previews.StartPreview, &webv1.StartPreviewRequest{Id: broken.GetId()})
	failed := watch.state(t, 30*time.Second, broken.GetId(), webv1.PreviewState_PREVIEW_STATE_FAILED)
	if !strings.Contains(failed.GetError(), restGFailureLine) || len(failed.GetError()) > 2048 {
		t.Errorf("The failed preview shows the error %q, want the product's output %q.", failed.GetError(), restGFailureLine)
	}

	// A runner restart stops the previews of the machine and reports them stopped.
	if err := os.Remove(filepath.Join(record, "processes.json")); err != nil {
		t.Fatal(err)
	}
	restAChange(t, "start the preview again", f.previews.StartPreview, &webv1.StartPreviewRequest{Id: preview.GetId()})
	watch.state(t, 30*time.Second, preview.GetId(), webv1.PreviewState_PREVIEW_STATE_RUNNING)
	again := restGReadProcesses(t, record)
	f.run.stop(t)
	receive(t, f.leg.done, "the stopped runner's link to end")
	f.run = startRunner(t, f.opts)
	f.leg = f.nextWelcomed(t, "the restarted runner's Welcome")
	f.waitService(t)
	watch.state(t, 30*time.Second, preview.GetId(), webv1.PreviewState_PREVIEW_STATE_STOPPED)
	waitFor(t, 20*time.Second, "the product of the restarted runner to end", func() bool {
		return restGGone(again.PID) && restGGone(again.Child)
	})
}

// Issue 2724: a preview ends when its folder is removed with a stopped agent, when its import ends and
// when its project is archived. A stopped agent whose folder stays keeps its preview.
//
// The check builds the runner, the stand-in and the stand-in product, and starts three project
// leads and a preview for each, which together can pass 20 seconds on a loaded host.
func TestPreviewEndsWithItsOwner(t *testing.T) {
	t.Parallel()
	f := newRestGFixture(t, true)
	product := buildRestGProduct(t)
	stopLead := func(lead string) {
		t.Helper()
		restAChange(t, "stop the lead", f.agents.StopAgent, &webv1.StopAgentRequest{AgentId: lead})
		waitFor(t, 40*time.Second, "the lead to stop", func() bool {
			return scalar[bool](t, f.db, "SELECT state='stopped' FROM agents WHERE id=$1", lead)
		})
	}
	gone := func(processes restGProcesses) {
		t.Helper()
		waitFor(t, 20*time.Second, "the product and its child to end", func() bool {
			return restGGone(processes.PID) && restGGone(processes.Child)
		})
	}

	lead, project, worktree := f.lead(t, "Show the clean product.")
	preview, record, watch := f.runningPreview(t, product, restGPlace{projectID: project}, "Clean")
	processes := restGReadProcesses(t, record)
	stopLead(lead)
	if _, err := os.Stat(worktree); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("The clean worktree of a stopped lead stays: %v", err)
	}
	gone(processes)
	watch.state(t, 20*time.Second, preview.GetId(), webv1.PreviewState_PREVIEW_STATE_STOPPED)

	for _, end := range []struct {
		name string
		end  func(project string)
	}{
		{"import", func(project string) {
			storetest.Exec(t, f.db, "UPDATE projects SET kind='import' WHERE id=$1", project)
			open := restAChange(t, "read the open work", f.work.work.EndImport, &webv1.EndImportRequest{ProjectId: project})
			restAChange(t, "end the import", f.work.work.EndImport, &webv1.EndImportRequest{ProjectId: project, Confirmation: open.GetConfirmation()})
		}},
		{"archive", func(project string) {
			restAChange(t, "archive the project", f.projects.ArchiveProject, &webv1.ArchiveProjectRequest{ProjectId: project})
		}},
	} {
		lead, project, worktree := f.lead(t, "Show the product until the "+end.name+".")
		preview, record, watch := f.runningPreview(t, product, restGPlace{projectID: project}, "Kept")
		processes := restGReadProcesses(t, record)
		if err := os.WriteFile(filepath.Join(worktree, "notes.txt"), []byte("draft"), 0o600); err != nil {
			t.Fatal(err)
		}
		stopLead(lead)
		if restGGone(processes.PID) || watch.states(preview.GetId())[len(watch.states(preview.GetId()))-1] != webv1.PreviewState_PREVIEW_STATE_RUNNING {
			t.Fatalf("Before the end of the %s the preview of the kept folder already ended.", end.name)
		}
		end.end(project)
		watch.state(t, 20*time.Second, preview.GetId(), webv1.PreviewState_PREVIEW_STATE_STOPPED)
		gone(processes)
	}
}

// G3: a request to a display port without the key or its cookie gets 404. The website's session
// cookie never reaches the product. A response that sets a cookie of that name is refused. A
// WebSocket upgrade without an origin gets 501.
//
// The check builds the runner, the stand-in and the stand-in product, and waits for the product's
// delayed start, which can pass 20 seconds on a loaded host.
func TestStageTwoRestG3FrameStaysApart(t *testing.T) {
	t.Parallel()
	f := newRestGFixture(t, true)
	product := buildRestGProduct(t)
	preview, record, _ := f.runningPreview(t, product, restGPlace{repositoryID: f.repositoryID}, "Product")
	frame := f.open(t, preview.GetId())
	session := f.sessionCookie(t)

	stranger := restGBrowser(nil)
	for _, address := range []string{
		restGAt(t, frame.GetUrl(), "/"),
		restGAt(t, frame.GetUrl(), "/static/app.js"),
		restGAt(t, frame.GetUrl(), "/") + "?lgtm_frame=" + strings.Repeat("a", 52),
	} {
		if status, _, _ := restGGet(t, stranger, address, nil); status != http.StatusNotFound {
			t.Errorf("%s without the frame's key or cookie answered %d, want 404.", address, status)
		}
	}
	if status, _, _ := restGGet(t, stranger, restGAt(t, frame.GetUrl(), "/cookies"), http.Header{
		"Cookie": {restGSession + "=" + session},
	}); status != http.StatusNotFound {
		t.Errorf("A request with only the website's session cookie answered %d, want 404.", status)
	}

	// The page's tab holds the website's cookies, as a browser does for every port of the host.
	tab := restGBrowser(f.server.HTTPClient.Jar)
	if status, _, _ := restGGet(t, tab, frame.GetUrl(), nil); status != http.StatusOK {
		t.Fatalf("The frame's address answered %d, want the product's page.", status)
	}
	own := restGFrameCookie(t, f.server.HTTPClient.Jar, frame.GetUrl())
	cookies := http.Header{"Cookie": {restGSession + "=" + session + "; " + restGCookieName(t, frame.GetUrl()) + "=" + own +
		"; product_pref=kept"}}
	status, _, echoed := restGGet(t, restGBrowser(nil), restGAt(t, frame.GetUrl(), "/cookies"), cookies)
	if status != http.StatusOK || echoed != "product_pref=kept" {
		t.Errorf("The product received the cookies %q (status %d), want only product_pref=kept.", echoed, status)
	}
	if status, _, echoed := restGGet(t, tab, restGAt(t, frame.GetUrl(), "/cookies"), nil); status != http.StatusOK ||
		strings.Contains(echoed, restGSession) || strings.Contains(echoed, "lgtm_frame_") {
		t.Errorf("The product received the cookies %q from the page's tab (status %d), want none of the website's.", echoed, status)
	}

	status, header, body := restGGet(t, tab, restGAt(t, frame.GetUrl(), "/plant"), nil)
	if status != http.StatusBadGateway || strings.TrimSpace(body) != "The page set a cookie of the website." ||
		len(header.Values("Set-Cookie")) != 0 {
		t.Errorf("A response that sets %s answered %d with %q and Set-Cookie %v, want 502 without the cookie.",
			restGSession, status, body, header.Values("Set-Cookie"))
	}
	if f.sessionCookie(t) != session {
		t.Error("The product's response replaced the website's session cookie.")
	}

	status, _, body = restGGet(t, tab, restGAt(t, frame.GetUrl(), "/socket"), http.Header{
		"Connection": {"Upgrade"}, "Upgrade": {"websocket"},
		"Sec-Websocket-Version": {"13"}, "Sec-Websocket-Key": {"dGhlIHNhbXBsZSBub25jZQ=="},
	})
	if status != http.StatusNotImplemented {
		t.Errorf("A WebSocket upgrade answered %d with %q, want 501.", status, body)
	}

	logged, err := os.ReadFile(filepath.Join(record, "cookies.log"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(logged), session) || strings.Contains(string(logged), restGSession) ||
		strings.Contains(string(logged), "lgtm_frame_") {
		t.Errorf("The product's log of cookies holds a cookie of the website or of a frame: %q.", logged)
	}
	processes := restGReadProcesses(t, record)
	restAChange(t, "withdraw Preview", f.page.SetRunnerRoles, &webv1.SetRunnerRolesRequest{Id: f.id, RunsAgents: true})
	waitFor(t, 20*time.Second, "the managed product and its child to end after role withdrawal", func() bool {
		return restGGone(processes.PID) && restGGone(processes.Child)
	})
}

// restGCookieName is the name of the frame's own cookie, which carries the frame's port.
func restGCookieName(t *testing.T, frame string) string {
	t.Helper()
	parsed, err := url.Parse(frame)
	if err != nil {
		t.Fatal(err)
	}
	return "lgtm_frame_" + parsed.Port()
}
