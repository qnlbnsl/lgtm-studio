package checkout

import (
	"bytes"
	"context"
	"encoding/json"
	"slices"
	"strings"
	"unicode/utf8"

	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

const guideFile = ".lgtm/repository.md"
const setupLimit = 512 << 10

// Committed object names bind paths to the bytes checked at delivery. Git
// never traverses a symbolic link when listing a literal tree path.
func (c *Checkout) importObjects(ctx context.Context, head string, paths []string) (map[string]string, bool) {
	objects := map[string]string{}
	if len(paths) > 2048 {
		return nil, false
	}
	for batch := range slices.Chunk(paths, 96) {
		for _, p := range batch {
			if !assetName(p) || p == setupPath {
				return nil, false
			}
		}
		args := append([]string{"--literal-pathspecs", "ls-tree", "-z", "--full-tree", head, "--"}, batch...)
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
			case "100644", "100755", "040000":
				objects[p] = fields[2]
			}
		}
	}
	return objects, true
}

func (c *Checkout) verifyMemory(ctx context.Context, inv *web.RepositoryInventory, d setupDocument) bool {
	if d.Basic && (len(d.Objects) > 0 || len(d.Index) > 0 || len(d.Deferred) > 0) {
		return false
	}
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
			add("interface")
		}
	}
	if !slices.Contains(inv.OutstandingParts, "interface") && len(d.Index) > 0 {
		var compact bytes.Buffer
		if json.Compact(&compact, d.Index) != nil {
			return false
		}
		inv.AssetIndex = compact.Bytes()
	}
	if slices.Contains(inv.OutstandingParts, "interface") {
		// Never restore the old record against a different application.
		inv.Design = ""
		inv.Screens = nil
	}
	return true
}
