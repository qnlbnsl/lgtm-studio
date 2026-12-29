package connections_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/connections"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/settings"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest/migrated"
)

// The secrets of the fake GitHub of the device sign-in. None of them may reach a reply or a log.
const (
	deviceCode    = "device-CODE-thatMustNeverLeave-0001"
	firstAccess   = "ghu_firstACCESSthatMustNeverLeave01"
	firstRefresh  = "ghr_firstREFRESHthatMustNeverLeave1"
	secondAccess  = "ghu_secondACCESSthatMustNeverLeave2"
	secondRefresh = "ghr_secondREFRESHthatMustNeverLeav2"
	signInClient  = "Iv23liTestClient0001"
)

var signInSecrets = []string{deviceCode, firstAccess, firstRefresh, secondAccess, secondRefresh}

// deviceGitHub is a fake of GitHub's device flow, the person's account, the App's installations and
// the SSH signing keys.
type deviceGitHub struct {
	mu        sync.Mutex
	base      string
	answers   []string
	polls     []time.Time
	pollForms []url.Values
	refreshes []url.Values
	access    string
	refresh   string
	noEmails  bool
	repos     []standInRepo
	keys      []string
	taken     map[string]bool
	posted    []map[string]string
	deleted   []int
	// keepKey makes GitHub refuse the deletion of the key with this identifier.
	keepKey int
	// userReached and userRelease hold GET /user until the test releases it.
	userReached chan struct{}
	userRelease chan struct{}
}

func (g *deviceGitHub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/user" {
		g.mu.Lock()
		reached, release := g.userReached, g.userRelease
		g.mu.Unlock()
		if release != nil {
			select {
			case reached <- struct{}{}:
			default:
			}
			<-release
		}
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	write := func(v any) { _ = json.NewEncoder(w).Encode(v) }
	if r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/login/") {
		_ = r.ParseForm()
		if r.PostForm.Get("client_id") != signInClient || r.PostForm.Has("client_secret") {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch {
		case r.URL.Path == "/login/device/code":
			write(map[string]any{"device_code": deviceCode, "user_code": "WDJB-MJHT",
				"verification_uri": g.base + "/login/device", "expires_in": 900, "interval": 1})
		case r.PostForm.Get("grant_type") == "urn:ietf:params:oauth:grant-type:device_code":
			g.polls = append(g.polls, time.Now())
			g.pollForms = append(g.pollForms, r.PostForm)
			answer := "authorization_pending"
			if len(g.answers) > 0 {
				answer, g.answers = g.answers[0], g.answers[1:]
			}
			if answer != "" {
				write(map[string]any{"error": answer})
				return
			}
			g.access, g.refresh = firstAccess, firstRefresh
			write(map[string]any{"access_token": firstAccess, "expires_in": 28800, "refresh_token": firstRefresh,
				"refresh_token_expires_in": 15897600, "token_type": "bearer"})
		case r.PostForm.Get("grant_type") == "refresh_token":
			g.refreshes = append(g.refreshes, r.PostForm)
			if r.PostForm.Get("refresh_token") != g.refresh {
				write(map[string]any{"error": "bad_refresh_token"})
				return
			}
			g.access, g.refresh = secondAccess, secondRefresh
			write(map[string]any{"access_token": secondAccess, "expires_in": 28800, "refresh_token": secondRefresh,
				"refresh_token_expires_in": 15897600, "token_type": "bearer"})
		default:
			w.WriteHeader(http.StatusBadRequest)
		}
		return
	}
	if r.Header.Get("Authorization") != "Bearer "+g.access || g.access == "" {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	switch {
	case r.URL.Path == "/user":
		write(map[string]any{"login": "Octo", "id": 42, "name": "Octo Cat"})
	case r.URL.Path == "/user/emails":
		if g.noEmails {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		write([]map[string]any{{"email": "other@example.test", "primary": false, "verified": true},
			{"email": "octo@example.test", "primary": true, "verified": true}})
	case r.URL.Path == "/user/installations":
		write(map[string]any{"total_count": 1, "installations": []map[string]any{{"id": 7, "app_id": 1,
			"account": map[string]any{"login": "Octo", "id": 42, "type": "User"}, "repository_selection": "selected"}}})
	case r.URL.Path == "/user/installations/7/repositories":
		write(map[string]any{"total_count": len(g.repos), "repositories": g.repos})
	case r.URL.Path == "/user/ssh_signing_keys" && r.Method == http.MethodGet:
		var listed []map[string]any
		for i, key := range g.keys {
			if key != "" {
				listed = append(listed, map[string]any{"id": i + 1, "key": key, "title": "earlier"})
			}
		}
		write(listed)
	case strings.HasPrefix(r.URL.Path, "/user/ssh_signing_keys/") && r.Method == http.MethodDelete:
		id, err := strconv.Atoi(strings.TrimPrefix(r.URL.Path, "/user/ssh_signing_keys/"))
		switch {
		case err != nil || id < 1 || id > len(g.keys) || g.keys[id-1] == "":
			w.WriteHeader(http.StatusNotFound)
		case id == g.keepKey:
			w.WriteHeader(http.StatusInternalServerError)
		default:
			g.keys[id-1] = ""
			g.deleted = append(g.deleted, id)
			w.WriteHeader(http.StatusNoContent)
		}
	case r.URL.Path == "/user/ssh_signing_keys" && r.Method == http.MethodPost:
		var body map[string]string
		_ = json.NewDecoder(r.Body).Decode(&body)
		g.posted = append(g.posted, body)
		if g.taken[body["key"]] {
			w.WriteHeader(http.StatusUnprocessableEntity)
			write(map[string]any{"message": "Validation Failed", "errors": []map[string]any{{"message": "key is already in use"}}})
			return
		}
		g.keys = append(g.keys, body["key"])
		w.WriteHeader(http.StatusCreated)
		write(map[string]any{"id": len(g.keys)})
	default:
		http.NotFound(w, r)
	}
}

func (g *deviceGitHub) locked(f func()) {
	g.mu.Lock()
	defer g.mu.Unlock()
	f()
}

type sessionKey struct{}

// signInFixture is a service with the fake GitHub, a clock that the test moves, and a log.
type signInFixture struct {
	store   *store.Store
	service *connections.Service
	github  *deviceGitHub
	secrets *memorySecrets
	logs    *bytes.Buffer
	logMu   *sync.Mutex
	clock   *testClock
	asked   *[]string
	life    context.Context
	stop    context.CancelFunc
}

type testClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *testClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *testClock) add(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

type lockedWriter struct {
	mu  *sync.Mutex
	buf *bytes.Buffer
}

func (w lockedWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.buf.Write(p)
}

func newSignInFixture(t *testing.T, schema string) *signInFixture {
	t.Helper()
	db := migrated.NewStore(t, schema, machines.Migrations(), projects.Migrations(), settings.Migrations(), connections.Migrations())
	gh := &deviceGitHub{taken: map[string]bool{}}
	server := httptest.NewServer(gh)
	t.Cleanup(server.Close)
	gh.base = server.URL
	f := &signInFixture{store: db, github: gh, secrets: &memorySecrets{values: map[string][]byte{}},
		logs: &bytes.Buffer{}, logMu: &sync.Mutex{}, clock: &testClock{now: time.Now()}, asked: new([]string)}
	life, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	f.life, f.stop = life, cancel
	service, err := connections.NewService(db, f.secrets, connections.Options{
		APIBase: server.URL, WebBase: server.URL, Now: f.clock.Now, SignInClientID: signInClient,
		Life: life, PollUnit: 10 * time.Millisecond,
		Logger: slog.New(slog.NewTextHandler(lockedWriter{f.logMu, f.logs}, &slog.HandlerOptions{Level: slog.LevelDebug})),
		Session: func(ctx context.Context) ([32]byte, bool) {
			v, ok := ctx.Value(sessionKey{}).([32]byte)
			return v, ok
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	var askMu sync.Mutex
	service.SetSigningCommands(connections.SigningCommands{
		Online: func(context.Context, *store.Tx) ([]string, error) { return []string{machineOne, machineTwo}, nil },
		Ask: func(_ context.Context, _ *store.Tx, machineID string) (string, bool, error) {
			askMu.Lock()
			defer askMu.Unlock()
			*f.asked = append(*f.asked, machineID)
			return "command-" + machineID, true, nil
		},
	})
	f.service = service
	t.Cleanup(func() { f.requireNoSecretLogged(t) })
	return f
}

const (
	machineOne = "01890a5d-ac96-774b-bcce-b302099a8001"
	machineTwo = "01890a5d-ac96-774b-bcce-b302099a8002"
)

func (f *signInFixture) requireNoSecretLogged(t *testing.T) {
	t.Helper()
	f.logMu.Lock()
	defer f.logMu.Unlock()
	for _, secret := range signInSecrets {
		if strings.Contains(f.logs.String(), secret) {
			t.Error("The log holds a token or a device code.")
		}
	}
}

func requireNoSignInSecret(t *testing.T, msg proto.Message) {
	t.Helper()
	encoded, err := proto.Marshal(msg)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range signInSecrets {
		if bytes.Contains(encoded, []byte(secret)) {
			t.Fatal("A reply carries a token or a device code.")
		}
	}
}

func session(id byte) context.Context {
	var digest [32]byte
	digest[0] = id
	return context.WithValue(context.Background(), sessionKey{}, digest)
}

// start begins a sign-in with the given answers of GitHub's polls.
func (f *signInFixture) start(t *testing.T, ctx context.Context, answers ...string) *webv1.StartGitHubSignInResponse {
	t.Helper()
	f.github.locked(func() { f.github.answers = answers })
	reply, err := f.service.StartGitHubSignIn(ctx, connect.NewRequest(&webv1.StartGitHubSignInRequest{}))
	if err != nil {
		t.Fatalf("StartGitHubSignIn failed: %v", err)
	}
	requireNoSignInSecret(t, reply.Msg)
	return reply.Msg
}

// await polls GetGitHubSignIn until the sign-in leaves the waiting state.
func (f *signInFixture) await(t *testing.T, ctx context.Context, id string) *webv1.GetGitHubSignInResponse {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		reply, err := f.service.GetGitHubSignIn(ctx, connect.NewRequest(&webv1.GetGitHubSignInRequest{SignInId: id}))
		if err != nil {
			t.Fatalf("GetGitHubSignIn failed: %v", err)
		}
		requireNoSignInSecret(t, reply.Msg)
		if reply.Msg.GetState() != webv1.GithubSignInState_GITHUB_SIGN_IN_STATE_WAITING {
			return reply.Msg
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("The sign-in kept waiting.")
	return nil
}

// TestDeviceSignIn runs the device flow against the fake GitHub: pending answers and slow_down
// until approval, then the stored account, the installations and the identity.
func TestDeviceSignIn(t *testing.T) {
	t.Parallel()
	f := newSignInFixture(t, "device_sign_in")
	f.github.repos = []standInRepo{repo("Octo", "alpha", true, "")}
	ctx := session(1)
	started := f.start(t, ctx, "authorization_pending", "slow_down", "")
	if started.GetUserCode() != "WDJB-MJHT" || started.GetIntervalSeconds() != 1 ||
		started.GetInstallLink() != f.github.base+"/apps/lgtm-studio/installations/new" ||
		started.GetVerificationUri() != f.github.base+"/login/device" {
		t.Fatalf("The start answered %v.", started)
	}
	if _, err := f.service.GetGitHubSignIn(session(2), connect.NewRequest(&webv1.GetGitHubSignInRequest{SignInId: started.GetSignInId()})); connect.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("Another website session read the sign-in: %v.", err)
	}
	done := f.await(t, ctx, started.GetSignInId())
	if done.GetState() != webv1.GithubSignInState_GITHUB_SIGN_IN_STATE_SIGNED_IN || done.GetLogin() != "Octo" {
		t.Fatalf("The sign-in ended with %v.", done)
	}
	f.github.locked(func() {
		if len(f.github.polls) != 3 {
			t.Fatalf("GitHub was polled %d times, want 3.", len(f.github.polls))
		}
		// slow_down adds five seconds, which are 50 milliseconds at the test's unit.
		if gap := f.github.polls[2].Sub(f.github.polls[1]); gap < 60*time.Millisecond {
			t.Errorf("The poll after slow_down came after %v, want at least 60ms.", gap)
		}
		if f.github.pollForms[0].Get("device_code") != deviceCode {
			t.Error("A poll did not send the device code.")
		}
	})

	accounts, err := f.service.ListGitHubAccounts(ctx, connect.NewRequest(&webv1.ListGitHubAccountsRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	requireNoSignInSecret(t, accounts.Msg)
	if accounts.Msg.GetModeInUse() != webv1.GithubMode_GITHUB_MODE_SIGN_IN || len(accounts.Msg.GetAccounts()) != 1 {
		t.Fatalf("ListGitHubAccounts answered %v.", accounts.Msg)
	}
	account := accounts.Msg.GetAccounts()[0]
	if account.GetConnectedBy() != webv1.GithubMode_GITHUB_MODE_SIGN_IN || account.GetLogin() != "Octo" ||
		account.GetInstallationLink() != f.github.base+"/settings/installations/7" || account.GetRepositoryCount() != 1 {
		t.Fatalf("The sign-in's account is %v.", account)
	}
	found, err := f.service.SearchGitHubRepositories(ctx, connect.NewRequest(&webv1.SearchGitHubRepositoriesRequest{Query: "alp"}))
	if err != nil {
		t.Fatal(err)
	}
	requireNoSignInSecret(t, found.Msg)
	if len(found.Msg.GetRepositories()) != 1 || found.Msg.GetRepositories()[0].GetFullName() != "Octo/alpha" {
		t.Fatalf("The search answered %v.", found.Msg)
	}
	for name := range f.secrets.values {
		if name != "github/sign-in/octo" {
			t.Errorf("OpenBao holds the unexpected secret %q.", name)
		}
	}

	// The identity of a covered repository is the person's name and GitHub's no-reply address.
	var choice settings.GitChoice
	if err := f.store.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
		var err error
		choice, err = connections.SignInIdentity(ctx, tx, settings.GitChoice{Repository: "octo/ALPHA"})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if id := choice.Identity; id.GetName() != "Octo Cat" || id.GetEmail() != "42+Octo@users.noreply.github.com" || !id.GetSign() {
		t.Fatalf("The identity is %v.", id)
	}

	if _, err := f.service.DisconnectGitHub(ctx, keyed(&webv1.DisconnectGitHubRequest{Login: "Octo",
		ConnectedBy: webv1.GithubMode_GITHUB_MODE_SIGN_IN}, "sign-out")); err != nil {
		t.Fatal(err)
	}
	if len(f.secrets.names()) != 0 {
		t.Fatal("Signing out kept the tokens.")
	}
}

// TestDeviceSignInEnds checks the expired, denied and canceled sign-ins.
func TestDeviceSignInEnds(t *testing.T) {
	t.Parallel()
	f := newSignInFixture(t, "device_sign_in_ends")
	ctx := session(1)
	for answer, want := range map[string]webv1.GithubSignInState{
		"expired_token": webv1.GithubSignInState_GITHUB_SIGN_IN_STATE_EXPIRED,
		"access_denied": webv1.GithubSignInState_GITHUB_SIGN_IN_STATE_DENIED,
	} {
		started := f.start(t, ctx, "authorization_pending", answer)
		if got := f.await(t, ctx, started.GetSignInId()); got.GetState() != want || got.Login != nil {
			t.Errorf("GitHub's %s ended the sign-in with %v.", answer, got)
		}
	}

	started := f.start(t, ctx)
	time.Sleep(30 * time.Millisecond)
	if _, err := f.service.CancelGitHubSignIn(session(2), connect.NewRequest(&webv1.CancelGitHubSignInRequest{SignInId: started.GetSignInId()})); connect.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("Another website session canceled the sign-in: %v.", err)
	}
	if _, err := f.service.CancelGitHubSignIn(ctx, connect.NewRequest(&webv1.CancelGitHubSignInRequest{SignInId: started.GetSignInId()})); err != nil {
		t.Fatal(err)
	}
	if got := f.await(t, ctx, started.GetSignInId()); got.GetState() != webv1.GithubSignInState_GITHUB_SIGN_IN_STATE_FAILED {
		t.Fatalf("A canceled sign-in is %v.", got)
	}
	var polls int
	f.github.locked(func() { polls = len(f.github.polls) })
	time.Sleep(50 * time.Millisecond)
	f.github.locked(func() {
		if len(f.github.polls) != polls {
			t.Error("A canceled sign-in kept polling GitHub.")
		}
	})
	if _, err := f.service.GetGitHubSignIn(ctx, connect.NewRequest(&webv1.GetGitHubSignInRequest{SignInId: "not-an-id"})); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("A malformed identifier answered %v.", err)
	}
	var signedIn bool
	if err := f.store.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
		return tx.QueryRow(ctx, `SELECT EXISTS (SELECT FROM github_sign_ins)`).Scan(&signedIn)
	}); err != nil || signedIn {
		t.Fatalf("A sign-in that did not succeed was stored: %v.", err)
	}
}

// signIn runs a sign-in that GitHub approves at once.
func (f *signInFixture) signIn(t *testing.T) {
	t.Helper()
	ctx := session(1)
	started := f.start(t, ctx, "")
	if got := f.await(t, ctx, started.GetSignInId()); got.GetState() != webv1.GithubSignInState_GITHUB_SIGN_IN_STATE_SIGNED_IN {
		t.Fatalf("The sign-in ended with %v.", got)
	}
}

// TestSignInPushToken checks GetPushToken for a clone and for a repository folder from the
// sign-in, the cap of the reported expiry, and the renewal with the refresh token.
func TestSignInPushToken(t *testing.T) {
	t.Parallel()
	f := newSignInFixture(t, "sign_in_push_token")
	f.github.repos = []standInRepo{repo("Octo", "alpha", true, "")}
	f.github.noEmails = true
	f.signIn(t)
	ctx := t.Context()
	clone := func(link string) *linkv1.GetPushTokenResponse {
		t.Helper()
		var reply *linkv1.GetPushTokenResponse
		if err := f.store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
			var err error
			reply, err = f.service.HandOutCloneCredential(ctx, tx, link)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return reply
	}
	reply := clone("https://github.com/Octo/alpha.git")
	if reply.GetToken() != firstAccess || reply.GetPushPath() != linkv1.PushPath_PUSH_PATH_GIT || reply.GetMachineCredentials() ||
		reply.GetRepository() != "octo/alpha" && reply.GetRepository() != "Octo/alpha" {
		t.Fatalf("The clone's credential is wrong: repository %q, path %v.", reply.GetRepository(), reply.GetPushPath())
	}
	if !reply.GetIdentity().GetSign() || reply.GetIdentity().GetName() != "Octo Cat" ||
		reply.GetIdentity().GetEmail() != "42+Octo@users.noreply.github.com" {
		t.Fatalf("The identity without a readable address is %v.", reply.GetIdentity())
	}
	if expires := reply.GetExpiresAt().AsTime(); expires.After(f.clock.Now().Add(time.Hour)) {
		t.Fatalf("The token's reported expiry %v is more than an hour away.", expires)
	}
	if other := clone("https://github.com/Other/beta.git"); !other.GetMachineCredentials() || other.GetToken() != "" {
		t.Fatal("A repository outside the sign-in must use the machine's own credentials.")
	}
	if local := clone("https://gitlab.example.test/octo/alpha.git"); !local.GetMachineCredentials() {
		t.Fatal("A link outside GitHub must use the machine's own credentials.")
	}

	// A folder of the covered repository gets the token too.
	if err := f.store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `
INSERT INTO repositories (id, name, main_branch, remote, remote_omitted) VALUES ('repo', 'alpha', 'main', 'https://github.com/Octo/alpha.git', false);
INSERT INTO repository_folders (id, repository_id, machine_id, resolved_path) VALUES ('folder', 'repo', 'machine', '/work/alpha');`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	var folder *linkv1.GetPushTokenResponse
	if err := f.store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		var err error
		folder, err = f.service.HandOutPushToken(ctx, tx, "machine", &linkv1.GetPushTokenRequest{FolderId: "folder"})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if folder.GetToken() != firstAccess || !folder.GetIdentity().GetSign() {
		t.Fatal("A folder of a covered repository must get the sign-in's token.")
	}

	// Near the expiry the token is renewed with the refresh token and the client identifier only.
	f.clock.add(8 * time.Hour)
	renewed := clone("https://github.com/Octo/alpha.git")
	if renewed.GetToken() != secondAccess {
		t.Fatal("A token near its expiry was not renewed.")
	}
	f.github.locked(func() {
		if len(f.github.refreshes) != 1 {
			t.Fatalf("GitHub saw %d renewals, want 1.", len(f.github.refreshes))
		}
		form := f.github.refreshes[0]
		if form.Get("grant_type") != "refresh_token" || form.Get("refresh_token") != firstRefresh ||
			form.Get("client_id") != signInClient || form.Has("client_secret") {
			t.Fatalf("The renewal sent the fields %v.", keysOf(form))
		}
	})
	if again := clone("https://github.com/Octo/alpha.git"); again.GetToken() != secondAccess {
		t.Fatal("The renewed token was not kept.")
	}
	stored := string(f.secrets.values["github/sign-in/octo"])
	if !strings.Contains(stored, secondRefresh) || strings.Contains(stored, firstRefresh) {
		t.Fatal("OpenBao does not hold the renewed refresh token.")
	}

	// A refresh token that GitHub refuses ends the sign-in, and the machine's keys answer.
	f.github.locked(func() { f.github.refresh = "gone" })
	f.clock.add(8 * time.Hour)
	if ended := clone("https://github.com/Octo/alpha.git"); !ended.GetMachineCredentials() {
		t.Fatal("A sign-in that GitHub ended must leave the clone to the machine's credentials.")
	}
	accounts, err := f.service.ListGitHubAccounts(ctx, connect.NewRequest(&webv1.ListGitHubAccountsRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	if len(accounts.Msg.GetAccounts()) != 1 || !accounts.Msg.GetAccounts()[0].GetRefused() {
		t.Fatalf("The ended sign-in is listed as %v.", accounts.Msg.GetAccounts())
	}
}

func keysOf(values url.Values) []string {
	var keys []string
	for key := range values {
		keys = append(keys, key)
	}
	return keys
}

// TestSigningKeys checks that a sign-in asks each machine online for its key and that the keys are
// registered on GitHub once, with a key that GitHub already lists and one that GitHub refuses as
// already in use.
func TestSigningKeys(t *testing.T) {
	t.Parallel()
	f := newSignInFixture(t, "signing_keys")
	ctx := t.Context()
	if err := f.store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `
INSERT INTO machines (id, public_key, host_name, name, approval, state_revision, token_id) VALUES
    ($1, decode(repeat('01', 32), 'hex'), 'box-one', 'Studio One', 'approved', 1, 'token-one'),
    ($2, decode(repeat('02', 32), 'hex'), 'box-two', 'Studio Two', 'approved', 1, 'token-two')`, machineOne, machineTwo)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	f.signIn(t)
	if got := strings.Join(*f.asked, ","); got != machineOne+","+machineTwo {
		t.Fatalf("The sign-in asked the machines %q.", got)
	}
	keyOne, keyTwo, keyThree := signingKey(1), signingKey(2), signingKey(3)
	f.github.locked(func() {
		f.github.keys = []string{keyTwo + " earlier-comment"}
	})
	made := func(machineID, commandID, key string) {
		t.Helper()
		if err := f.store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
			return f.service.ApplySigningKeyMade(ctx, tx, machineID, &linkv1.SigningKeyMade{CommandId: commandID,
				Result: &linkv1.SigningKeyMade_PublicKey{PublicKey: key}})
		}); err != nil {
			t.Fatal(err)
		}
	}
	made(machineOne, "command-"+machineOne, keyOne)
	made(machineTwo, "command-"+machineTwo, keyTwo)
	// An answer to a command that the server did not send is ignored.
	made(machineOne, "command-unknown", keyThree)
	if err := f.service.RegisterSigningKeys(ctx); err != nil {
		t.Fatal(err)
	}
	f.github.locked(func() {
		if len(f.github.posted) != 1 || f.github.posted[0]["key"] != keyOne || f.github.posted[0]["title"] != "LGTM Studio – Studio One" {
			t.Fatalf("GitHub received the keys %v.", f.github.posted)
		}
	})
	var registered int
	if err := f.store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		return tx.QueryRow(ctx, `SELECT count(*) FROM github_signing_keys WHERE registered_at IS NOT NULL`).Scan(&registered)
	}); err != nil || registered != 2 {
		t.Fatalf("%d keys are registered, want 2: %v.", registered, err)
	}
	// A second pass and a second sign-in ask and send nothing new.
	if err := f.service.RegisterSigningKeys(ctx); err != nil {
		t.Fatal(err)
	}
	if err := f.service.AskSigningKeys(ctx); err != nil {
		t.Fatal(err)
	}
	if len(*f.asked) != 2 {
		t.Fatalf("A machine with a key was asked again: %v.", *f.asked)
	}

	// A new key of a machine that GitHub refuses as already in use counts as registered.
	if err := f.store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE github_signing_keys SET command_id = 'command-again' WHERE machine_id = $1`, machineOne)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	f.github.locked(func() { f.github.taken[keyThree] = true })
	made(machineOne, "command-again", keyThree)
	if err := f.service.RegisterSigningKeys(ctx); err != nil {
		t.Fatalf("A key already in use failed the registration: %v.", err)
	}
	if err := f.store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		return tx.QueryRow(ctx, `SELECT count(*) FROM github_signing_keys WHERE registered_at IS NOT NULL`).Scan(&registered)
	}); err != nil || registered != 2 {
		t.Fatalf("%d keys are registered after the 422, want 2: %v.", registered, err)
	}
}

// signingKey returns a distinct public key in the OpenSSH form.
func signingKey(n int) string {
	return "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAI" + strings.Repeat(strconv.Itoa(n), 42) + "A"
}

// TestSigningKeysDeleted checks that the server keeps GitHub's identifier of each key, deletes the
// key of a removed machine, and deletes every key on sign-out while the token still works. A key
// that GitHub does not delete leaves the sign-out done and is named in the log by its fingerprint.
func TestSigningKeysDeleted(t *testing.T) {
	t.Parallel()
	f := newSignInFixture(t, "signing_keys_deleted")
	ctx := t.Context()
	if err := f.store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `
INSERT INTO machines (id, public_key, host_name, name, approval, state_revision, token_id) VALUES
    ($1, decode(repeat('01', 32), 'hex'), 'box-one', 'Studio One', 'approved', 1, 'token-one'),
    ($2, decode(repeat('02', 32), 'hex'), 'box-two', 'Studio Two', 'approved', 1, 'token-two')`, machineOne, machineTwo)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	f.signIn(t)
	keyOne, keyTwo := signingKey(1), signingKey(2)
	// GitHub already lists the key of machine two with the identifier 1, so machine one's key gets 2.
	f.github.locked(func() { f.github.keys = []string{keyTwo + " earlier-comment"} })
	for machineID, key := range map[string]string{machineOne: keyOne, machineTwo: keyTwo} {
		if err := f.store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
			return f.service.ApplySigningKeyMade(ctx, tx, machineID, &linkv1.SigningKeyMade{CommandId: "command-" + machineID,
				Result: &linkv1.SigningKeyMade_PublicKey{PublicKey: key}})
		}); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.service.RegisterSigningKeys(ctx); err != nil {
		t.Fatal(err)
	}
	keyIDs := func() map[string]int64 {
		t.Helper()
		ids := map[string]int64{}
		if err := f.store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
			rows, err := tx.Query(ctx, `SELECT machine_id, coalesce(github_key_id, 0) FROM github_signing_keys`)
			if err != nil {
				return err
			}
			defer rows.Close()
			for rows.Next() {
				var machineID string
				var id int64
				if err := rows.Scan(&machineID, &id); err != nil {
					return err
				}
				ids[machineID] = id
			}
			return rows.Err()
		}); err != nil {
			t.Fatal(err)
		}
		return ids
	}
	if ids := keyIDs(); len(ids) != 2 || ids[machineOne] != 2 || ids[machineTwo] != 1 {
		t.Fatalf("The stored identifiers of the keys are %v, want machine one 2 and machine two 1.", ids)
	}

	// Removing machine two deletes its key on GitHub and its row.
	if err := f.store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `DELETE FROM machines WHERE id = $1`, machineTwo)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if err := f.service.RetireSigningKeys(ctx); err != nil {
		t.Fatal(err)
	}
	f.github.locked(func() {
		if len(f.github.deleted) != 1 || f.github.deleted[0] != 1 {
			t.Fatalf("GitHub deleted the keys %v after the removal, want [1].", f.github.deleted)
		}
	})
	if ids := keyIDs(); len(ids) != 1 || ids[machineOne] != 2 {
		t.Fatalf("The keys left after the removal are %v.", ids)
	}

	// GitHub refuses to delete machine one's key, and the sign-out still ends the sign-in.
	f.github.locked(func() { f.github.keepKey = 2 })
	if _, err := f.service.DisconnectGitHub(session(1), keyed(&webv1.DisconnectGitHubRequest{Login: "Octo",
		ConnectedBy: webv1.GithubMode_GITHUB_MODE_SIGN_IN}, "sign-out-kept")); err != nil {
		t.Fatalf("A key that GitHub kept failed the sign-out: %v.", err)
	}
	if len(f.secrets.names()) != 0 {
		t.Fatal("Signing out kept the tokens.")
	}
	f.logMu.Lock()
	logged := f.logs.String()
	f.logMu.Unlock()
	if !strings.Contains(logged, keyFingerprint(t, keyOne)) {
		t.Fatal("The log does not name the fingerprint of the key that stays on GitHub.")
	}

	// A second sign-in and sign-out deletes the key that GitHub now lets go.
	f.github.locked(func() { f.github.keepKey = 0 })
	f.signIn(t)
	if err := f.store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE github_signing_keys SET command_id = 'command-again' WHERE machine_id = $1`, machineOne)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if err := f.store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplySigningKeyMade(ctx, tx, machineOne, &linkv1.SigningKeyMade{CommandId: "command-again",
			Result: &linkv1.SigningKeyMade_PublicKey{PublicKey: keyOne}})
	}); err != nil {
		t.Fatal(err)
	}
	if err := f.service.RegisterSigningKeys(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := f.service.DisconnectGitHub(session(1), keyed(&webv1.DisconnectGitHubRequest{Login: "Octo",
		ConnectedBy: webv1.GithubMode_GITHUB_MODE_SIGN_IN}, "sign-out-all")); err != nil {
		t.Fatal(err)
	}
	f.github.locked(func() {
		if len(f.github.deleted) != 2 || f.github.deleted[1] != 2 {
			t.Fatalf("GitHub deleted the keys %v after the second sign-out, want [1 2].", f.github.deleted)
		}
		for _, key := range f.github.keys {
			if key != "" {
				t.Fatalf("GitHub still lists the key %q after the sign-out.", key)
			}
		}
	})
}

// keyFingerprint returns the SHA-256 fingerprint of a public key in the form that GitHub shows.
func keyFingerprint(t *testing.T, key string) string {
	t.Helper()
	blob, err := base64.StdEncoding.DecodeString(strings.Fields(key)[1])
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(blob)
	return "SHA256:" + base64.RawStdEncoding.EncodeToString(sum[:])
}

// TestSignInFinishesBeforeStop checks that the server's worker of the sign-ins waits for a sign-in
// that GitHub approved before the server stopped, and that no sign-in starts after the stop.
func TestSignInFinishesBeforeStop(t *testing.T) {
	t.Parallel()
	f := newSignInFixture(t, "sign_in_finishes_before_stop")
	reached, release := make(chan struct{}, 1), make(chan struct{})
	f.github.locked(func() { f.github.userReached, f.github.userRelease = reached, release })
	ctx := session(1)
	started := f.start(t, ctx, "")
	select {
	case <-reached:
	case <-time.After(10 * time.Second):
		t.Fatal("The approved sign-in did not read the person's account.")
	}
	f.stop()
	waited := make(chan struct{})
	go func() {
		f.service.RunSignIns(f.life)
		close(waited)
	}()
	select {
	case <-waited:
		t.Fatal("The worker of the sign-ins returned while a sign-in was finishing.")
	case <-time.After(100 * time.Millisecond):
	}
	close(release)
	select {
	case <-waited:
	case <-time.After(10 * time.Second):
		t.Fatal("The worker of the sign-ins did not return after the sign-in finished.")
	}
	var stored bool
	if err := f.store.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
		return tx.QueryRow(ctx, `SELECT EXISTS (SELECT FROM github_sign_ins)`).Scan(&stored)
	}); err != nil || !stored {
		t.Fatalf("The sign-in that finished during the stop was not stored: %v.", err)
	}
	reply, err := f.service.GetGitHubSignIn(ctx, connect.NewRequest(&webv1.GetGitHubSignInRequest{SignInId: started.GetSignInId()}))
	if err != nil || reply.Msg.GetState() != webv1.GithubSignInState_GITHUB_SIGN_IN_STATE_SIGNED_IN {
		t.Fatalf("The sign-in that finished during the stop is %v: %v.", reply, err)
	}
	if _, err := f.service.StartGitHubSignIn(ctx, connect.NewRequest(&webv1.StartGitHubSignInRequest{})); connect.CodeOf(err) != connect.CodeUnavailable {
		t.Fatalf("A sign-in started after the stop: %v.", err)
	}
}

// TestSignInMode checks that the owner can save the sign-in as the mode while a token is connected,
// that ListGitHubAccounts reports it, that a repository that the sign-in does not cover then uses
// the machine's own credentials, and that a sign-out returns the mode to the token. Issue 2095.
func TestSignInMode(t *testing.T) {
	t.Parallel()
	f := newSignInFixture(t, "sign_in_mode")
	f.github.repos = []standInRepo{repo("Octo", "alpha", true, "")}
	f.signIn(t)
	ctx := session(1)
	if err := f.store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `
INSERT INTO github_accounts (login_key, login, connected_at, refused, user_id, via) VALUES ('maya', 'Maya', now(), false, 2, 'token');
INSERT INTO repositories (id, name, main_branch, remote, remote_omitted) VALUES ('repo', 'beta', 'main', 'https://github.com/Other/beta.git', false);
INSERT INTO repository_folders (id, repository_id, machine_id, resolved_path) VALUES ('folder', 'repo', 'machine', '/work/beta');`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	modeInUse := func() webv1.GithubMode {
		t.Helper()
		accounts, err := f.service.ListGitHubAccounts(ctx, connect.NewRequest(&webv1.ListGitHubAccountsRequest{}))
		if err != nil {
			t.Fatal(err)
		}
		return accounts.Msg.GetModeInUse()
	}
	if got := modeInUse(); got != webv1.GithubMode_GITHUB_MODE_TOKEN {
		t.Fatalf("The mode in use with a sign-in and a token is %v, want the token.", got)
	}
	options := settings.NewService(f.store, nil, nil, t.Context(), settings.Options{})
	if _, err := options.SetServiceSettings(t.Context(), setSettings("sign-in-mode", 1, &webv1.ServiceSettings{
		GithubMode: webv1.GithubMode_GITHUB_MODE_SIGN_IN, GithubAs: webv1.GithubAs_GITHUB_AS_OWNER,
	})); err != nil {
		t.Fatalf("Saving the sign-in as the mode failed: %v", err)
	}
	if got := modeInUse(); got != webv1.GithubMode_GITHUB_MODE_SIGN_IN {
		t.Fatalf("The mode in use after the owner chose the sign-in is %v.", got)
	}
	var reply *linkv1.GetPushTokenResponse
	if err := f.store.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		var err error
		reply, err = f.service.HandOutPushToken(ctx, tx, "machine", &linkv1.GetPushTokenRequest{FolderId: "folder"})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if !reply.GetMachineCredentials() || reply.GetToken() != "" {
		t.Fatal("A repository that the sign-in does not cover must use the machine's own credentials in the sign-in mode.")
	}
	if _, err := f.service.DisconnectGitHub(ctx, keyed(&webv1.DisconnectGitHubRequest{Login: "Octo",
		ConnectedBy: webv1.GithubMode_GITHUB_MODE_SIGN_IN}, "sign-out-mode")); err != nil {
		t.Fatal(err)
	}
	if got := modeInUse(); got != webv1.GithubMode_GITHUB_MODE_TOKEN {
		t.Fatalf("The mode in use after the sign-out is %v, want the token.", got)
	}
	var saved webv1.GithubMode
	if err := f.store.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
		current, err := settings.Read(ctx, tx)
		saved = current.GetGithubMode()
		return err
	}); err != nil || saved != webv1.GithubMode_GITHUB_MODE_TOKEN {
		t.Fatalf("The saved mode after the sign-out is %v, want the token: %v.", saved, err)
	}
}

// setSettings returns a keyed request to replace the service settings from a base revision.
func setSettings(key string, base uint64, next *webv1.ServiceSettings) *connect.Request[webv1.SetServiceSettingsRequest] {
	req := connect.NewRequest(&webv1.SetServiceSettingsRequest{BaseRevision: base, Settings: next})
	req.Header().Set(store.RequestKeyHeader, key)
	return req
}
