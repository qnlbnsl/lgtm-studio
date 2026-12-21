package link

import (
	"bytes"
	"context"
	"errors"
	"net"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1/linkv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
)

func requireHandoffColumn(t *testing.T, f *presenceFixture) {
	t.Helper()
	if !storetest.Scalar[bool](t, f.obs, "SELECT to_jsonb(c) ? 'handoff_started' FROM link_commands c LIMIT 1") {
		t.Fatal("The command ledger lacks the durable handoff marker.")
	}
}

func requireHandoff(t *testing.T, f *presenceFixture, id string, marked, dispatched bool) {
	t.Helper()
	if !storetest.Scalar[bool](t, f.obs, `SELECT handoff_started = $2 AND dispatched = $3
		AND outcome IS NULL FROM link_commands WHERE id = $1`, id, marked, dispatched) {
		t.Errorf("The pending command did not have handoff_started=%t and dispatched=%t.", marked, dispatched)
	}
}

func TestCommandHandoffSurvivesReassignment(t *testing.T) {
	t.Parallel()
	t.Run("ClaimOnly", func(t *testing.T) {
		t.Parallel()
		f := newPresenceFixture(t, nil)
		m := f.machine(t, bytes.Repeat([]byte{1}, 32), "claim without handoff")
		f.approve(t, m.ID)
		first := f.admit(t, m.ID, 1)
		row := seedClaimRow(t, f, m.ID, restartAction(), time.Now().Add(time.Hour))
		requireHandoffColumn(t, f)
		row.requireFrame(t, claimAt(t, f, m.ID, first.ID, new(commandCursor)), 1)
		requireHandoff(t, f, row.id, false, false)
	})
	t.Run("StickyAcrossReplacement", testStickyHandoffAcrossReplacement)
}

func testStickyHandoffAcrossReplacement(t *testing.T) {
	t.Parallel()
	first, second := newCommandWireProbe(), newCommandWireProbe()
	firstClaims, secondClaims := make(chan *linkv1.Command, 1), make(chan *linkv1.Command, 1)
	f := newServerStreamFixture(t, handshakeFixtureOptions{})
	m, key := f.register(t, "sticky handoff")
	f.approve(t, m.ID)
	restart := seedClaimRow(t, f.presenceFixture, m.ID, restartAction(), time.Now().Add(time.Hour))
	scan := seedClaimRow(t, f.presenceFixture, m.ID, scanAction(), time.Now().Add(time.Hour))
	requireHandoffColumn(t, f.presenceFixture)
	requireHandoff(t, f.presenceFixture, restart.id, false, false)
	first.afterClaim = func(ctx context.Context, command *linkv1.Command) error {
		if command.GetId() == restart.id {
			return nil
		}
		firstClaims <- command
		<-ctx.Done()
		return context.Cause(ctx)
	}
	second.afterClaim = func(ctx context.Context, command *linkv1.Command) error {
		secondClaims <- command
		<-ctx.Done()
		return context.Cause(ctx)
	}
	server := commandListener(t, f, map[string]*commandWireProbe{"incumbent": first, "replacement": second})
	wire := linkv1connect.NewLinkServiceClient(handshakeHTTPClient(t), server.URL, connect.WithAcceptCompression("gzip", nil, nil))
	incumbent := openCommandStream(t, f, wire, m, key, "incumbent")
	readJoinedCommand(t, incumbent, restart, 1)
	firstStream := f.current(t, m.ID).StreamID
	scan.requireFrame(t, storetest.Receive(t, "the different-kind claim after the first send committed", firstClaims), 1)
	requireDispatch(t, f.presenceFixture, scan, firstStream, 1, false)
	requireHandoff(t, f.presenceFixture, scan.id, false, false)
	requireHandoff(t, f.presenceFixture, restart.id, true, true)

	openCommandStream(t, f, wire, m, key, "replacement")
	restart.requireFrame(t, storetest.Receive(t, "the replacement claiming the first command", secondClaims), 2)
	secondStream := f.current(t, m.ID).StreamID
	requireDispatch(t, f.presenceFixture, restart, secondStream, 2, false)
	requireHandoff(t, f.presenceFixture, restart.id, true, false)
}

type historySendFaultKey struct{}

type historySendProbe struct {
	commits int
}

func TestCommandHandoffSurvivesDispatchFailure(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"marker rollback", "marker reply lost", "replacement after marker", "dispatch rollback"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			success, continueSend := storetest.Signal(t)
			atCommit := make(chan struct{}, 1)
			atReplacement := make(chan struct{}, 1)
			frame := make(chan struct{}, 1)
			f := newPresenceFixture(t, func(cfg *pgxpool.Config) {
				dial := cfg.ConnConfig.DialFunc
				cfg.ConnConfig.DialFunc = func(ctx context.Context, network, address string) (net.Conn, error) {
					conn, err := dial(ctx, network, address)
					if err != nil {
						return nil, err
					}
					return &recoveryCommitConn{admissionReplyConn: &admissionReplyConn{Conn: conn, arrived: atCommit, release: success}}, nil
				}
				cfg.ConnConfig.Tracer = streamReviewQueryTrace{
					handshakeQueryTrace: func(ctx context.Context, conn *pgx.Conn, data pgx.TraceQueryStartData) context.Context {
						probe, _ := ctx.Value(historySendFaultKey{}).(*historySendProbe)
						if probe == nil || !strings.EqualFold(strings.TrimSpace(data.SQL), "commit") {
							return ctx
						}
						probe.commits++
						pipe := conn.PgConn().Conn().(*recoveryCommitConn)
						switch {
						case mode == "marker rollback" && probe.commits == 1, mode == "dispatch rollback" && probe.commits == 2:
							pipe.dropWrite.Store(true)
						case mode == "marker reply lost" && probe.commits == 1:
							pipe.armed.Store(true)
						}
						return ctx
					},
					end: func(ctx context.Context, data pgx.TraceQueryEndData) {
						probe, _ := ctx.Value(historySendFaultKey{}).(*historySendProbe)
						if mode == "replacement after marker" && probe != nil && probe.commits == 1 && data.Err == nil && len(frame) == 0 {
							select {
							case atReplacement <- struct{}{}:
								<-success
							default:
							}
						}
					},
				}
			})
			m := f.machine(t, bytes.Repeat([]byte{2}, 32), "handoff fault")
			f.approve(t, m.ID)
			current := f.admit(t, m.ID, 1)
			row := seedClaimRow(t, f, m.ID, restartAction(), time.Now().Add(time.Hour))
			requireHandoffColumn(t, f)
			command := claimAt(t, f, m.ID, current.ID, new(commandCursor))
			probe := new(historySendProbe)
			ctx := context.WithValue(t.Context(), historySendFaultKey{}, probe)
			task := storetest.Start(t, func() error {
				_, err := f.state.sendClaimed(ctx, m.ID, current.ID, command, func(context.Context) error {
					frame <- struct{}{}
					return nil
				})
				return err
			})
			defer continueSend()
			switch mode {
			case "replacement after marker":
				storetest.ReceiveFrom(t, task, "the committed handoff before the send fence", atReplacement)
				requireHandoff(t, f, row.id, true, false)
				f.admit(t, m.ID, 2)
			case "marker rollback", "marker reply lost", "dispatch rollback":
				storetest.ReceiveFrom(t, task, "the interrupted command commit", atCommit)
				requireHandoff(t, f, row.id, mode != "marker rollback", false)
			}
			continueSend()
			err := task.Wait(t)
			if err == nil || (mode == "replacement after marker" && !errors.Is(err, ErrNotCurrent)) {
				t.Error("The send did not report the expected failure.")
			}
			if sent := len(frame) == 1; sent != (mode == "dispatch rollback") {
				t.Error("Transport observed a frame in the wrong fault window.")
			}
			requireMachineWritable(t, f, m.ID)
			requireHandoff(t, f, row.id, mode != "marker rollback", false)
			want := error(nil)
			if mode == "replacement after marker" {
				want = ErrNotCurrent
			}
			requireResultError(t, f, m.ID, current.ID, commandResult(row.id, 1, linkv1.CommandOutcome_COMMAND_OUTCOME_DONE), want)
			requirePendingResult(t, f, row.id)
		})
	}
	t.Run("shared budget and permit", testHistorySharedSendBudget)
}

func testHistorySharedSendBudget(t *testing.T) {
	t.Parallel()
	probe := newCommandWireProbe()
	var armed atomic.Bool
	var commits atomic.Int32
	deadlines := make(chan time.Time, 2)
	holdMarker, releaseMarker := storetest.Signal(t)
	defer releaseMarker()
	probe.afterClaim = func(context.Context, *linkv1.Command) error {
		armed.Store(true)
		return nil
	}
	f := newServerStreamFixture(t, handshakeFixtureOptions{configure: func(cfg *pgxpool.Config) {
		cfg.ConnConfig.Tracer = handshakeQueryTrace(func(ctx context.Context, _ *pgx.Conn, query pgx.TraceQueryStartData) context.Context {
			if ctx.Value(testCommandWireKey{}) != probe || !armed.Load() ||
				!strings.EqualFold(strings.TrimSpace(query.SQL), "commit") {
				return ctx
			}
			deadline, _ := ctx.Deadline()
			switch commits.Add(1) {
			case 1:
				deadlines <- deadline
				select {
				case <-holdMarker:
				case <-ctx.Done():
				}
			case 2:
				deadlines <- deadline
				<-ctx.Done()
			}
			return ctx
		})
	}})
	m, key := f.register(t, "shared history send budget")
	f.approve(t, m.ID)
	row := queueSendRestart(t, f.presenceFixture, m.ID, 0)
	requireHandoffColumn(t, f.presenceFixture)
	server := commandListener(t, f, map[string]*commandWireProbe{"budget": probe})
	wire := linkv1connect.NewLinkServiceClient(handshakeHTTPClient(t), server.URL, connect.WithAcceptCompression("gzip", nil, nil))
	peer := openCommandStream(t, f, wire, m, key, "budget")
	markerDeadline := storetest.Receive(t, "the marker write reaching its held commit", deadlines)
	if len(probe.flushing) != 0 {
		t.Error("Transport started while the first marker commit was still held.")
	}
	requireHandoff(t, f.presenceFixture, row.id, false, false)
	releaseMarker()
	readJoinedCommand(t, peer, row, 1)
	dispatchDeadline := storetest.Receive(t, "the dispatch write reaching its held commit", deadlines)
	if markerDeadline.IsZero() || !markerDeadline.Equal(dispatchDeadline) {
		t.Error("The marker and dispatch writes did not share the command deadline.")
	}
	requireOpenEnd(t, peer, connect.CodeUnavailable, openDatabase, "")
	storetest.Receive(t, "the writer closing after the shared budget expired", probe.closed)
	if used, waiting := runGateSlots(f.svc, m.ID); used != 0 || waiting {
		t.Error("The budget failure retained the command writer's permit.")
	}
	requireHandoff(t, f.presenceFixture, row.id, true, false)
	requireMachineWritable(t, f.presenceFixture, m.ID)
}

func TestHistoryRestoredCommandSchema(t *testing.T) {
	t.Parallel()
	f := newPresenceFixture(t, nil)
	m := f.machine(t, bytes.Repeat([]byte{3}, 32), "history outcome constraints")
	f.approve(t, m.ID)
	stream := f.admit(t, m.ID, 1)
	ordinary := seedClaimRow(t, f, m.ID, restartAction(), time.Now().Add(time.Hour))
	claimed := seedClaimRow(t, f, m.ID, scanAction(), time.Now().Add(time.Hour))
	standing := seedClaimRow(t, f, m.ID, standingAction(), time.Now().Add(time.Hour))
	requireHandoffColumn(t, f)
	outboxFixtureExec(t, f.obs, `UPDATE link_commands SET sent_stream_id=$3,
		handoff_started = id = $1 WHERE id IN ($1, $2)`, ordinary.id, claimed.id, stream.ID)
	terminal := `UPDATE link_commands SET outcome='history_restored', finished_at=clock_timestamp(), payload=NULL WHERE id=$1`
	requireLinkMigrationConstraint(t, f.obs, "23514", terminal, claimed.id)
	outboxFixtureExec(t, f.obs, `UPDATE link_commands SET handoff_started=true, sent_stream_id=$2, dispatched=true WHERE id=$1`, standing.id, stream.ID)
	requireLinkMigrationConstraint(t, f.obs, "23514", terminal, standing.id)
	requireLinkMigrationConstraint(t, f.obs, "23514", `UPDATE link_commands
		SET staged_outcome='history_restored', staged_event_number=1, dispatched=true WHERE id=$1`, ordinary.id)
	requireLinkMigrationConstraint(t, f.obs, "23514", `UPDATE link_commands SET outcome='history_restored',
		finished_at=clock_timestamp(), payload=NULL, dispatched=true, staged_outcome='done', staged_event_number=1 WHERE id=$1`, ordinary.id)
	requireLinkMigrationConstraint(t, f.obs, "23514", `UPDATE link_commands
		SET outcome='done', finished_at=clock_timestamp(), payload=NULL WHERE id=$1`, ordinary.id)
	outboxFixtureExec(t, f.obs, terminal, ordinary.id)
	requireSettlementTerminal(t, f, ordinary.id, "history_restored")
}
