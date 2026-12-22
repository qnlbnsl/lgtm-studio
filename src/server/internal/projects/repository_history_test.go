package projects_test

import (
	"context"
	"testing"
	"time"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
)

const repositoryCreationRetention = 24 * time.Hour

func TestMakeRepositoryDeferredHistory(t *testing.T) {
	t.Parallel()
	t.Run("SettlementThroughCutoff", func(t *testing.T) {
		t.Parallel()
		f := newRepositoryMadeFixture(t)
		clock := useRepositoryHistoryClock(t, f)
		cases := []struct {
			outcome link.SettlementOutcome
			op      madeOperation
		}{
			{link.OutcomeDone, f.admitCreation(t)},
			{link.OutcomeHistoryRestored, f.admitCreation(t)},
			{link.OutcomeExpired, f.admitCreation(t)},
			{link.OutcomeUnsupported, f.admitCreation(t)},
		}
		unmarked := f.admitCreation(t)
		other := admitCreationOnOtherMachine(t, f)
		for _, outcome := range []link.SettlementOutcome{link.OutcomeExpired, link.OutcomeUnsupported} {
			op := f.admitCreation(t)
			f.settle(t, f.machine, madeCommand(op.row, op.call.name), outcome)
			f.requireCreationFailure(t, op, "failed", connect.CodeDeadlineExceeded, "The machine did not take the folder command.")
		}
		look := f.admit(t, projectMigrationID(t), false)
		f.settle(t, f.machine, lookCommand(look), link.OutcomeHistoryRestored)
		f.requireFailure(t, look, "no_answer", connect.CodeDeadlineExceeded, operationDeadline)

		head := repositoryFeedHead(t, f.reportFixture)
		for _, tc := range cases {
			deferCreationSettlement(t, f, tc.op, tc.outcome)
			requireOpenCreationMarker(t, f, tc.op, string(tc.outcome))
		}
		deferCreationSettlement(t, f, other, link.OutcomeDone)
		requireHistoryFeedUnchanged(t, f, head)

		reopenRepositoryHistoryStore(t, f, clock)
		for _, tc := range cases {
			requireOpenCreationMarker(t, f, tc.op, string(tc.outcome))
		}
		requireOpenCreationMarker(t, f, other, string(link.OutcomeDone))
		unmarkedBefore, otherBefore := f.row(t, unmarked.row), f.row(t, other.row)

		winner := cases[0].op
		f.applyMade(t, winner.evidence())
		reply := f.requireCreationReply(t, winner)
		requireRepositorySavesAfter(t, f.reportFixture, head, reply.GetRepository().GetId())
		winnerBefore := f.row(t, winner.row)
		requireCreationRetentionStamp(t, f, winner, clock.now)

		head = repositoryFeedHead(t, f.reportFixture)
		firstCutoff := clock.now.Add(time.Hour)
		clock.set(t, f.operationFixture, firstCutoff)
		freshInventoryLinkDouble(t, f, &linkv1.AgentStarts{Starts: []*linkv1.HeldAgentStart{{
			AgentId: projectMigrationID(t), StartId: projectMigrationID(t), RunId: projectMigrationID(t), ProcessAlive: true,
		}}})
		requireHistoryFeedUnchanged(t, f, head)
		var cutoffs []reportRow
		for _, tc := range cases[1:] {
			f.requireCreationFailure(t, tc.op, "unknown", connect.CodeDeadlineExceeded, repositoryCreationUnknown)
			requireCreationRetentionStamp(t, f, tc.op, firstCutoff)
			cutoffs = append(cutoffs, f.row(t, tc.op.row))
		}

		clock.set(t, f.operationFixture, firstCutoff.Add(time.Hour))
		freshInventoryLinkDouble(t, f, &linkv1.AgentStarts{})
		requireHistoryFeedUnchanged(t, f, head)
		for i, tc := range cases[1:] {
			f.requireUnchanged(t, tc.op.row, cutoffs[i])
			requireCreationRetentionStamp(t, f, tc.op, firstCutoff)
		}
		f.requireUnchanged(t, winner.row, winnerBefore)
		requireCreationRetentionStamp(t, f, winner, clock.now)
		for _, retained := range []struct {
			op     madeOperation
			before reportRow
			marker string
		}{
			{unmarked, unmarkedBefore, ""},
			{other, otherBefore, string(link.OutcomeDone)},
		} {
			f.requireUnchanged(t, retained.op.row, retained.before)
			requireOpenCreationMarker(t, f, retained.op, retained.marker)
		}
		requireRepositoryCounts(t, f.reportFixture, 1, 1)
	})

	// A deferred settlement marks a creation only when its command matches too (issue 1758).
	t.Run("AnotherCreationsCommand", func(t *testing.T) {
		t.Parallel()
		f := newRepositoryMadeFixture(t)
		clock := useRepositoryHistoryClock(t, f)
		op, other := f.admitCreation(t), f.admitCreation(t)
		foreign := madeCommand(op.row, op.call.name)
		foreign.Id = other.row.command
		deferCreationSettlementOn(t, f, f.machine, foreign, link.OutcomeDone)
		for _, open := range []madeOperation{op, other} {
			requireOpenCreationMarker(t, f, open, "")
		}
		freshInventoryLinkDouble(t, f, &linkv1.AgentStarts{})
		for _, open := range []madeOperation{op, other} {
			requireOpenCreationMarker(t, f, open, "")
		}

		deferCreationSettlement(t, f, op, link.OutcomeDone)
		requireOpenCreationMarker(t, f, op, string(link.OutcomeDone))
		requireOpenCreationMarker(t, f, other, "")
		freshInventoryLinkDouble(t, f, &linkv1.AgentStarts{})
		f.requireCreationFailure(t, op, "unknown", connect.CodeDeadlineExceeded, repositoryCreationUnknown)
		requireCreationRetentionStamp(t, f, op, clock.now)
		requireOpenCreationMarker(t, f, other, "")
	})

	t.Run("CutoffOnStoredMarker", func(t *testing.T) {
		t.Parallel()
		f := newRepositoryMadeFixture(t)
		clock := useRepositoryHistoryClock(t, f)
		op := f.admitCreation(t)
		// Seed committed deferred state so this can exercise the cutoff on its own.
		f.exec(t, "UPDATE folder_operations SET deferred_outcome = $2 WHERE id = $1", op.row.id, link.OutcomeDone)
		head := repositoryFeedHead(t, f.reportFixture)
		freshInventoryLinkDouble(t, f, &linkv1.AgentStarts{})
		f.requireCreationFailure(t, op, "unknown", connect.CodeDeadlineExceeded, repositoryCreationUnknown)
		requireCreationRetentionStamp(t, f, op, clock.now)
		requireHistoryFeedUnchanged(t, f, head)

		// A settlement delivered after closure cannot reinstate the marker.
		before := f.row(t, op.row)
		deferCreationSettlement(t, f, op, link.OutcomeDone)
		f.requireUnchanged(t, op.row, before)
		requireCreationRetentionStamp(t, f, op, clock.now)
		requireHistoryFeedUnchanged(t, f, head)
	})
}

func TestRepositoryMadeRetention(t *testing.T) {
	t.Parallel()
	t.Run("LateSuccessReusesAttachedFolder", func(t *testing.T) {
		t.Parallel()
		f, clock, op := retainedCreationFixture(t)
		_, attached := applyRepositoryAdd(t, f.reportFixture, f.machine, f.streamID, &f.mark, nil, op.resolved(), repositoryOrigin{})
		clock.set(t, f.operationFixture, clock.now.Add(repositoryCreationRetention-time.Microsecond))
		head := repositoryFeedHead(t, f.reportFixture)
		f.applyMade(t, op.evidence())
		reply := f.requireCreationReply(t, op)
		if reply.GetRepository().GetId() != attached.GetRepository().GetId() ||
			reply.GetFolder().GetId() != attached.GetFolder().GetId() {
			t.Error("Late evidence did not recover the saved repository and folder identities.")
		}
		requireCreationRetentionStamp(t, f, op, clock.now)
		requireRepositoryCounts(t, f.reportFixture, 1, 1)
		requireNoHistoryProjectPublication(t, f, head)
	})

	t.Run("LateRefusalAfterFreshCutoff", func(t *testing.T) {
		t.Parallel()
		f := newRepositoryMadeFixture(t)
		clock := useRepositoryHistoryClock(t, f)
		op := f.admitCreation(t)
		deferCreationSettlement(t, f, op, link.OutcomeExpired)
		requireOpenCreationMarker(t, f, op, string(link.OutcomeExpired))
		freshInventoryLinkDouble(t, f, &linkv1.AgentStarts{})
		f.requireCreationFailure(t, op, "unknown", connect.CodeDeadlineExceeded, repositoryCreationUnknown)
		clock.set(t, f.operationFixture, clock.now.Add(repositoryCreationRetention-time.Microsecond))
		head := repositoryFeedHead(t, f.reportFixture)
		f.applyMade(t, madeRefusal(op, linkv1.RepositoryRefusal_REPOSITORY_REFUSAL_NAME_EXISTS))
		f.requireCreationFailure(t, op, "failed", connect.CodeAlreadyExists, "That repository name already exists on the machine.")
		requireCreationRetentionStamp(t, f, op, clock.now)
		requireRepositoryCounts(t, f.reportFixture, 0, 0)
		requireNoHistoryProjectPublication(t, f, head)
	})

	for _, boundary := range []struct {
		name  string
		after time.Duration
	}{
		{"AtExpiry", 0},
		{"AfterExpiry", time.Microsecond},
	} {
		t.Run(boundary.name, func(t *testing.T) {
			t.Parallel()
			f, clock, op := retainedCreationFixture(t)
			clock.set(t, f.operationFixture, clock.now.Add(repositoryCreationRetention+boundary.after))
			head, before := repositoryFeedHead(t, f.reportFixture), f.row(t, op.row)
			f.applyMade(t, op.evidence())
			f.applyMade(t, madeRefusal(op, linkv1.RepositoryRefusal_REPOSITORY_REFUSAL_NAME_EXISTS))
			f.requireUnchanged(t, op.row, before)
			f.requireCreationFailure(t, op, "unknown", connect.CodeDeadlineExceeded, repositoryCreationUnknown)
			requireCreationRetentionStamp(t, f, op, clock.now)
			requireRepositoryCounts(t, f.reportFixture, 0, 0)
			requireNoHistoryProjectPublication(t, f, head)
		})
	}

	t.Run("WaitsAcrossExpiry", testCreationReportWaitsAcrossExpiry)
	t.Run("ReportWinsRetirement", testCreationReportWinsRetirement)
	t.Run("RetirementWinsReport", testCreationRetirementWinsReport)
}

func useRepositoryHistoryClock(t *testing.T, f *repositoryMadeFixture) retireClock {
	t.Helper()
	clock := newRetireClock(t, f.operationFixture)
	// Keep the controlled cutoff ahead of the real transaction-start clock.
	clock.now = f.databaseTime(t).Add(time.Hour)
	clock.set(t, f.operationFixture, clock.now)
	openRepositoryHistoryStore(t, f, clock)
	return clock
}

func openRepositoryHistoryStore(t *testing.T, f *repositoryMadeFixture, clock retireClock) {
	t.Helper()
	f.db = openOperationStore(t, clock.config)
	f.creationService = f.operationFixture.service(t, f.db, f.root)
}

func reopenRepositoryHistoryStore(t *testing.T, f *repositoryMadeFixture, clock retireClock) {
	t.Helper()
	f.db.Close()
	openRepositoryHistoryStore(t, f, clock)
}

func admitCreationOnOtherMachine(t *testing.T, f *repositoryMadeFixture) madeOperation {
	t.Helper()
	peer := f.registerPeer(t, "Other creation fixture")
	f.open(t, peer, 0)
	root := &repositoryRootDouble{State: f.state, machine: peer.ID, root: madeRoot, fresh: true}
	service := f.operationFixture.service(t, f.db, root)
	call := createRepositoryCall{key: projectMigrationID(t), machine: peer.ID, name: "other-repository"}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	caller := call.start(t, ctx, service)
	admission := awaitCreateRepository(t, f.operationFixture, call, madeRoot, caller)
	cancel()
	caller.Wait(t)
	return madeOperation{call: call, row: reportOperation{
		call: operationCall{machine: call.machine}, id: admission.operationID, command: admission.commandID,
	}}
}

// deferCreationSettlement supplies the callback input that Link item 4 produces during repair.
func deferCreationSettlement(t *testing.T, f *repositoryMadeFixture, op madeOperation, outcome link.SettlementOutcome) {
	t.Helper()
	deferCreationSettlementOn(t, f, op.call.machine, madeCommand(op.row, op.call.name), outcome)
}

// deferCreationSettlementOn supplies a deferred settlement of any command on the named machine.
func deferCreationSettlementOn(t *testing.T, f *repositoryMadeFixture, machine string, cmd *linkv1.Command, outcome link.SettlementOutcome) {
	t.Helper()
	settlement := link.Settlement{
		MachineID: machine, Command: cmd,
		Outcome: outcome, DeferForAgentStarts: true,
	}
	if outcome != link.OutcomeHistoryRestored {
		settlement.LastEventNumber = new(uint64(1))
	}
	err := f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		if _, err := f.registry.Lock(ctx, tx, settlement.MachineID); err != nil {
			return err
		}
		return f.creationService.SettleRepositoryCommand(ctx, tx, settlement)
	})
	if err != nil {
		t.Fatal("The defer-marked settlement callback did not commit.")
	}
}

// freshInventoryLinkDouble invokes the cutoff in the write and under the machine lock that Link item 4 supplies.
func freshInventoryLinkDouble(t *testing.T, f *repositoryMadeFixture, starts *linkv1.AgentStarts) {
	t.Helper()
	err := f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		if _, err := f.registry.Lock(ctx, tx, f.machine); err != nil {
			return err
		}
		return f.creationService.AgentStartsApplied(ctx, tx, f.machine, starts)
	})
	if err != nil {
		t.Fatal("The fresh inventory callback did not commit.")
	}
}

func requireOpenCreationMarker(t *testing.T, f *repositoryMadeFixture, op madeOperation, outcome string) {
	t.Helper()
	if !repositoryObserve[bool](t, f.reportFixture, `
SELECT state = 'open' AND reply IS NULL AND failure IS NULL AND retention_started_at IS NULL
   AND COALESCE(deferred_outcome, '') = $2 FROM folder_operations WHERE id = $1`, op.row.id, outcome) {
		t.Errorf("The creation did not stay open with the expected deferred outcome %q and no terminal stamp.", outcome)
	}
	f.requireCreationReceipt(t, op)
}

func requireCreationRetentionStamp(t *testing.T, f *repositoryMadeFixture, op madeOperation, at time.Time) {
	t.Helper()
	if !repositoryObserve[bool](t, f.reportFixture, `
SELECT retention_started_at IS NOT DISTINCT FROM $2::timestamptz AND deferred_outcome IS NULL
FROM folder_operations WHERE id = $1`, op.row.id, at) {
		t.Error("The creation did not keep the expected first terminal timestamp and clear the deferred outcome.")
	}
}

func requireHistoryFeedUnchanged(t *testing.T, f *repositoryMadeFixture, head int64) {
	t.Helper()
	if repositoryFeedHead(t, f.reportFixture) != head {
		t.Error("The operation published an unexpected feed reference.")
	}
}

// Link can publish a Machines presence change when it consumes a numbered report.
func requireNoHistoryProjectPublication(t *testing.T, f *repositoryMadeFixture, head int64) {
	t.Helper()
	if repositoryObserve[bool](t, f.reportFixture,
		"SELECT EXISTS (SELECT FROM feed WHERE position > $1 AND topic IN ('projects', 'repositories'))", head) {
		t.Error("The report published an unexpected Projects feed reference.")
	}
}

func retainedCreationFixture(t *testing.T) (*repositoryMadeFixture, retireClock, madeOperation) {
	t.Helper()
	f := newRepositoryMadeFixture(t)
	clock := useRepositoryHistoryClock(t, f)
	op := f.admitCreation(t)
	f.acceptCreationResult(t, f.repositoryMadeLinkDouble(t, nil), op, linkv1.CommandOutcome_COMMAND_OUTCOME_DONE)
	f.requireCreationFailure(t, op, "unknown", connect.CodeDeadlineExceeded, repositoryCreationUnknown)
	requireCreationRetentionStamp(t, f, op, clock.now)
	return f, clock, op
}

func startCreationHistoryReport(t *testing.T, f *repositoryMadeFixture, op madeOperation,
	after func(context.Context, *store.Tx) error) *storetest.Task[repositoryEventResult] {
	t.Helper()
	made := op.evidence()
	state := f.repositoryMadeLinkDouble(t, func(ctx context.Context, tx *store.Tx, machine string) error {
		if err := f.creationService.ApplyRepositoryMade(ctx, tx, machine, made); err != nil {
			return err
		}
		if after != nil {
			return after(ctx, tx)
		}
		return nil
	})
	event := repositoryEvent(1, madeCarrierEvent(made))
	return storetest.Start(t, func() repositoryEventResult {
		result, err := state.ApplyEvent(t.Context(), f.machine, f.streamID, event)
		return repositoryEventResult{result: result, err: err}
	})
}

func testCreationReportWaitsAcrossExpiry(t *testing.T) {
	t.Parallel()
	f, clock, op := retainedCreationFixture(t)
	cutoff := clock.now.Add(repositoryCreationRetention)
	clock.set(t, f.operationFixture, cutoff.Add(-time.Microsecond))
	head, before := repositoryFeedHead(t, f.reportFixture), f.row(t, op.row)
	gate, err := f.observer.Begin(t.Context())
	if err != nil {
		t.Fatal("The fixture could not open the operation lock transaction.")
	}
	defer func() { _ = gate.Rollback(context.Background()) }()
	if _, err := gate.Exec(t.Context(), "SELECT id FROM folder_operations WHERE id = $1 FOR UPDATE", op.row.id); err != nil {
		t.Fatal("The fixture could not lock the creation operation.")
	}
	task := startCreationHistoryReport(t, f, op, nil)
	awaitRepositoryBlock(t, f.reportFixture, task, int32(f.observer.PgConn().PID()))
	// Commit the clock advance and release the operation lock together.
	clock.set(t, f.operationFixture, cutoff.Add(time.Microsecond))
	if err := gate.Commit(t.Context()); err != nil {
		t.Fatal("The fixture could not release the creation operation after expiry.")
	}
	result := task.Wait(t)
	f.requireCreationMark(t, f.machine, 1, result.result, result.err)
	f.requireUnchanged(t, op.row, before)
	f.requireCreationReceipt(t, op)
	requireCreationRetentionStamp(t, f, op, clock.now)
	requireRepositoryCounts(t, f.reportFixture, 0, 0)
	requireNoHistoryProjectPublication(t, f, head)
}

func testCreationReportWinsRetirement(t *testing.T) {
	t.Parallel()
	f, clock, op := retainedCreationFixture(t)
	pair := retireOperation{call: operationCall{key: op.call.key}, id: op.row.id}
	head := repositoryFeedHead(t, f.reportFixture)
	applied := make(chan int32, 1)
	held, release := storetest.Signal(t)
	defer release()
	task := startCreationHistoryReport(t, f, op, func(ctx context.Context, tx *store.Tx) error {
		var pid int32
		if err := tx.QueryRow(ctx, "SELECT pg_backend_pid()").Scan(&pid); err != nil {
			return err
		}
		applied <- pid
		select {
		case <-held:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	})
	reporter := storetest.Receive(t, "the report applying under the operation lock", applied)
	clock.set(t, f.operationFixture, clock.now.Add(repositoryCreationRetention))
	worker, stop := startRetireWorker(t, f.creationService)
	defer stop()
	worker.await(t, "retirement to wait for the report transaction", func() bool {
		return repositoryObserve[bool](t, f.reportFixture, `
SELECT EXISTS (SELECT FROM pg_stat_activity
WHERE datname = current_database() AND application_name = $1 AND $2 = ANY(pg_blocking_pids(pid)))`,
			retireWorkerName, reporter)
	})
	if pair.rowCount(t, f.operationFixture) != 2 {
		t.Fatal("Retirement split the held pair while the report was uncommitted.")
	}
	release()
	result := task.Wait(t)
	f.requireCreationMark(t, f.machine, 1, result.result, result.err)
	worker.await(t, "retirement to delete the repaired operation and held receipt", func() bool {
		return pair.rowCount(t, f.operationFixture) == 0
	})
	worker.stop(t, stop)
	pair.requireRetired(t, f.operationFixture)

	f.mark = 1
	f.applyMade(t, op.evidence())
	pair.requireRetired(t, f.operationFixture)
	requireRepositoryCounts(t, f.reportFixture, 1, 1)
	repository := repositoryObserve[string](t, f.reportFixture, `
SELECT repository_id FROM repository_folders WHERE machine_id = $1 AND resolved_path = $2`, f.machine, op.resolved())
	requireRepositorySavesAfter(t, f.reportFixture, head, repository)
}

func testCreationRetirementWinsReport(t *testing.T) {
	t.Parallel()
	f, clock, op := retainedCreationFixture(t)
	pair := retireOperation{call: operationCall{key: op.call.key}, id: op.row.id}
	clock.set(t, f.operationFixture, clock.now.Add(repositoryCreationRetention))
	head := repositoryFeedHead(t, f.reportFixture)
	release := holdRetireDelete(t, f.operationFixture)
	defer release()
	worker, stop := startRetireWorker(t, f.creationService)
	defer stop()
	retirer := awaitRetireDelete(t, f.operationFixture, worker)
	task := startCreationHistoryReport(t, f, op, nil)
	awaitRepositoryBlock(t, f.reportFixture, task, retirer)
	if pair.rowCount(t, f.operationFixture) != 2 {
		t.Fatal("One row disappeared before retirement committed.")
	}
	release()
	result := task.Wait(t)
	f.requireCreationMark(t, f.machine, 1, result.result, result.err)
	worker.stop(t, stop)
	pair.requireRetired(t, f.operationFixture)
	requireRepositoryCounts(t, f.reportFixture, 0, 0)
	requireNoHistoryProjectPublication(t, f, head)
}
