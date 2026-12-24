package agents

import (
	"testing"

	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// selectionDescription saves a signed-in description of a harness with its models and their
// efforts, in the order given.
func (f *workersFixture) selectionDescription(t *testing.T, harness string, models map[string][]string, order ...string) {
	t.Helper()
	f.selectionDescriptionOn(t, f.connected, harness, models, order...)
}

// selectionDescriptionOn saves the description of the harness on the machine.
func (f *workersFixture) selectionDescriptionOn(t *testing.T, machine, harness string, models map[string][]string, order ...string) {
	t.Helper()
	description := &webv1.HarnessDescription{
		AdapterVersion: "1.0.0", SignedIn: true,
		Modes:               []*webv1.HarnessOption{{Id: defaultLeadMode(harness), Label: "Default"}},
		DefaultModelEfforts: []*webv1.HarnessOption{{Id: "medium", Label: "Medium"}},
		// The levels as the runner's profile reports them: Codex has no "Ask before every change".
		Levels: []webv1.PermissionLevel{1, 2, 3, 4, 5},
	}
	if harness == "codex" {
		description.Levels = []webv1.PermissionLevel{1, 3, 4, 5}
	}
	for _, id := range order {
		model := &webv1.HarnessModel{Id: id, Label: id}
		for _, effort := range models[id] {
			model.Efforts = append(model.Efforts, &webv1.HarnessOption{Id: effort, Label: effort})
		}
		description.Models = append(description.Models, model)
	}
	choice := &webv1.HarnessChoice{
		Id: recordsID(t), RunnerId: machine, Harness: harness,
		Result: &webv1.HarnessChoice_Description{Description: description},
	}
	savedChoiceDouble(t, f.leadRecordsFixture, choice, true, choice)
}

// TestStartWorkerSelection turns a worker's complexity into a model and an effort from the
// registry, among the choices of the machine's latest description. A named model or effort
// overrides that part, and the adapter's default is used when no entry is offered. The start,
// the stored record and the result carry the chosen model and effort.
func TestStartWorkerSelection(t *testing.T) {
	t.Parallel()
	f := newWorkersFixture(t, 32)
	lead := f.leadReport
	all := []string{"low", "medium", "high", "xhigh", "max"}
	f.selectionDescription(t, "claude", map[string][]string{"haiku": nil, "sonnet": all, "opus": all}, "haiku", "sonnet", "opus")

	cases := []struct {
		name          string
		request       WorkerStart
		model, effort string
	}{
		{"Low", WorkerStart{Role: webv1.AgentRole_AGENT_ROLE_BUILDER, Complexity: linkv1.WorkerComplexity_WORKER_COMPLEXITY_LOW}, "sonnet", "medium"},
		{"Unspecified", WorkerStart{Role: webv1.AgentRole_AGENT_ROLE_REVIEWER}, "opus", "high"},
		{"Medium", WorkerStart{Role: webv1.AgentRole_AGENT_ROLE_TEST_WRITER, Complexity: linkv1.WorkerComplexity_WORKER_COMPLEXITY_MEDIUM}, "opus", "high"},
		{"High", WorkerStart{Role: webv1.AgentRole_AGENT_ROLE_REVIEWER, Complexity: linkv1.WorkerComplexity_WORKER_COMPLEXITY_HIGH}, "opus", "xhigh"},
		{"NamedEffort", WorkerStart{Role: webv1.AgentRole_AGENT_ROLE_BUILDER, Complexity: linkv1.WorkerComplexity_WORKER_COMPLEXITY_LOW,
			EffortID: proto.String("max")}, "sonnet", "max"},
		{"NamedModel", WorkerStart{Role: webv1.AgentRole_AGENT_ROLE_BUILDER, Complexity: linkv1.WorkerComplexity_WORKER_COMPLEXITY_HIGH,
			ModelID: proto.String("haiku")}, "haiku", ""},
		{"NamedModelAndEffort", WorkerStart{Role: webv1.AgentRole_AGENT_ROLE_BUILDER, Complexity: linkv1.WorkerComplexity_WORKER_COMPLEXITY_LOW,
			ModelID: proto.String("opus"), EffortID: proto.String("low")}, "opus", "low"},
	}
	run := func(t *testing.T, harness string, request WorkerStart, model, effort string) {
		t.Helper()
		request.LeadID, request.Harness, request.Task = lead.agent, harness, workerTestTask
		worker, err := f.start(t, request)
		if err != nil {
			t.Fatalf("The worker was refused: %v", err)
		}
		if worker.ModelID != model || worker.EffortID != effort {
			t.Fatalf("The result named %q at %q, want %q at %q.", worker.ModelID, worker.EffortID, model, effort)
		}
		start := f.lastStart(t)
		if start.GetAgentId() != worker.ID || start.GetModelId() != model || start.GetEffortId() != effort ||
			(start.ModelId != nil) != (model != "") || (start.EffortId != nil) != (effort != "") {
			t.Fatalf("The StartAgent carried %v at %v, want %q at %q.", start.ModelId, start.EffortId, model, effort)
		}
		record := f.record(t, worker.ID)
		if record.GetModelId() != model || record.GetEffortId() != effort || record.GetHarness() != harness {
			t.Fatalf("The stored worker has %q at %q on %q, want %q at %q on %q.",
				record.GetModelId(), record.GetEffortId(), record.GetHarness(), model, effort, harness)
		}
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Serial. The cases share the agent fixture and its state.
			run(t, "claude", tc.request, tc.model, tc.effort)
		})
	}

	t.Run("NextEntry", func(t *testing.T) {
		// Serial. The cases share the agent fixture and its state.
		// Without xhigh, the next entry of a high task is taken.
		f.selectionDescription(t, "claude", map[string][]string{"opus": {"low", "medium", "high", "max"}}, "opus")
		run(t, "claude", WorkerStart{Role: webv1.AgentRole_AGENT_ROLE_BUILDER, Complexity: linkv1.WorkerComplexity_WORKER_COMPLEXITY_HIGH}, "opus", "high")
	})
	t.Run("AdapterDefault", func(t *testing.T) {
		// Serial. The cases share the agent fixture and its state.
		// No entry is offered, so the adapter's defaults are used, with a named effort kept.
		f.selectionDescription(t, "claude", map[string][]string{"first": {"first-effort"}}, "first")
		run(t, "claude", WorkerStart{Role: webv1.AgentRole_AGENT_ROLE_BUILDER, Complexity: linkv1.WorkerComplexity_WORKER_COMPLEXITY_LOW}, "", "")
		run(t, "claude", WorkerStart{Role: webv1.AgentRole_AGENT_ROLE_BUILDER, EffortID: proto.String("medium")}, "", "medium")
	})
	t.Run("Codex", func(t *testing.T) {
		// Serial. The cases share the agent fixture and its state.
		// A Claude Code lead starts a Codex reviewer.
		f.selectionDescription(t, "codex", map[string][]string{"gpt-6.2-sol": {"low", "medium", "high", "xhigh"}}, "gpt-6.2-sol")
		run(t, "codex", WorkerStart{Role: webv1.AgentRole_AGENT_ROLE_REVIEWER, Complexity: linkv1.WorkerComplexity_WORKER_COMPLEXITY_HIGH}, "gpt-6.2-sol", "xhigh")
		run(t, "codex", WorkerStart{Role: webv1.AgentRole_AGENT_ROLE_BUILDER, Complexity: linkv1.WorkerComplexity_WORKER_COMPLEXITY_LOW}, "gpt-6.2-sol", "medium")
	})
	t.Run("UnknownComplexity", func(t *testing.T) {
		// Serial. The cases share the agent fixture and its state.
		_, err := f.start(t, WorkerStart{LeadID: lead.agent, Role: webv1.AgentRole_AGENT_ROLE_BUILDER, Task: workerTestTask,
			Harness: "claude", Complexity: linkv1.WorkerComplexity(9)})
		requireWorkerRefusal(t, err, linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST)
	})
	t.Run("UnknownHarness", func(t *testing.T) {
		// Serial. The cases share the agent fixture and its state.
		_, err := f.start(t, WorkerStart{LeadID: lead.agent, Role: webv1.AgentRole_AGENT_ROLE_BUILDER, Task: workerTestTask, Harness: "antigravity"})
		requireWorkerRefusal(t, err, linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_CHOICE_UNAVAILABLE)
	})
}

func TestWorkerScoutingBoundary(t *testing.T) {
	t.Parallel()
	const (
		reviewer = webv1.AgentRole_AGENT_ROLE_REVIEWER
		builder  = webv1.AgentRole_AGENT_ROLE_BUILDER
		readOnly = webv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY
		reviews  = webv1.ModelCapability_MODEL_CAPABILITY_REVIEWS
		scouting = webv1.ModelCapability_MODEL_CAPABILITY_READ_ONLY_SCOUTING
		writes   = webv1.ModelCapability_MODEL_CAPABILITY_WRITES_CODE
	)
	for _, tc := range []struct {
		name    string
		role    webv1.AgentRole
		level   webv1.PermissionLevel
		caps    []webv1.ModelCapability
		want    bool
		refusal error
	}{
		{"read only import reviewer", reviewer, readOnly, []webv1.ModelCapability{reviews}, false, nil},
		{"reviewer without extra capabilities", reviewer, readOnly, nil, false, nil},
		{"cannot drop requested restriction", reviewer, webv1.PermissionLevel_PERMISSION_LEVEL_FULL_ACCESS, []webv1.ModelCapability{reviews}, false, errWorkerBoundary},
		{"scout", builder, readOnly, []webv1.ModelCapability{scouting}, true, nil},
		{"builder lacks scouting", builder, readOnly, nil, false, errWorkerBoundary},
		{"builder writes", builder, readOnly, []webv1.ModelCapability{scouting, writes}, false, errWorkerBoundary},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			request := WorkerStart{Role: tc.role, PermissionLevel: tc.level, RequiredCapabilities: tc.caps, ReadOnlyBoundary: true}
			got, err := request.scoutingBoundary()
			if got != tc.want || err != tc.refusal {
				t.Fatalf("scouting = %v, refusal = %v", got, err)
			}
		})
	}
}
