package link

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1/linkv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/sessionrecovery"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
)

type backupTestKeys map[string][]byte

func (k backupTestKeys) ReadSecret(_ context.Context, name string) ([]byte, bool, error) {
	b, ok := k[name]
	return bytes.Clone(b), ok, nil
}
func (k backupTestKeys) WriteSecret(_ context.Context, name string, data []byte) error {
	k[name] = bytes.Clone(data)
	return nil
}
func TestNativeBackupKeyAndSnapshotBinding(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	s := &Service{backupKeys: backupTestKeys{}}
	first, err := s.sessionCipher(ctx, "first", true)
	if err != nil {
		t.Fatal(err)
	}
	record := first.Seal(nil, nil, []byte("session"), []byte("snapshot"))
	same, err := s.sessionCipher(ctx, "first", false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := same.Open(nil, nil, record, []byte("snapshot")); err != nil {
		t.Fatal(err)
	}
	if _, err := same.Open(nil, nil, record, []byte("unrelated")); err == nil {
		t.Fatal("snapshot substitution accepted")
	}
	if _, err := s.sessionCipher(ctx, "other", false); err == nil {
		t.Fatal("missing key recreated on read")
	}
	other, err := s.sessionCipher(ctx, "other", true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := other.Open(nil, nil, record, []byte("snapshot")); err == nil {
		t.Fatal("another agent decrypted session")
	}
}

func TestNativeBackupDispatch(t *testing.T) {
	t.Parallel()
	id := "0190a000-0000-7000-8000-0000000000b2"
	session := "f2ce4811-e5f0-495a-9cad-a9abaf64124b"
	start := &linkv1.StartAgent{AgentId: id, Harness: "claude", ResolvedPath: "/checkout", PermissionLevel: linkv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY, Goal: "Continue", OpeningTurn: 1, SignInId: &id, ResumeSessionId: &session, RestoreSessionBackup: true}
	cmd := &linkv1.Command{Action: &linkv1.Command_StartAgent{StartAgent: start}}
	_, queued, err := agentCommandAction(cmd)
	if err != nil || !queued.GetStartAgent().GetRestoreSessionBackup() || queued.GetStartAgent().GetResumeSessionId() != session {
		t.Fatalf("restore lost on dispatch: %v", err)
	}
	start.SignInId = nil
	if _, _, err := agentCommandAction(cmd); err == nil {
		t.Fatal("dispatched restore without an account")
	}
}

// Exercise the real streams and encrypted store with three live fixture links.
func TestNativeBackupAcrossRunners(t *testing.T) {
	t.Parallel()
	f := newHandshakeFixture(t, handshakeFixtureOptions{})
	f.svc.backupKeys = backupTestKeys{}
	routes := f.route()
	client := f.wire(t, handshakeWireOptions{wrap: func(open http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == linkv1connect.LinkServiceOpenProcedure {
				open.ServeHTTP(w, r)
				return
			}
			routes.ServeHTTP(w, r)
		})
	}})
	enroll := func(name string) (string, string) {
		t.Helper()
		machine, key := f.register(t, name)
		if err := f.s.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error { return f.r.SetApproved(ctx, tx, machine.ID, name) }); err != nil {
			t.Fatal(err)
		}
		peer := startHandshake(t, client, nil)
		hello := helloFrame(machine.ID, LinkRevision, 1)
		sendHandshake(t, peer, hello)
		challenge := requireChallenge(t, peer, f.serverKey, hello.GetHello())
		sendHandshake(t, peer, proofFrame(key, hello.GetHello(), challenge))
		return machine.ID, requireWelcome(t, peer).GetConnectionToken()
	}
	source, first := enroll("source")
	destination, second := enroll("destination")
	recovery, third := enroll("recovery")
	storetest.Exec(t, f.obs, `CREATE TABLE agents(id text PRIMARY KEY,machine_id text,state text,holds_folder boolean,start_id text,session_id text,harness text,sign_in_id text,project_id text,
        chat_retired boolean NOT NULL DEFAULT false);
        CREATE TABLE projects(id text PRIMARY KEY,repository_id text,deleted boolean DEFAULT false);
        INSERT INTO projects VALUES('project','repository')`)
	for _, suffix := range []string{"native_session_backups", "session_transferred"} {
		paths, err := filepath.Glob("../agents/migrations/*_" + suffix + ".sql")
		if err != nil || len(paths) != 1 {
			t.Fatalf("locating %s migration: %v, %v", suffix, paths, err)
		}
		migration, err := os.ReadFile(paths[0])
		if err != nil {
			t.Fatal(err)
		}
		storetest.Exec(t, f.obs, string(migration))
	}
	for _, harness := range []string{"claude", "codex"} {
		t.Run(harness, func(t *testing.T) {
			// Serial. The cases share the machine fixture and its state.
			agent, next, start, session := fixtureStreamID(t), fixtureStreamID(t), fixtureStreamID(t), fixtureStreamID(t)
			name := session + ".jsonl"
			if harness == "codex" {
				name = "rollout-2026-12-12T01-02-03-" + name
			}
			storetest.Exec(t, f.obs, `INSERT INTO agents (id,machine_id,state,holds_folder,start_id,session_id,harness,sign_in_id,project_id) VALUES
              ($1,$2,'stopped',false,$8,$3,$4,'account','project'),
              ($5,$6,'starting',true,$7,NULL,$4,'account','project')`, agent, source, session, harness, next, destination, start, fixtureStreamID(t))
			target := func(token, id string) *linkv1.SessionBackupTarget {
				t.Helper()
				req := connect.NewRequest(&linkv1.ListSessionBackupTargetsRequest{})
				req.Header().Set(linkTokenHeader, token)
				reply, err := client.ListSessionBackupTargets(t.Context(), req)
				if err != nil {
					t.Fatal(err)
				}
				for _, v := range reply.Msg.Targets {
					if v.AgentId == id {
						return v
					}
				}
				return nil
			}
			put := func(token string, v *linkv1.SessionBackupTarget, data string) error {
				sum := sha256.Sum256([]byte(data))
				h := &linkv1.SessionBackupHeader{Target: v, Filename: name, Sha256: sum[:]}
				stream := client.PutSessionBackup(t.Context())
				stream.RequestHeader().Set(linkTokenHeader, token)
				if err := stream.Send(&linkv1.PutSessionBackupRequest{Part: &linkv1.PutSessionBackupRequest_Header{Header: h}}); err != nil {
					return err
				}
				if err := stream.Send(&linkv1.PutSessionBackupRequest{Part: &linkv1.PutSessionBackupRequest_Data{Data: []byte(data)}}); err != nil {
					return err
				}
				_, err := stream.CloseAndReceive()
				return err
			}
			const initial = "{\"turn\":1}\n"
			const latest = initial + "{\"turn\":2}\n"
			empty := target(first, agent)
			if empty == nil || len(empty.PreviousSha256) != 0 {
				t.Fatal("missing initial target")
			}
			for _, column := range []string{"start_id", "sign_in_id"} {
				old := storetest.Scalar[string](t, f.obs, "SELECT "+column+" FROM agents WHERE id=$1", agent)
				storetest.Exec(t, f.obs, "UPDATE agents SET "+column+"=$2 WHERE id=$1", agent, fixtureStreamID(t))
				if err := put(first, empty, initial); connect.CodeOf(err) != connect.CodeFailedPrecondition {
					t.Fatalf("late upload after changing %s: %v", column, err)
				}
				storetest.Exec(t, f.obs, "UPDATE agents SET "+column+"=$2 WHERE id=$1", agent, old)
			}
			if err := put(first, empty, initial); err != nil {
				t.Fatal(err)
			}
			if err := put(first, empty, latest); connect.CodeOf(err) != connect.CodeAborted {
				t.Fatalf("stale upload: %v", err)
			}
			current := target(first, agent)
			if err := put(first, current, latest+"{"); connect.CodeOf(err) != connect.CodeInvalidArgument {
				t.Fatalf("incomplete upload: %v", err)
			}
			if err := put(first, current, latest); err != nil {
				t.Fatal(err)
			}
			saved := target(first, agent)
			sum := sha256.Sum256([]byte(latest))
			if !bytes.Equal(saved.GetPreviousSha256(), sum[:]) {
				t.Fatal("latest digest not persisted")
			}
			claim := func() error {
				return f.s.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
					_, err := sessionrecovery.Claim(ctx, tx, agent, "repository", "account", harness, next)
					return err
				})
			}
			storetest.Exec(t, f.obs, "UPDATE agents SET chat_retired=true WHERE id=$1", agent)
			if err := claim(); !errors.Is(err, sessionrecovery.ErrUnavailable) {
				t.Fatalf("retired chat recovery: %v", err)
			}
			storetest.Exec(t, f.obs, "UPDATE agents SET chat_retired=false WHERE id=$1", agent)
			if err := claim(); err != nil {
				t.Fatal(err)
			}
			if target(first, agent) != nil {
				t.Fatal("old writer still scheduled")
			}
			if err := put(first, saved, latest+"{}\n"); connect.CodeOf(err) != connect.CodeFailedPrecondition {
				t.Fatalf("late source upload: %v", err)
			}
			get := func(token, dest, id string) (string, error) {
				req := connect.NewRequest(&linkv1.GetSessionBackupRequest{AgentId: dest, StartId: id})
				req.Header().Set(linkTokenHeader, token)
				stream, err := client.GetSessionBackup(t.Context(), req)
				if err != nil {
					return "", err
				}
				defer stream.Close()
				var data []byte
				for stream.Receive() {
					data = append(data, stream.Msg().GetData()...)
				}
				return string(data), stream.Err()
			}
			if _, err := get(first, next, start); connect.CodeOf(err) != connect.CodeFailedPrecondition {
				t.Fatalf("wrong runner: %v", err)
			}
			if _, err := get(second, next, fixtureStreamID(t)); connect.CodeOf(err) != connect.CodeFailedPrecondition {
				t.Fatalf("wrong start: %v", err)
			}
			if got, err := get(second, next, start); err != nil || got != latest {
				t.Fatalf("destination got %d bytes: %v", len(got), err)
			}
			confirm := func() error {
				return f.s.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
					report := &linkv1.AgentStarted{AgentId: next, StartId: start, SessionId: session}
					return f.svc.SeedRestoredSession(ctx, tx, destination, report)
				})
			}
			storetest.Exec(t, f.obs, "UPDATE agents SET sign_in_id='other' WHERE id=$1", next)
			if err := confirm(); err == nil {
				t.Fatal("copied a native checkpoint to a different account")
			}
			storetest.Exec(t, f.obs, "UPDATE agents SET sign_in_id='account' WHERE id=$1", next)
			if err := confirm(); err != nil {
				t.Fatal(err)
			}
			storetest.Exec(t, f.obs, `UPDATE native_session_backups SET transferred=true WHERE agent_id=$1`, agent)
			storetest.Exec(t, f.obs, `UPDATE agents SET session_id=$1,state='stopped',holds_folder=false WHERE id=$2`, session, next)
			if _, err := get(second, next, start); connect.CodeOf(err) != connect.CodeFailedPrecondition {
				t.Fatalf("replayed initial restore: %v", err)
			}
			// The second machine went away before its first scan. A third can
			// already recover the snapshot, even without the first machine's key.
			delete(f.svc.backupKeys.(backupTestKeys), "session-backup-keys/"+agent)
			last, restart := fixtureStreamID(t), fixtureStreamID(t)
			storetest.Exec(t, f.obs, `INSERT INTO agents (id,machine_id,state,holds_folder,start_id,harness,sign_in_id,project_id)
                VALUES ($1,$2,'starting',true,$3,$4,'account','project')`, last, recovery, restart, harness)
			if err := f.s.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
				_, err := sessionrecovery.Claim(ctx, tx, next, "repository", "account", harness, last)
				return err
			}); err != nil {
				t.Fatal(err)
			}
			if got, err := get(third, last, restart); err != nil || got != latest {
				t.Fatalf("third runner got %d bytes: %v", len(got), err)
			}
			// A failed launch releases the reservation for the second writer.
			storetest.Exec(t, f.obs, `UPDATE agents SET state='failed',holds_folder=false WHERE id=$1`, last)
			storetest.Exec(t, f.obs, `UPDATE agents SET state='idle',holds_folder=true WHERE id=$1`, next)
			fresh := target(second, next)
			if fresh == nil || fresh.SessionId != session || !bytes.Equal(fresh.PreviousSha256, sum[:]) {
				t.Fatal("destination did not become a backup target")
			}
			if err := put(second, fresh, latest+"{}\n"); err != nil {
				t.Fatal(err)
			}
			after := sha256.Sum256([]byte(latest + "{}\n"))
			if !bytes.Equal(target(second, next).GetPreviousSha256(), after[:]) || target(first, agent) != nil {
				t.Fatal("handoff did not preserve a single checkpoint writer")
			}
		})
	}
}
