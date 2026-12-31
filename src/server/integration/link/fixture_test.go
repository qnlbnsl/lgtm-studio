package linktest

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io/fs"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/runner/runnertest"
	"github.com/qnlbnsl/lgtm-studio/src/server/servertest"
)

// Each stack runs a server, runner, scripted agents and database work.
// Budget four processors for those roles. Even four full stacks contended
// with other packages on the large host, so keep at most three live.
type stackSlots chan struct{}

func newStackSlots(processors int) stackSlots {
	return make(stackSlots, min(3, max(1, processors/4)))
}

var pairedStacks = newStackSlots(runtime.GOMAXPROCS(0))

func (slots stackSlots) acquire(t *testing.T, ctx context.Context) error {
	t.Helper()
	if err := ctx.Err(); err != nil {
		return err
	}
	select {
	case slots <- struct{}{}:
		// Register first so the server, runners and database clean up before release.
		t.Cleanup(func() { <-slots })
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Take a slot after parallel subtests split. Holding one in the parent
// while a child waits for another could deadlock a single-slot host.
func startPairedServer(t *testing.T, options servertest.Options) *servertest.Server {
	t.Helper()
	ctx := t.Context()
	if deadline, ok := t.Deadline(); ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, beforeCleanup(time.Until(deadline)))
		defer cancel()
	}
	if err := pairedStacks.acquire(t, ctx); err != nil {
		t.Fatalf("Waiting for a paired server slot: %v", err)
	}
	return servertest.Start(t, options)
}

func beforeCleanup(remaining time.Duration) time.Duration {
	return max(0, remaining-min(5*time.Second, remaining/10))
}

// Go shares one deadline across the test binary. Allow a slow observation
// a share of the remaining time (one minute with 30 minutes left), without
// giving a single missing event the entire run. Preserve longer protocol
// waits when possible and leave time to tear down the stack.
func waitBudget(remaining, minimum time.Duration) time.Duration {
	return min(beforeCleanup(remaining), max(minimum, remaining/30))
}

func fixtureWait(t *testing.T, minimum time.Duration) time.Duration {
	if deadline, ok := t.Deadline(); ok {
		return waitBudget(time.Until(deadline), minimum)
	}
	return minimum
}

func fixtureContext(t *testing.T, minimum time.Duration) (context.Context, context.CancelFunc) {
	return context.WithTimeout(t.Context(), fixtureWait(t, minimum))
}

func requirePostgres(t *testing.T) {
	t.Helper()
	if os.Getenv("LGTM_TEST_POSTGRES") == "" {
		t.Skip("Set LGTM_TEST_POSTGRES through deploy/test/with-postgres.sh to run this combined link test.")
	}
}

func waitFor(t *testing.T, within time.Duration, description string, condition func() bool) {
	t.Helper()
	ctx, cancel := fixtureContext(t, within)
	defer cancel()
	ticks := time.NewTicker(25 * time.Millisecond)
	defer ticks.Stop()
	for !condition() {
		select {
		case <-ticks.C:
		case <-ctx.Done():
			t.Fatalf("Timed out waiting for %s.", description)
		}
	}
}

func receive[T any](t *testing.T, ch <-chan T, what string) T {
	t.Helper()
	select {
	case item := <-ch:
		return item
	case <-time.After(fixtureWait(t, 15*time.Second)):
		t.Fatalf("Timed out waiting for %s.", what)
		var zero T
		return zero
	}
}

type diagnostic struct {
	PreviewID string `json:"preview_id"`
	Message   string `json:"msg"`
	Code      string `json:"code"`
	Sequence  uint64 `json:"sequence"`
	Remedy    string `json:"message"`
}

type diagnostics struct {
	mu      sync.Mutex
	entries []diagnostic
	marker  string
	marked  bool
}

func (d *diagnostics) Write(p []byte) (int, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.marker != "" && strings.Contains(string(p), d.marker) {
		d.marked = true
	}
	var entry diagnostic
	if json.Unmarshal(p, &entry) == nil {
		d.entries = append(d.entries, entry)
	}
	return len(p), nil
}

func (d *diagnostics) has(message, code string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, entry := range d.entries {
		if entry.Message == message && entry.Code == code {
			return true
		}
	}
	return false
}

func (d *diagnostics) bufferedAfter(mark uint64) []uint64 {
	d.mu.Lock()
	defer d.mu.Unlock()
	var result []uint64
	for _, entry := range d.entries {
		if entry.Message == "link_event_buffered" && entry.Sequence > mark {
			result = append(result, entry.Sequence)
		}
	}
	return result
}

func (d *diagnostics) joinFailureCode() string {
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, entry := range d.entries {
		switch entry.Code {
		case "state_open_failed", "folder_refused", "store_failed", "identity_save_failed", "join_timeout", "join_failed",
			"frame_debug_enabled", "invalid_reply", "token_unknown", "token_refused", "origin_mismatch",
			"invalid_token", "server_key_mismatch":
			return entry.Code
		}
	}
	return "unrecognized"
}

// newClient returns the options of a runner with a disposable home. The home has a short name of its own instead
// of a t.TempDir, whose name holds the test's name: the agent supervisor's tools socket lies in the runner's state folder,
// a Unix socket address holds at most 107 bytes, and with a long test name a t.TempDir in the private temporary
// folder of TestMain made the socket fail on 2026-12-01.
func newClient(t *testing.T, logs *diagnostics) runnertest.Options {
	t.Helper()
	created, err := os.MkdirTemp("", "c")
	if err != nil {
		t.Fatal("Could not create the disposable runner home.")
	}
	t.Cleanup(func() {
		// An installed harness lies in read-only folders. A folder that stays holds memory, not disk.
		_ = filepath.WalkDir(created, func(path string, entry fs.DirEntry, err error) error {
			if err == nil && entry.IsDir() {
				_ = os.Chmod(path, 0o700)
			}
			return nil
		})
		if err := os.RemoveAll(created); err != nil {
			t.Errorf("Could not remove the disposable runner home: %v.", err)
		}
	})
	home, err := filepath.EvalSymlinks(created)
	if err != nil {
		t.Fatal("Could not resolve the disposable runner home.")
	}
	return runnertest.Options{
		StateDir: filepath.Join(home, "state"),
		Version:  "0.0.0-linktest",
		Stderr:   logs,
		Getenv: func(name string) string {
			if name == "HOME" {
				return home
			}
			return ""
		},
		ReconnectDelays: pairedReconnectDelays,
	}
}

// pairedReconnectDelays are the production reconnect delays of 1, 2, 4, 8 and 15 seconds, ten times shorter.
// Many paired cases cut a stream or lose a Welcome several times. With the production delays the waits
// alone took 36 seconds of one case of history effects, measured on 2026-11-29. No paired case proves the
// delays themselves; the runner's own tests do.
var pairedReconnectDelays = []time.Duration{
	100 * time.Millisecond, 200 * time.Millisecond, 400 * time.Millisecond, 800 * time.Millisecond, 1500 * time.Millisecond,
}

type runningRunner struct {
	cancel context.CancelFunc
	done   chan struct{}
	code   int
}

func startRunner(t *testing.T, opts runnertest.Options) *runningRunner {
	t.Helper()
	return startRunnerExpecting(t, opts, 0)
}

func startRunnerExpecting(t *testing.T, opts runnertest.Options, code int) *runningRunner {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	run := &runningRunner{cancel: cancel, done: make(chan struct{})}
	go func() {
		run.code = runnertest.Run(ctx, opts)
		close(run.done)
	}()
	t.Cleanup(func() {
		run.cancel()
		defer endKeepers(t, opts.StateDir)
		run.expectExit(t, code)
	})
	return run
}

// endKeepers ends the agents that the runner of stateDir left in keepers. Since stage 1, part 1
// (s1-surv-C1), every agent runs in a keeper that outlives its runner, so a stopped runner no
// longer ends its agents. Issue 1863 records keepers that tests left behind for hours.
func endKeepers(t *testing.T, stateDir string) {
	t.Helper()
	if runnertest.EndAgents(stateDir) != 0 {
		t.Error("Could not end the agents that the runner left in keepers.")
	}
}

func (r *runningRunner) stop(t *testing.T) {
	t.Helper()
	r.cancel()
	r.expectCleanExit(t)
}

func (r *runningRunner) expectCleanExit(t *testing.T) {
	t.Helper()
	r.expectExit(t, 0)
}

func (r *runningRunner) expectExit(t *testing.T, code int) {
	t.Helper()
	receive(t, r.done, "the runner to exit and release its state")
	if r.code != code {
		t.Fatalf("The runner exited with status %d, want %d.", r.code, code)
	}
}

func issueToken(t *testing.T, clients lgtmv1connect.RunnerServiceClient, address string) string {
	t.Helper()
	result, err := clients.CreateRunnerToken(t.Context(), connect.NewRequest(&webv1.CreateRunnerTokenRequest{}))
	if err != nil {
		t.Fatal("Could not issue a fixture enrollment token.")
	}
	token := result.Msg.GetToken()
	if address == result.Msg.GetAddress() {
		return token
	}
	return relayToken(t, token, address)
}

func relayToken(t *testing.T, token, address string) string {
	t.Helper()
	// The relay listens on a different loopback port. Keep the issued secret and key pin.
	const prefix = "lgtm1_"
	wire, err := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(token, prefix))
	var decoded linkv1.JoinToken
	if err != nil || !strings.HasPrefix(token, prefix) || proto.Unmarshal(wire, &decoded) != nil {
		t.Fatal("Could not read the fixture token for the loopback relay.")
	}
	decoded.Address = address
	wire, err = proto.Marshal(&decoded)
	if err != nil {
		t.Fatal("Could not encode the fixture token for the loopback relay.")
	}
	return prefix + base64.RawURLEncoding.EncodeToString(wire)
}

func join(t *testing.T, clients lgtmv1connect.RunnerServiceClient, opts runnertest.Options, address string) string {
	t.Helper()
	return joinWithToken(t, opts, address, issueToken(t, clients, address))
}

func joinWithToken(t *testing.T, opts runnertest.Options, address, token string) string {
	t.Helper()
	ctx, cancel := fixtureContext(t, 20*time.Second)
	defer cancel()
	if runnertest.Join(ctx, opts, address, token) != nil {
		t.Fatalf("The real runner did not complete enrollment (%s).", opts.Stderr.(*diagnostics).joinFailureCode())
	}
	return readIdentity(t, opts).MachineID
}

type savedIdentity struct {
	MachineID       string `json:"machineId"`
	RunnerPublicKey []byte `json:"runnerPublicKey"`
	ServerPublicKey []byte `json:"serverPublicKey"`
}

func readIdentity(t *testing.T, opts runnertest.Options) savedIdentity {
	t.Helper()
	path := filepath.Join(opts.StateDir, "identity.json")
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0o600 {
		t.Fatal("The runner did not save one private identity file.")
	}
	body, err := os.ReadFile(path)
	var saved savedIdentity
	if err != nil || json.Unmarshal(body, &saved) != nil || saved.MachineID == "" {
		t.Fatal("Could not read the enrolled machine identity.")
	}
	return saved
}

func approve(t *testing.T, clients lgtmv1connect.RunnerServiceClient, id, name string) {
	t.Helper()
	if _, err := clients.ApproveRunner(t.Context(), connect.NewRequest(&webv1.ApproveRunnerRequest{Id: id, Name: name})); err != nil {
		t.Fatal("The website service did not approve the machine.")
	}
}

func remove(t *testing.T, clients lgtmv1connect.RunnerServiceClient, id string) {
	t.Helper()
	if _, err := clients.RemoveRunner(t.Context(), connect.NewRequest(&webv1.RemoveRunnerRequest{Id: id})); err != nil {
		t.Fatal("The website service did not remove the machine.")
	}
}

func snapshot(t *testing.T, clients lgtmv1connect.RunnerServiceClient) ([]*webv1.Runner, bool) {
	// The first authorized request after a restart may need to derive the session binding.
	ctx, cancel := fixtureContext(t, 5*time.Second)
	defer cancel()
	return runnerSnapshot(ctx, clients)
}

func runnerSnapshot(ctx context.Context, clients lgtmv1connect.RunnerServiceClient) ([]*webv1.Runner, bool) {
	watch, err := clients.WatchRunners(ctx, connect.NewRequest(&webv1.WatchRunnersRequest{}))
	if err != nil {
		return nil, false
	}
	defer watch.Close()
	if !watch.Receive() || watch.Msg().GetAll() == nil {
		return nil, false
	}
	return watch.Msg().GetAll().GetRunners(), true
}

func waitForClient(t *testing.T, clients lgtmv1connect.RunnerServiceClient, id string, state webv1.RunnerState) *webv1.Runner {
	t.Helper()
	ctx, cancel := fixtureContext(t, 29*time.Second)
	defer cancel()
	ticks := time.NewTicker(25 * time.Millisecond)
	defer ticks.Stop()
	for {
		rows, _ := runnerSnapshot(ctx, clients)
		for _, row := range rows {
			if row.GetId() == id && row.GetState() == state {
				return row
			}
		}
		select {
		case <-ticks.C:
		case <-ctx.Done():
			t.Fatalf("Timed out waiting for the machine to reach %s in WatchRunners.", state)
		}
	}
}

func openObserver(t *testing.T, server *servertest.Server) *pgx.Conn {
	t.Helper()
	env := server.Environment()
	password, err := os.ReadFile(env["LGTM_POSTGRES_PASSWORD_FILE"])
	if err != nil {
		t.Fatal("Could not read the disposable database credential.")
	}
	dsn := url.URL{
		Scheme:   "postgresql",
		Host:     net.JoinHostPort(env["LGTM_POSTGRES_HOST"], env["LGTM_POSTGRES_PORT"]),
		User:     url.UserPassword(env["LGTM_POSTGRES_USER"], strings.TrimSuffix(string(password), "\n")),
		Path:     "/" + env["LGTM_POSTGRES_DATABASE"],
		RawQuery: "sslmode=disable",
	}
	if host := env["LGTM_POSTGRES_HOST"]; strings.HasPrefix(host, "/") {
		dsn.Host = ""
		dsn.RawQuery += "&host=" + url.QueryEscape(host) + "&port=" + env["LGTM_POSTGRES_PORT"]
	}
	ctx, cancel := fixtureContext(t, 5*time.Second)
	defer cancel()
	db, err := pgx.Connect(ctx, dsn.String())
	if err != nil {
		t.Fatal("Could not open the independent PostgreSQL observer.")
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), fixtureWait(t, 5*time.Second))
		defer cancel()
		_ = db.Close(ctx)
	})
	return db
}

func execute(t *testing.T, db *pgx.Conn, statement string, args ...any) {
	t.Helper()
	ctx, cancel := fixtureContext(t, 5*time.Second)
	defer cancel()
	if _, err := db.Exec(ctx, statement, args...); err != nil {
		t.Fatal("The disposable database could not execute a test statement.")
	}
}

func scalar[T any](t *testing.T, db *pgx.Conn, statement string, args ...any) T {
	t.Helper()
	ctx, cancel := fixtureContext(t, 5*time.Second)
	defer cancel()
	var value T
	if err := db.QueryRow(ctx, statement, args...).Scan(&value); err != nil {
		t.Fatal("The database observer could not read a test value.")
	}
	return value
}

// parallel runs a paired case side by side with the other cases of its group. Every paired case starts its own
// server with its own database, its own relay on a loopback port that the system picks, and its own client state
// under t.TempDir, so no case shares a port, a path or a global with another. A case that sets the environment
// with t.Setenv cannot use it.
func parallel(run func(*testing.T)) func(*testing.T) {
	return func(t *testing.T) {
		t.Parallel()
		run(t)
	}
}

// limitAgents changes only the capacity advertised to the server in this
// disposable fixture. The runner continues to enforce its local ceiling.
func (f *lifecycleFixture) limitAgents(t *testing.T, limit uint32) {
	t.Helper()
	raw := scalar[[]byte](t, f.db, "SELECT facts FROM machines WHERE id=$1", f.id)
	var facts linkv1.Facts
	if err := proto.Unmarshal(raw, &facts); err != nil {
		t.Fatal(err)
	}
	facts.AgentLimit = limit
	updated, err := proto.Marshal(&facts)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.db.Exec(t.Context(), "UPDATE machines SET facts=$2 WHERE id=$1", f.id, updated); err != nil {
		t.Fatal(err)
	}
	waitFor(t, sprintSixWait, "the runner's advertised capacity", func() bool {
		return waitForClient(t, f.page, f.id, webv1.RunnerState_RUNNER_STATE_ONLINE).GetAgentLimit() == limit
	})
}

// quietMachine reports an available worker pool in this disposable
// database. The fixture can exercise workflow limits independently of
// contention with other tests on the host running the suite.
func (f *lifecycleFixture) quietMachine(t *testing.T) {
	t.Helper()
	tag, err := f.db.Exec(t.Context(), "UPDATE link_connections SET cpu_percent=10,memory_percent=20,disk_pressure_percent=0,worker_cores=32,resource_window=32,load_at=clock_timestamp() WHERE machine_id=$1", f.id)
	if err != nil || tag.RowsAffected() != 1 {
		t.Fatalf("Cannot set the test machine load (%v): %v", tag, err)
	}
}
