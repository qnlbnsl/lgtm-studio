package projects_test

import (
	"context"
	"crypto/ed25519"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/foldertarget"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/notify"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
)

// mergeLinkDouble keeps the commands that Projects sends, and reports every machine as connected.
type mergeLinkDouble struct {
	mu       sync.Mutex
	commands []mergeSentCommand
}

type mergeSentCommand struct {
	id, machine string
	command     *linkv1.Command
	ttl         time.Duration
}

func (d *mergeLinkDouble) EnqueueCommand(_ context.Context, _ *store.Tx, machine string, command *linkv1.Command, ttl time.Duration) (string, error) {
	id, err := store.NewID()
	if err != nil {
		return "", err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.commands = append(d.commands, mergeSentCommand{id: id, machine: machine, command: command, ttl: ttl})
	return id, nil
}

func (*mergeLinkDouble) Presence(_ context.Context, _ machines.Querier, ids []string) (map[string]machines.Presence, error) {
	out := make(map[string]machines.Presence, len(ids))
	for _, id := range ids {
		out[id] = machines.Presence{Held: true}
	}
	return out, nil
}

func (d *mergeLinkDouble) sent() []mergeSentCommand {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]mergeSentCommand(nil), d.commands...)
}

// mergeNoticeDouble records the merge notices in the order of their writes. With a probe, it also
// records whether the write that sends a notice holds the lock of the probe's machine, as the real
// notices need, because they deliver a message to the repository agent.
type mergeNoticeDouble struct {
	mu      sync.Mutex
	notices []projects.MergeNotice
	probe   *pgx.Conn
	machine string
	locked  []bool
}

func (d *mergeNoticeDouble) MergeChanged(ctx context.Context, _ *store.Tx, notice projects.MergeNotice) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.notices = append(d.notices, notice)
	if d.probe != nil {
		// The probe runs outside the write. It takes the machine's row lock at once, or fails because
		// the write holds it.
		_, err := d.probe.Exec(ctx, "SELECT FROM machines WHERE id = $1 FOR NO KEY UPDATE NOWAIT", d.machine)
		var pgErr *pgconn.PgError
		if err != nil && !(errors.As(err, &pgErr) && pgErr.Code == "55P03") {
			return err
		}
		d.locked = append(d.locked, err != nil)
	}
	return nil
}

func (d *mergeNoticeDouble) kinds() []projects.MergeNoticeKind {
	d.mu.Lock()
	defer d.mu.Unlock()
	var out []projects.MergeNoticeKind
	for _, notice := range d.notices {
		out = append(out, notice.Kind)
	}
	return out
}

func (d *mergeNoticeDouble) last() projects.MergeNotice {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.notices[len(d.notices)-1]
}

type mergeFixture struct {
	db         *store.Store
	observer   *pgx.Conn
	service    *projects.Service
	link       *mergeLinkDouble
	notices    *mergeNoticeDouble
	machine    string
	repository string
	main       string // the main checkout's folder
	mainPath   string
	mainCommit string
	agentLead  string // the repository agent
}

func newMergeFixture(t *testing.T) *mergeFixture {
	t.Helper()
	config := storetest.NewDatabase(t, "project_merges_test")
	db, err := store.Open(t.Context(), config, store.ConnectionPolicy{})
	if err != nil {
		t.Fatal("The merge fixture could not open Store.")
	}
	t.Cleanup(db.Close)
	if err := db.Migrate(t.Context(), auth.Migrations(), machines.Migrations(), link.Migrations(), projects.Migrations(), workflow.Migrations(), notify.Migrations()); err != nil {
		t.Fatalf("The merge fixture could not apply the server migrations: %v", err)
	}
	observer, err := pgx.ConnectConfig(t.Context(), config.ConnConfig.Copy())
	if err != nil {
		t.Fatal("The merge observer could not connect.")
	}
	t.Cleanup(func() { _ = observer.Close(context.Background()) })

	public, _, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal("The merge fixture could not make a machine key.")
	}
	registry := machines.NewRegistry()
	var machine machines.Machine
	if err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		token, err := store.NewID()
		if err != nil {
			return err
		}
		if machine, err = registry.CreateWaiting(ctx, tx, machines.NewMachine{PublicKey: public, HostName: "Merge fixture", TokenID: token}); err != nil {
			return err
		}
		if err := registry.SetApproved(ctx, tx, machine.ID, "Merge fixture"); err != nil {
			return err
		}
		return registry.NoteReady(ctx, tx, machine.ID)
	}); err != nil {
		t.Fatal("The merge fixture could not register its machine.")
	}
	f := &mergeFixture{
		db: db, observer: observer, link: &mergeLinkDouble{}, notices: &mergeNoticeDouble{},
		machine: machine.ID, repository: mergeID(t), main: mergeID(t), mainPath: "/work/repository",
		mainCommit: "1111111111111111111111111111111111111111", agentLead: mergeID(t),
	}
	f.service = projects.NewService(db, auth.NewSessions(db, auth.Password{}), registry, f.link, nil, t.Context(),
		projects.Limits{FolderWait: 5 * time.Second})
	f.service.SetMergeNotices(f.notices)
	f.service.SetSigningFailures(notify.RecordSigningFailure)
	f.exec(t, `INSERT INTO repositories (id, name, main_branch, remote_omitted) VALUES ($1, 'repository', 'main', false)`, f.repository)
	f.exec(t, `
INSERT INTO repository_folders (id, repository_id, machine_id, resolved_path, first_commit, root_commits, held_by_agent_id)
VALUES ($1, $2, $3, $4, $5, ARRAY[$5], $6)`, f.main, f.repository, f.machine, f.mainPath, f.mainCommit, f.agentLead)
	f.exec(t, `
INSERT INTO projects (id, repository_id, folder_id, machine_id, lead_agent_id, name, goal, kind)
VALUES ($1, $2, $3, $4, $5, 'repository', 'Read the repository.', 'repository')`,
		mergeID(t), f.repository, f.main, f.machine, f.agentLead)
	return f
}

func mergeID(t *testing.T) string {
	t.Helper()
	id, err := store.NewID()
	if err != nil {
		t.Fatal("The merge fixture could not make an identifier.")
	}
	return id
}

func (f *mergeFixture) exec(t *testing.T, sql string, args ...any) {
	t.Helper()
	if _, err := f.observer.Exec(t.Context(), sql, args...); err != nil {
		t.Fatalf("The merge fixture could not write its records: %v", err)
	}
}

// workProject stores a work project in the given folder with the given merge target.
func (f *mergeFixture) workProject(t *testing.T, repository, folder, target string) (project, lead, branch string) {
	t.Helper()
	project, lead = mergeID(t), mergeID(t)
	branch = "lgtm/work-" + project[len(project)-6:]
	f.exec(t, `
INSERT INTO projects (id, repository_id, folder_id, machine_id, lead_agent_id, name, goal, branch, kind, merge_target)
VALUES ($1, $2, $3, $4, $5, 'Work', 'Build it.', $6, 'work', $7)`,
		project, repository, folder, f.machine, lead, branch, target)
	return project, lead, branch
}

func (f *mergeFixture) request(t *testing.T, project string, message string) (linkv1.MergeProjectOutcome, error) {
	t.Helper()
	var outcome linkv1.MergeProjectOutcome
	err := f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		var err error
		outcome, err = f.service.RequestMerge(ctx, tx, f.repository, project, message)
		return err
	})
	return outcome, err
}

func (f *mergeFixture) merge(t *testing.T, project string) *webv1.ProjectMerge {
	t.Helper()
	var merge *webv1.ProjectMerge
	if err := f.db.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
		var err error
		merge, err = projects.ProjectMergeOf(ctx, tx, project)
		return err
	}); err != nil {
		t.Fatalf("The merge of the project could not be read: %v", err)
	}
	return merge
}

func (f *mergeFixture) report(t *testing.T, sent mergeSentCommand, report *linkv1.BranchMerged) {
	t.Helper()
	report.OperationId = sent.command.GetMergeBranch().GetOperationId()
	report.CommandId = sent.id
	if err := f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyBranchMerged(ctx, tx, sent.machine, report)
	}); err != nil {
		t.Fatalf("The merge report could not be applied: %v", err)
	}
}

func (f *mergeFixture) settle(t *testing.T, sent mergeSentCommand, outcome link.SettlementOutcome) {
	t.Helper()
	command := &linkv1.Command{Id: sent.id, Action: sent.command.GetAction()}
	if err := f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		return f.service.SettleRepositoryCommand(ctx, tx, link.Settlement{MachineID: sent.machine, Command: command, Outcome: outcome})
	}); err != nil {
		t.Fatalf("The merge outcome could not be settled: %v", err)
	}
}

func keyed[T any](msg *T, key string) *connect.Request[T] {
	req := connect.NewRequest(msg)
	req.Header().Set(store.RequestKeyHeader, key)
	return req
}

// TestMergeIntoWorkingBranch: a merge into a branch other than the base branch is sent at once,
// as a folder operation on the main checkout's machine, and its report settles the project.
func TestMergeIntoWorkingBranch(t *testing.T) {
	t.Parallel()
	f := newMergeFixture(t)
	project, lead, branch := f.workProject(t, f.repository, f.main, "team/sprint")

	outcome, err := f.request(t, project, "Merge the sprint.")
	if err != nil || outcome != linkv1.MergeProjectOutcome_MERGE_PROJECT_OUTCOME_SENT {
		t.Fatalf("A merge into a working branch must be sent at once, got %v and %v.", outcome, err)
	}
	sent := f.link.sent()
	if len(sent) != 1 || sent[0].machine != f.machine || sent[0].ttl != 20*time.Second {
		t.Fatal("The merge must be one command to the main checkout's machine that expires after 20 seconds.")
	}
	got := sent[0].command.GetMergeBranch()
	want := &linkv1.MergeBranch{
		OperationId: got.GetOperationId(), ResolvedPath: f.mainPath, FirstCommit: &f.mainCommit,
		Target: "team/sprint", Branch: branch, Message: "Merge the sprint.",
		// The merge names the main checkout by its stored first commit (issues 1718 and 2033).
		FolderTarget: foldertarget.Attached(f.main, []string{f.mainCommit}),
	}
	if !operationUUID.MatchString(got.GetOperationId()) || got.String() != want.String() {
		t.Fatalf("The command must name the main checkout, the target, the project's branch and the message, got %v.", got)
	}
	if merge := f.merge(t, project); merge.GetState() != webv1.ProjectMergeState_PROJECT_MERGE_STATE_MERGING ||
		merge.GetTarget() != "team/sprint" || merge.GetApproved() || merge.GetRequestedAt() == nil {
		t.Fatalf("A sent merge must be merging into its target, got %v.", merge)
	}
	if again, err := f.request(t, project, ""); err != nil || again != linkv1.MergeProjectOutcome_MERGE_PROJECT_OUTCOME_SENT || len(f.link.sent()) != 1 {
		t.Fatal("A merge that runs must not be sent a second time.")
	}

	// A report of another command matches nothing.
	stale := sent[0]
	stale.id = mergeID(t)
	f.report(t, stale, &linkv1.BranchMerged{Result: &linkv1.BranchMerged_Merged{Merged: &linkv1.MergeDone{MergeCommit: "ffff", BranchHead: "eeee"}}})
	if f.merge(t, project).GetState() != webv1.ProjectMergeState_PROJECT_MERGE_STATE_MERGING {
		t.Fatal("A report of another command must not settle the merge.")
	}

	f.report(t, sent[0], &linkv1.BranchMerged{Result: &linkv1.BranchMerged_Merged{Merged: &linkv1.MergeDone{
		MergeCommit: "2222222222222222222222222222222222222222", BranchHead: "3333333333333333333333333333333333333333",
	}}})
	merge := f.merge(t, project)
	if merge.GetState() != webv1.ProjectMergeState_PROJECT_MERGE_STATE_MERGED ||
		merge.GetMergeCommit() != "2222222222222222222222222222222222222222" || merge.GetMergedAt() == nil {
		t.Fatalf("The report must store the merge commit, got %v.", merge)
	}
	notice := f.notices.last()
	if notice.Kind != projects.MergeMerged || notice.ProjectID != project || notice.LeadAgentID != lead ||
		notice.RepositoryID != f.repository || notice.Merge.GetMergeCommit() != merge.GetMergeCommit() {
		t.Fatalf("The repository agent must hear of the merge, about the project's lead, got %+v.", notice)
	}
	// The branch may hold new commits since the merge. Only the runner can tell that nothing is
	// new, so a new request into the same target is sent again.
	if again, err := f.request(t, project, ""); err != nil || again != linkv1.MergeProjectOutcome_MERGE_PROJECT_OUTCOME_SENT || len(f.link.sent()) != 2 {
		t.Fatalf("A merged project's new merge into the same target must be sent again, got %v and %v.", again, err)
	}
	if resent := f.link.sent()[1].command.GetMergeBranch(); resent.GetTarget() != "team/sprint" || resent.GetBranch() != branch ||
		resent.GetOperationId() == sent[0].command.GetMergeBranch().GetOperationId() {
		t.Fatalf("The new merge must be a new operation of the same branch into the same target, got %v.", resent)
	}
	if merge := f.merge(t, project); merge.GetState() != webv1.ProjectMergeState_PROJECT_MERGE_STATE_MERGING || merge.MergeCommit != nil {
		t.Fatalf("The new merge must run and clear the earlier merge commit, got %v.", merge)
	}
	if !storetest.Scalar[bool](t, f.observer, `
SELECT EXISTS (SELECT FROM feed WHERE topic = 'projects' AND key = $1)`, project) {
		t.Fatal("A change of the merge must publish the project.")
	}
}

func TestMergeSigningRefusalRecordsOneBellEntry(t *testing.T) {
	t.Parallel()
	f := newMergeFixture(t)
	project, _, _ := f.workProject(t, f.repository, f.main, "integration")
	outcome, err := f.request(t, project, "Merge the signed work.")
	if err != nil || outcome != linkv1.MergeProjectOutcome_MERGE_PROJECT_OUTCOME_SENT {
		t.Fatalf("The merge request returned %v and %v.", outcome, err)
	}
	sent := f.link.sent()[0]
	report := &linkv1.BranchMerged{
		Result:             &linkv1.BranchMerged_Refusal{Refusal: linkv1.MergeRefusal_MERGE_REFUSAL_FAILED},
		SigningNeedsUnlock: true,
	}
	stale := sent
	stale.id = mergeID(t)
	f.report(t, stale, report)
	f.report(t, sent, report)
	f.report(t, sent, report)
	const sentence = "Signing needs the key unlocked on Merge fixture."
	if count := storetest.Scalar[int](t, f.observer, "SELECT count(*) FROM notifications WHERE title = $1", sentence); count != 1 {
		t.Fatalf("The signing refusal produced %d bell entries, want one.", count)
	}
}

// TestMergeIntoBaseBranch: a merge into the base branch waits for the owner, the owner's approval
// sends it, and the approval holds after a refusal until the merge succeeds.
func TestMergeIntoBaseBranch(t *testing.T) {
	t.Parallel()
	f := newMergeFixture(t)
	project, _, _ := f.workProject(t, f.repository, f.main, "main")

	outcome, err := f.request(t, project, "")
	if err != nil || outcome != linkv1.MergeProjectOutcome_MERGE_PROJECT_OUTCOME_WAITING_FOR_OWNER || len(f.link.sent()) != 0 {
		t.Fatalf("A merge into the base branch must wait for the owner, got %v and %v.", outcome, err)
	}
	if merge := f.merge(t, project); merge.GetState() != webv1.ProjectMergeState_PROJECT_MERGE_STATE_WAITING_FOR_OWNER || merge.GetApproved() {
		t.Fatalf("A waiting merge must show that it waits, got %v.", merge)
	}

	approved, err := f.service.ApproveMerge(t.Context(), keyed(&webv1.ApproveMergeRequest{ProjectId: project}, "approve-1"))
	if err != nil {
		t.Fatalf("The owner's approval was refused: %v", err)
	}
	if merge := approved.Msg.GetProject().GetMerge(); merge.GetState() != webv1.ProjectMergeState_PROJECT_MERGE_STATE_MERGING ||
		!merge.GetApproved() || merge.GetDecidedAt() == nil {
		t.Fatalf("The reply must carry the approved merge that runs, got %v.", merge)
	}
	sent := f.link.sent()
	if len(sent) != 1 || sent[0].command.GetMergeBranch().GetTarget() != "main" || sent[0].command.GetMergeBranch().GetMessage() != "" {
		t.Fatal("The approval must send the merge into the base branch with the fixed message.")
	}
	if replay, err := f.service.ApproveMerge(t.Context(), keyed(&webv1.ApproveMergeRequest{ProjectId: project}, "approve-1")); err != nil ||
		!strings.EqualFold(replay.Msg.GetProject().GetId(), project) || len(f.link.sent()) != 1 {
		t.Fatal("A replay of the approval must return the stored reply and send nothing.")
	}
	if _, err := f.service.ApproveMerge(t.Context(), keyed(&webv1.ApproveMergeRequest{ProjectId: project}, "approve-2")); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("An approval without a waiting merge must be refused with failed_precondition, got %v.", err)
	}

	// A conflict is refused with its files. The list holds at most 50 paths and leaves out an
	// unsafe one.
	paths := []string{"bad\x00path"}
	for i := range 52 {
		paths = append(paths, "src/file"+strings.Repeat("x", i))
	}
	f.report(t, sent[0], &linkv1.BranchMerged{
		Result: &linkv1.BranchMerged_Refusal{Refusal: linkv1.MergeRefusal_MERGE_REFUSAL_CONFLICT}, ConflictedPaths: paths,
	})
	merge := f.merge(t, project)
	if merge.GetState() != webv1.ProjectMergeState_PROJECT_MERGE_STATE_REFUSED ||
		merge.GetRefusal() != webv1.MergeRefusalReason_MERGE_REFUSAL_REASON_CONFLICT ||
		len(merge.GetConflictedPaths()) != 50 || !merge.GetConflictedPathsCut() || merge.GetConflictedPaths()[0] != "src/file" ||
		!merge.GetApproved() {
		t.Fatalf("A conflict must be refused with at most 50 safe paths and keep the approval, got %v.", merge)
	}
	if got := f.notices.kinds(); len(got) != 2 || got[0] != projects.MergeApproved || got[1] != projects.MergeRefused {
		t.Fatalf("The repository agent must hear of the approval and of the refusal, got %v.", got)
	}

	// The approval holds: the next request sends the merge again without a new approval.
	outcome, err = f.request(t, project, "")
	if err != nil || outcome != linkv1.MergeProjectOutcome_MERGE_PROJECT_OUTCOME_SENT || len(f.link.sent()) != 2 {
		t.Fatalf("A merge refused after the approval must be sent again at once, got %v and %v.", outcome, err)
	}
	resent := f.link.sent()[1]
	if resent.command.GetMergeBranch().GetOperationId() == sent[0].command.GetMergeBranch().GetOperationId() {
		t.Fatal("A merge that is sent again must be a new operation.")
	}
	if merge := f.merge(t, project); merge.GetRefusal() != webv1.MergeRefusalReason_MERGE_REFUSAL_REASON_UNSPECIFIED || len(merge.GetConflictedPaths()) != 0 {
		t.Fatal("A merge that is sent again must clear the refusal of the earlier one.")
	}
	f.report(t, resent, &linkv1.BranchMerged{Result: &linkv1.BranchMerged_Merged{Merged: &linkv1.MergeDone{BranchHead: "4444", AlreadyMerged: true}}})
	if merge := f.merge(t, project); merge.GetState() != webv1.ProjectMergeState_PROJECT_MERGE_STATE_MERGED || merge.GetApproved() || merge.MergeCommit != nil {
		t.Fatalf("A branch that was merged already must leave the project merged, without a merge commit and without the approval, got %v.", merge)
	}

	// A merged project's new merge into the base branch waits for the owner again.
	if outcome, err := f.request(t, project, ""); err != nil || outcome != linkv1.MergeProjectOutcome_MERGE_PROJECT_OUTCOME_WAITING_FOR_OWNER ||
		len(f.link.sent()) != 2 {
		t.Fatalf("A merged project's new merge into the base branch must wait for the owner, got %v and %v.", outcome, err)
	}
	if merge := f.merge(t, project); merge.GetState() != webv1.ProjectMergeState_PROJECT_MERGE_STATE_WAITING_FOR_OWNER || merge.GetApproved() {
		t.Fatalf("The new merge must wait without the earlier approval, got %v.", merge)
	}
}

// TestMergeRefusalsOfTheRuleOfIdentity: a merge that the runner refused because its main checkout
// is not a Git repository or holds another repository keeps that reason (issue 2033).
func TestMergeRefusalsOfTheRuleOfIdentity(t *testing.T) {
	t.Parallel()
	for refusal, want := range map[linkv1.MergeRefusal]webv1.MergeRefusalReason{
		linkv1.MergeRefusal_MERGE_REFUSAL_FOLDER_MISSING:       webv1.MergeRefusalReason_MERGE_REFUSAL_REASON_FOLDER_MISSING,
		linkv1.MergeRefusal_MERGE_REFUSAL_NOT_A_GIT_REPOSITORY: webv1.MergeRefusalReason_MERGE_REFUSAL_REASON_NOT_A_GIT_REPOSITORY,
		linkv1.MergeRefusal_MERGE_REFUSAL_OTHER_REPOSITORY:     webv1.MergeRefusalReason_MERGE_REFUSAL_REASON_OTHER_REPOSITORY,
	} {
		t.Run(refusal.String(), func(t *testing.T) {
			t.Parallel()
			f := newMergeFixture(t)
			project, _, _ := f.workProject(t, f.repository, f.main, "team/sprint")
			if outcome, err := f.request(t, project, ""); err != nil || outcome != linkv1.MergeProjectOutcome_MERGE_PROJECT_OUTCOME_SENT {
				t.Fatalf("The merge was not sent: %v and %v.", outcome, err)
			}
			f.report(t, f.link.sent()[0], &linkv1.BranchMerged{Result: &linkv1.BranchMerged_Refusal{Refusal: refusal}})
			if merge := f.merge(t, project); merge.GetState() != webv1.ProjectMergeState_PROJECT_MERGE_STATE_REFUSED || merge.GetRefusal() != want {
				t.Fatalf("The merge is %v, want refused for %v.", merge, want)
			}
		})
	}
}

// TestMergeNoticesHoldTheMachineLock: the owner's approval and decline send a notice to the
// repository agent, and the notice's delivery needs the lock of the agent's machine. A write that
// sends a notice without that lock races a message of the owner to the same idle agent.
func TestMergeNoticesHoldTheMachineLock(t *testing.T) {
	t.Parallel()
	f := newMergeFixture(t)
	f.notices.probe, f.notices.machine = f.observer, f.machine
	declined, _, _ := f.workProject(t, f.repository, f.main, "main")
	approved, _, _ := f.workProject(t, f.repository, f.main, "main")
	for _, project := range []string{declined, approved} {
		if outcome, err := f.request(t, project, ""); err != nil || outcome != linkv1.MergeProjectOutcome_MERGE_PROJECT_OUTCOME_WAITING_FOR_OWNER {
			t.Fatalf("The merge must wait for the owner, got %v and %v.", outcome, err)
		}
	}
	if _, err := f.service.DeclineMerge(t.Context(), keyed(&webv1.DeclineMergeRequest{ProjectId: declined}, "decline-lock")); err != nil {
		t.Fatalf("The owner's decline was refused: %v", err)
	}
	if _, err := f.service.ApproveMerge(t.Context(), keyed(&webv1.ApproveMergeRequest{ProjectId: approved}, "approve-lock")); err != nil {
		t.Fatalf("The owner's approval was refused: %v", err)
	}
	f.notices.mu.Lock()
	defer f.notices.mu.Unlock()
	if len(f.notices.locked) != 2 || !f.notices.locked[0] || !f.notices.locked[1] {
		t.Fatalf("The decline and the approval must hold the machine's lock when they send their notice, got %v.", f.notices.locked)
	}
}

// TestApproveMergeOfArchivedProject: the owner's approval of a merge that waited when its project
// was archived sends nothing, as a request of an archived project's merge is refused.
func TestApproveMergeOfArchivedProject(t *testing.T) {
	t.Parallel()
	f := newMergeFixture(t)
	project, _, _ := f.workProject(t, f.repository, f.main, "main")
	if outcome, err := f.request(t, project, ""); err != nil || outcome != linkv1.MergeProjectOutcome_MERGE_PROJECT_OUTCOME_WAITING_FOR_OWNER {
		t.Fatalf("The merge must wait for the owner, got %v and %v.", outcome, err)
	}
	f.exec(t, "UPDATE projects SET archived = true WHERE id = $1", project)
	if _, err := f.service.ApproveMerge(t.Context(), keyed(&webv1.ApproveMergeRequest{ProjectId: project}, "approve-archived")); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("The approval of an archived project's merge must be refused with failed_precondition, got %v.", err)
	}
	if len(f.link.sent()) != 0 || f.merge(t, project).GetState() != webv1.ProjectMergeState_PROJECT_MERGE_STATE_WAITING_FOR_OWNER {
		t.Fatal("A refused approval must send nothing and leave the merge waiting.")
	}
	if _, err := f.service.DeclineMerge(t.Context(), keyed(&webv1.DeclineMergeRequest{ProjectId: project}, "decline-archived")); err != nil {
		t.Fatalf("The owner must still be able to decline the archived project's waiting merge: %v", err)
	}
}

// TestDeclineMerge: the owner declines a waiting merge with a note, and a new request waits again.
func TestDeclineMerge(t *testing.T) {
	t.Parallel()
	f := newMergeFixture(t)
	project, _, _ := f.workProject(t, f.repository, f.main, "main")
	if _, err := f.service.DeclineMerge(t.Context(), keyed(&webv1.DeclineMergeRequest{ProjectId: project}, "decline-0")); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("A decline without a waiting merge must be refused with failed_precondition, got %v.", err)
	}
	if _, err := f.request(t, project, ""); err != nil {
		t.Fatal(err)
	}
	long := strings.Repeat("n", 1025)
	if _, err := f.service.DeclineMerge(t.Context(), keyed(&webv1.DeclineMergeRequest{ProjectId: project, Note: &long}, "decline-1")); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("A note longer than 1 kibibyte must be refused with invalid_argument, got %v.", err)
	}
	note := "Not before the release."
	declined, err := f.service.DeclineMerge(t.Context(), keyed(&webv1.DeclineMergeRequest{ProjectId: project, Note: &note}, "decline-2"))
	if err != nil {
		t.Fatalf("The owner's decline was refused: %v", err)
	}
	merge := declined.Msg.GetProject().GetMerge()
	if merge.GetState() != webv1.ProjectMergeState_PROJECT_MERGE_STATE_DECLINED || merge.GetDeclineNote() != note || merge.GetDecidedAt() == nil {
		t.Fatalf("The reply must carry the declined merge with the note, got %v.", merge)
	}
	if notice := f.notices.last(); notice.Kind != projects.MergeDeclined || notice.Merge.GetDeclineNote() != note || len(f.link.sent()) != 0 {
		t.Fatal("The repository agent must hear of the decline with the note, and nothing is sent.")
	}
	if outcome, err := f.request(t, project, ""); err != nil || outcome != linkv1.MergeProjectOutcome_MERGE_PROJECT_OUTCOME_WAITING_FOR_OWNER ||
		f.merge(t, project).DeclineNote != nil {
		t.Fatal("A new request after a decline must wait for the owner again.")
	}
}

// TestDeclineApprovedRefusedMerge: the owner's approval holds until the merge succeeds or the owner
// declines, so a merge that was refused after the approval can still be declined, and a later
// request waits for the owner again (m2 of the conformance review of repositories in full).
func TestDeclineApprovedRefusedMerge(t *testing.T) {
	t.Parallel()
	f := newMergeFixture(t)
	project, _, _ := f.workProject(t, f.repository, f.main, "main")
	if _, err := f.request(t, project, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := f.service.ApproveMerge(t.Context(), keyed(&webv1.ApproveMergeRequest{ProjectId: project}, "approve")); err != nil {
		t.Fatalf("The owner's approval was refused: %v", err)
	}
	f.report(t, f.link.sent()[0], &linkv1.BranchMerged{
		Result: &linkv1.BranchMerged_Refusal{Refusal: linkv1.MergeRefusal_MERGE_REFUSAL_CONFLICT}, ConflictedPaths: []string{"src/a.go"},
	})
	declined, err := f.service.DeclineMerge(t.Context(), keyed(&webv1.DeclineMergeRequest{ProjectId: project}, "decline"))
	if err != nil {
		t.Fatalf("The owner must be able to decline a merge that was refused after the approval: %v", err)
	}
	merge := declined.Msg.GetProject().GetMerge()
	if merge.GetState() != webv1.ProjectMergeState_PROJECT_MERGE_STATE_DECLINED || merge.GetApproved() ||
		merge.GetRefusal() != webv1.MergeRefusalReason_MERGE_REFUSAL_REASON_UNSPECIFIED || len(merge.GetConflictedPaths()) != 0 {
		t.Fatalf("The decline must withdraw the approval and leave a declined merge, got %v.", merge)
	}
	if notice := f.notices.last(); notice.Kind != projects.MergeDeclined {
		t.Fatalf("The repository agent must hear of the decline, got %v.", notice.Kind)
	}
	if outcome, err := f.request(t, project, ""); err != nil || outcome != linkv1.MergeProjectOutcome_MERGE_PROJECT_OUTCOME_WAITING_FOR_OWNER ||
		len(f.link.sent()) != 1 {
		t.Fatalf("After the decline, a new request must wait for the owner and send nothing, got %v and %v.", outcome, err)
	}
}

// TestMergeRefusedRequests: only a work project of the repository, made from the main checkout
// of a repository with an agent, can be merged.
func TestMergeRefusedRequests(t *testing.T) {
	t.Parallel()
	f := newMergeFixture(t)
	other := mergeID(t)
	f.exec(t, `INSERT INTO repositories (id, name, main_branch, remote_omitted) VALUES ($1, 'other', 'main', false)`, other)
	otherFolder := mergeID(t)
	f.exec(t, `INSERT INTO repository_folders (id, repository_id, machine_id, resolved_path) VALUES ($1, $2, $3, '/work/other')`, otherFolder, other, f.machine)
	elsewhere := mergeID(t)
	f.exec(t, `INSERT INTO repository_folders (id, repository_id, machine_id, resolved_path) VALUES ($1, $2, $3, '/work/second')`, elsewhere, f.repository, f.machine)

	inOther, _, _ := f.workProject(t, other, otherFolder, "main")
	inSecond, _, _ := f.workProject(t, f.repository, elsewhere, "main")
	agentProject := storetest.Scalar[string](t, f.observer, "SELECT id FROM projects WHERE kind = 'repository'")
	for name, c := range map[string]struct {
		project string
		want    error
	}{
		"ProjectOfAnotherRepository": {inOther, projects.ErrMergeUnknownProject},
		"RepositoryProject":          {agentProject, projects.ErrMergeUnknownProject},
		"UnknownProject":             {mergeID(t), projects.ErrMergeUnknownProject},
		"NotFromTheMainCheckout":     {inSecond, projects.ErrMergeUnavailable},
	} {
		t.Run(name, func(t *testing.T) {
			// Serial. The cases share the project fixture and its database.
			if _, err := f.request(t, c.project, ""); !errors.Is(err, c.want) {
				t.Fatalf("The request must be refused with %v, got %v.", c.want, err)
			}
		})
	}
	// A project from before the kinds counts as a work project. It has no branch of its own, so it
	// was not made from the main checkout (m4 of the conformance review).
	t.Run("WorkProjectWithoutBranch", func(t *testing.T) {
		// Serial. The cases share the project fixture and its database.
		project := mergeID(t)
		f.exec(t, `
INSERT INTO projects (id, repository_id, folder_id, machine_id, lead_agent_id, name, goal)
VALUES ($1, $2, $3, $4, $5, 'Old work', 'Build it.')`, project, f.repository, f.main, f.machine, mergeID(t))
		if _, err := f.request(t, project, ""); !errors.Is(err, projects.ErrMergeUnavailable) {
			t.Fatalf("A work project without a branch must be refused as not mergeable, got %v.", err)
		}
	})
	// Without a main branch, the base branch is unknown, and a merge would not wait for the owner
	// (M1 of the conformance review).
	t.Run("RepositoryWithoutMainBranch", func(t *testing.T) {
		// Serial. The cases share the project fixture and its database.
		project, _, _ := f.workProject(t, f.repository, f.main, "main")
		// Only a tracked repository can be without its main branch.
		f.exec(t, `UPDATE repositories SET main_branch = '', tracked = true, clone_link = 'https://example.test/owner/repository.git'
WHERE id = $1`, f.repository)
		defer f.exec(t, "UPDATE repositories SET main_branch = 'main' WHERE id = $1", f.repository)
		if _, err := f.request(t, project, ""); !errors.Is(err, projects.ErrMergeUnavailable) {
			t.Fatalf("A merge in a repository without a main branch must be refused, got %v.", err)
		}
	})
	t.Run("NoRepositoryAgent", func(t *testing.T) {
		// Serial. The cases share the project fixture and its database.
		project, _, _ := f.workProject(t, f.repository, f.main, "main")
		f.exec(t, "UPDATE projects SET archived = true WHERE kind = 'repository'")
		if _, err := f.request(t, project, ""); !errors.Is(err, projects.ErrMergeUnavailable) {
			t.Fatalf("A repository without an agent must refuse a merge, got %v.", err)
		}
	})
	if len(f.link.sent()) != 0 || storetest.Scalar[int64](t, f.observer, "SELECT count(*) FROM project_merges") != 0 {
		t.Fatal("A refused request must store and send nothing.")
	}
}

// TestMergeOutcomesWithoutReport: an outcome of the command without a report refuses the merge
// with the reason of the design.
func TestMergeOutcomesWithoutReport(t *testing.T) {
	t.Parallel()
	f := newMergeFixture(t)
	for outcome, want := range map[link.SettlementOutcome]webv1.MergeRefusalReason{
		link.OutcomeDone:        webv1.MergeRefusalReason_MERGE_REFUSAL_REASON_FAILED,
		link.OutcomeFailed:      webv1.MergeRefusalReason_MERGE_REFUSAL_REASON_FAILED,
		link.OutcomeExpired:     webv1.MergeRefusalReason_MERGE_REFUSAL_REASON_NOT_TAKEN,
		link.OutcomeUnsupported: webv1.MergeRefusalReason_MERGE_REFUSAL_REASON_NOT_TAKEN,
		link.OutcomeInterrupted: webv1.MergeRefusalReason_MERGE_REFUSAL_REASON_UNKNOWN,
		link.OutcomeTimedOut:    webv1.MergeRefusalReason_MERGE_REFUSAL_REASON_UNKNOWN,
		link.OutcomeRemoved:     webv1.MergeRefusalReason_MERGE_REFUSAL_REASON_MACHINE_REMOVED,
	} {
		t.Run(string(outcome), func(t *testing.T) {
			// Serial. The cases share the project fixture and its database.
			project, _, _ := f.workProject(t, f.repository, f.main, "team/"+string(outcome))
			if _, err := f.request(t, project, ""); err != nil {
				t.Fatal(err)
			}
			sent := f.link.sent()
			f.settle(t, sent[len(sent)-1], outcome)
			merge := f.merge(t, project)
			if merge.GetState() != webv1.ProjectMergeState_PROJECT_MERGE_STATE_REFUSED || merge.GetRefusal() != want {
				t.Fatalf("The outcome %s must refuse the merge with %v, got %v.", outcome, want, merge)
			}
			if notice := f.notices.last(); notice.Kind != projects.MergeRefused || notice.ProjectID != project {
				t.Fatal("The repository agent must hear of the refusal.")
			}
			// A later report of the settled command changes nothing.
			f.report(t, sent[len(sent)-1], &linkv1.BranchMerged{Result: &linkv1.BranchMerged_Merged{Merged: &linkv1.MergeDone{MergeCommit: "5555", BranchHead: "6666"}}})
			if f.merge(t, project).GetState() != webv1.ProjectMergeState_PROJECT_MERGE_STATE_REFUSED {
				t.Fatal("A report after the settlement must not change the refused merge.")
			}
		})
	}
}

// TestReadBaseBranch: the server asks the main checkout's machine for the latest 20 commits of
// the base branch and returns them.
func TestReadBaseBranch(t *testing.T) {
	t.Parallel()
	f := newMergeFixture(t)
	read := func(key string) *storetest.Task[operationResult] {
		return storetest.Start(t, func() operationResult {
			res, err := f.service.ReadBaseBranch(t.Context(), keyed(&webv1.ReadBaseBranchRequest{RepositoryId: f.repository}, key))
			if res == nil {
				return operationResult{err: err}
			}
			return operationResult{reply: res.Msg, err: err}
		})
	}
	awaitSent := func(n int) mergeSentCommand {
		// The double records a command before its write commits, and a report before the commit finds no read.
		storetest.Poll(t, "the committed branch log command", func() bool {
			sent := f.link.sent()
			return len(sent) >= n && storetest.Scalar[bool](t, f.observer,
				"SELECT EXISTS (SELECT 1 FROM branch_log_operations WHERE command_id = $1)", sent[n-1].id)
		})
		return f.link.sent()[n-1]
	}
	apply := func(sent mergeSentCommand, seen *linkv1.BranchLogSeen) {
		seen.OperationId = sent.command.GetReadBranchLog().GetOperationId()
		seen.CommandId = sent.id
		if err := f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
			return f.service.ApplyBranchLogSeen(ctx, tx, sent.machine, seen)
		}); err != nil {
			t.Fatalf("The branch log could not be applied: %v", err)
		}
	}

	task := read("log-1")
	sent := awaitSent(1)
	got := sent.command.GetReadBranchLog()
	want := &linkv1.ReadBranchLog{OperationId: got.GetOperationId(), ResolvedPath: f.mainPath, Branch: "main", Limit: 20,
		FolderTarget: foldertarget.Attached(f.main, []string{f.mainCommit})}
	if sent.machine != f.machine || got.String() != want.String() {
		t.Fatalf("The command must read 20 commits of the base branch in the main checkout, got %v.", got)
	}
	apply(sent, &linkv1.BranchLogSeen{Result: &linkv1.BranchLogSeen_Log{Log: &linkv1.BranchLog{Commits: []*linkv1.BranchCommit{
		{Commit: "7777", Subject: "Add the merge", Author: "Builder", CommittedUnix: 1_700_000_000},
		{Commit: "8888", Subject: "Start", Author: "Builder", CommittedUnix: 1_600_000_000},
	}}}})
	result := task.Wait(t)
	reply, ok := result.reply.(*webv1.ReadBaseBranchResponse)
	if result.err != nil || !ok || len(reply.GetCommits()) != 2 || reply.GetCommits()[0].GetCommit() != "7777" ||
		reply.GetCommits()[0].GetSubject() != "Add the merge" || reply.GetCommits()[0].GetCommittedAt().GetSeconds() != 1_700_000_000 ||
		reply.GetBranchMissing() {
		t.Fatalf("The reply must carry the commits, newest first, got %v and %v.", reply, result.err)
	}

	task = read("log-2")
	apply(awaitSent(2), &linkv1.BranchLogSeen{Result: &linkv1.BranchLogSeen_Refusal{Refusal: linkv1.FolderRefusal_FOLDER_REFUSAL_NOT_READABLE}})
	if result := task.Wait(t); connect.CodeOf(result.err) != connect.CodeFailedPrecondition {
		t.Fatalf("A refusal of the machine must be a folder refusal, got %v.", result.err)
	}

	task = read("log-3")
	f.settle(t, awaitSent(3), link.OutcomeExpired)
	if result := task.Wait(t); connect.CodeOf(result.err) != connect.CodeDeadlineExceeded {
		t.Fatalf("A command that the machine did not take must end the call, got %v.", result.err)
	}

	// A main checkout that holds another repository is refused with the sentence of that fault
	// (issue 2033).
	task = read("log-5")
	apply(awaitSent(4), &linkv1.BranchLogSeen{Result: &linkv1.BranchLogSeen_Refusal{Refusal: linkv1.FolderRefusal_FOLDER_REFUSAL_OTHER_REPOSITORY}})
	var refused *connect.Error
	if result := task.Wait(t); !errors.As(result.err, &refused) || refused.Code() != connect.CodeFailedPrecondition ||
		refused.Message() != foldertarget.OtherRepositorySentence {
		t.Fatalf("A main checkout of another repository must be refused with its sentence, got %v.", result.err)
	}

	f.exec(t, "UPDATE projects SET archived = true WHERE kind = 'repository'")
	if _, err := f.service.ReadBaseBranch(t.Context(), keyed(&webv1.ReadBaseBranchRequest{RepositoryId: f.repository}, "log-4")); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("A repository without a main checkout must be refused with failed_precondition, got %v.", err)
	}
}
