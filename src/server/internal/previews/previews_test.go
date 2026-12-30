package previews

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/display"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machinecalls"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest/migrated"
)

const (
	desk   = "0190a000-0000-7000-8000-0000000000aa"
	laptop = "0190a000-0000-7000-8000-0000000000bb"
	lead   = "0190a000-0000-7000-8000-000000000001"
)

// fakeLink stands in for Link's commands, the machines' presence and the hub of service streams.
type fakeLink struct {
	mu       sync.Mutex
	now      time.Time
	online   map[string]bool
	commands []sentCommand
	answer   func(machinecalls.Request) (machinecalls.Result, error)
	calls    []machinecalls.Request
}

type sentCommand struct {
	machineID string
	command   *linkv1.Command
	expiresAt time.Time
}

func (f *fakeLink) EnqueueCommand(_ context.Context, _ *store.Tx, machineID string, action *linkv1.Command, ttl time.Duration) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.commands = append(f.commands, sentCommand{machineID, action, f.now.Add(ttl)})
	return "c" + strconv.Itoa(len(f.commands)), nil
}

func (f *fakeLink) held(_ context.Context, _ *store.Tx, machineID string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.online[machineID], nil
}

func (f *fakeLink) Call(_ context.Context, _ string, req machinecalls.Request) (machinecalls.Result, error) {
	f.mu.Lock()
	f.calls = append(f.calls, req)
	answer := f.answer
	f.mu.Unlock()
	return answer(req)
}

func (f *fakeLink) sent() []sentCommand {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]sentCommand(nil), f.commands...)
}

func (f *fakeLink) deliverable(index int) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	command := f.commands[index]
	return f.online[command.machineID] && f.now.Before(command.expiresAt)
}

type fixture struct {
	t       *testing.T
	db      *store.Store
	link    *fakeLink
	service *Service
	display *display.Listener
}

// newFixture holds project p1 with its lead's worktree on the desk, and repository r1 with its main
// checkout on the laptop.
func newFixture(t *testing.T, parts ...store.Migrations) *fixture {
	db := migrated.NewStore(t, "previews", append(parts, Migrations())...)
	return fixtureOnStore(t, db)
}

func fixtureOnStore(t *testing.T, db *store.Store) *fixture {
	statements := []string{`
CREATE TABLE machines (id text PRIMARY KEY, host_name text NOT NULL, name text NOT NULL DEFAULT '', runs_agents boolean DEFAULT true, runs_previews boolean DEFAULT true);
CREATE TABLE repositories (id text PRIMARY KEY, main_branch text NOT NULL);
CREATE TABLE repository_folders (id text PRIMARY KEY, repository_id text NOT NULL, machine_id text NOT NULL,
    resolved_path text NOT NULL, first_commit text, root_commits text[] NOT NULL DEFAULT '{}');
CREATE TABLE projects (id text PRIMARY KEY, lead_agent_id text NOT NULL, archived boolean DEFAULT false, deleted boolean DEFAULT false,
    kind text, import_status int DEFAULT 1, import_end_requested boolean DEFAULT false);
CREATE TABLE agents (id text PRIMARY KEY, machine_id text NOT NULL, branch text, worktree_path text);
INSERT INTO repositories VALUES ('r1', 'main');
INSERT INTO projects (id,lead_agent_id) VALUES ('p1', '` + lead + `')`,
		`INSERT INTO machines(id,host_name,name) VALUES ($1, 'desk-host', 'Desk'), ($2, 'laptop-host', '')`,
		`INSERT INTO agents VALUES ($1, $2, 'lgtm/checkout-flow', '/work/trees/lead')`,
		`INSERT INTO repository_folders (id,repository_id,machine_id,resolved_path, root_commits) VALUES ('f1', 'r1', $1, '/work/shop',$2)`,
	}
	args := [][]any{nil, {desk, laptop}, {lead, desk}, {laptop, []string{}}}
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
	fake := &fakeLink{online: map[string]bool{desk: true, laptop: true}}
	listener := display.New(display.Options{Ports: []int{0, 0}, BindHost: "127.0.0.1"})
	t.Cleanup(listener.Close)
	service := New(Options{Store: db, Commands: fake, Held: fake.held, Display: listener})
	service.SetMachines(fake)
	return &fixture{t: t, db: db, link: fake, service: service, display: listener}
}

func (f *fixture) save(msg *lgtmv1.SavePreviewRequest) (*lgtmv1.Preview, error) {
	res, err := f.service.SavePreview(f.t.Context(), connect.NewRequest(msg))
	if err != nil {
		return nil, err
	}
	return res.Msg.GetPreview(), nil
}

func (f *fixture) list(p place) []*lgtmv1.Preview {
	f.t.Helper()
	var list []*lgtmv1.Preview
	if err := f.db.Read(f.t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
		var err error
		list, err = readList(ctx, tx, p)
		return err
	}); err != nil {
		f.t.Fatal(err)
	}
	return list
}

func (f *fixture) state(id string) (lgtmv1.PreviewState, string) {
	f.t.Helper()
	var preview *lgtmv1.Preview
	if err := f.db.Read(f.t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
		var err error
		preview, err = readOne(ctx, tx, id)
		return err
	}); err != nil {
		f.t.Fatal(err)
	}
	return preview.GetState(), preview.GetError()
}

func (f *fixture) apply(fn func(context.Context, *store.Tx) error) {
	f.t.Helper()
	if err := f.db.Write(f.t.Context(), fn); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) observe(machineID, id string, state linkv1.PreviewRunState, failure string) {
	f.t.Helper()
	report := &linkv1.PreviewObserved{PreviewId: id, State: state, Error: failure}
	if state == linkv1.PreviewRunState_PREVIEW_RUN_STATE_FAILED {
		report.FailureReason = lgtmv1.PreviewFailureReason_PREVIEW_FAILURE_REASON_PORT_IN_USE
	}
	if !link.ValidPreviewObserved(report) {
		f.t.Fatalf("The report %v is not valid.", report)
	}
	f.apply(func(ctx context.Context, tx *store.Tx) error {
		return f.service.applyObserved(ctx, tx, machineID, &linkv1.Event{Report: &linkv1.Event_PreviewObserved{PreviewObserved: report}})
	})
}

func wantCode(t *testing.T, err error, code connect.Code, sentence string) {
	t.Helper()
	var ce *connect.Error
	if !errors.As(err, &ce) || ce.Code() != code || (sentence != "" && ce.Message() != sentence) {
		t.Fatalf("The call ended with %v, want %v with %q.", err, code, sentence)
	}
}

// A preview has a name, a command, a port and a machine. A name is unique in its project, the
// definition is checked, the machine must be connected, and a preview is changed and removed.
func TestPreviewsAreKept(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	site, err := f.save(&lgtmv1.SavePreviewRequest{ProjectId: "p1", Name: "Website", Command: "pnpm dev", Port: 5173})
	if err != nil {
		t.Fatal(err)
	}
	if site.GetRunnerId() != desk || site.GetRunnerName() != "Desk" || site.GetBranch() != "lgtm/checkout-flow" ||
		site.GetState() != lgtmv1.PreviewState_PREVIEW_STATE_STOPPED || site.GetProjectId() != "p1" {
		t.Fatalf("The new preview is %v.", site)
	}
	docs, err := f.save(&lgtmv1.SavePreviewRequest{ProjectId: "p1", Name: "Docs", Command: "pnpm docs", Port: 4000, RunnerId: laptop})
	if err != nil || docs.GetRunnerName() != "laptop-host" {
		t.Fatalf("A preview on the laptop answered %v, %v.", docs, err)
	}
	_, err = f.save(&lgtmv1.SavePreviewRequest{ProjectId: "p1", Name: "Website", Command: "make serve", Port: 8000})
	wantCode(t, err, connect.CodeAlreadyExists, "Another preview has this name.")
	for _, bad := range []*lgtmv1.SavePreviewRequest{
		{ProjectId: "p1", Name: "", Command: "x", Port: 1},
		{ProjectId: "p1", Name: strings.Repeat("n", 65), Command: "x", Port: 1},
		{ProjectId: "p1", Name: "Big", Command: strings.Repeat("c", 1025), Port: 1},
		{ProjectId: "p1", Name: "Port", Command: "x", Port: 65536},
		{ProjectId: "p1", RepositoryId: "r1", Name: "Both", Command: "x", Port: 1},
	} {
		if _, err := f.save(bad); connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Fatalf("The preview %v answered %v.", bad, err)
		}
	}
	_, err = f.save(&lgtmv1.SavePreviewRequest{ProjectId: "p9", Name: "X", Command: "x", Port: 1})
	wantCode(t, err, connect.CodeNotFound, "")
	f.link.online[laptop] = false
	_, err = f.save(&lgtmv1.SavePreviewRequest{ProjectId: "p1", Name: "Off", Command: "x", Port: 1, RunnerId: laptop})
	wantCode(t, err, connect.CodeUnavailable, "The machine is not connected.")
	f.link.online[laptop] = true

	changed, err := f.save(&lgtmv1.SavePreviewRequest{Id: site.GetId(), Name: "Website", Command: "pnpm dev --host", Port: 5173})
	if err != nil || changed.GetCommand() != "pnpm dev --host" || changed.GetRunnerId() != desk {
		t.Fatalf("The change answered %v, %v.", changed, err)
	}
	if _, err := f.service.RemovePreview(t.Context(), connect.NewRequest(&lgtmv1.RemovePreviewRequest{Id: docs.GetId()})); err != nil {
		t.Fatal(err)
	}
	if list := f.list(place{projectID: "p1"}); len(list) != 1 || list[0].GetId() != site.GetId() {
		t.Fatalf("The project lists %v.", list)
	}

	shop, err := f.save(&lgtmv1.SavePreviewRequest{RepositoryId: "r1", Name: "Shop", Command: "make run", Port: 8080})
	if err != nil || shop.GetRunnerId() != laptop || shop.GetBranch() != "main" || shop.GetRepositoryId() != "r1" {
		t.Fatalf("The repository's preview answered %v, %v.", shop, err)
	}

	// The same request key answers the stored preview without a second one.
	req := connect.NewRequest(&lgtmv1.SavePreviewRequest{RepositoryId: "r1", Name: "Shop 2", Command: "make run", Port: 8081})
	req.Header().Set(store.RequestKeyHeader, "key-1")
	first, err := f.service.SavePreview(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	again, err := f.service.SavePreview(t.Context(), req)
	if err != nil || again.Msg.GetPreview().GetId() != first.Msg.GetPreview().GetId() {
		t.Fatalf("A repeated key answered %v, %v.", again, err)
	}
}

func TestActivePreviewEdits(t *testing.T) {
	t.Parallel()
	for _, state := range []string{stateStarting, stateRunning} {
		current := record{name: "Website", command: "pnpm dev", port: 5173, machineID: desk, state: state}
		for _, change := range []record{
			{name: "Website", command: "make serve", port: 5173},
			{name: "Website", command: "pnpm dev", port: 5174},
			{name: "Website", command: "pnpm dev", port: 5173, machineID: laptop},
		} {
			_, err := current.withDefinition(change)
			wantCode(t, publicError(err), connect.CodeFailedPrecondition, "Stop the preview before changing its command, port or machine.")
		}
		renamed, err := current.withDefinition(record{name: "App", command: "pnpm dev", port: 5173})
		current.name = "App"
		if err != nil || renamed != current {
			t.Fatalf("Renaming a %s preview returned %+v, %v.", state, renamed, err)
		}
	}
}

// Start stores RunPreview with the lead's worktree, and the machine's reports move the state.
// Stop waits for the machine's report before a change of command is allowed.
func TestStartStopAndReports(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	site, err := f.save(&lgtmv1.SavePreviewRequest{ProjectId: "p1", Name: "Website", Command: "pnpm dev", Port: 5173})
	if err != nil {
		t.Fatal(err)
	}
	id := site.GetId()
	start := func() error {
		_, err := f.service.StartPreview(t.Context(), connect.NewRequest(&lgtmv1.StartPreviewRequest{Id: id}))
		return err
	}
	if err := start(); err != nil {
		t.Fatal(err)
	}
	sent := f.link.sent()
	run := sent[len(sent)-1].command.GetRunPreview()
	if len(sent) != 1 || sent[0].machineID != desk || run.GetCheckoutPath() != "/work/trees/lead" ||
		run.GetCommand() != "pnpm dev" || run.GetPort() != 5173 || run.GetPreviewId() != id {
		t.Fatalf("The start sent %v.", sent)
	}
	if state, _ := f.state(id); state != lgtmv1.PreviewState_PREVIEW_STATE_STARTING {
		t.Fatalf("A started preview is %v.", state)
	}
	if err := start(); err != nil || len(f.link.sent()) != 1 {
		t.Fatalf("A second start answered %v and sent %d commands.", err, len(f.link.sent()))
	}

	// The machine did not take the command.
	f.apply(func(ctx context.Context, tx *store.Tx) error {
		return f.service.settleRun(ctx, tx, link.Settlement{MachineID: desk, Outcome: link.OutcomeExpired, Command: sent[0].command})
	})
	if state, failure := f.state(id); state != lgtmv1.PreviewState_PREVIEW_STATE_FAILED || failure != sentenceNotStarted {
		t.Fatalf("An expired start left %v %q.", state, failure)
	}
	if err := start(); err != nil {
		t.Fatal(err)
	}
	f.observe(laptop, id, linkv1.PreviewRunState_PREVIEW_RUN_STATE_RUNNING, "")
	if state, _ := f.state(id); state != lgtmv1.PreviewState_PREVIEW_STATE_STARTING {
		t.Fatalf("Another machine's report moved the preview to %v.", state)
	}
	f.observe(desk, id, linkv1.PreviewRunState_PREVIEW_RUN_STATE_FAILED, "port 5173 is in use")
	if state, failure := f.state(id); state != lgtmv1.PreviewState_PREVIEW_STATE_FAILED || failure != "port 5173 is in use" {
		t.Fatalf("A failure left %v %q.", state, failure)
	}
	if err := start(); err != nil {
		t.Fatal(err)
	}
	f.observe(desk, id, linkv1.PreviewRunState_PREVIEW_RUN_STATE_RUNNING, "")
	if state, failure := f.state(id); state != lgtmv1.PreviewState_PREVIEW_STATE_RUNNING || failure != "" {
		t.Fatalf("A running report left %v %q.", state, failure)
	}

	opened, err := f.service.OpenPreview(t.Context(), connect.NewRequest(&lgtmv1.OpenPreviewRequest{Id: id}))
	if err != nil || !strings.Contains(opened.Msg.GetFrame().GetUrl(), "?lgtm_frame=") {
		t.Fatalf("The frame answered %v, %v.", opened, err)
	}
	frameID := opened.Msg.GetFrame().GetId()

	// Saving while disconnected must leave the process, definition and frame alone.
	f.link.online[desk] = false
	before := len(f.link.sent())
	change := &lgtmv1.SavePreviewRequest{Id: id, Name: "App", Command: "pnpm dev --open", Port: 5173}
	_, err = f.save(change)
	wantCode(t, err, connect.CodeFailedPrecondition, "Stop the preview before changing its command, port or machine.")
	list := f.list(place{projectID: "p1"})
	if len(list) != 1 || list[0].GetName() != "Website" || list[0].GetCommand() != "pnpm dev" ||
		list[0].GetState() != lgtmv1.PreviewState_PREVIEW_STATE_RUNNING {
		t.Fatalf("The refused save left %v.", list)
	}
	renamed, err := f.save(&lgtmv1.SavePreviewRequest{Id: id, Name: "App", Command: "pnpm dev", Port: 5173})
	if err != nil || renamed.GetName() != "App" || renamed.GetRunnerId() != desk || renamed.GetState() != lgtmv1.PreviewState_PREVIEW_STATE_RUNNING {
		t.Fatalf("The rename returned %v, %v.", renamed, err)
	}
	if _, ok := f.display.Owner(frameID); !ok || len(f.link.sent()) != before {
		t.Fatal("Saving closed the active frame or sent a command.")
	}
	f.link.online[desk] = true
	if _, err := f.service.StopPreview(t.Context(), connect.NewRequest(&lgtmv1.StopPreviewRequest{Id: id})); err != nil {
		t.Fatal(err)
	}
	sent = f.link.sent()
	if len(sent) != before+1 || sent[before].machineID != desk || sent[before].command.GetStopPreview().GetPreviewId() != id {
		t.Fatalf("Stop sent %v.", sent)
	}
	_, err = f.save(change)
	wantCode(t, err, connect.CodeFailedPrecondition, "Stop the preview before changing its command, port or machine.")
	f.observe(desk, id, linkv1.PreviewRunState_PREVIEW_RUN_STATE_STOPPED, "")
	changed, err := f.save(change)
	if err != nil || changed.GetCommand() != change.GetCommand() || changed.GetState() != lgtmv1.PreviewState_PREVIEW_STATE_STOPPED {
		t.Fatalf("The save after the stop report returned %v, %v.", changed, err)
	}
	// These reports belong to the old run, before the change on the same machine.
	for _, state := range []linkv1.PreviewRunState{
		linkv1.PreviewRunState_PREVIEW_RUN_STATE_STARTING, linkv1.PreviewRunState_PREVIEW_RUN_STATE_RUNNING,
	} {
		f.apply(func(ctx context.Context, tx *store.Tx) error {
			return f.service.applyObserved(ctx, tx, desk, &linkv1.Event{
				HappenedAt: renamed.GetStartedAt(),
				Report:     &linkv1.Event_PreviewObserved{PreviewObserved: &linkv1.PreviewObserved{PreviewId: id, State: state}},
			})
		})
	}
	if state, _ := f.state(id); state != lgtmv1.PreviewState_PREVIEW_STATE_STOPPED {
		t.Fatalf("Late reports moved the changed preview to %v.", state)
	}
	// The stop report closes frames asynchronously.
	deadline := time.Now().Add(2 * time.Second)
	for _, ok := f.display.Owner(frameID); ok; _, ok = f.display.Owner(frameID) {
		if time.Now().After(deadline) {
			t.Fatal("The frame of the stopped preview is still open.")
		}
		time.Sleep(time.Millisecond)
	}
	_, err = f.service.OpenPreview(t.Context(), connect.NewRequest(&lgtmv1.OpenPreviewRequest{Id: id}))
	wantCode(t, err, connect.CodeFailedPrecondition, "The preview is not running.")

	if err := start(); err != nil {
		t.Fatal(err)
	}
	sent = f.link.sent()
	if len(sent) != before+2 || sent[before+1].command.GetRunPreview().GetCommand() != change.GetCommand() {
		t.Fatalf("Restart sent %v.", sent)
	}
	f.observe(desk, id, linkv1.PreviewRunState_PREVIEW_RUN_STATE_RUNNING, "")
	if _, err := f.service.StopPreview(t.Context(), connect.NewRequest(&lgtmv1.StopPreviewRequest{Id: id})); err != nil {
		t.Fatal(err)
	}
	sent = f.link.sent()
	if stop := sent[len(sent)-1].command.GetStopPreview(); stop.GetPreviewId() != id || sent[len(sent)-1].machineID != desk {
		t.Fatalf("Stop sent %v.", sent[len(sent)-1])
	}
	if state, _ := f.state(id); state != lgtmv1.PreviewState_PREVIEW_STATE_RUNNING {
		t.Fatalf("Stop before the machine's report left %v, want running.", state)
	}
	f.observe(desk, id, linkv1.PreviewRunState_PREVIEW_RUN_STATE_STOPPED, "")
	if state, _ := f.state(id); state != lgtmv1.PreviewState_PREVIEW_STATE_STOPPED {
		t.Fatalf("A stopped preview is %v.", state)
	}

	// A machine whose stream is gone refuses a start, and a removed machine stops its previews.
	f.link.online[desk] = false
	wantCode(t, start(), connect.CodeUnavailable, "The machine is not connected.")
	f.link.online[desk] = true
	if err := start(); err != nil {
		t.Fatal(err)
	}
	f.apply(func(ctx context.Context, tx *store.Tx) error { return f.service.StopMachine(ctx, tx, desk) })
	if state, _ := f.state(id); state != lgtmv1.PreviewState_PREVIEW_STATE_STOPPED {
		t.Fatalf("A preview of a removed machine is %v.", state)
	}
}

func TestExpiredPreviewStopKeepsRepositoryBusy(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	const repositoryID = "0190a000-0000-7000-8000-0000000000cc"
	f.apply(func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, `
ALTER TABLE repositories ADD tracked boolean NOT NULL DEFAULT true, ADD removed boolean NOT NULL DEFAULT false;
ALTER TABLE projects ADD repository_id text;
CREATE TABLE repository_setups (repository_id text, state text);
CREATE TABLE terminals (state text, agent_id text, place_kind text, place_id text);
CREATE TABLE action_runs (repository_id text, state integer);
CREATE TABLE test_runs (repository_id text, finished_at timestamptz)`); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO repositories (id, main_branch) VALUES ($1, 'main')`, repositoryID); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `INSERT INTO repository_folders (id, repository_id, machine_id, resolved_path)
VALUES ('f2', $1, $2, '/work/store')`, repositoryID, laptop)
		return err
	})
	preview, err := f.save(&lgtmv1.SavePreviewRequest{RepositoryId: repositoryID, Name: "Shop", Command: "make run", Port: 8080, RunnerId: laptop})
	if err != nil {
		t.Fatal(err)
	}
	id := preview.GetId()
	if _, err := f.service.StartPreview(t.Context(), connect.NewRequest(&lgtmv1.StartPreviewRequest{Id: id})); err != nil {
		t.Fatal(err)
	}
	if sent := f.link.sent(); len(sent) != 1 || sent[0].machineID != laptop || sent[0].command.GetRunPreview().GetPreviewId() != id {
		t.Fatalf("Start sent %v.", sent)
	}
	f.observe(laptop, id, linkv1.PreviewRunState_PREVIEW_RUN_STATE_RUNNING, "")
	f.link.online[laptop] = false
	stop := func(key string) {
		t.Helper()
		req := connect.NewRequest(&lgtmv1.StopPreviewRequest{Id: id})
		req.Header().Set(store.RequestKeyHeader, key)
		if _, err := f.service.StopPreview(t.Context(), req); err != nil {
			t.Fatal(err)
		}
	}
	stop("offline-stop")
	sent := f.link.sent()
	if len(sent) != 2 || sent[1].machineID != laptop || sent[1].command.GetStopPreview().GetPreviewId() != id {
		t.Fatalf("Stop while disconnected sent %v.", sent)
	}
	// The offline command expires without the runner seeing it or sending a report.
	f.link.now = sent[1].expiresAt.Add(time.Second)
	projectService := projects.NewService(f.db, nil, nil, nil, nil, t.Context())
	untrack := func() error {
		req := connect.NewRequest(&lgtmv1.UntrackRepositoryRequest{RepositoryId: repositoryID})
		req.Header().Set(store.RequestKeyHeader, "untrack-with-preview")
		_, err := projectService.UntrackRepository(t.Context(), req)
		return err
	}
	wantCode(t, untrack(), connect.CodeFailedPrecondition, "A preview of the repository has not stopped.")

	f.link.online[laptop] = true
	if f.link.deliverable(1) {
		t.Fatal("The command should have expired while the machine was disconnected.")
	}
	stop("retry-stop")
	sent = f.link.sent()
	if len(sent) != 3 || sent[2].machineID != laptop || sent[2].command.GetStopPreview().GetPreviewId() != id || !f.link.deliverable(2) {
		t.Fatalf("The retry sent %v.", sent)
	}
	wantCode(t, untrack(), connect.CodeFailedPrecondition, "A preview of the repository has not stopped.")
	f.observe(laptop, id, linkv1.PreviewRunState_PREVIEW_RUN_STATE_STOPPED, "")
	if err := untrack(); err != nil {
		t.Fatalf("Repository removal after the preview stopped failed: %v.", err)
	}
}

// A frame's request reaches the machine as HttpExchange without the website's cookies, the hop
// headers or the frame's key, and the product's answer comes back. An answer that sets the
// session cookie, a preview that the machine does not hold and a body over 8 MiB are refused.
func TestFramePassesHTTP(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	site, err := f.save(&lgtmv1.SavePreviewRequest{ProjectId: "p1", Name: "Website", Command: "pnpm dev", Port: 5173})
	if err != nil {
		t.Fatal(err)
	}
	id := site.GetId()
	if _, err := f.service.StartPreview(t.Context(), connect.NewRequest(&lgtmv1.StartPreviewRequest{Id: id})); err != nil {
		t.Fatal(err)
	}
	f.observe(desk, id, linkv1.PreviewRunState_PREVIEW_RUN_STATE_RUNNING, "")
	opened, err := f.service.OpenPreview(t.Context(), connect.NewRequest(&lgtmv1.OpenPreviewRequest{Id: id}))
	if err != nil {
		t.Fatal(err)
	}
	address := opened.Msg.GetFrame().GetUrl()

	f.link.answer = func(req machinecalls.Request) (machinecalls.Result, error) {
		return machinecalls.Result{
			Reply: &linkv1.CallReply{Result: &linkv1.CallReply_HttpExchange{HttpExchange: &linkv1.HttpResponseHead{
				Status: 201, Headers: []*linkv1.HttpHeader{
					{Name: "Content-Type", Value: "text/html"}, {Name: "Set-Cookie", Value: "cart=1"},
					{Name: "Connection", Value: "close"}, {Name: "Content-Length", Value: "999"},
				},
			}}},
			Data: []byte("<p>shop</p>"),
		}, nil
	}
	req, _ := http.NewRequest(http.MethodPost, address+"&q=1", strings.NewReader("form=1"))
	req.Header.Set("Cookie", auth.CookieName+"=session; theme=dark")
	req.Header.Set("Keep-Alive", "timeout=5")
	req.Header.Set("X-Product", "yes")
	res, err := http.DefaultTransport.RoundTrip(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode != 201 || string(body) != "<p>shop</p>" || res.Header.Get("Content-Type") != "text/html" {
		t.Fatalf("The frame answered %d %q %v.", res.StatusCode, body, res.Header)
	}
	frameCookie := ""
	for _, c := range res.Cookies() {
		if strings.HasPrefix(c.Name, "lgtm_frame_") {
			frameCookie = c.Name + "=" + c.Value
		}
	}
	if frameCookie == "" {
		t.Fatalf("The first answer set no frame cookie: %v.", res.Cookies())
	}
	call := f.link.calls[0]
	exchange := call.Call.GetHttpExchange()
	if exchange.GetPreviewId() != id || exchange.GetMethod() != http.MethodPost || exchange.GetTarget() != "/?q=1" ||
		string(call.Upload) != "form=1" || call.Download != maxResponseBody {
		t.Fatalf("The machine received %v with the body %q.", exchange, call.Upload)
	}
	got := map[string]string{}
	for _, h := range exchange.GetHeaders() {
		got[h.GetName()] = h.GetValue()
	}
	if got["Cookie"] != "theme=dark" || got["X-Product"] != "yes" || got["Keep-Alive"] != "" {
		t.Fatalf("The machine received the headers %v.", got)
	}

	f.link.answer = func(machinecalls.Request) (machinecalls.Result, error) {
		return machinecalls.Result{Reply: &linkv1.CallReply{Result: &linkv1.CallReply_HttpExchange{HttpExchange: &linkv1.HttpResponseHead{
			Status: 200, Headers: []*linkv1.HttpHeader{{Name: "Set-Cookie", Value: auth.SecureCookieName + "=stolen"}},
		}}}, Data: []byte("x")}, nil
	}
	send := func(method string, payload []byte) (*http.Response, string) {
		req, _ := http.NewRequest(method, strings.Split(address, "?")[0], bytes.NewReader(payload))
		req.Header.Set("Cookie", frameCookie)
		res, err := http.DefaultTransport.RoundTrip(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		body, _ := io.ReadAll(res.Body)
		return res, string(body)
	}
	if res, body := send(http.MethodGet, nil); res.StatusCode != http.StatusBadGateway || len(res.Cookies()) != 0 {
		t.Fatalf("An answer that sets the session cookie came back as %d %q %v.", res.StatusCode, body, res.Cookies())
	}
	f.link.answer = func(machinecalls.Request) (machinecalls.Result, error) {
		return machinecalls.Result{Reply: &linkv1.CallReply{Result: &linkv1.CallReply_Error{Error: &linkv1.CallError{
			Kind: linkv1.CallErrorKind_CALL_ERROR_KIND_NOT_FOUND, Detail: "unknown preview"}}}}, nil
	}
	if res, body := send(http.MethodGet, nil); res.StatusCode != http.StatusBadGateway || !strings.Contains(body, "not running") {
		t.Fatalf("A preview that the machine does not hold answered %d %q.", res.StatusCode, body)
	}
	calls := len(f.link.calls)
	if res, _ := send(http.MethodPost, make([]byte, maxRequestBody+1)); res.StatusCode != http.StatusRequestEntityTooLarge || len(f.link.calls) != calls {
		t.Fatalf("A body over 8 MiB answered %d.", res.StatusCode)
	}
}
