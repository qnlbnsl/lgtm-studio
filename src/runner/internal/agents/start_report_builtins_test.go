package agents

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// The companion of the pinned adapter 0.113.0 carries more built-ins than the clean-session
// preflight observed, and the account's settings turn some of them on. A start report that lists
// such a built-in is clean, so the start goes on (issue 1819).
func TestStartReportAcceptsAccountBuiltinsOfPinnedAdapter(t *testing.T) {
	t.Parallel()
	build := buildACPFixture(t)
	report := acpCleanReport(acpHeldPlaceholder)
	report.Plugins = acpPlugins("cc-plugin-agents-md", "cc-plugin-easel", "cc-plugin-tips", "cc-plugin-mermaid",
		"cc-plugin-flag", "cc-plugin-flag-gate", "cc-plugin-verbs")
	report.Skills = []string{"batch", "eval-builder", "ship-local", "steward", "keybindings-help", "claude-in-chrome", "artifact-design", "commit"}
	script := acpAutoScript().turn(acpFixtureGoal).startReport(acpFixtureSession, report).
		text(acpCleanText).reply(acpFields{"stopReason": "end_turn"})
	f := build.startReported(t, script)
	session := f.cleanSession(t)
	session.builtins = adapterBuiltinsForVersion(adapterReleaseVersion)
	recorded := new(outputEventRecorder)
	terminal := requireACPPrompt(t, f, session, acpFixtureGoal, acpCleanOutput(recorded, 1))
	requireACPOutcome(t, f.ctx, terminal, linkv1.TurnOutcome_TURN_OUTCOME_FINISHED)
	requireACPCleanText(t, recorded)
}

// An account can turn on a built-in plugin that no list of LGTM Studio names. The path and the
// source of the start report mark it as a part of Claude Code. A plugin that has only one of the two
// marks, or the source of another name, stays refused.
func TestStartReportKnowsBuiltinPluginsByTheirSource(t *testing.T) {
	t.Parallel()
	builtins := adapterBuiltinsForVersion(adapterReleaseVersion)
	for _, tc := range []struct {
		name, plugin, skill string
		clean               bool
	}{
		{"builtin", `{"name":"cc-plugin-new","path":"builtin","source":"cc-plugin-new@builtin"}`, "eval-builder", true},
		{"folder", `{"name":"cc-plugin-new","path":"/work/plugin","source":"cc-plugin-new@builtin"}`, "eval-builder", false},
		{"marketplace", `{"name":"cc-plugin-new","path":"builtin","source":"cc-plugin-new@market"}`, "eval-builder", false},
		{"listed name from a folder", `{"name":"cc-plugin-flag","path":"/work/plugin","source":"cc-plugin-flag@market"}`, "flag:example", false},
		{"other name", `{"name":"user-plugin","path":"builtin","source":"cc-plugin-new@builtin"}`, "eval-builder", false},
		{"no marks", `{"name":"cc-plugin-new"}`, "eval-builder", false},
		{"no name", `{"path":"builtin","source":"@builtin"}`, "eval-builder", false},
		{"unknown skill", `{"name":"cc-plugin-new","path":"builtin","source":"cc-plugin-new@builtin"}`, "new-skill", true},
		{"skill of the plugin", `{"name":"cc-plugin-new","path":"builtin","source":"cc-plugin-new@builtin"}`, "new:steward", true},
		{"skill of another plugin", `{"name":"cc-plugin-new","path":"builtin","source":"cc-plugin-new@builtin"}`, "market:steward", false},
		{"synced skill", `{"name":"cc-plugin-new","path":"builtin","source":"cc-plugin-new@builtin"}`, "anthropic-skills:docs", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var report acpStartReportProof
			line := `{"sessionId":"s","message":{"type":"system","subtype":"init","cwd":"/w","mcp_servers":[],"plugins":[` +
				tc.plugin + `],"skills":["` + tc.skill + `"]}}`
			if err := report.read(&acpDecoder{ctx: t.Context(), reader: bufio.NewReader(strings.NewReader(line)), skipRecording: true}, builtins); err != nil {
				t.Fatalf("The start report was not read: %v", err)
			}
			if report.clean() != tc.clean {
				t.Errorf("The start report is clean: %v, want %v. Refused: %v", report.clean(), tc.clean, report.refused)
			}
		})
	}
}

// lockedBuffer is a log destination that the session's reader may write while the test reads.
type lockedBuffer struct {
	mu   sync.Mutex
	data bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.data.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.data.String()
}

type startRefusalLine struct {
	Msg     string   `json:"msg"`
	Code    string   `json:"code"`
	Lists   []string `json:"lists"`
	Entries []string `json:"entries"`
	StartID string   `json:"start_id"`
}

func readStartRefusal(t *testing.T, log string) (startRefusalLine, bool) {
	t.Helper()
	for line := range strings.Lines(log) {
		var entry startRefusalLine
		if json.Unmarshal([]byte(line), &entry) == nil && entry.Msg == "start_report_refused" {
			return entry, true
		}
	}
	return startRefusalLine{}, false
}

// A start report that lists an entry outside the built-ins ends the start as a refused report,
// and the runner's log names the lists and the entries that refused it. A name that the filter
// holds for a secret does not reach the log (issue 1819).
func TestStartReportRefusalNamesRefusedEntriesInLog(t *testing.T) {
	t.Parallel()
	build := buildACPFixture(t)
	report := acpCleanReport(acpHeldPlaceholder)
	report.Plugins = append(report.Plugins, acpPlugins("user-plugin")...)
	report.Skills = append(report.Skills, "market:user-skill", "market:"+acpFixturePrivate)
	script := acpAutoScript().turn(acpFixtureGoal).startReport(acpFixtureSession, report).
		text(acpCleanText).reply(acpFields{"stopReason": "end_turn"})
	f := build.startReported(t, script)
	session := f.cleanSession(t)
	session.filter.SafeKey = func(key string) bool { return !strings.Contains(key, acpFixturePrivate) }
	log := new(lockedBuffer)
	session.logger = slog.New(slog.NewJSONHandler(log, nil))
	recorded := new(outputEventRecorder)
	terminal := requireACPPrompt(t, f, session, acpFixtureGoal, acpCleanOutput(recorded, 1))
	requireACPTurnRefused(t, f.ctx, session, terminal, recorded,
		linkv1.AgentReportReason_AGENT_REPORT_REASON_START_REPORT_REFUSED)

	line, ok := readStartRefusal(t, log.String())
	if !ok {
		t.Fatal("the refused start report left no line in the log")
	}
	if line.Code != "start_report_refused" || !slices.Equal(line.Lists, []string{"plugins", "skills"}) {
		t.Errorf("the log named the code %q and the lists %v, want start_report_refused and [plugins skills]", line.Code, line.Lists)
	}
	want := []string{"plugins: user-plugin", "skills: market:user-skill", "skills: (masked)"}
	if !slices.Equal(line.Entries, want) {
		t.Errorf("the log named the entries %v, want %v", line.Entries, want)
	}
	if strings.Contains(log.String(), acpFixturePrivate) {
		t.Error("the log carried a name that the filter holds for a secret")
	}
}

// An agent runs in a keeper, whose standard error was the null device. The keeper writes the
// refusal to the keepers' log file of the runner's state folder (issue 1819).
func TestKeeperLogsStartReportRefusal(t *testing.T) {
	t.Parallel()
	f := newKeeperFixture(t, acpAutoScript())
	report := runnerCleanReport(f.dir)
	report.Plugins = append(report.Plugins, acpPlugins("user-plugin")...)
	script := acpAutoScript().turn(runnerGoal).startReport(acpFixtureSession, report).
		text(acpCleanText).reply(acpFields{"stopReason": "end_turn"})
	data, err := json.Marshal(struct {
		Manual bool      `json:"manual_start_reports"`
		Steps  acpScript `json:"steps"`
	}{true, script})
	if err != nil || os.WriteFile(f.launch.Args[0], data, 0o600) != nil {
		t.Fatal("could not write the scenario of the refused start")
	}
	logPath := filepath.Join(f.root, "keepers.log")

	r, err := New(f.ctx, Options{
		StateDir: f.root, Env: []string{"HOME=" + f.root, "XDG_CONFIG_HOME=" + f.root, "PATH=/usr/bin:/bin"},
		Limit: 4, HelperExecutable: f.build.helper, RunID: "runner-run-one", Keepers: true, KeeperLog: logPath,
		Filter: outputFixtureOptions(&outputEventRecorder{}).Filter,
		Launch: func(_ context.Context, _ string, _ *linkv1.StartAgent) (adapterLaunch, error) { return f.launch, nil },
		Emit:   f.buffer.emit,
	})
	if err != nil {
		t.Fatal("the runner's runner did not open")
	}
	f.buffer.mu.Lock()
	f.buffer.runner = r
	f.buffer.mu.Unlock()
	if err := r.Recover(f.ctx); err != nil {
		t.Fatalf("the runner's runner did not recover: %v", err)
	}
	execute, err := r.Admit(runnerStartCommand(runnerAgent, runnerStart, f.dir, nil), func() bool { return true })
	if err != nil || execute == nil {
		t.Fatal("the runner did not admit the start")
	}
	_, _ = execute(f.ctx)

	var line startRefusalLine
	if !guardFixtureWait(f.ctx, func() bool {
		data, err := os.ReadFile(logPath)
		var ok bool
		line, ok = readStartRefusal(t, string(data))
		return err == nil && ok
	}) {
		t.Fatal("the keeper wrote no refusal of the start report to the keepers' log")
	}
	if line.StartID != runnerStart || !slices.Equal(line.Entries, []string{"plugins: user-plugin"}) {
		t.Errorf("the keeper's log line named the start %q and the entries %v", line.StartID, line.Entries)
	}
	shutdown, done := context.WithTimeout(f.ctx, 10*time.Second)
	defer done()
	_ = r.Shutdown(shutdown)
}
