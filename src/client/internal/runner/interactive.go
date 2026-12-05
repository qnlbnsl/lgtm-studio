package runner

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/qnlbnsl/lgtm-studio/src/client/internal/terminal"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// The interactive run mode (docs/specs/2026-12-04-final-gaps-design.md, rule 20 and items K3 and
// K4, and rules 6 to 12 of docs/specs/2026-12-03-agent-terminal-design.md).
//
// A start with AGENT_RUN_MODE_INTERACTIVE runs the harness's own terminal program instead of its
// ACP adapter. The program runs under the start's guard, in its worktree, with its sign-in,
// harness folder and sandbox, and its standard input, output and error are a pseudo-terminal that
// the start's keeper holds. The keeper serves that terminal under StartAgent.terminal_id, so the
// owner's page attaches to it as to any terminal. The keeper types the goal and later prompts into
// the program, learns its state from the program's own hooks, and reports the state in
// AgentTerminalReport.
//
// Each harness has a native adapter: how a session is created and resumed, how the program is
// initialised without a dialog, and how its hooks name the session, a prompt and the end of a turn.
// The preflight K1 proved the lifecycle of the pinned Claude Code program on Linux
// (src/client/internal/runner/testdata/interactive/claude). The Codex adapter waits for its own
// preflight, and a Codex start in the interactive mode is refused until then.

// The rules of the interactive run mode.
const (
	// nativeColumns and nativeRows are the size of a new native terminal, the preflight's size.
	// The owner's page sets its own size when it attaches.
	nativeColumns, nativeRows = 120, 40
	// nativeHookLimit bounds the input of one hook that the keeper reads.
	nativeHookLimit = 1 << 20
	// nativeInstructionsLimit bounds the instructions that travel on the program's command line,
	// below the system's limit of one argument.
	nativeInstructionsLimit = 96 << 10
	// nativeKeyVariable carries the key of an API-key sign-in to a native Claude Code program, which
	// reads it through apiKeyHelper. ANTHROPIC_API_KEY would make the program ask about the key.
	nativeKeyVariable = "LGTM_CLAUDE_API_KEY"
	// nativeStatusName is the file in the agent's harness folder that holds the program's last
	// reading of its model, its effort and its context. The program's status line replaces it.
	nativeStatusName = "lgtm-status.json"
	// nativeFencesFolder holds the highest writer fence that the client accepted for each agent.
	nativeFencesFolder = "fences"
)

// The errors of the interactive run mode.
var (
	errInteractiveRefused = acpStartError(linkv1.AgentReportReason_AGENT_REPORT_REASON_OTHER)
	errInteractiveSession = acpStartError(linkv1.AgentReportReason_AGENT_REPORT_REASON_SESSION_MISSING)
	errInteractiveEnded   = acpStartError(linkv1.AgentReportReason_AGENT_REPORT_REASON_PROCESS_ENDED)
	errInteractiveFence   = errors.New("runner: the start's writer fence is lower than an accepted one")
)

// nativeLaunch marks a launch of a harness's own terminal program. The guard then passes an
// API key of the sign-in under KeyVariable instead of the harness's usual name.
type nativeLaunch struct {
	KeyVariable string `json:",omitempty"`
}

// nativeAdapter is what the keeper knows of one harness's terminal program.
type nativeAdapter struct {
	harness string
	// proven says that a preflight proved the program's lifecycle: a session created and resumed
	// on a known identifier, a start without a dialog, prompt delivery, idle detection and
	// recovery. Only a proven adapter is offered.
	proven bool
	// platforms are the operating systems on which the preflight ran.
	platforms []string
	// prepare writes the program's first-run answers and turns the plan's launch into the
	// program's launch.
	prepare func(plan *nativePlan) error
	// signal reads one hook record of the program.
	signal     func(line []byte) (nativeSignal, bool)
	transcript func(*nativePlan) *nativeTranscript
}

// nativePlan is the launch of one native program.
type nativePlan struct {
	launch    adapterLaunch
	home      string
	checkout  string
	session   string
	resume    bool
	hook      nativeHookCommand
	request   *linkv1.StartAgent
	guidance  string
	apiKey    bool
	permitted string
}

// nativeSignalKind is what one hook record says.
type nativeSignalKind int

const (
	nativeSignalNone nativeSignalKind = iota
	// nativeSignalReady: the program opened the session and shows its prompt box.
	nativeSignalReady
	// nativeSignalPrompt: the program received a prompt and works on it.
	nativeSignalPrompt
	// nativeSignalIdle: the program's turn ended normally.
	nativeSignalIdle
	// nativeSignalFailed: the program's turn ended with an error of the model's service.
	nativeSignalFailed
	// nativeSignalEnding: the program closes its session.
	nativeSignalEnding
)

// nativeSignal is one observation of the program.
type nativeSignal struct {
	kind    nativeSignalKind
	session string
	source  string
	prompt  string
	// promptID is the program's identifier of the prompt whose turn ran when the hook fired. The
	// transcript's record of a prompt holds it as promptId.
	promptID string
}

// nativeAdapters holds the native adapters by harness.
var nativeAdapters = map[string]*nativeAdapter{
	claudeHarness: {
		harness: claudeHarness, proven: true, platforms: []string{"linux"},
		prepare: prepareClaudeNative, signal: claudeNativeSignal, transcript: prepareClaudeTranscript,
	},
	// Codex resumes with `codex resume <id>` (rule 9 of the agent terminal design). Its preflight
	// needs the owner's sign-in, so its lifecycle is unproven and nothing launches it.
	codexHarness: {
		harness: codexHarness, proven: false,
		prepare: func(*nativePlan) error { return errInteractiveRefused },
		signal:  func([]byte) (nativeSignal, bool) { return nativeSignal{}, false },
	},
}

// nativeAdapterOf returns the native adapter of a harness, or nil. The empty name is Claude Code.
func nativeAdapterOf(harness string) *nativeAdapter {
	if harness == "" {
		harness = claudeHarness
	}
	return nativeAdapters[harness]
}

// offered says whether the adapter is proven on the platform.
func (a *nativeAdapter) offered(goos string) bool {
	if a == nil || !a.proven {
		return false
	}
	for _, platform := range a.platforms {
		if platform == goos {
			return true
		}
	}
	return false
}

// InteractiveHarness says whether this client can hold the harness's own program in a keeper on
// this machine, which HarnessesFound reports as Harness.interactive.
func InteractiveHarness(harness string) bool {
	return nativeAdapterOf(harness).offered(runtime.GOOS)
}

// interactiveStart says whether a start runs in the interactive mode.
func interactiveStart(request *linkv1.StartAgent) bool {
	return request.GetRunMode() == linkv1.AgentRunMode_AGENT_RUN_MODE_INTERACTIVE
}

// interactiveRefused says whether an interactive start must fail before its folder is opened: an
// unproven harness or platform, or a missing or malformed terminal. An ACP start names no terminal.
func interactiveRefused(request *linkv1.StartAgent) bool {
	if !interactiveStart(request) {
		return request.TerminalId != nil
	}
	if !InteractiveHarness(request.GetHarness()) || !validUUID(request.GetTerminalId()) {
		return true
	}
	return request.ResumeSessionId != nil && !validUUID(request.GetResumeSessionId())
}

// validUUID accepts a lowercase UUID of 36 bytes.
func validUUID(value string) bool {
	if len(value) != 36 {
		return false
	}
	for i := range len(value) {
		c := value[i]
		switch i {
		case 8, 13, 18, 23:
			if c != '-' {
				return false
			}
		default:
			if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
				return false
			}
		}
	}
	return true
}

// newSessionUUID returns a random version 4 UUID, the identifier that a new native session gets.
func newSessionUUID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16]), nil
}

// nativeTerminalRecords is the folder of the terminals' records in which the keeper registers the
// native terminal: the client's, which a keeper learns from its handoff.
func (r *Runner) nativeTerminalRecords() string {
	if r.opts.terminalRecords != "" {
		return r.opts.terminalRecords
	}
	return terminal.RecordsFolder(r.opts.StateDir)
}

// planNative makes the plan of a start's native program from the start's adapter launch.
func planNative(launch adapterLaunch, request *linkv1.StartAgent, checkout, guidance string) (*nativePlan, error) {
	signIn := launch.SignIn
	if signIn == nil || signIn.Home == "" || !filepath.IsAbs(signIn.Home) || filepath.Clean(signIn.Home) != signIn.Home ||
		strings.ContainsAny(signIn.Home, "'\x00") {
		return nil, errHarnessHome
	}
	plan := &nativePlan{
		launch: launch, home: signIn.Home, checkout: checkout, request: request, guidance: guidance,
		apiKey: signIn.APIKey != "",
	}
	if request.ResumeSessionId != nil {
		plan.session, plan.resume = request.GetResumeSessionId(), true
	} else {
		id, err := newSessionUUID()
		if err != nil {
			return nil, acpSetupFailed
		}
		plan.session = id
	}
	plan.permitted = harnessPermissionMode(request.GetHarness(), request.GetPermissionLevel())
	return plan, nil
}

// prepareClaudeNative writes the first-run answers into the program's profile and makes the
// launch of the pinned Claude Code program, the companion of the adapter's archive. The preflight
// K1 recorded each choice:
//
//   - A fresh profile asks for a text style, about a key in the environment, for a login method and
//     about trusting the folder. The answers hasCompletedOnboarding, theme and the folder's
//     hasTrustDialogAccepted in $CLAUDE_CONFIG_DIR/.claude.json avoid all four.
//   - An API key reaches the program through apiKeyHelper from a variable of another name, so the
//     program asks nothing and stores no part of the key.
//   - --session-id starts on the identifier that the keeper chose, and --resume reopens a session
//     on the same identifier, without --fork-session.
//   - Hooks given with --settings report the session, each prompt and the end of each turn, also
//     with --setting-sources "" and --strict-mcp-config. Each hook runs the client program by its
//     full path, which reaches the keeper over the hook socket (native_gate.go, rule 25).
//   - --setting-sources "" is what the adapter's SDK passes for the empty settingSources of an ACP
//     session. The SDK's documentation says that no CLAUDE.md is loaded then, so the program reads
//     no instruction file of the repository. The approved repository file travels in
//     --append-system-prompt, as it travels in an ACP session's system prompt (rule 29).
//
// A start that the server offers tools to gets the MCP server lgtm through --mcp-config, as an ACP
// start gets it in session/new (issue 1905). --strict-mcp-config stays, so the program loads that
// server and no other. The server names the single-use launch ticket by reference, and the guard puts
// the ticket into the program's environment (launch.Tools). --allowedTools allows every tool of the
// server lgtm, as the ACP start's allowedTools does.
func prepareClaudeNative(plan *nativePlan) error {
	if plan.permitted == "" {
		return acpDiagnostic{acpChoiceRefused, "Claude Code needs a known permission level to start in the interactive mode."}
	}
	program := claudeCompanion(plan.launch)
	if program == "" {
		return errGuardAdapter
	}
	if len(plan.guidance) > nativeInstructionsLimit || strings.ContainsRune(plan.guidance, 0) {
		return acpStartError(linkv1.AgentReportReason_AGENT_REPORT_REASON_INSTRUCTIONS_MISSING)
	}
	if err := seedClaudeProfile(plan.home, plan.checkout); err != nil {
		return err
	}
	if !filepath.IsAbs(plan.hook.Program) || !filepath.IsAbs(plan.hook.Socket) || !validToolsSecret(plan.hook.Token) {
		return acpSetupFailed
	}
	settings, err := json.Marshal(claudeNativeSettings(plan.hook, nativeStatusPath(plan.home), plan.apiKey, plan.request.GetRemoveCredits()))
	if err != nil {
		return acpSetupFailed
	}
	opening := "--session-id"
	if plan.resume {
		opening = "--resume"
	}
	args := []string{opening, plan.session, "--setting-sources", "", "--strict-mcp-config", "--settings", string(settings)}
	if tools := plan.launch.Tools; tools != nil {
		config, err := json.Marshal(claudeNativeServers(tools))
		if err != nil {
			return acpSetupFailed
		}
		args = append(args, "--mcp-config", string(config), "--allowedTools", toolsAllowRule)
	}
	if model := plan.request.GetModelId(); model != "" {
		args = append(args, "--model", model)
	}
	args = append(args, "--permission-mode", plan.permitted)
	if plan.guidance != "" {
		args = append(args, "--append-system-prompt", plan.guidance)
	}
	plan.launch.Program, plan.launch.Args, plan.launch.ClaudeOverride = program, args, program
	plan.launch.Native = &nativeLaunch{}
	if plan.apiKey {
		plan.launch.Native.KeyVariable = nativeKeyVariable
	}
	return nil
}

// claudeCompanion returns the pinned Claude Code program of a launch: the companion that the
// launch names, or else the verified member beside the adapter that carries the companion's name.
// The pinned resolver names no companion, and the account reading finds it in the same way
// (claudeUsageLaunch). It is empty when the launch has none.
func claudeCompanion(launch adapterLaunch) string {
	if launch.ClaudeOverride != "" {
		return launch.ClaudeOverride
	}
	for path := range launch.Members {
		if path != launch.Program && filepath.Base(path) == adapterCompanionName {
			return path
		}
	}
	return ""
}

// claudeNativeServers returns the value of --mcp-config: the server lgtm alone, in the form of
// Claude Code's mcpServers. The ticket stays in the environment, and the program expands the
// reference when it starts the server.
func claudeNativeServers(tools *acpToolServer) map[string]any {
	return map[string]any{"mcpServers": map[string]any{toolsServerName: map[string]any{
		"type":    "stdio",
		"command": tools.Command,
		"args":    append([]string{}, tools.Args...),
		"env":     map[string]string{toolsTicketVariable: "${" + toolsTicketVariable + "}"},
	}}}
}

// claudeNativeHooks are the hooks of the program: those that report its state, the hook that runs
// when the program would show its permission dialog (the gate), the hook after a tool call (the
// inbox), and the hook after a failed tool call, which resets the count of continued turns. Stop
// also hands over the inbox.
var claudeNativeHooks = []string{
	"SessionStart", "UserPromptSubmit", "Stop", "StopFailure", "SessionEnd", "PermissionRequest", "PostToolUse",
	"PostToolUseFailure",
}

// claudeNativeGateTools matches the tools whose permission requests the gate handles. A question
// to the owner, a plan and any other tool keep the program's own dialog, also when the keeper
// cannot be reached, because the blocking permission hook does not run for them.
const claudeNativeGateTools = "^(Bash|Read|NotebookRead|Edit|MultiEdit|Write|NotebookEdit|WebFetch|WebSearch|mcp__.+)$"

// claudeNativeSettings returns the settings of the program's command line. Each hook runs the
// client program by its full path. The permission hook gets the gate's time limit in seconds, and
// its failure blocks the call. The status line writes the program's reading into the status file
// and shows nothing.
func claudeNativeSettings(hook nativeHookCommand, status string, apiKey, removeCredits bool) map[string]any {
	table := make(map[string]any, len(claudeNativeHooks))
	for _, event := range claudeNativeHooks {
		entry := map[string]any{"type": "command", "command": hook.command(event)}
		matched := map[string]any{"hooks": []map[string]any{entry}}
		if event == "PermissionRequest" {
			// A permission hook that fails or outlives its limit denies the request. It runs only
			// for the tools that the gate handles.
			entry["timeout"] = int(nativeGateTimeout / time.Second)
			entry["onFailure"] = "block"
			matched["matcher"] = claudeNativeGateTools
		}
		table[event] = []map[string]any{matched}
	}
	settings := map[string]any{
		"hooks": table, "statusLine": nativeTranscriptStatusSetting(status), "disableRemoteControl": true, "remoteControlAtStartup": false,
		"disableClaudeAiConnectors": true, "autoMemoryEnabled": false,
	}
	if apiKey {
		settings["apiKeyHelper"] = `printf %s "$` + nativeKeyVariable + `"`
	}
	if removeCredits {
		settings["attribution"] = claudeCreditSetting()
	}
	return settings
}

// seedClaudeProfile merges the first-run answers into the profile's .claude.json and keeps every
// other value of an earlier start.
func seedClaudeProfile(home, checkout string) error {
	path := filepath.Join(home, ".claude.json")
	profile := map[string]any{}
	if data, err := os.ReadFile(path); err == nil {
		if json.Unmarshal(data, &profile) != nil {
			profile = map[string]any{}
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return errHarnessHome
	}
	profile["hasCompletedOnboarding"] = true
	if _, ok := profile["theme"]; !ok {
		profile["theme"] = "dark"
	}
	projects, _ := profile["projects"].(map[string]any)
	if projects == nil {
		projects = map[string]any{}
	}
	project, _ := projects[checkout].(map[string]any)
	if project == nil {
		project = map[string]any{}
	}
	project["hasTrustDialogAccepted"] = true
	projects[checkout] = project
	profile["projects"] = projects
	data, err := json.Marshal(profile)
	if err != nil {
		return errHarnessHome
	}
	temporary := path + ".new"
	if os.WriteFile(temporary, data, 0o600) != nil || os.Rename(temporary, path) != nil {
		_ = os.Remove(temporary)
		return errHarnessHome
	}
	return nil
}

// claudeNativeSignal reads one record that a hook of the program appended.
func claudeNativeSignal(line []byte) (nativeSignal, bool) {
	var record struct {
		Event   string `json:"hook_event_name"`
		Session string `json:"session_id"`
		Source  string `json:"source"`
		Prompt  string `json:"prompt"`
		ID      string `json:"prompt_id"`
	}
	if len(line) > nativeHookLimit || json.Unmarshal(line, &record) != nil {
		return nativeSignal{}, false
	}
	signal := nativeSignal{session: record.Session, source: record.Source, prompt: record.Prompt, promptID: record.ID}
	switch record.Event {
	case "SessionStart":
		signal.kind = nativeSignalReady
	case "UserPromptSubmit":
		signal.kind = nativeSignalPrompt
	case "Stop":
		signal.kind = nativeSignalIdle
	case "StopFailure":
		signal.kind = nativeSignalFailed
	case "SessionEnd":
		signal.kind = nativeSignalEnding
	default:
		return nativeSignal{}, false
	}
	return signal, true
}

// nativeCommandLine is the fixed first line that the keeper types before a text whose first
// character after white space is ! or /. The pinned program runs such a text as a shell command or
// as a command of its own, with no hook and no permission request, also after a leading space or a
// leading line break, and also when it is pasted (docs/research/2026-12-05-real-claude-code-findings.md).
// A first line of other text makes the whole text an ordinary prompt.
const nativeCommandLine = "Message:"

// nativeTabSpaces is what the keeper types for a tab. The pinned program reports a pasted tab as
// four spaces and drops a tab that is typed in a prompt of one line.
const nativeTabSpaces = "    "

// nativePrompt is what the keeper types for a message, a prompt, a goal or a notice, and what the
// pinned program makes of it (docs/research/2026-12-05-real-claude-code-findings.md, question 8).
//
// The text is normalised once, by nativeText, and both the command guard and the typed bytes use
// that one result. Control characters other than line feeds are dropped, so a prompt cannot press
// keys or move the program's screen; a tab becomes four spaces, as the program makes of a pasted
// tab; and every character that the program's editor drops as invisible is dropped first, so no
// removal by the program can expose a leading ! or /. A text that the program would read as a
// command gets nativeCommandLine before it. A text of several lines is pasted between the markers
// of a bracketed paste, so its line feeds stay inside the prompt.
//
// The program takes a paste of more than two line breaks, or of more than 800 characters, as a
// pasted block (on a screen of fewer than 12 rows, fewer line breaks do), and the prompt hook and
// the transcript name such a prompt wrapped as "\n\n<pasted_content id="xxxx">\n" + text +
// "\n</pasted_content id="xxxx">\n", with four hexadecimal digits that it chooses. The keeper types
// any other text without white space at its ends. In both forms the program escapes a tag that
// looks like its wrapper's (nativeEscapeTags).
type nativePrompt struct {
	// text is the text that the program receives, and wrapped says that it names it wrapped.
	text    string
	wrapped bool
	// named is the text as the program names it, after its escaping of tags, and known says that
	// the keeper could tell the escaping exactly.
	named string
	known bool
}

// nativePastedLimit and nativePastedRows are the pinned program's limits of a pasted block.
const (
	nativePastedLimit = 800
	nativePastedRows  = 10
)

// newNativePrompt returns what the keeper types for a text on a screen of the given rows, or a
// prompt with no text when nothing would be typed.
func newNativePrompt(text string, rows int) nativePrompt {
	p := nativeText(text)
	if first := strings.TrimLeftFunc(p, unicode.IsSpace); first != "" && (first[0] == '!' || first[0] == '/') {
		p = nativeCommandLine + "\n" + p
	}
	prompt := nativePrompt{text: strings.TrimFunc(p, unicode.IsSpace)}
	breaks := max(0, min(rows-nativePastedRows, 2))
	if strings.Count(p, "\n") > breaks || len(utf16.Encode([]rune(p))) > nativePastedLimit {
		prompt = nativePrompt{text: p, wrapped: true}
	}
	prompt.named, prompt.known = nativeEscapeTags(prompt.text)
	return prompt
}

// nativeHidden says whether the pinned program's editor drops a character as invisible. The
// program drops the characters of its own list, which lies inside Unicode's format characters,
// default-ignorable code points and variation selectors, and two joiners besides. The keeper drops
// all of them, so the program drops none of what the keeper types.
func nativeHidden(r rune) bool {
	return unicode.In(r, unicode.Cf, unicode.Other_Default_Ignorable_Code_Point, unicode.Variation_Selector) ||
		r == '\U0001107F' || r == '\U00016FE4'
}

// input returns the bytes that type the prompt, without the carriage return that submits it.
func (p nativePrompt) input() []byte {
	if p.text == "" {
		return nil
	}
	if !strings.Contains(p.text, "\n") {
		return []byte(p.text)
	}
	return []byte("\x1b[200~" + p.text + "\x1b[201~")
}

// reportedAs says whether the program named exactly this prompt in a prompt hook or a transcript
// record. The identifier of a wrapper is the program's own choice of four hexadecimal digits. A
// prompt whose escaping the keeper could not tell is never recognised, so its delivery stays
// unconfirmed.
func (p nativePrompt) reportedAs(reported string) bool {
	if p.text == "" || !p.known {
		return false
	}
	if !p.wrapped {
		return reported == p.named
	}
	rest, ok := strings.CutPrefix(reported, "\n\n"+pastedOpen)
	if !ok || len(rest) < 4 {
		return false
	}
	id := rest[:4]
	for _, c := range id {
		if !strings.ContainsRune("0123456789abcdef", c) {
			return false
		}
	}
	return rest[4:] == "\">\n"+p.named+"\n"+pastedClose+id+"\">\n"
}

// nativeEscapeTags returns the text as the pinned program names it, and whether the keeper can
// tell that exactly. The program writes a backslash after an opening angle bracket that is not
// followed by one, when the bracket begins a tag named pasted_content: after the bracket, any
// characters other than letters, digits, '_', '-', '<' and '>' (a slash, a space); then the name in
// either case, with '-' or another dash or connector for its '_'; then no letter, digit, '_' or
// '-'. The program also counts lookalike brackets and lookalike letters of other scripts, and
// invisible characters inside the name, from tables of its own. The keeper models the rule exactly
// for the characters that it knows (nativeKnownRune) and takes every other character as possibly
// any of those. Where such a character could decide whether a tag is complete, it cannot tell.
func nativeEscapeTags(text string) (string, bool) {
	if !strings.ContainsFunc(text, nativeMaybeBracket) {
		return text, true
	}
	t := newNativeTagReader([]rune(text))
	var out strings.Builder
	for i, r := range t.runes {
		if !nativeMaybeBracket(r) || i+1 < len(t.runes) && t.runes[i+1] == '\\' {
			out.WriteRune(r)
			continue
		}
		certain, possible := t.follows(i + 1)
		switch {
		case !possible:
			out.WriteRune(r)
		case certain && r == '<':
			out.WriteString("<\\")
		default:
			return "", false
		}
	}
	return out.String(), true
}

// nativeMaybeBracket says whether a character may open a tag for the pinned program: the angle
// bracket, or a character outside the Basic Latin block of a kind that the program's lookalike
// brackets belong to.
func nativeMaybeBracket(r rune) bool {
	if nativeKnownRune(r) {
		return r == '<'
	}
	return unicode.In(r, unicode.Sm, unicode.Sk, unicode.So, unicode.Ps, unicode.Pi) ||
		unicode.Is(unicode.Lo, r) && r >= 0x1400 && r <= 0x16FF
}

// nativeKnownRune says whether the keeper knows what the program's escaping makes of a character:
// one of the Basic Latin block, or one of a script whose characters the program takes only as
// filler (Han, Hiragana, Katakana, Hangul, Thai and Devanagari, which hold no bracket, letter,
// dash or invisible character of its tables, once the invisible characters are dropped).
func nativeKnownRune(r rune) bool {
	return r < 0x80 || !nativeHidden(r) &&
		unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Hangul, unicode.Thai, unicode.Devanagari)
}

// nativeTagName is the name of the program's wrapper; its '_' stands for any dash or connector.
const nativeTagName = "pasted_content"

// nativeTagReader answers, for each position of a text, whether the rest of the tag's name can
// follow there. possible[i] and certain[i] hold a bit for each count k of the name's letters
// already read: the remaining letters can follow at i when a character outside the Basic Latin
// block may stand for a letter or for an invisible character inside the name, and they surely
// follow when no such character is needed. filler[i] is the first position from i on that the
// filler between the bracket and the name does not surely take.
type nativeTagReader struct {
	runes             []rune
	possible, certain []uint16
	filler            []int
}

func newNativeTagReader(runes []rune) *nativeTagReader {
	n, done := len(runes), len(nativeTagName)
	t := &nativeTagReader{runes: runes, possible: make([]uint16, n+1), certain: make([]uint16, n+1), filler: make([]int, n+1)}
	t.possible[n], t.certain[n], t.filler[n] = 1<<done, 1<<done, n
	for i := n - 1; i >= 0; i-- {
		r := runes[i]
		latin := nativeKnownRune(r)
		if !latin || !nativeWordByte(r) {
			// The name ends here: what follows it is no letter, digit, '_' or '-'.
			t.possible[i] |= 1 << done
			t.certain[i] |= 1 << done
		}
		for k := done - 1; k >= 0; k-- {
			next := uint16(1) << (k + 1)
			switch {
			case !latin:
				if t.possible[i+1]&next != 0 || k > 0 && t.possible[i+1]&(1<<k) != 0 {
					t.possible[i] |= 1 << k
				}
			case nativeTagLetter(r, nativeTagName[k]):
				t.possible[i] |= t.possible[i+1] & next >> 1
				t.certain[i] |= t.certain[i+1] & next >> 1
			}
		}
		if latin && !nativeWordByte(r) && r != '<' && r != '>' {
			t.filler[i] = t.filler[i+1]
		} else {
			t.filler[i] = i
		}
	}
	return t
}

// follows says whether a tag after a bracket that ends before i surely follows, and whether it
// can follow. The filler takes the characters that it can take and never gives one back, so a
// character that the keeper does not know may also end it and begin the name.
func (t *nativeTagReader) follows(i int) (certain, possible bool) {
	stop := t.filler[i]
	certain = (stop == len(t.runes) || nativeKnownRune(t.runes[stop])) && t.certain[stop]&1 != 0
	for j := stop; ; {
		if t.possible[j]&1 != 0 {
			return certain, true
		}
		if j == len(t.runes) || nativeKnownRune(t.runes[j]) {
			return certain, false
		}
		// A character that the keeper does not know may be filler: the filler goes on.
		j = t.filler[j+1]
	}
}

// nativeTagLetter says whether a Basic Latin character is the name's letter want.
func nativeTagLetter(r rune, want byte) bool {
	if want == '_' {
		return r == '_' || r == '-'
	}
	return unicode.ToLower(r) == rune(want)
}

// nativeWordByte says whether a Basic Latin character is a letter, a digit, '_' or '-'.
func nativeWordByte(r rune) bool {
	return r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' || r == '-'
}

// nativeInput returns the bytes that type a text on a screen of the program's usual size. A
// command that the keeper types on purpose goes through nativeCommand instead.
func nativeInput(text string) []byte {
	return newNativePrompt(text, nativeUsualRows).input()
}

// nativeUsualRows is a screen size at which a text of three lines is not a pasted block.
const nativeUsualRows = 24

// nativeCommand returns the bytes that type a command of the program that the keeper sends as a
// command on purpose, such as /exit of a close: one line of printable text.
func nativeCommand(command string) []byte {
	return []byte(strings.ReplaceAll(nativeText(command), "\n", ""))
}

// nativeText drops the control characters of a text other than line feeds, turns each tab into
// four spaces, and drops the line feeds at its end.
func nativeText(text string) string {
	var out strings.Builder
	for _, r := range text {
		switch {
		case r == utf8.RuneError, r == '\r', nativeHidden(r):
			continue
		case r == '\n', r == '\u2028', r == '\u2029':
			// The program takes a line or paragraph separator as a line feed.
			out.WriteRune('\n')
		case r == '\t':
			out.WriteString(nativeTabSpaces)
		case r < 0x20 || r == 0x7f || r >= 0x80 && r < 0xa0:
			continue
		default:
			out.WriteRune(r)
		}
	}
	return strings.TrimRight(out.String(), "\n")
}

// The tags of the program's wrapper of a pasted block.
const (
	pastedOpen  = `<pasted_content id="`
	pastedClose = `</pasted_content id="`
)

// The writer fence (link StartAgent.writer_fence): the client keeps the highest fence that it
// accepted for each agent, in a file of its own under the runner's folder.

func (r *Runner) fencePath(agent string) string {
	return filepath.Join(r.dir, nativeFencesFolder, fmt.Sprintf("%x", sha256.Sum256([]byte(agent))))
}

// acceptedFence returns the highest fence that the client accepted for the agent, or zero.
func (r *Runner) acceptedFence(agent string) uint64 {
	data, err := os.ReadFile(r.fencePath(agent))
	if err != nil {
		return 0
	}
	fence, err := strconv.ParseUint(strings.TrimSpace(string(data)), 10, 64)
	if err != nil {
		return 0
	}
	return fence
}

// acceptFence records a start's fence. It refuses a fence below the highest accepted one.
func (r *Runner) acceptFence(agent string, fence uint64) error {
	if fence == 0 {
		return nil
	}
	accepted := r.acceptedFence(agent)
	if fence < accepted {
		return errInteractiveFence
	}
	if fence == accepted {
		return nil
	}
	path := r.fencePath(agent)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return errGuardJournal
	}
	temporary := path + ".new"
	if os.WriteFile(temporary, []byte(strconv.FormatUint(fence, 10)), 0o600) != nil || os.Rename(temporary, path) != nil {
		_ = os.Remove(temporary)
		return errGuardJournal
	}
	return nil
}

// closeFenced ends the earlier starts of the agent whose writer fence is lower than the start's, as
// a stop ends them, and waits until each is released. The conversation then has one writer.
func (r *Runner) closeFenced(ctx context.Context, l *lead) error {
	r.mu.Lock()
	fenced := l.fenced
	l.fenced = nil
	for _, earlier := range fenced {
		if earlier.endReason == 0 && !earlier.interrupted {
			r.signalEndLocked(earlier, reasonStopped, true)
			if !earlier.preparing {
				r.startReleaseLocked(earlier, releaseEvidence{Reason: reasonStopped})
			}
		}
	}
	r.mu.Unlock()
	for _, earlier := range fenced {
		if err := r.waitLeadRelease(ctx, earlier); err != nil {
			return err
		}
	}
	return nil
}
