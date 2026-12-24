package link

import (
	"context"
	"crypto/ed25519"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1/linkv1connect"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
)

const (
	historyScanKind    = webv1.FailedRunnerRequestKind_FAILED_RUNNER_REQUEST_KIND_SCAN_HARNESSES
	historyRestartKind = webv1.FailedRunnerRequestKind_FAILED_RUNNER_REQUEST_KIND_RESTART
)

type historyWatchPeer struct {
	id, stream string
	key        ed25519.PrivateKey
}

func historyWatchMachine(t *testing.T, f *handshakeFixture, wire linkv1connect.LinkServiceClient, name string) historyWatchPeer {
	t.Helper()
	m, key := f.register(t, name)
	if err := f.s.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		return f.r.SetApproved(ctx, tx, m.ID, name)
	}); err != nil {
		t.Fatal("The failed-request fixture could not approve its distinct machine.")
	}
	seedAdmissionMark(t, f, m.ID, 10)
	s := submitAdmission(t, f, wire, m.ID, key, fixtureStreamID(t), 11)
	requireAdmissionWelcome(t, s, 10)
	awaitAdmissionPublication(t, f, m.ID)
	return historyWatchPeer{m.ID, f.current(t, m.ID).StreamID, key}
}

func (p historyWatchPeer) seed(t *testing.T, f *handshakeFixture, action *linkv1.Command) claimFixtureRow {
	t.Helper()
	return historyMarked(t, f.presenceFixture, seedSettlementCommand(t, f.presenceFixture, p.id, p.stream, action, time.Minute))
}

func (p historyWatchPeer) reset(t *testing.T, f *handshakeFixture, wire linkv1connect.LinkServiceClient, run string) *openClientStream {
	t.Helper()
	mark := eventMark(t, f.presenceFixture, p.id)
	head := f.head(t)
	peer := submitHistoryAdmission(t, f, wire, p.id, p.key, run, 1, 0, 0, nil)
	requireAdmissionWelcome(t, peer, mark)
	awaitAdmissionPublication(t, f, p.id)
	awaitWelcomePresence(t, f, p.id, head)
	return peer
}

// awaitWelcomePresence waits for the second saved reference that the server writes after Welcome
// when a Machines watch read the admission before Welcome finished. The stream writes that reference
// after the hub already holds the handle, so a feed barrier taken right after the admission could
// otherwise count it as a change of the next request. Once the hub holds the handle, the decision is fixed.
func awaitWelcomePresence(t *testing.T, f *handshakeFixture, machineID string, after int64) {
	t.Helper()
	f.hub.mu.Lock()
	m := f.hub.machines[machineID]
	pending := m != nil && m.current != nil && m.current.finished && m.current.watchedBeforeWelcome
	f.hub.mu.Unlock()
	if !pending {
		return
	}
	storetest.Poll(t, "the saved reference that follows a watched Welcome", func() bool {
		return storetest.Scalar[bool](t, f.obs, `SELECT count(DISTINCT xmin::text) >= 2 FROM feed
			WHERE topic='machines' AND scope='' AND key=$1 AND change='saved' AND position>$2`, machineID, after)
	})
}

func historyWatchRoutes(t *testing.T, f *handshakeFixture) removalFixture {
	t.Helper()
	if f.s.Migrate(t.Context(), machines.Migrations(), Migrations(), auth.Migrations()) != nil {
		t.Fatal("The failed-request watch could not migrate owner sessions.")
	}
	return integrationRemovalRoutes(t, f)
}

type historyRunnersWatch = connect.ServerStreamForClient[webv1.WatchRunnersResponse]

func openHistoryWatch(t *testing.T, route removalFixture) *historyRunnersWatch {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	t.Cleanup(cancel)
	req := removalRequest(route, &webv1.WatchRunnersRequest{})
	req.Header().Del(store.RequestKeyHeader)
	s, err := route.clients.WatchRunners(ctx, req)
	if err != nil {
		t.Fatalf("The signed-in Machines watch could not start. Received code %s.", connect.CodeOf(err))
	}
	t.Cleanup(func() { cancel(); _ = s.Close() })
	return s
}

func historyMachineRef(t *testing.T, f *handshakeFixture, after int64, machine, change string) int64 {
	t.Helper()
	return storetest.Scalar[int64](t, f.obs, `SELECT COALESCE(min(position),0) FROM feed
		WHERE topic='machines' AND scope='' AND key=$1 AND position>$2 AND change=$3`, machine, after, change)
}

func historyWatchFrame(t *testing.T, watch *historyRunnersWatch, position int64) *webv1.WatchRunnersResponse {
	t.Helper()
	if position == 0 {
		t.Fatal("The transaction did not publish the expected Machines reference.")
	}
	for watch.Receive() {
		msg := watch.Msg()
		at := msg.GetPosition().GetValue()
		if at == uint64(position) {
			return msg
		}
		if at > uint64(position) {
			break
		}
	}
	t.Errorf("The live Machines watch did not deliver the expected saved or removed position.")
	return nil
}

type historyNotice struct {
	id   string
	kind webv1.FailedRunnerRequestKind
	at   time.Time
}

func readHistoryNotice(t *testing.T, f *handshakeFixture, id string, kind webv1.FailedRunnerRequestKind) historyNotice {
	t.Helper()
	at := requireSettlementTerminal(t, f.presenceFixture, id, "history_restored")
	return historyNotice{id, kind, at}
}

func checkHistoryNotices(t *testing.T, client *webv1.Runner, id string, want ...historyNotice) {
	t.Helper()
	got := client.GetFailedRequests()
	if client.GetId() != id || len(got) != len(want) {
		t.Errorf("The watch projected %d failed requests for the saved machine. Want %d.", len(got), len(want))
		return
	}
	for i, entry := range got {
		if entry.GetId() != want[i].id || entry.GetKind() != want[i].kind ||
			entry.GetFailedAt() == nil || entry.GetFailedAt().CheckValid() != nil || !entry.GetFailedAt().AsTime().Equal(want[i].at) {
			t.Error("The watch did not preserve the expected request identifier, kind, database finish time and ordering.")
		}
	}
}

func historyOnline(t *testing.T, peer *openClientStream, mark uint64) {
	t.Helper()
	sendHandshake(t, peer, eventFrame(factsEvent(mark+1, "Fresh facts for retry")))
	requireEventAck(t, peer, mark+1)
	sendHandshake(t, peer, eventFrame(harnessEvent(mark+2)))
	requireEventAck(t, peer, mark+2)
}

func historyScanRequest(t *testing.T, route removalFixture, id, key string) error {
	t.Helper()
	req := removalRequest(route, &webv1.ScanRunnerHarnessesRequest{Id: id})
	req.Header().Set(store.RequestKeyHeader, key)
	_, err := route.clients.ScanRunnerHarnesses(t.Context(), req)
	return err
}

func TestWatchRunnersListsRestoredRequests(t *testing.T) {
	t.Parallel()
	t.Run("ResetAndSnapshot", testWatchRestoredRequestsReset)
	t.Run("ArrivalReference", testWatchRestoredRequestsArrivalReference)
	t.Run("PersistedProjection", testWatchPersistedHistoryFailure)
}

func testWatchPersistedHistoryFailure(t *testing.T) {
	t.Parallel()
	f := newServerStreamFixture(t, handshakeFixtureOptions{})
	route := historyWatchRoutes(t, f)
	wire := f.wire(t, handshakeWireOptions{})
	target := historyWatchMachine(t, f, wire, "persisted history failure")
	row := target.seed(t, f, restartAction())
	if !storetest.Scalar[bool](t, f.obs, "SELECT to_jsonb(c) ? 'failed_request_until' FROM link_commands c WHERE id=$1", row.id) {
		t.Fatal("The failed-request ledger lacks its display deadline.")
	}
	outboxFixtureExec(t, f.obs, `WITH sampled AS (SELECT clock_timestamp() AS at)
		UPDATE link_commands SET outcome='history_restored', payload=NULL, finished_at=sampled.at,
		failed_request_until=sampled.at+interval '10 minutes'
		FROM sampled WHERE id=$1`, row.id)
	want := readHistoryNotice(t, f, row.id, historyRestartKind)
	checkHistoryNotices(t, recoverySnapshot(t, openHistoryWatch(t, route), target.id), target.id, want)
}

func testWatchRestoredRequestsArrivalReference(t *testing.T) {
	t.Parallel()
	f := newServerStreamFixture(t, handshakeFixtureOptions{})
	wire := f.wire(t, handshakeWireOptions{})
	target := historyWatchMachine(t, f, wire, "failed-request arrival transaction")
	row := target.seed(t, f, restartAction())
	run := fixtureStreamID(t)
	if err := f.state.RegisterPart(PartHooks{StreamAdmitted: func(ctx context.Context, tx *store.Tx, a Admission) error {
		if a.RunID != run {
			return nil
		}
		// Model a single eligible settlement within the admission callback to isolate
		// the publication check from history classification and projection.
		_, err := tx.Exec(ctx, `WITH sampled AS (SELECT clock_timestamp() AS at)
			UPDATE link_commands SET outcome='history_restored', payload=NULL, finished_at=sampled.at,
			failed_request_until=sampled.at+interval '10 minutes'
			FROM sampled WHERE id=$1 AND machine_id=$2`, row.id, a.MachineID)
		return err
	}}); err != nil {
		t.Fatal("The fixture could not install its admission observer.")
	}
	head := f.head(t)
	peer := submitAdmission(t, f, wire, target.id, target.key, run, 11)
	requireAdmissionWelcome(t, peer, 10)
	if !storetest.Scalar[bool](t, f.obs, `SELECT EXISTS (
		SELECT FROM link_commands c JOIN feed f ON f.key=c.machine_id
		WHERE c.id=$1 AND c.outcome='history_restored' AND c.failed_request_until IS NOT NULL
		AND f.topic='machines' AND f.change='saved' AND f.position>$2 AND f.xmin=c.xmin)`, row.id, head) {
		t.Error("The saved Machines arrival reference did not commit with the failed request.")
	}
}

func testWatchRestoredRequestsReset(t *testing.T) {
	t.Parallel()
	f := newServerStreamFixture(t, handshakeFixtureOptions{})
	route := historyWatchRoutes(t, f)
	wire := steadyWire(t, f, streamTestOptions{timeout: 30 * time.Second})
	target := historyWatchMachine(t, f, wire, "failed requests")
	other := historyWatchMachine(t, f, wire, "unrelated requests")
	scan := target.seed(t, f, scanAction())
	secondScan := target.seed(t, f, scanAction())
	restart := target.seed(t, f, restartAction())
	stage := historyStage(t, f.presenceFixture, target.id, target.stream, 13, "interrupted")
	folder := target.seed(t, f, &linkv1.Command{Action: &linkv1.Command_LookAtFolder{
		LookAtFolder: &linkv1.LookAtFolder{OperationId: fixtureStreamID(t), Path: "/fixture"},
	}})
	standing := seedClaimRow(t, f.presenceFixture, target.id, standingAction(), time.Now().Add(time.Minute))
	ordinary := seedSettlementCommand(t, f.presenceFixture, target.id, target.stream, restartAction(), time.Minute)
	outboxFixtureExec(t, f.obs, "UPDATE link_commands SET outcome='failed', finished_at=clock_timestamp(), payload=NULL WHERE id=$1", ordinary.id)
	queued := seedClaimRow(t, f.presenceFixture, target.id, scanAction(), time.Now().Add(time.Minute))
	foreign := other.seed(t, f, restartAction())

	watch := openHistoryWatch(t, route)
	checkHistoryNotices(t, recoverySnapshot(t, watch, target.id), target.id)
	head := f.head(t)
	run := fixtureStreamID(t)
	lost := submitHistoryAdmission(t, f, wire, target.id, target.key, run, 1, 0, 0, nil)
	var replacement string
	storetest.Poll(t, "the reset run's committed stream", func() bool {
		replacement = storetest.Scalar[string](t, f.obs, `SELECT COALESCE((
			SELECT c.stream_id FROM link_connections c JOIN link_machines m USING (machine_id)
			WHERE m.machine_id=$1 AND m.admitted_run_id=$2 AND c.stream_id<>$3
		), '')`, target.id, run, target.stream)
		return replacement != ""
	})
	awaitHeld(t, f.hub, target.id, replacement)
	ref := historyMachineRef(t, f, head, target.id, "saved")
	scanNotice := readHistoryNotice(t, f, scan.id, historyScanKind)
	secondNotice := readHistoryNotice(t, f, secondScan.id, historyScanKind)
	restartNotice := readHistoryNotice(t, f, restart.id, historyRestartKind)
	checkHistoryNotices(t, historyWatchFrame(t, watch, ref).GetSaved(), target.id, restartNotice, secondNotice, scanNotice)
	if !storetest.Scalar[bool](t, f.obs, `SELECT count(*)=3 FROM link_commands
		WHERE id=ANY($1) AND failed_request_until=finished_at+interval '10 minutes'`, []string{scan.id, secondScan.id, restart.id}) {
		t.Error("A displayed command did not use its own database finish time plus ten minutes.")
	}
	if !storetest.Scalar[bool](t, f.obs, `SELECT count(*)=6 FROM link_commands
		WHERE id=ANY($1) AND failed_request_until IS NULL`, []string{stage.id, folder.id, standing.id, ordinary.id, queued.id, foreign.id}) {
		t.Error("A stage, standing notice, folder request, ordinary failure or foreign request obtained a display deadline.")
	}
	requireLinkMigrationConstraint(t, f.obs, "23514", "UPDATE link_commands SET failed_request_until=clock_timestamp()+interval '10 minutes' WHERE id=$1", queued.id)
	requireLinkMigrationConstraint(t, f.obs, "23514", "UPDATE link_commands SET failed_request_until=finished_at WHERE id=$1", scan.id)
	requireLinkMigrationConstraint(t, f.obs, "23514", "UPDATE link_commands SET failed_request_until=finished_at+interval '10 minutes' WHERE id=$1", folder.id)
	_ = lost.CloseResponse()
	_ = lost.CloseRequest()
	retry := target.reset(t, f, wire, run)
	checkHistoryNotices(t, recoverySnapshot(t, openHistoryWatch(t, route), target.id), target.id, restartNotice, secondNotice, scanNotice)
	finishAdmissionPeer(t, retry)
	_ = watch.Close()

	// Force a timestamp tie in the durable ledger and restart the process before reading its order.
	outboxFixtureExec(t, f.obs, "UPDATE link_commands SET finished_at=$2, failed_request_until=$2::timestamptz+interval '10 minutes' WHERE id=$1",
		secondScan.id, scanNotice.at)
	secondNotice.at = scanNotice.at
	restarted := restartAdmissionFixture(t, f)
	checkHistoryNotices(t, recoverySnapshot(t, openHistoryWatch(t, historyWatchRoutes(t, restarted)), target.id),
		target.id, restartNotice, secondNotice, scanNotice)
}

func TestWatchRunnersDismissesRestoredRequestsOnRetryAndRemoval(t *testing.T) {
	t.Parallel()
	t.Run("signed retry and removal", func(t *testing.T) {
		t.Parallel()
		var holdRetry atomic.Bool
		retryInInsert := make(chan int32, 1)
		retryHold, releaseRetry := storetest.Signal(t)
		defer releaseRetry()
		f := newServerStreamFixture(t, handshakeFixtureOptions{configure: func(cfg *pgxpool.Config) {
			cfg.ConnConfig.Tracer = handshakeQueryTrace(func(ctx context.Context, conn *pgx.Conn, query pgx.TraceQueryStartData) context.Context {
				sql := strings.ToLower(strings.TrimSpace(query.SQL))
				if strings.HasPrefix(sql, "insert into link_commands") && holdRetry.CompareAndSwap(true, false) {
					retryInInsert <- int32(conn.PgConn().PID())
					select {
					case <-retryHold:
					case <-ctx.Done():
					}
				}
				return ctx
			})
		}})
		route := historyWatchRoutes(t, f)
		wire := steadyWire(t, f, streamTestOptions{timeout: 30 * time.Second})
		target := historyWatchMachine(t, f, wire, "owner retry")
		other := historyWatchMachine(t, f, wire, "unrelated owner retry")
		scan1, scan2 := target.seed(t, f, scanAction()), target.seed(t, f, scanAction())
		restart := target.seed(t, f, restartAction())
		foreign := other.seed(t, f, scanAction())
		watch := openHistoryWatch(t, route)
		checkHistoryNotices(t, recoverySnapshot(t, watch, target.id), target.id)
		head := f.head(t)
		other.reset(t, f, wire, fixtureStreamID(t))
		foreignNotice := readHistoryNotice(t, f, foreign.id, historyScanKind)
		checkHistoryNotices(t, historyWatchFrame(t, watch, historyMachineRef(t, f, head, other.id, "saved")).GetSaved(), other.id, foreignNotice)
		head = f.head(t)
		peer := target.reset(t, f, wire, fixtureStreamID(t))
		initial := []historyNotice{
			readHistoryNotice(t, f, restart.id, historyRestartKind),
			readHistoryNotice(t, f, scan2.id, historyScanKind),
			readHistoryNotice(t, f, scan1.id, historyScanKind),
		}
		checkHistoryNotices(t, historyWatchFrame(t, watch, historyMachineRef(t, f, head, target.id, "saved")).GetSaved(), target.id, initial...)
		head = f.head(t)
		if err := historyScanRequest(t, route, target.id, fixtureStreamID(t)); err == nil {
			t.Error("The fixture expected the signed scan before fresh reports to be ineligible.")
		}
		f.requireSaved(t, head)
		historyOnline(t, peer, 10)
		outboxFixtureExec(t, f.obs, `CREATE SEQUENCE fixture_retry_refusals;
			CREATE FUNCTION fixture_abort_retry() RETURNS trigger LANGUAGE plpgsql AS $$
			BEGIN
				PERFORM nextval('fixture_retry_refusals');
				RAISE EXCEPTION 'The fixture aborted the retry feed write.';
			END $$;
			CREATE TRIGGER fixture_abort_retry BEFORE INSERT ON feed FOR EACH ROW
			WHEN (NEW.topic='machines' AND NEW.change='saved') EXECUTE FUNCTION fixture_abort_retry()`)
		head = f.head(t)
		before := readAdmissionRows(t, f, target.id)
		key := fixtureStreamID(t)
		if err := historyScanRequest(t, route, target.id, key); err == nil {
			t.Error("The scan succeeded despite the induced rollback.")
		}
		if !storetest.Scalar[bool](t, f.obs, "SELECT is_called FROM fixture_retry_refusals") {
			t.Error("The failed retry never reached the transactional Machines publication.")
		}
		requireAdmissionUnchanged(t, f, target.id, head, before)
		outboxFixtureExec(t, f.obs, "DROP TRIGGER fixture_abort_retry ON feed")

		if err := historyScanRequest(t, route, target.id, key); err != nil {
			t.Fatalf("The signed-in retry failed with code %s.", connect.CodeOf(err))
		}
		checkHistoryNotices(t, historyWatchFrame(t, watch, historyMachineRef(t, f, head, target.id, "saved")).GetSaved(), target.id, initial[0])
		if !storetest.Scalar[bool](t, f.obs, `SELECT count(*)=2 FROM link_commands WHERE id=ANY($1) AND failed_request_until IS NULL`, []string{scan1.id, scan2.id}) ||
			!storetest.Scalar[bool](t, f.obs, `SELECT count(*)=2 FROM link_commands WHERE id=ANY($1) AND failed_request_until>clock_timestamp()`, []string{restart.id, foreign.id}) {
			t.Error("The retry did not clear exactly the earlier same-machine, same-kind failures.")
		}
		recent := historyWatchPeer{target.id, f.current(t, target.id).StreamID, target.key}.seed(t, f, scanAction())
		latest := target.reset(t, f, wire, fixtureStreamID(t))
		head = f.head(t)
		before = readAdmissionRows(t, f, target.id)
		if err := historyScanRequest(t, route, target.id, key); err != nil {
			t.Errorf("A previously successful scan key did not replay. Received code %s.", connect.CodeOf(err))
		}
		requireAdmissionUnchanged(t, f, target.id, head, before)
		if !storetest.Scalar[bool](t, f.obs, "SELECT failed_request_until IS NOT NULL FROM link_commands WHERE id=$1", recent.id) {
			t.Error("A request replay dismissed a later failure.")
		}

		historyOnline(t, latest, 12)
		head = f.head(t)
		retryKey := fixtureStreamID(t)
		holdRetry.Store(true)
		retrying := storetest.Start(t, func() error { return historyScanRequest(t, route, target.id, retryKey) })
		defer releaseRetry()
		blocker := storetest.ReceiveFrom(t, retrying, "the new retry holding the machine lock", retryInInsert)
		removing := storetest.Start(t, func() error {
			req := removalRequest(route, &webv1.RemoveRunnerRequest{Id: target.id})
			_, err := route.clients.RemoveRunner(t.Context(), req)
			return err
		})
		waitIntegrationRemovalOrder(t, f.presenceFixture, blocker)
		if f.head(t) != head || !storetest.Scalar[bool](t, f.obs, "SELECT failed_request_until IS NOT NULL FROM link_commands WHERE id=$1", recent.id) {
			t.Error("Retry or removal exposed a deadline or feed change before the winning write committed.")
		}
		releaseRetry()
		if err := retrying.Wait(t); err != nil {
			t.Fatalf("The locked scan retry failed with code %s.", connect.CodeOf(err))
		}
		if err := removing.Wait(t); err != nil {
			t.Fatalf("The waiting removal failed with code %s.", connect.CodeOf(err))
		}
		retryRef, removeRef := historyMachineRef(t, f, head, target.id, "saved"), historyMachineRef(t, f, head, target.id, "removed")
		if retryRef == 0 || removeRef <= retryRef ||
			!storetest.Scalar[bool](t, f.obs, `SELECT count(*)=2 FROM link_commands c JOIN feed f ON f.key=c.machine_id AND f.xmin=c.xmin
				WHERE c.id=ANY($1) AND c.failed_request_until IS NULL
				AND ((c.id=$2 AND f.position=$3) OR (c.id=$4 AND f.position=$5))`,
				[]string{recent.id, restart.id}, recent.id, retryRef, restart.id, removeRef) {
			t.Error("The competing retry and removal did not commit their own ordered deadline and feed changes.")
		}
		if got := historyWatchFrame(t, watch, historyMachineRef(t, f, head, target.id, "removed")).GetRemovedId(); got != target.id {
			t.Error("The removal did not deliver the machine's removed-key frame.")
		}
		snapshot := openHistoryWatch(t, route)
		checkHistoryNotices(t, recoverySnapshot(t, snapshot, other.id), other.id, foreignNotice)
		if integrationWatchContains(snapshot.Msg(), target.id) ||
			!storetest.Scalar[bool](t, f.obs, "SELECT NOT EXISTS (SELECT FROM link_commands WHERE machine_id=$1 AND failed_request_until IS NOT NULL)", target.id) {
			t.Error("The deleted machine still had a projection or display deadlines.")
		}
	})

	t.Run("delayed watch reads the current list", func(t *testing.T) {
		t.Parallel()
		hold, release := storetest.Signal(t)
		defer release()
		var armed atomic.Bool
		entered := make(chan struct{}, 1)
		f := newServerStreamFixture(t, handshakeFixtureOptions{configure: func(cfg *pgxpool.Config) {
			cfg.ConnConfig.Tracer = handshakeQueryTrace(func(ctx context.Context, _ *pgx.Conn, query pgx.TraceQueryStartData) context.Context {
				if machines.WatchingPresence(ctx) && strings.Contains(query.SQL, "FROM web_sessions WHERE verifier = $1") &&
					armed.CompareAndSwap(true, false) {
					entered <- struct{}{}
					select {
					case <-hold:
					case <-ctx.Done():
					}
				}
				return ctx
			})
		}})
		route := historyWatchRoutes(t, f)
		wire := steadyWire(t, f, streamTestOptions{timeout: 30 * time.Second})
		m := historyWatchMachine(t, f, wire, "lagging failed-request watch")
		m.seed(t, f, scanAction())
		watch := openHistoryWatch(t, route)
		checkHistoryNotices(t, recoverySnapshot(t, watch, m.id), m.id)
		armed.Store(true)
		head := f.head(t)
		peer := m.reset(t, f, wire, fixtureStreamID(t))
		arrival := historyMachineRef(t, f, head, m.id, "saved")
		storetest.Receive(t, "the delayed watch before reading the reset's saved record", entered)
		historyOnline(t, peer, 10)
		head = f.head(t)
		if err := historyScanRequest(t, route, m.id, fixtureStreamID(t)); err != nil {
			t.Fatalf("The scan retry racing the lagging watcher failed with code %s.", connect.CodeOf(err))
		}
		departure := historyMachineRef(t, f, head, m.id, "saved")
		release()
		if arrival == 0 || departure <= arrival {
			t.Fatal("The reset and retry did not commit two ordered references.")
		}
		checkHistoryNotices(t, historyWatchFrame(t, watch, arrival).GetSaved(), m.id)
		checkHistoryNotices(t, historyWatchFrame(t, watch, departure).GetSaved(), m.id)
	})
}

type historyExpiryGate struct {
	id      string
	entered chan struct{}
	release <-chan struct{}
}

type historyExpiryTrace struct {
	page atomic.Pointer[historyExpiryGate]
	lock atomic.Pointer[historyExpiryGate]
}

func (p *historyExpiryTrace) TraceQueryStart(ctx context.Context, _ *pgx.Conn, query pgx.TraceQueryStartData) context.Context {
	sql := strings.Join(strings.Fields(strings.ToLower(query.SQL)), " ")
	var gate *historyExpiryGate
	if !machines.WatchingPresence(ctx) && strings.Contains(sql, "failed_request_until") &&
		strings.Contains(sql, "order by") && strings.Contains(sql, "limit") {
		gate = p.page.Swap(nil)
	}
	if candidate := p.lock.Load(); candidate != nil && strings.Contains(sql, "from machines") &&
		strings.Contains(sql, "for no key update") && strings.Contains(sql, "nowait") &&
		len(query.Args) != 0 && query.Args[0] == candidate.id && p.lock.CompareAndSwap(candidate, nil) {
		gate = candidate
	}
	if gate != nil {
		close(gate.entered)
		select {
		case <-gate.release:
		case <-ctx.Done():
		}
	}
	return ctx
}

func (*historyExpiryTrace) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

func historyExpiryHold(t *testing.T, slot *atomic.Pointer[historyExpiryGate], id string) (<-chan struct{}, func()) {
	t.Helper()
	hold, release := storetest.Signal(t)
	gate := &historyExpiryGate{id: id, entered: make(chan struct{}), release: hold}
	if !slot.CompareAndSwap(nil, gate) {
		t.Fatal("The test tried to arm an already held expiry observation.")
	}
	return gate.entered, release
}

func startHistoryExpiryWorker(t *testing.T, f *handshakeFixture) func() {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		f.svc.Run(ctx, nil)
	}()
	stop := func() {
		cancel()
		storetest.Receive(t, "the Link maintenance workers joining their shutdown", done)
	}
	t.Cleanup(stop)
	return stop
}

func expireHistoryNotices(t *testing.T, f *handshakeFixture, ids ...string) {
	t.Helper()
	expireHistoryNoticesAt(t, f, folderDatabaseNow(t, f), ids...)
}

func expireHistoryNoticesAt(t *testing.T, f *handshakeFixture, cutoff time.Time, ids ...string) {
	t.Helper()
	outboxFixtureExec(t, f.obs, `UPDATE link_commands SET failed_request_until=$2::timestamptz,
		finished_at=$2::timestamptz-(failed_request_until-finished_at)
		WHERE id=ANY($1) AND failed_request_until IS NOT NULL`, ids, cutoff)
}

func historyNoticesCleared(t *testing.T, f *handshakeFixture, id string) bool {
	t.Helper()
	return storetest.Scalar[bool](t, f.obs,
		"SELECT NOT EXISTS (SELECT FROM link_commands WHERE machine_id=$1 AND failed_request_until IS NOT NULL)", id)
}

func TestWatchRunnersExpiresRestoredRequestsWhileIdle(t *testing.T) {
	t.Parallel()
	t.Run("startup, locked page and rollback", func(t *testing.T) {
		t.Parallel()
		probe := new(historyExpiryTrace)
		f := newServerStreamFixture(t, handshakeFixtureOptions{configure: func(cfg *pgxpool.Config) {
			cfg.ConnConfig.Tracer = probe
		}})
		f.svc.streaming.options.Commands = f.state
		f.state.failedRequestLifetime = 30 * time.Second
		route := historyWatchRoutes(t, f)
		wire := steadyWire(t, f, streamTestOptions{timeout: 30 * time.Second})
		newSettlementAudit(t, f.presenceFixture)
		registerRestartSettlement(t, f.presenceFixture, recordRestartSettlement)
		startup := historyWatchMachine(t, f, wire, "already due at startup")
		busy := historyWatchMachine(t, f, wire, "busy expiring machine")
		free := historyWatchMachine(t, f, wire, "other expiring machine")
		startupRow := startup.seed(t, f, restartAction())
		busyRow := busy.seed(t, f, restartAction())
		freeRow := free.seed(t, f, restartAction())
		startup.reset(t, f, wire, fixtureStreamID(t))
		expireHistoryNotices(t, f, startupRow.id)
		watch := openHistoryWatch(t, route)
		checkHistoryNotices(t, recoverySnapshot(t, watch, busy.id), busy.id)

		entered, release := historyExpiryHold(t, &probe.page, "")
		defer release()
		head := f.head(t)
		dueAt := folderDatabaseNow(t, f)
		stop := startHistoryExpiryWorker(t, f)
		storetest.Receive(t, "the real worker's startup due query", entered)

		busy.reset(t, f, wire, fixtureStreamID(t))
		busyNotice := readHistoryNotice(t, f, busyRow.id, historyRestartKind)
		checkHistoryNotices(t, historyWatchFrame(t, watch, historyMachineRef(t, f, head, busy.id, "saved")).GetSaved(), busy.id, busyNotice)
		free.reset(t, f, wire, fixtureStreamID(t))
		freeNotice := readHistoryNotice(t, f, freeRow.id, historyRestartKind)
		checkHistoryNotices(t, historyWatchFrame(t, watch, historyMachineRef(t, f, head, free.id, "saved")).GetSaved(), free.id, freeNotice)
		if !storetest.Scalar[bool](t, f.obs, `SELECT count(*)=2 FROM link_commands WHERE id=ANY($1)
			AND failed_request_until=finished_at+interval '30 seconds'`, []string{busyRow.id, freeRow.id}) {
			t.Error("The real reset did not use the configured display lifetime.")
		}
		// Both rows must already be due relative to the worker's startup cutoff.
		expireHistoryNoticesAt(t, f, dueAt, busyRow.id, freeRow.id)

		// Put a full page of locked machines ahead of the free machine.
		ids := make([]string, commandSweepPageSize+1)
		commandIDs := make([]string, len(ids))
		for i := range ids {
			ids[i], commandIDs[i] = fixtureStreamID(t), fixtureStreamID(t)
		}
		outboxFixtureExec(t, f.obs, `INSERT INTO machines(id,public_key,host_name,approval,state_revision,token_id)
			SELECT id,decode(repeat('01',32),'hex'),'Idle expiry paging fixture','waiting',1,'idle-fixture-'||id
			FROM unnest($1::text[]) AS fixture(id)`, ids)
		outboxFixtureExec(t, f.obs, `INSERT INTO link_commands
			(id,machine_id,action,created_at,expires_at,attempt,sent_stream_id,dispatched,handoff_started,finished_at,outcome,failed_request_until)
			SELECT fixture.command,fixture.machine,c.action,c.created_at,c.expires_at,c.attempt,c.sent_stream_id,c.dispatched,true,
			c.finished_at-interval '1 second','history_restored',c.failed_request_until-interval '1 second'
			FROM link_commands c CROSS JOIN unnest($2::text[],$3::text[]) AS fixture(machine,command) WHERE c.id=$1`, busyRow.id, ids, commandIDs)
		checkHistoryNotices(t, recoverySnapshot(t, openHistoryWatch(t, route), busy.id), busy.id)
		if historyNoticesCleared(t, f, busy.id) {
			t.Error("The after-deadline snapshot depended on published expiry rather than current database time.")
		}

		lock, err := f.obs.Begin(t.Context())
		if err != nil {
			t.Fatal("The fixture could not begin the competing lock.")
		}
		defer lock.Rollback(context.Background())
		storetest.Exec(t, lock, "SELECT id FROM machines WHERE id=ANY($1) FOR NO KEY UPDATE", append(ids, busy.id))
		head = f.head(t)
		release()
		storetest.Poll(t, "idle expiry finding both the startup entry and the free machine ahead of the locked machine", func() bool {
			return historyNoticesCleared(t, f, startup.id) && historyNoticesCleared(t, f, free.id)
		})
		checkHistoryNotices(t, historyWatchFrame(t, watch, historyMachineRef(t, f, head, free.id, "saved")).GetSaved(), free.id)
		if historyNoticesCleared(t, f, busy.id) {
			t.Error("Expiry published the busy machine while its registry row was locked.")
		}

		// Fail the busy batch after its deadline change but before publication.
		storetest.Exec(t, lock, `CREATE TABLE fixture_expiry_fault (machine_id text NOT NULL);
			CREATE SEQUENCE fixture_expiry_attempt;
			CREATE FUNCTION fixture_abort_expiry() RETURNS trigger LANGUAGE plpgsql AS $$
			BEGIN
				IF EXISTS (SELECT FROM fixture_expiry_fault WHERE machine_id=NEW.key) THEN
					PERFORM nextval('fixture_expiry_attempt');
					RAISE EXCEPTION 'The fixture aborted idle expiry publication.';
				END IF;
				RETURN NEW;
			END $$;
			CREATE TRIGGER fixture_abort_expiry BEFORE INSERT ON feed FOR EACH ROW
			WHEN (NEW.topic='machines' AND NEW.change='saved') EXECUTE FUNCTION fixture_abort_expiry()`)
		storetest.Exec(t, lock, "INSERT INTO fixture_expiry_fault VALUES ($1)", busy.id)
		if err := lock.Commit(t.Context()); err != nil {
			t.Fatal("The fixture could not release the competing lock and arm the publication fault.")
		}
		storetest.Poll(t, "the unlocked machine retry reaching the transactional expiry publication", func() bool {
			return storetest.Scalar[bool](t, f.obs, "SELECT is_called FROM fixture_expiry_attempt")
		})
		if historyNoticesCleared(t, f, busy.id) || historyMachineRef(t, f, head, busy.id, "saved") != 0 {
			t.Error("A rolled-back expiry lost its deadline or published the departure.")
		}
		outboxFixtureExec(t, f.obs, "DROP TRIGGER fixture_abort_expiry ON feed")
		storetest.Poll(t, "the next idle pass clearing the previously busy machine", func() bool {
			return historyNoticesCleared(t, f, busy.id)
		})
		checkHistoryNotices(t, historyWatchFrame(t, watch, historyMachineRef(t, f, head, busy.id, "saved")).GetSaved(), busy.id)
		stop()
		for _, row := range []claimFixtureRow{startupRow, freeRow, busyRow} {
			if settlementAuditCount(t, f.presenceFixture, row.id) != 1 {
				t.Error("Idle expiry called the command's settlement hook again.")
			}
		}
		for _, id := range []string{startup.id, free.id, busy.id} {
			if got := storetest.Scalar[int64](t, f.obs, `SELECT count(*) FROM feed
				WHERE topic='machines' AND key=$1 AND change='saved' AND position>$2`, id, head); got != 1 {
				t.Errorf("The scan of due work published %d departures for a machine. Want one.", got)
			}
		}
	})

	t.Run("retry wins after expiry selects a row", func(t *testing.T) {
		t.Parallel()
		probe := new(historyExpiryTrace)
		f := newServerStreamFixture(t, handshakeFixtureOptions{configure: func(cfg *pgxpool.Config) {
			cfg.ConnConfig.Tracer = probe
		}})
		f.svc.streaming.options.Commands = f.state
		route := historyWatchRoutes(t, f)
		wire := steadyWire(t, f, streamTestOptions{timeout: 30 * time.Second})
		target := historyWatchMachine(t, f, wire, "retry racing expiry")
		control := historyWatchMachine(t, f, wire, "same pass control")
		scan := target.seed(t, f, scanAction())
		controlRow := control.seed(t, f, restartAction())
		peer := target.reset(t, f, wire, fixtureStreamID(t))
		control.reset(t, f, wire, fixtureStreamID(t))
		historyOnline(t, peer, 10)
		watch := openHistoryWatch(t, route)
		checkHistoryNotices(t, recoverySnapshot(t, watch, target.id), target.id, readHistoryNotice(t, f, scan.id, historyScanKind))
		dueAt := folderDatabaseNow(t, f)
		expireHistoryNoticesAt(t, f, dueAt.Add(-time.Second), scan.id)
		expireHistoryNoticesAt(t, f, dueAt, controlRow.id)
		entered, release := historyExpiryHold(t, &probe.lock, target.id)
		defer release()
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		// Disconnect cleanup takes the same no-wait lock. Start expiry on its own.
		expiry := storetest.Start(t, func() struct{} {
			f.state.runFailedRequestExpiry(ctx, func() { t.Error("The failed-request expiry pass failed.") })
			return struct{}{}
		})
		storetest.ReceiveFrom(t, expiry, "expiry selecting the due scan before its no-wait lock", entered)
		head := f.head(t)
		if err := historyScanRequest(t, route, target.id, fixtureStreamID(t)); err != nil {
			t.Fatalf("The signed retry did not win the race. Received code %s.", connect.CodeOf(err))
		}
		// The cleared scan, new retry and saved reference must share a write.
		departure := storetest.Scalar[int64](t, f.obs, `SELECT COALESCE(min(f.position),0)
			FROM link_commands failed JOIN link_commands retry
				ON retry.machine_id=failed.machine_id AND retry.action=failed.action AND retry.seq>failed.seq AND retry.xmin=failed.xmin
			JOIN feed f ON f.key=retry.machine_id AND f.xmin=retry.xmin
			WHERE failed.id=$1 AND failed.failed_request_until IS NULL
				AND f.topic='machines' AND f.scope='' AND f.change='saved' AND f.position>$2`, scan.id, head)
		checkHistoryNotices(t, historyWatchFrame(t, watch, departure).GetSaved(), target.id)
		release()
		storetest.Poll(t, "the expiry worker moving past the retried row to the later control", func() bool {
			return historyNoticesCleared(t, f, control.id)
		})
		cancel()
		expiry.Wait(t)
		if historyMachineRef(t, f, departure, target.id, "saved") != 0 {
			t.Error("The expiry worker republished a departure after the retry had already cleared it.")
		}
	})

	t.Run("one pass clears both request kinds", func(t *testing.T) {
		t.Parallel()
		f := newServerStreamFixture(t, handshakeFixtureOptions{})
		wire := steadyWire(t, f, streamTestOptions{timeout: 30 * time.Second})
		target := historyWatchMachine(t, f, wire, "two due requests")
		scan := target.seed(t, f, scanAction())
		restart := target.seed(t, f, restartAction())
		target.reset(t, f, wire, fixtureStreamID(t))
		dueAt := folderDatabaseNow(t, f)
		ids := []string{scan.id, restart.id}
		expireHistoryNoticesAt(t, f, dueAt, ids...)
		if got := storetest.Scalar[int64](t, f.obs, `SELECT count(*) FROM link_commands
			WHERE id=ANY($1) AND failed_request_until=$2`, ids, dueAt); got != 2 {
			t.Fatalf("The fixture made %d requests due for the same machine. Want two.", got)
		}
		head := f.head(t)
		if err := f.state.expireFailedRequests(t.Context()); err != nil {
			t.Fatal("The single failed-request expiry pass failed.")
		}
		if got := storetest.Scalar[int64](t, f.obs, `SELECT count(*) FROM link_commands
			WHERE id=ANY($1) AND failed_request_until IS NULL`, ids); got != 2 {
			t.Error("One expiry pass left a due request on the machine.")
		}
		if got := storetest.Scalar[int64](t, f.obs, `SELECT count(*) FROM feed
			WHERE topic='machines' AND scope='' AND key=$1 AND change='saved' AND position>$2`, target.id, head); got != 1 {
			t.Errorf("One expiry pass published %d departures for the same machine. Want one.", got)
		}
	})
}
