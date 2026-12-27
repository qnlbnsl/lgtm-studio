package harness_test

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/harness"
)

// These tests prove rules 50 to 52 of the design of 2026-12-02 on guardrail files and harness
// settings, on the runner's side: the scan reports the program's path, the pinned parts in the
// runner's cache count as an installed harness, and the recipe of an installation names each
// pinned part.

func foundOf(t *testing.T, found []harness.Found, name harness.Name) harness.Found {
	t.Helper()
	for _, row := range found {
		if row.Harness == name {
			return row
		}
	}
	t.Fatalf("the scan returned no row for %s: %+v", name, found)
	return harness.Found{}
}

// TestScanCountsPinnedPartsAsInstalled: a harness without a program on the search path is
// installed when its pinned parts are in the cache, with the pinned version and without a path.
func TestScanCountsPinnedPartsAsInstalled(t *testing.T) {
	t.Parallel()
	// The scan probes the harnesses side by side, so it asks the cache from several goroutines.
	var mu sync.Mutex
	asked := map[harness.Name]bool{}
	found := harness.Scan(context.Background(), harness.ScanOptions{
		SearchPath: []string{t.TempDir()}, Home: t.TempDir(),
		Pinned: func(name harness.Name) (string, bool) {
			mu.Lock()
			defer mu.Unlock()
			asked[name] = true
			return "0.172.0", name == harness.Codex
		},
	})
	codex := foundOf(t, found, harness.Codex)
	if !codex.Installed || codex.Version != "0.172.0" || codex.Path != "" || codex.Problem != harness.ProblemNone {
		t.Fatalf("Codex from the cache = %+v, want installed 0.172.0 without a path", codex)
	}
	if claude := foundOf(t, found, harness.Claude); claude.Installed || claude.Version != "" {
		t.Fatalf("Claude Code without a program or cached parts = %+v, want not installed", claude)
	}
	if !asked[harness.Codex] || !asked[harness.Claude] {
		t.Fatalf("the scan asked the cache only for %v", asked)
	}
}

// TestScanPrefersTheProgramOnTheSearchPath: a program on the search path wins over the cache, and
// its path leaves the machine with its version.
func TestScanPrefersTheProgramOnTheSearchPath(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "opencode"), []byte("#!/bin/sh\necho 1.0.0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	program := filepath.Join(dir, "codex")
	if err := os.WriteFile(program, []byte("#!/bin/sh\necho 'codex-cli 0.98.0'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	found := harness.Scan(context.Background(), harness.ScanOptions{
		SearchPath: []string{dir}, Home: t.TempDir(),
		Pinned: func(harness.Name) (string, bool) { return "0.172.0", true },
	})
	if oc := foundOf(t, found, harness.OpenCode); !oc.Installed || oc.Version != "0.172.0" || oc.Path != "" {
		t.Fatal("OpenCode should report the verified cache instead of an unrelated installation")
	}
	if codex := foundOf(t, found, harness.Codex); !codex.Installed || codex.Version != "0.98.0" || codex.Path != program {
		t.Fatalf("Codex on the search path = %+v, want 0.98.0 at %s", codex, program)
	}
}

// TestDefaultScanOptionsNameTheAdapterCache: the cache is the folder adapter of the runner's state
// folder, as the runner's agent supervisor uses it.
func TestDefaultScanOptionsNameTheAdapterCache(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	env := map[string]string{"HOME": home}
	options := harness.DefaultScanOptions(func(name string) string { return env[name] })
	if want := filepath.Join(home, ".local", "state", "lgtm-runner", "adapter"); options.AdapterCache != want {
		t.Fatalf("AdapterCache = %q, want %q", options.AdapterCache, want)
	}
	state := t.TempDir()
	env["LGTM_RUNNER_STATE_DIR"] = state
	options = harness.DefaultScanOptions(func(name string) string { return env[name] })
	if want := filepath.Join(state, "adapter"); options.AdapterCache != want {
		t.Fatalf("AdapterCache = %q, want %q", options.AdapterCache, want)
	}
}

// plantPinned publishes the entries of a harness in cache as the adapter cache does: private
// folders, read-only entries, and members of the pinned sizes at mode 0500. The members are sparse,
// so a test writes no real archive.
func plantPinned(t *testing.T, cache, name string) []agents.PinnedEntry {
	t.Helper()
	entries := agents.PinnedEntries(name)
	if len(entries) == 0 {
		t.Skipf("no pinned parts of %s for this machine", name)
	}
	for _, entry := range entries {
		folder := filepath.Join(cache, entry.Folder)
		if err := os.MkdirAll(folder, 0o700); err != nil {
			t.Fatal(err)
		}
		for _, member := range entry.Members {
			path := filepath.Join(folder, member.Name)
			file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0o700)
			if err != nil {
				t.Fatal(err)
			}
			if err := file.Truncate(member.Size); err != nil {
				t.Fatal(err)
			}
			if err := file.Close(); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(path, 0o500); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.Chmod(folder, 0o500); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(folder, 0o700) })
	}
	return entries
}

// TestPinnedInCacheFindsPublishedParts: the cache holds Claude Code or Codex only when every
// entry of its pinned parts is published with every member at its size. A missing member, as an
// installation that stopped leaves it, does not count.
func TestPinnedInCacheFindsPublishedParts(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ harness, version string }{{"claude", "2.1.355"}, {"codex", "0.172.0"}} {
		t.Run(tc.harness, func(t *testing.T) {
			t.Parallel()
			cache := filepath.Join(t.TempDir(), "adapter")
			if version, ok := agents.PinnedInCache(cache, tc.harness); ok {
				t.Fatalf("an empty cache holds %s %s", tc.harness, version)
			}
			entries := plantPinned(t, cache, tc.harness)
			if version, ok := agents.PinnedInCache(cache, tc.harness); !ok || version != tc.version {
				t.Fatalf("PinnedInCache = %q, %v, want %q, true", version, ok, tc.harness)
			}
			last := entries[len(entries)-1]
			folder := filepath.Join(cache, last.Folder)
			if err := os.Chmod(folder, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.Remove(filepath.Join(folder, last.Members[0].Name)); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(folder, 0o500); err != nil {
				t.Fatal(err)
			}
			if _, ok := agents.PinnedInCache(cache, tc.harness); ok {
				t.Fatalf("a cache without %s of %s still counts as installed", last.Members[0].Name, last.Folder)
			}
		})
	}
	if _, ok := agents.PinnedInCache(t.TempDir(), "gemini"); ok {
		t.Fatal("Gemini has no pinned parts and counts as installed")
	}
}

// TestInstallRecipeNamesEachPart: the recipe that an installation's output starts with names each
// pinned part's version, publisher's page, licence, checksum and install command.
func TestInstallRecipeNamesEachPart(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"claude", "codex"} {
		parts := agents.PinnedParts(name)
		if len(parts) == 0 {
			t.Skipf("no pinned parts of %s for this machine", name)
		}
		recipe := agents.InstallRecipe(name)
		for _, part := range parts {
			for _, fact := range []string{part.Name, part.Version, part.Publisher, part.Licence, part.SHA256, part.URL} {
				if fact == "" || !bytes.Contains(recipe, []byte(fact)) {
					t.Fatalf("the recipe of %s lacks %q of %s:\n%s", name, fact, part.Asset, recipe)
				}
			}
			command := "echo \"" + part.SHA256 + "  " + part.Asset + "\" | sha256sum --check"
			if !bytes.Contains(recipe, []byte(command)) {
				t.Fatalf("the recipe of %s lacks the check of %s:\n%s", name, part.Asset, recipe)
			}
		}
	}
	codex := agents.PinnedParts("codex")
	var names []string
	for _, part := range codex {
		names = append(names, part.Name)
	}
	for _, want := range []string{"Codex ACP adapter", "Node.js", "Codex", "Codex tool host", "ripgrep"} {
		if !strings.Contains(strings.Join(names, "\n")+"\n", want+"\n") {
			t.Fatalf("the pinned parts of Codex are %q, without %q", names, want)
		}
	}
	if len(agents.InstallRecipe("gemini")) != 0 {
		t.Fatal("Gemini has a recipe of pinned parts")
	}
}
