package teams_test

import (
	"context"
	"fmt"
	"slices"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow/workflowtest"
)

// The server refuses every tool that the profile of the caller's assignment lacks, whatever tools
// the agent's own machine offers and whatever role the agent's record names.
func TestServerRefusesToolsOutsideTheAssignment(t *testing.T) {
	t.Parallel()
	f := newBoardToolsFixture(t, &fakeWorkers{})
	workflowtest.Caller(t, f.db, testLead)
	shipped := workflow.Shipped().Workflow
	calls := 0
	for _, place := range shipped.GetAgents() {
		agent := "as-" + place.GetId()
		// The record of every agent claims the role lead. The claim gives nothing.
		workflowtest.Exec(t, f.db, `INSERT INTO agents (id, project_id, machine_id, name, role, started_by_agent_id, harness, state)
VALUES ($1, 'p1', $2, $1, 'lead', $3, 'claude', 'working')`, agent, testMachine, testLead)
		var profile *webv1.AgentProfile
		if err := f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
			run, err := workflowtest.RunOf(ctx, tx, "p1")
			if err != nil {
				return err
			}
			a, err := workflow.NewService(f.db).Assign(ctx, tx, run, agent, place.GetId(), "", 0)
			if err == nil {
				profile = a.Profile
			}
			return err
		}); err != nil {
			t.Fatal(err)
		}
		tools := (&linkv1.CallToolRequest{}).ProtoReflect().Descriptor().Oneofs().ByName("tool").Fields()
		refused := 0
		for i := range tools.Len() {
			field := tools.Get(i)
			if name := string(field.Name()); slices.Contains(profile.GetTools(), name) || name == "architecture" {
				continue
			}
			calls++
			refused++
			req := &linkv1.CallToolRequest{AgentId: agent, StartId: testStart, RunId: testRun, CallId: fmt.Sprintf("0190a000-0000-7000-8000-%012x", 0x300+calls)}
			message := req.ProtoReflect()
			message.Set(field, message.NewField(field))
			reply, err := f.call(t, req)
			if err != nil || reply.GetRefusal().GetKind() != linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_NOT_ASSIGNED {
				t.Errorf("%s by the profile %s returned %v, %v, want the refusal of the assignment.", field.Name(), profile.GetId(), reply, err)
			}
		}
		if refused == 0 {
			t.Errorf("The profile %s has every tool.", profile.GetId())
		}
	}
}
