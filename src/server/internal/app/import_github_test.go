package app

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/importdestination"
	"github.com/qnlbnsl/lgtm-studio/src/internal/testtime"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

const (
	importPublicAddress  = "42+Octo@users.noreply.github.com"
	importPrivateAddress = "octo@example.test"
)

// importGitHub is a stand-in for GitHub with one person's device sign-in and the pull requests of
// every repository of that person.
type importGitHub struct {
	mu    sync.Mutex
	base  string
	pulls map[string][]map[string]any
	// refuse is the status that answers the opening of a pull request.
	refuse int
}

func gitHubClient(address string) string {
	if address == "" {
		return ""
	}
	return "Iv23liTestClient0001"
}

func startImportGitHub(t *testing.T) *importGitHub {
	t.Helper()
	g := &importGitHub{pulls: map[string][]map[string]any{}}
	server := httptest.NewServer(g)
	t.Cleanup(server.Close)
	g.base = server.URL
	return g
}

func (g *importGitHub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	g.mu.Lock()
	defer g.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	write := func(v any) { _ = json.NewEncoder(w).Encode(v) }
	const token = "ghu_importTokenOfTheStandIn0001"
	switch r.URL.Path {
	case "/login/device/code":
		write(map[string]any{"device_code": "device-code-of-the-stand-in-0001", "user_code": "WDJB-MJHT", "verification_uri": g.base + "/login/device", "expires_in": 900, "interval": 1})
		return
	case "/login/oauth/access_token":
		write(map[string]any{"access_token": token, "expires_in": 28800, "refresh_token": "ghr_importRefreshOfTheStandIn01", "refresh_token_expires_in": 15897600, "token_type": "bearer"})
		return
	}
	if r.Header.Get("Authorization") != "Bearer "+token {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	repository, isPulls := strings.CutSuffix(strings.TrimPrefix(r.URL.Path, "/repos/"), "/pulls")
	switch {
	case r.URL.Path == "/user":
		write(map[string]any{"login": "Octo", "id": 42, "name": "Octo Cat"})
	case r.URL.Path == "/user/emails":
		write([]map[string]any{{"email": importPrivateAddress, "primary": true, "verified": true}})
	case r.URL.Path == "/user/installations":
		write(map[string]any{"total_count": 1, "installations": []map[string]any{{"id": 7, "app_id": 1, "account": map[string]any{"login": "Octo", "id": 42, "type": "User"}, "repository_selection": "all"}}})
	case r.URL.Path == "/user/installations/7/repositories":
		write(map[string]any{"total_count": 1, "repositories": []map[string]any{{"name": "listed", "full_name": "Octo/listed"}}})
	case r.URL.Path == "/user/ssh_signing_keys" && r.Method == http.MethodGet:
		write([]any{})
	case isPulls && r.Method == http.MethodGet:
		write(append([]map[string]any{}, g.pulls[repository]...))
	case isPulls && g.refuse != 0:
		w.WriteHeader(g.refuse)
	case isPulls:
		var asked struct{ Title, Head, Base, Body string }
		_ = json.NewDecoder(r.Body).Decode(&asked)
		pull := map[string]any{"number": len(g.pulls[repository]) + 1, "state": "open", "title": asked.Title, "body": asked.Body,
			"head": map[string]any{"ref": asked.Head, "sha": strings.Repeat("d", 40)}, "base": map[string]any{"ref": asked.Base}}
		g.pulls[repository] = append(g.pulls[repository], pull)
		w.WriteHeader(http.StatusCreated)
		write(pull)
	default:
		http.NotFound(w, r)
	}
}

func (g *importGitHub) opened(repository string) []map[string]any {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.pulls[repository]
}

// signInGitHub connects the person's account through the device flow.
func signInGitHub(t *testing.T, w wholeServer) {
	t.Helper()
	client := lgtmv1connect.NewConnectionServiceClient(w.http, w.cfg.PublicURL)
	started, err := client.StartGitHubSignIn(t.Context(), connect.NewRequest(&webv1.StartGitHubSignInRequest{}))
	sqliteCheck(t, err)
	for limit := time.Now().Add(testtime.Wait(t, 30*time.Second)); ; time.Sleep(50 * time.Millisecond) {
		reply, err := client.GetGitHubSignIn(t.Context(), connect.NewRequest(&webv1.GetGitHubSignInRequest{SignInId: started.Msg.SignInId}))
		sqliteCheck(t, err)
		if reply.Msg.State == webv1.GithubSignInState_GITHUB_SIGN_IN_STATE_SIGNED_IN {
			return
		}
		if reply.Msg.State != webv1.GithubSignInState_GITHUB_SIGN_IN_STATE_WAITING || time.Now().After(limit) {
			t.Fatalf("The sign-in is %s.", reply.Msg.State)
		}
	}
}

// toGitHub starts an import of a repository on GitHub.
func toGitHub(t *testing.T, w wholeServer, automatic bool) (i *wholeImport, repository string) {
	t.Helper()
	repository = "octo/" + strings.ToLower(path.Base(t.Name()))
	r, repo := startImportRunnerOf(t, w, "https://github.com/"+repository+".git", func(r *importRunner) {
		r.checkouts, r.gitHub = newImportCheckouts(r.head), &linkv1.VerifiedImportPush{}
		for _, inventory := range []*webv1.RepositoryInventory{r.checkouts.main, r.checkouts.work} {
			inventory.LocalImportDelivery, inventory.ImportGithubRepository = false, repository
		}
		if automatic {
			r.gitHub.Repository = repository
		}
	})
	i = &wholeImport{importRunner: r, repo: repo,
		requests: lgtmv1connect.NewRequestServiceClient(w.http, w.cfg.PublicURL),
		work:     lgtmv1connect.NewWorkServiceClient(w.http, w.cfg.PublicURL),
		maps:     lgtmv1connect.NewArchitectureServiceClient(w.http, w.cfg.PublicURL)}
	return i, repository
}

// branch is the local branch of the newest project.
func (r *importRunner) branch() (name string) {
	if err := r.db.Read(r.t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
		return tx.QueryRow(ctx, "SELECT branch FROM projects WHERE import_request_id IS NOT NULL").Scan(&name)
	}); err != nil && r.t.Context().Err() == nil {
		r.t.Error(err)
	}
	return name
}

// verified takes the import to its verified commit.
func (i *wholeImport) verified() {
	i.t.Helper()
	i.mapped()
	i.define(skipPreviews)
	i.extras(webv1.ImportExtraChoice_TIMING_AS_YOU_GO, true)
	i.approved(i.delivers("The guide describes the repository."))
	i.build()
	i.call(&linkv1.CallToolRequest{Tool: &linkv1.CallToolRequest_MoveProject{MoveProject: &linkv1.MoveProjectRequest{ToPhaseId: "delivery", Output: "The guide is complete."}}})
}

// button is the owner's "Push and open pull request".
func (i *wholeImport) button() error {
	_, err := i.work.MoveProject(i.t.Context(), projectRequest(&webv1.MoveProjectRequest{ProjectId: i.project, ToPhaseId: "publishing"}, i.key()))
	return err
}

// push returns the publication of the import and answers it with the commit that the branch holds.
func (i *wholeImport) push(remote string) *linkv1.PushBranch {
	i.t.Helper()
	i.delivery(func(phase, problem string) bool {
		if problem != "" {
			i.t.Fatalf("The delivery is in %q: %s", phase, problem)
		}
		return phase == "pushing"
	})
	command := i.next(func(c *linkv1.Command) bool { return c.GetPushBranch() != nil })
	sqliteCheck(i.t, i.stream.Send(&linkv1.OpenRequest{Kind: &linkv1.OpenRequest_CommandResult{CommandResult: &linkv1.CommandResult{
		CommandId: command.GetId(), Attempt: command.GetAttempt(), Outcome: linkv1.CommandOutcome_COMMAND_OUTCOME_DONE, LastEventNumber: i.mark,
		PushBranch: &linkv1.PushBranchResult{RemoteCommit: remote, LocalCommit: i.checkouts.work.Head},
	}}}))
	return command.GetPushBranch()
}

func (i *wholeImport) delivery(want func(phase, problem string) bool) (published, remote string) {
	i.t.Helper()
	for limit := time.Now().Add(testtime.Wait(i.t, 30*time.Second)); ; time.Sleep(50 * time.Millisecond) {
		var phase, problem string
		i.read("SELECT delivery_phase,delivery_error,published_head,remote_head FROM project_merges WHERE project_id=$1", []any{i.project}, &phase, &problem, &published, &remote)
		if want(phase, problem) {
			return published, remote
		}
		if time.Now().After(limit) {
			i.t.Fatalf("The delivery stays in %q with %q.", phase, problem)
		}
	}
}

// An import of a repository of a signed-in account reaches its open pull request, by the button and
// by the automatic delivery. It is one commit under GitHub's no-reply address, unless the owner wants
// the import's own commits.
func TestImportOpensItsPullRequestWithASignIn(t *testing.T) {
	t.Parallel()
	for _, automatic := range []bool{false, true} {
		for _, squash := range []bool{true, false} {
			t.Run(fmt.Sprintf("automatic %v squash %v", automatic, squash), func(t *testing.T) {
				t.Parallel()
				gitHub := startImportGitHub(t)
				wholeServersOn(t, Limits{}, gitHub.base, func(t *testing.T, w wholeServer) {
					signInGitHub(t, w)
					if !squash {
						settings := lgtmv1connect.NewSettingsServiceClient(w.http, w.cfg.PublicURL)
						watch, err := settings.WatchServiceSettings(t.Context(), connect.NewRequest(&webv1.WatchServiceSettingsRequest{}))
						sqliteCheck(t, err)
						if !watch.Receive() {
							t.Fatal(watch.Err())
						}
						current := proto.CloneOf(watch.Msg().GetAll().GetViews()[0].GetSettings())
						_ = watch.Close()
						if !current.GetSquashImports() {
							t.Fatal("The setting is not on by default.")
						}
						current.SquashImports = proto.Bool(false)
						_, err = settings.SetServiceSettings(t.Context(), projectRequest(&webv1.SetServiceSettingsRequest{BaseRevision: current.Revision, Settings: current}, "own-commits"))
						sqliteCheck(t, err)
					}
					i, repository := toGitHub(t, w, automatic)
					i.verified()
					if !automatic {
						sqliteCheck(t, i.button())
					}
					i.stage("publishing")
					head, remote := strings.Repeat("c", 40), strings.Repeat("c", 40)
					if squash {
						remote = strings.Repeat("d", 40)
					}
					push := i.push(remote)
					var title string
					i.read("SELECT name FROM projects WHERE id=$1", []any{i.project}, &title)
					want := &linkv1.ImportCommit{Title: title, Author: &linkv1.GitIdentity{Name: "Octo", Email: importPublicAddress, Sign: true}, BaseCommit: i.head, VerifiedCommit: head, BaseBranch: "main"}
					if !squash {
						want = nil
					}
					if !proto.Equal(push.ImportCommit, want) || (push.VerifiedImport != nil) != automatic || strings.Contains(push.String(), importPrivateAddress) {
						t.Fatalf("The runner was asked for %v.", push)
					}
					published, stored := i.delivery(func(phase, _ string) bool { return phase == "ready" || phase == "check" })
					pulls := gitHub.opened(repository)
					if published != head || stored != remote || len(pulls) != 1 || !strings.HasPrefix(pulls[0]["head"].(map[string]any)["ref"].(string), importdestination.Branch) {
						t.Fatalf("The delivery holds %s and %s with the pull requests %v.", published, stored, pulls)
					}
					var known int
					i.read("SELECT count(*) FROM studio_history WHERE repository_id=$1 AND commit_id=$2", []any{i.repo.Id, remote}, &known)
					if known != 1 {
						t.Fatal("Studio does not know the published commit as its own.")
					}
					if automatic || !squash {
						return
					}
					// A later publication names the commit that it goes on top of.
					i.write("UPDATE project_stages SET phase_id='delivery' WHERE project_id=$1", i.project)
					i.write("UPDATE project_merges SET delivery_phase='blocked' WHERE project_id=$1", i.project)
					sqliteCheck(t, i.button())
					want.PublishedCommit = remote
					if push := i.push(remote); !proto.Equal(push.ImportCommit, want) {
						t.Fatalf("The second publication asked for %v.", push)
					}
				})
			})
		}
	}
}

// The owner reads why Studio cannot publish an import.
func TestImportSaysWhyItCannotBePublished(t *testing.T) {
	t.Parallel()
	gitHub := startImportGitHub(t)
	gitHub.refuse = http.StatusForbidden
	wholeServersOn(t, Limits{}, gitHub.base, func(t *testing.T, w wholeServer) {
		i, repository := toGitHub(t, w, false)
		i.verified()
		if err := i.button(); err == nil || !strings.Contains(err.Error(), "No GitHub account is connected for "+repository+".") {
			t.Fatalf("Without an account the button says %v.", err)
		}
		signInGitHub(t, w)
		i.write("DELETE FROM github_sign_in_installations")
		if err := i.button(); err == nil || !strings.Contains(err.Error(), "The GitHub App of the sign-in is not installed for "+repository+".") {
			t.Fatalf("Without an installation the button says %v.", err)
		}
		signInGitHub(t, w)
		sqliteCheck(t, i.button())
		i.push(strings.Repeat("d", 40))
		i.delivery(func(_, problem string) bool {
			return problem == "GitHub denied permission to open a pull request in "+repository+"."
		})
	})
}
