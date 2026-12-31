package checkout

import (
	"bytes"
	"context"
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"google.golang.org/protobuf/proto"
)

const development = "213aec5ad0a32f5bd11bd72822caa71246cf774b"

func developmentFixture(t *testing.T) fixture {
	f := newFixture(t)
	objects := run(t, "../../../../", "rev-parse", "--path-format=absolute", "--git-path", "objects")
	write(t, filepath.Join(f.main, ".git/objects/info/alternates"), objects+"\n")
	run(t, f.worktree, "switch", "-c", importBranch, development)
	return f
}

func TestCleanScriptRestore(t *testing.T) {
	f := developmentFixture(t)
	c := f.open(t, f.worktree)
	readDoc := func() setupDocument {
		data, err := os.ReadFile(filepath.Join(f.worktree, setupPath))
		if err != nil {
			t.Fatal(err)
		}
		var d setupDocument
		if err := json.Unmarshal(data, &d); err != nil {
			t.Fatal(err)
		}
		return d
	}
	d := readDoc()
	paths := slices.Sorted(maps.Keys(d.Objects))
	paths = slices.DeleteFunc(paths, func(p string) bool { return p == guideFile })
	request := func(head, source string) *link.CommitSetup {
		return &link.CommitSetup{Head: head, Summary: d.Summary, ImportBranch: importBranch, PreviousSetupSource: source, RequireGuide: true, Design: d.Design, Screens: d.Screens, AssetPaths: paths, AssetIndex: d.Index}
	}
	inspect := func(head string) *web.RepositoryInventory {
		t.Helper()
		started := time.Now()
		inv, err := c.SetupAt(t.Context(), head)
		t.Logf("SetupAt %d screens in %v", len(inv.GetScreens()), time.Since(started))
		if err != nil || inv.Invalid || inv.SetupRead != web.RepositorySetupRead_REPOSITORY_SETUP_READ_VALID {
			t.Fatal("read", err, inv.GetSetupRead())
		}
		if inv.Design != d.Design || run(t, f.worktree, "rev-parse", head+":"+inv.Design) != d.Objects[d.Design] {
			t.Fatal("drawing lost or changed")
		}
		return inv
	}
	for _, phase := range []string{"original", "writer"} {
		doc := readDoc()
		start := run(t, f.worktree, "rev-parse", "HEAD")
		before := inspect(start)
		t.Logf("%s objects=%d parents=%d screens=%d stale=%v outstanding=%v drawing=%s", phase, len(doc.Objects), len(doc.Loads), len(before.Screens), before.StaleAssets != "", before.OutstandingParts, doc.Objects[d.Design])
		const root = "src/frontend/mockups/site/assets/"
		for _, name := range []string{"shared-shell/shared-app-shell.js", "shared/chunks/website.js", "shared/product/main.js", "shared/product/app.js"} {
			p := root + name
			run(t, f.worktree, "rm", "-q", "--", p)
			run(t, f.worktree, "commit", "-qm", "Remove "+name)
			head := run(t, f.worktree, "rev-parse", "HEAD")
			missing := inspect(head)
			_, err := c.CommitSetup(t.Context(), request(head, doc.Source))
			t.Logf("%s missing %s recorded=%v screens=%d staleChanged=%v writerRefused=%v", phase, name, doc.Objects[p] != "", len(missing.Screens), missing.StaleAssets != before.StaleAssets, err != nil && AsCallError(err).GetPreviewPath() == p)
			want := 0
			if name == "shared-shell/shared-app-shell.js" {
				want = len(before.Screens)
				if slices.Contains(before.Screens, d.Screens[0]) {
					want--
				}
			}
			if len(missing.Screens) != want || missing.StaleAssets == before.StaleAssets || !slices.Contains(missing.OutstandingParts, "interface") || slices.Contains(missing.Screens, d.Screens[0]) {
				t.Errorf("missed %s deletion in %s", name, phase)
			}
			if err == nil || AsCallError(err).GetPreviewPath() != p || run(t, f.worktree, "rev-parse", "HEAD") != head {
				t.Fatalf("unexpected write result %v", err)
			}
			run(t, f.worktree, "restore", "--source", start, "--staged", "--worktree", "--", p)
			run(t, f.worktree, "commit", "-qm", "Restore "+name)
			restored := inspect(run(t, f.worktree, "rev-parse", "HEAD"))
			restored.Head = before.Head
			if !proto.Equal(before, restored) {
				t.Fatal("inventory failed to recover")
			}
		}
		if phase == "original" {
			head := run(t, f.worktree, "rev-parse", "HEAD")
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			if _, err := c.CommitSetup(ctx, request(head, doc.Source)); err == nil || run(t, f.worktree, "status", "--porcelain") != "" || run(t, f.worktree, "rev-parse", "HEAD") != head {
				t.Fatal("cancelled writer changed checkout")
			}
			interrupted, stop := context.WithCancel(t.Context())
			defer stop()
			c.between = func(step string) {
				if step == "exchange" {
					stop()
				}
			}
			started := time.Now()
			_, err := c.CommitSetup(interrupted, request(head, doc.Source))
			t.Logf("Cancelled exchange after %v", time.Since(started))
			if err == nil || interrupted.Err() == nil ||
				run(t, f.worktree, "diff", "--name-only") != setupPath || run(t, f.worktree, "rev-parse", "HEAD") != head {
				t.Fatal("interruption failed to leave just the pending setup")
			}
			if err := c.Close(); err != nil {
				t.Fatal(err)
			}
			c = f.open(t, f.worktree)
			started = time.Now()
			reply, err := c.CommitSetup(t.Context(), request(head, doc.Source))
			t.Logf("Retry committed in %v", time.Since(started))
			if err != nil {
				t.Fatal("writer", err)
			}
			if inv, err := c.SetupAt(ctx, reply.Commit); err != nil || inv.GetSetupRead() != web.RepositorySetupRead_REPOSITORY_SETUP_READ_UNREADABLE {
				t.Fatal("cancelled read", err)
			}
			if err := c.Close(); err != nil {
				t.Fatal(err)
			}
			c = f.open(t, f.worktree)
			if inv := inspect(reply.Commit); len(inv.Screens) != len(d.Screens) || inv.StaleAssets != "" {
				t.Fatal("retry failed")
			}
		}
	}
}

// TestExtendStudioLoads only publishes the calculated setup when explicitly requested.
func TestExtendStudioLoads(t *testing.T) {
	const repo = "../../../../"
	const site = "src/frontend/mockups/site/"
	const chunk = site + "assets/shared/chunks/"
	const catalog = chunk + "website.messages.mjs"
	const pages = site + "assets/pages.js"
	f := developmentFixture(t)
	c := f.open(t, f.worktree)
	file := filepath.Join(repo, setupPath)
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	var doc setupDocument
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}
	// Reject any incidental formatting changes or fields unknown to this writer.
	encode := func() []byte {
		b, err := json.MarshalIndent(doc, "", "  ")
		if err != nil || len(b) >= setupLimit {
			t.Fatal("cannot encode document", err)
		}
		return append(b, '\n')
	}
	if !bytes.Equal(encode(), data) {
		t.Fatal("input document differs from writer format")
	}
	for _, p := range []string{chunk + "website.js", catalog, pages, guideFile} {
		b, err := os.ReadFile(filepath.Join(repo, p))
		if err != nil {
			t.Fatal(err)
		}
		write(t, filepath.Join(f.worktree, p), string(b))
	}
	head := commitAll(t, f.worktree, "Exercise the generated website and its message catalog")
	var paths []string
	for p := range doc.Objects {
		if strings.HasPrefix(p, site) && screenName(p) {
			paths = append(paths, p)
		}
	}
	slices.Sort(paths)
	inputs := map[string]string{}
	files, err := c.previewFiles(t.Context(), head, paths, inputs)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(files[chunk+"website.js"], catalog) || inputs[catalog] == "" {
		t.Fatal("unbound catalog")
	}
	if doc.Loads == nil {
		doc.Loads = previewFiles{}
	}
	for p, refs := range files {
		if old, ok := doc.Loads[p]; ok && !slices.Equal(old, refs) {
			t.Fatal("conflicting load edges", p)
		}
		doc.Loads[p] = refs
	}
	old := len(doc.Objects)
	for p, id := range inputs {
		if !strings.HasPrefix(p, site) || doc.Objects[p] != "" && doc.Objects[p] != id {
			t.Fatal("unexpected site change", p)
		}
		doc.Objects[p] = id
	}
	result := encode()
	write(t, filepath.Join(f.worktree, setupPath), string(result))
	saved := commitAll(t, f.worktree, "Verify the extended object set")
	inv, err := c.SetupAt(t.Context(), saved)
	if err != nil || inv.Invalid || inv.Design != doc.Design || inv.RepositoryGuide == "" || len(inv.Screens) != 3 || inv.StaleAssets == "" {
		t.Fatal("unexpected inventory", err, inv.GetSetupRead(), len(inv.GetScreens()))
	}
	t.Logf("%d roots, %d added objects, %d total objects, %d parents, %d bytes, %d screens", len(paths), len(doc.Objects)-old, len(doc.Objects), len(doc.Loads), len(result), len(inv.Screens))
	var original setupDocument
	if err := json.Unmarshal([]byte(run(t, f.worktree, "show", development+":"+setupPath)), &original); err != nil {
		t.Fatal(err)
	}
	assets := slices.Sorted(maps.Keys(original.Objects))
	assets = slices.DeleteFunc(assets, func(p string) bool { return p == guideFile })
	record := func(head, source string) (*link.GitCommitReply, error) {
		return c.CommitSetup(t.Context(), &link.CommitSetup{Head: head, Summary: doc.Summary, ImportBranch: importBranch, PreviousSetupSource: source, RequireGuide: true, Design: doc.Design, Screens: doc.Screens, AssetPaths: assets, AssetIndex: doc.Index})
	}
	for _, phase := range []string{"extended", "writer"} {
		if phase == "writer" {
			reply, err := record(run(t, f.worktree, "rev-parse", "HEAD"), inv.Source)
			if err != nil {
				t.Fatal("record with the catalog", err)
			}
			saved = reply.Commit
			inv, err = c.SetupAt(t.Context(), saved)
			if err != nil || inv.Invalid || inv.Design != doc.Design || len(inv.Screens) != len(doc.Screens) || inv.StaleAssets != "" {
				t.Fatal("catalog baseline", err)
			}
		}
		run(t, f.worktree, "rm", catalog)
		run(t, f.worktree, "commit", "-qm", "Remove the catalog")
		broken := run(t, f.worktree, "rev-parse", "HEAD")
		missing, err := c.SetupAt(t.Context(), broken)
		if err != nil || missing.Invalid || len(missing.Screens) != 0 || missing.StaleAssets == inv.StaleAssets || missing.Design != doc.Design {
			t.Fatal("catalog removal escaped verification", err)
		}
		if _, err := record(broken, inv.Source); err == nil || AsCallError(err).GetPreviewPath() != catalog || run(t, f.worktree, "rev-parse", "HEAD") != broken {
			t.Fatal("the writer accepted a missing catalog", err)
		}
		run(t, f.worktree, "restore", "--source", saved, "--staged", "--worktree", "--", catalog)
		run(t, f.worktree, "commit", "-qm", "Restore the catalog")
		restoredHead := run(t, f.worktree, "rev-parse", "HEAD")
		started := time.Now()
		restored, err := c.SetupAt(t.Context(), restoredHead)
		t.Logf("%s catalog restored in %v", phase, time.Since(started))
		if err != nil {
			t.Fatal(err)
		}
		restored.Head = inv.Head
		if !proto.Equal(inv, restored) {
			t.Fatal("restored catalog did not restore the inventory")
		}
		t.Logf("%s catalog screens %d -> %d -> %d", phase, len(inv.Screens), len(missing.Screens), len(restored.Screens))
	}
	if os.Getenv("LGTM_WRITE_STUDIO_LOADS") == "1" {
		current, err := os.ReadFile(file)
		if err != nil || !bytes.Equal(current, data) {
			t.Fatal("setup changed during verification")
		}
		write(t, file, string(result))
	}
}
