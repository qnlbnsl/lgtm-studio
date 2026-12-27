package agents

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/config"
)

// Rules 1 and 2 of stage 2, part 7: each harness has one profile, the empty name is Claude Code's,
// and a harness without a profile is refused at every entry.
func TestHarnessProfiles(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"claude", "codex", "opencode"} {
		if harnessProfileOf(name) == nil || harnessProfileOf(name).name != name || !knownHarness(name) || !KnownHarness(name) {
			t.Fatalf("the harness %s has no profile", name)
		}
	}
	if harnessProfileOf("") != harnessProfileOf("claude") {
		t.Fatal("the empty name is not Claude Code's profile")
	}
	for _, name := range []string{"other", "Claude", "codex "} {
		if harnessProfileOf(name) != nil || knownHarness(name) || KnownHarness(name) || HarnessDefaultMode(name) != "" {
			t.Fatalf("the harness %q without a profile is admitted", name)
		}
		if harnessPermissionMode(name, linkv1.PermissionLevel_PERMISSION_LEVEL_AUTOMATIC_REVIEW) != "" ||
			harnessHasStartReport(name) || harnessCompactionCommand(name) != "" {
			t.Fatalf("the harness %q without a profile falls back to Claude Code's profile", name)
		}
		if validGuardLaunch(adapterLaunch{Program: "/cache/agent", Harness: name, Members: map[string][32]byte{"/cache/agent": {}}}) {
			t.Fatalf("the guard accepts a launch of the harness %q", name)
		}
	}
	// Claude Code's and Codex's behaviour is unchanged, except that Codex names no mode for "Ask
	// before every change" (issue 272).
	for _, row := range []struct {
		harness string
		modes   [5]string
		def     string
		report  bool
	}{
		{"claude", [5]string{"plan", "default", "acceptEdits", "auto", "bypassPermissions"}, "auto", true},
		{"codex", [5]string{"read-only", "", "workspace-write", "agent", "agent-full-access"}, "agent", false},
	} {
		for i, want := range row.modes {
			if got := harnessPermissionMode(row.harness, linkv1.PermissionLevel(i+1)); got != want {
				t.Fatalf("the %s mode of level %d is %q, want %q", row.harness, i+1, got, want)
			}
		}
		if HarnessDefaultMode(row.harness) != row.def || harnessHasStartReport(row.harness) != row.report ||
			harnessCompactionCommand(row.harness) != "/compact" {
			t.Fatalf("the profile of %s changed its default mode, start report or compaction", row.harness)
		}
	}
	if requestOptionMode("claude", "allow-once") != "plan" || requestOptionMode("codex", "allow-once") != "" {
		t.Fatal("the option allow-once changed its meaning")
	}
}

// Rule 1: a third harness gets its own profile, never Claude Code's variables or session options.
// The cheapest wrong profile, "every harness that is not Codex is Claude Code", fails here.
func TestHarnessProfileHasNoFallback(t *testing.T) {
	// Serial. This case changes the shared harnessProfiles setting.
	profile := &harnessProfile{
		name:       "stand-in",
		levelModes: [5]string{"plan", "default", "autoEdit", "autoEdit", "yolo"},
		environment: func(launch adapterLaunch) []string {
			return []string{"STAND_IN_HOME=/state/agents/one"}
		},
	}
	harnessProfiles[profile.name] = profile
	t.Cleanup(func() { delete(harnessProfiles, profile.name) })

	if !knownHarness("stand-in") || harnessDefaultMode("stand-in") != "autoEdit" ||
		harnessModeLevel("stand-in", "yolo") != linkv1.PermissionLevel_PERMISSION_LEVEL_FULL_ACCESS ||
		harnessModeLevel("stand-in", "autoEdit") != linkv1.PermissionLevel_PERMISSION_LEVEL_EDIT_WITHOUT_ASKING ||
		!harnessRecognizedMode("stand-in")("yolo") || harnessRecognizedMode("stand-in")("bypassPermissions") {
		t.Fatal("the stand-in's levels do not map to its own modes")
	}
	if requestOptionMode("stand-in", "allow-once") != "" || harnessHasStartReport("stand-in") ||
		harnessCompactionCommand("stand-in") != "" {
		t.Fatal("the stand-in took Claude Code's plan option, start report or compaction")
	}
	params, ok := harnessNewSessionParams("stand-in", "/work").(map[string]any)
	if !ok || params["cwd"] != "/work" || params["_meta"] != nil {
		t.Fatal("the stand-in's session/new carries Claude Code's options")
	}
	session := &acpSession{harness: "stand-in", setup: acpSessionSetup{Harness: "stand-in", Instructions: "Role."}}
	if params, ok := session.sessionParams("/work").(map[string]any); !ok || params["_meta"] != nil || params["systemPrompt"] != nil {
		t.Fatal("the stand-in's session carries Claude Code's or Codex's options")
	}
	env, ok := guardEnvironment([]string{"HOME=/home/owner", "PATH=/usr/bin"}, adapterLaunch{Harness: "stand-in"})
	if !ok || !slices.Contains(env, "STAND_IN_HOME=/state/agents/one") {
		t.Fatal("the stand-in's launch lacks its own fixed variables")
	}
	for _, value := range env {
		if strings.HasPrefix(value, "CLAUDE_") || strings.HasPrefix(value, "CODEX_") ||
			strings.HasPrefix(value, "ENABLE_CLAUDEAI") || strings.HasPrefix(value, "DISABLE_AUTOUPDATER") {
			t.Fatalf("the stand-in's launch carries %q", strings.SplitN(value, "=", 2)[0])
		}
	}
}

// Rule 19: the variables of Antigravity's and Cursor's homes, keys and browser come only from the
// runner's launch, and agent_environment refuses their prefixes.
func TestRefusedHarnessVariables(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"AGY_HOME", "XDG_DATA_HOME", "GEMINI_API_KEY", "GEMINI_CLI_HOME", "GOOGLE_APPLICATION_CREDENTIALS",
		"GOOGLE_CLOUD_PROJECT", "CURSOR_API_KEY", "CURSOR_CONFIG_DIR", "XAI_API_KEY", "XDG_CONFIG_HOME"} {
		if !config.RefusedAgentEnvironmentName(name) {
			t.Fatalf("agent_environment admits %s", name)
		}
	}
	for _, name := range []string{"GEMINIX", "CURSORS", "MY_GOOGLE_KEY"} {
		if config.RefusedAgentEnvironmentName(name) {
			t.Fatalf("agent_environment refuses %s", name)
		}
	}
	launchOnly := []string{"GEMINI_CLI_HOME=/elsewhere", "CURSOR_CONFIG_DIR=/elsewhere", "XDG_CONFIG_HOME=/elsewhere",
		"CURSOR_API_KEY=key", "NO_BROWSER=true"}
	source := append([]string{"HOME=/home/owner", "PATH=/usr/bin"}, launchOnly...)
	source = append(source, AgentEnvironmentVariable+"=GEMINI_CLI_HOME CURSOR_CONFIG_DIR XDG_CONFIG_HOME CURSOR_API_KEY NO_BROWSER")
	for _, harness := range []string{"claude", "codex"} {
		env, ok := guardEnvironment(source, adapterLaunch{Harness: harness})
		if !ok {
			t.Fatalf("the guard refused the %s environment", harness)
		}
		for _, value := range launchOnly {
			if slices.Contains(env, value) {
				t.Fatalf("the %s launch took %q from the service's environment", harness, strings.SplitN(value, "=", 2)[0])
			}
		}
	}
}

// Rule 7: a pinned part may hold several members. Every listed member is stored and verified, a
// member that is not listed is not stored, and a missing listed member fails the installation.
func TestPartWithSeveralMembers(t *testing.T) {
	t.Parallel()
	root := claimTestRoot(t)
	t.Cleanup(func() {
		_ = filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
			if err == nil && entry.IsDir() {
				return os.Chmod(path, 0o700)
			}
			return nil
		})
	})
	program, library := []byte("#!/bin/sh\nexit 0\n"), []byte("library bytes")
	for _, asset := range []string{"bundle.zip", "bundle.tar.gz"} {
		archive := makeAdapterFixtureArchive(t, asset, []adapterFixtureMember{
			{name: "bundle/gemini.js", data: program},
			{name: "bundle/tree-sitter.wasm", data: library},
			{name: "bundle/README.md", data: []byte("not listed")},
		})
		part := adapterPart{
			URL: "https://example.invalid/" + asset, Asset: asset, Version: "bundle-1",
			ArchiveSHA256: sha256.Sum256(archive), Member: "bundle/gemini.js", Stored: "gemini.js",
			MemberSHA256: sha256.Sum256(program), MemberSize: int64(len(program)),
			Extras: []adapterPartMember{{Member: "bundle/tree-sitter.wasm", Stored: "tree-sitter.wasm",
				SHA256: sha256.Sum256(library), Size: int64(len(library))}},
		}
		open := func(context.Context, string) (io.ReadCloser, error) {
			return io.NopCloser(bytes.NewReader(archive)), nil
		}
		cache := &adapterCache{root: filepath.Join(root, strings.ReplaceAll(asset, ".", "-")), part: &part, openArchive: open}
		if _, err := cache.resolve(t.Context(), false); err == nil {
			t.Fatal("a start resolved a part that no description installed")
		}
		launch, err := cache.resolve(t.Context(), true)
		if err != nil {
			t.Fatalf("the part of %s with two members was not installed", asset)
		}
		entry := filepath.Dir(launch.Program)
		if filepath.Base(launch.Program) != "gemini.js" || len(launch.Members) != 2 ||
			launch.Members[filepath.Join(entry, "tree-sitter.wasm")] != sha256.Sum256(library) {
			t.Fatalf("the launch of %s does not verify both members", asset)
		}
		names, err := os.ReadDir(entry)
		if err != nil || len(names) != 2 {
			t.Fatalf("the entry of %s holds a member that is not listed", asset)
		}
		if again, err := cache.resolve(t.Context(), false); err != nil || again.Program != launch.Program {
			t.Fatalf("a start did not resolve the installed part of %s", asset)
		}

		// A listed member that the archive lacks fails the installation.
		missing := part
		missing.Extras = append(slices.Clone(part.Extras), adapterPartMember{Member: "bundle/absent.wasm", Stored: "absent.wasm",
			SHA256: sha256.Sum256(nil), Size: 0})
		refused := &adapterCache{root: filepath.Join(root, "missing-"+strings.ReplaceAll(asset, ".", "-")), part: &missing, openArchive: open}
		if _, err := refused.resolve(t.Context(), true); err == nil {
			t.Fatalf("a part of %s without a listed member was installed", asset)
		}
	}
	// A stored name is one name inside the entry.
	for _, stored := range []string{"../escape", "a/b", ".", ""} {
		part := adapterPart{Asset: "bundle.zip", Version: "v", Member: "m", Stored: "m",
			Extras: []adapterPartMember{{Member: "x", Stored: stored}}}
		cache := &adapterCache{root: filepath.Join(root, "names"), part: &part,
			openArchive: func(context.Context, string) (io.ReadCloser, error) { return nil, errors.New("no transfer") }}
		if _, err := cache.resolve(t.Context(), true); !errors.Is(err, errGuardAdapter) || validPartMembers(&part) {
			t.Fatalf("a member stored as %q was admitted", stored)
		}
	}
}

// Codex has no setting that asks before every change, so the owner decided on 2026-12-05 that Codex
// does not offer "Ask before every change" (issue 272). Its profile names no mode for the level, so
// a start or a change of level to it is refused: a start's configuration refuses an empty mode, and
// a change of level returns false for it. Read only still maps to read-only.
func TestCodexOffersNoLevelThatAsksBeforeEveryChange(t *testing.T) {
	t.Parallel()
	if mode := harnessPermissionMode(codexHarness, linkv1.PermissionLevel_PERMISSION_LEVEL_ASK_BEFORE_EVERY_CHANGE); mode != "" {
		t.Fatalf("Codex maps \"Ask before every change\" to the mode %q, want none", mode)
	}
	if acpIdentifier("", 128) {
		t.Fatal("an empty mode passes the check of a start's mode")
	}
	if level := harnessModeLevel(codexHarness, "read-only"); level != linkv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY {
		t.Fatalf("Codex's read-only is the level %s, want Read only", level)
	}
	if !harnessRecognizedMode(codexHarness)("read-only") || harnessRecognizedMode(codexHarness)("") {
		t.Fatal("Codex's recognized modes changed")
	}
	for _, harness := range []string{claudeHarness, cursorHarness, antigravityHarness} {
		if harnessPermissionMode(harness, linkv1.PermissionLevel_PERMISSION_LEVEL_ASK_BEFORE_EVERY_CHANGE) == "" {
			t.Errorf("%s lost its mode of \"Ask before every change\"", harness)
		}
	}
	// The profile is the one source of the offered levels: the harness description carries them
	// to the server's checks and the website's menus (issue 272, review M5).
	all := []linkv1.PermissionLevel{1, 2, 3, 4, 5}
	for harness, want := range map[string][]linkv1.PermissionLevel{
		codexHarness: {1, 3, 4, 5}, claudeHarness: all, cursorHarness: all, antigravityHarness: all,
	} {
		if got := harnessProfileOf(harness).offeredLevels(); !slices.Equal(got, want) {
			t.Errorf("%s offers the levels %v, want %v", harness, got, want)
		}
	}
}
