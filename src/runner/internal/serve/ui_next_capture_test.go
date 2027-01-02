package serve

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/previews"
)

// Supply a local node_modules with Next 16 and React 19. Both bundlers
// run with their default debug channel. No packages are downloaded here.
func TestNextCapture(t *testing.T) {
	modules := os.Getenv("LGTM_NEXT_TEST_MODULES")
	if modules == "" || os.Getenv("LGTM_UI_BROWSER_TEST") != "1" {
		t.Skip("requires Next and sandboxed Chromium")
	}
	deps, err := filepath.Abs("../../../../node_modules")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("LGTM_UI_NODE_MODULES", deps)
	t.Setenv("NEXT_TELEMETRY_DISABLED", "1")
	dir := t.TempDir()
	if err := os.CopyFS(filepath.Join(dir, "node_modules"), os.DirFS(modules)); err != nil {
		t.Fatal(err)
	}
	// A route can pass through more providers than the observation
	// limit before it creates its first host element.
	deep := "'use client';import {Button} from '../../components/button';export default function Page(){return <Provider0/>}"
	for i := 0; i < 18; i++ {
		deep += fmt.Sprintf("function Provider%d(){return <Provider%d/>}", i, i+1)
	}
	deep += "function Provider18(){return <main><Button>Save</Button></main>}"
	for name, source := range map[string]string{
		"app/deep/page.jsx":     deep,
		"package.json":          `{"name":"test-app","private":true}`,
		"next.config.js":        "module.exports={devIndicators:false}",
		"app/layout.jsx":        "export default function Layout({children}){return <html><body>{children}</body></html>}",
		"components/button.jsx": "'use client';export function Button({children}){return <button>{children}</button>}",
		"components/card.jsx":   "export function Card({children}){return <section>{children}</section>}",
		"app/(shop)/page.jsx":   "import {Button} from '../../components/button';import {Card} from '../../components/card';export default function Home(){return <Card><Button>Buy</Button></Card>}",
		"app/other/page.jsx":    "import {Button} from '../../components/button';import {Card} from '../../components/card';export default function Other(){return <main><Card><Button>Remove</Button></Card></main>}",
	} {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(source), 0644); err != nil {
			t.Fatal(err)
		}
	}
	for _, bundler := range []string{"turbopack", "webpack"} {
		t.Run(bundler, func(t *testing.T) {
			runner, err := previews.New(previews.Options{Scripted: true, StateDir: t.TempDir(), Env: os.Environ(), StopGrace: 2 * time.Second})
			if err != nil {
				t.Fatal(err)
			}
			defer runner.Shutdown()
			const id = "0190a1b2-c3d4-7e5f-8a9b-000000000001"
			listener, err := net.Listen("tcp4", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			port := uint32(listener.Addr().(*net.TCPAddr).Port)
			listener.Close()
			ready := make(chan string, 2)
			outcome := runner.Run(&link.RunPreview{PreviewId: id, CheckoutPath: dir, Port: port, FolderTarget: &link.FolderTarget{Kind: link.FolderTargetKind_FOLDER_TARGET_KIND_WORKTREE}, Command: "node node_modules/next/dist/bin/next dev --hostname 127.0.0.1 --" + bundler}, func(ctx context.Context, e *link.Event) (uint64, error) {
				if status := e.GetPreviewObserved(); status.GetState() == link.PreviewRunState_PREVIEW_RUN_STATE_RUNNING || status.GetError() != "" {
					ready <- status.Error
				}
				return 1, nil
			})
			if outcome != link.CommandOutcome_COMMAND_OUTCOME_DONE {
				t.Fatal(outcome)
			}
			select {
			case problem := <-ready:
				if problem != "" {
					t.Fatal(problem)
				}
			case <-time.After(time.Minute):
				t.Fatal("preview did not start")
			}
			capture := func(req *link.HttpExchange) captureResult {
				t.Helper()
				req.PreviewId = id
				_, reader, failure := (uiExchange{runner}).Exchange(t.Context(), req, nil)
				if failure != nil {
					t.Fatal(req.ItemKey, failure)
				}
				defer reader.Close()
				var got captureResult
				if err := json.NewDecoder(reader).Decode(&got); err != nil || got.Blocked {
					t.Fatal(req.ItemKey, err, got.Explanation)
				}
				return got
			}
			var inventory []*link.ImportItem
			for _, item := range []*link.ImportItem{
				{Key: "button", Component: true, Source: "components/button.jsx#Button"},
				{Key: "section", Component: true, Source: "components/card.jsx#Card"},
			} {
				inventory = append(inventory, item)
				got := capture(&link.HttpExchange{ItemKey: item.Key, ComponentCapture: true, Inventory: inventory, Capture: &link.UiPageScript{Route: "/", Selector: item.Key}})
				token := fmt.Sprintf("component:%x", sha256.Sum256([]byte("component:source:"+item.Source)))
				if len(got.Catalog) == 0 || !slices.Contains(got.Catalog[0].Anchors, token) {
					t.Fatal("missing definition", item.Source, got.Catalog)
				}
				item.Observations = got.Catalog
			}
			inventory = append(inventory, &link.ImportItem{Key: "page"})
			got := capture(&link.HttpExchange{ItemKey: "page", Inventory: inventory, Capture: &link.UiPageScript{Route: "/other"}})
			links := got.Script.GetInstances()
			if len(links) != 2 || links[0].Key != "section" || links[1].Key != "button" || len(got.Questions) != 0 {
				t.Fatal("expected the same Card and nested Button on the second route", links, got.Questions)
			}
			got = capture(&link.HttpExchange{ItemKey: "page", Inventory: inventory, Capture: &link.UiPageScript{Route: "/deep"}})
			if links := got.Script.GetInstances(); len(links) != 1 || links[0].Key != "button" || len(got.Questions) != 0 {
				t.Fatal("lost the checked button inside nested providers", links, got.Questions)
			}
		})
	}
}
