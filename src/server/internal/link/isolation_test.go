package link

import (
	"bytes"
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

func workingIsolation() *linkv1.Isolation {
	return &linkv1.Isolation{
		Kind: linkv1.IsolationKind_ISOLATION_KIND_BUBBLEWRAP, State: linkv1.IsolationState_ISOLATION_STATE_WORKS,
		Version: proto.String("0.11.0"), NestedHarnesses: []string{"codex"},
		Limits: &linkv1.IsolationLimits{MemoryMax: 8 << 30, MemoryHigh: 6 << 30, CpuQuotaPercent: 300},
	}
}

// TestIsolationFactsBounds checks the bounds of part 12's contract: Facts whose isolation has an
// unspecified kind or state, or names outside the bounds, are refused as other invalid facts are.
func TestIsolationFactsBounds(t *testing.T) {
	t.Parallel()
	facts := func(change func(*linkv1.Isolation)) *linkv1.Facts {
		isolation := workingIsolation()
		if change != nil {
			change(isolation)
		}
		return &linkv1.Facts{Os: "Linux", Cores: 2, Isolation: isolation}
	}
	if !validFacts(&linkv1.Facts{Os: "Linux", Cores: 2}) || !validFacts(facts(nil)) {
		t.Fatal("Facts without a probe, and Facts with a working probe, must be valid.")
	}
	seatbelt := facts(func(i *linkv1.Isolation) {
		i.Kind, i.State, i.Version, i.Limits = linkv1.IsolationKind_ISOLATION_KIND_SEATBELT, linkv1.IsolationState_ISOLATION_STATE_REFUSED, nil, nil
	})
	seatbelt.Os = "macOS"
	seatbelt.Isolation.NestedHarnesses = nil
	if !validFacts(seatbelt) {
		t.Error("A refused Seatbelt probe without a version or limits must be valid.")
	}
	seatbelt.Isolation.CodexExternalSandbox = true
	if validFacts(seatbelt) {
		t.Error("A refused Seatbelt probe cannot report external isolation for Codex.")
	}
	seatbelt.Isolation.State = linkv1.IsolationState_ISOLATION_STATE_WORKS
	if !validFacts(seatbelt) {
		t.Error("A working Seatbelt probe may report external isolation for Codex.")
	}
	for name, change := range map[string]func(*linkv1.Isolation){
		"ExternalOnLinux":  func(i *linkv1.Isolation) { i.CodexExternalSandbox = true },
		"UnspecifiedKind":  func(i *linkv1.Isolation) { i.Kind = linkv1.IsolationKind_ISOLATION_KIND_UNSPECIFIED },
		"UnknownKind":      func(i *linkv1.Isolation) { i.Kind = 9 },
		"UnspecifiedState": func(i *linkv1.Isolation) { i.State = linkv1.IsolationState_ISOLATION_STATE_UNSPECIFIED },
		"UnknownState":     func(i *linkv1.Isolation) { i.State = 9 },
		"UnknownNetwork":   func(i *linkv1.Isolation) { i.PrivateNetwork = 9 },
		"LongVersion":      func(i *linkv1.Isolation) { i.Version = proto.String(strings.Repeat("1", 65)) },
		"EmptyVersion":     func(i *linkv1.Isolation) { i.Version = proto.String("") },
		"LongHarness":      func(i *linkv1.Isolation) { i.NestedHarnesses = []string{strings.Repeat("c", 33)} },
		"EmptyHarness":     func(i *linkv1.Isolation) { i.NestedHarnesses = []string{""} },
		"ManyHarnesses":    func(i *linkv1.Isolation) { i.NestedHarnesses = slices.Repeat([]string{"codex"}, 17) },
	} {
		if validFacts(facts(change)) {
			t.Errorf("%s: the facts must be refused.", name)
		}
	}
}

// TestIsolationReportReasons checks that the runner's reasons of part 12 reach the Agents part:
// isolation unavailable and the memory limit on a failed start, and the memory limit on an end.
func TestIsolationReportReasons(t *testing.T) {
	t.Parallel()
	const id = "019ae900-0000-7aba-8000-000000000001"
	for _, reason := range []linkv1.AgentReportReason{linkv1.AgentReportReason_AGENT_REPORT_REASON_ISOLATION_UNAVAILABLE,
		linkv1.AgentReportReason_AGENT_REPORT_REASON_MEMORY_LIMIT} {
		if !validAgentStartFailed(&linkv1.AgentStartFailed{AgentId: id, StartId: id, RunId: id, Reason: reason}) {
			t.Errorf("A failed start with the reason %v must be valid.", reason)
		}
	}
	if !validAgentEnded(&linkv1.AgentEnded{AgentId: id, StartId: id, RunId: id,
		Reason: linkv1.AgentReportReason_AGENT_REPORT_REASON_MEMORY_LIMIT}) {
		t.Error("An end at the memory limit must be valid.")
	}
}

// TestStartAgentReadOnlyFolders checks rule 51d of part 12: the staged copy of a start keeps the
// project's read-only folders, and a start with more than 16, or with a relative one, is refused.
func TestStartAgentReadOnlyFolders(t *testing.T) {
	t.Parallel()
	const id = "019ae900-0000-7aba-8000-000000000001"
	start := &linkv1.StartAgent{AgentId: id, Harness: "claude", ResolvedPath: "/work/sample", Goal: "Build it.",
		PermissionLevel: linkv1.PermissionLevel_PERMISSION_LEVEL_AUTOMATIC_REVIEW, ReadOnlyFolders: []string{"~/.cargo", "/opt/tools"}}
	_, copied, err := agentCommandAction(&linkv1.Command{Action: &linkv1.Command_StartAgent{StartAgent: start}})
	if err != nil || !slices.Equal(copied.GetStartAgent().GetReadOnlyFolders(), start.ReadOnlyFolders) {
		t.Fatalf("The staged start must keep the folders %v, got %v and %v.", start.ReadOnlyFolders,
			copied.GetStartAgent().GetReadOnlyFolders(), err)
	}
	for name, folders := range map[string][]string{
		"Relative": {"opt/tools"},
		"TooMany":  slices.Repeat([]string{"/opt/tools"}, 17),
		"TooLong":  {"/" + strings.Repeat("a", 1024)},
	} {
		refused := proto.CloneOf(start)
		refused.ReadOnlyFolders = folders
		if validStartAgent(refused) {
			t.Errorf("%s: the start must be refused.", name)
		}
	}
}

// TestIsolationStoredFromFacts checks rules 34 to 36 of part 12 on the server: a Facts report
// stores the machine's probe with the time of its event, the Machines page shows it, a later Facts
// report without a probe keeps it, and a report with an invalid probe changes nothing.
func TestIsolationStoredFromFacts(t *testing.T) {
	t.Parallel()
	f := newPresenceFixture(t, nil)
	m := f.machine(t, bytes.Repeat([]byte{7}, 32), "isolation facts")
	s := f.admit(t, m.ID, 1)
	f.approve(t, m.ID)
	read := func() machines.Machine {
		t.Helper()
		var machine machines.Machine
		if err := f.s.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
			var err error
			machine, err = f.r.Get(ctx, tx, m.ID)
			return err
		}); err != nil {
			t.Fatal("The machine could not be read.")
		}
		return machine
	}
	if read().LastIsolation() != nil || machines.Project(read()).GetIsolation() != nil {
		t.Fatal("A machine that reported no probe must show no isolation.")
	}

	probed := time.Date(2026, time.December, 2, 9, 30, 0, 0, time.UTC)
	event := &linkv1.Event{Number: 1, HappenedAt: timestamppb.New(probed),
		Report: &linkv1.Event_Facts{Facts: &linkv1.Facts{Os: "Linux", Cores: 2, Isolation: workingIsolation()}}}
	requireEvent(t, f, m.ID, s.ID, event, 1, true)
	machine := read()
	if !machine.IsolationWorks() {
		t.Error("A working probe must make the machine's isolation work.")
	}
	want := &lgtmv1.RunnerIsolation{
		Kind: lgtmv1.RunnerIsolationKind_RUNNER_ISOLATION_KIND_BUBBLEWRAP, State: lgtmv1.RunnerIsolationState_RUNNER_ISOLATION_STATE_WORKS,
		Version: proto.String("0.11.0"), NestedHarnesses: []string{"codex"}, ProbedAt: timestamppb.New(probed),
		Limits: &lgtmv1.RunnerIsolationLimits{MemoryMax: 8 << 30, MemoryHigh: 6 << 30, CpuQuotaPercent: 300},
	}
	if got := machines.Project(machine).GetIsolation(); !proto.Equal(got, want) {
		t.Errorf("The Machines page shows the isolation %v, want %v.", got, want)
	}

	requireEvent(t, f, m.ID, s.ID, factsEvent(2, "Linux"), 2, true)
	if got := machines.Project(read()).GetIsolation(); !proto.Equal(got, want) {
		t.Errorf("Facts without a probe must keep the last probe, got %v.", got)
	}

	invalid := workingIsolation()
	invalid.State = linkv1.IsolationState_ISOLATION_STATE_UNSPECIFIED
	requireEvent(t, f, m.ID, s.ID, &linkv1.Event{Number: 3,
		Report: &linkv1.Event_Facts{Facts: &linkv1.Facts{Os: "Linux", Cores: 2, Isolation: invalid}}}, 3, true)
	if got := machines.Project(read()).GetIsolation(); !proto.Equal(got, want) {
		t.Errorf("Facts with an invalid probe must change nothing, got %v.", got)
	}

	refused := &linkv1.Isolation{Kind: linkv1.IsolationKind_ISOLATION_KIND_BUBBLEWRAP, State: linkv1.IsolationState_ISOLATION_STATE_REFUSED}
	requireEvent(t, f, m.ID, s.ID, &linkv1.Event{Number: 4,
		Report: &linkv1.Event_Facts{Facts: &linkv1.Facts{Os: "Linux", Cores: 2, Isolation: refused}}}, 4, true)
	if read().IsolationWorks() || machines.Project(read()).GetIsolation().GetState() != lgtmv1.RunnerIsolationState_RUNNER_ISOLATION_STATE_REFUSED {
		t.Error("A refused probe must replace the working one.")
	}

	mac := factsEvent(5, "macOS")
	mac.GetFacts().Isolation = &linkv1.Isolation{Kind: linkv1.IsolationKind_ISOLATION_KIND_SEATBELT,
		State: linkv1.IsolationState_ISOLATION_STATE_WORKS, CodexExternalSandbox: true}
	requireEvent(t, f, m.ID, s.ID, mac, 5, true)
	if got := machines.Project(read()).GetIsolation(); !got.GetCodexExternalSandbox() || len(got.GetNestedHarnesses()) != 0 {
		t.Errorf("The Machines page must distinguish external isolation from nesting, got %v.", got)
	}

	older := factsEvent(6, "macOS")
	older.GetFacts().Isolation = &linkv1.Isolation{Kind: linkv1.IsolationKind_ISOLATION_KIND_SEATBELT,
		State: linkv1.IsolationState_ISOLATION_STATE_WORKS}
	requireEvent(t, f, m.ID, s.ID, older, 6, true)
	if read().LastIsolation().GetCodexExternalSandbox() {
		t.Error("An older runner's probe must clear the previous external isolation capability.")
	}
}

func TestStartAgentCheckoutRecovery(t *testing.T) {
	t.Parallel()
	const id = "019ae900-0000-7aba-8000-000000000001"
	roots := []string{strings.Repeat("a", 40)}
	start := &linkv1.StartAgent{AgentId: id, Harness: "claude", ResolvedPath: "/work/team", Goal: "Continue.",
		PermissionLevel: linkv1.PermissionLevel_PERMISSION_LEVEL_AUTOMATIC_REVIEW,
		TeamLead:        true, ImportLead: true, ToolSet: linkv1.AgentToolSet_AGENT_TOOL_SET_LEAD,
		FolderTarget: &linkv1.FolderTarget{Kind: linkv1.FolderTargetKind_FOLDER_TARGET_KIND_WORKTREE, RootCommits: roots},
		CheckoutRecovery: &linkv1.CheckoutRecovery{AgentId: id, WorktreePath: "/work/team", Branch: "lgtm/team", RepositoryPath: "/work/main",
			RepositoryTarget: &linkv1.FolderTarget{Kind: linkv1.FolderTargetKind_FOLDER_TARGET_KIND_ATTACHED, FolderId: "main", RootCommits: roots}}}
	check := func() {
		t.Helper()
		_, copied, err := agentCommandAction(&linkv1.Command{Action: &linkv1.Command_StartAgent{StartAgent: start}})
		if err != nil || !proto.Equal(start, copied.GetStartAgent()) || copied.GetStartAgent().CheckoutRecovery == start.CheckoutRecovery {
			t.Fatalf("lost the checkout assignment or tool scope in transit: %v, %v", copied, err)
		}
	}
	check()
	start.ImportRefreshCommit = strings.Repeat("b", 40)
	if validStartAgent(start) {
		t.Fatal("team lead received a refresh")
	}
	start.TeamLead = false
	start.CheckoutRecovery.Branch = "lgtm-studio-import"
	check()
	start.ImportRefreshCommit = "main"
	if validStartAgent(start) {
		t.Fatal("accepted a moving refresh target")
	}
	start.ImportRefreshCommit = ""
	start.TeamLead, start.ImportLead, start.ImportWorker = false, false, true
	start.ToolSet = linkv1.AgentToolSet_AGENT_TOOL_SET_WORKER
	check()
	start.CheckoutRecovery.WorktreePath = "/work/elsewhere"
	if validStartAgent(start) {
		t.Fatal("accepted a different checkout")
	}
}
