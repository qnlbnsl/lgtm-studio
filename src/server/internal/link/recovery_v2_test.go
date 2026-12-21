package link

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/api"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
)

type recoveryCommitConn struct {
	*admissionReplyConn
	dropWrite atomic.Bool
}

func (c *recoveryCommitConn) Write(p []byte) (int, error) {
	if c.dropWrite.CompareAndSwap(true, false) {
		_ = c.Conn.Close()
		c.arrived <- struct{}{}
		<-c.release
		return 0, io.ErrClosedPipe
	}
	return c.Conn.Write(p)
}

func recoveryHeartbeat(t *testing.T, peer *openClientStream) {
	t.Helper()
	sendHandshake(t, peer, heartbeatFrame(nil, nil))
	requireHeartbeatAck(t, peer)
}

type recoveryMachinesClient struct {
	client lgtmv1connect.ClientServiceClient
	server *httptest.Server
	cookie string
}

func newRecoveryMachinesClient(t *testing.T, f *handshakeFixture) recoveryMachinesClient {
	t.Helper()
	if err := f.s.Migrate(t.Context(), auth.Migrations(), machines.Migrations(), Migrations()); err != nil {
		t.Fatal("The fixture could not apply the session migration.")
	}
	password, err := auth.NewPassword("recovery fixture password")
	if err != nil {
		t.Fatal("The fixture could not initialize the owner password.")
	}
	sessions := auth.NewSessions(f.s, password)
	token, err := sessions.Issue(t.Context())
	if err != nil {
		t.Fatal("The fixture could not issue an owner session.")
	}
	origins, err := auth.NewOriginPolicy("http://127.0.0.1:8787", nil)
	if err != nil {
		t.Fatal("The fixture could not initialize the origin policy.")
	}
	service := machines.NewService(f.s, sessions, f.r, f.tokens).WithLink(f.state)
	server := httptest.NewServer(api.NewHandler(api.Options{Origins: origins, Sessions: sessions, Clients: service}))
	t.Cleanup(server.Close)
	return recoveryMachinesClient{
		client: lgtmv1connect.NewClientServiceClient(server.Client(), server.URL),
		server: server,
		cookie: (&http.Cookie{Name: auth.CookieName, Value: token}).String(),
	}
}

func (w recoveryMachinesClient) watch(t *testing.T) *connect.ServerStreamForClient[webv1.WatchClientsResponse] {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), storetest.ObservationTimeout)
	t.Cleanup(cancel)
	req := connect.NewRequest(&webv1.WatchClientsRequest{})
	req.Header().Set("Cookie", w.cookie)
	watch, err := w.client.WatchClients(ctx, req)
	if err != nil {
		t.Fatalf("The authenticated Machines watch failed with code %v.", connect.CodeOf(err))
	}
	t.Cleanup(func() { _ = watch.Close() })
	return watch
}

func closeRecoveryWatch(t *testing.T, watch *connect.ServerStreamForClient[webv1.WatchClientsResponse]) {
	t.Helper()
	if err := watch.Close(); err != nil {
		t.Fatal("The fixture could not close the authenticated Machines watch.")
	}
}

func recoverySnapshot(t *testing.T, watch *connect.ServerStreamForClient[webv1.WatchClientsResponse], id string) *webv1.Client {
	t.Helper()
	if !watch.Receive() {
		t.Fatalf("The Machines watch did not publish a snapshot. The code was %v.", connect.CodeOf(watch.Err()))
	}
	return recoverySnapshotClient(t, watch.Msg(), id)
}

func recoverySnapshotClient(t *testing.T, snapshot *webv1.WatchClientsResponse, id string) *webv1.Client {
	t.Helper()
	for _, row := range snapshot.GetAll().GetClients() {
		if row.GetId() == id {
			return row
		}
	}
	t.Fatal("The Machines snapshot did not contain the expected machine.")
	return nil
}

func TestAdmissionHistoryCommitReplyLost(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"rollback", "confirmed before Welcome", "reset reply lost", "raise reply lost"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			cut := make(chan struct{}, 1)
			hold, release := storetest.Signal(t)
			defer release()
			logger, logs := historyLogger()
			var faultNextProof, faultNextCommit, holdAdmission atomic.Bool
			f := newServerStreamFixture(t, handshakeFixtureOptions{
				logger: logger,
				seams: Seams{
					AfterProof: func(context.Context, string) {
						if faultNextProof.CompareAndSwap(true, false) {
							faultNextCommit.Store(true)
						}
					},
					AfterAdmission: func(ctx context.Context, _ string) {
						if holdAdmission.CompareAndSwap(true, false) {
							cut <- struct{}{}
							select {
							case <-hold:
							case <-ctx.Done():
							}
						}
					},
				},
				configure: func(cfg *pgxpool.Config) {
					dial := cfg.ConnConfig.DialFunc
					cfg.ConnConfig.DialFunc = func(ctx context.Context, network, address string) (net.Conn, error) {
						conn, err := dial(ctx, network, address)
						if err != nil {
							return nil, err
						}
						return &recoveryCommitConn{admissionReplyConn: &admissionReplyConn{Conn: conn, arrived: cut, release: hold}}, nil
					}
					cfg.ConnConfig.Tracer = handshakeQueryTrace(func(ctx context.Context, conn *pgx.Conn, d pgx.TraceQueryStartData) context.Context {
						if strings.EqualFold(strings.TrimSpace(d.SQL), "commit") && faultNextCommit.CompareAndSwap(true, false) {
							conn.PgConn().Conn().(*recoveryCommitConn).armed.Store(true)
						}
						return ctx
					})
				},
			})
			m, key := f.register(t, "history commit incumbent")
			f.approve(t, m.ID)
			seedAdmissionMark(t, f, m.ID, 10)
			newSettlementAudit(t, f.presenceFixture)
			registerRestartSettlement(t, f.presenceFixture, recordRestartSettlement)
			run := fixtureStreamID(t)
			if mode == "rollback" {
				if err := f.state.RegisterPart(PartHooks{StreamAdmitted: func(ctx context.Context, tx *store.Tx, a Admission) error {
					if a.RunID != run {
						return nil
					}
					var count int64
					if err := tx.QueryRow(ctx, "SELECT count(*) FROM fixture_settlements WHERE outcome='history_restored'").Scan(&count); err != nil {
						return err
					}
					if count != 1 {
						t.Error("The rollback callback did not see the reset's settlement in its own write.")
					}
					cut <- struct{}{}
					select {
					case <-hold:
					case <-ctx.Done():
					}
					return errors.New("The fixture aborted the history write before commit.")
				}}); err != nil {
					t.Fatal("The fixture could not install its rollback callback.")
				}
			}
			client := f.wire(t, handshakeWireOptions{})
			incumbent := submitAdmission(t, f, client, m.ID, key, fixtureStreamID(t), 11)
			requireAdmissionWelcome(t, incumbent, 10)
			awaitAdmissionPublication(t, f, m.ID)
			current := f.current(t, m.ID)
			row := historyMarked(t, f.presenceFixture, seedSettlementCommand(t, f.presenceFixture, m.ID, current.StreamID, restartAction(), time.Minute))
			first, acknowledged, last, mark := uint64(1), uint64(0), uint64(0), uint64(10)
			wantOutcome, diagnostic := "history_restored", "link_history_restored"
			if mode == "raise reply lost" {
				first, acknowledged, last, mark = 14, 13, 15, 13
				wantOutcome, diagnostic = "done", "link_history_mark_raised"
				seedJoinedStage(t, f.presenceFixture, row.id, "done", 13)
			}
			head, before := f.head(t), readAdmissionRows(t, f, m.ID)
			if mode == "confirmed before Welcome" {
				holdAdmission.Store(true)
			} else if mode != "rollback" {
				faultNextProof.Store(true)
			}
			candidate := submitHistoryAdmission(t, f, client, m.ID, key, run, first, acknowledged, last, nil)
			reply := make(chan openReceiveResult, 1)
			go func() { reply <- receiveOpenFrame(candidate) }()
			select {
			case <-cut:
			case <-reply:
				t.Fatal("The history admission ended before the intended transaction boundary.")
			case <-time.After(storetest.ObservationTimeout):
				t.Fatal("The admission did not reach its commit fault or pre-Welcome hold.")
			}
			if mode == "rollback" {
				requireAdmissionUnchanged(t, f, m.ID, head, before)
			} else {
				if eventMark(t, f.presenceFixture, m.ID) != mark || f.current(t, m.ID).Generation != current.Generation+1 {
					t.Error("The marked transaction did not commit the candidate and reconciled mark together.")
				}
				f.requireSaved(t, head, m.ID)
				requireSettlementTerminal(t, f.presenceFixture, row.id, wantOutcome)
				var watermark *int64
				if mode == "raise reply lost" {
					value := int64(mark)
					watermark = &value
				}
				requireSettlementAudit(t, f.presenceFixture, row.id, SettlementOutcome(wantOutcome), watermark, int64(mark))
			}
			if got := historyLogCount(logs, diagnostic, m.ID); (mode == "confirmed before Welcome" && got != 1) ||
				(mode != "confirmed before Welcome" && got != 0) {
				t.Error("Reconciliation logging did not follow the confirmed-commit boundary.")
			}
			release()
			response := storetest.Receive(t, "the candidate response after releasing the fault", reply)
			if mode == "confirmed before Welcome" {
				if response.err != nil || response.frame.GetWelcome() == nil || response.frame.GetWelcome().GetLastEventNumber() != mark {
					t.Error("The confirmed admission did not send its saved mark after the hold.")
				}
				return
			}
			checkOpenEnd(t, response.frame, response.err, connect.CodeUnavailable, openDatabase, "")
			if mode == "rollback" {
				requireAdmissionUnchanged(t, f, m.ID, head, before)
				recoveryHeartbeat(t, incumbent)
				if settlementAuditCount(t, f.presenceFixture, row.id) != 0 {
					t.Error("Rollback left a settlement callback behind.")
				}
				return
			}
			retry := submitHistoryAdmission(t, f, client, m.ID, key, run, first, acknowledged, last, nil)
			requireAdmissionWelcome(t, retry, mark)
			if settlementAuditCount(t, f.presenceFixture, row.id) != 1 ||
				(mode == "raise reply lost" && historyLogCount(logs, diagnostic, m.ID) != 0) {
				t.Error("Redial repeated a committed settlement or retroactively logged the unconfirmed raise.")
			}
		})
	}
}

func TestResetWaitsForFirstClientFrame(t *testing.T) {
	t.Parallel()
	logger, logs := historyLogger()
	f := newServerStreamFixture(t, handshakeFixtureOptions{logger: logger})
	f.svc.streaming.options.Commands = f.state
	m, key := f.register(t, "lost reset Welcome")
	f.approve(t, m.ID)
	seedAdmissionMark(t, f, m.ID, 10)
	old := submitAdmission(t, f, f.wire(t, handshakeWireOptions{}), m.ID, key, fixtureStreamID(t), 11)
	requireAdmissionWelcome(t, old, 10)
	awaitAdmissionPublication(t, f, m.ID)
	oldStream := f.current(t, m.ID).StreamID
	failed := historyMarked(t, f.presenceFixture, seedSettlementCommand(t, f.presenceFixture, m.ID, oldStream, restartAction(), time.Minute))
	queued := seedClaimRow(t, f.presenceFixture, m.ID, restartAction(), time.Now().Add(time.Minute))
	standing := seedClaimRow(t, f.presenceFixture, m.ID, standingAction(), time.Now().Add(time.Minute))

	probe := newCommandWireProbe()
	wire := steadyWire(t, f, streamTestOptions{
		clientOptions: []connect.ClientOption{connect.WithAcceptCompression("gzip", nil, nil)},
		wrap: func(next http.Handler) http.Handler {
			return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				defer close(probe.closed)
				next.ServeHTTP(&commandProbeWriter{ResponseWriter: w, probe: probe}, r)
			})
		},
	})
	run := fixtureStreamID(t)
	// Withhold the Welcome from the scripted client by leaving it unread while the wrapped
	// transport observes the writer's next turn. The client deliberately sends no frame.
	lost := submitHistoryAdmission(t, f, wire, m.ID, key, run, 1, 0, 0, nil)
	flush := watchCommandFlush(t, probe)
	standing.requireFrame(t, flush.frame, 1)
	if err := storetest.Receive(t, "SetState reaching the transport without a client frame", flush.done); err != nil {
		t.Fatal("The standing notice could not pass the reset gate.")
	}
	if historyLogCount(logs, "link_stream_opened", m.ID) != 2 {
		t.Error("The writer ran before the successful Welcome send.")
	}
	requireClaimStored(t, f.presenceFixture, queued.id, "", 1)
	requireHandoff(t, f.presenceFixture, queued.id, false, false)
	finish := requireSettlementTerminal(t, f.presenceFixture, failed.id, "history_restored")
	_ = lost.CloseResponse()
	_ = lost.CloseRequest()
	storetest.Receive(t, "the lost-Welcome stream ending", probe.closed)
	select {
	case <-probe.flushing:
		t.Error("The discarded stream sent another command frame without a client frame.")
	default:
	}
	requireHandoff(t, f.presenceFixture, queued.id, false, false)

	retry := submitHistoryAdmission(t, f, steadyWire(t, f, streamTestOptions{}), m.ID, key, run, 1, 0, 0, nil)
	requireAdmissionWelcome(t, retry, 10)
	readJoinedCommand(t, retry, standing, 2)
	requireClaimStored(t, f.presenceFixture, queued.id, "", 1)
	recoveryHeartbeat(t, retry)
	requireRunGateRestart(t, retry, queued, 1)
	if got := requireSettlementTerminal(t, f.presenceFixture, failed.id, "history_restored"); !got.Equal(finish) {
		t.Error("Redial recorded a second failure for the same command.")
	}
}
