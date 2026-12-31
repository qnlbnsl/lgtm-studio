package teams

import (
	"bytes"
	"cmp"
	"context"

	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/qnlbnsl/lgtm-studio/src/contracts/agentactions"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/actions"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/board"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machinecalls"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/modelpolicy"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/reviews"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/testruns"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/titles"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
)

// lastAnswerLimit is the most bytes of a worker's last answer that read_worker returns, and the most bytes of an explorer's
// report, so that its lead reads it whole.
const lastAnswerLimit = 16 << 10

var (
	errCallReused       = errors.New("The call identifier was used for another request.")
	errStartsNotReady   = errors.New("The machine cannot start an agent at this moment.")
	errUnknownToolReply = errors.New("The stored reply of the call could not be read.")
)

// CallTool answers one tool call of an agent in Link's write, which holds the machine's lock.
// A call identifier that has a receipt returns the stored reply and acts once; the same identifier
// with another request gets already_exists. A rule that the agent broke is a refusal in the reply,
// which is stored as the call's receipt like any other reply.
func (p *Part) CallTool(ctx context.Context, tx *store.Tx, machineID string, req *linkv1.CallToolRequest) (*linkv1.CallToolResponse, error) {
	// The current assignment of the caller decides every call before any tool reads its caller. A
	// refused caller still gets the stored reply to a call that was answered before, which is one of
	// the exceptions that Assignment.Acts lists.
	refused := workflow.Authorize(ctx, tx, req)
	var own *workflow.Refusal
	if refused != nil && !errors.As(refused, &own) {
		return nil, refused
	}
	// The dedicated Architecture agent reaches the Architecture tools and no other tool, and no
	// other agent reaches them (decision of 2026-12-15).
	if refused == nil {
		if refusal, err := p.architectureRule(ctx, tx, machineID, req); refusal != nil || err != nil {
			return refusal, err
		}
	}
	// Keep logs and conversation text out of receipts. Check the caller on each read.
	// Preserve the normal call receipt for submissions. Result and detail
	// reads see fresh progress and leave no copies of browser crops.
	listRead := false
	if op := req.GetOpenpencil(); agentactions.UIListTool(op) != "" {
		args, ok := agentactions.ParseUIList(op)
		listRead = ok && args.States == nil && !args.Cancel
	}
	if listRead || req.GetCheckUiItem() != nil || req.GetReadImportExtras() != nil || req.GetRepairCheckout() != nil || req.GetReadDesignRecord() != nil || req.GetReadActionRun() != nil || req.GetReadPromotedChat() != nil || req.GetReadWorker() != nil {
		if refused != nil {
			return workflowReply(refused)
		}
		return p.call(ctx, tx, machineID, req)
	}
	// A lookup and a source read of the Architecture agent change nothing, and their text may hold
	// file names and source lines. They are answered on each call and leave no receipt. A plan
	// and an answer are written once, so they keep the receipt below.
	if tool := req.GetArchitecture(); tool != nil && tool.GetSubmitPlan() == nil && tool.GetAnswer() == nil {
		if refused != nil {
			return workflowReply(refused)
		}
		return p.call(ctx, tx, machineID, req)
	}
	hash, err := link.ToolRequestHash(req)
	if err != nil {
		return nil, err
	}
	var storedHash, storedReply []byte
	err = tx.QueryRow(ctx, `
SELECT request_sha256, reply FROM tool_call_receipts
WHERE agent_id = $1 AND start_id = $2 AND call_id = $3`,
		req.GetAgentId(), req.GetStartId(), req.GetCallId()).Scan(&storedHash, &storedReply)
	switch {
	case err == nil:
		if !bytes.Equal(storedHash, hash) {
			return nil, connect.NewError(connect.CodeAlreadyExists, errCallReused)
		}
		grant := req.GetStartWorker().GetUserModelGrantId()
		if checker, ok := p.workers.(interface {
			CheckModelGrantAuthority(context.Context, *store.Tx, string) error
		}); ok && grant != "" {
			if err := checker.CheckModelGrantAuthority(ctx, tx, grant); err != nil {
				if modelpolicy.Refusal(err) {
					return nil, connect.NewError(connect.CodePermissionDenied, err)
				}
				return nil, err
			}
		}
		reply := &linkv1.CallToolResponse{}
		if err := proto.Unmarshal(storedReply, reply); err != nil || reply.GetResult() == nil {
			return nil, connect.NewError(connect.CodeInternal, errUnknownToolReply)
		}
		return reply, nil
	case !errors.Is(err, pgx.ErrNoRows):
		return nil, err
	}
	if refused != nil {
		return workflowReply(refused)
	}

	reply, err := p.call(ctx, tx, machineID, req)
	if start := req.GetStartWorker(); err == nil && start.GetDiscoveryPart() != "" {
		err = discoveryWaits(ctx, tx, req.GetAgentId(), start, cmp.Or(reply.GetRefusal().GetSentence(), reply.GetStartWorker().GetQueuedReason()))
	}
	if errors.Is(err, link.ErrAgentStartsNotReady) {
		// The start gate opens again shortly, and the runner tries the call again.
		return nil, connect.NewError(connect.CodeUnavailable, errStartsNotReady)
	}
	if err != nil {
		return nil, err
	}
	// Deferred work has no final answer to record yet.
	if reply.GetResult() == nil {
		return reply, nil
	}
	return reply, link.SaveToolReceipt(ctx, tx, req, hash, reply)
}

// workflowReply turns a refusal of the Workflow part into the reply of the call.
func workflowReply(err error) (*linkv1.CallToolResponse, error) {
	var refusal *workflow.Refusal
	if !errors.As(err, &refusal) {
		return nil, err
	}
	return &linkv1.CallToolResponse{Result: &linkv1.CallToolResponse_Refusal{Refusal: &linkv1.ToolRefusal{Kind: refusal.Kind, Sentence: refusal.Sentence}}}, nil
}

// closeImportReport refuses to end an import whose lesson is unresolved. The refusal also undoes the
// end of the import, because both are in one savepoint.
func (p *Part) closeImportReport(ctx context.Context, tx *store.Tx, req *linkv1.CallToolRequest) error {
	if p.CloseImportReport == nil {
		return nil
	}
	sentence, err := p.CloseImportReport(ctx, tx, req)
	if err != nil || sentence == "" {
		return err
	}
	return &agents.WorkerRefusal{Kind: linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST, Sentence: sentence}
}

// call runs the tool. A *agents.WorkerRefusal becomes the reply's refusal. A start that finds no
// place waits in the queue.
func (p *Part) call(ctx context.Context, tx *store.Tx, machineID string, req *linkv1.CallToolRequest) (*linkv1.CallToolResponse, error) {
	var reply *linkv1.CallToolResponse
	err := tx.Savepoint(ctx, func(child *store.Tx) error {
		var err error
		if reply, err = p.run(ctx, child, machineID, req); err != nil {
			return err
		}
		if reply.GetResult() == nil || reply.GetRefusal() != nil {
			return nil
		}
		if worker, task := assignment(req, reply); worker != "" && p.Assigned != nil {
			if err := p.Assigned(ctx, child, worker, task); err != nil {
				return err
			}
		}
		if p.ChangedBoard != nil && changesBoard(req) {
			return p.ChangedBoard(ctx, child, req.GetAgentId())
		}
		return nil
	})
	var full *agents.NoPlace
	if errors.As(err, &full) {
		return p.queueStart(ctx, tx, machineID, req, full)
	}
	var own *workflow.Refusal
	if errors.As(err, &own) {
		return workflowReply(err)
	}
	if modelpolicy.Refusal(err) {
		sentence := err.Error()
		if req.GetAssignTask() != nil && errors.Is(err, modelpolicy.ErrAssignment) {
			sentence = "The worker's assignment could not be verified. Check read_task and read_worker."
			worker, err := board.ReadAgent(ctx, tx, req.GetAssignTask().GetWorkerId())
			if err != nil {
				return nil, err
			}
			if worker.Role == "builder" {
				commit, _, err := lastCommit(ctx, tx, req.GetAssignTask().GetTaskId())
				if err != nil {
					return nil, err
				}
				// Only a commit that start_worker uses is promised.
				from := " A new builder may take over without asking the owner. Its new branch starts from the source checkout on the selected machine."
				if commit != "" {
					from = " A new builder may take over from the last commit " + commit + " without asking the owner."
				}
				sentence += from + " Uncommitted changes of the old builder do not reach it. If the idle builder still holds this task, call stop_worker and wait for it to release the checkout. Call start_worker with the same task_id and omit branch and in_lead_checkout to get a new branch."
			}
		}
		return &linkv1.CallToolResponse{Result: &linkv1.CallToolResponse_Refusal{Refusal: &linkv1.ToolRefusal{Kind: linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST, Sentence: sentence}}}, nil
	}
	var refusal *agents.WorkerRefusal
	if errors.As(err, &refusal) {
		// The savepoint of the refused call is undone, so the open request keeps the refusal here.
		if req.GetSubmitSessionReport() != nil && p.ReportRefused != nil {
			if err := p.ReportRefused(ctx, tx, req.GetClosingRequestId()); err != nil {
				return nil, err
			}
		}
		sentence := refusal.Sentence
		if refusal.MachineID != "" && p.AwaitPlace != nil {
			if err := p.AwaitPlace(ctx, tx, refusal, req.GetAgentId()); err != nil {
				return nil, err
			}
			sentence += " A message tells you when a place there is free."
		}
		return &linkv1.CallToolResponse{Result: &linkv1.CallToolResponse_Refusal{Refusal: &linkv1.ToolRefusal{
			Kind: refusal.Kind, Sentence: sentence,
		}}}, nil
	}
	if errors.Is(err, board.ErrTaskPaused) {
		return nil, connect.NewError(connect.CodeUnavailable, projects.ErrPaused)
	}
	var boardRefusal *board.Refusal
	if errors.As(err, &boardRefusal) {
		return &linkv1.CallToolResponse{Result: &linkv1.CallToolResponse_Refusal{Refusal: &linkv1.ToolRefusal{
			Kind: boardRefusal.Kind, Sentence: boardRefusal.Sentence, PreviewFailure: boardRefusal.PreviewFailure,
		}}}, nil
	}
	var testsRefusal *testruns.Refusal
	if errors.As(err, &testsRefusal) {
		return &linkv1.CallToolResponse{Result: &linkv1.CallToolResponse_Refusal{Refusal: &linkv1.ToolRefusal{
			Kind: testsRefusal.Kind, Sentence: testsRefusal.Sentence,
		}}}, nil
	}
	// The Architecture agent starts and messages no agent, so its replies carry no assignment.
	if err == nil && reply != nil && req.GetReadPromotedChat() == nil && req.GetArchitecture() == nil && p.work() != nil {
		ids := []string{req.AgentId}
		var parent *string
		// A chat shares a checkout with its parent but has no authority to
		// continue the parent's assignment.
		if e := tx.QueryRow(ctx, `SELECT CASE WHEN role NOT IN ('repository_chat', 'project_chat', 'global_chat')
    THEN started_by_agent_id END FROM agents WHERE id=$1`, req.AgentId).Scan(&parent); e != nil {
			return nil, e
		}
		if parent != nil {
			ids = append(ids, *parent)
		}
		if r := req.GetReadProject(); r != nil {
			var lead string
			if e := tx.QueryRow(ctx, "SELECT lead_agent_id FROM projects WHERE id=$1", r.ProjectId).Scan(&lead); e != nil {
				return nil, e
			}
			ids = append(ids, lead)
		}
		if r := reply.GetStartWorker(); r != nil {
			ids = append(ids, r.WorkerId)
		}
		if r := req.GetReadWorker(); r != nil {
			ids = append(ids, r.WorkerId)
		}
		if r := req.GetAssignTask(); r != nil {
			ids = append(ids, r.WorkerId)
		}
		for _, id := range ids {
			binding, e := p.work().AssignmentBinding(ctx, tx, id)
			if e != nil && !errors.Is(e, modelpolicy.ErrAssignment) {
				return nil, e
			}
			if binding != nil {
				reply.ModelBindings = append(reply.ModelBindings, binding)
			}
		}
	}
	return reply, err
}

func (p *Part) run(ctx context.Context, tx *store.Tx, machineID string, req *linkv1.CallToolRequest) (*linkv1.CallToolResponse, error) {
	leadID := req.GetAgentId()
	// A stop command can be in flight when another call reaches the server. The agent keeps the
	// replies of its earlier calls, because receipt replay runs first, and does nothing new.
	if p.Stopping != nil {
		stopping, err := p.Stopping(ctx, tx, machineID, leadID, req.GetStartId())
		if err != nil {
			return nil, err
		}
		if stopping {
			// A worker request can cross the pause stop on the wire. Queue it
			// under the same workflow authority as a request for a full place.
			if p.workflows != nil && (req.GetStartWorker() != nil || req.GetClaimTask() != nil || req.GetAssignTask() != nil) {
				if paused, err := agents.PauseStopping(ctx, tx, machineID, leadID, req.GetStartId()); err != nil {
					return nil, err
				} else if paused {
					// Transient errors leave no refusal receipt for a retry.
					if req.GetStartWorker() == nil {
						return nil, board.ErrTaskPaused
					}
					caller, start, err := p.placeStart(ctx, tx, leadID, req.GetStartWorker())
					if err != nil {
						return nil, err
					}
					return nil, &agents.NoPlace{RunID: caller.RunID, Agent: start.GetAgent(), Alone: true, Reason: projects.ErrPaused.Error()}
				}
			}
			return nil, &agents.WorkerRefusal{Kind: linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_NOT_WORKING, Sentence: "This agent is stopping. No further tool call is accepted."}
		}
	}
	// Only a server with repository tools can archive a lead. Receipt
	// replay runs first, so a lost finish reply is safe.
	if p.parts().repositories != nil {
		var closed bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM projects p JOIN agents a ON a.project_id=p.id
 WHERE a.id=$1 AND p.kind='import' AND (p.import_status<>$2 OR (p.import_end_requested AND $3)))`, leadID, int32(webv1.ImportStatus_IMPORT_STATUS_IN_PROGRESS), req.GetFinishImport() == nil && req.GetReadImportExtras() == nil && req.GetReadDesignRecord() == nil).Scan(&closed); err != nil {
			return nil, err
		}
		if closed {
			return nil, &agents.WorkerRefusal{Kind: linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_NOT_WORKING, Sentence: "This import is ending or archived. Only the final report can end the active session."}
		}
	}
	switch tool := req.GetTool().(type) {
	case *linkv1.CallToolRequest_ReturnResult, *linkv1.CallToolRequest_DecideStep:
		if p.workflows == nil {
			return nil, connect.NewError(connect.CodeUnimplemented, errors.New("The Workflow part is not installed."))
		}
		if _, err := agents.CheckToolAgent(ctx, tx, machineID, leadID); err != nil {
			return nil, err
		}
		if result, ok := tool.(*linkv1.CallToolRequest_ReturnResult); ok {
			reply, err := p.workflows.ReturnResult(ctx, tx, leadID, result.ReturnResult)
			return &linkv1.CallToolResponse{Result: &linkv1.CallToolResponse_ReturnResult{ReturnResult: reply}}, err
		}
		reply, err := p.workflows.DecideOwnStep(ctx, tx, leadID, req.GetDecideStep())
		return &linkv1.CallToolResponse{Result: &linkv1.CallToolResponse_DecideStep{DecideStep: reply}}, err
	case *linkv1.CallToolRequest_StartImportPreview:
		if preview := p.parts().importPreview; preview != nil {
			return preview(ctx, tx, machineID, req)
		}
		return nil, connect.NewError(connect.CodeUnimplemented, errors.New("The previews service is unavailable."))
	case *linkv1.CallToolRequest_SubmitSessionReport:
		if p.SubmitReport == nil {
			return nil, connect.NewError(connect.CodeUnimplemented, errors.New("Session reporting is unavailable."))
		}
		sentence, err := p.SubmitReport(ctx, tx, req)
		if err != nil {
			return nil, err
		}
		if sentence != "" {
			return nil, &agents.WorkerRefusal{Kind: linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST, Sentence: sentence}
		}
		return &linkv1.CallToolResponse{Result: &linkv1.CallToolResponse_SubmitSessionReport{SubmitSessionReport: &linkv1.SubmitSessionReportResult{}}}, nil
	case *linkv1.CallToolRequest_SaveHandoff:
		if err := agents.SaveHandoff(ctx, tx, machineID, req); err != nil {
			return nil, err
		}
		return &linkv1.CallToolResponse{Result: &linkv1.CallToolResponse_SaveHandoff{SaveHandoff: &linkv1.SaveHandoffResult{}}}, nil
	case *linkv1.CallToolRequest_SubmitDiscoveryReport:
		return submitDiscoveryReport(ctx, tx, p.work(), req)
	case *linkv1.CallToolRequest_ProposeStarter:
		return proposeStarter(ctx, tx, machineID, req)
	case *linkv1.CallToolRequest_ProposePromotion, *linkv1.CallToolRequest_SetReadUp:
		return p.runRepositoryChat(ctx, tx, machineID, req)
	case *linkv1.CallToolRequest_Architecture:
		// CallTool has already admitted the caller with architectureRule.
		if answer := p.parts().architecture; answer != nil {
			return answer(ctx, tx, machineID, req)
		}
		return nil, connect.NewError(connect.CodeUnimplemented, errArchitectureMissing)
	case *linkv1.CallToolRequest_CaptureUiPage, *linkv1.CallToolRequest_CheckUiItem, *linkv1.CallToolRequest_DecideUiRegion, *linkv1.CallToolRequest_AddUiFlow,
		*linkv1.CallToolRequest_RecordUiInventory, *linkv1.CallToolRequest_ReadDesignRecord, *linkv1.CallToolRequest_RecordMocks, *linkv1.CallToolRequest_RecordDesign, *linkv1.CallToolRequest_ReplyOnMockup, *linkv1.CallToolRequest_Openpencil:
		if record := p.parts().mockups; record != nil {
			return record(ctx, tx, machineID, req)
		}
		return nil, connect.NewError(connect.CodeUnimplemented, errors.New("The mockups service is not installed."))
	case *linkv1.CallToolRequest_RunAction, *linkv1.CallToolRequest_ReadActionRun:
		actionRuns := p.parts().actions
		if actionRuns == nil {
			return nil, connect.NewError(connect.CodeUnimplemented, errors.New("The actions service is not installed."))
		}
		if _, err := agents.CheckToolAgent(ctx, tx, machineID, req.GetAgentId()); err != nil {
			return nil, err
		}
		if read := req.GetReadActionRun(); read != nil {
			return actionRuns.ReadActionRunTool(ctx, tx, req.GetAgentId(), read)
		}
		return actionRuns.RunActionTool(ctx, tx, req.GetAgentId(), req.GetRunAction())
	}
	// Every agent with tools asks the owner. Stage 2, part 9, sprint I.
	if ask, ok := req.GetTool().(*linkv1.CallToolRequest_AskOwner); ok {
		return p.askOwner(ctx, tx, machineID, leadID, ask.AskOwner)
	}
	// Every agent with tools asks for a copy of a personal file. Stage 2, part 9, sprint J.
	if personal, ok := req.GetTool().(*linkv1.CallToolRequest_RequestPersonalFile); ok {
		return p.requestPersonalFile(ctx, tx, machineID, leadID, personal.RequestPersonalFile)
	}
	if boardTool(req) {
		return p.runBoard(ctx, tx, machineID, leadID, req)
	}
	if repositoryTool(req) {
		return p.runRepository(ctx, tx, machineID, leadID, req)
	}
	if testruns.IsTool(req) {
		return p.runTests(ctx, tx, machineID, leadID, req)
	}
	if !notByLead(ctx) {
		if err := p.workers.CheckCaller(ctx, tx, machineID, leadID); err != nil {
			return nil, err
		}
	}
	switch tool := req.GetTool().(type) {
	case *linkv1.CallToolRequest_RepairCheckout:
		return checkoutAssignment(ctx, tx, machineID, req)
	case *linkv1.CallToolRequest_FinishImport:
		id, status, err := board.FinishImport(ctx, tx, machineID, req)
		if err != nil {
			return nil, err
		}
		if err := p.closeImportReport(ctx, tx, req); err != nil {
			return nil, err
		}
		repositories := p.parts().repositories
		if repositories == nil {
			return nil, connect.NewError(connect.CodeUnimplemented, errors.New("The import cannot stop its agents."))
		}
		if err = repositories.StopProject(ctx, tx, id); err != nil {
			return nil, err
		}
		if stop := p.parts().stopPreviews; stop != nil {
			if err = stop(ctx, tx, id); err != nil {
				return nil, err
			}
		}
		return &linkv1.CallToolResponse{Result: &linkv1.CallToolResponse_FinishImport{FinishImport: &linkv1.FinishImportResult{Status: status}}}, nil
	case *linkv1.CallToolRequest_ReadImportExtras:
		return readImportExtras(ctx, tx, machineID, req)
	case *linkv1.CallToolRequest_ReadPromotedChat:
		return readPromotedChat(ctx, tx, machineID, req)

	case *linkv1.CallToolRequest_StartWorker:
		caller, request, err := p.placeStart(ctx, tx, leadID, tool.StartWorker)
		if err != nil {
			return nil, err
		}
		if err := p.waitTurn(ctx, tx, caller, request); err != nil {
			return nil, err
		}
		discoveryProject, err := prepareDiscovery(ctx, tx, leadID, request)
		if err != nil {
			return nil, err
		}
		// The project's grant to plan or to start work. Stage 2, part 9, sprint I.
		if err := p.checkLeadGrant(ctx, tx, leadID, startGrant(request)); err != nil {
			return nil, err
		}
		// A worker started on a task of the board receives the task's brief as its first message,
		// and a team lead the brief of its sprint.
		task, err := p.startTask(ctx, tx, leadID, caller.HasSprints(), request)
		if err != nil {
			return nil, err
		}
		var verification board.ImportReview
		if request.GetRole() == linkv1.WorkerRole_WORKER_ROLE_REVIEWER && request.TaskId == nil && request.GetReviewedSubjectId() != "" && p.work() != nil {
			verification, err = board.PrepareImportReview(ctx, tx, leadID, request.GetReviewedSubjectId())
			if err != nil {
				return nil, err
			}
			if verification.Sprint != "" {
				task, err = verification.FirstMessage(request.GetTask())
				if err != nil {
					return nil, err
				}
			}
		}
		permission := webv1.PermissionLevel(request.GetPermissionLevel())
		if verification.Sprint != "" || (permission == 0 && request.GetTaskId() != "" && request.GetRole() == linkv1.WorkerRole_WORKER_ROLE_REVIEWER) {
			permission = webv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY
		}
		// The owner allowed a review of one commit, which the lead's checkout can leave. The server
		// itself puts the review of an import deliverable there.
		if request.GetUserModelGrantId() != "" && request.GetInLeadCheckout() && verification.Sprint == "" {
			return nil, errReviewGrantCheckout
		}
		// Supply the workflow preference. Model policy enforces reviewer independence.
		review, err := p.reviewChoice(ctx, tx, request)
		if err != nil {
			return nil, err
		}
		if verification.Sprint != "" {
			policy, e := board.ImportReviewVendor(ctx, tx, verification.Sprint, request.GetReviewedSubjectId())
			if e != nil {
				return nil, e
			}
			review = &agents.ReviewChoice{SubjectVendor: policy.SubjectVendor, Rule: policy.Rule}
		}
		// Use the assignment's subject before composing the private worker instructions.
		var assignment, sprint string
		switch {
		case request.GetTaskId() != "":
			// The current board claim owns the display title across reassignments.
		case verification.Sprint != "":
			sprint = verification.Sprint
		case request.GetSprintId() != "":
			sprint = request.GetSprintId()
			if err := tx.QueryRow(ctx, "SELECT name FROM sprints WHERE id=$1", sprint).Scan(&assignment); err != nil {
				return nil, err
			}
		default:
			line, _, _ := strings.Cut(request.GetTask(), "\n")
			if subject, ok := strings.CutPrefix(line, "Subject: "); ok {
				assignment = subject
			}
		}
		previous := verification.Previous
		if request.GetRole() == linkv1.WorkerRole_WORKER_ROLE_REVIEWER && request.GetTaskId() != "" && p.work() != nil {
			previous, err = board.RepairWorker(ctx, tx, request.GetTaskId())
			if err != nil {
				return nil, err
			}
		}
		if previous != "" && verification.Sprint == "" {
			const intro = "Recheck the prior findings on the current submission. Collect fresh evidence and check for regressions. Use the new task and its acceptance criteria.\n\n"
			if len(task)+len(intro) <= maxFirstMessageBytes {
				task = intro + task
			}
		}
		start := agents.WorkerStart{
			PreviousReviewer: previous,
			DiscoveryPart:    request.GetDiscoveryPart(),
			ReadOnlyBoundary: request.ReadOnlyBoundary, TaskID: request.GetTaskId(), WorkArea: request.GetWorkArea(), ComplexityReason: request.GetComplexityReason(), RequiredCapabilities: request.GetRequiredCapabilities(), PairedAssignmentID: request.GetPairedAssignmentId(), ReviewedSubjectID: request.GetReviewedSubjectId(), UserModelGrantID: request.GetUserModelGrantId(),
			LeadID: leadID, Agent: request.GetAgent(), Queued: notByLead(ctx),
			Role: agentRole(request.GetRole()),
			Task: task, AssignmentLabel: titles.FromText(assignment), AssignmentSprintID: sprint,
			Harness: request.GetHarness(),
			// The fallbacks are passed as the lead ordered them. The Agents part checks the list.
			FallbackHarnesses: request.GetFallbackHarnesses(),
			ModelID:           request.ModelId,
			EffortID:          request.EffortId,
			Complexity:        request.GetComplexity(),
			PermissionLevel:   permission,
			Branch:            request.Branch,
			InLeadCheckout:    verification.Sprint != "" || request.GetInLeadCheckout(),
			Review:            review,
		}
		if verification.Sprint != "" {
			start.AssignmentLabel = verification.Label
			// The browser has already been assigned the exhaustive part. Use the
			// owner's lower-cost independent reviewer ladder for the pictures.
			start.ImageReview = verification.VisualSweep
			if verification.PicturesOnly && !verification.FollowUp && start.UserModelGrantID == "" && start.Complexity != linkv1.WorkerComplexity_WORKER_COMPLEXITY_HIGH {
				start.Complexity = linkv1.WorkerComplexity_WORKER_COMPLEXITY_LOW
				start.ComplexityReason = "Studio checks the submitted pages and interactions. Judge the resulting pictures and reconcile the checks."
			} else if verification.FollowUp && verification.VisualSweep && start.UserModelGrantID == "" && start.Complexity == linkv1.WorkerComplexity_WORKER_COMPLEXITY_LOW {
				start.Complexity = linkv1.WorkerComplexity_WORKER_COMPLEXITY_MEDIUM
				start.ComplexityReason = "The independent reviewer must reconcile the previous submission and the new evidence."
			}
		}
		if start.Role == webv1.AgentRole_AGENT_ROLE_BUILDER && start.TaskID != "" && !start.InLeadCheckout {
			var err error
			if start.StartPoint, start.StartPointAgent, err = lastCommit(ctx, tx, start.TaskID); err != nil {
				return nil, err
			}
		}
		if start.UserModelGrantID != "" {
			if verification.Sprint != "" {
				start.ReviewWork = verification.Work
			} else {
				start.ReviewWork, err = board.ReviewWork(ctx, tx, start.TaskID)
			}
			if err != nil {
				return nil, err
			}
		}
		var started agents.StartedWorker
		var label *string
		// Reassignment, its model binding and the message share one savepoint.
		// A stale process cannot retain a claim if continuation is refused.
		launch := func(child *store.Tx) error {
			var e error
			started, e = p.workers.StartWorker(ctx, child, machineID, start)
			if e != nil || !started.Continuing {
				return e
			}
			assigned, e := p.work().AssignTask(ctx, child, leadID, &linkv1.AssignTaskRequest{TaskId: request.GetTaskId(), WorkerId: started.ID})
			if e != nil {
				return e
			}
			binding, e := p.work().AssignmentBinding(ctx, child, started.ID)
			if e != nil {
				return e
			}
			if _, e = p.workers.DeliverAssignment(agents.WithModelContinuation(ctx, binding), child, machineID, leadID, started.ID, request.GetTaskId(), task); e != nil {
				return e
			}
			label = proto.String(assigned.Label)
			started.Resolution = assigned.Resolution
			return nil
		}
		if previous != "" {
			err = tx.Savepoint(ctx, launch)
			if err != nil && started.Continuing {
				start.PreviousReviewer = ""
				started, err = p.workers.StartWorker(ctx, tx, machineID, start)
			}
		} else {
			started, err = p.workers.StartWorker(ctx, tx, machineID, start)
		}
		if err != nil {
			return nil, err
		}
		if discoveryProject != "" {
			former, err := bindDiscovery(ctx, tx, discoveryProject, request.DiscoveryPart, started.ID)
			if err != nil {
				return nil, err
			}
			if former != "" {
				err := tx.Savepoint(ctx, func(tx *store.Tx) error {
					_, err := p.workers.StopWorker(ctx, tx, machineID, leadID, former)
					return err
				})
				if refusal := new(agents.WorkerRefusal); err != nil && !errors.As(err, &refusal) {
					return nil, err
				}
			}
		}
		if verification.Sprint != "" {
			if err = verification.Bind(ctx, tx, started.ID); err != nil {
				return nil, err
			}
		}
		if !started.Continuing {
			label, err = p.holdStartTask(ctx, tx, leadID, request, started.ID)
			if err != nil {
				return nil, err
			}
			if p.GotPlace != nil {
				if err := p.GotPlace(ctx, tx, leadID, started.ID); err != nil {
					return nil, err
				}
			}
		}
		if request.SprintId != nil {
			// The project lead's team lead gets its team, which holds the sprint.
			if err := p.work().StartTeam(ctx, tx, leadID, started.ID, request.GetSprintId(), request.GetTeamName()); err != nil {
				return nil, err
			}
		}
		if work := p.work(); work != nil && !started.Continuing && started.StartID != "" {
			if err := work.Opening(ctx, tx, leadID, started.ID, request.GetTaskId(), request.GetTask()); err != nil {
				return nil, err
			}
		}
		queued, _ := ctx.Value(queuedStartKey{}).(string)
		if caller != nil && !fromQueue(ctx) {
			if queued, err = p.workflows.StartedNow(ctx, tx, caller.RunID, startWork(leadID, request), started.ID); err != nil {
				return nil, err
			}
		}
		state := "waiting"
		if started.Continuing {
			state = "started"
		} else if started.StartID != "" {
			if err := agents.ExpectWorkerStart(ctx, tx, started, queued); err != nil {
				return nil, err
			}
		}
		return &linkv1.CallToolResponse{Result: &linkv1.CallToolResponse_StartWorker{StartWorker: &linkv1.StartWorkerResult{
			State: state, WorkerId: started.ID, Name: started.Name, Branch: started.Branch,
			ModelId: started.ModelID, EffortId: started.EffortID, Harness: started.Harness, TaskLabel: label,
			SameVendor: started.SameVendor, ModelResolution: started.Resolution,
		}}}, nil

	case *linkv1.CallToolRequest_MessageWorker:
		return nil, &agents.WorkerRefusal{Kind: linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST, Sentence: "Use post with to_agent_ids for a worker. Check read_worker for status."}

	case *linkv1.CallToolRequest_ReadWorker:
		worker, err := p.workers.ReadWorker(ctx, tx, leadID, tool.ReadWorker.GetWorkerId())
		if err != nil {
			return nil, err
		}
		answer, cut, err := p.workers.LastAnswer(ctx, tx, worker.ID, lastAnswerLimit)
		var report string
		if err == nil && worker.Role == webv1.AgentRole_AGENT_ROLE_EXPLORER {
			answer, cut, report, err = discoveryAnswer(ctx, tx, worker.ID, answer, cut)
		}
		if err != nil {
			return nil, err
		}
		result := &linkv1.ReadWorkerResult{
			State: summaryState(worker), Branch: worker.Branch, Folder: worker.Folder,
			LastAnswer: answer, LastAnswerCut: cut, DiscoveryReport: report,
			Paused: worker.Paused, Finished: worker.Finished,
		}
		p.addWorkerProgress(ctx, worker, result)
		result.Requests, result.RequestsLeftOut = workerRequests(worker.Requests, tool.ReadWorker.GetRequestsFrom())
		if worker.ActiveTurn != nil && *worker.ActiveTurn > 0 {
			result.ActiveTurn = proto.Uint64(uint64(*worker.ActiveTurn))
		}
		if worker.State == webv1.AgentState_AGENT_STATE_FAILED {
			reason := ""
			if worker.FailureReason != nil {
				reason = *worker.FailureReason
			}
			result.Failure = proto.String(FailureSentence(reason))
		}
		return &linkv1.CallToolResponse{Result: &linkv1.CallToolResponse_ReadWorker{ReadWorker: result}}, nil

	case *linkv1.CallToolRequest_StopWorker:
		closing, err := p.workers.StopWorker(ctx, tx, machineID, leadID, tool.StopWorker.GetWorkerId())
		if err != nil {
			return nil, err
		}
		return &linkv1.CallToolResponse{Result: &linkv1.CallToolResponse_StopWorker{StopWorker: &linkv1.StopWorkerResult{Closing: closing}}}, nil

	case *linkv1.CallToolRequest_PauseTeam:
		teams, err := p.workers.PauseTeams(ctx, tx, leadID, tool.PauseTeam.GetWorkerId(), tool.PauseTeam.GetResume())
		if err != nil {
			return nil, err
		}
		return &linkv1.CallToolResponse{Result: &linkv1.CallToolResponse_PauseTeam{PauseTeam: &linkv1.PauseTeamResult{Teams: teams}}}, nil

	case *linkv1.CallToolRequest_ListWorkers:
		workers, err := p.workers.ListWorkers(ctx, tx, leadID)
		if err != nil {
			return nil, err
		}
		return &linkv1.CallToolResponse{Result: &linkv1.CallToolResponse_ListWorkers{ListWorkers: workerList(workers)}}, nil

	case *linkv1.CallToolRequest_AnswerWorker:
		return p.answerWorker(ctx, tx, machineID, leadID, tool.AnswerWorker)

	default:
		// Link admits only the tools of the contract, so this is a request that Link would have refused.
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("The call names no tool."))
	}
}

// lastCommit returns the newest commit that a builder of an import task delivered and the runner
// verified, and the agent whose machine has it. A replacement of the task's builder starts there. A
// commit counts only with its author, so a head that a blocked builder did not name is none. Both are
// empty without such a commit, and outside an import.
func lastCommit(ctx context.Context, tx *store.Tx, task string) (commit, agent string, err error) {
	err = tx.QueryRow(ctx, `SELECT coalesce(e.commit,t.head_commit),e.agent_id FROM tasks t
JOIN projects p ON p.id=t.project_id JOIN task_events e ON e.task_id=t.id
WHERE t.id=$1 AND p.import_request_id IS NOT NULL AND e.kind=$2 AND (e.commit IS NOT NULL OR
    e.outcome=1 AND t.head_commit IS NOT NULL AND e.number=(SELECT max(number) FROM task_events WHERE task_id=t.id AND kind=$2))
ORDER BY e.number DESC LIMIT 1`, task, int32(webv1.TaskEventKind_TASK_EVENT_KIND_FINISHED)).Scan(&commit, &agent)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", "", nil
	}
	return commit, agent, err
}

// agentRole maps a role of the tools to the role of an agent. Any other value is unspecified,
// which StartWorker refuses.
func agentRole(role linkv1.WorkerRole) webv1.AgentRole {
	switch role {
	case linkv1.WorkerRole_WORKER_ROLE_EXPLORER:
		return webv1.AgentRole_AGENT_ROLE_EXPLORER
	case linkv1.WorkerRole_WORKER_ROLE_BUILDER:
		return webv1.AgentRole_AGENT_ROLE_BUILDER
	case linkv1.WorkerRole_WORKER_ROLE_TEST_WRITER:
		return webv1.AgentRole_AGENT_ROLE_TEST_WRITER
	case linkv1.WorkerRole_WORKER_ROLE_REVIEWER:
		return webv1.AgentRole_AGENT_ROLE_REVIEWER
	case linkv1.WorkerRole_WORKER_ROLE_TEAM_LEAD:
		return webv1.AgentRole_AGENT_ROLE_TEAM_LEAD
	default:
		return webv1.AgentRole_AGENT_ROLE_UNSPECIFIED
	}
}

func workerRole(role webv1.AgentRole) linkv1.WorkerRole {
	switch role {
	case webv1.AgentRole_AGENT_ROLE_EXPLORER:
		return linkv1.WorkerRole_WORKER_ROLE_EXPLORER
	case webv1.AgentRole_AGENT_ROLE_BUILDER:
		return linkv1.WorkerRole_WORKER_ROLE_BUILDER
	case webv1.AgentRole_AGENT_ROLE_TEST_WRITER:
		return linkv1.WorkerRole_WORKER_ROLE_TEST_WRITER
	case webv1.AgentRole_AGENT_ROLE_REVIEWER:
		return linkv1.WorkerRole_WORKER_ROLE_REVIEWER
	case webv1.AgentRole_AGENT_ROLE_TEAM_LEAD:
		return linkv1.WorkerRole_WORKER_ROLE_TEAM_LEAD
	default:
		return linkv1.WorkerRole_WORKER_ROLE_UNSPECIFIED
	}
}

// workerSummary is one worker in a list, without its requests, which fitWorkerRequests adds.
func workerSummary(worker agents.Worker) *linkv1.WorkerSummary {
	return &linkv1.WorkerSummary{
		WorkerId: worker.ID, Name: worker.Name, Role: workerRole(worker.Role), State: summaryState(worker),
		RequestsLeftOut: uint32(len(worker.Requests)), Paused: worker.Paused, Finished: worker.Finished,
	}
}

// summaryState is the state of the tools of a worker: waiting while a working worker waits for an
// answer, or a living worker waits at a dialog of its program (issue 1931), and its stored state
// otherwise.
func summaryState(worker agents.Worker) linkv1.WorkerState {
	if worker.Wait != nil && (worker.State == webv1.AgentState_AGENT_STATE_WORKING || worker.Wait.Dialog) {
		return linkv1.WorkerState_WORKER_STATE_WAITING
	}
	return workerState(worker.State)
}

// workerWait is the wait of the tools, or nil for a worker that does not wait.
func workerWait(wait *agents.RequestWait) *linkv1.WorkerWait {
	if wait == nil {
		return nil
	}
	kind := linkv1.WorkerWaitKind_WORKER_WAIT_KIND_PERMISSION
	if wait.Question {
		kind = linkv1.WorkerWaitKind_WORKER_WAIT_KIND_QUESTION
	}
	return &linkv1.WorkerWait{
		Kind: kind, Action: wait.Action, Text: wait.Text, Answerer: wait.Answerer,
		AskedAt: timestamppb.New(wait.AskedAt), OpenRequests: uint32(wait.Open), RequestId: wait.ID,
	}
}

func workerState(state webv1.AgentState) linkv1.WorkerState {
	switch state {
	case webv1.AgentState_AGENT_STATE_STARTING:
		return linkv1.WorkerState_WORKER_STATE_STARTING
	case webv1.AgentState_AGENT_STATE_WORKING:
		return linkv1.WorkerState_WORKER_STATE_WORKING
	case webv1.AgentState_AGENT_STATE_IDLE:
		return linkv1.WorkerState_WORKER_STATE_IDLE
	case webv1.AgentState_AGENT_STATE_STOPPED:
		return linkv1.WorkerState_WORKER_STATE_STOPPED
	case webv1.AgentState_AGENT_STATE_FAILED:
		return linkv1.WorkerState_WORKER_STATE_FAILED
	default:
		return linkv1.WorkerState_WORKER_STATE_UNSPECIFIED
	}
}

// FailureSentence gives a tool the same explanation as a recovery notice.
func FailureSentence(reason string) string { return agents.FailureSentence(reason) }

// The tools of the Board, from stage 1, part 3.

var (
	errBoardMissing = errors.New("The Board part is not installed.")

	errReviewRevision = &agents.WorkerRefusal{Kind: linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST,
		Sentence: "LGTM Studio does not know the commit of the reviewed work. Merge its branch into your checkout, and start the reviewer with in_lead_checkout true."}
	errReviewGrantCheckout = &agents.WorkerRefusal{Kind: linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST,
		Sentence: "The owner allowed a review of one commit, and your checkout can hold another one. Omit in_lead_checkout."}
	errTeamPlans = &agents.WorkerRefusal{Kind: linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_NOT_PROJECT_LEAD,
		Sentence: "Only the project lead plans a sprint. A team lead leads the sprint that it was started for."}
	errTeamSprint = &agents.WorkerRefusal{Kind: linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST,
		Sentence: "A team lead is started for a sprint, and only a team lead names one."}
	errTeamTask = &agents.WorkerRefusal{Kind: linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST,
		Sentence: "A team lead leads a sprint and takes no task."}
)

// roleTeamLead is the stored role of a team lead. It has the tools of a lead for its team's
// sprints.
const roleTeamLead = "team_lead"

// withParts carries the parts that SetBoard, SetReviews and SetRepositories install beside the
// record of workers.
type withParts struct {
	Workers
	work          *board.Board
	reviews       *reviews.Reviews
	repositories  Repositories
	chats         RepositoryChats
	tests         *testruns.Part
	actions       *actions.Part
	mockups       mockupTool
	importPreview func(context.Context, *store.Tx, string, *linkv1.CallToolRequest) (*linkv1.CallToolResponse, error)
	stopPreviews  func(context.Context, *store.Tx, string) error
	// architecture answers the tools of the dedicated Architecture agent (decision of 2026-12-15).
	architecture architectureTool
	// mapLookup answers the map tools of leads and builders (2026-12-18).
	mapLookup mapLookupTool
	// asks and grants are the Requests part's ask_owner and the Projects part's grants of a lead.
	// Stage 2, part 9, sprint I.
	asks   Asker
	grants LeadGrantReader
	// personalFiles is the Labels part's request_personal_file. Stage 2, part 9, sprint J.
	personalFiles PersonalFiles
	// answers is the Requests part's answer_worker. Issue 1904.
	answers WorkerAnswerer
}

type mockupTool func(context.Context, *store.Tx, string, *linkv1.CallToolRequest) (*linkv1.CallToolResponse, error)

// SetImportPreview connects the lead's managed preview action, and the stop of a project's previews
// at the end of its import, to the preview service.
func (p *Part) SetImportPreview(start func(context.Context, *store.Tx, string, *linkv1.CallToolRequest) (*linkv1.CallToolResponse, error),
	stop func(context.Context, *store.Tx, string) error) {
	parts := p.parts()
	parts.importPreview, parts.stopPreviews = start, stop
	p.workers = parts
}

// SetMockups installs the handlers for mockups and OpenPencil.
func (p *Part) SetMockups(record mockupTool) {
	parts := p.parts()
	parts.mockups = record
	p.workers = parts
}

// architectureTool answers one call of an Architecture tool in Link's write.
type architectureTool func(context.Context, *store.Tx, string, *linkv1.CallToolRequest) (*linkv1.CallToolResponse, error)

// SetArchitecture installs the handler of the Architecture tools: the five lookups, the source
// read, the plan and the answer of the dedicated Architecture agent. Call it once, before the
// server serves. Without it, those tools answer that the Architecture service is not installed.
func (p *Part) SetArchitecture(answer architectureTool) {
	parts := p.parts()
	parts.architecture = answer
	p.workers = parts
}

// architectureCaller is the check of the Agents part for the dedicated Architecture agent. The
// record of workers of the application has it. A record without it knows no such agent.
type architectureCaller interface {
	CheckArchitectureTool(ctx context.Context, tx *store.Tx, machineID, agentID string, architectureTool bool) (bool, error)
	MapToolRepository(ctx context.Context, tx *store.Tx, machineID, agentID string) (string, bool, error)
}

// MapToolRepository gives the record of workers of the application the check of the Agents part
// for the map tools.
func (a agentWorkers) MapToolRepository(ctx context.Context, tx *store.Tx, machineID, agentID string) (string, bool, error) {
	return agents.MapToolRepository(ctx, tx, machineID, agentID)
}

// mapLookupTool answers one map tool for the repository that the Agents part resolved.
type mapLookupTool func(context.Context, *store.Tx, string, *linkv1.ArchitectureToolRequest) (*linkv1.CallToolResponse, error)

// SetMapLookup installs the Architecture part's answer to map_find, map_show and map_path.
func (p *Part) SetMapLookup(answer mapLookupTool) {
	parts := p.parts()
	parts.mapLookup = answer
	p.workers = parts
}

// CheckArchitectureTool gives the record of workers of the application the check of the Agents
// part.
func (a agentWorkers) CheckArchitectureTool(ctx context.Context, tx *store.Tx, machineID, agentID string, architectureTool bool) (bool, error) {
	return agents.CheckArchitectureTool(ctx, tx, machineID, agentID, architectureTool)
}

var (
	errArchitectureMissing = errors.New("The Architecture service is not installed.")
	architectureUnknown    = "Only the Architecture agent of a repository has the Architecture tools."
	// mapNotYours refuses a map tool of any caller but a lead, a team lead or a builder.
	mapNotYours = "Only a lead or a builder of a team can read the map of its repository."
)

// architectureRule applies the rule of the dedicated Architecture agent to one call. It returns a
// refusal for an agent that calls an Architecture tool without being that agent, and for that
// agent when it calls any other tool or calls outside its turn. The refusal is not stored.
func (p *Part) architectureRule(ctx context.Context, tx *store.Tx, machineID string, req *linkv1.CallToolRequest) (*linkv1.CallToolResponse, error) {
	refuse := func(kind linkv1.ToolRefusalKind, sentence string) (*linkv1.CallToolResponse, error) {
		return &linkv1.CallToolResponse{Result: &linkv1.CallToolResponse_Refusal{Refusal: &linkv1.ToolRefusal{Kind: kind, Sentence: sentence}}}, nil
	}
	checker, ok := p.parts().Workers.(architectureCaller)
	if !ok {
		// No record can say who the Architecture agent is, so nobody reaches its tools.
		if req.GetArchitecture() != nil {
			return refuse(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST, architectureUnknown)
		}
		return nil, nil
	}
	marked, err := checker.CheckArchitectureTool(ctx, tx, machineID, req.GetAgentId(), req.GetArchitecture() != nil)
	var refusal *agents.WorkerRefusal
	if errors.As(err, &refusal) {
		// Since 2026-12-18, a lead, a team lead or a builder may find, show and trace in the saved
		// map of the repository of its own project, with the owner's consent. The Agents part
		// resolves the repository from the caller, never from the request, and the Architecture
		// part answers from the newest saved graph. Every other Architecture request stays refused.
		if !marked && mapLookup(req.GetArchitecture()) {
			repositoryID, ok, err := checker.MapToolRepository(ctx, tx, machineID, req.GetAgentId())
			if err != nil {
				return nil, err
			}
			if !ok {
				return refuse(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST, mapNotYours)
			}
			answer := p.parts().mapLookup
			if answer == nil {
				return nil, connect.NewError(connect.CodeUnimplemented, errArchitectureMissing)
			}
			return answer(ctx, tx, repositoryID, req.GetArchitecture())
		}
		return refuse(refusal.Kind, refusal.Sentence)
	}
	return nil, err
}

// mapLookup reports whether a request is one of the three lookups of the map tools of team agents.
func mapLookup(request *linkv1.ArchitectureToolRequest) bool {
	switch request.GetLookup().GetKind() {
	case linkv1.ArchitectureLookupKind_ARCHITECTURE_LOOKUP_KIND_FIND, linkv1.ArchitectureLookupKind_ARCHITECTURE_LOOKUP_KIND_SHOW,
		linkv1.ArchitectureLookupKind_ARCHITECTURE_LOOKUP_KIND_PATH:
		return true
	}
	return false
}

// SetActions installs the part that answers run_action and read_action_run before the server serves.
func (p *Part) SetActions(actions *actions.Part) {
	parts := p.parts()
	parts.actions = actions
	p.workers = parts
}

// SetTests installs the test runs of stage 2, part 11, which answer run_tests and read_test_run.
// Call it once, before the server serves. Without it, those tools answer `unimplemented`.
func (p *Part) SetTests(tests *testruns.Part) {
	parts := p.parts()
	parts.tests = tests
	p.workers = parts
}

var errTestsMissing = errors.New("The test runs are not installed.")

// runTests answers run_tests and read_test_run for any working agent of the machine.
func (p *Part) runTests(ctx context.Context, tx *store.Tx, machineID, callerID string, req *linkv1.CallToolRequest) (*linkv1.CallToolResponse, error) {
	tests := p.parts().tests
	if tests == nil {
		return nil, connect.NewError(connect.CodeUnimplemented, errTestsMissing)
	}
	if _, err := agents.CheckToolAgent(ctx, tx, machineID, callerID); err != nil {
		return nil, err
	}
	return tests.CallTool(ctx, tx, machineID, req)
}

// parts returns the installed parts, with the record of workers.
func (p *Part) parts() withParts {
	if wrapped, ok := p.workers.(withParts); ok {
		return wrapped
	}
	return withParts{Workers: p.workers}
}

// SetBoard installs the Board part, whose sprints, tasks and posts the tools of the Board use, and
// which keeps the task of a worker that start_worker starts on a task. Call it once, before the
// server serves. Without it, those tools answer that the Board is not installed.
func (p *Part) SetBoard(work *board.Board) {
	parts := p.parts()
	parts.work = work
	p.workers = parts
}

// work returns the installed Board part, or nil.
func (p *Part) work() *board.Board {
	return p.parts().work
}

// SetReviews installs the Reviews part of sprint C, which answers start_review_round and
// close_review_round and keeps the findings of a review task of a round. Call it once, before the
// server serves. Without it, those two tools answer that the Reviews part is not installed, and a
// finish stores no findings.
func (p *Part) SetReviews(rounds *reviews.Reviews) {
	parts := p.parts()
	parts.reviews = rounds
	p.workers = parts
}

var errReviewsMissing = errors.New("The Reviews part is not installed.")

// boardTool reports whether the call names a tool of the Board.
func boardTool(req *linkv1.CallToolRequest) bool {
	switch req.GetTool().(type) {
	case *linkv1.CallToolRequest_PlanSprint, *linkv1.CallToolRequest_UpdateSprint, *linkv1.CallToolRequest_MoveSprint,
		*linkv1.CallToolRequest_AddTasks, *linkv1.CallToolRequest_UpdateTask, *linkv1.CallToolRequest_AssignTask,
		*linkv1.CallToolRequest_WriteEndResult, *linkv1.CallToolRequest_MoveProject,
		*linkv1.CallToolRequest_StartReviewRound, *linkv1.CallToolRequest_CloseReviewRound, *linkv1.CallToolRequest_WaitForWork,
		*linkv1.CallToolRequest_ClaimTask, *linkv1.CallToolRequest_FinishTask,
		*linkv1.CallToolRequest_ListTasks, *linkv1.CallToolRequest_ReadTask,
		*linkv1.CallToolRequest_Post, *linkv1.CallToolRequest_ReadPosts:
		return true
	default:
		return false
	}
}

// assignment returns the worker to which a successful call gave an assignment, or nothing, and the
// task of it, if any.
func assignment(req *linkv1.CallToolRequest, reply *linkv1.CallToolResponse) (worker, task string) {
	switch tool := req.GetTool().(type) {
	case *linkv1.CallToolRequest_ClaimTask:
		return req.GetAgentId(), reply.GetClaimTask().GetTask().GetTask().GetTaskId()
	case *linkv1.CallToolRequest_AssignTask:
		return tool.AssignTask.GetWorkerId(), tool.AssignTask.GetTaskId()
	case *linkv1.CallToolRequest_StartWorker:
		return reply.GetStartWorker().GetWorkerId(), tool.StartWorker.GetTaskId()
	}
	return "", ""
}

// changesBoard reports whether a successful call changed a record of the board, the plan or the
// design. Reading, starting and messaging agents is no such change, and a call of the reporting tool
// never is. finish_import takes the lesson of its session itself.
func changesBoard(req *linkv1.CallToolRequest) bool {
	switch req.GetTool().(type) {
	case *linkv1.CallToolRequest_PlanSprint, *linkv1.CallToolRequest_UpdateSprint, *linkv1.CallToolRequest_MoveSprint,
		*linkv1.CallToolRequest_AddTasks, *linkv1.CallToolRequest_UpdateTask, *linkv1.CallToolRequest_AssignTask,
		*linkv1.CallToolRequest_FinishTask, *linkv1.CallToolRequest_WriteEndResult, *linkv1.CallToolRequest_MoveProject,
		*linkv1.CallToolRequest_StartReviewRound, *linkv1.CallToolRequest_CloseReviewRound,
		*linkv1.CallToolRequest_StartProject, *linkv1.CallToolRequest_StopProject, *linkv1.CallToolRequest_MergeProject,
		*linkv1.CallToolRequest_ArchiveProject, *linkv1.CallToolRequest_RestoreProject, *linkv1.CallToolRequest_DeleteProject,
		*linkv1.CallToolRequest_SetPlanGoal, *linkv1.CallToolRequest_RemovePlanGoal,
		*linkv1.CallToolRequest_RecordMocks, *linkv1.CallToolRequest_RecordDesign, *linkv1.CallToolRequest_RecordUiInventory,
		*linkv1.CallToolRequest_CheckUiItem, *linkv1.CallToolRequest_CaptureUiPage, *linkv1.CallToolRequest_DecideUiRegion, *linkv1.CallToolRequest_AddUiFlow:
		return true
	}
	return false
}

// runBoard answers a tool of the Board. The caller is a working agent of the machine, whose
// assignment has the tool. The Board checks every other rule, and its refusal becomes the reply's
// refusal.
func (p *Part) runBoard(ctx context.Context, tx *store.Tx, machineID, callerID string, req *linkv1.CallToolRequest) (*linkv1.CallToolResponse, error) {
	work := p.work()
	if work == nil {
		return nil, connect.NewError(connect.CodeUnimplemented, errBoardMissing)
	}
	role, err := agents.CheckBoardAgent(ctx, tx, machineID, req)
	if err != nil {
		return nil, err
	}
	if role == roleTeamLead {
		if err := checkTeamScope(ctx, tx, callerID, req); err != nil {
			return nil, err
		}
	}

	reply := &linkv1.CallToolResponse{}
	switch tool := req.GetTool().(type) {
	case *linkv1.CallToolRequest_PlanSprint:
		// The project's grant to plan. Stage 2, part 9, sprint I.
		if err := p.checkLeadGrant(ctx, tx, callerID, webv1.LeadGrantKind_LEAD_GRANT_KIND_PLAN); err != nil {
			return nil, err
		}
		result, err := work.PlanSprint(ctx, tx, callerID, tool.PlanSprint)
		if err != nil {
			return nil, err
		}
		// The new sprint joins the project lead's team.
		if err := board.SprintPlanned(ctx, tx, result.GetSprintId()); err != nil {
			return nil, err
		}
		reply.Result = &linkv1.CallToolResponse_PlanSprint{PlanSprint: result}
	case *linkv1.CallToolRequest_UpdateSprint:
		result, err := work.UpdateSprint(ctx, tx, callerID, tool.UpdateSprint)
		if err != nil {
			return nil, err
		}
		reply.Result = &linkv1.CallToolResponse_UpdateSprint{UpdateSprint: result}
	case *linkv1.CallToolRequest_MoveSprint:
		result, err := work.MoveSprint(ctx, tx, callerID, tool.MoveSprint)
		if err != nil {
			return nil, err
		}
		reply.Result = &linkv1.CallToolResponse_MoveSprint{MoveSprint: result}
	case *linkv1.CallToolRequest_WaitForWork:
		result, err := work.WaitForWork(ctx, tx, callerID, tool.WaitForWork)
		if err != nil {
			return nil, err
		}
		reply.Result = &linkv1.CallToolResponse_WaitForWork{WaitForWork: result}
	case *linkv1.CallToolRequest_AddTasks:
		result, err := work.AddTasks(ctx, tx, callerID, tool.AddTasks)
		if err != nil {
			return nil, err
		}
		// A review task that the lead adds while a round of its sprint is open belongs to that round.
		if rounds := p.parts().reviews; rounds != nil {
			var added []string
			for i, task := range result.GetTasks() {
				if i < len(tool.AddTasks.GetTasks()) && tool.AddTasks.GetTasks()[i].GetKind() == linkv1.TaskKind_TASK_KIND_REVIEW {
					added = append(added, task.GetTaskId())
				}
			}
			if err := reviews.JoinOpenRound(ctx, tx, added); err != nil {
				return nil, err
			}
		}
		reply.Result = &linkv1.CallToolResponse_AddTasks{AddTasks: result}
	case *linkv1.CallToolRequest_UpdateTask:
		result, err := work.UpdateTask(ctx, tx, callerID, tool.UpdateTask)
		if err != nil {
			return nil, err
		}
		reply.Result = &linkv1.CallToolResponse_UpdateTask{UpdateTask: result}
	case *linkv1.CallToolRequest_AssignTask:
		result, err := p.assignTask(ctx, tx, work, machineID, callerID, tool.AssignTask)
		if err != nil {
			return nil, err
		}
		reply.Result = &linkv1.CallToolResponse_AssignTask{AssignTask: result}
	case *linkv1.CallToolRequest_ListTasks:
		result, err := work.ListTasks(ctx, tx, callerID, tool.ListTasks)
		if err != nil {
			return nil, err
		}
		reply.Result = &linkv1.CallToolResponse_ListTasks{ListTasks: result}
	case *linkv1.CallToolRequest_ReadTask:
		result, err := work.ReadTask(ctx, tx, callerID, tool.ReadTask)
		if err != nil {
			return nil, err
		}
		reply.Result = &linkv1.CallToolResponse_ReadTask{ReadTask: result}
	case *linkv1.CallToolRequest_ClaimTask:
		result, err := work.ClaimTask(ctx, tx, callerID, tool.ClaimTask)
		if err != nil {
			return nil, err
		}
		reply.Result = &linkv1.CallToolResponse_ClaimTask{ClaimTask: result}
	case *linkv1.CallToolRequest_FinishTask:
		// The findings of a review task of a round are checked before the Board finishes the task,
		// because a refused call commits its write, and stored after.
		var finish *reviews.Finish
		if p.parts().reviews != nil {
			if finish, err = reviews.CheckFinish(ctx, tx, callerID, tool.FinishTask); err != nil {
				return nil, err
			}
		}
		result, err := work.FinishTask(ctx, tx, callerID, tool.FinishTask)
		if err != nil {
			return nil, err
		}
		if err := finish.Save(ctx, tx); err != nil {
			return nil, err
		}
		reply.Result = &linkv1.CallToolResponse_FinishTask{FinishTask: result}
	case *linkv1.CallToolRequest_Post:
		result, err := work.Post(ctx, tx, callerID, tool.Post)
		if err != nil {
			return nil, err
		}
		reply.Result = &linkv1.CallToolResponse_Post{Post: result}
	case *linkv1.CallToolRequest_ReadPosts:
		result, err := work.ReadPosts(ctx, tx, callerID, tool.ReadPosts)
		if err != nil {
			return nil, err
		}
		reply.Result = &linkv1.CallToolResponse_ReadPosts{ReadPosts: result}
	case *linkv1.CallToolRequest_WriteEndResult:
		result, err := work.WriteEndResult(ctx, tx, callerID, tool.WriteEndResult)
		if err != nil {
			return nil, err
		}
		reply.Result = &linkv1.CallToolResponse_WriteEndResult{WriteEndResult: result}
	case *linkv1.CallToolRequest_MoveProject:
		result, err := work.MoveProject(ctx, tx, callerID, tool.MoveProject)
		if err != nil {
			return nil, err
		}
		reply.Result = &linkv1.CallToolResponse_MoveProject{MoveProject: result}
	case *linkv1.CallToolRequest_StartReviewRound:
		rounds := p.parts().reviews
		if rounds == nil {
			return nil, connect.NewError(connect.CodeUnimplemented, errReviewsMissing)
		}
		result, err := rounds.StartRound(ctx, tx, callerID, tool.StartReviewRound)
		// Waiting for approval is a recorded decision. Return its refusal
		// inside the savepoint so the owner can see and answer the request.
		var waiting *board.Refusal
		if errors.As(err, &waiting) && waiting.Kind == linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_ROUND_NEEDS_APPROVAL {
			reply.Result = &linkv1.CallToolResponse_Refusal{Refusal: &linkv1.ToolRefusal{
				Kind: waiting.Kind, Sentence: waiting.Sentence,
			}}
			return reply, nil
		}
		if err != nil {
			return nil, err
		}
		reply.Result = &linkv1.CallToolResponse_StartReviewRound{StartReviewRound: result}
	case *linkv1.CallToolRequest_CloseReviewRound:
		rounds := p.parts().reviews
		if rounds == nil {
			return nil, connect.NewError(connect.CodeUnimplemented, errReviewsMissing)
		}
		result, err := rounds.CloseRound(ctx, tx, callerID, tool.CloseReviewRound)
		if err != nil {
			return nil, err
		}
		reply.Result = &linkv1.CallToolResponse_CloseReviewRound{CloseReviewRound: result}
	}
	return reply, nil
}

// checkTeamScope refuses a team lead's tool of a lead that the project lead keeps, or that names a
// sprint or a task of another team. A team lead plans no sprint, and the Board refuses its
// write_end_result and move_project. Every check comes before the tool writes.
func checkTeamScope(ctx context.Context, tx *store.Tx, callerID string, req *linkv1.CallToolRequest) error {
	switch tool := req.GetTool().(type) {
	case *linkv1.CallToolRequest_PlanSprint:
		return errTeamPlans
	case *linkv1.CallToolRequest_UpdateSprint:
		return board.CheckTeamSprint(ctx, tx, callerID, tool.UpdateSprint.GetSprintId())
	case *linkv1.CallToolRequest_MoveSprint:
		return board.CheckTeamSprint(ctx, tx, callerID, tool.MoveSprint.GetSprintId())
	case *linkv1.CallToolRequest_AddTasks:
		return board.CheckTeamSprint(ctx, tx, callerID, tool.AddTasks.GetSprintId())
	case *linkv1.CallToolRequest_UpdateTask:
		return board.CheckTeamTask(ctx, tx, callerID, tool.UpdateTask.GetTaskId())
	}
	return nil
}

// assignTask gives a task to a living worker of the lead that holds none. The Board checks the
// rules first, so the brief is delivered only when the assignment will hold. The brief steers the
// worker's turn, or begins a turn of an idle worker.
func (p *Part) assignTask(ctx context.Context, tx *store.Tx, work *board.Board, machineID, leadID string, req *linkv1.AssignTaskRequest) (*linkv1.AssignTaskResult, error) {
	if err := work.CheckAssignTask(ctx, tx, leadID, req); err != nil {
		return nil, err
	}
	brief, err := board.Brief(ctx, tx, req.GetTaskId())
	if err != nil {
		return nil, err
	}
	assigned, err := work.AssignTask(ctx, tx, leadID, req)
	if err != nil {
		return nil, err
	}
	binding, err := work.AssignmentBinding(ctx, tx, req.GetWorkerId())
	if err != nil {
		return nil, err
	}
	delivered, err := p.workers.DeliverAssignment(agents.WithModelContinuation(ctx, binding), tx, machineID, leadID, req.GetWorkerId(), req.GetTaskId(), brief)
	if err != nil {
		return nil, err
	}
	delivery := linkv1.MessageWorkerDelivery_MESSAGE_WORKER_DELIVERY_STEERED
	if delivered.Turn == delivered.Item {
		delivery = linkv1.MessageWorkerDelivery_MESSAGE_WORKER_DELIVERY_BEGAN_TURN
	}
	return &linkv1.AssignTaskResult{Delivery: delivery, Turn: delivered.Turn, ModelResolution: assigned.Resolution}, nil
}

// maxFirstMessageBytes is the largest first message of a worker, as StartWorker allows.
const maxFirstMessageBytes = 32_768

// startTask returns the first message of a worker that start_worker starts: the lead's task, or,
// for a task of the board, the brief that the server composes, followed by the lead's words when it
// wrote any. The Board refuses a task that the role cannot take or that is not ready, before the
// worker exists. A role that is not a worker's role is left to StartWorker's refusal.
func (p *Part) startTask(ctx context.Context, tx *store.Tx, leadID string, sprints bool, request *linkv1.StartWorkerRequest) (string, error) {
	teamLead := request.GetRole() == linkv1.WorkerRole_WORKER_ROLE_TEAM_LEAD
	switch {
	case request.GetTeamName() != "" && (!teamLead || len(request.GetTeamName()) > 128 || strings.ContainsAny(request.GetTeamName(), "\r\n\x00")):
		return "", &agents.WorkerRefusal{Kind: linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST, Sentence: "Use team_name only for a team lead. Supply a single line of at most 128 bytes."}
	case teamLead && request.TaskId != nil:
		return "", errTeamTask
	case teamLead && !sprints && request.SprintId == nil:
		return request.GetTask(), nil
	case teamLead != (request.SprintId != nil):
		return "", errTeamSprint
	case request.TaskId == nil && !teamLead:
		return request.GetTask(), nil
	}
	work := p.work()
	if work == nil {
		return "", connect.NewError(connect.CodeUnimplemented, errBoardMissing)
	}
	if teamLead {
		// Only the project lead starts a team lead, for a sprint that no living team lead leads.
		if err := work.CheckTeamStart(ctx, tx, leadID, request.GetSprintId()); err != nil {
			return "", err
		}
		return board.TeamBrief(ctx, tx, request.GetSprintId(), request.GetTask())
	}
	role := storedRole(request.GetRole())
	if role == "" {
		return request.GetTask(), nil
	}
	if err := work.CheckStartTask(ctx, tx, leadID, request.GetTaskId(), role); err != nil {
		return "", err
	}
	brief, err := board.Brief(ctx, tx, request.GetTaskId())
	if err != nil {
		return "", err
	}
	words := strings.TrimSpace(request.GetTask())
	if words == "" {
		return brief, nil
	}
	const heading = "\n\nYour lead adds:\n"
	room := maxFirstMessageBytes - len(brief) - len(heading)
	if room <= 0 {
		return brief, nil
	}
	return brief + heading + cutText(words, room), nil
}

// holdStartTask gives the task of start_worker to the worker that it started, and returns the
// task's label. It makes the team's channel on the Message board, so the new worker shows among its
// members. Without a task it returns no label.
func (p *Part) holdStartTask(ctx context.Context, tx *store.Tx, leadID string, request *linkv1.StartWorkerRequest, workerID string) (*string, error) {
	work := p.work()
	// StartTeam creates the team channel after the named team exists.
	if work == nil || request.GetRole() == linkv1.WorkerRole_WORKER_ROLE_TEAM_LEAD {
		return nil, nil
	}
	var label *string
	if request.TaskId != nil {
		assigned, err := work.AssignTask(ctx, tx, leadID, &linkv1.AssignTaskRequest{TaskId: request.GetTaskId(), WorkerId: workerID})
		if err != nil {
			return nil, err
		}
		label = proto.String(assigned.Label)
	}
	// The project lead's team takes its need-to-know with its first worker. Stage 2, part 9.
	return label, work.TeamJoined(ctx, tx, workerID)
}

// reviewChoice returns what the start of a reviewer on a review task that the server added needs:
// the vendor of the reviewed work's holder, the workflow's rule and the worktree's start point. It
// returns nil for any other start.
func (p *Part) reviewChoice(ctx context.Context, tx *store.Tx, request *linkv1.StartWorkerRequest) (*agents.ReviewChoice, error) {
	if p.work() == nil || request.TaskId == nil || request.GetRole() != linkv1.WorkerRole_WORKER_ROLE_REVIEWER {
		return nil, nil
	}
	review, found, err := board.ReviewOf(ctx, tx, request.GetTaskId())
	if err != nil || !found {
		return nil, err
	}
	if review.StartPoint == "" && !request.GetInLeadCheckout() {
		return nil, errReviewRevision
	}
	return &agents.ReviewChoice{SubjectVendor: review.SubjectVendor, Rule: review.Rule, StartPoint: review.StartPoint, SubjectAgent: review.SubjectAgent}, nil
}

// storedRole maps a role of the tools to the stored role of a worker, which the Board reads.
func storedRole(role linkv1.WorkerRole) string {
	switch role {
	case linkv1.WorkerRole_WORKER_ROLE_BUILDER:
		return "builder"
	case linkv1.WorkerRole_WORKER_ROLE_TEST_WRITER:
		return "test_writer"
	case linkv1.WorkerRole_WORKER_ROLE_REVIEWER:
		return "reviewer"
	default:
		return ""
	}
}

// cutText cuts text to at most limit bytes at a complete character.
func cutText(text string, limit int) string {
	if len(text) <= limit {
		return text
	}
	end := max(limit, 0)
	for end > 0 && !utf8.RuneStart(text[end]) {
		end--
	}
	return text[:end]
}

// PersonalFiles answers request_personal_file in Link's write. The Labels part implements it.
// Stage 2, part 9, sprint J.
type PersonalFiles interface {
	RequestPersonalFile(ctx context.Context, tx *store.Tx, machineID, agentID string, req *linkv1.RequestPersonalFileRequest) (*linkv1.RequestPersonalFileResult, error)
}

// SetPersonalFiles installs the Labels part, which answers request_personal_file. Call it once,
// before the server serves. Without it, the tool answers `unimplemented`.
func (p *Part) SetPersonalFiles(files PersonalFiles) {
	parts := p.parts()
	parts.personalFiles = files
	p.workers = parts
}

// requestPersonalFile answers request_personal_file of any working agent with tools.
func (p *Part) requestPersonalFile(ctx context.Context, tx *store.Tx, machineID, callerID string, req *linkv1.RequestPersonalFileRequest) (*linkv1.CallToolResponse, error) {
	files := p.parts().personalFiles
	if files == nil {
		return nil, connect.NewError(connect.CodeUnimplemented, errors.New("The Labels part is not installed."))
	}
	if _, err := agents.CheckToolAgent(ctx, tx, machineID, callerID); err != nil {
		return nil, err
	}
	result, err := files.RequestPersonalFile(ctx, tx, machineID, callerID, req)
	// The refusals "the owner was asked" and "the owner denied it" follow a write of the same call.
	// A returned error would undo that write, so the refusal is a reply here.
	var refusal *agents.WorkerRefusal
	if errors.As(err, &refusal) {
		return &linkv1.CallToolResponse{Result: &linkv1.CallToolResponse_Refusal{Refusal: &linkv1.ToolRefusal{
			Kind: refusal.Kind, Sentence: refusal.Sentence,
		}}}, nil
	}
	if err != nil {
		return nil, err
	}
	return &linkv1.CallToolResponse{Result: &linkv1.CallToolResponse_RequestPersonalFile{RequestPersonalFile: result}}, nil
}

// Only report aggregate Git counts for the dedicated, still checked-out
// branch. A missing or slow checkout must not hide the saved activity.
func (p *Part) addWorkerProgress(ctx context.Context, w agents.Worker, r *linkv1.ReadWorkerResult) {
	r.ObservedAt = timestamppb.Now()
	if w.LastOutputAt != nil {
		r.LastOutputAt = timestamppb.New(*w.LastOutputAt)
	}
	if w.ActiveTurn != nil {
		r.ActiveTool, r.ActiveToolStatus = w.ActiveTool, w.ActiveToolStatus
		if w.TurnStartedAt != nil {
			r.TurnStartedAt = timestamppb.New(*w.TurnStartedAt)
		}
		if w.ProgressAt != nil && w.Progress != "" {
			r.Progress, r.ProgressCut, r.ProgressAt = w.Progress, w.ProgressCut, timestamppb.New(*w.ProgressAt)
		}
	}
	if p.WorkerStatus == nil || w.Final() || w.Folder == "" || w.Branch == nil || *w.Branch == "" {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	status, err := p.WorkerStatus(ctx, w.MachineID, machinecalls.Request{Call: &linkv1.MachineCall{
		CheckoutPath: w.Folder, Kind: &linkv1.MachineCall_GitStatus{GitStatus: &linkv1.GitStatus{ParentRef: w.ParentBranch}},
	}})
	git := status.Reply.GetGitStatus()
	if err != nil || status.EndError != nil || git.GetBranch() != *w.Branch {
		return
	}
	r.ChangedPaths = proto.Uint32(uint32(len(git.Changes)))
	r.ChangedPathsTruncated = git.Truncated
	if w.ParentBranch != nil {
		r.CommitsAhead = git.Ahead
	}
}
