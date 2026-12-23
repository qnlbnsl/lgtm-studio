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
)

// The Codex adapter offers these modes, and an owner's permission profile beside them.
func codexFixtureConfig(mode string) []acpFields {
	return []acpFields{
		acpSelect("mode", "mode", mode, acpChoice("read-only", "Read-only"), acpChoice("workspace-write", "Workspace access"),
			acpChoice("agent", "Auto review"), acpChoice("agent-full-access", "Full access"),
			acpChoice("permission-profile:owner", "owner")),
		acpSelect("model", "model", "gpt-fixture", acpChoice("gpt-fixture", "GPT fixture")),
		acpSelect("reasoning_effort", "thought_level", "medium", acpChoice("low", "Low"), acpChoice("medium", "Medium")),
	}
}

func TestCodexPins(t *testing.T) {
	t.Parallel()
	for _, platform := range []adapterPlatform{
		{OS: "linux", Arch: "amd64", GNU: true}, {OS: "linux", Arch: "arm64", GNU: true, Musl: true},
		{OS: "darwin", Arch: "arm64"},
	} {
		pins, ok := codexPinsForPlatform(platform)
		if !ok {
			t.Fatalf("no Codex pin for %s/%s", platform.OS, platform.Arch)
		}
		for _, part := range []adapterPart{pins.Script, pins.Node, pins.Codex, pins.Ripgrep} {
			if !strings.HasPrefix(part.URL, "https://") || part.Asset == "" || part.Member == "" ||
				part.MemberSize <= 0 || part.ArchiveSHA256 == ([32]byte{}) || part.MemberSHA256 == ([32]byte{}) {
				t.Fatalf("an incomplete Codex part for %s/%s", platform.OS, platform.Arch)
			}
		}
		if pins.Script.Stored != codexScriptName || pins.Node.Stored != codexNodeName || pins.Codex.Stored != codexBinaryName ||
			pins.Ripgrep.Stored != codexRipgrepName {
			t.Fatal("a Codex part is stored under the wrong name")
		}
	}
	for _, platform := range []adapterPlatform{
		{OS: "linux", Arch: "amd64", Musl: true}, {OS: "darwin", Arch: "amd64"}, {OS: "linux", Arch: "386", GNU: true},
	} {
		if _, ok := codexPinsForPlatform(platform); ok {
			t.Fatalf("a Codex pin for %s/%s, where Node has no pinned build", platform.OS, platform.Arch)
		}
	}
}

func TestCodexPartsInstall(t *testing.T) {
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
	contents := map[string][]byte{"node": []byte("#!/bin/sh\n"), "script": []byte("export {};\n"), "codex": []byte("#!/bin/sh\n"),
		"rg": []byte("#!/bin/sh\nexit 0\n")}
	archives := map[string][]byte{}
	part := func(asset, member, stored, key string, extra ...adapterFixtureMember) adapterPart {
		members := append([]adapterFixtureMember{{name: member, data: contents[key]}}, extra...)
		archives[asset] = makeAdapterFixtureArchive(t, asset, members)
		return adapterPart{
			URL: "https://example.invalid/" + asset, Asset: asset, Version: key + "-1",
			ArchiveSHA256: sha256.Sum256(archives[asset]), Member: member, Stored: stored,
			MemberSHA256: sha256.Sum256(contents[key]), MemberSize: int64(len(contents[key])),
		}
	}
	pins := codexPins{
		Script: part("codex-acp.tgz", "package/dist/index.js", codexScriptName, "script",
			adapterFixtureMember{name: "package/package.json", data: []byte("{}")}),
		Node: part("node.tar.gz", "node-v1/bin/node", codexNodeName, "node",
			adapterFixtureMember{name: "node-v1/README.md", data: []byte("readme")}),
		Codex:   part("codex.tar.gz", "codex-target", codexBinaryName, "codex"),
		Ripgrep: part("ripgrep.tar.gz", "ripgrep-1-target/rg", codexRipgrepName, "rg"),
	}
	var fetched []string
	hooks := adapterCacheHooks{openArchive: func(_ context.Context, asset string) (io.ReadCloser, error) {
		fetched = append(fetched, asset)
		data, ok := archives[asset]
		if !ok {
			return nil, errors.New("unknown fixture asset")
		}
		return io.NopCloser(bytes.NewReader(data)), nil
	}}
	// The shared cache folder does not exist yet, as on a machine without Claude Code.
	resolve := newCodexPartsResolver(filepath.Join(root, "adapter", "codex"), pins, true, hooks)

	if _, err := resolve(t.Context(), false); err == nil || len(fetched) != 0 {
		t.Fatal("a start resolved or fetched Codex parts that no description installed")
	}
	launch, err := resolve(t.Context(), true)
	if err != nil {
		t.Fatal("the description did not install the four Codex parts")
	}
	if filepath.Base(launch.Program) != codexNodeName || len(launch.Args) != 1 ||
		filepath.Base(launch.Args[0]) != codexScriptName || filepath.Base(launch.CodexOverride) != codexBinaryName ||
		launch.Harness != codexHarness || len(launch.Members) != 4 || len(launch.Identities) != 4 || !validGuardLaunch(launch) {
		t.Fatal("the Codex launch does not run Node on the adapter script with the pinned Codex")
	}
	if launch.Members[launch.Args[0]] != sha256.Sum256(contents["script"]) {
		t.Fatal("the adapter script is not verified by its own digest")
	}
	// Issue 1856: the folder on the search path holds the verified ripgrep and nothing else.
	rg := filepath.Join(launch.CodexSearchPath, codexRipgrepName)
	if launch.Members[rg] != sha256.Sum256(contents["rg"]) {
		t.Fatal("the Codex launch has no verified ripgrep in its folder for the search path")
	}
	if names, err := os.ReadDir(launch.CodexSearchPath); err != nil || len(names) != 1 {
		t.Fatal("the folder for the search path holds more than ripgrep")
	}
	again, err := resolve(t.Context(), false)
	if err != nil || again.Program != launch.Program || again.CodexSearchPath != launch.CodexSearchPath || len(fetched) != 4 {
		t.Fatal("a start did not resolve the installed Codex parts without fetching")
	}

	// A changed archive is refused, and nothing of it is published.
	bad := pins
	bad.Codex.ArchiveSHA256[0] ^= 1
	if _, err := newCodexPartsResolver(filepath.Join(root, "refused"), bad, true, hooks)(t.Context(), true); err == nil {
		t.Fatal("a Codex archive with another digest was installed")
	}
}

func TestCodexGuardEnvironment(t *testing.T) {
	t.Parallel()
	launch := adapterLaunch{Program: "/cache/node", Harness: codexHarness, CodexOverride: "/cache/codex",
		Members: map[string][32]byte{"/cache/node": {}}}
	if validGuardLaunch(launch) {
		t.Fatal("the guard accepted a Codex program that it does not verify")
	}
	launch.Members["/cache/codex"] = [32]byte{}
	if !validGuardLaunch(launch) {
		t.Fatal("the guard refused a verified Codex launch")
	}
	env, ok := guardEnvironment([]string{"HOME=/home/owner", "PATH=/usr/bin", "OPENAI_API_KEY=secret", "CODEX_HOME=/elsewhere"}, launch)
	if !ok {
		t.Fatal("the guard refused the Codex environment")
	}
	for _, want := range []string{"HOME=/home/owner", "PATH=/usr/bin", "CODEX_PATH=/cache/codex", "NO_BROWSER=1",
		`CODEX_CONFIG={"notify":[],"project_doc_max_bytes":0}`} {
		if !slices.Contains(env, want) {
			t.Fatalf("the Codex environment lacks %q", strings.SplitN(want, "=", 2)[0])
		}
	}
	for _, value := range env {
		if strings.HasPrefix(value, "CLAUDE_") || strings.HasPrefix(value, "OPENAI_") || strings.HasPrefix(value, "CODEX_HOME=") {
			t.Fatalf("the Codex environment carries %q", strings.SplitN(value, "=", 2)[0])
		}
	}
}

// Issue 1856: Codex's own package puts the folder of its ripgrep first on the search path. The
// guard does the same with the verified ripgrep of the launch, and refuses a folder without one.
func TestCodexSearchPathHoldsRipgrep(t *testing.T) {
	t.Parallel()
	launch := adapterLaunch{Program: "/cache/node", Harness: codexHarness, CodexOverride: "/cache/codex",
		CodexSearchPath: "/cache/ripgrep", Members: map[string][32]byte{"/cache/node": {}, "/cache/codex": {}}}
	if validGuardLaunch(launch) {
		t.Fatal("the guard accepted a folder for the search path without a verified ripgrep")
	}
	launch.Members["/cache/ripgrep/rg"] = [32]byte{}
	if !validGuardLaunch(launch) {
		t.Fatal("the guard refused a Codex launch with a verified ripgrep")
	}
	claude := launch
	claude.Harness = ""
	if validGuardLaunch(claude) {
		t.Fatal("the guard accepted a folder for the search path of Claude Code")
	}
	env, ok := guardEnvironment([]string{"HOME=/home/owner", "PATH=/usr/bin:/bin"}, launch)
	if !ok || !slices.Contains(env, "PATH=/cache/ripgrep:/usr/bin:/bin") {
		t.Fatalf("the Codex adapter's search path is not the ripgrep folder before the owner's: %q", env)
	}
	if paths := slices.DeleteFunc(slices.Clone(env), func(v string) bool { return !strings.HasPrefix(v, "PATH=") }); len(paths) != 1 {
		t.Fatal("the Codex environment holds more than one search path")
	}
	if env, ok := guardEnvironment([]string{"HOME=/home/owner"}, launch); !ok || slices.ContainsFunc(env, func(v string) bool {
		return strings.HasPrefix(v, "PATH=")
	}) {
		t.Fatal("an environment without a search path got one that lacks the system's default")
	}
}

// Issue 1850: the Codex adapter writes a log into the folder APP_SERVER_LOGS, and the log's first
// line holds CODEX_CONFIG with the secret of the tool server. The owner's pairs cannot turn it on.
func TestCodexAdapterGetsNoLogFolder(t *testing.T) {
	t.Parallel()
	launch := adapterLaunch{Program: "/cache/node", Harness: codexHarness, CodexOverride: "/cache/codex",
		Members: map[string][32]byte{"/cache/node": {}, "/cache/codex": {}},
		Tools:   &acpToolServer{Command: "/cache/lgtm-tools", Ticket: "tools-ticket-fixture"}}
	source := append([]string{"HOME=/home/owner", "PATH=/usr/bin"},
		AgentEnvironment([]string{"APP_SERVER_LOGS=/home/owner/logs", "GOFLAGS=-mod=mod"})...)
	env, ok := guardEnvironment(source, launch)
	if !ok {
		t.Fatal("the guard refused the Codex environment")
	}
	if !slices.Contains(env, "GOFLAGS=-mod=mod") {
		t.Fatal("the guard dropped an ordinary pair of the owner")
	}
	for _, value := range env {
		if strings.HasPrefix(value, "APP_SERVER_LOGS=") {
			t.Fatal("the Codex adapter received a folder for its log, which would hold the tools' secret")
		}
	}
}

func TestCodexStart(t *testing.T) {
	t.Parallel()
	const instructions = "You are the project lead. Plan the work and start workers."
	build := buildACPFixture(t)
	caller := &fakeInstructions{replies: []fakeInstructionsReply{{text: instructions}}}
	f := newRunnerFixture(t, build, 2, func(opts *Options) { opts.Instructions = caller })
	dir := f.repo(t, "lead")
	physical, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal("could not resolve the fixture checkout")
	}
	// session/new carries no options of Claude Code, so the scripted agent sends no start report.
	// The role instructions are the session's system prompt in append mode, which the pinned Codex
	// adapter adds to Codex's developer instructions (issue 1850, item 4). The agent's folder of
	// attached files is the session's additional directory (stage 2, part 8); the fixture's state
	// folder is already a physical path.
	script := acpScript{}.initialize().
		expect("session/new", acpFields{"cwd": physical, "mcpServers": []any{}, "systemPrompt": acpFields{
			"mode": "append", "content": []any{acpFields{"type": "text", "text": instructions}},
		}, "additionalDirectories": []any{filepath.Join(f.root, "attachments", runnerAgent)}}).
		reply(acpFields{"sessionId": acpFixtureSession, "configOptions": codexFixtureConfig("read-only")}).
		config("mode", "agent", codexFixtureConfig("agent")).
		turn(runnerGoal).frame(runnerText("Codex answers.")).
		reply(acpFields{"stopReason": "end_turn"}).wait("stay")
	f.script(t, runnerStart, script, false)
	f.mu.Lock()
	launch := f.launch[runnerStart]
	launch.Harness = codexHarness
	f.launch[runnerStart] = launch
	f.mu.Unlock()

	command := runnerStartCommand(runnerAgent, runnerStart, dir, nil)
	command.GetStartAgent().Harness = codexHarness
	command.GetStartAgent().InstructionsSha256 = instructionsStart(instructions).GetInstructionsSha256()
	f.admit(t, command, nil).require(t, runnerDone)
	started := f.reports.first(t).GetAgentStarted()
	if started.GetSessionId() != acpFixtureSession || started.GetModeId() != "agent" ||
		started.GetModelId() != "gpt-fixture" || started.GetEffortId() != "medium" {
		t.Fatal("the Codex lead did not start in the mode of Automatic review with the session's choices")
	}
	f.turnEnded(t, runnerStart, 1, runnerFinished)
	text := ""
	for _, event := range f.reports.snapshot() {
		text += event.GetThreadOutput().GetText().GetText()
	}
	if text != "Codex answers." {
		t.Fatal("the Codex answer did not reach the thread")
	}
}

func TestCodexDescription(t *testing.T) {
	t.Parallel()
	build := buildACPFixture(t)
	script := acpScript{}.initializeVersion(codexAdapterRelease).
		expect("session/new", nil).
		reply(acpFields{"sessionId": acpFixtureSession, "configOptions": codexFixtureConfig("agent")})
	f := build.describe(t, script, nil, codexAdapterRelease)
	f.describer.harness = codexHarness
	report, err := f.describer.Describe(f.ctx, acpDescriptionID, &linkv1.DescribeHarness{Harness: codexHarness})
	description := report.GetDescription()
	if err != nil || report.GetHarness() != codexHarness || description == nil || !description.GetSignedIn() ||
		description.GetAdapterVersion() != codexAdapterRelease {
		t.Fatal("the Codex adapter was not described as signed in")
	}
	var modes []string
	for _, mode := range description.GetModes() {
		modes = append(modes, mode.GetId())
	}
	if !slices.Equal(modes, []string{"read-only", "workspace-write", "agent", "agent-full-access"}) {
		t.Fatal("the description did not keep exactly the four Codex modes that the levels use")
	}
	want := []linkv1.PermissionLevel{1, 3, 4, 5}
	if !slices.Equal(description.GetLevels(), want) {
		t.Fatalf("the description offers the levels %v, want %v without Ask before every change", description.GetLevels(), want)
	}
	if len(description.GetModels()) != 1 || description.GetModels()[0].GetId() != "gpt-fixture" ||
		len(description.GetModels()[0].GetEfforts()) != 2 || len(description.GetDefaultModelEfforts()) != 2 {
		t.Fatal("the description did not report Codex's model and its efforts")
	}
}
