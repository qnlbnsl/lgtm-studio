package agents

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// Tests of the agent files of a start (stage 2, part 10, rules 18 to 27): the fetch in pages with
// its hash, the writing into the agent's harness folder, the tool servers of mcp.json in
// session/new, and the start report that names them.

// startFilesDouble stands for the link's callers of GetStartFiles and GetStartSecrets, and for the
// output filter that learns each secret.
type startFilesDouble struct {
	mu           sync.Mutex
	pages        [][]*linkv1.AgentFile
	fail         map[uint32]error
	asked        []uint32
	secrets      []*linkv1.StartSecret
	secretsAsked int
	secretErr    error
	masked       []string
}

func (d *startFilesDouble) GetStartFiles(_ context.Context, request *linkv1.GetStartFilesRequest) (*linkv1.GetStartFilesResponse, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.asked = append(d.asked, request.GetPage())
	if err := d.fail[request.GetPage()]; err != nil {
		delete(d.fail, request.GetPage())
		return nil, err
	}
	if int(request.GetPage()) >= len(d.pages) {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("no such page"))
	}
	return &linkv1.GetStartFilesResponse{Files: d.pages[request.GetPage()], Pages: uint32(len(d.pages))}, nil
}

func (d *startFilesDouble) GetStartSecrets(context.Context, *linkv1.GetStartSecretsRequest) (*linkv1.GetStartSecretsResponse, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.secretsAsked++
	if d.secretErr != nil {
		return nil, d.secretErr
	}
	return &linkv1.GetStartSecretsResponse{Secrets: d.secrets}, nil
}

func (d *startFilesDouble) MaskStartSecrets(values ...string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.masked = append(d.masked, values...)
}

// contractFilesHash is the hash of "Contract changes" of the design, written out a second time.
func contractFilesHash(files []*linkv1.AgentFile) []byte {
	h := sha256.New()
	for _, file := range files {
		_ = binary.Write(h, binary.BigEndian, uint32(len(file.GetPath())))
		h.Write([]byte(file.GetPath()))
		if file.GetProgram() {
			h.Write([]byte{1})
		} else {
			h.Write([]byte{0})
		}
		_ = binary.Write(h, binary.BigEndian, uint32(len(file.GetContent())))
		h.Write(file.GetContent())
	}
	return h.Sum(nil)
}

func filesStart(harness string, files []*linkv1.AgentFile) *linkv1.StartAgent {
	request := signInStartRequest(harness, nil)
	request.FilesSha256 = contractFilesHash(files)
	return request
}

func onePage(files ...*linkv1.AgentFile) [][]*linkv1.AgentFile { return [][]*linkv1.AgentFile{files} }

func noGap(int) time.Duration { return time.Millisecond }

func TestManagedFilesReceiptFollowsThePreparedProfile(t *testing.T) {
	t.Parallel()
	for _, fixture := range []struct{ harness, path, content, want string }{
		{claudeHarness, "settings.json", `{"language":"French"}`, "French"},
		{codexHarness, "config.toml", codexHomeConfig + "verbosity = \"low\"\n", `verbosity = "low"`},
		{cursorHarness, cursorConfigName, `{"network":{"useHttp1ForAgent":true}}`, `"useHttp1ForAgent":true`},
		{antigravityHarness, antigravitySettings, `{"colorScheme":"dark"}`, `"colorScheme":"dark"`},
	} {
		t.Run(fixture.harness, func(t *testing.T) {
			t.Parallel()
			files := []*linkv1.AgentFile{{Path: fixture.path, Content: []byte(fixture.content)}}
			req := filesStart(fixture.harness, files)
			for range 2 {
				r, _ := newSignInRunner(t, &signInFetcherDouble{})
				r.opts.StartFiles = &startFilesDouble{pages: onePage(files...)}
				l := &lead{agent: signInTestAgent, id: signInTestStart}
				if reason := r.prepareSignIn(t.Context(), l, req); reason != startPrepared {
					t.Fatalf("preparing files failed with %v", reason)
				}
				launch, err := r.resolveLaunch(t.Context(), l, req)
				if err != nil || !bytes.Equal(launch.SignIn.AppliedFilesSHA256, req.FilesSha256) {
					t.Fatalf("the launch did not carry the installed revision (%v)", err)
				}
				home := launch.SignIn.Home
				switch fixture.harness {
				case cursorHarness:
					err = prepareCursorLaunch(launch, req.PermissionLevel)
				case antigravityHarness:
					err = writeAntigravitySettings(home, req.ResolvedPath, "", req.PermissionLevel, launch.SignIn, nil)
				}
				if err != nil {
					t.Fatal(err)
				}
				got, err := os.ReadFile(filepath.Join(home, fixture.path))
				if err != nil || !strings.Contains(string(got), fixture.want) {
					t.Fatalf("expected %q in the private profile, got %q (%v)", fixture.want, got, err)
				}
				// The supplied revision alone cannot stand in for a receipt. A stale
				// handoff must fail before the process starts.
				l.signIn.AppliedFilesSHA256[0] ^= 1
				if _, err := r.resolveLaunch(t.Context(), l, req); !errors.Is(err, errInstructionsMissing) {
					t.Fatalf("a mismatched file receipt returned %v", err)
				}
			}
		})
	}
}

// TestStartFilesArriveInPagesAndAreChecked checks rule 23: the files of a start arrive in pages of at
// most 256 KiB, are checked against files_sha256, and every failure is "instructions missing".
func TestStartFilesArriveInPagesAndAreChecked(t *testing.T) {
	t.Parallel()
	big := func(path string) *linkv1.AgentFile {
		return &linkv1.AgentFile{Path: path, Content: bytes.Repeat([]byte("a"), 200<<10)}
	}
	// A composition of 600 KiB in three pages (check H15).
	pages := [][]*linkv1.AgentFile{
		{{Path: "settings.json", Content: []byte(`{"permissions":{"allow":["Bash(ls)"]}}`)}, big("skills/one/a.txt")},
		{big("skills/one/b.txt")},
		{big("skills/one/c.txt"), {Path: "skills/one/run.sh", Content: []byte("#!/bin/sh\n"), Program: true}},
	}
	all := slices.Concat(pages...)

	t.Run("three pages", func(t *testing.T) {
		t.Parallel()
		double := &startFilesDouble{pages: pages, fail: map[uint32]error{1: connect.NewError(connect.CodeUnavailable, errors.New("away"))}}
		files, err := fetchAgentFiles(t.Context(), double, filesStart(claudeHarness, all), signInTestStart, noGap)
		if err != nil {
			t.Fatalf("the fetch failed: %v", err)
		}
		if len(files) != len(all) || !bytes.Equal(agentFilesHash(files), contractFilesHash(all)) {
			t.Fatalf("the fetch returned %d files, want the %d of the three pages", len(files), len(all))
		}
		if !slices.Equal(double.asked, []uint32{0, 1, 1, 2}) {
			t.Errorf("the pages were asked in the order %v, want 0, 1 (tried again), 2", double.asked)
		}
	})

	t.Run("a start without a hash fetches nothing", func(t *testing.T) {
		t.Parallel()
		double := &startFilesDouble{pages: pages}
		request := signInStartRequest(claudeHarness, nil)
		files, err := fetchAgentFiles(t.Context(), double, request, signInTestStart, noGap)
		if err != nil || files != nil || len(double.asked) != 0 {
			t.Fatalf("a start without files fetched %v and returned %d files, %v", double.asked, len(files), err)
		}
	})

	settings := &linkv1.AgentFile{Path: "settings.json", Content: []byte("{}")}
	for name, c := range map[string]struct {
		harness string
		pages   [][]*linkv1.AgentFile
		want    []*linkv1.AgentFile
		fail    error
	}{
		"a hash that does not match":    {claudeHarness, onePage(settings), []*linkv1.AgentFile{{Path: "settings.json", Content: []byte("{ }")}}, nil},
		"a page over 256 KiB":           {claudeHarness, onePage(big("skills/one/a.txt"), big("skills/one/b.txt")), nil, nil},
		"a path of another harness":     {claudeHarness, onePage(&linkv1.AgentFile{Path: "config.toml"}), nil, nil},
		"a path that leaves the folder": {claudeHarness, onePage(&linkv1.AgentFile{Path: "skills/one/../../x"}), nil, nil},
		"a hidden file of a skill":      {codexHarness, onePage(&linkv1.AgentFile{Path: "skills/one/.env"}), nil, nil},
		"a path twice":                  {claudeHarness, onePage(settings, settings), nil, nil},
		"a final refusal":               {claudeHarness, onePage(settings), nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("gone"))},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			want := c.want
			if want == nil {
				want = slices.Concat(c.pages...)
			}
			double := &startFilesDouble{pages: c.pages}
			if c.fail != nil {
				double.fail = map[uint32]error{0: c.fail}
			}
			_, err := fetchAgentFiles(t.Context(), double, filesStart(c.harness, want), signInTestStart, noGap)
			if startupReason(err) != linkv1.AgentReportReason_AGENT_REPORT_REASON_INSTRUCTIONS_MISSING {
				t.Fatalf("the fetch ended with %v, want instructions missing", err)
			}
			if c.fail != nil && len(double.asked) != 1 {
				t.Errorf("a final refusal was asked %d times", len(double.asked))
			}
		})
	}
}

// TestAgentFilesAreWrittenIntoTheHarnessFolder checks rules 24 and 25: each file at mode 0600 and a
// program at 0700; the owned paths are replaced, an owned file that the start lacks is removed, and
// the rest of the folder stays. A link that an agent planted never leads a write outside.
func TestAgentFilesAreWrittenIntoTheHarnessFolder(t *testing.T) {
	t.Parallel()
	home := filepath.Join(t.TempDir(), "home")
	outside := t.TempDir()
	if os.Mkdir(home, 0o700) != nil {
		t.Fatal("make the harness folder")
	}
	plant := map[string]string{
		"mcp.json":                   `{"mcpServers":{"old":{}}}`,
		"skills/old/SKILL.md":        "old",
		"skills/.system/SKILL.md":    "kept",
		"projects/conversation.json": "kept",
	}
	for path, text := range plant {
		_ = os.MkdirAll(filepath.Dir(filepath.Join(home, path)), 0o700)
		if os.WriteFile(filepath.Join(home, path), []byte(text), 0o600) != nil {
			t.Fatal("plant a file")
		}
	}
	// The agent replaced its settings with a link to a file outside its folder.
	if os.WriteFile(filepath.Join(outside, "settings.json"), []byte("owner's"), 0o600) != nil ||
		os.Symlink(filepath.Join(outside, "settings.json"), filepath.Join(home, "settings.json")) != nil {
		t.Fatal("plant a link")
	}

	files := []*linkv1.AgentFile{
		{Path: "settings.json", Content: []byte(`{"hooks":{}}`)},
		{Path: "skills/team-rules/SKILL.md", Content: []byte("---\nname: team-rules\ndescription: Rules.\n---\n")},
		{Path: "skills/team-rules/references/SKILL.md/guide.txt", Content: []byte("reference")},
		{Path: "skills/team-rules/scripts/check.sh", Content: []byte("#!/bin/sh\n"), Program: true},
	}
	if err := writeAgentFiles(home, claudeHarness, files); err != nil {
		t.Fatalf("the files were not written: %v", err)
	}
	for _, file := range files {
		info, err := os.Lstat(filepath.Join(home, file.GetPath()))
		if err != nil || !info.Mode().IsRegular() {
			t.Fatalf("%s is not a regular file: %v", file.GetPath(), err)
		}
		want := os.FileMode(0o600)
		if file.GetProgram() {
			want = 0o700
		}
		if info.Mode().Perm() != want {
			t.Errorf("%s has mode %v, want %v", file.GetPath(), info.Mode().Perm(), want)
		}
		data, _ := os.ReadFile(filepath.Join(home, file.GetPath()))
		if !bytes.Equal(data, file.GetContent()) {
			t.Errorf("%s holds %q", file.GetPath(), data)
		}
	}
	if data, _ := os.ReadFile(filepath.Join(outside, "settings.json")); string(data) != "owner's" {
		t.Error("the write followed the agent's link outside its folder")
	}
	for _, gone := range []string{"mcp.json", "skills/old"} {
		if _, err := os.Lstat(filepath.Join(home, gone)); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s of an earlier start stayed", gone)
		}
	}
	for _, kept := range []string{"skills/.system/SKILL.md", "projects/conversation.json"} {
		if _, err := os.Stat(filepath.Join(home, kept)); err != nil {
			t.Errorf("%s, which the runner does not own, was removed", kept)
		}
	}

	// A Codex folder owns config.toml and skills, and nothing of Claude Code.
	codex := filepath.Join(t.TempDir(), "codex")
	_ = os.Mkdir(codex, 0o700)
	_ = os.WriteFile(filepath.Join(codex, "settings.json"), []byte("{}"), 0o600)
	if err := writeAgentFiles(codex, codexHarness, []*linkv1.AgentFile{{Path: "config.toml", Content: []byte("cli_auth_credentials_store = \"file\"\n")}}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(codex, "settings.json")); err != nil {
		t.Error("a Codex start removed a path that only a Claude Code folder owns")
	}
	if err := writeAgentFiles(codex, codexHarness, []*linkv1.AgentFile{{Path: "mcp.json", Content: []byte("{}")}}); err == nil {
		t.Error("a Codex start wrote a path that its harness does not own")
	}
}

func TestReservedSkillPathsAreRejectedBeforeClearingOldSkills(t *testing.T) {
	t.Parallel()
	for _, path := range []string{"SKILL.md/guide.txt", "skill.md/guide.txt", "Skill.MD"} {
		t.Run(path, func(t *testing.T) {
			t.Parallel()
			home := t.TempDir()
			old := filepath.Join(home, "skills", "old", "SKILL.md")
			if err := os.MkdirAll(filepath.Dir(old), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(old, []byte("old skill"), 0o600); err != nil {
				t.Fatal(err)
			}

			files := []*linkv1.AgentFile{
				{Path: "skills/new/SKILL.md", Content: []byte("new skill")},
				{Path: "skills/new/" + path},
			}
			double := &startFilesDouble{pages: onePage(files...)}
			if _, err := fetchAgentFiles(t.Context(), double, filesStart(claudeHarness, files), signInTestStart, noGap); !errors.Is(err, errInstructionsMissing) {
				t.Errorf("fetching the conflicting skill returned %v, want instructions missing", err)
			}
			if err := writeAgentFiles(home, claudeHarness, files); !errors.Is(err, errHarnessHome) {
				t.Errorf("writing the conflicting skill returned %v, want %v", err, errHarnessHome)
			}
			if content, err := os.ReadFile(old); err != nil || string(content) != "old skill" {
				t.Errorf("the previous skill contains %q, want %q (%v)", content, "old skill", err)
			}
		})
	}
}

// TestStartPreparesAgentFilesBeforeItsLaunch checks rules 23, 24, 26, 27 and 15e for the launch that
// a keeper receives: the files are in the agent's folder before the launch, the launch names the
// tool servers of mcp.json and the start's skills, and a start whose files name a secret fetches its
// value once, masks it first and carries it only in memory.
func TestStartPreparesAgentFilesBeforeItsLaunch(t *testing.T) {
	t.Parallel()
	mcp := `{"mcpServers":{"docs":{"command":"/opt/docs","args":["--stdio"],"env":{"TOKEN":"${LGTM_SECRET_DOCS}"}},` +
		`"tracker":{"type":"http","url":"https://tracker.example/mcp","headers":{"Authorization":"Bearer ${LGTM_SECRET_DOCS}"}}}}`
	files := []*linkv1.AgentFile{
		{Path: "mcp.json", Content: []byte(mcp)},
		{Path: "settings.json", Content: []byte("{}")},
		{Path: "skills/team-rules/SKILL.md", Content: []byte("---\nname: team-rules\ndescription: Rules.\n---\n")},
	}
	newRunner := func(t *testing.T, double *startFilesDouble) (*Runner, string) {
		r, state := newSignInRunner(t, &signInFetcherDouble{})
		r.opts.StartFiles = double
		return r, state
	}

	t.Run("a Claude Code start", func(t *testing.T) {
		t.Parallel()
		double := &startFilesDouble{pages: onePage(files...), secrets: []*linkv1.StartSecret{{Variable: "LGTM_SECRET_DOCS", Value: "planted-docs-value"}}}
		r, state := newRunner(t, double)
		l := &lead{agent: signInTestAgent, id: signInTestStart, run: runnerRun}
		request := filesStart(claudeHarness, files)
		if reason := r.prepareSignIn(t.Context(), l, request); reason != startPrepared {
			t.Fatalf("the start failed with %v", reason)
		}
		home := filepath.Join(state, "harness-homes", signInTestAgent)
		if data, _ := os.ReadFile(filepath.Join(home, "mcp.json")); string(data) != mcp {
			t.Fatalf("mcp.json holds %q", data)
		}
		launch, err := r.resolveLaunch(t.Context(), l, request)
		if err != nil {
			t.Fatal(err)
		}
		signIn := launch.SignIn
		if signIn == nil || !slices.Equal(signIn.Skills, []string{"team-rules"}) || len(signIn.Servers) != 2 {
			t.Fatalf("the launch carries %+v, want the skill and the two tool servers", signIn)
		}
		if !slices.Equal(signIn.Secrets, []startSecret{{Variable: "LGTM_SECRET_DOCS", Value: "planted-docs-value"}}) {
			t.Fatalf("the launch carries the secrets %v", signIn.Secrets)
		}
		if double.secretsAsked != 1 || !slices.Contains(double.masked, "planted-docs-value") {
			t.Errorf("the secrets were fetched %d times and masked %v, want once and masked", double.secretsAsked, double.masked)
		}
		if env, ok := guardEnvironment([]string{"PATH=/usr/bin"}, launch); !ok || !slices.Contains(env, "LGTM_SECRET_DOCS=planted-docs-value") {
			t.Errorf("the harness's environment lacks the secret: %v", env)
		}
		// The value lives in memory only: no file of the harness folder or of the state folder holds it.
		_ = filepath.WalkDir(state, func(path string, entry os.DirEntry, err error) error {
			if err == nil && entry.Type().IsRegular() {
				if data, _ := os.ReadFile(path); bytes.Contains(data, []byte("planted-docs-value")) {
					t.Errorf("%s holds the secret's value", path)
				}
			}
			return nil
		})
	})

	t.Run("a start without agent files keeps none of an earlier start", func(t *testing.T) {
		t.Parallel()
		r, state := newRunner(t, &startFilesDouble{})
		home := filepath.Join(state, "harness-homes", signInTestAgent)
		_ = os.MkdirAll(filepath.Join(home, "skills", "old"), 0o700)
		_ = os.WriteFile(filepath.Join(home, "skills", "old", "SKILL.md"), []byte("old"), 0o600)
		l := &lead{agent: signInTestAgent, id: signInTestStart, run: runnerRun}
		if reason := r.prepareSignIn(t.Context(), l, signInStartRequest(codexHarness, nil)); reason != startPrepared {
			t.Fatalf("the start failed with %v", reason)
		}
		if _, err := os.Lstat(filepath.Join(home, "skills", "old")); !errors.Is(err, os.ErrNotExist) {
			t.Error("a skill of an earlier start stayed for a start without agent files")
		}
		if data, _ := os.ReadFile(filepath.Join(home, "config.toml")); !strings.Contains(string(data), "cli_auth_credentials_store") {
			t.Errorf("the sign-in's config.toml is gone: %q", data)
		}
	})

	t.Run("a start whose files name no secret fetches none", func(t *testing.T) {
		t.Parallel()
		plain := []*linkv1.AgentFile{{Path: "settings.json", Content: []byte("{}")}}
		double := &startFilesDouble{pages: onePage(plain...)}
		r, _ := newRunner(t, double)
		l := &lead{agent: signInTestAgent, id: signInTestStart, run: runnerRun}
		if reason := r.prepareSignIn(t.Context(), l, filesStart(claudeHarness, plain)); reason != startPrepared {
			t.Fatalf("the start failed with %v", reason)
		}
		if double.secretsAsked != 0 {
			t.Error("a start without a secret reference called GetStartSecrets")
		}
	})

	t.Run("a Codex start gets the server's config.toml", func(t *testing.T) {
		t.Parallel()
		config := []*linkv1.AgentFile{{Path: "config.toml", Content: []byte("cli_auth_credentials_store = \"file\"\n[mcp_servers.docs]\ncommand = \"/opt/docs\"\n")}}
		r, state := newRunner(t, &startFilesDouble{pages: onePage(config...)})
		l := &lead{agent: signInTestAgent, id: signInTestStart, run: runnerRun}
		if reason := r.prepareSignIn(t.Context(), l, filesStart(codexHarness, config)); reason != startPrepared {
			t.Fatalf("the start failed with %v", reason)
		}
		data, _ := os.ReadFile(filepath.Join(state, "harness-homes", signInTestAgent, "config.toml"))
		if !bytes.Equal(data, config[0].GetContent()) {
			t.Fatalf("config.toml holds %q", data)
		}
	})

	for name, double := range map[string]*startFilesDouble{
		"files that cannot be fetched":   {fail: map[uint32]error{0: connect.NewError(connect.CodeFailedPrecondition, errors.New("gone"))}},
		"secrets that cannot be fetched": {pages: onePage(files...), secretErr: connect.NewError(connect.CodeFailedPrecondition, errors.New("gone"))},
		"a secret of a refused name":     {pages: onePage(files...), secrets: []*linkv1.StartSecret{{Variable: "PATH", Value: "x"}}},
	} {
		t.Run(name+" fail the start", func(t *testing.T) {
			t.Parallel()
			r, _ := newRunner(t, double)
			l := &lead{agent: signInTestAgent, id: signInTestStart, run: runnerRun}
			if reason := r.prepareSignIn(t.Context(), l, filesStart(claudeHarness, files)); reason != linkv1.AgentReportReason_AGENT_REPORT_REASON_INSTRUCTIONS_MISSING {
				t.Fatalf("the start ended with %v, want instructions missing", reason)
			}
		})
	}
}

// TestClaudeSessionReadsUserSettingsAndTheStartsServers checks rules 26 and 15: a Claude Code start
// with agent files opens its session with the source user, keeps strictMcpConfig and LGTM Studio's
// inline settings, and names lgtm and each tool server of mcp.json in session/new.
func TestClaudeSessionReadsUserSettingsAndTheStartsServers(t *testing.T) {
	t.Parallel()
	servers, err := agentFileServers([]*linkv1.AgentFile{{Path: "mcp.json", Content: []byte(
		`{"mcpServers":{"docs":{"type":"stdio","command":"/opt/docs","args":["--stdio"],"env":{"TOKEN":"${LGTM_SECRET_DOCS}"}},` +
			`"tracker":{"type":"http","url":"https://tracker.example/mcp","headers":{"Authorization":"Bearer ${LGTM_SECRET_DOCS}"}}}}`)}})
	if err != nil {
		t.Fatal(err)
	}
	s := &acpSession{harness: claudeHarness, setup: acpSessionSetup{
		Harness: claudeHarness, UserSettings: true, Servers: servers,
		Tools: &acpToolServer{Command: "/opt/lgtm", Args: []string{"tools", "/run/socket"}},
	}}
	data, _ := json.Marshal(s.sessionParams("/work"))
	var params struct {
		MCPServers []map[string]any `json:"mcpServers"`
		Meta       struct {
			ClaudeCode struct {
				Options struct {
					SettingSources  []string        `json:"settingSources"`
					StrictMCPConfig bool            `json:"strictMcpConfig"`
					Settings        map[string]bool `json:"settings"`
				} `json:"options"`
			} `json:"claudeCode"`
		} `json:"_meta"`
	}
	if err := json.Unmarshal(data, &params); err != nil {
		t.Fatal(err)
	}
	options := params.Meta.ClaudeCode.Options
	if !slices.Equal(options.SettingSources, []string{"user"}) || !options.StrictMCPConfig {
		t.Errorf("the session reads %v with strictMcpConfig %v, want [user] and true", options.SettingSources, options.StrictMCPConfig)
	}
	if !options.Settings["disableRemoteControl"] || !options.Settings["disableClaudeAiConnectors"] {
		t.Errorf("LGTM Studio's inline settings are gone: %v", options.Settings)
	}
	for _, key := range []string{"syncClaudeAiSkills", "syncClaudeAiPlugins"} {
		if enabled, set := options.Settings[key]; !set || enabled {
			t.Errorf("a managed user profile must explicitly disable %s", key)
		}
	}
	var names []string
	for _, server := range params.MCPServers {
		names = append(names, server["name"].(string))
	}
	if !slices.Equal(names, []string{"lgtm", "docs", "tracker"}) {
		t.Fatalf("session/new names the servers %v, want lgtm, docs and tracker", names)
	}
	docs, tracker := params.MCPServers[1], params.MCPServers[2]
	// The pinned adapter 0.113.0 takes a server without "type" as a command and drops one whose type
	// is "stdio" (sdkMcpServers in src/mcp-servers.ts).
	if _, typed := docs["type"]; typed || docs["command"] != "/opt/docs" {
		t.Errorf("the command server is %v, want a command without a type", docs)
	}
	if env, _ := json.Marshal(docs["env"]); string(env) != `[{"name":"TOKEN","value":"${LGTM_SECRET_DOCS}"}]` {
		t.Errorf("the command server's environment is %s, want the reference unexpanded", env)
	}
	if headers, _ := json.Marshal(tracker["headers"]); tracker["type"] != "http" || string(headers) != `[{"name":"Authorization","value":"Bearer ${LGTM_SECRET_DOCS}"}]` {
		t.Errorf("the address server is %v", tracker)
	}

	// A session of a harness folder without agent files reads no source, as before.
	plain := &acpSession{harness: claudeHarness, setup: acpSessionSetup{Harness: claudeHarness}}
	data, _ = json.Marshal(plain.sessionParams("/work"))
	if !strings.Contains(string(data), `"settingSources":[]`) {
		t.Errorf("a session without agent files reads a source: %s", data)
	}

	for _, refused := range []string{
		`{"mcpServers":{"lgtm":{"command":"/x"}}}`,
		`{"mcpServers":{"docs":{"args":[]}}}`,
		`{"mcpServers":[]}`,
	} {
		if _, err := agentFileServers([]*linkv1.AgentFile{{Path: "mcp.json", Content: []byte(refused)}}); err == nil {
			t.Errorf("mcp.json %s was taken", refused)
		}
	}
}

// TestStartReportAcceptsTheStartsServersAndSkills checks rule 27: the start report is clean when its
// tool servers are lgtm and those of mcp.json, and its skills the built-ins and the start's skills.
func TestStartReportAcceptsTheStartsServersAndSkills(t *testing.T) {
	t.Parallel()
	signIn := &harnessSignIn{Servers: []acpMCPServer{{Name: "docs", Command: "/opt/docs"}}, Skills: []string{"team-rules"}}
	build := buildACPFixture(t)
	run := func(t *testing.T, report acpStartReport, want linkv1.TurnOutcome) {
		script := acpAutoScript().turn(acpFixtureGoal).startReport(acpFixtureSession, report).
			text(acpCleanText).reply(acpFields{"stopReason": "end_turn"})
		f := build.startReported(t, script)
		session := f.cleanSession(t)
		session.builtins = startBuiltins(acpFixtureBuiltins, signIn)
		log := new(lockedBuffer)
		session.logger = slog.New(slog.NewJSONHandler(log, nil))
		defer func() {
			if t.Failed() {
				t.Logf("the runner's log: %s", log.String())
			}
		}()
		recorded := new(outputEventRecorder)
		terminal := requireACPPrompt(t, f, session, acpFixtureGoal, acpCleanOutput(recorded, 1))
		if want == linkv1.TurnOutcome_TURN_OUTCOME_FINISHED {
			requireACPOutcome(t, f.ctx, terminal, want)
			return
		}
		requireACPTurnRefused(t, f.ctx, session, terminal, recorded, linkv1.AgentReportReason_AGENT_REPORT_REASON_START_REPORT_REFUSED)
	}
	t.Run("the start's server and skill", func(t *testing.T) {
		t.Parallel()
		report := acpCleanReport(acpHeldPlaceholder)
		report.Servers = []acpFields{{"name": "lgtm", "status": "connected"}, {"name": "docs", "status": "connected"}}
		report.Skills = append(report.Skills, "team-rules")
		run(t, report, linkv1.TurnOutcome_TURN_OUTCOME_FINISHED)
	})
	t.Run("a server that the start does not name", func(t *testing.T) {
		t.Parallel()
		report := acpCleanReport(acpHeldPlaceholder)
		report.Servers = []acpFields{{"name": "owners-server", "status": "connected"}}
		run(t, report, linkv1.TurnOutcome_TURN_OUTCOME_FAILED)
	})
	t.Run("a synced skill with the same name as a managed skill", func(t *testing.T) {
		t.Parallel()
		report := acpCleanReport(acpHeldPlaceholder)
		report.Skills = append(report.Skills, "anthropic-skills:team-rules")
		run(t, report, linkv1.TurnOutcome_TURN_OUTCOME_FAILED)
	})
	t.Run("a skill of a plugin that is not built in", func(t *testing.T) {
		t.Parallel()
		report := acpCleanReport(acpHeldPlaceholder)
		report.Skills = append(report.Skills, "owners-plugin:owners-skill")
		run(t, report, linkv1.TurnOutcome_TURN_OUTCOME_FAILED)
	})
}

// TestPinnedHarnessesReadTheAgentFiles records the confirmations of "What the harnesses support" for
// the pinned releases, Claude Code adapter 0.113.0 and Codex 0.172.0 with its adapter 2.12.1. Each
// fact names where it was read; the runner's constants must agree with it.
func TestPinnedHarnessesReadTheAgentFiles(t *testing.T) {
	t.Parallel()
	// Claude Code reads settings.json and skills of CLAUDE_CONFIG_DIR with the source user. The
	// adapter's companion maps each source of settingSources to its folder (`allowedSources:
	// (e.settingSources ?? ...).map(...)`), and the project source would read the repository's
	// .claude/settings.json, so the runner never names it.
	if !slices.Equal(claudeAgentSettingSources, []string{"user"}) {
		t.Errorf("the sources are %v, want only user", claudeAgentSettingSources)
	}
	// The inline settings of `_meta.claudeCode.options.settings` are the tier below a managed policy,
	// so LGTM Studio's fixed keys stay inline.
	params, _ := json.Marshal(acpNewSessionParams("/work", false))
	for _, key := range []string{"disableRemoteControl", "remoteControlAtStartup", "disableClaudeAiConnectors", "syncClaudeAiSkills", "syncClaudeAiPlugins", "autoMemoryEnabled", "strictMcpConfig"} {
		if !strings.Contains(string(params), `"`+key+`"`) {
			t.Errorf("session/new lost the fixed key %s", key)
		}
	}
	// Codex reads config.toml and skills of CODEX_HOME, and the keys of CODEX_CONFIG win key by key.
	// The fixed keys still keep the repository's AGENTS.md out (rule 35).
	if !strings.Contains(codexSessionConfig(nil), `"project_doc_max_bytes":0`) {
		t.Error("CODEX_CONFIG lost project_doc_max_bytes = 0")
	}
	if !slices.Equal(agentFileOwned[codexHarness], []string{"config.toml", "skills"}) ||
		!slices.Equal(agentFileOwned[claudeHarness], []string{"mcp.json", "settings.json", "skills"}) {
		t.Errorf("the owned paths are %v", agentFileOwned)
	}
	// Codex reads a repository's .codex/config.toml only for a trusted project, and the agent's own
	// config.toml names none: the server refuses the key projects (rule 10), and the runner refuses a
	// composed config.toml that holds it.
	if validCodexAgentConfig([]byte("[projects.\"/work\"]\ntrust_level = \"trusted\"\n")) {
		t.Error("a config.toml that trusts a project was taken")
	}
	if !validCodexAgentConfig([]byte("cli_auth_credentials_store = \"file\"\n")) {
		t.Error("the plain config.toml was refused")
	}
	// Both adapters take a system prompt in append mode; the repository file travels with it.
	codex, _ := json.Marshal((&acpSession{harness: codexHarness, setup: acpSessionSetup{Harness: codexHarness, Instructions: "rules"}}).sessionParams("/work"))
	claude, _ := json.Marshal((&acpSession{harness: claudeHarness, setup: acpSessionSetup{Harness: claudeHarness, Instructions: "rules"}}).sessionParams("/work"))
	if !strings.Contains(string(codex), `"mode":"append"`) || !strings.Contains(string(claude), `"systemPrompt":{"append":"rules"}`) {
		t.Errorf("a system prompt is not in append mode: %s %s", codex, claude)
	}
}
