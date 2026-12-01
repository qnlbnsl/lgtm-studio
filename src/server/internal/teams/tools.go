package teams

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// lastAnswerLimit is the most bytes of a worker's last answer that read_worker returns.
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
	hash, err := requestHash(req)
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
		reply := &linkv1.CallToolResponse{}
		if err := proto.Unmarshal(storedReply, reply); err != nil || reply.GetResult() == nil {
			return nil, connect.NewError(connect.CodeInternal, errUnknownToolReply)
		}
		return reply, nil
	case !errors.Is(err, pgx.ErrNoRows):
		return nil, err
	}

	reply, err := p.call(ctx, tx, machineID, req)
	if errors.Is(err, link.ErrAgentStartsNotReady) {
		// The start gate opens again shortly, and the client tries the call again.
		return nil, connect.NewError(connect.CodeUnavailable, errStartsNotReady)
	}
	if err != nil {
		return nil, err
	}
	encoded, err := proto.MarshalOptions{Deterministic: true}.Marshal(reply)
	if err != nil {
		return nil, err
	}
	// Link refuses every call of an earlier start, so its receipts are no longer needed.
	if _, err := tx.Exec(ctx, "DELETE FROM tool_call_receipts WHERE agent_id = $1 AND start_id <> $2",
		req.GetAgentId(), req.GetStartId()); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, `
INSERT INTO tool_call_receipts (agent_id, start_id, call_id, request_sha256, reply) VALUES ($1, $2, $3, $4, $5)`,
		req.GetAgentId(), req.GetStartId(), req.GetCallId(), hash, encoded); err != nil {
		return nil, err
	}
	return reply, nil
}

// requestHash is the SHA-256 of the call's agent, start, call identifier and tool request. The
// run is left out, because Link checks it, and a repeated call of the same start keeps its run.
func requestHash(req *linkv1.CallToolRequest) ([]byte, error) {
	key := &linkv1.CallToolRequest{AgentId: req.GetAgentId(), StartId: req.GetStartId(), CallId: req.GetCallId(), Tool: req.GetTool()}
	encoded, err := proto.MarshalOptions{Deterministic: true}.Marshal(key)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(encoded)
	return sum[:], nil
}

// call runs the tool. A *agents.WorkerRefusal becomes the reply's refusal.
func (p *Part) call(ctx context.Context, tx *store.Tx, machineID string, req *linkv1.CallToolRequest) (*linkv1.CallToolResponse, error) {
	reply, err := p.run(ctx, tx, machineID, req)
	var refusal *agents.WorkerRefusal
	if errors.As(err, &refusal) {
		return &linkv1.CallToolResponse{Result: &linkv1.CallToolResponse_Refusal{Refusal: &linkv1.ToolRefusal{
			Kind: refusal.Kind, Sentence: refusal.Sentence,
		}}}, nil
	}
	return reply, err
}

func (p *Part) run(ctx context.Context, tx *store.Tx, machineID string, req *linkv1.CallToolRequest) (*linkv1.CallToolResponse, error) {
	leadID := req.GetAgentId()
	if err := p.workers.CheckCaller(ctx, tx, machineID, leadID); err != nil {
		return nil, err
	}
	switch tool := req.GetTool().(type) {
	case *linkv1.CallToolRequest_StartWorker:
		request := tool.StartWorker
		started, err := p.workers.StartWorker(ctx, tx, machineID, agents.WorkerStart{
			LeadID:          leadID,
			Role:            agentRole(request.GetRole()),
			Task:            request.GetTask(),
			Harness:         request.GetHarness(),
			ModelID:         request.ModelId,
			EffortID:        request.EffortId,
			Complexity:      request.GetComplexity(),
			PermissionLevel: webv1.PermissionLevel(request.GetPermissionLevel()),
			Branch:          request.Branch,
			InLeadCheckout:  request.GetInLeadCheckout(),
		})
		if err != nil {
			return nil, err
		}
		return &linkv1.CallToolResponse{Result: &linkv1.CallToolResponse_StartWorker{StartWorker: &linkv1.StartWorkerResult{
			WorkerId: started.ID, Name: started.Name, Branch: started.Branch,
			ModelId: started.ModelID, EffortId: started.EffortID,
		}}}, nil

	case *linkv1.CallToolRequest_MessageWorker:
		request := tool.MessageWorker
		delivered, err := p.workers.MessageWorker(ctx, tx, machineID, leadID, request.GetWorkerId(), request.GetText())
		if err != nil {
			return nil, err
		}
		delivery := linkv1.MessageWorkerDelivery_MESSAGE_WORKER_DELIVERY_STEERED
		if delivered.Turn == delivered.Item {
			delivery = linkv1.MessageWorkerDelivery_MESSAGE_WORKER_DELIVERY_BEGAN_TURN
		}
		return &linkv1.CallToolResponse{Result: &linkv1.CallToolResponse_MessageWorker{MessageWorker: &linkv1.MessageWorkerResult{
			Delivery: delivery, Turn: delivered.Turn,
		}}}, nil

	case *linkv1.CallToolRequest_ReadWorker:
		worker, err := p.workers.ReadWorker(ctx, tx, leadID, tool.ReadWorker.GetWorkerId())
		if err != nil {
			return nil, err
		}
		answer, cut, err := p.workers.LastAnswer(ctx, tx, worker.ID, lastAnswerLimit)
		if err != nil {
			return nil, err
		}
		result := &linkv1.ReadWorkerResult{
			State: workerState(worker.State), Branch: worker.Branch, Folder: worker.Folder,
			LastAnswer: answer, LastAnswerCut: cut,
		}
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
		if err := p.workers.StopWorker(ctx, tx, machineID, leadID, tool.StopWorker.GetWorkerId()); err != nil {
			return nil, err
		}
		return &linkv1.CallToolResponse{Result: &linkv1.CallToolResponse_StopWorker{StopWorker: &linkv1.StopWorkerResult{}}}, nil

	case *linkv1.CallToolRequest_ListWorkers:
		workers, err := p.workers.ListWorkers(ctx, tx, leadID)
		if err != nil {
			return nil, err
		}
		result := &linkv1.ListWorkersResult{Workers: make([]*linkv1.WorkerSummary, 0, len(workers))}
		for _, worker := range workers {
			result.Workers = append(result.Workers, &linkv1.WorkerSummary{
				WorkerId: worker.ID, Name: worker.Name, Role: workerRole(worker.Role), State: workerState(worker.State),
			})
		}
		return &linkv1.CallToolResponse{Result: &linkv1.CallToolResponse_ListWorkers{ListWorkers: result}}, nil

	default:
		// Link admits only the five tools, so this is a request that Link would have refused.
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("The call names no tool."))
	}
}

// agentRole maps a role of the tools to the role of an agent. Any other value is unspecified,
// which StartWorker refuses.
func agentRole(role linkv1.WorkerRole) webv1.AgentRole {
	switch role {
	case linkv1.WorkerRole_WORKER_ROLE_BUILDER:
		return webv1.AgentRole_AGENT_ROLE_BUILDER
	case linkv1.WorkerRole_WORKER_ROLE_TEST_WRITER:
		return webv1.AgentRole_AGENT_ROLE_TEST_WRITER
	case linkv1.WorkerRole_WORKER_ROLE_REVIEWER:
		return webv1.AgentRole_AGENT_ROLE_REVIEWER
	default:
		return webv1.AgentRole_AGENT_ROLE_UNSPECIFIED
	}
}

func workerRole(role webv1.AgentRole) linkv1.WorkerRole {
	switch role {
	case webv1.AgentRole_AGENT_ROLE_BUILDER:
		return linkv1.WorkerRole_WORKER_ROLE_BUILDER
	case webv1.AgentRole_AGENT_ROLE_TEST_WRITER:
		return linkv1.WorkerRole_WORKER_ROLE_TEST_WRITER
	case webv1.AgentRole_AGENT_ROLE_REVIEWER:
		return linkv1.WorkerRole_WORKER_ROLE_REVIEWER
	default:
		return linkv1.WorkerRole_WORKER_ROLE_UNSPECIFIED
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

// failureSentences are the server's fixed sentences for the stored failure reasons of an agent.
var failureSentences = map[string]string{
	"adapter_missing":        "The harness's adapter is missing on the machine.",
	"signed_out":             "The harness is not signed in on the machine.",
	"choice_refused":         "The harness refused the model, the effort or the permission level.",
	"start_timed_out":        "The start did not finish in time.",
	"start_not_delivered":    "The start did not reach the machine.",
	"start_interrupted":      "The start was interrupted.",
	"folder_missing":         "The folder is missing on the machine.",
	"folder_changed":         "The folder was replaced while the agent worked.",
	"process_ended":          "The harness's process died.",
	"cancel_ignored":         "The harness ignored a cancellation.",
	"client_restarted":       "The client restarted.",
	"machine_did_not_answer": "The machine did not answer.",
	"machine_removed":        "The machine was removed.",
	"history_restored":       "The machine's history was restored to the server's state.",
	"process_not_reported":   "The client did not report the harness's process.",
	"session_missing":        "The saved session is missing.",
	"instructions_missing":   "The start's instructions could not be fetched or did not match.",
	"worktree_refused":       "The worktree could not be made.",
}

// FailureSentence returns the server's fixed sentence for a stored failure reason of an agent.
func FailureSentence(reason string) string {
	if sentence, ok := failureSentences[reason]; ok {
		return sentence
	}
	return "The agent errored for another reason."
}
