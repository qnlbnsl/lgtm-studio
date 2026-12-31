package linktest

import (
	"bytes"
	"image/jpeg"
	"os"
	"strings"
	"testing"

	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// Exercise both worktrees through the tool sockets, real runner and review browser.
// Both builders request the same name and port and must see only their own edits.
func TestUIImportBuilderPreviews(t *testing.T) {
	if os.Getenv("LGTM_REVIEW_BROWSER_URL") == "" {
		t.Skip("Run bash deploy/test/ui-import.sh")
	}
	f := newImportTeam(t)
	// The two leads stay active while both builders inspect their work.
	restAChange(t, "allow concurrent builders", f.page.SetRunnerAgentLimit, &web.SetRunnerAgentLimitRequest{Id: f.id, Limit: 6})
	waitFor(t, sprintSixWait, "the machine to admit both builders", func() bool {
		return waitForClient(t, f.page, f.id, web.RunnerState_RUNNER_STATE_ONLINE).GetAgentLimit() == 6
	})
	first := f.builder(f.tasks[0])
	second := f.builder(f.tasks[1])
	if first.dir == second.dir || first.dir == f.team.dir || second.dir == f.team.dir {
		t.Fatal("builders share a checkout")
	}
	restAWrite(t, first.dir, "docs/START.md", []byte("Start the shop."))
	restAWrite(t, second.dir, "docs/STOP.md", []byte("Stop the shop."))
	args := uiArgs{"name": "Shop docs", "component": "shop", "port": restGFreePort(t),
		"command": `exec /usr/bin/python3 -m http.server "$PORT" --bind 127.0.0.1 --directory docs`}
	launch := func(a *uiActor) string {
		t.Helper()
		p := a.call("start_import_preview", args).GetStartImportPreview()
		if p.GetPreviewId() == "" || p.GetPreviewFailure() != nil {
			t.Fatal("missing builder preview", p)
		}
		return p.PreviewId
	}
	a, b := launch(first), launch(second)
	if a == b || launch(first) != a {
		t.Fatal("preview identities", a, b)
	}
	view := func(id string) uiArgs {
		return uiArgs{"kind": "preview", "preview_id": id, "route": "/", "screenshot": true, "viewport": "desktop"}
	}
	check := func(actor *uiActor, id, want, other string) {
		t.Helper()
		page := actor.call("read_design_record", view(id)).GetReadDesignRecord()
		if _, err := jpeg.Decode(bytes.NewReader(page.ScreenshotJpeg)); err != nil || !strings.Contains(page.Fragment, want) || strings.Contains(page.Fragment, other) {
			t.Fatalf("expected only %s in the builder's preview: %v, %.700s", want, err, page.Fragment)
		}
	}
	check(first, a, "START.md", "STOP.md")
	check(second, b, "STOP.md", "START.md")
	second.refused("read_design_record", view(a), "assignment")
	f.team.refused("read_design_record", view(b), "assignment")
	first.call("finish_task", uiArgs{"task_id": f.tasks[0], "outcome": "blocked", "summary": "Waiting for the shop command."})
	first.refused("read_design_record", view(a), "assignment")
	check(second, b, "STOP.md", "START.md")
}
