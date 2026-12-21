package connections_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"

	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/connections"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
)

// The tokens of the stand-in. Each is long enough to be found in any reply or row that leaks it.
const (
	octoToken  = "ghp_octoTOKENthatMustNeverLeave0001"
	hubotToken = "ghp_hubotTOKENthatMustNeverLeave002"
	badToken   = "ghp_refusedTOKENthatGitHubRefuses03"
)

type standInRepo struct {
	FullName      string  `json:"full_name"`
	Private       bool    `json:"private"`
	Description   *string `json:"description"`
	DefaultBranch string  `json:"default_branch"`
	CloneURL      string  `json:"clone_url"`
	SSHURL        string  `json:"ssh_url"`
	PushedAt      *string `json:"pushed_at"`
}

// gitHub is a stand-in of GitHub's API: GET /user and GET /user/repos, by bearer token.
type gitHub struct {
	mu     sync.Mutex
	logins map[string]string
	repos  map[string][]standInRepo
	calls  int
}

func (g *gitHub) setToken(token, login string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if login == "" {
		delete(g.logins, token)
		return
	}
	g.logins[token] = login
}

func (g *gitHub) callCount() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.calls
}

func (g *gitHub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.calls++
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	login := g.logins[token]
	if !ok || login == "" {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"message":"Bad credentials"}`))
		return
	}
	w.Header().Set("Content-Type", "application/json")
	switch r.URL.Path {
	case "/user":
		_ = json.NewEncoder(w).Encode(map[string]any{"login": login, "id": 1})
	case "/user/repos":
		perPage, _ := strconv.Atoi(r.URL.Query().Get("per_page"))
		page, _ := strconv.Atoi(r.URL.Query().Get("page"))
		if perPage <= 0 {
			perPage = 30
		}
		if page <= 0 {
			page = 1
		}
		all := g.repos[login]
		start := min((page-1)*perPage, len(all))
		end := min(start+perPage, len(all))
		_ = json.NewEncoder(w).Encode(all[start:end])
	default:
		http.NotFound(w, r)
	}
}

// memorySecrets is the test's OpenBao: it keeps each secret by name.
type memorySecrets struct {
	mu     sync.Mutex
	values map[string][]byte
}

func (m *memorySecrets) WriteSecret(_ context.Context, name string, value []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.values[name] = bytes.Clone(value)
	return nil
}

func (m *memorySecrets) ReadSecret(_ context.Context, name string) ([]byte, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	value, ok := m.values[name]
	return bytes.Clone(value), ok, nil
}

func (m *memorySecrets) DeleteSecret(_ context.Context, name string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.values, name)
	return nil
}

func (m *memorySecrets) names() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	var names []string
	for name := range m.values {
		names = append(names, name)
	}
	return names
}

type fixture struct {
	store   *store.Store
	service *connections.Service
	github  *gitHub
	secrets *memorySecrets
	apiBase string
}

func newFixture(t *testing.T, schema string) *fixture {
	t.Helper()
	config := storetest.NewDatabase(t, schema)
	ctx := t.Context()
	s, err := store.Open(ctx, config, store.ConnectionPolicy{})
	if err != nil {
		t.Fatalf("Opening the fixture store failed: %v", err)
	}
	t.Cleanup(s.Close)
	if err := s.Migrate(ctx, machines.Migrations(), projects.Migrations(), connections.Migrations()); err != nil {
		t.Fatalf("Applying the migrations failed: %v", err)
	}
	gh := &gitHub{logins: map[string]string{}, repos: map[string][]standInRepo{}}
	api := httptest.NewServer(gh)
	t.Cleanup(api.Close)
	secrets := &memorySecrets{values: map[string][]byte{}}
	service, err := connections.NewService(s, secrets, connections.Options{APIBase: api.URL})
	if err != nil {
		t.Fatalf("NewService refused the loopback stand-in: %v", err)
	}
	return &fixture{store: s, service: service, github: gh, secrets: secrets, apiBase: api.URL}
}

func keyed[T any](msg *T, key string) *connect.Request[T] {
	req := connect.NewRequest(msg)
	if key != "" {
		req.Header().Set(store.RequestKeyHeader, key)
	}
	return req
}

func requireCode(t *testing.T, err error, code connect.Code) {
	t.Helper()
	if connect.CodeOf(err) != code {
		t.Fatalf("The call returned %v, want the code %s.", err, code)
	}
}

func repo(owner, name string, private bool, description string) standInRepo {
	pushed := "2026-11-30T10:00:00Z"
	r := standInRepo{
		FullName: owner + "/" + name, Private: private, DefaultBranch: "main",
		CloneURL: "https://github.com/" + owner + "/" + name + ".git",
		SSHURL:   "git@github.com:" + owner + "/" + name + ".git",
		PushedAt: &pushed,
	}
	if description != "" {
		r.Description = &description
	}
	return r
}

// noToken fails when a reply carries any token of the stand-in.
func noToken(t *testing.T, msg proto.Message) {
	t.Helper()
	encoded, err := proto.Marshal(msg)
	if err != nil {
		t.Fatal(err)
	}
	for _, token := range []string{octoToken, hubotToken, badToken} {
		if bytes.Contains(encoded, []byte(token)) {
			t.Fatalf("A reply carries a token.")
		}
	}
}

// The owner connects an account, finds its repositories, sees the stored one, and removes it.
func TestConnectSearchAndDisconnect(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "connections_flow")
	ctx := t.Context()
	f.github.setToken(octoToken, "Octo")
	f.github.repos["Octo"] = []standInRepo{
		repo("Octo", "alpha", false, "The first tool"),
		repo("Octo", "beta", true, ""),
		repo("octo-org", "gamma", false, "Alpha's helper"),
	}
	// A stored repository whose remote names Octo/alpha without the user name of its SSH link. A
	// removed repository with the same remote and a lower identifier is not stored any more.
	err := f.store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO repositories (id, name, main_branch, remote, remote_omitted, removed)
VALUES ('repo-alpha', 'alpha', 'main', 'ssh://github.com/octo/Alpha', false, false),
       ('repo-aaa', 'alpha', 'main', 'ssh://github.com/octo/Alpha', false, true)`)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}

	connected, err := f.service.ConnectGitHub(ctx, keyed(&lgtmv1.ConnectGitHubRequest{Token: octoToken}, "connect-1"))
	if err != nil {
		t.Fatalf("ConnectGitHub failed: %v", err)
	}
	account := connected.Msg.GetAccount()
	if account.GetLogin() != "Octo" || account.GetRefused() || account.GetConnectedAt() == nil {
		t.Fatalf("ConnectGitHub returned %v, want the login Octo, not refused, with a time.", account)
	}
	noToken(t, connected.Msg)
	if names := f.secrets.names(); len(names) != 1 || !bytes.Equal(f.secrets.values[names[0]], []byte(octoToken)) {
		t.Fatalf("The token must be kept as one secret, got the names %v.", names)
	}
	var leaked bool
	err = f.store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		return tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM github_accounts a WHERE a::text LIKE '%' || $1 || '%')
   OR EXISTS (SELECT 1 FROM receipts r WHERE encode(r.reply, 'escape') LIKE '%' || $1 || '%')`, octoToken).Scan(&leaked)
	})
	if err != nil || leaked {
		t.Fatalf("The token must not reach the database (leaked %t, error %v).", leaked, err)
	}

	listed, err := f.service.ListGitHubAccounts(ctx, connect.NewRequest(&lgtmv1.ListGitHubAccountsRequest{}))
	if err != nil || len(listed.Msg.GetAccounts()) != 1 || listed.Msg.GetAccounts()[0].GetLogin() != "Octo" {
		t.Fatalf("ListGitHubAccounts returned %v and %v, want the one account Octo.", listed, err)
	}

	found, err := f.service.SearchGitHubRepositories(ctx, connect.NewRequest(&lgtmv1.SearchGitHubRepositoriesRequest{Query: "ALPHA"}))
	if err != nil {
		t.Fatalf("SearchGitHubRepositories failed: %v", err)
	}
	noToken(t, found.Msg)
	got := found.Msg.GetRepositories()
	if len(got) != 2 || found.Msg.NextPageToken != nil {
		t.Fatalf("The search for ALPHA returned %d repositories and a next page %v, want alpha and gamma on one page.", len(got), found.Msg.NextPageToken)
	}
	alpha := got[0]
	if alpha.GetFullName() != "Octo/alpha" || alpha.GetLogin() != "Octo" || alpha.GetPrivate() ||
		alpha.GetDescription() != "The first tool" || alpha.GetDefaultBranch() != "main" ||
		alpha.GetHttpsLink() != "https://github.com/Octo/alpha.git" || alpha.GetSshLink() != "git@github.com:Octo/alpha.git" ||
		alpha.GetPushedAt().AsTime() != time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC) || alpha.GetRepositoryId() != "repo-alpha" {
		t.Errorf("The repository alpha came back as %v.", alpha)
	}
	if got[1].GetFullName() != "octo-org/gamma" || got[1].RepositoryId != nil {
		t.Errorf("The second repository came back as %v, want octo-org/gamma with no stored repository.", got[1])
	}

	if _, err := f.service.DisconnectGitHub(ctx, keyed(&lgtmv1.DisconnectGitHubRequest{Login: "octo"}, "disconnect-1")); err != nil {
		t.Fatalf("DisconnectGitHub failed: %v", err)
	}
	if names := f.secrets.names(); len(names) != 0 {
		t.Errorf("DisconnectGitHub must delete the token, the secrets %v remain.", names)
	}
	listed, err = f.service.ListGitHubAccounts(ctx, connect.NewRequest(&lgtmv1.ListGitHubAccountsRequest{}))
	if err != nil || len(listed.Msg.GetAccounts()) != 0 {
		t.Fatalf("After the removal ListGitHubAccounts returned %v and %v, want no account.", listed, err)
	}
	// A retry of the removal with the same request key returns the receipt.
	if _, err := f.service.DisconnectGitHub(ctx, keyed(&lgtmv1.DisconnectGitHubRequest{Login: "octo"}, "disconnect-1")); err != nil {
		t.Errorf("The retry of DisconnectGitHub returned %v, want the stored receipt.", err)
	}
}

// Refused requests store nothing, and a token at the byte limit reaches GitHub and connects.
func TestConnectRefusals(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "connections_refusals")
	ctx := t.Context()

	_, err := f.service.ConnectGitHub(ctx, keyed(&lgtmv1.ConnectGitHubRequest{Token: badToken}, "connect-bad"))
	requireCode(t, err, connect.CodeInvalidArgument)
	if strings.Contains(err.Error(), badToken) {
		t.Error("The refusal repeats the token.")
	}

	calls := f.github.callCount()
	_, err = f.service.ConnectGitHub(ctx, keyed(&lgtmv1.ConnectGitHubRequest{Token: octoToken}, ""))
	requireCode(t, err, connect.CodeInvalidArgument)
	_, err = f.service.ConnectGitHub(ctx, keyed(&lgtmv1.ConnectGitHubRequest{Token: "has a space"}, "connect-space"))
	requireCode(t, err, connect.CodeInvalidArgument)
	_, err = f.service.ConnectGitHub(ctx, keyed(&lgtmv1.ConnectGitHubRequest{Token: strings.Repeat("a", 8193)}, "connect-long"))
	requireCode(t, err, connect.CodeInvalidArgument)
	if f.github.callCount() != calls {
		t.Error("A request that the server refuses on its own must not reach GitHub.")
	}

	_, err = f.service.DisconnectGitHub(ctx, keyed(&lgtmv1.DisconnectGitHubRequest{Login: "nobody"}, "disconnect-none"))
	requireCode(t, err, connect.CodeNotFound)

	if names := f.secrets.names(); len(names) != 0 {
		t.Errorf("A refused connection stored the secrets %v.", names)
	}
	listed, err := f.service.ListGitHubAccounts(ctx, connect.NewRequest(&lgtmv1.ListGitHubAccountsRequest{}))
	if err != nil || len(listed.Msg.GetAccounts()) != 0 {
		t.Fatalf("ListGitHubAccounts returned %v and %v, want no account.", listed, err)
	}

	maxToken := strings.Repeat("a", 8192)
	f.github.setToken(maxToken, "Octo")
	connected, err := f.service.ConnectGitHub(ctx, keyed(&lgtmv1.ConnectGitHubRequest{Token: maxToken}, "connect-at-limit"))
	if err != nil || connected.Msg.GetAccount().GetLogin() != "Octo" {
		t.Fatalf("The 8,192-byte token did not connect to the stand-in account (%s).", connect.CodeOf(err))
	}
	if f.github.callCount() != calls+1 {
		t.Error("The accepted token should be checked once with GitHub.")
	}
	kept, found, err := f.secrets.ReadSecret(ctx, "github/octo")
	if err != nil || !found || string(kept) != maxToken {
		t.Error("The vault did not keep the complete 8,192-byte token.")
	}
}

// A search pages through every account, and an account whose token GitHub refuses is marked.
func TestSearchPagesAndMarksRefusedAccounts(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "connections_pages")
	ctx := t.Context()
	f.github.setToken(octoToken, "octo")
	f.github.setToken(hubotToken, "hubot")
	for i := range 130 {
		f.github.repos["octo"] = append(f.github.repos["octo"], repo("octo", fmt.Sprintf("tool-%03d", i), false, ""))
	}
	f.github.repos["hubot"] = []standInRepo{repo("hubot", "chat", false, "")}
	for i, token := range []string{octoToken, hubotToken} {
		if _, err := f.service.ConnectGitHub(ctx, keyed(&lgtmv1.ConnectGitHubRequest{Token: token}, fmt.Sprint("connect-", i))); err != nil {
			t.Fatalf("ConnectGitHub failed: %v", err)
		}
	}

	seen := map[string]bool{}
	var pageToken *string
	for range 10 {
		res, err := f.service.SearchGitHubRepositories(ctx, connect.NewRequest(&lgtmv1.SearchGitHubRepositoriesRequest{PageToken: pageToken}))
		if err != nil {
			t.Fatalf("SearchGitHubRepositories failed: %v", err)
		}
		for _, r := range res.Msg.GetRepositories() {
			if seen[r.GetFullName()] {
				t.Fatalf("The repository %s came twice.", r.GetFullName())
			}
			seen[r.GetFullName()] = true
		}
		pageToken = res.Msg.NextPageToken
		if pageToken == nil {
			break
		}
	}
	if len(seen) != 131 || !seen["hubot/chat"] || !seen["octo/tool-129"] {
		t.Fatalf("The pages held %d repositories, want all 131 of both accounts.", len(seen))
	}

	tampered := "not-a-page-token"
	_, err := f.service.SearchGitHubRepositories(ctx, connect.NewRequest(&lgtmv1.SearchGitHubRepositoriesRequest{PageToken: &tampered}))
	requireCode(t, err, connect.CodeInvalidArgument)
	_, err = f.service.SearchGitHubRepositories(ctx, connect.NewRequest(&lgtmv1.SearchGitHubRepositoriesRequest{Query: strings.Repeat("q", 257)}))
	requireCode(t, err, connect.CodeInvalidArgument)
	missing := "nobody"
	_, err = f.service.SearchGitHubRepositories(ctx, connect.NewRequest(&lgtmv1.SearchGitHubRepositoriesRequest{Login: &missing}))
	requireCode(t, err, connect.CodeNotFound)

	// GitHub now refuses octo's token. A search of every account still finds hubot's repository.
	f.github.setToken(octoToken, "")
	res, err := f.service.SearchGitHubRepositories(ctx, connect.NewRequest(&lgtmv1.SearchGitHubRepositoriesRequest{Query: "chat"}))
	if err != nil || len(res.Msg.GetRepositories()) != 1 || res.Msg.GetRepositories()[0].GetFullName() != "hubot/chat" {
		t.Fatalf("The search returned %v and %v, want hubot/chat.", res, err)
	}
	refused := map[string]bool{}
	listed, err := f.service.ListGitHubAccounts(ctx, connect.NewRequest(&lgtmv1.ListGitHubAccountsRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	for _, account := range listed.Msg.GetAccounts() {
		refused[account.GetLogin()] = account.GetRefused()
	}
	if len(refused) != 2 || !refused["octo"] || refused["hubot"] {
		t.Fatalf("The accounts are %v, want octo refused and hubot not.", refused)
	}
	// A search of the refused account alone says so.
	octo := "octo"
	_, err = f.service.SearchGitHubRepositories(ctx, connect.NewRequest(&lgtmv1.SearchGitHubRepositoriesRequest{Login: &octo}))
	requireCode(t, err, connect.CodeFailedPrecondition)

	// After GitHub takes the token again, the next search clears the mark.
	f.github.setToken(octoToken, "octo")
	if _, err := f.service.SearchGitHubRepositories(ctx, connect.NewRequest(&lgtmv1.SearchGitHubRepositoriesRequest{Login: &octo, Query: "tool-129"})); err != nil {
		t.Fatalf("The search failed: %v", err)
	}
	listed, err = f.service.ListGitHubAccounts(ctx, connect.NewRequest(&lgtmv1.ListGitHubAccountsRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	for _, account := range listed.Msg.GetAccounts() {
		if account.GetRefused() {
			t.Errorf("The account %s is still marked refused.", account.GetLogin())
		}
	}
}

// The production address of GitHub's API is HTTPS; plain HTTP is allowed only to loopback.
func TestNewServiceChecksTheAPIAddress(t *testing.T) {
	t.Parallel()
	for _, base := range []string{"http://api.github.com", "ftp://127.0.0.1", "https://user:pw@api.github.com", "https://api.github.com/path?q=1"} {
		if _, err := connections.NewService(nil, &memorySecrets{}, connections.Options{APIBase: base}); err == nil {
			t.Errorf("NewService accepted the address %q.", base)
		}
	}
	for _, base := range []string{"", "https://api.github.com", "http://127.0.0.1:9", "https://ghe.example.test/api/v3"} {
		if _, err := connections.NewService(nil, &memorySecrets{}, connections.Options{APIBase: base}); err != nil {
			t.Errorf("NewService refused the address %q: %v", base, err)
		}
	}
}

// cancelingSecrets keeps a secret and then cancels the call, so that the account's row does not
// commit after the token was written.
type cancelingSecrets struct {
	*memorySecrets
	cancel context.CancelFunc
}

func (c *cancelingSecrets) WriteSecret(ctx context.Context, name string, value []byte) error {
	err := c.memorySecrets.WriteSecret(ctx, name, value)
	c.cancel()
	return err
}

// TestKeyedConnectWritesTheTokenOnce covers finding m4 of review s1-review-server-usage-api. A
// request key that was used for another account, and a late retry of an earlier connection, change
// nothing in OpenBao. A new account whose row does not commit leaves no token behind.
func TestKeyedConnectWritesTheTokenOnce(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "connections_keyed")
	ctx := t.Context()
	const newerOctoToken = "ghp_octoNEWERtokenThatReplacesTheOld4"
	f.github.setToken(octoToken, "Octo")
	f.github.setToken(newerOctoToken, "Octo")
	f.github.setToken(hubotToken, "Hubot")

	if _, err := f.service.ConnectGitHub(ctx, keyed(&lgtmv1.ConnectGitHubRequest{Token: octoToken}, "connect-a")); err != nil {
		t.Fatalf("ConnectGitHub failed: %v", err)
	}
	_, err := f.service.ConnectGitHub(ctx, keyed(&lgtmv1.ConnectGitHubRequest{Token: hubotToken}, "connect-a"))
	requireCode(t, err, connect.CodeAlreadyExists)
	if _, ok, _ := f.secrets.ReadSecret(ctx, "github/hubot"); ok {
		t.Error("A request key of another account left that account's token in OpenBao.")
	}

	if _, err := f.service.ConnectGitHub(ctx, keyed(&lgtmv1.ConnectGitHubRequest{Token: newerOctoToken}, "connect-b")); err != nil {
		t.Fatalf("The newer connection failed: %v", err)
	}
	// A late retry of the first connection returns its receipt and keeps the newer token.
	if _, err := f.service.ConnectGitHub(ctx, keyed(&lgtmv1.ConnectGitHubRequest{Token: octoToken}, "connect-a")); err != nil {
		t.Fatalf("The late retry returned %v, want the receipt.", err)
	}
	if value, _, _ := f.secrets.ReadSecret(ctx, "github/octo"); !bytes.Equal(value, []byte(newerOctoToken)) {
		t.Error("A late retry of an earlier connection wrote its token over the newer one.")
	}

	canceled, cancel := context.WithCancel(ctx)
	defer cancel()
	secrets := &cancelingSecrets{memorySecrets: &memorySecrets{values: map[string][]byte{}}, cancel: cancel}
	service, err := connections.NewService(f.store, secrets, connections.Options{APIBase: f.apiBase})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.ConnectGitHub(canceled, keyed(&lgtmv1.ConnectGitHubRequest{Token: hubotToken}, "connect-c")); err == nil {
		t.Fatal("A connection whose call ended before its row committed succeeded.")
	}
	if names := secrets.names(); len(names) != 0 {
		t.Errorf("A new account whose row did not commit left the secrets %v in OpenBao.", names)
	}
}

// callKey tags the context of one call of the race test, "a" or "b".
type callKey struct{}

// raceSecrets is the race test's OpenBao. It calls a hook after each write, inside the write's
// transaction, and closes deleted at the first deletion.
type raceSecrets struct {
	*memorySecrets
	afterWrite func(context.Context)
	deleted    chan struct{}
	once       sync.Once
}

func (r *raceSecrets) WriteSecret(ctx context.Context, name string, value []byte) error {
	err := r.memorySecrets.WriteSecret(ctx, name, value)
	r.afterWrite(ctx)
	return err
}

func (r *raceSecrets) DeleteSecret(ctx context.Context, name string) error {
	err := r.memorySecrets.DeleteSecret(ctx, name)
	r.once.Do(func() { close(r.deleted) })
	return err
}

// beginGate holds the start of a transaction of call "a", once armed, until it is released. It
// lets the race test place call "a"'s cleanup after call "b"'s write of the token.
type beginGate struct {
	armed   atomic.Bool
	release chan struct{}
}

func (g *beginGate) TraceQueryStart(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryStartData) context.Context {
	if ctx.Value(callKey{}) == "a" && g.armed.Load() && strings.HasPrefix(strings.ToLower(data.SQL), "begin") {
		select {
		case <-g.release:
		case <-time.After(10 * time.Second):
		}
	}
	return ctx
}

func (g *beginGate) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

// TestConcurrentConnectKeepsTheStoredToken covers finding m1 of review s1-review-today-server.
// Call A inserts a new account, writes its token and then fails before its row commits. Call B,
// a connection of the same login with another request key, inserts the row and writes its token.
// A's cleanup runs while B has not committed yet. After both calls the account is connected, so
// its token from B must still be in OpenBao.
func TestConcurrentConnectKeepsTheStoredToken(t *testing.T) {
	t.Parallel()
	config := storetest.NewDatabase(t, "connections_race")
	gate := &beginGate{release: make(chan struct{})}
	config.ConnConfig.Tracer = gate
	ctx := t.Context()
	s, err := store.Open(ctx, config, store.ConnectionPolicy{})
	if err != nil {
		t.Fatalf("Opening the fixture store failed: %v", err)
	}
	t.Cleanup(s.Close)
	if err := s.Migrate(ctx, machines.Migrations(), projects.Migrations(), connections.Migrations()); err != nil {
		t.Fatalf("Applying the migrations failed: %v", err)
	}
	const newerOctoToken = "ghp_octoNEWERtokenThatReplacesTheOld4"
	gh := &gitHub{logins: map[string]string{octoToken: "Octo", newerOctoToken: "Octo"}, repos: map[string][]standInRepo{}}
	api := httptest.NewServer(gh)
	t.Cleanup(api.Close)

	// waitingOnLock reports whether a session of the fixture's database waits on a lock.
	waitingOnLock := func() bool {
		var waiting bool
		_ = s.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
			return tx.QueryRow(ctx, `
SELECT EXISTS (SELECT FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock')`).Scan(&waiting)
		})
		return waiting
	}
	poll := func(done func() bool) {
		for deadline := time.Now().Add(10 * time.Second); !done() && time.Now().Before(deadline); {
			time.Sleep(5 * time.Millisecond)
		}
	}

	ctxA, cancelA := context.WithCancel(context.WithValue(ctx, callKey{}, "a"))
	defer cancelA()
	ctxB := context.WithValue(ctx, callKey{}, "b")
	secrets := &raceSecrets{memorySecrets: &memorySecrets{values: map[string][]byte{}}, deleted: make(chan struct{})}
	service, err := connections.NewService(s, secrets, connections.Options{APIBase: api.URL})
	if err != nil {
		t.Fatal(err)
	}
	resultB := make(chan error, 1)
	secrets.afterWrite = func(ctx context.Context) {
		switch ctx.Value(callKey{}) {
		case "a":
			// B starts and waits behind A's row. Then A's call ends before its row commits.
			go func() {
				_, err := service.ConnectGitHub(ctxB, keyed(&lgtmv1.ConnectGitHubRequest{Token: newerOctoToken}, "connect-b"))
				resultB <- err
			}()
			poll(waitingOnLock)
			gate.armed.Store(true)
			cancelA()
		case "b":
			// A's cleanup starts now, and B commits once the cleanup deleted a token or waits on
			// a lock.
			close(gate.release)
			poll(func() bool {
				select {
				case <-secrets.deleted:
					return true
				default:
					return waitingOnLock()
				}
			})
		}
	}

	if _, err := service.ConnectGitHub(ctxA, keyed(&lgtmv1.ConnectGitHubRequest{Token: octoToken}, "connect-a")); err == nil {
		t.Fatal("A connection whose call ended before its row committed succeeded.")
	}
	if err := <-resultB; err != nil {
		t.Fatalf("The second connection failed: %v", err)
	}
	if value, ok, _ := secrets.ReadSecret(ctx, "github/octo"); !ok || !bytes.Equal(value, []byte(newerOctoToken)) {
		t.Errorf("The connected account's token in OpenBao is %q (found %v), want the second connection's token.", value, ok)
	}
}

func TestDesktopChecksGitHubTokens(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "desktop_github")
	ctx := t.Context()
	f.github.setToken(octoToken, "octo")
	if _, err := f.service.ConnectGitHub(ctx, keyed(&lgtmv1.ConnectGitHubRequest{Token: octoToken}, "desktop-token")); err != nil {
		t.Fatal(err)
	}
	for _, login := range []string{"", "octo"} {
		f.github.setToken(octoToken, login)
		requests := make(chan struct{}, 1)
		requests <- struct{}{}
		close(requests)
		f.service.RunLocalChecks(ctx, requests)
		reply, err := f.service.ListGitHubAccounts(ctx, connect.NewRequest(&lgtmv1.ListGitHubAccountsRequest{}))
		if err != nil || len(reply.Msg.Accounts) != 1 || reply.Msg.Accounts[0].Refused != (login == "") {
			t.Fatal("desktop did not refresh the GitHub account status")
		}
	}
}
