package linktest

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/servertest"
)

// s1RepoGitHubToken is the stand-in's one token. It is long enough to be found in any reply or log
// line that leaks it.
const s1RepoGitHubToken = "ghp_pairedCheckTokenThatMustNeverLeave01"

// s1RepoGitHub is a stand-in of GitHub's API: GET /user and GET /user/repos, for one token.
type s1RepoGitHub struct {
	mu    sync.Mutex
	asked int
}

func (g *s1RepoGitHub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	g.mu.Lock()
	g.asked++
	g.mu.Unlock()
	if r.Method != http.MethodGet || r.Header.Get("Authorization") != "Bearer "+s1RepoGitHubToken {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"message":"Bad credentials"}`))
		return
	}
	w.Header().Set("Content-Type", "application/json")
	switch r.URL.Path {
	case "/user":
		_ = json.NewEncoder(w).Encode(map[string]any{"login": "Octo", "id": 1})
	case "/user/repos":
		repos := []map[string]any{}
		if r.URL.Query().Get("page") == "1" || r.URL.Query().Get("page") == "" {
			for _, name := range []string{"shop", "shop-tools", "notes"} {
				repos = append(repos, map[string]any{
					"full_name": "Octo/" + name, "private": name == "notes", "default_branch": "main",
					"clone_url": "https://github.com/Octo/" + name + ".git", "ssh_url": "git@github.com:Octo/" + name + ".git",
					"pushed_at": "2026-11-30T10:00:00Z", "description": "The " + name + " of Octo",
				})
			}
		}
		_ = json.NewEncoder(w).Encode(repos)
	default:
		http.NotFound(w, r)
	}
}

// s1RepoLog keeps the server's log lines for the check.
type s1RepoLog struct {
	mu   sync.Mutex
	data bytes.Buffer
}

func (l *s1RepoLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.data.Write(p)
}

func (l *s1RepoLog) holds(text string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return bytes.Contains(l.data.Bytes(), []byte(text))
}

// P8 of stage 1, part 5. Against a stand-in of GitHub's API, the owner connects a token, searches
// the repositories, tracks one by its SSH link, and removes the account. The token appears in no
// reply and no log line of the server.
func TestS1RepoGitHubAccounts(t *testing.T) {
	t.Parallel()
	requirePostgres(t)
	gitHub := &s1RepoGitHub{}
	api := httptest.NewServer(gitHub)
	t.Cleanup(api.Close)
	log := &s1RepoLog{}
	server := startPairedServer(t, servertest.Options{Password: fixturePassword, GitHubAPI: api.URL, Log: log})
	server.Clients(t) // signs in through the fixture's cookie jar
	client := copyProjectHTTPClient(server.HTTPClient)
	connections := lgtmv1connect.NewConnectionServiceClient(client, server.URL)
	projects := lgtmv1connect.NewProjectServiceClient(client, server.URL)
	noToken := func(what string, reply proto.Message) {
		t.Helper()
		encoded, err := proto.Marshal(reply)
		if err != nil || bytes.Contains(encoded, []byte(s1RepoGitHubToken)) {
			t.Fatalf("The reply of %s carries the token.", what)
		}
	}

	connected, err := connections.ConnectGitHub(t.Context(), s1RepoKeyed(&webv1.ConnectGitHubRequest{Token: s1RepoGitHubToken}))
	if err != nil || connected.Msg.GetAccount().GetLogin() != "Octo" || connected.Msg.GetAccount().GetRefused() {
		t.Fatalf("ConnectGitHub answered %v (%s), want the account Octo.", connected, sprintSevenErr(err))
	}
	noToken("ConnectGitHub", connected.Msg)
	listed, err := connections.ListGitHubAccounts(t.Context(), connect.NewRequest(&webv1.ListGitHubAccountsRequest{}))
	if err != nil || len(listed.Msg.GetAccounts()) != 1 || listed.Msg.GetAccounts()[0].GetLogin() != "Octo" {
		t.Fatalf("ListGitHubAccounts answered %v (%s), want the account Octo.", listed, sprintSevenErr(err))
	}
	noToken("ListGitHubAccounts", listed.Msg)

	search := func() []*webv1.GitHubRepository {
		t.Helper()
		found, err := connections.SearchGitHubRepositories(t.Context(), connect.NewRequest(&webv1.SearchGitHubRepositoriesRequest{Query: "shop"}))
		if err != nil {
			t.Fatalf("SearchGitHubRepositories failed (%s).", sprintSevenErr(err))
		}
		noToken("SearchGitHubRepositories", found.Msg)
		return found.Msg.GetRepositories()
	}
	found := search()
	names := make([]string, 0, len(found))
	for _, repository := range found {
		names = append(names, repository.GetFullName())
	}
	if !slices.Equal(names, []string{"Octo/shop", "Octo/shop-tools"}) || found[0].GetSshLink() != "git@github.com:Octo/shop.git" ||
		found[0].RepositoryId != nil {
		t.Fatalf("The search for shop found %v, want Octo/shop and Octo/shop-tools, neither tracked.", names)
	}

	tracked, err := projects.TrackRepository(t.Context(), s1RepoKeyed(&webv1.TrackRepositoryRequest{Link: found[0].GetSshLink()}))
	if err != nil || !tracked.Msg.GetRepository().GetTracked() || tracked.Msg.GetRepository().GetName() != "shop" {
		t.Fatalf("TrackRepository of the SSH link answered %v (%s), want the tracked repository shop.", tracked, sprintSevenErr(err))
	}
	noToken("TrackRepository", tracked.Msg)
	if again := search(); again[0].GetRepositoryId() != tracked.Msg.GetRepository().GetId() || again[1].RepositoryId != nil {
		t.Fatalf("After tracking, the search shows the repositories %q and %q, want the tracked one on Octo/shop only.",
			again[0].GetRepositoryId(), again[1].GetRepositoryId())
	}

	if _, err := connections.DisconnectGitHub(t.Context(), s1RepoKeyed(&webv1.DisconnectGitHubRequest{Login: "Octo"})); err != nil {
		t.Fatalf("DisconnectGitHub failed (%s).", sprintSevenErr(err))
	}
	listed, err = connections.ListGitHubAccounts(t.Context(), connect.NewRequest(&webv1.ListGitHubAccountsRequest{}))
	if err != nil || len(listed.Msg.GetAccounts()) != 0 {
		t.Fatalf("After the removal ListGitHubAccounts answered %v (%s), want no account.", listed, sprintSevenErr(err))
	}
	_, err = connections.SearchGitHubRepositories(t.Context(), connect.NewRequest(&webv1.SearchGitHubRepositoriesRequest{Query: "shop", Login: proto.String("Octo")}))
	if connect.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("A search of the removed account answered %s, want not_found.", sprintSevenErr(err))
	}

	server.Stop(t)
	if log.holds(s1RepoGitHubToken) || log.holds(strings.ToLower(s1RepoGitHubToken)) {
		t.Fatal("A log line of the server carries the token.")
	}
	gitHub.mu.Lock()
	asked := gitHub.asked
	gitHub.mu.Unlock()
	if asked == 0 {
		t.Fatal("The server never asked the stand-in of GitHub's API.")
	}
}
