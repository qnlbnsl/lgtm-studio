package actions

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/structpb"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// dispatchFile is a workflow that a run starts by hand, with a run name, a concurrency group and
// three declared inputs.
func dispatchFile() *linkv1.ActionFile {
	return &linkv1.ActionFile{
		Path: buildYml, WorkflowSha256: fixtureDigest, Name: "Build", ManualEvent: "workflow_dispatch",
		RunName:          "Build ${{ inputs.mode }} ${{ inputs.count }} on ${{ github.ref_name }}",
		ConcurrencyGroup: "build-${{ github.ref }}",
		DispatchDefaults: []byte(`{"mode":"full","count":2,"label":""}`),
		DispatchInputs: []*linkv1.DispatchInput{
			{Name: "mode", Type: "choice", DefaultValue: structpb.NewStringValue("full"), Options: []string{"quick", "full"}},
			{Name: "count", Type: "number", DefaultValue: structpb.NewNumberValue(2)},
			{Name: "label", Type: "string"},
		},
	}
}

// startAgentRun calls run_action for the worker of project p1 in one write. Like Link's write, it
// keeps the call's own error, which the store replaces with its fixed sentence.
func (f *fixture) startAgentRun(req *linkv1.RunActionRequest) (*linkv1.CallToolResponse, error) {
	f.t.Helper()
	var reply *linkv1.CallToolResponse
	var callErr error
	err := f.db.Write(f.t.Context(), func(ctx context.Context, tx *store.Tx) error {
		reply, callErr = f.part.RunActionTool(ctx, tx, worker, req)
		return callErr
	})
	if callErr != nil {
		return nil, callErr
	}
	return reply, err
}

// An agent's run before any listing of its place waits for a listing of the agent's checkout, and
// then takes its title, its event, its concurrency group and its dispatch defaults from the file.
// The second rehearsal of the move found such a run with the file's name as its title and no event.
func TestAnAgentsFirstRunWaitsForTheListingOfItsCheckout(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.link.files = []*linkv1.ActionFile{dispatchFile()}
	req := &linkv1.RunActionRequest{Path: buildYml, Commit: headTwo,
		Inputs: map[string]*structpb.Value{"mode": structpb.NewStringValue("quick")}}
	for range 2 {
		if reply, err := f.startAgentRun(req); connect.CodeOf(err) != connect.CodeUnavailable {
			t.Fatalf("run_action before a listing returned %v, %v, want unavailable.", reply, err)
		}
	}
	if runs := f.runs(place{projectID: "p1"}); len(runs) != 0 {
		t.Fatalf("run_action before a listing stored %v.", runs)
	}
	f.step(f.part.listAsked(t.Context()))
	f.step(f.part.listAsked(t.Context()))
	if len(f.link.listings) != 1 || f.link.listings[0] != "/work/trees/w1" {
		t.Fatalf("The machine listed %v, want the worker's checkout once.", f.link.listings)
	}
	reply, err := f.startAgentRun(req)
	if err != nil || reply.GetRunAction().GetRunId() == "" {
		t.Fatalf("run_action after the listing returned %v, %v.", reply, err)
	}
	run := f.one(reply.GetRunAction().GetRunId())
	if run.GetName() != "Build quick 2 on lgtm/shop-w1" || run.GetCommit() != headTwo {
		t.Errorf("The agent's run is %v, want the title Build quick 2 on lgtm/shop-w1.", run)
	}
	f.step(f.db.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
		var eventName, group string
		var payload []byte
		if err := tx.QueryRow(ctx, `SELECT event_name, event_payload, concurrency_group FROM action_runs WHERE id = $1`,
			run.GetId()).Scan(&eventName, &payload, &group); err != nil {
			return err
		}
		var event struct{ Inputs map[string]any }
		if err := json.Unmarshal(payload, &event); err != nil {
			return err
		}
		if eventName != "workflow_dispatch" || group != "build-refs/heads/lgtm/shop-w1" || event.Inputs["mode"] != "quick" ||
			event.Inputs["count"] != float64(2) || event.Inputs["label"] != "" {
			t.Errorf("The run has the event %q, the group %q and the inputs %v.", eventName, group, event.Inputs)
		}
		return nil
	}))

	// A file that the new listing does not hold is not found, and the checkout is listed once more
	// only after the listing's answer has expired.
	missing := &linkv1.RunActionRequest{Path: ".github/workflows/missing.yml", Commit: headTwo}
	reply, err = f.startAgentRun(missing)
	if err != nil || reply.GetRefusal().GetKind() != linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_OTHER ||
		reply.GetRefusal().GetSentence() != errNoAction.Error() {
		t.Fatalf("run_action of a missing file returned %v, %v, want the refusal %q.", reply, err, errNoAction)
	}
	f.now = f.now.Add(listingAnswerLife)
	if _, err := f.startAgentRun(missing); connect.CodeOf(err) != connect.CodeUnavailable {
		t.Fatalf("run_action after the answer expired returned %v, want unavailable.", err)
	}
}

// A listing that fails answers the waiting call with a refusal, not with another wait.
func TestAnAgentsRunRefusedWhenTheListingFails(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.link.listErr = errors.New("no checkout")
	req := &linkv1.RunActionRequest{Path: buildYml, Commit: headTwo}
	if _, err := f.startAgentRun(req); connect.CodeOf(err) != connect.CodeUnavailable {
		t.Fatalf("run_action before a listing returned %v, want unavailable.", err)
	}
	if err := f.part.listAsked(t.Context()); err == nil {
		t.Fatal("The failed listing reported no error.")
	}
	reply, err := f.startAgentRun(req)
	if err != nil || reply.GetRefusal().GetSentence() != errListingFailed.Error() {
		t.Fatalf("run_action after the failed listing returned %v, %v, want the refusal %q.", reply, err, errListingFailed)
	}
}

// run_action refuses up front a file that the listing marks "Not run here", with the listed parts,
// and refuses inputs that the file does not declare or that do not fit their type.
func TestRunActionRefusesWhatTheListingDoesNotRun(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	listener := &linkv1.ActionFile{Path: checkYml, Name: "Retry", TriggerLines: []string{"workflow_run:"},
		Unsupported: []string{"on.workflow_run"}}
	f.link.files = []*linkv1.ActionFile{dispatchFile(), listener}
	f.list(place{projectID: "p1"})
	reply, err := f.startAgentRun(&linkv1.RunActionRequest{Path: checkYml, Commit: headTwo})
	if err != nil || reply.GetRefusal().GetKind() != linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_OTHER ||
		reply.GetRefusal().GetSentence() != "The action is not run here: on.workflow_run." {
		t.Fatalf("run_action of a workflow_run listener returned %v, %v.", reply, err)
	}
	for name, inputs := range map[string]map[string]*structpb.Value{
		"The action declares no input":       {"other": structpb.NewStringValue("x")},
		`The input "mode" must be one of`:    {"mode": structpb.NewStringValue("slow")},
		`The input "count" must be a number`: {"count": structpb.NewStringValue("many")},
	} {
		reply, err := f.startAgentRun(&linkv1.RunActionRequest{Path: buildYml, Commit: headTwo, Inputs: inputs})
		if err != nil || reply.GetRefusal().GetKind() != linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST ||
			!strings.HasPrefix(reply.GetRefusal().GetSentence(), name) {
			t.Errorf("run_action with the inputs %v returned %v, %v, want a refusal that begins %q.", inputs, reply, err, name)
		}
	}
	if runs := f.runs(place{projectID: "p1"}); len(runs) != 0 {
		t.Fatalf("The refused calls stored %v.", runs)
	}
}

// The inputs of a run follow the declared inputs of its file: each given value in its input's type,
// and the default of each other input.
func TestDispatchValuesFollowTheDeclaredInputs(t *testing.T) {
	t.Parallel()
	options := fileOptions(dispatchFile())
	options.DispatchInputs = append(options.DispatchInputs,
		dispatchInput{Name: "publish", Type: "boolean", HasDefault: true},
		dispatchInput{Name: "ticket", Type: "string", Required: true})
	options.DispatchDefaults = []byte(`{"mode":"full","count":2,"label":"","publish":false,"ticket":""}`)
	got, err := dispatchValues(map[string]*structpb.Value{
		"count": structpb.NewStringValue("5"), "publish": structpb.NewStringValue("true"),
		"label": structpb.NewNumberValue(7), "ticket": structpb.NewStringValue("T-1"),
	}, options)
	want := map[string]any{"mode": "full", "count": float64(5), "label": "7", "publish": true, "ticket": "T-1"}
	encodedGot, _ := json.Marshal(got)
	encodedWant, _ := json.Marshal(want)
	if err != nil || string(encodedGot) != string(encodedWant) {
		t.Fatalf("dispatchValues gave %s, %v, want %s.", encodedGot, err, encodedWant)
	}
	for name, given := range map[string]map[string]*structpb.Value{
		"a missing required input":    {"count": structpb.NewNumberValue(1)},
		"a boolean that is not one":   {"ticket": structpb.NewStringValue("T"), "publish": structpb.NewStringValue("yes")},
		"a number for a choice":       {"ticket": structpb.NewStringValue("T"), "mode": structpb.NewNumberValue(1)},
		"a list as a value":           {"ticket": structpb.NewListValue(&structpb.ListValue{})},
		"a name the file has not got": {"ticket": structpb.NewStringValue("T"), "extra": structpb.NewBoolValue(true)},
	} {
		if values, err := dispatchValues(given, options); !errors.As(err, new(*inputRefusal)) {
			t.Errorf("dispatchValues with %s gave %v, %v, want a refusal.", name, values, err)
		}
	}
	if _, err := dispatchValues(map[string]*structpb.Value{"x": structpb.NewStringValue("y")}, workflowOptions{}); err == nil {
		t.Error("dispatchValues gave inputs to a file that does not start with workflow_dispatch.")
	}
}
