package testsource

import (
	"bufio"
	"bytes"
	"context"
	"slices"
	"strings"
)

// The marker words of rule 35 that the runner reports from the root of a source, so that the
// server can choose its shipped settings.
var rootMarkers = map[string]bool{
	"go.mod": true, "package.json": true, "pnpm-lock.yaml": true, "package-lock.json": true,
	"pyproject.toml": true, "requirements.txt": true, "uv.lock": true,
}

// playwrightConfigs are the names of a configuration of Playwright at the root of a source.
var playwrightConfigs = map[string]bool{
	"playwright.config.ts": true, "playwright.config.js": true, "playwright.config.mjs": true,
	"playwright.config.cjs": true, "playwright.config.mts": true, "playwright.config.cts": true,
}

// packageJSONLimit bounds the package.json that the runner reads for the marker playwright.
const packageJSONLimit = 1 << 20

// ImportMarkers shares preset detection between import and execution.
func ImportMarkers(ctx context.Context, git, folder, head string) ([]string, error) {
	return readMarkers(ctx, git, folder, head)
}

// readMarkers returns the sorted marker words of the tree. Only go-darwin looks below the root.
func readMarkers(ctx context.Context, git, folder, tree string) ([]string, error) {
	// Use the standard mode, type, object and tab-separated path on older Git too.
	// With -z the path is literal and may contain further tabs or newlines.
	cmd := gitCommand(ctx, git, folder, nil, "ls-tree", "-rz", "--full-tree", tree)
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	release, err := startGit(cmd)
	if err != nil {
		out.Close()
		return nil, ErrUnreadable
	}
	defer release()
	entries := bufio.NewScanner(out)
	entries.Split(splitTreeEntry)
	markers := []string{}
	playwright, packageJSON, darwin := false, false, false
	for entries.Scan() {
		meta, name, ok := strings.Cut(entries.Text(), "\t")
		fields := strings.Fields(meta)
		if !ok || len(fields) != 3 || fields[1] != "blob" {
			continue
		}
		darwin = darwin || strings.HasSuffix(name, "_darwin.go") || strings.HasSuffix(name, "_darwin_test.go")
		if strings.ContainsRune(name, '/') {
			continue
		}
		switch {
		case rootMarkers[name]:
			markers = append(markers, name)
			packageJSON = packageJSON || name == "package.json"
		case playwrightConfigs[name]:
			playwright = true
		}
	}
	if entries.Err() != nil {
		out.Close()
	}
	waitErr := cmd.Wait()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if waitErr != nil || entries.Err() != nil {
		return nil, ErrUnreadable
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
	if darwin {
		markers = append(markers, "go-darwin")
	}
	slices.Sort(markers)
	return markers, nil
}

func splitTreeEntry(data []byte, atEOF bool) (int, []byte, error) {
	if end := bytes.IndexByte(data, 0); end >= 0 {
		return end + 1, data[:end], nil
	}
	if atEOF && len(data) > 0 {
		return 0, nil, ErrUnreadable
	}
	return 0, nil, nil
}
