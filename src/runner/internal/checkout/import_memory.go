package checkout

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"unicode/utf8"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/importlimits"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/importpaths"
)

const guideFile = ".lgtm/repository.md"
const setupLimit = importlimits.SetupBytes

// Committed object names bind paths to the bytes checked at delivery. Git
// never traverses a symbolic link when listing a literal tree path.
func (c *Checkout) importObjects(ctx context.Context, head string, paths []string) (map[string]string, bool) {
	return c.treeObjects(ctx, head, paths, nil)
}

func (c *Checkout) treeObjects(ctx context.Context, head string, paths []string, dirs map[string]bool) (map[string]string, bool) {
	objects := map[string]string{}
	if len(paths) > importlimits.Paths {
		return nil, false
	}
	for batch := range slices.Chunk(paths, 96) {
		for _, p := range batch {
			if !assetName(p) || p == setupPath {
				return nil, false
			}
		}
		args := append([]string{"--no-replace-objects", "--literal-pathspecs", "ls-tree", "-tz", "--full-tree", head, "--"}, batch...)
		out, code, err := gitRun(ctx, c.git, c.Path, nil, 1<<20, args...)
		if err != nil || code != 0 {
			return nil, false
		}
		for _, line := range bytes.Split(out, []byte{0}) {
			if len(line) == 0 {
				continue
			}
			meta, p, ok := strings.Cut(string(line), "\t")
			fields := strings.Fields(meta)
			if !ok || len(fields) != 3 || !validObjectName(fields[2]) {
				return nil, false
			}
			switch fields[0] {
			case "040000":
				if !slices.Contains(batch, p) {
					continue
				}
				if dirs != nil {
					dirs[p] = true
					continue
				}
				fallthrough
			case "100644", "100755":
				objects[p] = fields[2]
			}
		}
	}
	return objects, true
}

func (c *Checkout) verifyMemory(ctx context.Context, inv *web.RepositoryInventory, d setupDocument) bool {
	inv.OutstandingParts = slices.Clone(d.Deferred)
	if len(d.Objects) == 0 {
		return len(d.Index) == 0
	}
	var paths []string
	for p, id := range d.Objects {
		if !validObjectName(id) {
			return false
		}
		paths = append(paths, p)
	}
	actual, ok := c.importObjects(ctx, inv.Head, paths)
	if !ok {
		return false
	}
	add := func(part string) {
		if !slices.Contains(inv.OutstandingParts, part) {
			inv.OutstandingParts = append(inv.OutstandingParts, part)
		}
	}
	stale := make(map[string]bool)
	for p, id := range d.Objects {
		if p == guideFile {
			if actual[p] != id {
				add("guide")
				continue
			}
			data, code, err := gitRun(ctx, c.git, c.Path, nil, 16385, "cat-file", "blob", id)
			if err != nil || code != 0 || len(data) > 16384 || strings.TrimSpace(string(data)) == "" || !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 {
				add("guide")
				continue
			}
			inv.RepositoryGuide = string(data)
			continue
		}
		if actual[p] != id {
			stale[p] = true
		}
	}
	for parent, children := range d.Loads {
		if d.Objects[parent] == "" {
			return false
		}
		for _, child := range children {
			if d.Objects[child] == "" {
				return false
			}
		}
	}
	d.Loads.invalidate(stale)
	if len(stale) > 0 {
		var index portableAssets
		if len(d.Index) > 0 && json.Unmarshal(d.Index, &index) != nil {
			return false
		}
		for _, source := range index.Design.GetSourcePaths() {
			if importpaths.DesignGuide(source) && len(d.Loads[source]) == 0 {
				delete(stale, source)
			}
		}
	}
	if len(stale) > 0 {
		inv.StaleAssets = fmt.Sprintf("%x", sha256.Sum256([]byte(strings.Join(slices.Sorted(maps.Keys(stale)), "\x00"))))
		add("interface")
		return retainFreshAssets(inv, d.Index, stale)
	}
	if len(d.Index) > 0 {
		var compact bytes.Buffer
		if json.Compact(&compact, d.Index) != nil {
			return false
		}
		inv.AssetIndex = compact.Bytes()
	}
	return true
}

type portableAssets struct {
	Outdated bool                      `json:"outdated,omitempty"`
	Version  int                       `json:"version"`
	Design   *link.RecordDesignRequest `json:"design,omitempty"`
	Mockups  *link.RecordMocksRequest  `json:"mockups,omitempty"`
}

// PreviewSite reads the sample site's declaration without running Git or opening any assets.
func PreviewSite(data []byte) *link.MockPreviewSite {
	var setup setupDocument
	var index portableAssets
	if !utf8.Valid(data) || json.Unmarshal(data, &setup) != nil || !validSetup(setup) ||
		json.Unmarshal(setup.Index, &index) != nil || index.Version != 1 {
		return nil
	}
	site := index.Mockups.GetPreviewSite()
	if !importlimits.ValidPreviewSite(site.GetCommand(), site.GetPort()) {
		return nil
	}
	return site
}

// A preview and the design are independent records. A changed component
// invalidates only the screens that use it. Keep the portable metadata in
// sync with the paths so the receiving server can validate it as usual.
func retainFreshAssets(inv *web.RepositoryInventory, data []byte, stale map[string]bool) bool {
	var index portableAssets
	if len(data) > 0 && (json.Unmarshal(data, &index) != nil || index.Version != 1) {
		return false
	}
	d := index.Design
	if stale[inv.Design] {
		inv.Design, index.Design = "", nil
	} else if d != nil {
		// The drawing is still the recorded blob. Drop references that can no
		// longer be opened and retain the fact that it needs a new review.
		d.SourcePaths = slices.DeleteFunc(d.SourcePaths, func(p string) bool {
			if stale[p] {
				index.Outdated = true
			}
			return stale[p]
		})
		d.Flows = slices.DeleteFunc(d.Flows, func(f *link.DesignFlowRecord) bool { return stale[f.GetPath()] })
		for _, component := range d.Components {
			if stale[component.GetDemoPath()] {
				component.DemoPath = ""
			}
		}
	}
	if m := index.Mockups; m != nil {
		// Never promote paths supplied only by the index to the inventory.
		if len(m.Screens) != len(inv.Screens) {
			return false
		}
		for _, screen := range m.Screens {
			if !slices.Contains(inv.Screens, screen.GetPath()) {
				return false
			}
		}
		if stale[m.DesignFile] {
			m.DesignFile = ""
		}
		drop := map[string]bool{}
		for _, c := range m.Components {
			if stale[c.GetSourcePath()] || stale[c.GetDemoPath()] {
				for _, id := range c.GetScreenIds() {
					drop[id] = true
				}
			}
		}
		inv.Screens = nil
		m.Screens = slices.DeleteFunc(m.Screens, func(s *link.MockScreenRecord) bool {
			if drop[s.GetId()] || stale[s.GetPath()] || slices.ContainsFunc(s.GetStates(), func(state *link.MockStateRecord) bool { return stale[state.GetPath()] }) {
				drop[s.GetId()] = true
				return true
			}
			inv.Screens = append(inv.Screens, s.GetPath())
			return false
		})
		strip := func(ids *[]string) bool {
			if len(*ids) == 0 {
				return false
			}
			*ids = slices.DeleteFunc(*ids, func(id string) bool { return drop[id] })
			return len(*ids) == 0
		}
		m.Components = slices.DeleteFunc(m.Components, func(c *link.MockComponentRecord) bool {
			if c == nil || stale[c.SourcePath] || stale[c.DemoPath] {
				return true
			}
			// A fresh demo can still open after its last screen changes.
			lostLastScreen := strip(&c.ScreenIds)
			return lostLastScreen && c.DemoPath == ""
		})
		m.Fields = slices.DeleteFunc(m.Fields, func(f *link.MockFieldRecord) bool { return f == nil || strip(&f.ScreenIds) })
		if len(m.Screens) == 0 && len(m.Components) == 0 {
			index.Mockups = nil
		}
	} else {
		inv.Screens = slices.DeleteFunc(inv.Screens, func(path string) bool { return stale[path] })
	}
	if index.Design != nil || index.Mockups != nil {
		b, err := json.Marshal(index)
		if err != nil {
			return false
		}
		inv.AssetIndex = b
	}
	return true
}
