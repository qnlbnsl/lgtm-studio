package link

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/foldertarget"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
)

// The tests of the repository commands of stage 1, part 5 in the Link part (s1-repo-L1).

const (
	repoOperation = "019abcde-0005-7000-8000-000000000005"
	repoCommand   = "019abcde-0006-7000-8000-000000000006"
)

func repositoryActionCases() []sprintFiveActionCase {
	return []sprintFiveActionCase{
		{
			label: "clone_repository", kind: CommandCloneRepository, owner: "projects", ttl: 20 * time.Second,
			action: &linkv1.Command{Action: &linkv1.Command_CloneRepository{CloneRepository: &linkv1.CloneRepository{
				OperationId: repoOperation, CloneLink: "ssh://git@example.com/owner/fixture.git",
				Name: "fixture", ExpectedRoot: "/fixture/repositories",
			}}},
			result: linkv1.CommandOutcome_COMMAND_OUTCOME_DONE, outcome: OutcomeDone,
		},
		{
			label: "merge_branch", kind: CommandMergeBranch, owner: "projects", ttl: 20 * time.Second,
			action: &linkv1.Command{Action: &linkv1.Command_MergeBranch{MergeBranch: &linkv1.MergeBranch{
				OperationId: repoOperation, ResolvedPath: "/fixture/checkout", FirstCommit: proto.String("aabbcc"),
				Target: "main", Branch: "lgtm/quiet-river-a1b2c3", Message: "Merge the fixture project.",
			}}},
			result: linkv1.CommandOutcome_COMMAND_OUTCOME_DONE, outcome: OutcomeDone,
		},
		{
			label: "read_branch_log", kind: CommandReadBranchLog, owner: "projects", ttl: 20 * time.Second,
			action: &linkv1.Command{Action: &linkv1.Command_ReadBranchLog{ReadBranchLog: &linkv1.ReadBranchLog{
				OperationId: repoOperation, ResolvedPath: "/fixture/checkout", Branch: "main", Limit: 50,
			}}},
			result: linkv1.CommandOutcome_COMMAND_OUTCOME_FAILED, outcome: OutcomeFailed,
		},
	}
}

func TestRepositoryCommandBounds(t *testing.T) {
	t.Parallel()
	for _, tc := range repositoryActionCases() {
		t.Run(tc.label, func(t *testing.T) {
			t.Parallel()
			requireSprintFiveActionShape(t, tc.label, tc.action)
		})
	}
	clone := func(change func(*linkv1.CloneRepository)) *linkv1.Command {
		command := proto.CloneOf(repositoryActionCases()[0].action)
		change(command.GetCloneRepository())
		return command
	}
	merge := func(change func(*linkv1.MergeBranch)) *linkv1.Command {
		command := proto.CloneOf(repositoryActionCases()[1].action)
		change(command.GetMergeBranch())
		return command
	}
	read := func(change func(*linkv1.ReadBranchLog)) *linkv1.Command {
		command := proto.CloneOf(repositoryActionCases()[2].action)
		change(command.GetReadBranchLog())
		return command
	}
	allowed := map[string]*linkv1.Command{
		"an HTTPS link with a user":      clone(func(c *linkv1.CloneRepository) { c.CloneLink = "https://user@example.com/owner/fixture.git" }),
		"a short SSH link":               clone(func(c *linkv1.CloneRepository) { c.CloneLink = "git@example.com:owner/fixture.git" }),
		"a link of 2,048 bytes":          clone(func(c *linkv1.CloneRepository) { c.CloneLink = "https://example.com/" + strings.Repeat("a", 2028) }),
		"a merge with an empty message":  merge(func(m *linkv1.MergeBranch) { m.Message = "" }),
		"a merge message of 4,096 bytes": merge(func(m *linkv1.MergeBranch) { m.Message = strings.Repeat("m", 4096) }),
		"a target of 255 bytes":          merge(func(m *linkv1.MergeBranch) { m.Target = strings.Repeat("t", 255) }),
		"a log of one commit":            read(func(r *linkv1.ReadBranchLog) { r.Limit = 1 }),
		"a log of an attached folder": read(func(r *linkv1.ReadBranchLog) {
			r.FolderTarget = foldertarget.Attached(repoOperation, []string{"aabbcc", "ddeeff"})
		}),
	}
	for name, command := range allowed {
		if _, _, err := commandAction(command); err != nil {
			t.Errorf("The outbox refused %s.", name)
		}
	}
	broken := map[string]*linkv1.Command{
		"a clone without a command":          {Action: &linkv1.Command_CloneRepository{}},
		"a clone with a bad operation":       clone(func(c *linkv1.CloneRepository) { c.OperationId = "operation" }),
		"a clone without a link":             clone(func(c *linkv1.CloneRepository) { c.CloneLink = "" }),
		"a link with a password":             clone(func(c *linkv1.CloneRepository) { c.CloneLink = "https://user:secret@example.com/fixture.git" }),
		"a link with a space":                clone(func(c *linkv1.CloneRepository) { c.CloneLink = "https://example.com/a b.git" }),
		"a link with a control character":    clone(func(c *linkv1.CloneRepository) { c.CloneLink = "https://example.com/a\tb.git" }),
		"a link of 2,049 bytes":              clone(func(c *linkv1.CloneRepository) { c.CloneLink = "https://example.com/" + strings.Repeat("a", 2029) }),
		"a clone name with a slash":          clone(func(c *linkv1.CloneRepository) { c.Name = "a/b" }),
		"a clone name of dots":               clone(func(c *linkv1.CloneRepository) { c.Name = ".." }),
		"a relative clone root":              clone(func(c *linkv1.CloneRepository) { c.ExpectedRoot = "fixture/repositories" }),
		"a merge without a command":          {Action: &linkv1.Command_MergeBranch{}},
		"a merge with a relative path":       merge(func(m *linkv1.MergeBranch) { m.ResolvedPath = "fixture/checkout" }),
		"a merge without a target":           merge(func(m *linkv1.MergeBranch) { m.Target = "" }),
		"a merge target of 256 bytes":        merge(func(m *linkv1.MergeBranch) { m.Target = strings.Repeat("t", 256) }),
		"a merge branch that Git refuses":    merge(func(m *linkv1.MergeBranch) { m.Branch = "lgtm/../main" }),
		"a merge branch that is an option":   merge(func(m *linkv1.MergeBranch) { m.Branch = "-D" }),
		"a merge message of 4,097 bytes":     merge(func(m *linkv1.MergeBranch) { m.Message = strings.Repeat("m", 4097) }),
		"a merge first commit of 129 bytes":  merge(func(m *linkv1.MergeBranch) { m.FirstCommit = proto.String(strings.Repeat("a", 129)) }),
		"a log without a command":            {Action: &linkv1.Command_ReadBranchLog{}},
		"a log of no commits":                read(func(r *linkv1.ReadBranchLog) { r.Limit = 0 }),
		"a log of 51 commits":                read(func(r *linkv1.ReadBranchLog) { r.Limit = 51 }),
		"a log without a branch":             read(func(r *linkv1.ReadBranchLog) { r.Branch = "" }),
		"a log with a bad operation":         read(func(r *linkv1.ReadBranchLog) { r.OperationId = "" }),
		"a log of a path that is not clean":  read(func(r *linkv1.ReadBranchLog) { r.ResolvedPath = "/fixture/../checkout" }),
		"a merge with a nul in its message":  merge(func(m *linkv1.MergeBranch) { m.Message = "a\x00" }),
		"a clone path above the path budget": clone(func(c *linkv1.CloneRepository) { c.ExpectedRoot = "/" + strings.Repeat("r", 8186) }),
	}
	for name, command := range broken {
		if _, _, err := commandAction(command); !errors.Is(err, ErrInvalidMessage) {
			t.Errorf("The outbox accepted %s.", name)
		}
	}
}

func TestTestedMergeKeepsTheGuardInTheOutbox(t *testing.T) {
	t.Parallel()
	cmd := repositoryActionCases()[1].action
	m := cmd.GetMergeBranch()
	m.ExpectedHead = strings.Repeat("c", 40)
	m.TestedBranch = m.Branch
	if _, _, err := commandAction(cmd); err == nil {
		t.Fatal("a guarded command may not be executable as an ordinary merge")
	}
	m.Branch = ""
	cleaned := cleanMergeBranch(m)
	if !proto.Equal(cleaned, m) {
		t.Fatalf("the outbox dropped the tested branch or its commit: %v", cleaned)
	}
	m.ExpectedHead = ""
	if _, _, err := commandAction(cmd); err == nil {
		t.Fatal("the guarded branch needs a commit")
	}
}

func repositoryClonedReport() *linkv1.Event {
	return &linkv1.Event{Report: &linkv1.Event_RepositoryCloned{RepositoryCloned: &linkv1.RepositoryCloned{
		OperationId: repoOperation, CommandId: repoCommand,
		Result: &linkv1.RepositoryCloned_Facts{Facts: &linkv1.FolderFacts{
			ResolvedPath: "/fixture/repositories/fixture", Name: "fixture", MainBranch: "main",
			CheckedOutBranch: proto.String("main"), FirstCommit: proto.String("aabbcc"),
			Remote: proto.String("ssh://git@example.com/owner/fixture.git"),
		}},
	}}}
}

func branchMergedReport() *linkv1.Event {
	return &linkv1.Event{Report: &linkv1.Event_BranchMerged{BranchMerged: &linkv1.BranchMerged{
		OperationId: repoOperation, CommandId: repoCommand,
		Result: &linkv1.BranchMerged_Merged{Merged: &linkv1.MergeDone{MergeCommit: "ddeeff", BranchHead: "aabbcc"}},
	}}}
}

func branchLogSeenReport() *linkv1.Event {
	return &linkv1.Event{Report: &linkv1.Event_BranchLogSeen{BranchLogSeen: &linkv1.BranchLogSeen{
		OperationId: repoOperation, CommandId: repoCommand,
		Result: &linkv1.BranchLogSeen_Log{Log: &linkv1.BranchLog{Commits: []*linkv1.BranchCommit{
			{Commit: "aabbcc", Subject: "Add the fixture.", Author: "Maya Okafor", CommittedUnix: 1789366800},
		}}},
	}}}
}

func TestRepositoryReportShapes(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name  string
		kind  ReportKind
		event *linkv1.Event
	}{
		{"RepositoryCloned", ReportRepositoryCloned, repositoryClonedReport()},
		{"BranchMerged", ReportBranchMerged, branchMergedReport()},
		{"BranchLogSeen", ReportBranchLogSeen, branchLogSeenReport()},
	} {
		if got := ordinaryReportKind(tc.event); got != tc.kind {
			t.Errorf("The inbox classified a whole %s report as %q.", tc.name, got)
		}
	}

	cloned := func(change func(*linkv1.RepositoryCloned)) *linkv1.Event {
		event := repositoryClonedReport()
		change(event.GetRepositoryCloned())
		return event
	}
	merged := func(change func(*linkv1.BranchMerged)) *linkv1.Event {
		event := branchMergedReport()
		change(event.GetBranchMerged())
		return event
	}
	logged := func(change func(*linkv1.BranchLogSeen)) *linkv1.Event {
		event := branchLogSeenReport()
		change(event.GetBranchLogSeen())
		return event
	}
	conflict := func(paths int, cut bool) func(*linkv1.BranchMerged) {
		return func(m *linkv1.BranchMerged) {
			m.Result = &linkv1.BranchMerged_Refusal{Refusal: linkv1.MergeRefusal_MERGE_REFUSAL_CONFLICT}
			m.ConflictedPaths = make([]string, paths)
			for i := range m.ConflictedPaths {
				m.ConflictedPaths[i] = "src/file.go"
			}
			m.ConflictedPathsCut = cut
		}
	}
	whole := map[string]*linkv1.Event{
		"a clone refused for a timeout": cloned(func(c *linkv1.RepositoryCloned) {
			c.Result = &linkv1.RepositoryCloned_Refusal{Refusal: linkv1.CloneRefusal_CLONE_REFUSAL_TIMED_OUT}
		}),
		"a branch merged already": merged(func(m *linkv1.BranchMerged) {
			m.Result = &linkv1.BranchMerged_Merged{Merged: &linkv1.MergeDone{BranchHead: "aabbcc", AlreadyMerged: true}}
		}),
		"a conflict with 50 cut paths": merged(conflict(50, true)),
		"a refusal for a busy target": merged(func(m *linkv1.BranchMerged) {
			m.Result = &linkv1.BranchMerged_Refusal{Refusal: linkv1.MergeRefusal_MERGE_REFUSAL_TARGET_BUSY}
		}),
		"a missing branch": logged(func(l *linkv1.BranchLogSeen) {
			l.Result = &linkv1.BranchLogSeen_Log{Log: &linkv1.BranchLog{BranchMissing: true}}
		}),
		"a log of 50 commits with empty masked text": logged(func(l *linkv1.BranchLogSeen) {
			commits := make([]*linkv1.BranchCommit, 50)
			for i := range commits {
				commits[i] = &linkv1.BranchCommit{Commit: "aabbcc"}
			}
			l.GetLog().Commits = commits
		}),
		"a refused log": logged(func(l *linkv1.BranchLogSeen) {
			l.Result = &linkv1.BranchLogSeen_Refusal{Refusal: linkv1.FolderRefusal_FOLDER_REFUSAL_NOT_A_GIT_REPOSITORY}
		}),
		// The faults of the rule of identity of issue 2033.
		"a log of another repository": logged(func(l *linkv1.BranchLogSeen) {
			l.Result = &linkv1.BranchLogSeen_Refusal{Refusal: linkv1.FolderRefusal_FOLDER_REFUSAL_OTHER_REPOSITORY}
		}),
		"a merge into another repository": merged(func(m *linkv1.BranchMerged) {
			m.Result = &linkv1.BranchMerged_Refusal{Refusal: linkv1.MergeRefusal_MERGE_REFUSAL_OTHER_REPOSITORY}
		}),
		"a merge into a folder that is not a repository": merged(func(m *linkv1.BranchMerged) {
			m.Result = &linkv1.BranchMerged_Refusal{Refusal: linkv1.MergeRefusal_MERGE_REFUSAL_NOT_A_GIT_REPOSITORY}
		}),
	}
	for name, event := range whole {
		if ordinaryReportKind(event) == "" {
			t.Errorf("The inbox refused %s.", name)
		}
	}
	broken := map[string]*linkv1.Event{
		"a clone without an operation":   cloned(func(c *linkv1.RepositoryCloned) { c.OperationId = "" }),
		"a clone without a command":      cloned(func(c *linkv1.RepositoryCloned) { c.CommandId = "command" }),
		"a clone without a result":       cloned(func(c *linkv1.RepositoryCloned) { c.Result = nil }),
		"a clone with a relative folder": cloned(func(c *linkv1.RepositoryCloned) { c.GetFacts().ResolvedPath = "fixture" }),
		"a clone with an unknown refusal": cloned(func(c *linkv1.RepositoryCloned) {
			c.Result = &linkv1.RepositoryCloned_Refusal{Refusal: linkv1.CloneRefusal_CLONE_REFUSAL_PARENT_NOT_WRITABLE + 1}
		}),
		"a clone with no refusal": cloned(func(c *linkv1.RepositoryCloned) {
			c.Result = &linkv1.RepositoryCloned_Refusal{}
		}),
		"a merge without a head": merged(func(m *linkv1.BranchMerged) { m.GetMerged().BranchHead = "" }),
		"a merge without a commit": merged(func(m *linkv1.BranchMerged) {
			m.GetMerged().MergeCommit = ""
		}),
		"a merge commit that was merged already": merged(func(m *linkv1.BranchMerged) {
			m.GetMerged().AlreadyMerged = true
		}),
		"a merge commit of 129 bytes": merged(func(m *linkv1.BranchMerged) {
			m.GetMerged().MergeCommit = strings.Repeat("a", 129)
		}),
		"a merge with paths": merged(func(m *linkv1.BranchMerged) { m.ConflictedPaths = []string{"src/file.go"} }),
		"a refusal for a busy target with paths": merged(func(m *linkv1.BranchMerged) {
			m.Result = &linkv1.BranchMerged_Refusal{Refusal: linkv1.MergeRefusal_MERGE_REFUSAL_TARGET_BUSY}
			m.ConflictedPathsCut = true
		}),
		"a conflict with 51 paths":      merged(conflict(51, true)),
		"a conflict with an empty path": merged(func(m *linkv1.BranchMerged) { conflict(1, false)(m); m.ConflictedPaths[0] = "" }),
		"an unknown merge refusal": merged(func(m *linkv1.BranchMerged) {
			m.Result = &linkv1.BranchMerged_Refusal{Refusal: linkv1.MergeRefusal_MERGE_REFUSAL_OTHER_REPOSITORY + 1}
		}),
		"a log refused with a reserved value": logged(func(l *linkv1.BranchLogSeen) {
			l.Result = &linkv1.BranchLogSeen_Refusal{Refusal: linkv1.FolderRefusal(5)}
		}),
		"a log of 51 commits": logged(func(l *linkv1.BranchLogSeen) {
			l.GetLog().Commits = make([]*linkv1.BranchCommit, 51)
			for i := range l.GetLog().Commits {
				l.GetLog().Commits[i] = &linkv1.BranchCommit{Commit: "aabbcc"}
			}
		}),
		"a log commit without an identifier": logged(func(l *linkv1.BranchLogSeen) { l.GetLog().Commits[0].Commit = "" }),
		"a subject of 257 bytes": logged(func(l *linkv1.BranchLogSeen) {
			l.GetLog().Commits[0].Subject = strings.Repeat("s", 257)
		}),
		"an author of 129 bytes": logged(func(l *linkv1.BranchLogSeen) {
			l.GetLog().Commits[0].Author = strings.Repeat("a", 129)
		}),
		"a missing branch with commits": logged(func(l *linkv1.BranchLogSeen) { l.GetLog().BranchMissing = true }),
		"a log without a command":       logged(func(l *linkv1.BranchLogSeen) { l.CommandId = "" }),
		"a log with no refusal": logged(func(l *linkv1.BranchLogSeen) {
			l.Result = &linkv1.BranchLogSeen_Refusal{}
		}),
	}
	for name, event := range broken {
		if kind := ordinaryReportKind(event); kind != "" {
			t.Errorf("The inbox classified %s as %q.", name, kind)
		}
	}
}

func TestRepositoryRoutesNeedOwners(t *testing.T) {
	t.Parallel()
	state := NewState(nil, nil, nil)
	for _, kind := range []ReportKind{ReportRepositoryCloned, ReportBranchMerged, ReportBranchLogSeen} {
		if err := state.dispatchReport(t.Context(), nil, kind, "machine", &linkv1.Event{}); !errors.Is(err, errMissingPartOwner) {
			t.Errorf("The report %s without an owner returned %v.", kind, err)
		}
	}
	for _, kind := range []CommandKind{CommandCloneRepository, CommandMergeBranch, CommandReadBranchLog} {
		if !requiredSettlement(kind) {
			t.Errorf("The settlement of %s needs no owner.", kind)
		}
		agents, projects := sprintFiveRegistrationParts()
		delete(projects.CommandSettled, kind)
		requireSprintFiveSealRefused(t, agents, projects)
	}
	for _, kind := range []ReportKind{ReportRepositoryCloned, ReportBranchMerged, ReportBranchLogSeen} {
		agents, projects := sprintFiveRegistrationParts()
		delete(projects.ReportApplied, kind)
		requireSprintFiveSealRefused(t, agents, projects)
	}
}

// TestRepositoryCommandsTravel stores the three commands through the Link migration, delivers
// them, routes their reports to the Projects owner and settles them there. The clone answers 30
// minutes after its expiry, as a clone that the runner took may run that long, and the sweep of
// the same moment leaves it open.
func TestRepositoryCommandsTravel(t *testing.T) {
	t.Parallel()
	f := newReportFixture(t, handshakeFixtureOptions{})
	f.svc.streaming.options.Commands = f.state
	outboxFixtureExec(t, f.obs, `CREATE TABLE sprint_five_settlement_audit (
		machine_id text NOT NULL, command_id text NOT NULL, owner text NOT NULL, route text NOT NULL,
		command bytea NOT NULL, outcome text NOT NULL, watermark bigint)`)
	cases := repositoryActionCases()
	projects := PartHooks{
		CommandSettled:     make(map[CommandKind]func(context.Context, *store.Tx, Settlement) error),
		ReportApplied:      make(map[ReportKind]reportHook),
		InventoryRole:      InventoryProjects,
		AgentStartsApplied: sprintFiveProjectsInventory,
	}
	for _, tc := range cases {
		projects.CommandSettled[tc.kind] = sprintFiveSettlementAudit(tc.owner, tc.label)
	}
	reports := []ReportKind{ReportRepositoryCloned, ReportBranchMerged, ReportBranchLogSeen}
	for _, kind := range reports {
		projects.ReportApplied[kind] = reportOwner(kind)
	}
	registerFolderPart(t, f, PartHooks{AllowAgentStart: sprintFiveCleanupClear, InventoryRole: InventoryAgents, AgentStartsApplied: sprintFiveAgentsInventory})
	registerFolderPart(t, f, projects)
	machine, peer := openSprintFiveActionPeer(t, f)
	streamID := f.current(t, machine.ID).StreamID

	ids := make([]string, len(cases))
	err := f.s.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		if _, err := f.r.Lock(ctx, tx, machine.ID); err != nil {
			return err
		}
		for i, tc := range cases {
			var err error
			if ids[i], err = f.state.EnqueueCommand(ctx, tx, machine.ID, sprintFiveActionInput(tc.action), tc.ttl); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("The outbox did not store the three repository commands. Invalid message: %t.", errors.Is(err, ErrInvalidMessage))
	}
	frames := make([]*linkv1.Command, len(cases))
	for i, tc := range cases {
		frames[i] = readSprintFiveActionRow(t, f, machine.ID, ids[i], tc).envelope(tc.action)
		frame, err := peer.Receive()
		if err != nil || !proto.Equal(frame.GetCommand(), frames[i]) {
			t.Fatalf("The %s frame did not carry the stored command.", tc.label)
		}
		waitIntegrationDispatch(t, f.presenceFixture, claimFixtureRow{id: ids[i]}, streamID, 1)
	}

	// The runner took the clone. It now runs 30 minutes past the command's expiry.
	outboxFixtureExec(t, f.obs, `UPDATE link_commands SET created_at = clock_timestamp() - interval '30 minutes 20 seconds',
		expires_at = clock_timestamp() - interval '30 minutes' WHERE id = $1`, ids[0])
	frames[0].ExpiresAt = readSprintFiveActionRowExpiry(t, f, ids[0])
	if err := f.state.SweepCommands(t.Context()); err != nil {
		t.Fatal("The command sweep did not finish.")
	}
	if !storetest.Scalar[bool](t, f.obs, "SELECT outcome IS NULL FROM link_commands WHERE id = $1", ids[0]) {
		t.Fatal("The sweep ended a clone that the runner took 30 minutes after its expiry.")
	}

	events := []*linkv1.Event{repositoryClonedReport(), branchMergedReport(), branchLogSeenReport()}
	head := f.head(t)
	for i, event := range events {
		event = numberedReport(event, uint64(i+2))
		events[i] = event
		sendHandshake(t, peer, eventFrame(event))
		requireEventAck(t, peer, uint64(i+2))
	}
	for i, kind := range reports {
		requireReportEffect(t, f, machine.ID, kind, events[i], head)
	}

	const through uint64 = 4
	for i, tc := range cases {
		result := commandResult(ids[i], frames[i].GetAttempt(), tc.result)
		result.LastEventNumber = through
		sendJoinedResult(t, peer, result)
	}
	sendHandshake(t, peer, heartbeatFrame(nil, nil))
	requireHeartbeatAck(t, peer)
	watermark := int64(through)
	for i, tc := range cases {
		requireSettlementTerminal(t, f.presenceFixture, ids[i], string(tc.outcome))
		requireSprintFiveSettlement(t, f, machine.ID, tc, frames[i], &watermark)
	}
	requireSprintFiveSettlementCount(t, f, int64(len(cases)))
}

func readSprintFiveActionRowExpiry(t *testing.T, f *handshakeFixture, id string) *timestamppb.Timestamp {
	t.Helper()
	return timestamppb.New(storetest.Scalar[time.Time](t, f.obs, "SELECT expires_at FROM link_commands WHERE id = $1", id))
}

// A command of a managed preview reaches the runner with every field. The runner refuses a worktree
// without the source commit only when the command names it.
func TestPreviewCommandKeepsItsFields(t *testing.T) {
	t.Parallel()
	run := &linkv1.RunPreview{PreviewId: "019abcde-0007-7000-8000-000000000007", CheckoutPath: "/work/import", Command: "go run ./web", Port: 4310,
		FolderTarget: &linkv1.FolderTarget{Kind: linkv1.FolderTargetKind_FOLDER_TARGET_KIND_WORKTREE}, PreparePackages: true, ComponentPath: "web", WorkspaceLockfiles: []string{"pnpm-lock.yaml"}, PackageManifests: []string{"web/ui/package.json"}, SourceCommit: strings.Repeat("a", 40)}
	_, clean, err := commandAction(&linkv1.Command{Action: &linkv1.Command_RunPreview{RunPreview: run}})
	if err != nil || !proto.Equal(clean.GetRunPreview(), run) {
		t.Fatalf("The runner gets %v (%v).", clean, err)
	}
	run.SourceCommit = "main"
	if _, _, err := commandAction(&linkv1.Command{Action: &linkv1.Command_RunPreview{RunPreview: run}}); err == nil {
		t.Fatal("A branch name passed as the source commit.")
	}
}

func TestPreviewPreparationNeedsAnApprovedFolder(t *testing.T) {
	t.Parallel()
	run := &linkv1.RunPreview{PreviewId: "019abcde-0007-7000-8000-000000000007", CheckoutPath: "/work/import", Command: "go run ./web", Port: 4310,
		FolderTarget: &linkv1.FolderTarget{Kind: linkv1.FolderTargetKind_FOLDER_TARGET_KIND_WORKTREE}, PreparePackages: true, SourceCommit: strings.Repeat("a", 40)}
	if _, _, err := commandAction(&linkv1.Command{Action: &linkv1.Command_RunPreview{RunPreview: run}}); err == nil {
		t.Fatal("the server queued an installation without an approved folder")
	}
}
