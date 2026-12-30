package linktest

import (
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

func TestFoundPreviewServesProduct(t *testing.T) {
	t.Parallel()
	f := newRestGFixture(t, true)
	// The scripted runner has a private executable directory. Use the real
	// package manager and Node.js, with no registry or application dependencies.
	for _, name := range []string{"node", "npm", "sh"} {
		program, err := exec.LookPath(name)
		if err != nil {
			t.Fatal(err)
		}
		if err = os.Symlink(program, filepath.Join(f.opts.Getenv("PATH"), name)); err != nil {
			t.Fatal(err)
		}
	}
	port := restGFreePort(t)
	restAWrite(t, f.checkout, "package.json", []byte(`{"name":"shop","scripts":{"dev":"node server.cjs"}}`))
	restAWrite(t, f.checkout, "server.cjs", []byte(fmt.Sprintf(`require("node:http").createServer((req,res)=>res.end("Found the shop")).listen(%d, "127.0.0.1")`, port)))
	watch := f.watchPreviews(t, &web.WatchPreviewsRequest{RepositoryId: f.repositoryID})
	found := restARPC(t, "find previews", f.previews.FindPreviews, &web.FindPreviewsRequest{RepositoryId: f.repositoryID})
	if len(found.Candidates) != 1 || found.Candidates[0].Command != "npm run dev" || found.Candidates[0].Port != port || found.Candidates[0].Name != "shop" {
		t.Fatal(found)
	}
	watch.until(t, 10*time.Second, "no saved previews", func(list []*web.Preview) bool { return len(list) == 0 })
	// A stale offer must leave the checkout available for a new offer.
	restAWrite(t, f.checkout, "package.json", []byte(`{"name":"shop","scripts":{"dev":"node server.cjs --new"}}`))
	if _, err := f.previews.StartFoundPreviews(t.Context(), s1RepoKeyed(&web.StartFoundPreviewsRequest{RepositoryId: f.repositoryID, Candidates: found.Candidates})); err == nil || !strings.Contains(err.Error(), "changed since it was shown") {
		t.Fatal(err)
	}
	found = restARPC(t, "refresh the offer", f.previews.FindPreviews, &web.FindPreviewsRequest{RepositoryId: f.repositoryID})
	if len(found.Candidates) != 1 {
		t.Fatal(found)
	}
	restAChange(t, "start the found preview", f.previews.StartFoundPreviews, &web.StartFoundPreviewsRequest{RepositoryId: f.repositoryID, Candidates: found.Candidates})
	list := watch.until(t, 30*time.Second, "the discovered web server", func(list []*web.Preview) bool {
		return len(list) == 1 && list[0].State != web.PreviewState_PREVIEW_STATE_STARTING
	})
	if list[0].State != web.PreviewState_PREVIEW_STATE_RUNNING {
		t.Fatal(list)
	}
	frame := f.open(t, list[0].Id)
	status, _, body := restGGet(t, restGBrowser(nil), frame.Url, nil)
	if status != http.StatusOK || body != "Found the shop" {
		t.Fatalf("the preview returned %d %q", status, body)
	}
	restAChange(t, "stop the found preview", f.previews.StopPreview, &web.StopPreviewRequest{Id: list[0].Id})
	watch.state(t, 10*time.Second, list[0].Id, web.PreviewState_PREVIEW_STATE_STOPPED)

	// The saved package command is unchanged, but its implementation was replaced.
	restAWrite(t, f.checkout, "package.json", []byte(`{"name":"shop","scripts":{"dev":"node server.cjs --changed"}}`))
	restAChange(t, "restart after a script change", f.previews.StartPreview, &web.StartPreviewRequest{Id: list[0].Id})
	watch.state(t, 10*time.Second, list[0].Id, web.PreviewState_PREVIEW_STATE_RUNNING)
	restAChange(t, "stop the saved preview", f.previews.StopPreview, &web.StopPreviewRequest{Id: list[0].Id})
	watch.state(t, 10*time.Second, list[0].Id, web.PreviewState_PREVIEW_STATE_STOPPED)
}
