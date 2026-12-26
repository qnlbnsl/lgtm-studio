package terminals

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strconv"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/internal/testtime"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/foldertarget"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machinecalls"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/settings"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest/migrated"
)

// fakeStream is the machine's end of one service stream, held in memory.
type fakeStream struct {
	ctx  context.Context
	up   chan *linkv1.ServeRequest
	down chan *linkv1.ServeResponse
}

func (f *fakeStream) Receive() (*linkv1.ServeRequest, error) {
	select {
	case msg, ok := <-f.up:
		if !ok {
			return nil, io.EOF
		}
		return msg, nil
	case <-f.ctx.Done():
		return nil, f.ctx.Err()
	}
}

func (f *fakeStream) Send(msg *linkv1.ServeResponse) error {
	select {
	case f.down <- msg:
		return nil
	case <-f.ctx.Done():
		return f.ctx.Err()
	}
}

// next returns the server's next frame to the machine, skipping credits.
func (f *fakeStream) next(t *testing.T) *linkv1.ServeResponse {
	t.Helper()
	deadline := time.After(testtime.Wait(t, 5*time.Second))
	for {
		select {
		case msg := <-f.down:
			if msg.GetCredit() != nil {
				continue
			}
			return msg
		case <-deadline:
			t.Fatal("The server sent no frame on the service stream.")
			return nil
		}
	}
}

// call returns the server's next machine call.
func (f *fakeStream) call(t *testing.T) *linkv1.MachineCall {
	t.Helper()
	frame := f.next(t)
	if frame.GetCall() == nil {
		t.Fatalf("The server sent %v, want a machine call.", frame)
	}
	return frame.GetCall()
}

// quiet checks that the server sends no call or bytes for a while.
func (f *fakeStream) quiet(t *testing.T, what string) {
	t.Helper()
	deadline := time.After(200 * time.Millisecond)
	for {
		select {
		case msg := <-f.down:
			if msg.GetCredit() != nil {
				continue
			}
			t.Fatalf("%s, but the server sent %v.", what, msg)
		case <-deadline:
			return
		}
	}
}

func (f *fakeStream) send(frame *linkv1.ServeRequest) { f.up <- frame }

func (f *fakeStream) opened(callID string, oldest, next uint64) {
	f.send(&linkv1.ServeRequest{Up: &linkv1.ServeRequest_Reply{Reply: &linkv1.CallReply{CallId: callID,
		Result: &linkv1.CallReply_OpenTerminal{OpenTerminal: &linkv1.TerminalOpened{OldestOffset: oldest, NextOffset: next}}}}})
}

func (f *fakeStream) attached(callID string, oldest, next uint64) {
	f.send(&linkv1.ServeRequest{Up: &linkv1.ServeRequest_Reply{Reply: &linkv1.CallReply{CallId: callID,
		Result: &linkv1.CallReply_AttachTerminal{AttachTerminal: &linkv1.TerminalOpened{OldestOffset: oldest, NextOffset: next}}}}})
}

func (f *fakeStream) refuse(callID string, kind linkv1.CallErrorKind) {
	f.refuseWith(callID, kind, "refused")
}

func (f *fakeStream) refuseWith(callID string, kind linkv1.CallErrorKind, detail string) {
	f.send(&linkv1.ServeRequest{Up: &linkv1.ServeRequest_Reply{Reply: &linkv1.CallReply{CallId: callID,
		Result: &linkv1.CallReply_Error{Error: &linkv1.CallError{Kind: kind, Detail: detail}}}}})
}

func (f *fakeStream) done(callID string) {
	f.send(&linkv1.ServeRequest{Up: &linkv1.ServeRequest_Reply{Reply: &linkv1.CallReply{CallId: callID,
		Result: &linkv1.CallReply_CloseTerminal{CloseTerminal: &linkv1.GitDone{}}}}})
}

func (f *fakeStream) output(callID string, offset uint64, data string) {
	f.send(&linkv1.ServeRequest{Up: &linkv1.ServeRequest_Bytes{Bytes: &linkv1.CallBytes{CallId: callID, Offset: offset, Data: []byte(data)}}})
}

func (f *fakeStream) end(callID string, code int32) {
	f.send(&linkv1.ServeRequest{Up: &linkv1.ServeRequest_End{End: &linkv1.CallEnd{CallId: callID, ExitCode: &code}}})
}

// fixture holds repository r1 with its main checkout f1 on machine m1, and work project p1 with
// its lead, whose worktree is the default place of a project's terminal.
type fixture struct {
	t       *testing.T
	db      *store.Store
	hub     *machinecalls.Hub
	service *Service
	keys    int
}

const (
	lead    = "0190a000-0000-7000-8000-000000000001"
	machine = "0190a000-0000-7000-8000-0000000000aa"
)

func newFixture(t *testing.T, limits Limits) *fixture {
	db := migrated.NewStore(t, "terminals", settings.Migrations(), Migrations())
	statements := []string{`
CREATE TABLE repositories (id text PRIMARY KEY, name text NOT NULL, main_branch text NOT NULL, scratch boolean NOT NULL DEFAULT false);
CREATE TABLE repository_folders (id text PRIMARY KEY, repository_id text NOT NULL, machine_id text NOT NULL,
    resolved_path text NOT NULL, first_commit text, root_commits text[] NOT NULL DEFAULT '{}');
CREATE TABLE machines (id text PRIMARY KEY, host_name text NOT NULL, name text NOT NULL DEFAULT '', facts bytea);
CREATE TABLE projects (id text PRIMARY KEY, repository_id text NOT NULL, folder_id text NOT NULL,
    machine_id text NOT NULL, lead_agent_id text NOT NULL, name text NOT NULL, kind text,
    archived boolean NOT NULL DEFAULT false, deleted boolean NOT NULL DEFAULT false);
CREATE TABLE agents (id text PRIMARY KEY, project_id text NOT NULL, machine_id text NOT NULL, name text NOT NULL,
    role text NOT NULL, worktree_path text, state text NOT NULL);
INSERT INTO repositories VALUES ('r1', 'shop', 'main')`,
		`INSERT INTO repository_folders VALUES ('f1', 'r1', $1, '/work/shop')`,
		`INSERT INTO machines VALUES ($1, 'host-one', 'Desk', NULL)`,
		`INSERT INTO projects VALUES ('p1', 'r1', 'f1', $1, $2, 'Checkout flow', 'work', false, false)`,
		`INSERT INTO agents VALUES ($2, 'p1', $1, 'Project lead', 'lead', '/work/trees/lead', 'idle')`,
	}
	args := [][]any{nil, {machine}, {machine}, {machine, lead}, {machine, lead}}
	if err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		for i, sql := range statements {
			if _, err := tx.Exec(ctx, sql, args[i]...); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatalf("The stand-in tables could not be made: %v", err)
	}
	f := &fixture{t: t, db: db, hub: machinecalls.NewHub(machinecalls.Limits{Reply: testtime.Wait(t, 2*time.Second)})}
	f.restart(limits)
	return f
}

// restart starts a new Terminals part on the same database and hub, as a restart of the server
// does. The part of the earlier start stops.
func (f *fixture) restart(limits Limits) {
	f.t.Helper()
	follower, err := store.StartFollower(f.t.Context(), f.db, nil)
	if err != nil {
		f.t.Fatalf("The follower could not start: %v", err)
	}
	f.t.Cleanup(follower.Close)
	ctx, cancel := context.WithCancel(f.t.Context())
	f.t.Cleanup(cancel)
	if f.service != nil {
		f.service.stop()
	}
	f.service = New(f.db, f.hub, follower, nil, ctx, limits)
	go f.service.Run(ctx)
}

// enable turns terminals on or off in the service's settings.
func (f *fixture) enable(on bool) {
	f.t.Helper()
	data, err := proto.Marshal(&lgtmv1.ServiceSettings{TerminalsEnabled: on})
	if err != nil {
		f.t.Fatal(err)
	}
	if err := f.db.Write(f.t.Context(), func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, `UPDATE service_settings SET revision = revision + 1, settings = $1 WHERE id = 1`, data); err != nil {
			return err
		}
		return tx.Record(store.ChangeRef{Topic: "service_settings", Key: "settings", Change: store.Saved})
	}); err != nil {
		f.t.Fatal(err)
	}
}

// connect opens a service stream of the machine and waits for ServeReady.
func (f *fixture) connect() (*fakeStream, context.CancelFunc) {
	f.t.Helper()
	ctx, cancel := context.WithCancel(f.t.Context())
	stream := &fakeStream{ctx: ctx, up: make(chan *linkv1.ServeRequest, 128), down: make(chan *linkv1.ServeResponse, 256)}
	go func() { _ = f.hub.Serve(ctx, machine, stream) }()
	stream.send(&linkv1.ServeRequest{Up: &linkv1.ServeRequest_Open{Open: &linkv1.ServeOpen{}}})
	if stream.next(f.t).GetReady() == nil {
		f.t.Fatal("The server did not answer ServeOpen with ServeReady.")
	}
	return stream, cancel
}

func keyed[T any](f *fixture, msg *T) *connect.Request[T] {
	f.keys++
	req := connect.NewRequest(msg)
	req.Header().Set(store.RequestKeyHeader, "terminal-key-"+strconv.Itoa(f.keys))
	return req
}

type opened struct {
	terminal *lgtmv1.Terminal
	err      error
}

// open asks for a terminal in project p1 and answers the machine's open call. It returns the
// terminal and the identifier of its open call.
func (f *fixture) open(stream *fakeStream, name string) (*lgtmv1.Terminal, string) {
	f.t.Helper()
	done := make(chan opened, 1)
	go func() {
		res, err := f.service.OpenTerminal(f.t.Context(), keyed(f, &lgtmv1.OpenTerminalRequest{
			Place: &lgtmv1.TerminalPlace{Place: &lgtmv1.TerminalPlace_ProjectId{ProjectId: "p1"}},
			Name:  name, Cols: 80, Rows: 24}))
		if err != nil {
			done <- opened{err: err}
			return
		}
		done <- opened{terminal: res.Msg.GetTerminal()}
	}()
	call := stream.call(f.t)
	open := call.GetOpenTerminal()
	if open == nil {
		f.t.Fatalf("The machine got %v, want OpenTerminal.", call)
	}
	if open.GetCwd() != "/work/trees/lead" || open.GetCols() != 80 || open.GetRows() != 24 || open.GetTerminalId() == "" {
		f.t.Fatalf("The machine got %v, want the lead's worktree at 80 by 24.", open)
	}
	stream.opened(call.GetCallId(), 0, 0)
	got := <-done
	if got.err != nil {
		f.t.Fatalf("OpenTerminal failed: %v", got.err)
	}
	if got.terminal.GetId() != open.GetTerminalId() || got.terminal.GetState() != lgtmv1.TerminalState_TERMINAL_STATE_OPEN {
		f.t.Fatalf("OpenTerminal answered %v, want the open terminal %s.", got.terminal, open.GetTerminalId())
	}
	return got.terminal, call.GetCallId()
}

func wantCode(t *testing.T, err error, code connect.Code, sentence string) {
	t.Helper()
	var ce *connect.Error
	if !errors.As(err, &ce) || ce.Code() != code || (sentence != "" && ce.Message() != sentence) {
		t.Fatalf("The call ended with %v, want %v with %q.", err, code, sentence)
	}
}

// nextChange returns the attachment's next change within a few seconds.
func nextChange(t *testing.T, a *attachment) *lgtmv1.AttachTerminalResponse {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), testtime.Wait(t, 5*time.Second))
	defer cancel()
	change, err := a.next(ctx)
	if err != nil {
		t.Fatalf("The attachment sent no change: %v", err)
	}
	return change
}

func wantOutput(t *testing.T, a *attachment, offset uint64, data string) {
	t.Helper()
	change := nextChange(t, a)
	if change.GetOutput() == nil || change.GetOutput().GetOffset() != offset || !bytes.Equal(change.GetOutput().GetData(), []byte(data)) {
		t.Fatalf("The attachment got %v, want output %q at %d.", change, data, offset)
	}
}

// wantInput returns the next bytes of input that the machine got on a call.
func wantInput(t *testing.T, stream *fakeStream, callID, data string) {
	t.Helper()
	frame := stream.next(t)
	if frame.GetBytes() == nil || frame.GetBytes().GetCallId() != callID || string(frame.GetBytes().GetData()) != data {
		t.Fatalf("The machine got %v, want input %q on call %s.", frame, data, callID)
	}
}

// The switch: an open is refused while terminals are off, and turning them off closes the open one.
func TestTerminalsSwitch(t *testing.T) {
	t.Parallel()
	f := newFixture(t, Limits{})
	stream, _ := f.connect()

	_, err := f.service.OpenTerminal(t.Context(), keyed(f, &lgtmv1.OpenTerminalRequest{
		Place: &lgtmv1.TerminalPlace{Place: &lgtmv1.TerminalPlace_ProjectId{ProjectId: "p1"}}, Cols: 80, Rows: 24}))
	wantCode(t, err, connect.CodeFailedPrecondition, "Terminals are turned off in Settings.")
	stream.quiet(t, "A refused open sent nothing to the machine")

	f.enable(true)
	terminal, callID := f.open(stream, "")
	if terminal.GetName() != "Terminal 1" || terminal.GetFolderLabel() != "Project lead" || terminal.GetRunnerId() != machine {
		t.Fatalf("The new terminal is %v, want Terminal 1 in the lead's worktree on the machine.", terminal)
	}

	f.enable(false)
	closing := stream.call(t)
	if closing.GetCloseTerminal().GetTerminalId() != terminal.GetId() {
		t.Fatalf("Turning terminals off sent %v, want CloseTerminal of %s.", closing, terminal.GetId())
	}
	stream.done(closing.GetCallId())
	stream.end(callID, 0)
	waitState(t, f, terminal.GetId(), "ended")
}

// One page holds the input: the first attachment holds it, a second watches and is refused, a
// repeated sequence is dropped, and Take over moves the input.
func TestInputHolderAndBytes(t *testing.T) {
	t.Parallel()
	f := newFixture(t, Limits{})
	f.enable(true)
	stream, _ := f.connect()
	terminal, callID := f.open(stream, "Build")
	id := terminal.GetId()

	first, err := f.service.attach(t.Context(), id, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer first.leave()
	if got := nextChange(t, first).GetAttached(); got == nil || !got.GetHoldsInput() || got.GetAttachId() == "" {
		t.Fatalf("The first page got %v, want an attachment that holds the input.", got)
	}
	stream.output(callID, 0, "$ ")
	wantOutput(t, first, 0, "$ ")

	second, err := f.service.attach(t.Context(), id, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer second.leave()
	if got := nextChange(t, second).GetAttached(); got == nil || got.GetHoldsInput() {
		t.Fatalf("The second page got %v, want a read-only attachment.", got)
	}
	wantOutput(t, second, 0, "$ ")

	write := func(a *attachment, sequence uint64, data string) error {
		_, err := f.service.WriteTerminal(t.Context(), connect.NewRequest(&lgtmv1.WriteTerminalRequest{
			TerminalId: id, AttachId: a.id, Sequence: sequence, Data: []byte(data)}))
		return err
	}
	wantCode(t, write(second, 1, "ls\r"), connect.CodeFailedPrecondition, "Another page holds this terminal.")
	if err := write(first, 1, "ls\r"); err != nil {
		t.Fatal(err)
	}
	wantInput(t, stream, callID, "ls\r")
	if err := write(first, 1, "ls\r"); err != nil {
		t.Fatalf("A repeated sequence was refused: %v", err)
	}
	stream.quiet(t, "A repeated sequence was dropped")

	if _, err := f.service.TakeOverTerminal(t.Context(), connect.NewRequest(&lgtmv1.TakeOverTerminalRequest{
		TerminalId: id, AttachId: second.id})); err != nil {
		t.Fatal(err)
	}
	if got, ok := nextChange(t, first).GetChange().(*lgtmv1.AttachTerminalResponse_HoldsInput); !ok || got.HoldsInput {
		t.Fatalf("The first page got %v, want holds_input false.", got)
	}
	if got := nextChange(t, second); !got.GetHoldsInput() {
		t.Fatalf("The second page got %v, want holds_input true.", got)
	}
	wantCode(t, write(first, 2, "x"), connect.CodeFailedPrecondition, "Another page holds this terminal.")
	if err := write(second, 1, "pwd\r"); err != nil {
		t.Fatal(err)
	}
	wantInput(t, stream, callID, "pwd\r")

	stream.end(callID, 3)
	if got := nextChange(t, second).GetEnd(); got == nil || got.GetExitCode() != 3 {
		t.Fatalf("The page got %v, want the end with exit code 3.", got)
	}
	waitState(t, f, id, "ended")
}

// A break does not end a terminal: after a new service stream the server attaches it again from
// the offset it has, and the page keeps its output. A terminal that the machine no longer holds
// ends. A restart of the server attaches from the oldest output the machine keeps.
func TestReattachAfterNewStream(t *testing.T) {
	t.Parallel()
	f := newFixture(t, Limits{})
	f.enable(true)
	stream, drop := f.connect()
	kept, keptCall := f.open(stream, "Kept")
	lost, _ := f.open(stream, "Lost")

	page, err := f.service.attach(t.Context(), kept.GetId(), 0)
	if err != nil {
		t.Fatal(err)
	}
	defer page.leave()
	nextChange(t, page)
	stream.output(keptCall, 0, "hello\r\n")
	wantOutput(t, page, 0, "hello\r\n")

	drop()
	stream, drop = f.connect()
	attaches := map[string]*linkv1.MachineCall{}
	for range 2 {
		call := stream.call(t)
		if call.GetAttachTerminal() == nil {
			t.Fatalf("The new stream got %v, want AttachTerminal.", call)
		}
		attaches[call.GetAttachTerminal().GetTerminalId()] = call
	}
	again := attaches[kept.GetId()]
	if again == nil || again.GetAttachTerminal().GetOffset() != 7 {
		t.Fatalf("The server attached %v, want terminal %s from offset 7.", attaches, kept.GetId())
	}
	stream.attached(again.GetCallId(), 0, 7)
	stream.refuse(attaches[lost.GetId()].GetCallId(), linkv1.CallErrorKind_CALL_ERROR_KIND_NOT_FOUND)
	stream.output(again.GetCallId(), 7, "again")
	wantOutput(t, page, 7, "again")
	waitState(t, f, lost.GetId(), "ended")

	// A restart of the server: the new part attaches from 0, and the machine sends what it keeps.
	page.leave()
	drop()
	f.restart(Limits{})
	stream, _ = f.connect()
	call := stream.call(t)
	if call.GetAttachTerminal().GetTerminalId() != kept.GetId() || call.GetAttachTerminal().GetOffset() != 0 {
		t.Fatalf("After a restart the server sent %v, want AttachTerminal of %s from 0.", call, kept.GetId())
	}
	stream.attached(call.GetCallId(), 4, 12)
	stream.output(call.GetCallId(), 4, "o\r\nagain")
	page, err = f.service.attach(t.Context(), kept.GetId(), 0)
	if err != nil {
		t.Fatal(err)
	}
	defer page.leave()
	if got := nextChange(t, page).GetAttached(); got.GetOldestOffset() != 4 {
		t.Fatalf("After a restart the page got %v, want the oldest offset 4.", got)
	}
	wantOutput(t, page, 4, "o\r\nagain")
}

// A terminal without a page ends after the idle limit, and the machine closes its shell.
func TestTerminalWithoutPageEnds(t *testing.T) {
	t.Parallel()
	f := newFixture(t, Limits{Idle: 300 * time.Millisecond})
	f.enable(true)
	stream, _ := f.connect()
	terminal, callID := f.open(stream, "")

	page, err := f.service.attach(t.Context(), terminal.GetId(), 0)
	if err != nil {
		t.Fatal(err)
	}
	nextChange(t, page)
	stream.quiet(t, "A terminal with a page stayed open")
	page.leave()
	closing := stream.call(t)
	if closing.GetCloseTerminal().GetTerminalId() != terminal.GetId() {
		t.Fatalf("The machine got %v, want CloseTerminal of %s.", closing, terminal.GetId())
	}
	stream.done(closing.GetCallId())
	stream.end(callID, 0)
	waitState(t, f, terminal.GetId(), "ended")
}

// Names and the limit: a new terminal is "Terminal {n}", a name is 1 to 64 bytes, and a machine
// runs at most 8 terminals.
func TestNamesAndLimit(t *testing.T) {
	t.Parallel()
	f := newFixture(t, Limits{})
	f.enable(true)
	stream, _ := f.connect()
	first, _ := f.open(stream, "")
	second, _ := f.open(stream, "")
	if first.GetName() != "Terminal 1" || second.GetName() != "Terminal 2" {
		t.Fatalf("The new terminals are %q and %q, want Terminal 1 and Terminal 2.", first.GetName(), second.GetName())
	}
	renamed, err := f.service.RenameTerminal(t.Context(), keyed(f, &lgtmv1.RenameTerminalRequest{TerminalId: first.GetId(), Name: "Tests"}))
	if err != nil || renamed.Msg.GetTerminal().GetName() != "Tests" {
		t.Fatalf("RenameTerminal answered %v and %v, want the name Tests.", renamed, err)
	}
	_, err = f.service.RenameTerminal(t.Context(), keyed(f, &lgtmv1.RenameTerminalRequest{TerminalId: first.GetId(), Name: string(bytes.Repeat([]byte("x"), 65))}))
	wantCode(t, err, connect.CodeInvalidArgument, "")
	for range 6 {
		f.open(stream, "")
	}
	_, err = f.service.OpenTerminal(t.Context(), keyed(f, &lgtmv1.OpenTerminalRequest{
		Place: &lgtmv1.TerminalPlace{Place: &lgtmv1.TerminalPlace_ProjectId{ProjectId: "p1"}}, Cols: 80, Rows: 24}))
	wantCode(t, err, connect.CodeResourceExhausted, "The machine runs 8 terminals already.")
	stream.quiet(t, "A ninth terminal sent nothing to the machine")
}

// An answer to "off" that comes after the owner turned terminals on again closes none that opened since.
func TestLateOffKeepsANewerTerminal(t *testing.T) {
	t.Parallel()
	f := newFixture(t, Limits{})
	f.enable(true)
	stream, _ := f.connect()
	terminal, _ := f.open(stream, "")
	f.service.closeAll(t.Context())
	stream.quiet(t, "The terminals are on again")
	waitState(t, f, terminal.GetId(), "open")
	f.enable(false)
	if call := stream.call(t); call.GetCloseTerminal().GetTerminalId() != terminal.GetId() {
		t.Fatalf("The machine got %v, want CloseTerminal of %s.", call, terminal.GetId())
	}
}

func waitState(t *testing.T, f *fixture, id, state string) {
	t.Helper()
	deadline := time.Now().Add(testtime.Wait(t, 5*time.Second))
	for {
		var got string
		err := f.db.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
			return tx.QueryRow(ctx, `SELECT state FROM terminals WHERE id = $1`, id).Scan(&got)
		})
		if err == nil && got == state {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("Terminal %s is %q (%v), want %q.", id, got, err, state)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// TestOpenNamesItsFolderTarget holds issues 1718 and 2033 for terminals: a terminal of the machine
// names the machine's workspace, a terminal of a project names the folder at its path, and a
// machine's refusal of its folder reaches the page with the runner's sentence of the fault, apart
// from a missing checkout.
func TestOpenNamesItsFolderTarget(t *testing.T) {
	t.Parallel()
	f := newFixture(t, Limits{})
	f.enable(true)
	stream, _ := f.connect()
	refusalDetail := "refused"
	openAt := func(place *lgtmv1.TerminalPlace, kind linkv1.CallErrorKind) (*linkv1.OpenTerminal, error) {
		t.Helper()
		done := make(chan error, 1)
		go func() {
			_, err := f.service.OpenTerminal(t.Context(), keyed(f, &lgtmv1.OpenTerminalRequest{Place: place, Cols: 80, Rows: 24}))
			done <- err
		}()
		call := stream.call(t)
		stream.refuseWith(call.GetCallId(), kind, refusalDetail)
		return call.GetOpenTerminal(), <-done
	}

	machinePlace := &lgtmv1.TerminalPlace{Place: &lgtmv1.TerminalPlace_RunnerId{RunnerId: machine}}
	open, err := openAt(machinePlace, linkv1.CallErrorKind_CALL_ERROR_KIND_NOT_FOUND)
	if open.GetFolderTarget().GetKind() != linkv1.FolderTargetKind_FOLDER_TARGET_KIND_WORKSPACE {
		t.Fatalf("The terminal of the machine named %v, want the workspace.", open.GetFolderTarget())
	}
	wantCode(t, err, connect.CodeNotFound, sentenceNoCheckout)

	projectPlace := &lgtmv1.TerminalPlace{Place: &lgtmv1.TerminalPlace_ProjectId{ProjectId: "p1"}}
	open, err = openAt(projectPlace, linkv1.CallErrorKind_CALL_ERROR_KIND_FOLDER_CHANGED)
	if open.GetFolderTarget().GetKind() != linkv1.FolderTargetKind_FOLDER_TARGET_KIND_WORKTREE {
		t.Fatalf("The terminal of the lead's worktree named %v, want a worktree.", open.GetFolderTarget())
	}
	// The runner's detail names the fault (issue 2033). Another detail is not passed on.
	wantCode(t, err, connect.CodeFailedPrecondition, sentenceMachine)
	for _, sentence := range []string{foldertarget.FolderGoneSentence, foldertarget.NotGitRepositorySentence, foldertarget.OtherRepositorySentence} {
		refusalDetail = sentence
		_, err = openAt(projectPlace, linkv1.CallErrorKind_CALL_ERROR_KIND_FOLDER_CHANGED)
		wantCode(t, err, connect.CodeFailedPrecondition, sentence)
	}
}

func TestStudioViewFollowsMachineInputHolder(t *testing.T) {
	t.Parallel()
	f := newFixture(t, Limits{})
	f.enable(true)
	stream, _ := f.connect()
	done := make(chan error, 1)
	go func() {
		_, err := f.service.OpenTerminal(t.Context(), keyed(f, &lgtmv1.OpenTerminalRequest{
			Place: &lgtmv1.TerminalPlace{Place: &lgtmv1.TerminalPlace_RunnerId{RunnerId: machine}},
			Name:  "Owner shell", Cols: 80, Rows: 24}))
		done <- err
	}()
	call := stream.call(t)
	id := call.GetOpenTerminal().GetTerminalId()
	stream.opened(call.GetCallId(), 0, 0)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	attach := func() string {
		a, err := f.service.attach(t.Context(), id, 0)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(a.leave)
		return nextChange(t, a).GetAttached().GetAttachId()
	}
	first, second := attach(), attach()
	report := func(page string) error {
		res, err := f.service.ReportTerminalView(t.Context(), connect.NewRequest(&lgtmv1.ReportTerminalViewRequest{
			TerminalId: id, AttachId: page, View: &lgtmv1.StudioView{Page: "design", Subpage: "data"}}))
		if err == nil && !res.Msg.ToolReady {
			t.Error("missing tool")
		}
		return err
	}
	if report(second) == nil {
		t.Fatal("read-only attachment shared a view")
	}
	go func() { done <- report(first) }()
	answer := func(want string) {
		c := stream.call(t)
		if c.GetTerminalView().GetTerminalId() != id || c.GetTerminalView().GetView().GetSubpage() != want {
			t.Fatalf("unexpected view %v", c)
		}
		stream.send(&linkv1.ServeRequest{Up: &linkv1.ServeRequest_Reply{Reply: &linkv1.CallReply{CallId: c.GetCallId(), Result: &linkv1.CallReply_TerminalView{TerminalView: &lgtmv1.ReportTerminalViewResponse{ToolReady: true}}}}})
	}
	answer("data")
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	_, err := f.service.TakeOverTerminal(t.Context(), connect.NewRequest(&lgtmv1.TakeOverTerminalRequest{TerminalId: id, AttachId: second}))
	if err != nil {
		t.Fatal(err)
	}
	answer("")
	if report(first) == nil {
		t.Fatal("the previous holder could still share a view")
	}
}
