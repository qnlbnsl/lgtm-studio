package checkout

import (
	"encoding/json"
	"maps"
	"path"
	"slices"
	"strings"

	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/importpaths"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/previewpackages"
	"google.golang.org/protobuf/proto"
)

// Retain locations from the existing committed scan. No second file walk and
// no script bodies, environment variables or package metadata leave the runner.
func (s scanSource) discoveryFacts(inv *web.RepositoryInventory, packages previewpackages.Files, files []string, views map[string]int) {
	const overflow = "The committed source has more evidence than fits in one discovery reply."
	budget := min(24<<10, (58<<10)-proto.Size(inv)-8)
	if budget < 128 {
		inv.Discovery = &web.ImportDiscovery{Questions: []string{overflow}}
		return
	}
	data := &web.ImportDiscovery{}
	add := func(kind, value, file string) bool {
		fact := &web.ImportFact{Component: importpaths.Group(file), Kind: kind, Value: value, Source: file}
		size := proto.Size(fact) + 4
		if size > budget-96 {
			data.Questions = []string{overflow}
			return false
		}
		budget -= size
		data.Facts = append(data.Facts, fact)
		return true
	}
	inv.Discovery = data
	// A sample of each kind per product leaves room for dependency evidence.
	first := map[string]bool{}
	for _, file := range files {
		kind := ""
		switch {
		case views[file] == screenSource || path.Base(file) == "index.html":
			kind = "entry"
		case views[file] == interfaceSource:
			kind = "interface"
		case s.testFiles[file]:
			kind = "test"
		}
		key := importpaths.Group(file) + "\x00" + kind
		if kind != "" && !first[key] {
			if !add(kind, file, file) {
				return
			}
			first[key] = true
		}
	}
	for _, file := range slices.Sorted(maps.Keys(packages)) {
		base := path.Base(file)
		if slices.Contains(previewpackages.NodeLocks, base) || base == "uv.lock" || base == "Cargo.lock" {
			if !add("lockfile", base, file) {
				return
			}
			continue
		}
		if !add("manifest", base, file) {
			return
		}
		if base != "package.json" {
			continue
		}
		var manifest struct{ Scripts map[string]string }
		if json.Unmarshal(packages[file], &manifest) != nil {
			if !add("unreadable", "package manifest", file) {
				return
			}
			continue
		}
		for _, script := range []string{"dev", "preview", "serve", "start", "test"} {
			if strings.TrimSpace(manifest.Scripts[script]) != "" && !add("script", script, file) {
				return
			}
		}
	}
}
