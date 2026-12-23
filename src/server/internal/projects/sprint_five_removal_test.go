package projects_test

import (
	"context"
	"errors"
	"testing"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

func TestSprintFiveProjectRemoval(t *testing.T) {
	t.Parallel()
	t.Run("HeldProject", testRemovalRetainsHeldProject)
	t.Run("LargeMembership", testRemovalWithinFiveReferences)
	t.Run("CreationOperations", testRemovalClosesCreationOperations)
	t.Run("ConflictRollsBack", testRemovalRollsBackProjectCleanup)
	t.Run("RemovalWinsLateReport", func(t *testing.T) {
		t.Parallel()
		testRemovalAgainstLateCreation(t, false)
	})
	t.Run("ReportWinsRemoval", func(t *testing.T) {
		t.Parallel()
		testRemovalAgainstLateCreation(t, true)
	})
	t.Run("SharedRefreshOnce", testRemovalSharesRefresh)
	t.Run("InspectionAndAttachmentUnstamped", testRemovalLeavesFolderOperationsUnstamped)
}

// testRemovalSharesRefresh lets an earlier part record the repository refresh in the same write,
// and requires one refresh in the feed (issue 1765).
func testRemovalSharesRefresh(t *testing.T) {
	t.Parallel()
	report := newReportFixture(t, reportControls{})
	refresh := removalRepositoryRef("refresh", store.Saved)
	earlierRefreshDouble := link.PartHooks{MachineRemoved: func(_ context.Context, tx *store.Tx, _ string) error {
		return tx.RecordOnce(refresh)
	}}
	f := sprintFiveRemovalFixture(t, report, link.PartHooks{MachineRemoved: report.service.RemoveMachine}, earlierRefreshDouble)
	seedRepository(t, report, f.machine, repositoryOrigin{})
	head := repositoryFeedHead(t, report)
	requireRemovalSuccess(t, f.remove(t.Context(), f.machine, ""))
	f.requireRemovedMachine(t, f.machine)
	requireRepositoryCounts(t, report, 0, 0)
	f.requireFeed(t, head, removalMachineRef(f.machine), refresh)
}

// testRemovalLeavesFolderOperationsUnstamped requires that removal stamps the retention time only
// on creations. An inspection and an attachment that it closes start their retention when the
// retirement pass first observes them, as before sprint 5 (issue 1765).
func testRemovalLeavesFolderOperationsUnstamped(t *testing.T) {
	t.Parallel()
	f := newRemovalFixture(t, false)
	inspect := f.admit(t, "inspection open at removal", false)
	add := f.admit(t, "attachment open at removal", true)
	// Without their Link commands, the removal hook of Projects closes both operations itself.
	f.disconnect(t)
	f.exec(t, "DELETE FROM link_commands WHERE machine_id = $1", f.machine)
	requireRemovalSuccess(t, f.remove(t.Context(), f.machine, ""))
	for _, closed := range []struct {
		kind string
		op   reportOperation
	}{{"inspection", inspect}, {"attachment", add}} {
		f.requireFailure(t, closed.op, "machine_removed", connect.CodeNotFound, removalMachineMessage)
		if !repositoryObserve[bool](t, f.reportFixture,
			"SELECT retention_started_at IS NULL FROM folder_operations WHERE id = $1", closed.op.id) {
			t.Errorf("Removal stamped the retention time of the closed %s.", closed.kind)
		}
	}
}

func seedHeldRemovalProject(t *testing.T, f *reportFixture) (*webv1.Project, *webv1.Repository) {
	t.Helper()
	project, repo := watchedProjectSeed(t, "A project that stays")
	folder := watchSeedFolder(t, "/workspace/held-project")
	folder.RunnerId = f.machine
	project.RunnerId, project.FolderId = f.machine, folder.Id
	project.Branch = new("work/saved-branch")
	repo.Folders = []*webv1.RepositoryFolder{folder}
	writeWatchSeed(t, f.db, func(ctx context.Context, tx *store.Tx) error {
		if err := insertWatchedProject(ctx, tx, project, repo); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, "UPDATE repository_folders SET held_by_agent_id = $1 WHERE id = $2", project.LeadAgentId, folder.Id)
		return err
	})
	if !repositoryObserve[bool](t, f, `
SELECT EXISTS (SELECT FROM repository_folders
               WHERE id = $1 AND machine_id = $2 AND repository_id = $3 AND held_by_agent_id = $4)`,
		project.FolderId, project.RunnerId, project.RepositoryId, project.LeadAgentId) {
		t.Fatal("The fixture did not reserve the project's exact checkout.")
	}
	return project, repo
}

func requireRetainedRemovalProject(t *testing.T, f *reportFixture, project *webv1.Project) {
	t.Helper()
	if !repositoryObserve[bool](t, f, `
SELECT EXISTS (SELECT FROM projects
               WHERE id = $1 AND repository_id = $2 AND folder_id = $3 AND machine_id = $4
                 AND lead_agent_id = $5 AND name = $6 AND goal = $7 AND branch IS NOT DISTINCT FROM $8::text)
   AND EXISTS (SELECT FROM repositories WHERE id = $2)
   AND NOT EXISTS (SELECT FROM repository_folders WHERE id = $3 OR held_by_agent_id = $5)`,
		project.Id, project.RepositoryId, project.FolderId, project.RunnerId, project.LeadAgentId,
		project.Name, project.Goal, project.Branch) {
		t.Fatal("Removal did not preserve the complete project and its repository while deleting its checkout and hold.")
	}
}

func testRemovalRetainsHeldProject(t *testing.T) {
	t.Parallel()
	f := newRemovalFixture(t, false)
	project, _ := seedHeldRemovalProject(t, f.reportFixture)
	withoutFolders := f.registerPeer(t, "Machine without a checkout")
	head := repositoryFeedHead(t, f.reportFixture)
	requireRemovalSuccess(t, f.remove(t.Context(), withoutFolders.ID, ""))
	f.requireFeed(t, head, removalMachineRef(withoutFolders.ID))

	head = repositoryFeedHead(t, f.reportFixture)
	requireRemovalSuccess(t, f.remove(t.Context(), f.machine, ""))
	f.requireRemovedMachine(t, f.machine)
	requireRetainedRemovalProject(t, f.reportFixture, project)
	requireRepositoryCounts(t, f.reportFixture, 1, 0)
	f.requireFeed(t, head, removalMachineRef(f.machine), store.ChangeRef{Topic: "projects", Key: "refresh", Change: store.Saved},
		removalRepositoryRef("refresh", store.Saved))
}

func sprintFiveRemovalFixture(t *testing.T, f *reportFixture, projectsHooks link.PartHooks, earlier ...link.PartHooks) *removalFixture {
	t.Helper()
	state := link.NewState(f.db, f.registry, f.hub)
	for _, hooks := range append(earlier, projectsHooks) {
		if err := state.RegisterPart(hooks); err != nil {
			t.Fatal("The fixture could not register the machine-removal participants.")
		}
	}
	return &removalFixture{f, machines.NewService(f.db, nil, f.registry, nil).WithLink(state)}
}

func creationRemovalFixture(t *testing.T, f *repositoryMadeFixture) *removalFixture {
	t.Helper()
	return sprintFiveRemovalFixture(t, f.reportFixture, link.PartHooks{
		MachineRemoved: f.creationService.RemoveMachine,
		CommandSettled: map[link.CommandKind]func(context.Context, *store.Tx, link.Settlement) error{
			link.CommandMakeRepository: f.creationService.SettleRepositoryCommand,
		},
	})
}

func testRemovalWithinFiveReferences(t *testing.T) {
	t.Parallel()
	report := newReportFixture(t, reportControls{})
	// The Agents double spends all three references assigned to its removal hook.
	agentRefs := []store.ChangeRef{
		{Topic: "agents", Key: "!refresh", Change: store.Saved},
		{Topic: "harness_choices", Key: "!refresh", Change: store.Saved},
		{Topic: "agent_thread", Key: "!refresh", Change: store.Saved},
	}
	agentsRemovalFeedDouble := link.PartHooks{MachineRemoved: func(_ context.Context, tx *store.Tx, _ string) error {
		for _, ref := range agentRefs {
			if err := tx.RecordOnce(ref); err != nil {
				return err
			}
		}
		return nil
	}}
	f := sprintFiveRemovalFixture(t, report, link.PartHooks{MachineRemoved: report.service.RemoveMachine}, agentsRemovalFeedDouble)
	const memberships = 254
	for range memberships {
		seedRepository(t, report, f.machine, repositoryOrigin{})
	}
	requireRepositoryCounts(t, report, memberships, memberships)
	head := repositoryFeedHead(t, report)
	requireRemovalSuccess(t, f.remove(t.Context(), f.machine, ""))
	f.requireRemovedMachine(t, f.machine)
	requireRepositoryCounts(t, report, 0, 0)
	f.requireFeed(t, head, append(agentRefs, removalMachineRef(f.machine), removalRepositoryRef("refresh", store.Saved))...)
}

func settleDeferredCreationForRemoval(t *testing.T, f *repositoryMadeFixture, op madeOperation) {
	t.Helper()
	state := link.NewState(f.db, f.registry, f.hub)
	deferSettlementLinkDouble := func(ctx context.Context, tx *store.Tx, result link.Settlement) error {
		result.DeferForAgentStarts = true
		return f.creationService.SettleRepositoryCommand(ctx, tx, result)
	}
	if err := state.RegisterPart(link.PartHooks{
		CommandSettled: map[link.CommandKind]func(context.Context, *store.Tx, link.Settlement) error{
			link.CommandMakeRepository: deferSettlementLinkDouble,
		},
	}); err != nil {
		t.Fatal("The fixture could not register the defer-marked settlement callback.")
	}
	f.acceptCreationResult(t, state, op, linkv1.CommandOutcome_COMMAND_OUTCOME_DONE)
	requireOpenCreationMarker(t, f, op, "done")
	f.requireCommand(t, op.row, 1, "done", "", nil)
}

func testRemovalClosesCreationOperations(t *testing.T) {
	t.Parallel()
	f, clock, unknown := retainedCreationFixture(t)
	removal := creationRemovalFixture(t, f)
	peer := f.registerPeer(t, "Machine with a surviving folder")
	open := f.admitCreation(t)
	f.exec(t, "DELETE FROM link_commands WHERE id = $1", open.row.command)
	requireOpenCreationMarker(t, f, open, "")
	deferred := f.admitCreation(t)
	settleDeferredCreationForRemoval(t, f, deferred)

	resolved := f.admitCreation(t)
	f.applyMade(t, resolved.evidence())
	reply := f.requireCreationReply(t, resolved)
	survivor := removal.addFolder(t, reply.GetRepository().GetId(), peer.ID, "/workspace/surviving-checkout")
	resolvedRow := f.row(t, resolved.row)

	// The resolved creation's folder is attached, so this creation takes another name (issue 2033).
	refused := f.admitCreationNamed(t, "taken-repository")
	f.applyMade(t, madeRefusal(refused, linkv1.RepositoryRefusal_REPOSITORY_REFUSAL_NAME_EXISTS))
	const earlierRefusal = "That repository name already exists on the machine."
	f.requireCreationFailure(t, refused, "failed", connect.CodeAlreadyExists, earlierRefusal)
	refusedRow := f.row(t, refused.row)

	other := admitCreationOnOtherMachine(t, f)
	deferCreationSettlement(t, f, other, link.OutcomeHistoryRestored)
	otherRow := f.row(t, other.row)
	seedRepository(t, f.reportFixture, f.machine, repositoryOrigin{})
	requireRepositoryCounts(t, f.reportFixture, 2, 3)

	terminalAt := clock.now
	removedAt := terminalAt.Add(repositoryCreationRetention / 2)
	clock.set(t, f.operationFixture, removedAt)
	head := repositoryFeedHead(t, f.reportFixture)
	requireRemovalSuccess(t, removal.remove(t.Context(), f.machine, ""))

	f.requireCreationFailure(t, open, "failed", connect.CodeNotFound, removalMachineMessage)
	requireCreationRetentionStamp(t, f, open, removedAt)
	f.requireCreationFailure(t, unknown, "failed", connect.CodeNotFound, removalMachineMessage)
	requireCreationRetentionStamp(t, f, unknown, terminalAt)
	f.requireCreationFailure(t, deferred, "failed", connect.CodeNotFound, removalMachineMessage)
	requireCreationRetentionStamp(t, f, deferred, removedAt)
	for _, op := range []madeOperation{unknown, deferred} {
		f.requireCommand(t, op.row, 1, "done", "", nil)
	}
	f.requireCreationReceipt(t, resolved)
	requireOperationReply(t, resolved.call.run(t.Context(), f.creationService, resolved.call.key), resolvedRow.reply)
	f.requireUnchanged(t, resolved.row, resolvedRow)
	requireCreationRetentionStamp(t, f, resolved, terminalAt)
	f.requireCreationFailure(t, refused, "failed", connect.CodeAlreadyExists, earlierRefusal)
	f.requireUnchanged(t, refused.row, refusedRow)
	requireCreationRetentionStamp(t, f, refused, terminalAt)
	f.requireUnchanged(t, other.row, otherRow)
	requireOpenCreationMarker(t, f, other, "history_restored")

	removal.requireRemovedMachine(t, f.machine)
	requireRepositoryCounts(t, f.reportFixture, 1, 1)
	requireRemovalSurvivor(t, removal, reply.GetRepository(), survivor)
	removal.requireFeed(t, head, removalMachineRef(f.machine), removalRepositoryRef("refresh", store.Saved))
}

func testRemovalRollsBackProjectCleanup(t *testing.T) {
	t.Parallel()
	f, _, unknown := retainedCreationFixture(t)
	removal := creationRemovalFixture(t, f)
	project, _ := seedHeldRemovalProject(t, f.reportFixture)
	// Link deletes its machine row after Projects has staged its changes.
	f.exec(t, `
CREATE SEQUENCE removal_fault_reached;
CREATE FUNCTION fail_removal_after_projects() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  PERFORM nextval('removal_fault_reached');
  RAISE EXCEPTION 'Fixture rejects the final removal write' USING ERRCODE = '23514';
END
$$;
CREATE TRIGGER fail_removal_after_projects BEFORE DELETE ON link_machines
FOR EACH ROW EXECUTE FUNCTION fail_removal_after_projects()`)
	before := removal.rollbackSnapshot(t)
	head := repositoryFeedHead(t, f.reportFixture)
	const removalKey = "retry sprint five machine removal"
	err := removal.remove(t.Context(), f.machine, removalKey)
	requireOperationRefusal(t, operationResult{err: err}, connect.CodeUnavailable, operationDatabase)
	if !repositoryObserve[bool](t, f.reportFixture, "SELECT is_called FROM removal_fault_reached") {
		t.Fatal("Removal failed before reaching the fault after staged Projects cleanup.")
	}
	if repositoryObserve[bool](t, f.reportFixture, "SELECT removed_machine_name IS NOT NULL FROM projects WHERE id = $1", project.Id) {
		t.Fatal("The failed removal left a removed machine name on the project.")
	}
	after := removal.rollbackSnapshot(t)
	for relation, digest := range before {
		if after[relation] != digest {
			t.Errorf("The failed removal changed %s.", relation)
		}
	}
	f.requireCreationFailure(t, unknown, "unknown", connect.CodeDeadlineExceeded, repositoryCreationUnknown)

	f.exec(t, "DROP TRIGGER fail_removal_after_projects ON link_machines")
	requireRemovalSuccess(t, removal.remove(t.Context(), f.machine, removalKey))
	f.requireCreationFailure(t, unknown, "failed", connect.CodeNotFound, removalMachineMessage)
	requireRetainedRemovalProject(t, f.reportFixture, project)
	removal.requireFeed(t, head, removalMachineRef(f.machine), store.ChangeRef{Topic: "projects", Key: "refresh", Change: store.Saved},
		removalRepositoryRef("refresh", store.Saved))
}

func testRemovalAgainstLateCreation(t *testing.T, reportFirst bool) {
	f, clock, op := retainedCreationFixture(t)
	removal := creationRemovalFixture(t, f)
	seedRepository(t, f.reportFixture, f.machine, repositoryOrigin{})
	head := repositoryFeedHead(t, f.reportFixture)
	release := removal.holdFolderWrite(t, reportFirst)
	defer release()

	if reportFirst {
		event := startCreationHistoryReport(t, f, op, nil)
		reporter := awaitRemovalFolderGate(t, removal, event)
		task := removal.startRemoval(t, f.machine)
		awaitRemovalBlock(t, removal, task, reporter, "transactionid")
		release()
		requireRepositoryEvent(t, event.Wait(t), 1)
		requireRemovalSuccess(t, task.Wait(t))

		row := f.row(t, op.row)
		var reply webv1.CreateRepositoryResponse
		if row.state != "succeeded" || row.failure != "" || proto.Unmarshal(row.reply, &reply) != nil ||
			reply.GetRepository().GetId() == "" || reply.GetFolder().GetId() == "" {
			t.Fatal("Removal did not preserve the reply from the winning late report.")
		}
		requireRepositoryFolder(t, reply.GetFolder(), f.machine, op.resolved())
		requireProjectWatchRecord(t, reply.GetRepository(), &webv1.Repository{
			Id: reply.GetRepository().GetId(), Name: op.call.name, MainBranch: "main", Letters: "NR",
			Folders: []*webv1.RepositoryFolder{reply.GetFolder()},
		})
		f.requireCreationReceipt(t, op)
		requireOperationReply(t, op.call.run(t.Context(), f.creationService, op.call.key), row.reply)
		f.requireUnchanged(t, op.row, row)
		removal.requireFeed(t, head, store.ChangeRef{Topic: "machines", Key: f.machine, Change: store.Saved},
			removalRepositoryRef(reply.GetRepository().GetId(), store.Saved),
			removalMachineRef(f.machine), removalRepositoryRef("refresh", store.Saved))
	} else {
		task := removal.startRemoval(t, f.machine)
		remover := awaitRemovalFolderGate(t, removal, task)
		event := startCreationHistoryReport(t, f, op, nil)
		awaitRemovalBlock(t, removal, event, remover, "transactionid")
		release()
		requireRemovalSuccess(t, task.Wait(t))
		result := event.Wait(t)
		if !errors.Is(result.err, link.ErrUnknownMachine) || result.result.Applied {
			t.Fatal("The late report did not lose to the removed machine fence.")
		}
		f.requireCreationFailure(t, op, "failed", connect.CodeNotFound, removalMachineMessage)
		removal.requireFeed(t, head, removalMachineRef(f.machine), removalRepositoryRef("refresh", store.Saved))
	}
	requireCreationRetentionStamp(t, f, op, clock.now)
	f.requireCommand(t, op.row, 1, "done", "", nil)
	removal.requireRemovedMachine(t, f.machine)
	requireRepositoryCounts(t, f.reportFixture, 0, 0)
}

func seedRemovalOrphans(t *testing.T, f *removalFixture, count int) []*webv1.Repository {
	t.Helper()
	repos := make([]*webv1.Repository, 0, count)
	for range count {
		repo, folder := seedRepository(t, f.reportFixture, f.machine, repositoryOrigin{})
		repo.Folders = []*webv1.RepositoryFolder{folder}
		repos = append(repos, repo)
	}
	return repos
}
