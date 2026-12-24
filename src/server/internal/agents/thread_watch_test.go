package agents

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/api"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
)

func TestAgentThreadSnapshot(t *testing.T) {
	t.Parallel()
	t.Run("synthetic empty sender", func(t *testing.T) {
		t.Parallel()
		// Stored leads have positive revisions and always open with a user item.
		frame := threadSnapshotResponse(19, nil, 0, false)
		requireThreadSnapshot(t, frame, 19, 0, false, 0, 0)
	})

	t.Run("populated and refusals", func(t *testing.T) {
		t.Parallel()
		f := newThreadOutputFixture(t)
		watch := serveThreadWatch(t, f.leadRecordsFixture, nil, nil)
		stream := watch.open(t, f.agentID, watch.credential)
		list := requireThreadSnapshot(t, nextThreadFrame(t, stream), uint64(recordsFeedHead(t, f.observer)), 1, false, 1, 1)
		item := list.GetItems()[0]
		if item.GetTurn() != 1 || item.GetThreadRevision() != 1 || item.GetText() != initialRecordsGoal ||
			item.GetKind() != webv1.ThreadItemKind_THREAD_ITEM_KIND_USER || !item.GetBeganAt().IsValid() {
			t.Fatal("The snapshot must carry the exact saved goal, kind, turn, revision and beginning time.")
		}
		_ = stream.Close()

		unknown := recordsID(t)
		requireThreadWatchError(t, watch.open(t, "bad identifier", watch.credential),
			connect.CodeInvalidArgument, "The identifier, turn, or agent choice is invalid.")
		requireThreadWatchError(t, watch.open(t, unknown, watch.credential),
			connect.CodeNotFound, "The agent was not found.")
		for _, id := range []string{"bad identifier", unknown, f.agentID} {
			requireThreadWatchError(t, watch.open(t, id, ""), connect.CodeUnauthenticated, "Sign in to continue.")
		}
		requireRecordsWrite(t, watch.sessions.Revoke(t.Context(), watch.verifier), "The watch session could not be revoked.")
		requireThreadWatchError(t, watch.open(t, "bad identifier", watch.credential),
			connect.CodeUnauthenticated, "Sign in to continue.")

		err := watch.service.WatchThread(t.Context(), connect.NewRequest(&webv1.WatchThreadRequest{AgentId: "bad identifier"}), nil)
		requireThreadRPCError(t, err, connect.CodeUnauthenticated, "Sign in to continue.")
	})

	t.Run("item limit", func(t *testing.T) {
		t.Parallel()
		f := newThreadOutputFixture(t)
		seedThreadWatchWindow(t, f, 499, "x", initialRecordsGoal, "", false)
		watch := serveThreadWatch(t, f.leadRecordsFixture, nil, nil)
		stream := watch.open(t, f.agentID, watch.credential)
		requireThreadSnapshot(t, nextThreadFrame(t, stream), uint64(recordsFeedHead(t, f.observer)), 500, false, 1, 500)
		_ = stream.Close()

		seedThreadWatchSave(t, f, f.agentID, 501, 501, "one beyond the item limit", false)
		stream = watch.open(t, f.agentID, watch.credential)
		requireThreadSnapshot(t, nextThreadFrame(t, stream), uint64(recordsFeedHead(t, f.observer)), 501, true, 2, 501)
	})

	for _, excess := range []bool{false, true} {
		name := "exact byte limit"
		if excess {
			name = "excess byte drops the older suffix"
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newThreadOutputFixture(t)
			full := strings.Repeat("é", 16384)
			tail := strings.Repeat("x", 32768-512-1024)
			goal, fullItems := full, 62
			first, last, expectedBytes := uint64(1), uint64(67), 2097152
			if excess {
				// The tiny goal could fit if the reader incorrectly skipped the intervening large item.
				goal, fullItems = "g", 63
				tail += "x"
				first, last, expectedBytes = 3, 68, 2097152-32768+1
			}
			seedThreadWatchWindow(t, f, fullItems, full, goal, tail, true)
			watch := serveThreadWatch(t, f.leadRecordsFixture, nil, nil)
			stream := watch.open(t, f.agentID, watch.credential)
			list := requireThreadSnapshot(t, nextThreadFrame(t, stream), uint64(recordsFeedHead(t, f.observer)), last, excess, first, last)
			var bytes int
			for _, item := range list.GetItems() {
				bytes += len(item.GetText()) + len(item.GetTool().GetTitle()) + len(item.GetNote().GetSubject())
			}
			items := list.GetItems()
			tool, note, fixed := items[len(items)-3], items[len(items)-2], items[len(items)-1]
			if bytes != expectedBytes || tool.GetKind() != webv1.ThreadItemKind_THREAD_ITEM_KIND_TOOLS ||
				tool.GetTool().GetTitle() != strings.Repeat("é", 256) ||
				tool.GetTool().GetStatus() != webv1.ToolStatus_TOOL_STATUS_COMPLETED ||
				note.GetKind() != webv1.ThreadItemKind_THREAD_ITEM_KIND_NOTE ||
				note.GetNote().GetKind() != webv1.ThreadNoteKind_THREAD_NOTE_KIND_PERMISSION_REFUSED ||
				note.GetNote().GetSubject() != strings.Repeat("é", 512) ||
				fixed.GetNote().GetKind() != webv1.ThreadNoteKind_THREAD_NOTE_KIND_OUTPUT_MISSING ||
				fixed.GetNote().Subject != nil {
				t.Fatalf("The window must charge the exact text, title and subject bytes and preserve both note kinds. Counted %d bytes, want %d.", bytes, expectedBytes)
			}
		})
	}

	t.Run("one read for cut and revision", func(t *testing.T) {
		t.Parallel()
		f := newThreadOutputFixture(t)
		entered := make(chan struct{})
		release, open := storetest.Signal(t)
		trace := &threadSnapshotReadGate{entered: entered, release: release}
		watch := serveThreadWatch(t, f.leadRecordsFixture, trace, nil)
		before := uint64(recordsFeedHead(t, f.observer))
		frame := watch.startThreadFrame(t, f.agentID)
		awaitThreadBoundary(t, entered, frame, "the first snapshot read")
		position := seedThreadWatchSave(t, f, f.agentID, 2, 2, "After the snapshot cut", false)
		open()
		first, stream := completedThreadFrame(t, frame)
		requireThreadSnapshot(t, first, before, 1, false, 1, 1)
		requireThreadSave(t, nextThreadFrame(t, stream), position, 2, 2, "After the snapshot cut")
	})
}

func TestAgentThreadOrderedRevision(t *testing.T) {
	t.Parallel()
	f := newThreadOutputFixture(t)
	other := recordsLead(t, f.machine)
	requireRecordsWrite(t, f.create(t, other, "Another thread", recordsID(t)), "The fixture could not create a second thread.")

	entered := make(chan struct{})
	release, open := storetest.Signal(t)
	watch := serveThreadWatch(t, f.leadRecordsFixture, nil, &threadSendGate{entered: entered, release: release})
	before := uint64(recordsFeedHead(t, f.observer))
	frame := watch.startThreadFrame(t, f.agentID)
	awaitThreadBoundary(t, entered, frame, "the held snapshot send")

	first := seedThreadWatchSave(t, f, f.agentID, 2, 2, "A", false)
	seedThreadWatchSave(t, f, other.GetId(), 2, 2, "Other thread only", false)
	second := seedThreadWatchSave(t, f, f.agentID, 3, 3, "B", false)
	final := seedThreadWatchSave(t, f, f.agentID, 2, 4, "A grew", false)
	terminal := terminalThreadBarrierDouble(t, f)

	open()
	snapshot, stream := completedThreadFrame(t, frame)
	requireThreadSnapshot(t, snapshot, before, 1, false, 1, 1)
	a := requireThreadSave(t, nextThreadFrame(t, stream), first, 2, 2, "A grew")
	b := requireThreadSave(t, nextThreadFrame(t, stream), second, 3, 3, "B")
	last := requireThreadSave(t, nextThreadFrame(t, stream), final, 2, 4, "A grew")
	if a.GetThreadRevision() >= terminal.GetThreadRevision() || b.GetThreadRevision() >= terminal.GetThreadRevision() ||
		last.GetThreadRevision() != terminal.GetThreadRevision() {
		t.Fatal("The earlier delivered frames must stay below the separately read terminal Agent barrier until its matching frame arrives.")
	}

	refresh := seedThreadWatchSave(t, f, f.agentID, 2, 5, "A after replacement", true)
	requireThreadWatchError(t, stream, connect.CodeAborted, "The watch fell behind and must be reopened.")
	stream = watch.open(t, f.agentID, watch.credential)
	all := requireThreadSnapshot(t, nextThreadFrame(t, stream), refresh, 5, false, 1, 3)
	items := all.GetItems()
	if items[1].GetText() != "A after replacement" || items[1].GetThreadRevision() != 5 || items[2].GetText() != "B" {
		t.Fatal("The replacement snapshot must show the committed refresh and keep the other item in order.")
	}

	requireRecordsWrite(t, watch.sessions.Revoke(t.Context(), watch.verifier), "The watch session could not be revoked.")
	seedThreadWatchSave(t, f, f.agentID, 2, 6, "This frame must stay private", true)
	requireThreadWatchError(t, stream, connect.CodeUnauthenticated, "Sign in again to reopen this watch.")
}

// TestAgentThreadLiveRefusalSubject requires the subject of a refusal note in the live frame that a
// real refusal report produces, and keeps the replacement snapshot as a control (issue 1751).
func TestAgentThreadLiveRefusalSubject(t *testing.T) {
	t.Parallel()
	f := newThreadOutputFixture(t)
	watch := serveThreadWatch(t, f.leadRecordsFixture, nil, nil)
	stream := watch.open(t, f.agentID, watch.credential)
	requireThreadSnapshot(t, nextThreadFrame(t, stream), uint64(recordsFeedHead(t, f.observer)), 1, false, 1, 1)

	subject := "Run the command git push to the remote"
	f.apply(t, f.machine, noteOutput(recordsID(t), subject))
	head := uint64(recordsFeedHead(t, f.observer))
	// The same write saves the lead after the thread item, so the item has its own feed position.
	saved := storetest.Scalar[int64](t, f.observer,
		"SELECT position FROM feed WHERE topic = 'agent_thread' AND scope = $1 AND key = '2/2'", f.agentID)
	requireRefusalNote := func(item *webv1.ThreadItem, frame string) {
		t.Helper()
		if item.GetNumber() != 2 || item.GetThreadRevision() != 2 || item.GetKind() != webv1.ThreadItemKind_THREAD_ITEM_KIND_NOTE ||
			item.GetNote().GetKind() != webv1.ThreadNoteKind_THREAD_NOTE_KIND_PERMISSION_REFUSED ||
			item.GetNote().Subject == nil || item.GetNote().GetSubject() != subject {
			t.Fatalf("The %s carried note kind %v with subject %q. It must carry the refusal with its exact subject.",
				frame, item.GetNote().GetKind(), item.GetNote().GetSubject())
		}
	}
	live := nextThreadFrame(t, stream)
	if live.GetPosition().GetValue() != uint64(saved) || live.GetSaved() == nil {
		t.Fatalf("The live frame was not the saved refusal note at feed position %d.", saved)
	}
	requireRefusalNote(live.GetSaved(), "live frame")
	_ = stream.Close()

	stream = watch.open(t, f.agentID, watch.credential)
	list := requireThreadSnapshot(t, nextThreadFrame(t, stream), head, 2, false, 1, 2)
	requireRefusalNote(list.GetItems()[1], "replacement snapshot")
}

type threadWatchHandlerDouble struct {
	lgtmv1connect.UnimplementedAgentServiceHandler
	service *Service
}

func (h threadWatchHandlerDouble) WatchThread(ctx context.Context, req *connect.Request[webv1.WatchThreadRequest], stream *connect.ServerStream[webv1.WatchThreadResponse]) error {
	return h.service.WatchThread(ctx, req, stream)
}

type threadWatchFixture struct {
	client     lgtmv1connect.AgentServiceClient
	service    *Service
	sessions   *auth.Sessions
	credential string
	verifier   auth.Verifier
}

func serveThreadWatch(t *testing.T, f *leadRecordsFixture, trace pgx.QueryTracer, gate *threadSendGate) *threadWatchFixture {
	t.Helper()
	db := f.db
	if trace != nil {
		config := f.config.Copy()
		config.ConnConfig.Tracer = trace
		db = openRecordsStore(t, config)
	}
	requireRecordsWrite(t, db.Migrate(t.Context(), auth.Migrations(), machines.Migrations(), projects.Migrations(), Migrations(), workflow.Migrations()),
		"The watch session schema could not be migrated.")
	sessions := auth.NewSessions(db, auth.Password{})
	credential, err := sessions.Issue(t.Context())
	if err != nil {
		t.Fatal("The watch fixture could not issue a session.")
	}
	verifier, ok := auth.TokenVerifier(credential)
	if !ok {
		t.Fatal("The watch fixture could not verify its session.")
	}
	follower, err := store.StartFollower(t.Context(), db, nil)
	if err != nil {
		t.Fatal("The watch fixture could not start the feed follower.")
	}
	t.Cleanup(follower.Close)

	service := NewService(db, sessions, f.registry, nil, nil, follower, t.Context())
	origins, err := auth.NewOriginPolicy("http://127.0.0.1:8787", nil)
	if err != nil {
		t.Fatal("The watch fixture could not construct its origin policy.")
	}
	router := api.NewHandler(api.Options{Origins: origins, Sessions: sessions, Agents: threadWatchHandlerDouble{service: service}})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if gate != nil && gate.claimed.CompareAndSwap(false, true) {
			w = &threadGatedWriter{ResponseWriter: w, ctx: req.Context(), gate: gate}
		}
		router.ServeHTTP(w, req)
	}))
	t.Cleanup(server.Close)
	return &threadWatchFixture{lgtmv1connect.NewAgentServiceClient(server.Client(), server.URL), service, sessions, credential, verifier}
}

type threadSendGate struct {
	entered chan struct{}
	release <-chan struct{}
	claimed atomic.Bool
}

type threadGatedWriter struct {
	http.ResponseWriter
	ctx     context.Context
	gate    *threadSendGate
	entered bool
}

func (w *threadGatedWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *threadGatedWriter) Flush() {
	_ = http.NewResponseController(w.ResponseWriter).Flush()
}

func (w *threadGatedWriter) Write(body []byte) (int, error) {
	if !w.entered && w.Header().Get("Content-Type") == "application/connect+proto" {
		w.entered = true
		close(w.gate.entered)
		select {
		case <-w.gate.release:
		case <-w.ctx.Done():
			return 0, w.ctx.Err()
		}
	}
	return w.ResponseWriter.Write(body)
}

type threadSnapshotQuery struct{}

type threadSnapshotReadGate struct {
	entered chan struct{}
	release <-chan struct{}
	blocked atomic.Bool
}

func (g *threadSnapshotReadGate) TraceQueryStart(ctx context.Context, _ *pgx.Conn, query pgx.TraceQueryStartData) context.Context {
	if _, guarded := api.SessionVerifier(ctx); !guarded {
		return ctx
	}
	sql := strings.ToLower(strings.Join(strings.Fields(query.SQL), " "))
	if strings.Contains(sql, "select ") &&
		(strings.Contains(sql, "from feed_retention") || strings.Contains(sql, "thread_revision") ||
			strings.Contains(sql, "from thread_items")) {
		return context.WithValue(ctx, threadSnapshotQuery{}, true)
	}
	return ctx
}

func (g *threadSnapshotReadGate) TraceQueryEnd(ctx context.Context, _ *pgx.Conn, query pgx.TraceQueryEndData) {
	if marked, _ := ctx.Value(threadSnapshotQuery{}).(bool); query.Err != nil || !marked || !g.blocked.CompareAndSwap(false, true) {
		return
	}
	close(g.entered)
	select {
	case <-g.release:
	case <-ctx.Done():
	}
}

type threadClientStream = connect.ServerStreamForClient[webv1.WatchThreadResponse]

func threadWatchRequest(t *testing.T, agentID, credential string) (context.Context, *connect.Request[webv1.WatchThreadRequest]) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), storetest.ObservationTimeout)
	t.Cleanup(cancel)
	req := connect.NewRequest(&webv1.WatchThreadRequest{AgentId: agentID})
	if credential != "" {
		req.Header().Add("Cookie", (&http.Cookie{Name: auth.CookieName, Value: credential}).String())
	}
	return ctx, req
}

func (f *threadWatchFixture) open(t *testing.T, agentID, credential string) *threadClientStream {
	t.Helper()
	ctx, req := threadWatchRequest(t, agentID, credential)
	stream, err := f.client.WatchThread(ctx, req)
	if err != nil {
		t.Fatalf("WatchThread could not open. The code was %v.", connect.CodeOf(err))
	}
	t.Cleanup(func() { _ = stream.Close() })
	return stream
}

type observedThreadFrame struct {
	frame  *webv1.WatchThreadResponse
	stream *threadClientStream
	err    error
}

func (f *threadWatchFixture) startThreadFrame(t *testing.T, agentID string) *storetest.Task[observedThreadFrame] {
	t.Helper()
	ctx, req := threadWatchRequest(t, agentID, f.credential)
	return storetest.Start(t, func() observedThreadFrame {
		stream, err := f.client.WatchThread(ctx, req)
		if err != nil {
			return observedThreadFrame{err: err}
		}
		if stream.Receive() {
			return observedThreadFrame{frame: stream.Msg(), stream: stream}
		}
		return observedThreadFrame{stream: stream, err: stream.Err()}
	})
}

func awaitThreadBoundary(t *testing.T, entered <-chan struct{}, task *storetest.Task[observedThreadFrame], boundary string) {
	t.Helper()
	select {
	case <-entered:
	case <-task.Done():
		t.Fatalf("WatchThread returned before %s. The code was %v.", boundary, connect.CodeOf(task.Result().err))
	case <-time.After(storetest.ObservationTimeout):
		t.Fatalf("The fixture timed out before %s.", boundary)
	}
}

func completedThreadFrame(t *testing.T, task *storetest.Task[observedThreadFrame]) (*webv1.WatchThreadResponse, *threadClientStream) {
	t.Helper()
	result := task.Wait(t)
	if result.stream != nil {
		t.Cleanup(func() { _ = result.stream.Close() })
	}
	if result.frame == nil {
		t.Fatalf("WatchThread ended before a frame. The code was %v.", connect.CodeOf(result.err))
	}
	return result.frame, result.stream
}

func nextThreadFrame(t *testing.T, stream *threadClientStream) *webv1.WatchThreadResponse {
	t.Helper()
	if !stream.Receive() {
		t.Fatalf("WatchThread ended before a frame. The code was %v.", connect.CodeOf(stream.Err()))
	}
	return stream.Msg()
}

func requireThreadRPCError(t *testing.T, err error, code connect.Code, sentence string) {
	t.Helper()
	var rpcErr *connect.Error
	if !errors.As(err, &rpcErr) || rpcErr.Code() != code || rpcErr.Message() != sentence {
		t.Fatalf("WatchThread returned code %v. It must return %v with the contracted sentence.", connect.CodeOf(err), code)
	}
}

func requireThreadWatchError(t *testing.T, stream *threadClientStream, code connect.Code, sentence string) {
	t.Helper()
	if stream.Receive() {
		t.Fatalf("WatchThread sent a frame where it should have ended with %v.", code)
	}
	requireThreadRPCError(t, stream.Err(), code, sentence)
}

func requireThreadSnapshot(t *testing.T, frame *webv1.WatchThreadResponse, position, revision uint64, older bool, first, last uint64) *webv1.ThreadItemList {
	t.Helper()
	list := frame.GetAll()
	count := 0
	if first != 0 {
		count = int(last - first + 1)
	}
	if frame.GetPosition() == nil || frame.GetPosition().GetValue() != position || list == nil ||
		list.GetThreadRevision() != revision || list.GetHasOlderItems() != older || len(list.GetItems()) != count {
		t.Fatalf("Expected a replacement at feed position %d and revision %d with %d items and has_older_items=%t. Got position %d, revision %d and %d items.",
			position, revision, count, older, frame.GetPosition().GetValue(), list.GetThreadRevision(), len(list.GetItems()))
	}
	for i, item := range list.GetItems() {
		if number := first + uint64(i); item.GetNumber() != number {
			t.Fatalf("Snapshot item %d has number %d. Expected %d in ascending item order.", i, item.GetNumber(), number)
		}
	}
	return list
}

func requireThreadSave(t *testing.T, frame *webv1.WatchThreadResponse, position, number, revision uint64, body string) *webv1.ThreadItem {
	t.Helper()
	item := frame.GetSaved()
	if item == nil || frame.GetPosition() == nil || frame.GetPosition().GetValue() != position ||
		item.GetNumber() != number || item.GetThreadRevision() != revision || item.GetText() != body ||
		item.GetTurn() != 1 || item.GetKind() != webv1.ThreadItemKind_THREAD_ITEM_KIND_AGENT || !item.GetBeganAt().IsValid() {
		t.Fatalf("Expected scoped saved item %d at revision %d and feed position %d with its complete current body. Got item %d, revision %d and position %d.",
			number, revision, position, item.GetNumber(), item.GetThreadRevision(), frame.GetPosition().GetValue())
	}
	return item
}

func threadDecimal(number int64) string {
	return strconv.FormatInt(number, 10)
}

// seedThreadWatchWindow seeds legal stored item shapes so window tests do not depend on the reducer.
func seedThreadWatchWindow(t *testing.T, f *threadOutputFixture, fullItems int, full, goal, tail string, rich bool) {
	t.Helper()
	head := fullItems + 1
	if rich {
		head += 4
	}
	err := f.write(t, f.machine, func(ctx context.Context, tx *store.Tx, _ projects.AgentLifecycle) error {
		if _, err := tx.Exec(ctx, "UPDATE thread_items SET text = $2 WHERE agent_id = $1 AND number = 1", f.agentID, goal); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
INSERT INTO thread_items (agent_id, number, turn, began_at, revision, kind, text)
SELECT $1, n, 1, transaction_timestamp(), n, 'agent', $3
FROM generate_series(2, $2::int) AS n`, f.agentID, fullItems+1, full); err != nil {
			return err
		}
		if rich {
			if _, err := tx.Exec(ctx, `
INSERT INTO thread_items (agent_id, number, turn, began_at, revision, kind, text, tool_title,
    tool_status, tool_revision, note_kind, note_subject)
VALUES
    ($1, $2::bigint - 3, 1, transaction_timestamp(), $2::bigint - 3, 'agent', $3, NULL, NULL, NULL, NULL, NULL),
    ($1, $2::bigint - 2, 1, transaction_timestamp(), $2::bigint - 2, 'tools', NULL, $4, $5, 1, NULL, NULL),
    ($1, $2::bigint - 1, 1, transaction_timestamp(), $2::bigint - 1, 'note', NULL, NULL, NULL, NULL, $6, $7),
    ($1, $2::bigint, 1, transaction_timestamp(), $2::bigint, 'note', NULL, NULL, NULL, NULL, $8, NULL)`,
				f.agentID, head, tail, strings.Repeat("é", 256), int32(webv1.ToolStatus_TOOL_STATUS_COMPLETED),
				int32(webv1.ThreadNoteKind_THREAD_NOTE_KIND_PERMISSION_REFUSED), strings.Repeat("é", 512),
				int32(webv1.ThreadNoteKind_THREAD_NOTE_KIND_OUTPUT_MISSING)); err != nil {
				return err
			}
		}
		_, err := tx.Exec(ctx, "UPDATE agents SET last_item_number = $2, thread_revision = $2 WHERE id = $1", f.agentID, head)
		return err
	})
	requireRecordsWrite(t, err, "The fixture could not persist a thread at the window boundary.")
}

// seedThreadWatchSave doubles the reducer for watch-only order checks and the Link item 7 refresh writer.
func seedThreadWatchSave(t *testing.T, f *threadOutputFixture, agentID string, number, revision int64, body string, refresh bool) uint64 {
	t.Helper()
	err := f.write(t, f.machine, func(ctx context.Context, tx *store.Tx, _ projects.AgentLifecycle) error {
		if _, err := tx.Exec(ctx, `
INSERT INTO thread_items (agent_id, number, turn, began_at, revision, kind, text)
VALUES ($1, $2, 1, transaction_timestamp(), $3, 'agent', $4)
ON CONFLICT (agent_id, number) DO UPDATE SET text = excluded.text, revision = excluded.revision`, agentID, number, revision, body); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
UPDATE agents SET last_item_number = greatest(last_item_number, $2), thread_revision = $3 WHERE id = $1`, agentID, number, revision); err != nil {
			return err
		}
		if refresh {
			return tx.RecordOnce(store.ChangeRef{Topic: "agent_thread", Key: "!refresh", Change: store.Saved})
		}
		return tx.Record(store.ChangeRef{
			Topic: "agent_thread", Scope: agentID, Key: threadDecimal(number) + "/" + threadDecimal(revision), Change: store.Saved,
		})
	})
	requireRecordsWrite(t, err, "The fixture could not save the positioned thread change.")
	return uint64(recordsFeedHead(t, f.observer))
}

// terminalThreadBarrierDouble models item 2 persisting the terminal state and the item 7 Agent projection.
func terminalThreadBarrierDouble(t *testing.T, f *threadOutputFixture) *webv1.Agent {
	t.Helper()
	err := f.write(t, f.machine, func(ctx context.Context, tx *store.Tx, _ projects.AgentLifecycle) error {
		if _, err := tx.Exec(ctx, `
UPDATE agents SET state = 'idle', active_turn = NULL, state_thread_revision = thread_revision WHERE id = $1`, f.agentID); err != nil {
			return err
		}
		return tx.Record(store.ChangeRef{Topic: "agents", Key: f.agentID, Change: store.Saved})
	})
	requireRecordsWrite(t, err, "The fixture could not commit the terminal Agent barrier.")
	barrier := storetest.Scalar[uint64](t, f.observer, "SELECT state_thread_revision FROM agents WHERE id = $1 AND state = 'idle'", f.agentID)
	return &webv1.Agent{Id: f.agentID, State: webv1.AgentState_AGENT_STATE_IDLE, ThreadRevision: barrier}
}
