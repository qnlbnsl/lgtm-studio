package testsource

import (
	"context"
	"slices"
	"strings"
)

// The marker words of rule 35 that the client reports from the root of a source, so that the
// server can choose its shipped settings. The marker go-darwin of sprint 3 is not reported yet.
var rootMarkers = map[string]bool{
	"go.mod": true, "package.json": true, "pnpm-lock.yaml": true, "package-lock.json": true,
	"pyproject.toml": true, "requirements.txt": true, "uv.lock": true,
}

// playwrightConfigs are the names of a configuration of Playwright at the root of a source.
var playwrightConfigs = map[string]bool{
	"playwright.config.ts": true, "playwright.config.js": true, "playwright.config.mjs": true,
	"playwright.config.cjs": true, "playwright.config.mts": true, "playwright.config.cts": true,
}

// packageJSONLimit bounds the package.json that the client reads for the marker playwright.
const packageJSONLimit = 1 << 20

// readMarkers returns the marker words of the root of tree, sorted. The marker playwright stands
// for a configuration of Playwright at the root, or a package.json that names @playwright/test.
func readMarkers(ctx context.Context, git, folder, tree string) ([]string, error) {
	out, err := runGit(ctx, git, folder, nil, nil, "ls-tree", "-z", "--name-only", "--full-tree", tree)
	if err != nil {
		return nil, err
	}
	markers := []string{}
	playwright, packageJSON := false, false
	for name := range strings.SplitSeq(strings.TrimSuffix(out, "\x00"), "\x00") {
		switch {
		case rootMarkers[name]:
			markers = append(markers, name)
			packageJSON = packageJSON || name == "package.json"
		case playwrightConfigs[name]:
			playwright = true
		}
	}
	if !playwright && packageJSON {
		data, found, err := readBlob(ctx, git, folder, tree, "package.json", packageJSONLimit)
		if err != nil {
			return nil, err
		}
		playwright = found && strings.Contains(string(data), `"@playwright/test"`)
	}
	if playwright {
		markers = append(markers, "playwright")
	}
	slices.Sort(markers)
	return markers, nil
}
