package signins

import (
	"context"
	"io/fs"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"connectrpc.com/connect"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/api"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth/authtest"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
)

func TestReviewEndedAttemptReplay(t *testing.T) {
	t.Parallel()
	var outputs attemptOutputs
	outputs.open("old")
	outputs.put("old", 0, []byte("synthetic-private-continuation"), "")
	_, wake := outputs.since("old", 1)
	outputs.end("old")
	outputs.open("replacement")
	outputs.put("old", 30, []byte("late-private-continuation"), "")
	pieces, _ := outputs.since("old", 0)
	if len(pieces) != 0 {
		t.Fatal("an ended attempt still replays its output")
	}
	if outputs.byID["old"].size != 0 || len(outputs.byID["old"].pieces) != 0 {
		t.Fatal("the ended output was retained")
	}
	select {
	case <-wake:
	default:
		t.Fatal("the follower was not woken")
	}
}

func TestReviewServerEndedAttemptReplay(t *testing.T) {
	t.Parallel()
	f := newAttemptFixture(t, "sign_in_ended_output")
	machine := f.addMachine(t, "Terminal machine", HarnessClaude)
	f.link.online[machine] = true
	signIn := f.add(t, HarnessClaude, "Terminal account", "")
	a, err := f.start(t, signIn.GetId(), machine, lgtmv1.SignInMethod_SIGN_IN_METHOD_TERMINAL, nil)
	if err != nil {
		t.Fatal(err)
	}
	f.report(t, machine, output(a.GetId(), 0, "synthetic-private-continuation"))
	f.report(t, machine, finished(a.GetId(), linkv1.SignInOutcome_SIGN_IN_OUTCOME_OTHER))
	// Seed the old cache layout too: the public endpoint must check the database
	// before considering replay, even when legacy retained pieces exist.
	f.service.outputs.byID[a.GetId()].pieces = []outputPiece{{data: []byte("legacy-private-continuation")}}
	password, err := auth.NewPassword("fixture-terminal-password")
	if err != nil {
		t.Fatal(err)
	}
	sessions := auth.NewSessions(f.store, password)
	token, err := sessions.Issue(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	f.service.sessions = sessions
	origin, err := auth.NewOriginPolicy("http://127.0.0.1", nil)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(api.NewHandler(api.Options{Sessions: sessions, Origins: origin, SignIns: f.service}))
	defer server.Close()
	client := lgtmv1connect.NewSignInServiceClient(server.Client(), server.URL)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	req := connect.NewRequest(&lgtmv1.FollowSignInOutputRequest{AttemptId: a.GetId()})
	req.Header().Set("Cookie", auth.CookieName+"="+token)
	stream, err := client.FollowSignInOutput(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	if stream.Receive() || stream.Err() != nil {
		t.Fatalf("the ended attempt replayed output or failed: %v", stream.Err())
	}
	if _, err := f.start(t, signIn.GetId(), machine, lgtmv1.SignInMethod_SIGN_IN_METHOD_TERMINAL, nil); err != nil {
		t.Fatal(err)
	}
	f.report(t, machine, output(a.GetId(), 30, "queued-private-continuation"))
	if f.outputOf(a.GetId()) != "" {
		t.Fatal("a replacement attempt revived old output")
	}
}

func TestLegacyClaudeTerminalCleanup(t *testing.T) {
	t.Parallel()
	current := Migrations()
	before := fstest.MapFS{}
	entries, err := fs.ReadDir(current.Files, ".")
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.Compare(entry.Name(), "0005_") >= 0 {
			break
		}
		data, err := fs.ReadFile(current.Files, entry.Name())
		if err != nil {
			t.Fatal(err)
		}
		before[entry.Name()] = &fstest.MapFile{Data: data}
	}
	s, observer, _ := authtest.ClockStore(t, time.Now(), store.Migrations{Part: current.Part, Files: before})
	storetest.Exec(t, observer, `
INSERT INTO sign_ins (id, harness, name, position, added_at, secret_changed_at)
VALUES ('00000000-0000-0000-0000-000000000001', 'claude', 'Claude', 0, now(), now()),
       ('00000000-0000-0000-0000-000000000002', 'codex', 'Codex', 0, now(), now()),
       ('00000000-0000-0000-0000-000000000003', 'antigravity', 'Antigravity', 0, now(), now());
INSERT INTO sign_in_attempts (id, sign_in_id, machine_id, method, state, started_at, expires_at)
SELECT id, id, 'machine', 'terminal', 'starting', now(), now() + interval '15 minutes' FROM sign_ins`)
	if err := s.Migrate(t.Context(), current); err != nil {
		t.Fatal(err)
	}
	if got := storetest.Scalar[int64](t, observer, `SELECT count(*) FROM sign_in_attempts WHERE sign_in_id = '00000000-0000-0000-0000-000000000001'`); got != 0 {
		t.Fatal("legacy Claude terminal attempts survived startup cleanup")
	}
	if got := storetest.Scalar[int64](t, observer, `SELECT count(*) FROM sign_in_attempts`); got != 2 {
		t.Fatal("other harness attempts changed")
	}
	// Cleanup runs only once. Safe attempts created after the upgrade survive.
	storetest.Exec(t, observer, `INSERT INTO sign_in_attempts (id, sign_in_id, machine_id, method, state, started_at, expires_at)
VALUES ('00000000-0000-0000-0000-000000000001', '00000000-0000-0000-0000-000000000001', 'machine', 'terminal', 'starting', now(), now() + interval '15 minutes')`)
	if err := s.Migrate(t.Context(), current); err != nil {
		t.Fatal(err)
	}
	if got := storetest.Scalar[int64](t, observer, `SELECT count(*) FROM sign_in_attempts`); got != 3 {
		t.Fatal("startup cleanup ran more than once")
	}
}
