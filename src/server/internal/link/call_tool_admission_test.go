package link

import (
	"strings"
	"testing"

	"google.golang.org/protobuf/reflect/protoreflect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// admissionCall is a call with valid correlation values and no tool.
func admissionCall() *linkv1.CallToolRequest {
	return &linkv1.CallToolRequest{
		AgentId: "0190f5c2-7a1b-7c3d-8e4f-0123456789ab",
		StartId: "0190f5c2-7a1b-7c3d-9e4f-0123456789ac",
		RunId:   "0190f5c2-7a1b-7c3d-ae4f-0123456789ad",
		CallId:  "0190f5c2-7a1b-7c3d-be4f-0123456789ae",
	}
}

// Link admits every tool of the contract when its request is present, so that the tools of the
// Board, of the build loop and of the agent of a repository reach their parts. A call without a
// tool, with an absent request, or with a malformed correlation value is refused. A value that the
// agent chose beyond a bound of the contract is admitted, because the answering part refuses it
// with a ToolRefusal that the agent reads. The whole call stays within the limit of a unary call.
func TestValidCallToolAdmitsEveryTool(t *testing.T) {
	arms := admissionCall().ProtoReflect().Descriptor().Oneofs().ByName("tool").Fields()
	// The five tools of sprint 7, the 26 tools of stage 1, the nine tools of stage 2, the tools for
	// reading Actions runs and editing OpenPencil designs, answer_worker and the promoted history tool and the two repository
	// chat tools, plus the shared browser tab and session reports, and the tools of the dedicated
	// Architecture agent, which share one arm. The saved design reader, managed import preview and
	// baseline deferral bring the total to 52.
	const wantTools = 52
	if arms.Len() != wantTools {
		t.Fatalf("The contract offers %d tools, want %d. Check that Link admits any new tool on purpose.", arms.Len(), wantTools)
	}
	for i := range arms.Len() {
		arm := arms.Get(i)
		call := admissionCall()
		request := call.ProtoReflect()
		request.Set(arm, protoreflect.ValueOfMessage(request.NewField(arm).Message()))
		if !validCallTool(call) {
			t.Errorf("Link refused the tool %s with an empty request, want it admitted.", arm.Name())
		}
	}

	if validCallTool(admissionCall()) {
		t.Error("Link admitted a call that names no tool.")
	}
	absent := admissionCall()
	absent.Tool = &linkv1.CallToolRequest_PlanSprint{}
	if validCallTool(absent) {
		t.Error("Link admitted plan_sprint without its request.")
	}
	badCall := admissionCall()
	badCall.CallId = "not-a-uuid"
	badCall.Tool = &linkv1.CallToolRequest_ClaimTask{ClaimTask: &linkv1.ClaimTaskRequest{}}
	if validCallTool(badCall) {
		t.Error("Link admitted claim_task with a malformed call identifier.")
	}

	// A post of 8,193 bytes passes the contract's bound of 8,192, which is the Board's refusal.
	long := admissionCall()
	long.Tool = &linkv1.CallToolRequest_Post{Post: &linkv1.PostRequest{Text: strings.Repeat("a", 8193)}}
	if !validCallTool(long) {
		t.Error("Link refused a post beyond the bound of its text, want the Board to refuse it to the agent.")
	}
	huge := admissionCall()
	huge.Tool = &linkv1.CallToolRequest_Post{Post: &linkv1.PostRequest{Text: strings.Repeat("a", unaryLinkLimit)}}
	if validCallTool(huge) {
		t.Error("Link admitted a call larger than the limit of a unary call.")
	}
}
