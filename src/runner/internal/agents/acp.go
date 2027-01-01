package agents

import (
	"bufio"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

const (
	acpPermissionMethod = "session/request_permission"
	acpSDKMessageMethod = "_claude/sdkMessage"
	acpAuthRequired     = -32000
	acpReaderSize       = 4096
	acpReadRoom         = acpReaderSize + acpLookahead
	acpTurnProofRoom    = 2 * acpReportedDirectoryLimit
	acpPermissionRoom   = outputRecordRoom + acpLookahead
)

// DiagnosticMessageLimit bounds a vendor error sent to the owner.
const DiagnosticMessageLimit = 1024

type acpStartError linkv1.AgentReportReason

// acpDiagnostic keeps adapter text out of the ordinary error string.
type acpDiagnostic struct {
	acpStartError
	message string
}

func (e acpDiagnostic) Unwrap() error { return e.acpStartError }

func (r acpReply) failure(reason acpStartError) error {
	message := r.diagnostic()
	if message == "" {
		return reason
	}
	return acpDiagnostic{acpStartError: reason, message: message}
}

func (r acpReply) diagnostic() string {
	if r.message == "" && r.turn.severity == "error" {
		return r.turn.message
	}
	return r.message
}

func (f OutputFilter) diagnostic(message string) string {
	if message == "" || f.Display == nil {
		return ""
	}
	return f.Display(strings.ReplaceAll(message, "\x00", ""), DiagnosticMessageLimit)
}

func (e acpStartError) Reason() linkv1.AgentReportReason { return linkv1.AgentReportReason(e) }

func (e acpStartError) Error() string {
	switch e.Reason() {
	case linkv1.AgentReportReason_AGENT_REPORT_REASON_FOLDER_CHANGED:
		return "The saved checkout changed."
	case linkv1.AgentReportReason_AGENT_REPORT_REASON_START_REPORT_REFUSED:
		return "The adapter reported an unexpected tool server, plugin, or skill."
	case linkv1.AgentReportReason_AGENT_REPORT_REASON_CHOICE_REFUSED:
		return "The harness could not use a requested choice."
	case linkv1.AgentReportReason_AGENT_REPORT_REASON_ACCOUNT_CHANGED:
		return "The sign-in is not the one that was selected."
	case linkv1.AgentReportReason_AGENT_REPORT_REASON_SIGNED_OUT:
		return "The harness is signed out."
	case linkv1.AgentReportReason_AGENT_REPORT_REASON_SESSION_MISSING:
		return "The harness could not find the saved session."
	default:
		return "The agent session could not be set up."
	}
}

const (
	acpQuotaExhausted     = acpStartError(linkv1.AgentReportReason_AGENT_REPORT_REASON_QUOTA_EXHAUSTED)
	acpAccountBlocked     = acpStartError(linkv1.AgentReportReason_AGENT_REPORT_REASON_ACCOUNT_BLOCKED)
	acpFolderChanged      = acpStartError(linkv1.AgentReportReason_AGENT_REPORT_REASON_FOLDER_CHANGED)
	acpStartReportRefused = acpStartError(linkv1.AgentReportReason_AGENT_REPORT_REASON_START_REPORT_REFUSED)
	acpChoiceRefused      = acpStartError(linkv1.AgentReportReason_AGENT_REPORT_REASON_CHOICE_REFUSED)
	acpAccountChanged     = acpStartError(linkv1.AgentReportReason_AGENT_REPORT_REASON_ACCOUNT_CHANGED)
	acpSignedOut          = acpStartError(linkv1.AgentReportReason_AGENT_REPORT_REASON_SIGNED_OUT)
	acpProcessEnded       = acpStartError(linkv1.AgentReportReason_AGENT_REPORT_REASON_PROCESS_ENDED)
	acpSetupFailed        = acpStartError(linkv1.AgentReportReason_AGENT_REPORT_REASON_OTHER)
)

type acpSession struct {
	// promptRoleSent says that the running program has the role instructions. The writer lane sets
	// it, and a completed compaction clears it.
	promptRoleSent atomic.Bool
	process        *guardProcess
	dir            *os.File
	writer         chan struct{}
	done           chan struct{}
	drained        chan struct{}
	readErr        error
	// answers holds the reader's answers to the adapter while another write holds the writer
	// (acp_wire.go, readerWrite). It is made at its first use.
	answers     chan func() any
	answersOnce sync.Once

	mu        sync.Mutex
	next      uint64
	pending   *acpPending
	turnErr   error
	signedOut bool
	id        string

	// Setup and configuration are called in series by the session owner.
	version string
	config  []acpConfig
	// olderChoices says that config was made from the older shape of choices, modes and models,
	// which are changed by methods of their own (acp_choices.go). It is set when the session opens.
	olderChoices bool
	filter       OutputFilter
	ready        bool

	// The session owner supplies the pinned adapter's built-ins before prompting.
	builtins acpBuiltins
	// ownWork says that Claude Code began work of its own after the last turn, and that the start
	// report of that work proved the held folder and a clean session. turnBuiltins are the built-ins
	// of the last proven turn, which such a report is read with. Only the reader uses both.
	ownWork      bool
	turnBuiltins *acpBuiltins
	// logger receives the refusal of a start report or of a folder. Nil writes nothing.
	logger *slog.Logger

	// harness names the adapter's harness. Empty means Claude Code.
	harness string
	// setup holds the session's options. It does not change after the session opens.
	setup acpSessionSetup

	// capabilities are read once from the answer to initialize.
	capabilities acpCapabilities
	// steering is the one steering call that waits for its answer. It is guarded by mu.
	steering *acpSteerCall
	// messages orders the steered messages of the session's lead. It is guarded by Runner.mu.
	messages steerLane

	// The control count covers the reader, lookahead and replies still in use.
	controlCredit acpControlCredit
	creditReport  func(int)

	// requests are the permission requests that wait for the owner (requests.go).
	requests acpRequests
	// levels is the agent's level and the mode option that carries it (level.go).
	levels acpLevels
	// choices is the session's model and effort and the options that carry them (choices.go).
	choices acpChoices
	// compactions holds the compactions whose terminal update the session already took
	// (compaction.go).
	compactions acpCompactions

	// turnUsage holds the token counts of each ended turn until its terminal report takes them
	// (usage.go). It is guarded by mu.
	turnUsage map[<-chan linkv1.TurnOutcome][]*linkv1.TurnModelUsage
	// An error message belongs to the reply that ended its own turn. It is guarded by mu.
	turnDiagnostics map[<-chan linkv1.TurnOutcome]string
}

type acpBuiltins struct {
	Plugins []string
	Skills  []string
	// Servers are the tool servers beside lgtm that a start names, those of its mcp.json
	// (agent_files.go, startBuiltins).
	Servers []string
}

// turnFailure returns the fixed reason for a failed start report.
func (s *acpSession) turnFailure() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.turnErr
}

type acpPending struct {
	id        uint64
	reply     chan acpReply
	answered  bool // The session reader has already delivered a reply.
	turn      chan linkv1.TurnOutcome
	output    *acpTurnOutput
	cancelled bool
	observed  func()
	proved    bool
	// joined says that the report of Claude Code's own work proved the turn. A start report that
	// follows is still checked.
	joined    bool
	onProof   func(error)
	builtins  acpBuiltins
	turnModel string
}

func (p *acpPending) needsProof() bool {
	return p != nil && p.turn != nil && !p.proved
}

type sessionChoices struct {
	AdapterVersion string
	ModeID         string
	ModelID        string
	EffortID       string
}

type acpReply struct {
	providerStatus int
	code           int
	message        string
	result         json.RawMessage
	turn           acpTurnResult
	credit         acpFrameSink
}

func (r *acpReply) release() {
	if r.credit != nil {
		size := cap(r.result)
		r.result = nil
		r.credit.Release(size)
		r.credit = nil
	}
}

type acpRequest struct {
	Version string `json:"jsonrpc"`
	ID      uint64 `json:"id,omitempty"`
	Method  string `json:"method"`
	Params  any    `json:"params"`
}

// toolServer returns the name under which the agent's program offers Studio's tools. Cursor and
// Antigravity get a name of their own for each home, because the owner's servers can stand beside it.
func (s acpSessionSetup) toolServer() string {
	return cmp.Or(s.agyServer, s.cursorServer, toolsServerName)
}

// acpSessionSetup holds what a start gives its session when it opens.
type acpSessionSetup struct {
	localDenials    *localDenials
	globalChat      bool
	fixedCodexLevel linkv1.PermissionLevel
	// Harness names the adapter's harness. Empty means Claude Code.
	Harness string
	// ResumeID names a saved session, which the session continues instead of opening a new one.
	ResumeID  string
	promotion bool
	// Instructions are the start's composed instructions, an addition to the harness's system prompt.
	Instructions             string
	cursorHome, cursorServer string
	agyServer                string
	agyHome, agyState        string
	maskAntigravity          func(...string)
	agyTools                 []string
	// Tools is the MCP server lgtm of a start that the server offers tools to, or nil.
	Tools *acpToolServer
	// toolNames are the tools that Tools lists for the start's set (toolScope.names). A Codex
	// approval names a tool, which the runner allows only from this list (codex_tools.go).
	toolNames []string
	// Limits receives each rate-limit event that the adapter forwards, or is nil (usage.go).
	Limits func(*linkv1.AccountLimitReading)
	// Context receives each reading of the context that the adapter reports, or is nil
	// (context_use.go).
	Context *contextReporter
	// Attachments is the agent's folder of attached files, which the session names as an
	// additional directory when it opens, resumes or loads, or "" (attachments.go). Codex needs none.
	Attachments string
	// RemoveCredits turns Claude Code's credit lines off for the session (harness_profile.go,
	// claudeCreditSetting). Another harness has no such setting and is left as it is.
	RemoveCredits bool
	// UserSettings opens a Claude Code session with the source user, so that it reads the agent files
	// of its harness folder (stage 2, part 10, rule 26). Servers are the tool servers of the start's
	// mcp.json, which session/new names beside lgtm.
	UserSettings bool
	Servers      []acpMCPServer
	// readOnly says that the session opens at the level Read only (claudePlanTools).
	readOnly bool
}

// acpToolServer is the tool server that the harness starts as a child process.
type acpToolServer struct {
	Command string
	Args    []string
	// Ticket is redeemed by the tool child before it answers any requests.
	Ticket string
}

// openHarnessSession opens the session of the named harness. Empty means Claude Code. A nonempty
// resumeID names a saved session, which the session continues instead of opening a new one.
func openHarnessSession(ctx context.Context, process *guardProcess, directory *os.File, harness, resumeID string) (*acpSession, error) {
	return openSessionWithSetup(ctx, process, directory, acpSessionSetup{Harness: harness, ResumeID: resumeID})
}

// openSessionWithSetup opens a session with the start's options.
func openSessionWithSetup(ctx context.Context, process *guardProcess, directory *os.File, setup acpSessionSetup) (_ *acpSession, err error) {
	harness, resumeID := setup.Harness, setup.ResumeID
	if !acpDirectoryMatches(directory) {
		return nil, acpFolderChanged
	}
	// A harness without a profile is refused, and never runs as Claude Code (stage 2, part 7, rule 2).
	profile := harnessProfileOf(harness)
	if profile == nil {
		return nil, acpSetupFailed
	}
	s := &acpSession{
		process: process, dir: directory, harness: harness, setup: setup,
		writer: make(chan struct{}, 1), done: make(chan struct{}), drained: make(chan struct{}),
	}
	go s.read()
	succeeded := false
	defer func() {
		if !succeeded {
			select {
			case <-s.done:
				if err == error(acpSetupFailed) && s.readErr == io.EOF {
					if s.signedIn() {
						// The account check names a harness that died before it answered.
						err = fmt.Errorf("%w: %w", errHarnessDied, acpSetupFailed)
					} else {
						// The harness said that it is signed out before its output closed.
						err = acpSignedOut
					}
				}
			default:
			}
			_ = process.Input.Close()
			_ = process.Output.Close()
			<-s.drained
		}
	}()

	var init struct {
		ProtocolVersion int `json:"protocolVersion"`
		AgentInfo       struct {
			Version string `json:"version"`
		} `json:"agentInfo"`
		AgentCapabilities struct {
			LoadSession bool `json:"loadSession"`
			Meta        struct {
				Antigravity struct {
					SystemPrompt struct {
						Append bool `json:"append"`
					} `json:"systemPrompt"`
				} `json:"antigravity"`
			} `json:"_meta"`
			SessionCapabilities struct {
				Resume json.RawMessage `json:"resume"`
			} `json:"sessionCapabilities"`
		} `json:"agentCapabilities"`
		Meta struct {
			Steering struct {
				Supported bool `json:"supported"`
			} `json:"steering"`
		} `json:"_meta"`
	}
	// terminal_output_delta gives a command's output a channel of its own, which toolMeta reads.
	// Without it, the pinned Codex adapter sends an AIR runner no output of a shell command, and the
	// pinned Claude Code adapter sends the command's description and a Markdown console block.
	// The capability of a form elicitation lets a harness ask the owner a question (elicitation.go).
	// The capability session.compaction makes both pinned adapters report a compaction as
	// compaction_update, instead of a tool call or a line of text (compaction.go). The Claude Code
	// adapter 0.113.0 requires an object.
	capabilities := map[string]any{
		"elicitation": map[string]any{"form": map[string]any{}},
		"session":     map[string]any{"compaction": map[string]any{}},
		"_meta": map[string]any{
			"terminal_output_delta": true,
			"jetbrains": map[string]any{"air": map[string]any{
				"version": 1, "capabilities": []string{"sessionFailure"},
			}},
		},
	}
	if err := s.call(ctx, "initialize", map[string]any{
		"protocolVersion": 1, "clientCapabilities": capabilities,
	}, &init, nil); err != nil {
		return nil, err
	}
	if init.ProtocolVersion != 1 ||
		harness == antigravityHarness && setup.Instructions != "" && !init.AgentCapabilities.Meta.Antigravity.SystemPrompt.Append {
		return nil, acpSetupFailed
	}
	s.version = init.AgentInfo.Version
	resume := init.AgentCapabilities.SessionCapabilities.Resume
	s.capabilities = acpCapabilities{
		Steering: init.Meta.Steering.Supported && profile.steering,
		Resume:   len(resume) != 0 && string(resume) != "null" && string(resume) != "false",
		Load:     init.AgentCapabilities.LoadSession,
	}

	var opened struct {
		ID string `json:"sessionId"`
		acpOpenedChoices
	}
	if resumeID != "" && (!setup.promotion || s.capabilities.Resume || s.capabilities.Load) {
		err := s.reopen(ctx, harness, directory.Name(), resumeID, &opened.acpOpenedChoices)
		switch {
		case err == nil:
			opened.ID = resumeID
		case setup.promotion && errors.Is(err, acpSessionMissing):
			// Only a promoted lead has a handover in its opening prompt.
		default:
			return nil, err
		}
	}
	if opened.ID == "" {
		if err := s.call(ctx, "session/new", s.sessionParams(directory.Name()), &opened, s.checkDirectory); err != nil {
			return nil, err
		}
	}
	if !acpIdentifier(opened.ID, 256) || setup.globalChat && !validGlobalSession(opened.ID) {
		return nil, acpSetupFailed
	}
	s.mu.Lock()
	s.id = opened.ID
	s.mu.Unlock()
	if harness == antigravityHarness && opened.Config == nil {
		return nil, acpChoiceRefused
	}
	s.config, s.olderChoices = opened.choices()
	succeeded = true
	return s, nil
}

func acpNewSessionParams(directory string, removeCredits bool) map[string]any {
	return map[string]any{
		"cwd":        directory,
		"mcpServers": []any{},
		"_meta": map[string]any{"claudeCode": map[string]any{
			"options": map[string]any{
				"settingSources":  []string{},
				"strictMcpConfig": true,
				"disallowedTools": claudeHelperTools(),
				"settings":        claudeSessionSettings(removeCredits),
			},
			"emitRawSDKMessages": []map[string]string{{"type": "system", "subtype": "init"}, {"type": "system", "subtype": "task_started"}},
		}},
	}
}

// sessionParams returns the parameters of session/new, session/resume and session/load.
//
// A Claude Code session of a start with tools gets the MCP server lgtm and the rule that allows
// its tools, for this session only. The server names the launch ticket by reference, and the adapter's
// environment holds it. The role instructions are an addition to Claude Code's system prompt, so
// that they survive a compaction and do not show as a message of the owner. The pinned adapter
// 0.113.0 reads `_meta.systemPrompt.append` on a new session and on a resume.
//
// Codex receives the server and its launch ticket through CODEX_CONFIG. Codex starts the tool
// server with a short initial environment and passes configured values literally. Codex asks to
// approve each call of the server's tools, and allowsTool answers.
//
// A Codex session gets the role instructions as the session's system prompt in append mode, one
// text block. The pinned Codex adapter 2.12.1 offers sessionCapabilities.systemPrompt
// (src/CodexAcpServer.ts, initialize) and reads systemPrompt on session/new, session/resume and
// session/load (src/ClientSystemPrompt.ts, clientSystemPromptText). It joins the text to the
// developer instructions of Codex's configuration and starts or resumes the thread with them
// (src/CodexAcpClient.ts, resolveSessionInstructions, newSession and resumeSession), so that the
// instructions are an addition, as they are for Claude Code.
func (s *acpSession) sessionParams(directory string) any {
	profile := harnessProfileOf(s.harness)
	if profile == nil {
		return nil
	}
	return newSessionParams(profile, s, directory)
}

// codexSessionParams are the parameters of a Codex session. A Codex session names no MCP server.
// The server lgtm of a start with tools is in the adapter's CODEX_CONFIG, with the time limit of a
// call (codexSessionConfig). It names no folder of attached files: Codex reads every visible file, and
// it treats an additional directory as one to write. Its own sandbox then tries to make .git in that
// folder, which the runner's sandbox shows read-only, and no command starts (issue 2553).
func codexSessionParams(s *acpSession, directory string) map[string]any {
	params := map[string]any{"cwd": directory, "mcpServers": []any{}}
	if s.setup.Instructions != "" {
		params["systemPrompt"] = map[string]any{
			"mode":    "append",
			"content": []map[string]string{{"type": "text", "text": s.setup.Instructions}},
		}
	}
	return params
}

// claudePlanTools are the tools of Claude Code that ask to leave and to enter the plan mode. The
// plan mode carries the level Read only, so no answer to ExitPlanMode is possible there, and the
// pinned adapter 0.119.2 ends the turn as cancelled when it is refused. The report that the agent
// gave as its plan was then lost. Without ExitPlanMode, Claude Code 2.1.355 names no plan file and
// tells the agent to give the whole answer in its last message. EnterPlanMode goes with it: after a
// raise of the level, the agent could otherwise enter the plan mode and have no way out. The next
// start at a higher level has both tools again.
var claudePlanTools = []string{"ExitPlanMode", "EnterPlanMode"}

// claudeSessionParams are the parameters of a Claude Code session.
func claudeSessionParams(s *acpSession, directory string) map[string]any {
	params := acpNewSessionParams(directory, s.setup.RemoveCredits)
	meta := params["_meta"].(map[string]any)
	options := meta["claudeCode"].(map[string]any)["options"].(map[string]any)
	if s.setup.globalChat {
		options["tools"] = []string{}
	}
	if s.setup.readOnly {
		options["disallowedTools"] = append(claudeHelperTools(), claudePlanTools...)
	}
	if tools := s.setup.Tools; tools != nil {
		params["mcpServers"] = []any{map[string]any{
			"name":    toolsServerName,
			"command": tools.Command,
			"args":    append([]string{}, tools.Args...),
			"env":     []map[string]string{{"name": toolsTicketVariable, "value": "${" + toolsTicketVariable + "}"}},
		}}
		options["allowedTools"] = []string{toolsAllowRule}
	}
	if s.setup.Instructions != "" {
		meta["systemPrompt"] = map[string]string{"append": s.setup.Instructions}
	}
	if s.setup.UserSettings {
		// The source user reads settings.json and skills of CLAUDE_CONFIG_DIR, the agent's own folder.
		// strictMcpConfig stays, so only the servers that session/new names load.
		options["settingSources"] = append([]string(nil), claudeAgentSettingSources...)
		servers, _ := params["mcpServers"].([]any)
		for _, server := range s.setup.Servers {
			servers = append(servers, server.params())
		}
		params["mcpServers"] = servers
	}
	s.addAttachmentsDirectory(params)
	return params
}

// addAttachmentsDirectory names the agent's folder of attached files as the session's additional
// directory, so that the agent can read the files of its messages outside its worktree. The adapters
// take the protocol's field additionalDirectories for a new, a resumed and a loaded session.
func (s *acpSession) addAttachmentsDirectory(params map[string]any) {
	if s.setup.Attachments != "" {
		params["additionalDirectories"] = []string{s.setup.Attachments}
	}
}

func acpDirectoryMatches(directory *os.File) bool {
	if directory == nil || !filepath.IsAbs(directory.Name()) {
		return false
	}
	held, err := directory.Stat()
	if err != nil || !held.IsDir() {
		return false
	}
	named, err := os.Lstat(directory.Name())
	return err == nil && named.IsDir() && os.SameFile(held, named)
}

func acpReportedDirectoryMatches(directory *os.File, path string) bool {
	if directory == nil || !filepath.IsAbs(path) {
		return false
	}
	held, err := directory.Stat()
	if err != nil || !held.IsDir() {
		return false
	}
	reported, err := os.Stat(path)
	return err == nil && reported.IsDir() && os.SameFile(held, reported)
}

func (s *acpSession) checkDirectory() error {
	if !acpDirectoryMatches(s.dir) {
		s.logFolderRefusal("checkout_replaced", "")
		return acpFolderChanged
	}
	return nil
}

func (s *acpSession) call(ctx context.Context, method string, params, result any, check func() error) error {
	pending := &acpPending{reply: make(chan acpReply, 1)}
	defer func() {
		s.clearPending(pending)
		// A cancellation can win after the reader has queued a reply.
		select {
		case reply := <-pending.reply:
			reply.release()
		default:
		}
	}()
	err := s.withWriter(ctx, func() error {
		if check != nil {
			if err := check(); err != nil {
				return err
			}
		}
		if err := s.setPending(pending); err != nil {
			return err
		}
		err := s.write(ctx, acpRequest{Version: "2.0", ID: pending.id, Method: method, Params: params})
		if err == error(acpSetupFailed) {
			// The harness no longer reads. What it said before that is still on its way to the reader.
			select {
			case <-s.done:
			case <-ctx.Done():
			case <-time.After(time.Second):
			}
		}
		return err
	})
	if err != nil {
		return err
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case reply := <-pending.reply:
		defer reply.release()
		if refusal := reply.eligibilityRefusal(); refusal != nil {
			return refusal
		}
		if reply.code == acpAuthRequired {
			return reply.failure(acpSignedOut)
		}
		// The adapter answers a choice it cannot apply with an error and keeps the old value. The pinned
		// Claude Code adapter answers an internal error when the account's provider refuses a model,
		// for example with a rate limit, so any error of a change is a refused choice.
		if reply.code != 0 && s.choiceMethod(method) {
			return reply.failure(acpChoiceRefused)
		}
		if reply.code == acpResourceNotFound && (method == acpResumeMethod || method == acpLoadMethod) {
			return reply.failure(acpSessionMissing)
		}
		if reply.code != 0 || len(reply.result) == 0 || json.Unmarshal(reply.result, result) != nil {
			return reply.failure(acpSetupFailed)
		}
		return nil
	}
}

type acpConfig struct {
	ID       string            `json:"id"`
	Category string            `json:"category"`
	Type     string            `json:"type"`
	Current  string            `json:"currentValue"`
	Options  []acpConfigChoice `json:"options"`
}

type acpConfigChoice struct {
	ID      string            `json:"value"`
	Label   string            `json:"name"`
	Options []acpConfigChoice `json:"options"`
}

func (c acpConfig) choices(visit func(acpConfigChoice) bool) bool {
	for _, choice := range c.Options {
		if choice.Options != nil {
			if (acpConfig{Options: choice.Options}).choices(visit) {
				return true
			}
		} else if visit(choice) {
			return true
		}
	}
	return false
}

func (c acpConfig) offers(id string) bool {
	return acpIdentifier(id, 128) && c.choices(func(choice acpConfigChoice) bool { return choice.ID == id })
}

func (s *acpSession) selectConfig(category string) acpConfig {
	if s.harness == cursorHarness && category == "thought_level" {
		return acpConfig{}
	}
	return selectHarnessConfig(s.harness, s.config, category)
}

func selectHarnessConfig(harness string, config []acpConfig, category string) acpConfig {
	for _, option := range config {
		if option.Type == "select" && acpIdentifier(option.ID, 128) && option.Category == category {
			if category == "model" && (harness == cursorHarness || harness == antigravityHarness) {
				return permittedModelOptions(harness, option)
			}
			return option
		}
	}
	return acpConfig{}
}

// Only fixed labels belong in a refused choice. Neither identifier is safe to display.
func choiceLabel(category string) string {
	switch category {
	case "mode":
		return "permission level"
	case "model":
		return "model"
	case "thought_level":
		return "effort level"
	default:
		return "option"
	}
}

func (s *acpSession) setConfig(ctx context.Context, category, value string) error {
	option := s.selectConfig(category)
	if !option.offers(value) {
		return acpDiagnostic{acpChoiceRefused, "The live session did not offer the requested " + choiceLabel(category) + "."}
	}
	var reply struct {
		Config []acpConfig `json:"configOptions"`
	}
	method, params := s.choiceRequest(s.id, option.ID, value)
	if err := s.call(ctx, method, params, &reply, nil); err != nil {
		if err == acpChoiceRefused {
			return acpDiagnostic{acpChoiceRefused, "The harness rejected the requested " + choiceLabel(category) + "."}
		}
		return err
	}
	if s.olderChoices {
		// The older shape answers with no values (acp_choices.go).
		s.applyOlderChoice(option.ID, value)
	} else {
		s.config = reply.Config
	}
	applied := s.selectConfig(category)
	if applied.Current != value || !applied.offers(value) {
		return acpDiagnostic{acpChoiceRefused, "The harness did not confirm the requested " + choiceLabel(category) + "."}
	}
	return nil
}

func permissionMode(level linkv1.PermissionLevel) string {
	switch level {
	case linkv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY:
		return "plan"
	case linkv1.PermissionLevel_PERMISSION_LEVEL_ASK_BEFORE_EVERY_CHANGE:
		return "default"
	case linkv1.PermissionLevel_PERMISSION_LEVEL_EDIT_WITHOUT_ASKING:
		return "acceptEdits"
	case linkv1.PermissionLevel_PERMISSION_LEVEL_AUTOMATIC_REVIEW:
		return "auto"
	case linkv1.PermissionLevel_PERMISSION_LEVEL_FULL_ACCESS:
		return "bypassPermissions"
	default:
		return ""
	}
}

func (s *acpSession) configure(ctx context.Context, start *linkv1.StartAgent) (sessionChoices, error) {
	s.ready = false
	if !s.filter.complete() {
		// A live session without the filter would show the agent's output unscreened (issue 1781).
		return sessionChoices{}, acpSetupFailed
	}
	s.mu.Lock()
	signedOut := s.signedOut
	s.mu.Unlock()
	if signedOut {
		return sessionChoices{}, acpSignedOut
	}
	mode := s.levelMode(start.GetPermissionLevel())
	switch {
	case !s.safeKey(mode):
		return sessionChoices{}, acpDiagnostic{acpChoiceRefused, "Studio blocked the permission mode during its secret check."}
	case start.ModelId != nil && !s.safeKey(start.GetModelId()):
		return sessionChoices{}, acpDiagnostic{acpChoiceRefused, "Studio blocked the model identifier during its secret check."}
	case start.EffortId != nil && !s.safeKey(start.GetEffortId()):
		return sessionChoices{}, acpDiagnostic{acpChoiceRefused, "Studio blocked the effort setting during its secret check."}
	}
	if err := s.setConfig(ctx, "mode", mode); err != nil {
		return sessionChoices{}, err
	}
	requestedModel := start.GetModelId()
	if start.ModelId != nil && !s.selectConfig("model").offers(requestedModel) {
		for _, alias := range start.GetLaunchPolicy().GetApprovedModel().GetAdapterAliases() {
			if alias.AdapterVersion == s.version && s.selectConfig("model").offers(alias.ModelId) {
				requestedModel = alias.ModelId
				break
			}
		}
	}
	if start.ModelId != nil {
		if err := s.setConfig(ctx, "model", requestedModel); err != nil {
			return sessionChoices{}, err
		}
	}
	fixed := fixedProfile(start)
	if start.EffortId != nil && !fixed {
		if err := s.setConfig(ctx, "thought_level", start.GetEffortId()); err != nil {
			return sessionChoices{}, err
		}
	}
	if s.selectConfig("mode").Current != mode {
		if err := s.setConfig(ctx, "mode", mode); err != nil {
			return sessionChoices{}, err
		}
	}
	actualMode := s.selectConfig("mode")
	model, effort := s.selectConfig("model"), s.selectConfig("thought_level")
	if !actualMode.offers(mode) || !HarnessModelAllowed(s.harness, model.Current) ||
		s.harness == antigravityHarness && (!model.offers(model.Current) || len(effort.Options) != 0 && !effort.offers(effort.Current)) ||
		start.ModelId != nil && (model.Current != requestedModel || !model.offers(model.Current)) ||
		fixed && (len(effort.Options) != 0 || effort.Current != "") ||
		!fixed && start.EffortId != nil && (effort.Current != start.GetEffortId() || !effort.offers(effort.Current)) {
		return sessionChoices{}, acpDiagnostic{acpChoiceRefused, "The final session settings did not match the requested permission level, model and effort."}
	}
	choices := sessionChoices{ModeID: mode, AdapterVersion: s.version}
	s.requests.setLevel(start.GetPermissionLevel())
	s.choices.configure(model, effort)
	s.levels.configure(start.GetPermissionLevel(), actualMode)
	if s.safeKey(model.Current) {
		choices.ModelID = model.Current
	}
	if s.safeKey(effort.Current) {
		choices.EffortID = effort.Current
	}
	s.ready = true
	return choices, nil
}

// The session owner supplies the shared filter before configuring a live lead.
func (s *acpSession) safeKey(value string) bool {
	return acpIdentifier(value, 128) && s.filter.SafeKey != nil && s.filter.SafeKey(value)
}

type acpPromptHooks struct {
	beforeWrite func() error
	failedWrite func(int)
	observed    func()
	proof       func(error)
	// files are the attached files of the message, or nil (attachments.go).
	files *messageFiles
}

func (s *acpSession) prompt(ctx context.Context, text string, opts OutputOptions) (<-chan linkv1.TurnOutcome, error) {
	return s.promptWithHooks(ctx, text, opts, acpPromptHooks{})
}

func (s *acpSession) promptWithHooks(ctx context.Context, text string, opts OutputOptions, hooks acpPromptHooks) (<-chan linkv1.TurnOutcome, error) {
	if err := s.checkModelPolicy(); err != nil {
		return nil, err
	}
	if !s.ready {
		return nil, acpSetupFailed
	}
	// The files are checked before the writer is taken: a file that changed after its fetch fails
	// the prompt before its first byte.
	blocks, err := promptBlocks(text, hooks.files)
	if err != nil {
		return nil, err
	}
	pending := &acpPending{
		turn: make(chan linkv1.TurnOutcome, 1), observed: hooks.observed,
		onProof: hooks.proof, builtins: s.builtins,
		// A harness without a start report proves its turn by the written prompt.
		proved: !harnessHasStartReport(s.harness),
	}
	err = s.withWriter(ctx, func() error {
		if err := s.checkDirectory(); err != nil {
			return err
		}
		if !s.signedIn() {
			return acpSignedOut
		}
		if opts.Filter.SafeKey != nil && !opts.Filter.SafeKey(s.id) {
			return acpSetupFailed
		}
		opts.SessionID = s.id
		opts.checkoutPath = s.dir.Name()
		if s.harness == antigravityHarness {
			s.choices.mu.Lock()
			pending.turnModel = s.choices.current.model
			s.choices.mu.Unlock()
		}
		pending.output = newACPTurnOutput(opts)
		if pending.proved && pending.output != nil {
			// A turn that the written prompt proves needs no room for a start report. The room is
			// freed while the turn's sender is idle: once the prompt is written, the turn's first
			// report can hold the sender until the start's AgentStarted, which waits for this
			// prompt (issue 1869).
			pending.output.sink.Release(acpTurnProofRoom)
		}
		if err := s.setPending(pending); err != nil {
			return err
		}
		blocks := s.rolePromptBlocks(blocks)
		err := s.writeWithHooks(ctx, acpRequest{Version: "2.0", ID: pending.id, Method: "session/prompt", Params: map[string]any{
			"sessionId": s.id, "prompt": blocks,
		}}, hooks)
		if err == nil {
			s.promptRoleSent.Store(true)
		}
		return err
	})
	if err != nil {
		if s.clearPending(pending) || pending.id == 0 {
			_ = pending.output.finish(io.EOF)
		}
		return nil, err
	}
	if !harnessHasStartReport(s.harness) && pending.onProof != nil {
		pending.onProof(nil)
	}
	return pending.turn, nil
}

func (s *acpSession) cancel(ctx context.Context) error {
	_, err := s.cancelPrompt(ctx, nil)
	return err
}

func (s *acpSession) cancelPrompt(ctx context.Context, matches func() bool) (bool, error) {
	written := false
	err := s.withWriter(ctx, func() error {
		if matches != nil && !matches() {
			return nil
		}
		s.mu.Lock()
		pending := s.pending
		if pending == nil || pending.turn == nil {
			s.mu.Unlock()
			return nil
		}
		pending.cancelled = true
		s.mu.Unlock()
		err := s.write(ctx, acpRequest{Version: "2.0", Method: "session/cancel", Params: map[string]string{"sessionId": s.id}})
		written = err == nil
		return err
	})
	return written, err
}

func (s *acpSession) setPending(pending *acpPending) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	select {
	case <-s.done:
		return acpSetupFailed
	default:
	}
	if s.pending != nil {
		return acpSetupFailed
	}
	if s.turnErr != nil {
		return s.turnErr
	}
	s.next++
	pending.id = s.next
	s.pending = pending
	return nil
}

func (s *acpSession) clearPending(pending *acpPending) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.pending != pending {
		return false
	}
	s.pending = nil
	return true
}

func (s *acpSession) withWriter(ctx context.Context, write func() error) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-s.done:
		return acpSetupFailed
	case s.writer <- struct{}{}:
		defer func() { <-s.writer }()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return write()
}

func (s *acpSession) write(ctx context.Context, request any) error {
	return s.writeWithHooks(ctx, request, acpPromptHooks{})
}

func (s *acpSession) writeWithHooks(ctx context.Context, request any, hooks acpPromptHooks) error {
	frame, err := json.Marshal(request)
	if err != nil {
		return acpSetupFailed
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	frame = append(frame, '\n')
	input := s.process.Input
	interrupt := func() { _ = input.Close() }
	var restoreDeadline func()
	if pipe, ok := input.(interface{ SetWriteDeadline(time.Time) error }); ok {
		interrupt = func() { _ = pipe.SetWriteDeadline(time.Now()) }
		restoreDeadline = func() { _ = pipe.SetWriteDeadline(time.Time{}) }
	}
	finished := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		interrupt()
		close(finished)
	})
	var n int
	var beforeErr error
	if hooks.beforeWrite != nil {
		beforeErr = hooks.beforeWrite()
	}
	if beforeErr == nil {
		n, err = input.Write(frame)
	}
	if !stop() {
		<-finished
		if restoreDeadline != nil {
			restoreDeadline()
		}
	}
	if beforeErr != nil {
		return beforeErr
	}
	if err == nil && n == len(frame) {
		return nil
	}
	// A partial frame leaves the session unusable. A write interrupted before
	// its first byte can leave a deadline-capable pipe ready for another turn.
	if hooks.failedWrite != nil {
		hooks.failedWrite(n)
	}
	if n != 0 || ctx.Err() == nil {
		_ = input.Close()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return acpSetupFailed
}

func (s *acpSession) read() {
	defer close(s.drained)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	defer s.process.Output.Close()

	s.controlCredit.report = s.creditReport
	s.controlCredit.used = acpReadRoom
	if s.creditReport != nil {
		s.creditReport(acpReadRoom)
	}
	defer s.controlCredit.Release(acpReadRoom)
	reader := bufio.NewReaderSize(s.process.Output, acpReaderSize)
	var err error
	for err == nil {
		err = s.readFrame(ctx, reader)
	}
	s.readErr = err
	s.mu.Lock()
	pending := s.pending
	s.pending = nil
	close(s.done)
	s.mu.Unlock()
	if pending != nil {
		if pending.turn != nil {
			if pending.needsProof() {
				pending.output.discard()
				if pending.onProof != nil {
					reason := acpSetupFailed
					if err == io.EOF {
						reason = acpProcessEnded
					}
					pending.onProof(reason)
				}
			} else {
				_ = pending.output.finish(err)
			}
			close(pending.turn)
		} else if !pending.answered {
			pending.reply <- acpReply{}
		}
	}
}

// acpCleanupLimit allows the guard to complete its own termination proof.
const acpCleanupLimit = guardTermGrace + guardKillLimit + 2*time.Second

func acpIdentifier(id string, limit int) bool {
	return id != "" && len(id) <= limit && !strings.ContainsRune(id, 0)
}

func (s *acpSession) signedIn() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return !s.signedOut
}

// Only structured provider status establishes an eligibility refusal. Adapter prose is diagnostic.
func (r acpReply) eligibilityRefusal() error {
	if r.code == 0 {
		return nil
	}
	switch r.providerStatus {
	case 429:
		return r.failure(acpQuotaExhausted)
	case 403:
		return r.failure(acpAccountBlocked)
	}
	return nil
}

// rolePromptBlocks puts the role instructions before the first prompt of a program, for a harness that
// takes no system prompt. A resumed session and a session whose conversation was compacted get them
// again with the next prompt.
func (s *acpSession) rolePromptBlocks(blocks []map[string]string) []map[string]string {
	if profile := harnessProfileOf(s.harness); profile == nil || !profile.promptRole || s.promptRoleSent.Load() || s.setup.Instructions == "" {
		return blocks
	}
	role := map[string]string{"type": "text", "text": "[Role instructions] " + s.setup.Instructions}
	return slices.Insert(blocks, 0, role)
}
