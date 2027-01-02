package agents

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"connectrpc.com/connect"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/agentactions"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/folders"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/testsource"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
)

// ToolCaller is the caller of LinkService.CallTool that the link offers the runner. It fills the
// run identifier, keeps the call identifier across its tries, and tries again on `unavailable`
// for up to 10 minutes. A tool's own refusal is a reply and not an error.
type ToolCaller interface {
	CallTool(context.Context, *linkv1.CallToolRequest) (*linkv1.CallToolResponse, error)
}

const (
	// toolsSocketName is the runner's socket of the tools, in the runner's private folder.
	toolsSocketName = "tools.sock"
	// toolsFrameLimit bounds one message on the socket. A request of the link is at most 64
	// kibibytes, and its JSON escaping can grow it several times.
	toolsFrameLimit = 1 << 20
	// toolsRelayBudget is how long a call tries to reach the server. The full survival design holds a
	// call through an outage of up to 10 minutes; after it, the tool returns an error to the agent.
	toolsRelayBudget = 10 * time.Minute
	// A browser command applies to the live view. Never replay it minutes later.
	browserToolBudget = 15 * time.Second
	// toolsReplySlack is the time that a reply may take beyond the budget of the link's tries.
	toolsReplySlack = 15 * time.Second
	// toolsRequestLimit bounds the reading of one request on the runner's side.
	toolsRequestLimit = 10 * time.Second
	// toolsConnections bounds the calls that the runner relays at the same time.
	toolsConnections = 64
	// toolsSecretBytes is the size of a start's secret before its hexadecimal encoding.
	toolsSecretBytes = 32
	// toolsTicketLimit bounds redemption by the default start deadline.
	toolsTicketLimit = guardStartupLimit
	// toolsSetBudget is how long a tool server tries to learn its start's set of tools. The
	// harness waits for the list of tools while the session opens.
	toolsSetBudget = 20 * time.Second
)

// Sentences that the agent reads when a call does not reach a result.
var (
	errBrowserLost           = errors.New("The browser action was not confirmed. Check the tab before trying again.")
	errToolsUnreachable      = errors.New("The LGTM Studio runner could not be reached, so the call did not run.")
	errToolsNoAnswer         = errors.New("LGTM Studio's server did not answer the call. Check the current state before repeating an action.")
	errToolsRefused          = errors.New("Studio could not confirm the tool result. Check the current state before repeating an action.")
	errToolScope             = errors.New("This tool is not available to this agent. Check the session's tool list and send any missing capability to the lead.")
	ErrToolFilterBlocked     = errors.New("The runner blocked the request before sending it. Check for sensitive text or an unsupported field. Do not retry the same arguments.")
	ErrToolFilterUnavailable = errors.New("The runner could not refresh its privacy filter. The request was not sent.")
	ErrToolLinkLimit         = errors.New("The runner could not send the request because it exceeds the link limit. Split the request.")
	errToolsTooLarge         = errors.New("The call is larger than the 64-kibibyte limit of LGTM Studio's link, so it did not run.")
	errToolsReplyLarge       = errors.New("The call ran, but its reply is larger than the 64-kibibyte limit of LGTM Studio's link, so it cannot be shown.")
	errToolsEnded            = errors.New("This agent's start has ended, so its tools no longer work.")
	errToolsNoLink           = errors.New("The LGTM Studio runner has no link for tools.")
)

type toolKey [sha256.Size]byte

func keyOfSecret(secret string) toolKey { return sha256.Sum256([]byte(secret)) }

// toolRelay is the runner's socket of the tools and the secrets of the starts that it serves.
type toolRelay struct {
	// mu guards the socket's opening.
	mu       sync.Mutex
	listener net.Listener
	path     string
	slots    chan struct{}

	// Grants and pending tickets are indexed by their hashes. Runner.mu guards both maps.
	grants  map[toolKey]string
	tickets map[toolKey]string
}

// toolSocketRequest is one request of a tool server: a call, or with ToolSet the question which
// set of tools its start offers.
type toolSocketRequest struct {
	Ticket  string          `json:"ticket,omitempty"`
	Secret  string          `json:"secret,omitempty"`
	Call    json.RawMessage `json:"call,omitempty"`
	ToolSet bool            `json:"tool_set,omitempty"`
}

// toolSocketReply returns the credential for a redemption, the tool set, a call reply, or an error.
type toolSocketReply struct {
	Secret         string          `json:"secret,omitempty"`
	Response       json.RawMessage `json:"response,omitempty"`
	ToolSet        string          `json:"tool_set,omitempty"`
	RepositoryChat bool            `json:"repository_chat,omitempty"`
	ImportLead     bool            `json:"import_lead,omitempty"`
	Tools          []string        `json:"tools,omitempty"`
	Error          string          `json:"error,omitempty"`
}

func validToolsSocket(path string) bool {
	return nativeAgentExecution && filepath.IsAbs(path) && filepath.Clean(path) == path && len(path) <= 1024
}

func validToolsSecret(secret string) bool {
	if len(secret) != 2*toolsSecretBytes {
		return false
	}
	_, err := hex.DecodeString(secret)
	return err == nil
}

// grantTools issues a ticket for the MCP server that the start's session receives.
// It opens the runner's socket at the first start with tools. Runner.mu must not be held.
func (r *Runner) grantTools(l *lead) (*acpToolServer, error) {
	path, err := r.openToolSocket()
	if err != nil {
		return nil, acpSetupFailed
	}
	var raw [toolsSecretBytes]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return nil, acpSetupFailed
	}
	ticket := hex.EncodeToString(raw[:])
	command := r.opts.HelperExecutable
	if command == "" {
		if command, err = os.Executable(); err != nil {
			return nil, acpSetupFailed
		}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closing || l.endReason != 0 || l.interrupted {
		return nil, errRunnerStopping
	}
	r.revokeToolsLocked(l)
	if r.tools.tickets == nil {
		r.tools.tickets = make(map[toolKey]string)
	}
	l.toolTicket = keyOfSecret(ticket)
	l.toolTicketUntil = time.Now().Add(toolsTicketLimit)
	r.tools.tickets[l.toolTicket] = l.id
	return &acpToolServer{Command: command, Args: []string{ToolsRole, path}, Ticket: ticket}, nil
}

// revokeToolsLocked retires the credentials for a start. Runner.mu must be held.
func (r *Runner) revokeToolsLocked(l *lead) {
	delete(r.tools.tickets, l.toolTicket)
	delete(r.tools.grants, l.toolKey)
	l.toolTicket, l.toolKey = toolKey{}, toolKey{}
	l.toolTicketUntil = time.Time{}
	l.tools = false
}

// redeemToolTicket consumes a pending ticket and binds a fresh secret to the same start.
// The runner keeps only the secret's hash. The tool server receives the value over the socket.
func (r *Runner) redeemToolTicket(ticket string) (string, error) {
	if !validToolsSecret(ticket) {
		return "", errToolsEnded
	}
	key := keyOfSecret(ticket)
	r.mu.Lock()
	defer r.mu.Unlock()
	start, pending := r.tools.tickets[key]
	l := r.leads[start]
	if !pending || l == nil || l.toolTicket != key {
		return "", errToolsEnded
	}
	delete(r.tools.tickets, key)
	l.toolTicket = toolKey{}
	unexpired := time.Now().Before(l.toolTicketUntil)
	l.toolTicketUntil = time.Time{}
	if !unexpired || l.endReason != 0 || l.interrupted || r.closing {
		return "", errToolsEnded
	}
	var raw [toolsSecretBytes]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", errToolsRefused
	}
	secret := hex.EncodeToString(raw[:])
	l.toolKey, l.tools = keyOfSecret(secret), true
	if r.tools.grants == nil {
		r.tools.grants = make(map[toolKey]string)
	}
	r.tools.grants[l.toolKey] = start
	return secret, nil
}

// openToolSocket listens on the runner's socket once and serves it until the runner stops.
func (r *Runner) openToolSocket() (string, error) {
	if !nativeAgentExecution {
		return "", errIsolationUnavailable
	}
	r.tools.mu.Lock()
	defer r.tools.mu.Unlock()
	if r.tools.listener != nil {
		return r.tools.path, nil
	}
	path := filepath.Join(r.dir, toolsSocketName)
	if r.opts.toolsSocket != "" {
		path = r.opts.toolsSocket
	}
	// A socket of an earlier run of this runner is stale: the state folder has one runner.
	if info, err := os.Lstat(path); err == nil {
		if info.Mode()&os.ModeSocket == 0 {
			return "", errGuardJournal
		}
		if err := os.Remove(path); err != nil {
			return "", err
		}
	}
	listener, err := net.Listen("unix", path)
	if err != nil {
		return "", err
	}
	r.mu.Lock()
	if r.closing {
		r.mu.Unlock()
		_ = listener.Close()
		return "", errRunnerStopping
	}
	r.tools.listener, r.tools.path = listener, path
	r.tools.slots = make(chan struct{}, toolsConnections)
	r.workers.Go(func() { r.serveTools(listener) })
	r.mu.Unlock()
	return path, nil
}

func (r *Runner) serveTools(listener net.Listener) {
	stop := context.AfterFunc(r.ctx, func() { _ = listener.Close() })
	defer stop()
	defer listener.Close()
	var calls sync.WaitGroup
	defer calls.Wait()
	for {
		conn, err := listener.Accept()
		if err != nil {
			if r.ctx.Err() != nil || errors.Is(err, net.ErrClosed) {
				return
			}
			time.Sleep(10 * time.Millisecond)
			continue
		}
		select {
		case r.tools.slots <- struct{}{}:
		default:
			_ = conn.Close()
			continue
		}
		calls.Go(func() {
			defer func() { <-r.tools.slots }()
			r.serveToolCall(conn)
		})
	}
}

// serveToolCall reads one request from a tool server, relays it and writes the reply.
func (r *Runner) serveToolCall(conn net.Conn) {
	defer conn.Close()
	ctx, cancel := context.WithTimeout(r.ctx, toolsRelayBudget+toolsReplySlack)
	defer cancel()
	stop := context.AfterFunc(ctx, func() { _ = conn.SetDeadline(time.Now()) })
	defer stop()
	_ = conn.SetReadDeadline(time.Now().Add(toolsRequestLimit))
	line, err := readBoundedLine(bufio.NewReaderSize(conn, 64<<10), toolsFrameLimit)
	if err != nil && len(line) == 0 {
		return
	}
	_ = conn.SetReadDeadline(time.Time{})
	reply := toolSocketReply{}
	var request toolSocketRequest
	call := &linkv1.CallToolRequest{}
	read := json.Unmarshal(line, &request) == nil
	if read && request.Ticket != "" {
		if request.Secret != "" || len(request.Call) != 0 || request.ToolSet {
			reply.Error = errToolsRefused.Error()
		} else if secret, err := r.redeemToolTicket(request.Ticket); err != nil {
			reply.Error = err.Error()
		} else {
			reply.Secret = secret
		}
	} else if read && request.ToolSet {
		if set, err := r.toolSetOf(request.Secret); err != nil {
			reply.Error = err.Error()
		} else {
			reply.ToolSet = set.toolSet.String()
			reply.RepositoryChat = set.repositoryChat
			reply.ImportLead = set.importLead
			reply.Tools = set.tools
		}
	} else if !read || protojson.Unmarshal(request.Call, call) != nil {
		reply.Error = "The tool call could not be read."
	} else if response, err := r.relayTool(ctx, request.Secret, call); err != nil {
		reply.Error = err.Error()
	} else if data, err := protojson.Marshal(response); err != nil {
		reply.Error = errToolsRefused.Error()
	} else {
		reply.Response = data
	}
	data, err := json.Marshal(reply)
	if err != nil {
		return
	}
	_, _ = conn.Write(append(data, '\n'))
}

// liveToolLeadLocked returns the start of a secret while its tools work. Runner.mu must be held.
func (r *Runner) liveToolLeadLocked(secret string) *lead {
	if !validToolsSecret(secret) {
		return nil
	}
	key := keyOfSecret(secret)
	start, granted := r.tools.grants[key]
	l := r.leads[start]
	if !granted || l == nil || !l.tools || l.toolKey != key || l.endReason != 0 || l.interrupted || r.closing {
		return nil
	}
	return l
}

// toolSetOf returns the set of tools that the start of a secret offers.
func (r *Runner) toolSetOf(secret string) (toolScope, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	l := r.liveToolLeadLocked(secret)
	if l == nil {
		return toolScope{}, errToolsEnded
	}
	return l.toolScope, nil
}

// reportTurnLocked returns the turn in which a call of submit_discovery_report first reached the runner.
// Runner.mu is held.
func (l *lead) reportTurnLocked(call string) uint64 {
	turn, seen := l.reportTurns[call]
	if !seen {
		if l.reportTurns == nil {
			l.reportTurns = make(map[string]uint64)
		}
		turn = l.turn.number
		l.reportTurns[call] = turn
	}
	return turn
}

// relayTool sends one call of a start's tool server to the server. The start, its agent and its
// run come from the secret, never from the call.
func (r *Runner) relayTool(ctx context.Context, secret string, call *linkv1.CallToolRequest) (*linkv1.CallToolResponse, error) {
	r.mu.Lock()
	l := r.liveToolLeadLocked(secret)
	var agent, start, run, folder, closing string
	var turn uint64
	var checkout *folders.Reserved
	var scope toolScope
	if l != nil {
		scope = l.toolScope
		agent, start, run = l.agent, l.id, l.run
		if l.turn != nil {
			closing = l.turn.closing
			if call.GetSubmitDiscoveryReport() != nil {
				turn = l.reportTurnLocked(call.GetCallId())
			}
		}
		if l.checkout != nil {
			folder = l.checkout.Path
			checkout = l.checkout
		}
	}
	r.mu.Unlock()
	if l == nil {
		return nil, errToolsEnded
	}
	// Refuse unlisted calls before performing local work such as packing and
	// sending a checkout for run_tests. The server checks the assignment too.
	if call.GetArchitecture() == nil && scope.toolSet != linkv1.AgentToolSet_AGENT_TOOL_SET_ARCHITECTURE {
		msg := call.ProtoReflect()
		field := msg.WhichOneof(msg.Descriptor().Oneofs().ByName("tool"))
		if field == nil {
			return nil, errToolScope
		}
		name := string(field.Name())
		if tool := agentactions.UIListTool(call.GetOpenpencil()); tool != "" {
			name = tool
		}
		if !slices.Contains(scope.names(), name) {
			return nil, errToolScope
		}
	}
	// The dedicated Architecture agent reaches its own tools and no other, and no other start
	// reaches them (decision of 2026-12-15). The server checks the same at its route.
	// A start with map tools sends only the lookups of the tools that it offers, because a profile can
	// have one of the three (2026-12-24).
	architecture := scope.toolSet == linkv1.AgentToolSet_AGENT_TOOL_SET_ARCHITECTURE
	mapTool := mapToolOf(call.GetArchitecture())
	mapLookup := !architecture && mapTool != "" && slices.Contains(scope.names(), mapTool)
	if architecture != (call.GetArchitecture() != nil) && !mapLookup {
		return nil, errToolsRefused
	}
	if r.opts.Tools == nil {
		return nil, errToolsNoLink
	}
	request := &linkv1.CallToolRequest{AgentId: agent, StartId: start, RunId: run, CallId: call.GetCallId()}
	switch tool := call.GetTool().(type) {
	case *linkv1.CallToolRequest_StartWorker:
		request.Tool = tool
	case *linkv1.CallToolRequest_ReturnResult, *linkv1.CallToolRequest_DecideStep:
		request.Tool = tool
	case *linkv1.CallToolRequest_SubmitDiscoveryReport:
		request.Tool, request.Turn = tool, turn
	case *linkv1.CallToolRequest_MessageWorker:
		request.Tool = tool
	case *linkv1.CallToolRequest_BrowserTab:
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, browserBudget(call))
		defer cancel()
		request.Tool = tool
	case *linkv1.CallToolRequest_ReadWorker, *linkv1.CallToolRequest_ReadPromotedChat:
		request.Tool = tool
	case *linkv1.CallToolRequest_StopWorker:
		request.Tool = tool
	case *linkv1.CallToolRequest_ListWorkers:
		request.Tool = tool
	case *linkv1.CallToolRequest_AnswerWorker:
		// A lead answers a request of its worker (issue 1904). The server checks the lead and its level.
		request.Tool = tool
	case *linkv1.CallToolRequest_PlanSprint, *linkv1.CallToolRequest_UpdateSprint, *linkv1.CallToolRequest_MoveSprint,
		*linkv1.CallToolRequest_AddTasks, *linkv1.CallToolRequest_UpdateTask, *linkv1.CallToolRequest_AssignTask,
		*linkv1.CallToolRequest_ListTasks, *linkv1.CallToolRequest_ReadTask, *linkv1.CallToolRequest_ClaimTask,
		*linkv1.CallToolRequest_Post, *linkv1.CallToolRequest_ReadPosts,
		*linkv1.CallToolRequest_WriteEndResult, *linkv1.CallToolRequest_MoveProject,
		*linkv1.CallToolRequest_StartReviewRound, *linkv1.CallToolRequest_CloseReviewRound,
		*linkv1.CallToolRequest_WaitForWork, *linkv1.CallToolRequest_PauseTeam:
		// The tools of the board. The server refuses a tool of another set than the start's.
		request.Tool = call.GetTool()
	case *linkv1.CallToolRequest_StartProject:
		// Agent starts run in a server transaction. Check the caller's own
		// checkout here, before the request can create a lead.
		if checkout != nil && checkout.Unborn && !folders.EmptyCheckout(folder) && checkout.FirstCommitAtRelease(ctx) == nil {
			return toolsRefusal(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_OTHER, errUncommittedBase), nil
		}
		request.Tool = tool
	case *linkv1.CallToolRequest_ListProjects, *linkv1.CallToolRequest_ReadProject,
		*linkv1.CallToolRequest_MessageProject, *linkv1.CallToolRequest_StopProject, *linkv1.CallToolRequest_MergeProject,
		*linkv1.CallToolRequest_ArchiveProject, *linkv1.CallToolRequest_RestoreProject, *linkv1.CallToolRequest_DeleteProject,
		*linkv1.CallToolRequest_ListPlan, *linkv1.CallToolRequest_SetPlanGoal,
		*linkv1.CallToolRequest_RemovePlanGoal, *linkv1.CallToolRequest_ProposeStarter, *linkv1.CallToolRequest_ProposePromotion, *linkv1.CallToolRequest_SetReadUp:
		// The server verifies the repository and, for the chat tools, the caller's own chat.
		request.Tool = call.GetTool()
	case *linkv1.CallToolRequest_FinishTask:
		// The runner names the tree of the finish's commit, for the gate of rule 57 of the testing
		// runner. A commit that the checkout does not hold has no tree, and the server decides.
		finish := proto.CloneOf(tool.FinishTask)
		if err := observeFinish(ctx, folder, scope, finish); err != nil {
			return toolsRefusal(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_OTHER, err), nil
		}
		request.Tool = &linkv1.CallToolRequest_FinishTask{FinishTask: finish}
	case *linkv1.CallToolRequest_RunTests:
		// The runner packs the source of the agent's checkout before the call leaves, by rules 15
		// to 19 of the testing runner. The agent's turn waits for the call, so no edit lands
		// between the call and the snapshot.
		tests := proto.CloneOf(tool.RunTests)
		if tests.GetScope() == linkv1.TestScope_TEST_SCOPE_UNSPECIFIED {
			tests.Scope = linkv1.TestScope_TEST_SCOPE_CHANGED
		}
		// A keeper has no link of its own. It passes the call on without a source, and its runner
		// packs the source before the call leaves the machine (answerKeeperTool).
		tests.Source = nil
		tests.SourcePreparationFailure = ""
		if _, linked := r.opts.Tools.(testsource.Sender); linked {
			if err := r.prepareTestSource(ctx, folder, agent, start, scope, tests); err != nil {
				return nil, err
			}
		}
		request.Tool = &linkv1.CallToolRequest_RunTests{RunTests: tests}
	case *linkv1.CallToolRequest_FinishImport, *linkv1.CallToolRequest_ReadImportExtras, *linkv1.CallToolRequest_RepairCheckout, *linkv1.CallToolRequest_StartImportPreview, *linkv1.CallToolRequest_DeferImportBaseline, *linkv1.CallToolRequest_ReadTestRun, *linkv1.CallToolRequest_RunAction, *linkv1.CallToolRequest_ReadActionRun:
		request.Tool = call.GetTool()
	case *linkv1.CallToolRequest_RecordUiInventory, *linkv1.CallToolRequest_DecideUiRegion, *linkv1.CallToolRequest_AddUiFlow,
		*linkv1.CallToolRequest_SubmitImportReview, *linkv1.CallToolRequest_ReadDesignRecord, *linkv1.CallToolRequest_RecordMocks, *linkv1.CallToolRequest_RecordDesign, *linkv1.CallToolRequest_ReplyOnMockup,
		*linkv1.CallToolRequest_Openpencil:
		request.Tool = call.GetTool()
	case *linkv1.CallToolRequest_SubmitSessionReport:
		// The report answers the request of the turn that calls. A call that reaches the server late
		// therefore never answers for other work.
		request.Tool, request.ClosingRequestId = tool, closing
	case *linkv1.CallToolRequest_SaveHandoff:
		request.Tool = tool
	case *linkv1.CallToolRequest_AskOwner:
		// The server checks whether this agent may ask the owner.
		ask := proto.CloneOf(tool.AskOwner)
		observeReviewAsk(ctx, folder, ask)
		request.Tool = &linkv1.CallToolRequest_AskOwner{AskOwner: ask}
	case *linkv1.CallToolRequest_RequestPersonalFile:
		// The server asks the owner; the runner copies the file after "Allow once" (sprint J).
		request.Tool = tool
	case *linkv1.CallToolRequest_Architecture:
		// The server answers from the scan and the graph. For source lines it returns a grant, and
		// the runner reads them after the answer (architectureSourceResult).
		if tool.Architecture.GetAction() == nil {
			return nil, errToolsRefused
		}
		request.Tool = tool
	default:
		return nil, errToolsRefused
	}
	ctx, cancel := context.WithTimeout(ctx, toolsRelayBudget)
	defer cancel()
	response, err := r.opts.Tools.CallTool(ctx, request)
	switch {
	case err == nil && response.GetRepairCheckout().GetAssignment() != nil:
		return r.repairToolResult(ctx, request, response), nil
	case err == nil && response.GetResult() != nil && request.GetRequestPersonalFile() != nil:
		return r.personalFileCopy(folder, agent, request.GetCallId(), request.GetRequestPersonalFile().GetPath(), response)
	case err == nil && response.GetResult() != nil:
		return r.architectureSourceResult(ctx, architecture, request, response), nil
	case request.GetBrowserTab() != nil:
		return nil, errBrowserLost
	case err == nil:
		return nil, errToolsRefused
	case ctx.Err() != nil:
		return nil, errToolsNoAnswer
	default:
		return nil, toolRelayError(err)
	}
}

var errFinishCheckout = errors.New("The runner could not read your checkout. Finish the task again. If it is refused again, finish it as blocked and say why.")

// Observe the worktree even if the agent left out both optional fields.
// A keeper without Git forwards the request to the runner for this check.
func observeFinish(ctx context.Context, folder string, scope toolScope, finish *linkv1.FinishTaskRequest) error {
	finish.BaseCommit = testsource.MergeBase(ctx, folder, finish.GetCommit(), scope.testBaseBranch, testsource.Options{Git: findWorktreeGit()})
	finish.TreeId = finishTree(ctx, folder, finish.GetCommit())
	finish.HeadCommit, finish.UncommittedChanges = finishHead(ctx, folder)
	if folder == "" || finish.GetOutcome() != linkv1.TaskOutcome_TASK_OUTCOME_COMPLETE ||
		finish.GetCommit() != "" || len(finish.FilesChanged) > 0 || finish.GetVerdict() == linkv1.ReviewVerdict_REVIEW_VERDICT_CHANGES {
		return nil
	}
	if git := findWorktreeGit(); git != "" {
		files, err := testsource.UnreportedChanges(ctx, folder, scope.worktreeStartPoint, testsource.Options{Git: git, BaseBranch: scope.testBaseBranch})
		if err != nil {
			return errFinishCheckout
		}
		finish.FilesChanged = files
	}
	return nil
}

// observeReviewAsk names the head of the lead's checkout in its question for a reviewer of the
// author's vendor. Uncommitted changes do not matter: the reviewer of a round never sees them.
func observeReviewAsk(ctx context.Context, folder string, ask *linkv1.AskOwnerRequest) {
	ask.HeadCommit = nil
	git := findWorktreeGit()
	if !ask.GetSameVendorReview() || folder == "" || git == "" {
		return
	}
	if head, err := worktreeGitOutput(ctx, git, folder, "rev-parse", "--verify", "--quiet", "HEAD^{commit}"); err == nil && fullCommitName(head) {
		ask.HeadCommit = &head
	}
}

// finishHead returns the commit at the head of the worker's checkout, and whether the checkout holds
// uncommitted changes. The commit is nil with such changes, because it does not contain the work, and
// when the checkout cannot be read. A review of a task that names no commit reads exactly this one.
func finishHead(ctx context.Context, folder string) (commit *string, uncommitted bool) {
	git := findWorktreeGit()
	if folder == "" || git == "" {
		return nil, false
	}
	status, err := finishStatus(ctx, git, folder)
	if err != nil || status != "" {
		return nil, err == nil
	}
	head, err := worktreeGitOutput(ctx, git, folder, "rev-parse", "--verify", "--quiet", "HEAD^{commit}")
	if err != nil || !fullCommitName(head) {
		return nil, false
	}
	return &head, false
}

// finishStatus lists the staged, unstaged and new files of a checkout. It is empty for a clean one.
func finishStatus(ctx context.Context, git, folder string) (string, error) {
	return worktreeGitOutput(ctx, git, folder, "status", "--porcelain=v1", "--untracked-files=normal", "--ignore-submodules=none")
}

// finishTree returns the tree of a finish's commit, which the server's gate looks up among the
// passing test runs (rule 57 of the testing runner). The runner names a tree only when the commit
// is the head of the worker's checkout, so that a task finishes with the tested head of its branch
// and not with an older commit whose tree once passed (issue 1173). Without a tree the server
// refuses the finish of a sprint with tests.
func finishTree(ctx context.Context, folder, commit string) *string {
	git := findWorktreeGit()
	if commit == "" || folder == "" || git == "" {
		return nil
	}
	head, err := worktreeGitOutput(ctx, git, folder, "rev-parse", "--verify", "--quiet", "HEAD^{commit}")
	if err != nil || head != commit {
		return nil
	}
	// A tested commit ceases to describe the checkout after even an unstaged
	// edit. Include new files as well as staged and tracked changes.
	status, err := finishStatus(ctx, git, folder)
	if err != nil || status != "" {
		return nil
	}
	tree, err := testsource.TreeOf(ctx, folder, commit, testsource.Options{Git: git})
	if err != nil {
		return nil
	}
	return &tree
}

// testSourceFolder names the runner's folder of packed sources. A source lives there only while
// its call sends it.
const testSourceFolder = "test-sources"

// A failed snapshot never grants execution. Relay only a fixed reason for a
// pinned import request so the server can record the attempt before returning.
func (r *Runner) prepareTestSource(ctx context.Context, folder, agent, start string, scope toolScope, tests *linkv1.RunTestsRequest) error {
	source, err := r.packTestSource(ctx, folder, agent, start, tests.GetCommit(), scope.testBaseBranch)
	return attachTestSource(ctx, tests, scope.importLead, source, err)
}

func attachTestSource(ctx context.Context, tests *linkv1.RunTestsRequest, importing bool, source *linkv1.TestSource, err error) error {
	tests.Source, tests.SourcePreparationFailure = source, ""
	if err == nil || !importing || tests.GetCommit() == "" || tests.Scope != linkv1.TestScope_TEST_SCOPE_ALL || ctx.Err() != nil {
		return err
	}
	switch {
	case errors.Is(err, testsource.ErrTooLarge):
		tests.SourcePreparationFailure = "too_large"
	case errors.Is(err, testsource.ErrNotStored):
		tests.SourcePreparationFailure = "upload_failed"
	default:
		tests.SourcePreparationFailure = "unreadable"
	}
	return nil
}

// packTestSource snapshots the agent's checkout, or the named commit of it, makes sure that the
// server holds the source, and returns the source of the call. An error is the sentence that the
// agent reads, and no run is made.
func (r *Runner) packTestSource(ctx context.Context, folder, agent, start, commit, target string) (*linkv1.TestSource, error) {
	sender, ok := r.opts.Tools.(testsource.Sender)
	if !ok {
		return nil, errToolsNoLink
	}
	if folder == "" {
		return nil, testsource.ErrNotRepository
	}
	scratch := filepath.Join(r.dir, testSourceFolder)
	if err := os.MkdirAll(scratch, 0o700); err != nil {
		return nil, testsource.ErrUnreadable
	}
	source, err := testsource.Snapshot(ctx, folder, commit, testsource.Options{TempDir: scratch, BaseBranch: target})
	if err != nil {
		if ctx.Err() != nil {
			return nil, errToolsNoAnswer
		}
		return nil, err
	}
	defer source.Remove()
	owner := testsource.AgentOwner(&linkv1.AgentStartRef{AgentId: agent, StartId: start})
	if err := testsource.Upload(ctx, sender, source, owner); err != nil {
		if ctx.Err() != nil {
			return nil, errToolsNoAnswer
		}
		return nil, testsource.ErrNotStored
	}
	return source.Message(), nil
}

// Only fixed, public messages cross into the harness. A transport error can carry private data.
func toolRelayError(err error) error {
	for _, reason := range []error{ErrToolFilterBlocked, ErrToolFilterUnavailable, ErrToolLinkLimit, errToolsNoLink, errToolsEnded, errToolScope} {
		if errors.Is(err, reason) {
			return reason
		}
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return errToolsNoAnswer
	}
	switch connect.CodeOf(err) {
	case connect.CodeUnavailable, connect.CodeDeadlineExceeded:
		return errToolsNoAnswer
	case connect.CodeFailedPrecondition:
		return errors.New("Studio could not apply this call to the current session or resource. Check the active start and refresh its state.")
	case connect.CodeInvalidArgument:
		return errors.New("Studio rejected the tool arguments. Check the current schema and required fields.")
	case connect.CodeResourceExhausted:
		return errors.New("The tool exceeded a server limit. Check whether the action ran and request a smaller result.")
	case connect.CodePermissionDenied:
		return errors.New("Studio denied this machine or agent access to the requested operation.")
	case connect.CodeNotFound:
		return errors.New("The requested Studio record was not found. Refresh the relevant list before retrying.")
	case connect.CodeInternal:
		return errors.New("Studio could not finish the tool handler. Check the resulting state and report the failed tool to the lead.")
	case connect.CodeUnimplemented:
		return errors.New("This server does not support the requested tool. Check the server and runner versions.")
	case connect.CodeAlreadyExists:
		return errors.New("The call conflicts with an existing record. Read the current state before retrying.")
	}
	return errToolsRefused
}

// toolsRefusal is a refusal of the runner in the shape of the server's refusal, so that the agent
// reads its sentence on every path of a call.
func toolsRefusal(kind linkv1.ToolRefusalKind, sentence error) *linkv1.CallToolResponse {
	return &linkv1.CallToolResponse{Result: &linkv1.CallToolResponse_Refusal{Refusal: &linkv1.ToolRefusal{
		Kind: kind, Sentence: sentence.Error(),
	}}}
}

// toolCallBegan returns the time in a call identifier of version 7, which the tool server makes
// when the call begins and every try keeps. It reports false for an identifier of another shape.
func toolCallBegan(id string) (time.Time, bool) {
	if len(id) != 36 || id[8] != '-' || id[13] != '-' || id[18] != '-' || id[23] != '-' {
		return time.Time{}, false
	}
	raw, err := hex.DecodeString(id[:8] + id[9:13] + id[14:18] + id[19:23] + id[24:])
	if err != nil || len(raw) != 16 || raw[6]>>4 != 7 {
		return time.Time{}, false
	}
	millis := int64(binary.BigEndian.Uint64(append([]byte{0, 0}, raw[:6]...)))
	return time.UnixMilli(millis), true
}

// dialToolRelay sends one call to the runner and waits for its reply. A connection that fails
// before the reply is tried again with the same call identifier until the budget ends, so that a
// repeated call that already reached the server returns its first reply.
func dialToolRelay(ctx context.Context, socket, secret string, call *linkv1.CallToolRequest) (*linkv1.CallToolResponse, error) {
	encoded, err := protojson.Marshal(call)
	if err != nil {
		return nil, errToolsRefused
	}
	frame, err := json.Marshal(toolSocketRequest{Secret: secret, Call: encoded})
	if err != nil {
		return nil, errToolsRefused
	}
	frame = append(frame, '\n')
	deadline := time.Now().Add(toolsRelayBudget)
	delay := 100 * time.Millisecond
	for {
		reply, sent, err := toolRelayOnce(ctx, socket, frame)
		if err == nil {
			if reply.Error != "" {
				return nil, errors.New(reply.Error)
			}
			response := &linkv1.CallToolResponse{}
			if protojson.Unmarshal(reply.Response, response) != nil || response.GetResult() == nil {
				return nil, errToolsRefused
			}
			return response, nil
		}
		if call.GetBrowserTab() != nil {
			return nil, errBrowserLost
		}
		if ctx.Err() != nil || time.Now().Add(delay).After(deadline) {
			if sent {
				return nil, errToolsNoAnswer
			}
			return nil, errToolsUnreachable
		}
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, errToolsUnreachable
		case <-timer.C:
		}
		delay = min(2*delay, 2*time.Second)
	}
}

// dialToolSet asks the runner which set of tools the start of secret offers. A connection that
// fails is tried again until toolsSetBudget ends.
func dialToolSet(ctx context.Context, socket, secret string) (toolScope, error) {
	frame, err := json.Marshal(toolSocketRequest{Secret: secret, ToolSet: true})
	if err != nil {
		return toolScope{}, errToolsRefused
	}
	frame = append(frame, '\n')
	ctx, cancel := context.WithTimeout(ctx, toolsSetBudget)
	defer cancel()
	delay := 100 * time.Millisecond
	for {
		reply, _, err := toolRelayOnce(ctx, socket, frame)
		if err == nil {
			if reply.Error != "" {
				return toolScope{}, errors.New(reply.Error)
			}
			set, known := linkv1.AgentToolSet_value[reply.ToolSet]
			if !known {
				return toolScope{}, errToolsRefused
			}
			return toolScope{toolSet: linkv1.AgentToolSet(set), tools: reply.Tools, repositoryChat: reply.RepositoryChat, importLead: reply.ImportLead}, nil
		}
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return toolScope{}, errToolsUnreachable
		case <-timer.C:
		}
		delay = min(2*delay, 2*time.Second)
	}
}

// dialToolTicket redeems once. A failed reply may follow successful redemption.
func dialToolTicket(ctx context.Context, socket, ticket string) (string, error) {
	frame, err := json.Marshal(toolSocketRequest{Ticket: ticket})
	if err != nil {
		return "", errToolsRefused
	}
	ctx, cancel := context.WithTimeout(ctx, toolsRequestLimit)
	defer cancel()
	reply, _, err := toolRelayOnce(ctx, socket, append(frame, '\n'))
	if err != nil {
		return "", errToolsUnreachable
	}
	if reply.Error != "" || !validToolsSecret(reply.Secret) {
		return "", errToolsEnded
	}
	return reply.Secret, nil
}

// toolRelayOnce makes one connection. sent says that the request was written.
func toolRelayOnce(ctx context.Context, socket string, frame []byte) (toolSocketReply, bool, error) {
	var dialer net.Dialer
	dialCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	conn, err := dialer.DialContext(dialCtx, "unix", socket)
	cancel()
	if err != nil {
		return toolSocketReply{}, false, err
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { _ = conn.SetDeadline(time.Now()) })
	defer stop()
	_ = conn.SetDeadline(time.Now().Add(toolsRelayBudget + toolsReplySlack))
	if _, err := conn.Write(frame); err != nil {
		return toolSocketReply{}, false, err
	}
	line, err := readBoundedLine(bufio.NewReaderSize(conn, 64<<10), toolsFrameLimit)
	if len(line) == 0 {
		if err == nil {
			err = errToolsRefused
		}
		return toolSocketReply{}, true, err
	}
	var reply toolSocketReply
	if json.Unmarshal(line, &reply) != nil {
		return toolSocketReply{}, true, fmt.Errorf("runner: the runner's reply could not be read")
	}
	return reply, true, nil
}

// newToolCallID returns a version 7 UUID for one call. Every try of the call keeps it.
func newToolCallID() string {
	var id [16]byte
	millis := uint64(time.Now().UnixMilli())
	binary.BigEndian.PutUint32(id[:4], uint32(millis>>16))
	binary.BigEndian.PutUint16(id[4:6], uint16(millis))
	_, _ = rand.Read(id[6:])
	id[6] = 0x70 | id[6]&0x0f
	id[8] = 0x80 | id[8]&0x3f
	return fmt.Sprintf("%x-%x-%x-%x-%x", id[:4], id[4:6], id[6:8], id[8:10], id[10:])
}

// A native access dialog may require the owner to read a site and decide.
// Other actions retain their short, non-retrying timeout.
func browserBudget(call *linkv1.CallToolRequest) time.Duration {
	switch call.GetBrowserTab().GetAction() {
	case "open", "click", "fill", "navigate":
		return 90 * time.Second
	default:
		return browserToolBudget
	}
}
