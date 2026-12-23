package projects_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"path"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
)

const (
	repositoryCreationInvalidName = "The repository name is invalid."
	repositoryNameReserved        = "A repository on a machine cannot be named merges or worktrees."
	repositoryCreationInvalidPath = "The folder path cannot be used."
	repositoryCreationUnknown     = "The outcome of the folder request is unknown."
)

// repositoryRootDouble provides the staged current-stream read. Presence and enqueue still use Link.
type repositoryRootDouble struct {
	*link.State
	machine       string
	root          string
	fresh         bool
	checkPresence func(context.Context)
}

func (d *repositoryRootDouble) Presence(ctx context.Context, q machines.Querier, ids []string) (map[string]machines.Presence, error) {
	if d.checkPresence != nil {
		d.checkPresence(ctx)
	}
	return d.State.Presence(ctx, q, ids)
}

func (d *repositoryRootDouble) CurrentRepositoryRoot(_ context.Context, _ *store.Tx, machine string) (string, error) {
	if !d.fresh || machine != d.machine {
		return "", nil
	}
	return d.root, nil
}

type createRepositoryCall struct {
	key, machine, name string
}

func (c createRepositoryCall) run(ctx context.Context, s *projects.Service, keys ...string) operationResult {
	req := connect.NewRequest(&webv1.CreateRepositoryRequest{RunnerId: c.machine, Name: c.name})
	for _, key := range keys {
		req.Header().Add(store.RequestKeyHeader, key)
	}
	return runCreateRepository(ctx, s, req)
}

func runCreateRepository(ctx context.Context, s *projects.Service, req *connect.Request[webv1.CreateRepositoryRequest]) operationResult {
	res, err := s.CreateRepository(ctx, req)
	if res == nil || res.Msg == nil {
		return operationResult{err: err}
	}
	return operationResult{reply: res.Msg, err: err}
}

func (c createRepositoryCall) start(t *testing.T, ctx context.Context, s *projects.Service) *storetest.Task[operationResult] {
	t.Helper()
	return storetest.Start(t, func() operationResult { return c.run(ctx, s, c.key) })
}

type createRepositoryAdmission struct {
	operationID, commandID string
}

func awaitCreateRepository(t *testing.T, f *operationFixture, call createRepositoryCall, root string, task *storetest.Task[operationResult]) createRepositoryAdmission {
	t.Helper()
	var admission createRepositoryAdmission
	storetest.Poll(t, "the creation operation, command and receipt committing together", func() bool {
		var found bool
		admission, found = readCreateRepository(t, f, call, root)
		if !found {
			select {
			case <-task.Done():
				t.Fatal("The call returned before committing its creation operation, command and held receipt.")
			default:
			}
		}
		return found
	})
	return admission
}

func readCreateRepository(t *testing.T, f *operationFixture, call createRepositoryCall, root string) (createRepositoryAdmission, bool) {
	t.Helper()
	var admission createRepositoryAdmission
	var correctOperation, pending, held bool
	var payload, receipt, principal, digest []byte
	var version int16
	err := f.observer.QueryRow(t.Context(), `
SELECT o.id, o.command_id,
       o.kind = 'create' AND o.machine_id = $2 AND o.target_repository_id IS NULL
       AND o.requested_name IS NOT DISTINCT FROM $3 AND o.expected_root IS NOT DISTINCT FROM $4
       AND o.state = 'open' AND o.reply IS NULL AND o.failure IS NULL
       AND o.retention_started_at IS NULL AND o.deferred_outcome IS NULL,
       c.action = 'make_repository' AND c.machine_id = o.machine_id
       AND c.expires_at - c.created_at = interval '20 seconds'
       AND c.outcome IS NULL AND c.attempt = 1 AND c.sent_stream_id IS NULL AND NOT c.dispatched,
       c.payload, r.held, r.reply, r.principal_hash, r.request_hash, r.fingerprint_version
FROM folder_operations o
JOIN link_commands c ON c.id = o.command_id
JOIN receipts r ON r.request_key = o.request_key
WHERE o.request_key = $1`, call.key, call.machine, call.name, root).
		Scan(&admission.operationID, &admission.commandID, &correctOperation, &pending,
			&payload, &held, &receipt, &principal, &digest, &version)
	if errors.Is(err, pgx.ErrNoRows) {
		return createRepositoryAdmission{}, false
	}
	if err != nil {
		t.Fatal("The observer could not read the committed creation admission.")
	}
	if !correctOperation {
		t.Error("The open creation did not preserve the exact requested name, current root and machine.")
	}
	var command linkv1.Command
	want := &linkv1.Command{Action: &linkv1.Command_MakeRepository{MakeRepository: &linkv1.MakeRepository{
		OperationId: admission.operationID, Name: call.name, ExpectedRoot: root,
	}}}
	if !pending || proto.Unmarshal(payload, &command) != nil || !proto.Equal(&command, want) {
		t.Error("The queued 20-second creation command did not carry the exact operation, name and current root.")
	}
	if !operationUUID.MatchString(admission.operationID) || !operationUUID.MatchString(admission.commandID) ||
		!held || !bytes.Equal(receipt, []byte(admission.operationID)) || version != 1 {
		t.Error("The held version-one receipt must contain only the saved operation identifier.")
	}
	wantPrincipal := sha256.Sum256([]byte("owner"))
	wantDigest := operationRequestHash(lgtmv1connect.ProjectServiceCreateRepositoryProcedure, []string{call.machine, call.name})
	if !bytes.Equal(principal, wantPrincipal[:]) || !bytes.Equal(digest, wantDigest[:]) {
		t.Error("The creation receipt did not use the owner, procedure and exact decoded fields.")
	}
	return admission, true
}

func saveCreateRepositoryReply(t *testing.T, f *operationFixture, admission createRepositoryAdmission, machine, name, root string) []byte {
	t.Helper()
	folder := &webv1.RepositoryFolder{
		Id: projectMigrationID(t), RunnerId: machine, ResolvedPath: path.Join(root, name),
	}
	reply := &webv1.CreateRepositoryResponse{
		Repository: &webv1.Repository{
			Id: projectMigrationID(t), Name: name, MainBranch: "main", Folders: []*webv1.RepositoryFolder{folder},
		},
		Folder: folder,
	}
	// Keep an unknown field to detect a replay that reconstructs the response.
	reply.ProtoReflect().SetUnknown(protowire.AppendVarint(protowire.AppendTag(nil, 88, protowire.VarintType), 42))
	data, err := proto.Marshal(reply)
	if err != nil {
		t.Fatal("The fixture could not encode the stored creation reply.")
	}
	tag, err := f.observer.Exec(t.Context(), `
UPDATE folder_operations
SET state = 'succeeded', reply = $2, failure = NULL,
    retention_started_at = COALESCE(retention_started_at, clock_timestamp())
WHERE id = $1 AND command_id = $3 AND state IN ('open', 'unknown')`, admission.operationID, data, admission.commandID)
	if err != nil || tag.RowsAffected() != 1 {
		t.Fatal("The fixture could not save the creation reply on the original operation.")
	}
	return data
}

func TestCreateRepositoryAdmission(t *testing.T) {
	t.Parallel()
	t.Run("RequestRefusals", testCreateRepositoryRequestRefusals)
	t.Run("CurrentRoot", testCreateRepositoryCurrentRoot)
	t.Run("PathBoundaries", testCreateRepositoryPathBoundaries)
	t.Run("OperationInsertRollback", testCreateRepositoryInsertRollback)
}

func testCreateRepositoryRequestRefusals(t *testing.T) {
	t.Parallel()
	f := newOperationFixture(t)
	root := &repositoryRootDouble{State: f.state, machine: f.machine, root: "/workspace/new", fresh: true}
	s := f.service(t, f.db, root)
	key := projectMigrationID(t)
	valid := createRepositoryCall{key: key, machine: f.machine, name: "Work-1_v2.git"}
	t.Run("UnapprovedMachine", func(t *testing.T) {
		// Serial. The cases share the project fixture and its database.
		requireOperationRefusal(t, valid.run(t.Context(), s, key), connect.CodeUnavailable, operationUnavailable)
	})
	f.approve(t)

	for _, tc := range []struct{ label, name string }{
		{"EmptyName", ""}, {"CurrentDirectory", "."}, {"ParentDirectory", ".."},
		{"Slash", "child/repo"}, {"Backslash", "child\\repo"}, {"Space", "two words"},
		{"Unicode", "caf\u00e9"}, {"ZeroByteName", "bad\x00name"}, {"TooLongName", strings.Repeat("a", 129)},
	} {
		t.Run(tc.label, func(t *testing.T) {
			// Serial. The cases share the project fixture and its database.
			call := createRepositoryCall{key: key, machine: f.machine, name: tc.name}
			requireOperationRefusal(t, call.run(t.Context(), s, key), connect.CodeInvalidArgument, repositoryCreationInvalidName)
		})
	}
	// The runner keeps the temporary worktrees of merges and the worktrees of agents in these
	// folders of its repositories folder (m3 of the second conformance review of repositories in
	// full). A macOS file system ignores case, so every case is refused.
	for _, name := range []string{"merges", "worktrees", "Merges", "WORKTREES"} {
		t.Run("Reserved"+name, func(t *testing.T) {
			// Serial. The cases share the project fixture and its database.
			call := createRepositoryCall{key: key, machine: f.machine, name: name}
			requireOperationRefusal(t, call.run(t.Context(), s, key), connect.CodeInvalidArgument, repositoryNameReserved)
		})
	}
	for _, tc := range []struct {
		label string
		keys  []string
	}{
		{"MissingKey", nil}, {"EmptyKey", []string{""}}, {"DuplicateKey", []string{key, key}},
		{"ZeroByteKey", []string{"fixture\x00key"}}, {"TooLongKey", []string{strings.Repeat("a", 257)}},
	} {
		t.Run(tc.label, func(t *testing.T) {
			// Serial. The cases share the project fixture and its database.
			requireOperationRefusal(t, valid.run(t.Context(), s, tc.keys...), connect.CodeInvalidArgument, operationInvalidKey)
		})
	}
	for _, tc := range []struct{ label, machine string }{
		{"MalformedMachine", "broken-id"},
		{"UppercaseMachine", "019AE900-0000-7aba-8000-000000000000"},
		{"WrongMachineVersion", "019ae900-0000-4aba-8000-000000000000"},
		{"WrongMachineVariant", "019ae900-0000-7aba-7000-000000000000"},
	} {
		t.Run(tc.label, func(t *testing.T) {
			// Serial. The cases share the project fixture and its database.
			call := valid
			call.machine = tc.machine
			requireOperationRefusal(t, call.run(t.Context(), s, key), connect.CodeInvalidArgument, operationInvalidInput)
		})
	}
	t.Run("MissingMachine", func(t *testing.T) {
		// Serial. The cases share the project fixture and its database.
		missing := valid
		missing.machine = projectMigrationID(t)
		requireOperationRefusal(t, missing.run(t.Context(), s, key), connect.CodeNotFound, operationUnknown)
	})
	f.disconnect(t)
	t.Run("DisconnectedMachine", func(t *testing.T) {
		// Serial. The cases share the project fixture and its database.
		requireOperationRefusal(t, valid.run(t.Context(), s, key), connect.CodeUnavailable, operationUnavailable)
	})
	f.requireCounts(t, operationCounts{})
}

func testCreateRepositoryCurrentRoot(t *testing.T) {
	t.Parallel()
	f := newOperationFixture(t)
	f.approve(t)
	root := &repositoryRootDouble{State: f.state, machine: f.machine, root: "/workspace/retained"}
	s := f.service(t, f.db, root)
	call := createRepositoryCall{key: projectMigrationID(t), machine: f.machine, name: "New-1_Work.repo"}

	t.Run("RetainedFacts", func(t *testing.T) {
		// Serial. The cases share the project fixture and its database.
		requireOperationRefusal(t, call.run(t.Context(), s, call.key), connect.CodeFailedPrecondition, repositoryCreationInvalidPath)
		f.requireCounts(t, operationCounts{})
	})
	t.Run("UnsafeRoot", func(t *testing.T) {
		// Serial. The cases share the project fixture and its database.
		root.fresh = true
		for _, tc := range []struct{ label, root string }{
			{"Relative", "workspace/repositories"}, {"Traversal", "/workspace/../repositories"},
			{"DoubleSlash", "/workspace//repositories"}, {"TrailingSlash", "/workspace/repositories/"},
			{"ZeroByte", "/workspace/\x00repositories"}, {"InvalidUTF8", "/workspace/\xff"},
		} {
			t.Run(tc.label, func(t *testing.T) {
				// Serial. The cases share the project fixture and its database.
				root.root = tc.root
				requireOperationRefusal(t, call.run(t.Context(), s, call.key), connect.CodeFailedPrecondition, repositoryCreationInvalidPath)
				f.requireCounts(t, operationCounts{})
			})
		}
	})
	t.Run("FreshReplacementRoot", func(t *testing.T) {
		// Serial. The cases share the project fixture and its database.
		root.root, root.fresh = "/workspace/replacement", true
		probe, err := pgx.ConnectConfig(t.Context(), f.config.ConnConfig.Copy())
		if err != nil {
			t.Fatal("The machine lock observer could not connect.")
		}
		t.Cleanup(func() {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_ = probe.Close(ctx)
		})
		lockChecked := make(chan struct{}, 1)
		checkedRoot := *root
		checkedRoot.checkPresence = func(ctx context.Context) {
			var id string
			err := probe.QueryRow(ctx, "SELECT id FROM machines WHERE id = $1 FOR UPDATE NOWAIT", f.machine).Scan(&id)
			var lockErr *pgconn.PgError
			if !errors.As(err, &lockErr) || lockErr.Code != "55P03" {
				t.Error("The machine row must already be locked when creation checks Link presence.")
			}
			select {
			case lockChecked <- struct{}{}:
			default:
			}
		}
		task := call.start(t, t.Context(), f.service(t, f.db, &checkedRoot))
		admission := awaitCreateRepository(t, f, call, root.root, task)
		select {
		case <-lockChecked:
		default:
			t.Error("The fresh creation did not check Link presence.")
		}
		want := saveCreateRepositoryReply(t, f, admission, f.machine, call.name, root.root)
		requireOperationReply(t, task.Wait(t), want)
		f.requireCounts(t, operationCounts{1, 1, 1, 1})
	})
	t.Run("FreshAbsentRoot", func(t *testing.T) {
		// Serial. The cases share the project fixture and its database.
		root.root, root.fresh = "", true
		fresh := call
		fresh.key = projectMigrationID(t)
		requireOperationRefusal(t, fresh.run(t.Context(), s, fresh.key), connect.CodeFailedPrecondition, repositoryCreationInvalidPath)
		f.requireCounts(t, operationCounts{1, 1, 1, 1})
	})
}

func testCreateRepositoryPathBoundaries(t *testing.T) {
	t.Parallel()
	f := newOperationFixture(t)
	f.approve(t)
	root := &repositoryRootDouble{State: f.state, machine: f.machine, fresh: true}
	s := f.service(t, f.db, root)
	name := strings.Repeat("a", 128)
	call := createRepositoryCall{key: strings.Repeat("k", 256), machine: f.machine, name: name}

	root.root = "/" + strings.Repeat("a", 8192-len(name)-1)
	t.Run("OneByteOver", func(t *testing.T) {
		// Serial. The cases share the project fixture and its database.
		requireOperationRefusal(t, call.run(t.Context(), s, call.key), connect.CodeFailedPrecondition, repositoryCreationInvalidPath)
		f.requireCounts(t, operationCounts{})
	})

	root.root = root.root[:len(root.root)-1]
	t.Run("AtLimit", func(t *testing.T) {
		// Serial. The cases share the project fixture and its database.
		task := call.start(t, t.Context(), s)
		admission := awaitCreateRepository(t, f, call, root.root, task)
		want := saveCreateRepositoryReply(t, f, admission, f.machine, name, root.root)
		requireOperationReply(t, task.Wait(t), want)
		f.requireCounts(t, operationCounts{1, 1, 1, 1})
	})
}

func testCreateRepositoryInsertRollback(t *testing.T) {
	t.Parallel()
	f := newOperationFixture(t)
	f.approve(t)
	root := &repositoryRootDouble{State: f.state, machine: f.machine, root: "/workspace/new", fresh: true}
	s := f.service(t, f.db, root)
	call := createRepositoryCall{key: projectMigrationID(t), machine: f.machine, name: "rollback"}
	storetest.Exec(t, f.observer, `
CREATE SEQUENCE creation_insert_reached;
CREATE FUNCTION refuse_creation_insert() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF EXISTS (SELECT FROM link_commands WHERE id = NEW.command_id AND action = 'make_repository') THEN
        PERFORM nextval('creation_insert_reached');
    END IF;
    RAISE EXCEPTION 'Synthetic creation insertion fault.' USING ERRCODE = '23514';
END;
$$;
CREATE TRIGGER refuse_creation_insert BEFORE INSERT ON folder_operations
FOR EACH ROW WHEN (NEW.kind = 'create') EXECUTE FUNCTION refuse_creation_insert();`)
	requireOperationRefusal(t, call.run(t.Context(), s, call.key), connect.CodeUnavailable, operationDatabase)
	if !storetest.Scalar[bool](t, f.observer, "SELECT is_called FROM creation_insert_reached") {
		t.Error("The insertion fault did not observe the creation command in the write.")
	}
	f.requireCounts(t, operationCounts{})

	storetest.Exec(t, f.observer, "DROP TRIGGER refuse_creation_insert ON folder_operations")
	task := call.start(t, t.Context(), s)
	admission := awaitCreateRepository(t, f, call, root.root, task)
	want := saveCreateRepositoryReply(t, f, admission, f.machine, call.name, root.root)
	requireOperationReply(t, task.Wait(t), want)
	f.requireCounts(t, operationCounts{1, 1, 1, 1})
}

func TestCreateRepositoryReplay(t *testing.T) {
	t.Parallel()
	f := newOperationFixture(t)
	f.approve(t)
	const originalRoot = "/workspace/original"
	root := &repositoryRootDouble{State: f.state, machine: f.machine, root: originalRoot, fresh: true}
	s := f.service(t, f.db, root)
	call := createRepositoryCall{key: projectMigrationID(t), machine: f.machine, name: "Original"}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	first := call.start(t, ctx, s)
	admission := awaitCreateRepository(t, f, call, originalRoot, first)
	requireOperationRefusal(t, first.Wait(t), connect.CodeDeadlineExceeded, operationDeadline)
	got, open := readCreateRepository(t, f, call, originalRoot)
	if !open || got != admission {
		t.Fatal("The shorter caller deadline changed the open operation or its command.")
	}
	f.requireCounts(t, operationCounts{1, 1, 1, 1})
	f.db.Close()

	// Observe the server's polling deadline at the first read-only transaction.
	// This also witnesses that the call waits outside the admission write.
	type waitObservation struct{ at, deadline time.Time }
	waits := make(chan waitObservation, 1)
	config := f.config.Copy()
	config.ConnConfig.Tracer = operationQueryTrace(func(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryStartData) {
		sql := strings.ToLower(data.SQL)
		if strings.HasPrefix(sql, "begin ") && strings.Contains(sql, "read only") {
			deadline, _ := ctx.Deadline()
			select {
			case waits <- waitObservation{time.Now(), deadline}:
			default:
			}
		}
	})
	db := openOperationStore(t, config)
	f.db = db
	s = f.service(t, db, root)

	root.fresh = false
	before := time.Now()
	replay := call.start(t, t.Context(), s)
	var wait waitObservation
	select {
	case wait = <-waits:
	case <-replay.Done():
		t.Fatal("The replay returned before waiting on the stored open operation while the root was stale.")
	case <-time.After(storetest.ObservationTimeout):
		t.Fatal("The observer did not see the replay enter its read-only wait.")
	}
	if wait.deadline.Before(before.Add(25*time.Second)) || wait.deadline.After(wait.at.Add(25*time.Second)) {
		t.Error("The open replay did not get a 25-second server wait deadline.")
	}
	got, open = readCreateRepository(t, f, call, originalRoot)
	if !open || got != admission {
		t.Fatal("The open replay changed the operation or its command.")
	}
	f.requireCounts(t, operationCounts{1, 1, 1, 1})

	// Report and cutoff application are built separately. Seed their durable result.
	tag, err := f.observer.Exec(t.Context(), `
UPDATE folder_operations SET state = 'unknown', failure = 'unknown', retention_started_at = clock_timestamp()
WHERE id = $1 AND command_id = $2 AND state = 'open'`, admission.operationID, admission.commandID)
	if err != nil || tag.RowsAffected() != 1 {
		t.Fatal("The fixture could not mark the original creation outcome unknown.")
	}
	requireOperationRefusal(t, replay.Wait(t), connect.CodeDeadlineExceeded, repositoryCreationUnknown)
	unknownReplay := call.start(t, t.Context(), s)
	requireOperationRefusal(t, unknownReplay.Wait(t), connect.CodeDeadlineExceeded, repositoryCreationUnknown)

	want := saveCreateRepositoryReply(t, f, admission, f.machine, call.name, originalRoot)
	root.root, root.fresh = "/workspace/replacement", true
	requireOperationReply(t, call.run(t.Context(), s, call.key), want)
	f.requireCounts(t, operationCounts{1, 1, 1, 1})

	f.disconnect(t)
	req := connect.NewRequest(&webv1.CreateRepositoryRequest{RunnerId: call.machine, Name: call.name})
	req.Header().Set(store.RequestKeyHeader, call.key)
	req.Header().Set("Cookie", auth.CookieName+"=synthetic-replay-cookie")
	req.Msg.ProtoReflect().SetUnknown(protowire.AppendVarint(protowire.AppendTag(nil, 88, protowire.VarintType), 42))
	requireOperationReply(t, runCreateRepository(t.Context(), s, req), want)

	changed := call
	changed.name = "original"
	requireOperationRefusal(t, changed.run(t.Context(), s, call.key), connect.CodeAlreadyExists, operationConflict)
	changed = call
	changed.machine = projectMigrationID(t)
	requireOperationRefusal(t, changed.run(t.Context(), s, call.key), connect.CodeAlreadyExists, operationConflict)
	inspect := operationCall{machine: call.machine, path: "/workspace/original/Original"}
	requireOperationRefusal(t, inspect.run(t.Context(), s, call.key), connect.CodeAlreadyExists, operationConflict)
	f.requireCounts(t, operationCounts{1, 1, 1, 1})
}

// TestCreateRepositoryOpenReplayOffline retries an open creation after its machine has disconnected.
// The retry with the original key waits on the original operation instead of asking for the machine.
func TestCreateRepositoryOpenReplayOffline(t *testing.T) {
	t.Parallel()
	f := newOperationFixture(t)
	f.approve(t)
	const originalRoot = "/workspace/offline"
	root := &repositoryRootDouble{State: f.state, machine: f.machine, root: originalRoot, fresh: true}
	call := createRepositoryCall{key: projectMigrationID(t), machine: f.machine, name: "Offline"}
	ctx, cancel := context.WithCancel(t.Context())
	first := call.start(t, ctx, f.service(t, f.db, root))
	admission := awaitCreateRepository(t, f, call, originalRoot, first)
	cancel()
	if result := first.Wait(t); result.err == nil || result.reply != nil {
		t.Fatal("The cancelled first call returned a reply for an open creation.")
	}
	f.disconnect(t)

	// Observe the replay's first read-only transaction, which is its wait on the stored operation.
	waits := make(chan struct{}, 1)
	config := f.config.Copy()
	config.ConnConfig.Tracer = operationQueryTrace(func(_ context.Context, _ *pgx.Conn, data pgx.TraceQueryStartData) {
		sql := strings.ToLower(data.SQL)
		if strings.HasPrefix(sql, "begin ") && strings.Contains(sql, "read only") {
			select {
			case waits <- struct{}{}:
			default:
			}
		}
	})
	replay := call.start(t, t.Context(), f.service(t, openOperationStore(t, config), root))
	select {
	case <-waits:
	case <-replay.Done():
		t.Fatal("The replay returned before waiting on the open operation while the machine was offline.")
	case <-time.After(storetest.ObservationTimeout):
		t.Fatal("The observer did not see the replay enter its read-only wait.")
	}
	if got, open := readCreateRepository(t, f, call, originalRoot); !open || got != admission {
		t.Fatal("The offline replay changed the open operation or its command.")
	}
	f.requireCounts(t, operationCounts{1, 1, 1, 1})
	select {
	case <-replay.Done():
		t.Fatal("The replay ended while the original operation was still open.")
	default:
	}

	want := saveCreateRepositoryReply(t, f, admission, f.machine, call.name, originalRoot)
	requireOperationReply(t, replay.Wait(t), want)
	f.requireCounts(t, operationCounts{1, 1, 1, 1})
}
