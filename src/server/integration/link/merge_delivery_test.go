package linktest

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/servertest"
)

// TestBotIdentityMergeReview uses the repository agent and Projects calls to drive the real
// outbox. The stand-in records the identities that open and merge the pull request.
func TestBotIdentityMergeReview(t *testing.T) {
	t.Parallel()
	pulls := &mergeReviewGitHub{botGitHub: newBotGitHub(t)}
	server := httptest.NewUnstartedServer(pulls)
	var protocols http.Protocols
	protocols.SetHTTP1(true)
	protocols.SetUnencryptedHTTP2(true)
	server.Config.Protocols = &protocols
	server.Start()
	t.Cleanup(server.Close)

	f := newS1RepoFixture(t, lifecycleOptions{server: func(opts *servertest.Options) {
		opts.GitHubAPI, opts.GitHubWeb, opts.GitHubNow = server.URL, server.URL, pulls.now
	}})
	web := copyProjectHTTPClient(f.server.HTTPClient)
	bot := &botPaired{s1RepoFixture: f, github: pulls.botGitHub, provider: server.URL, web: web,
		connections: lgtmv1connect.NewConnectionServiceClient(web, f.server.URL), settings: restBSettings(f.server)}
	bot.setRemote(t, "https://github.com/Octo/shop.git")
	sprintSevenGit(t, f.checkout, "config", "commit.gpgSign", "false")
	sprintSevenGit(t, f.checkout, "config", "protocol.https.allow", "never")
	pulls.seed(t, f.checkout)
	bot.connectApp(t)

	const ownerGoal = "Prepare a GitHub merge review"
	f.setTurns(func(start *linkv1.StartAgent, again bool) [][]sprintNineAction {
		if again || openingGoal(start) != ownerGoal {
			return nil
		}
		return [][]sprintNineAction{{nineCall(sprintSevenCall{Tool: "merge_project", Result: "merge", ArgumentsFile: "merge-arguments"})}}
	})
	_, _, repositoryStart := f.repositoryAgent(t, ownerGoal)
	id, lead := f.create(t, &webv1.CreateProjectRequest{Goal: "Deliver the project on GitHub"})
	bot.setProjectActor(t, id, webv1.GithubAs_GITHUB_AS_OWNER)
	worktree := f.leadWorktree(t, lead)
	head := botCommit(t, worktree, "review.txt", "First reviewed commit")
	f.writeArguments(t, repositoryStart, "merge-arguments", map[string]any{"project_id": id, "message": "Deliver this reviewed change."})
	if got := s1RepoText(f.fields(t, repositoryStart, "merge"), "outcome"); got != "waiting_for_owner" {
		t.Fatalf("The merge request answered %q.", got)
	}
	waitForPull := func(head string) *webv1.Project {
		return f.project(t, id, "the published pull request", func(project *webv1.Project) bool {
			merge := project.GetMerge()
			return merge.GetDelivery().GetGithub().GetNumber() == 1 && !merge.GetDeliveryPending() && merge.GetPublishedHead() == head
		})
	}
	project := waitForPull(head)
	pull := project.GetMerge().GetDelivery().GetGithub()
	if pull.GetState() != "OPEN" || pull.GetTitle() != project.GetName() || pull.GetBody() != "Deliver this reviewed change." {
		t.Fatalf("The review recorded %v.", pull)
	}
	remote := pulls.repository("shop")
	if got := sprintSevenGit(t, remote, "rev-parse", "refs/heads/"+project.GetBranch()); got != head {
		t.Fatalf("The published branch has head %s, want %s.", got, head)
	}
	approve := func(head string) {
		t.Helper()
		if _, err := f.projects.ApproveMerge(t.Context(), s1RepoKeyed(&webv1.ApproveMergeRequest{ProjectId: id, ReviewedHead: head})); err != nil {
			t.Fatal(err)
		}
	}
	approve(head)
	f.project(t, id, "GitHub's refusal in the open review", func(project *webv1.Project) bool {
		merge := project.GetMerge()
		return merge.GetState() == webv1.ProjectMergeState_PROJECT_MERGE_STATE_WAITING_FOR_OWNER &&
			merge.GetDelivery().GetGithub().GetState() == "OPEN" && strings.Contains(merge.GetDeliveryError(), "GitHub cannot merge")
	})
	bot.requireBell(t, "GitHub cannot merge this pull request. Check for conflicts or required checks.")
	second := botCommit(t, worktree, "review.txt", "Second reviewed commit")
	waitForPull(second)
	if got := sprintSevenGit(t, remote, "rev-parse", "refs/heads/"+project.GetBranch()); got != second {
		t.Fatalf("The refreshed branch has head %s, want %s.", got, second)
	}
	if _, err := f.projects.ApproveMerge(t.Context(), s1RepoKeyed(&webv1.ApproveMergeRequest{ProjectId: id, ReviewedHead: head})); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("An approval of the old head returned %v.", err)
	}
	approve(second)
	merged := f.project(t, id, "local sync of the GitHub merge", func(project *webv1.Project) bool {
		return project.GetMerge().GetState() == webv1.ProjectMergeState_PROJECT_MERGE_STATE_MERGED
	}).GetMerge()
	if merged.GetDelivery().GetGithub().GetState() != "MERGED" ||
		merged.GetLocalSync() != "The local base checkout was fast-forwarded." ||
		merged.GetMergeCommit() != sprintSevenGit(t, remote, "rev-parse", "main") ||
		merged.GetMergeCommit() != sprintSevenGit(t, f.checkout, "rev-parse", "main") {
		t.Fatalf("The recorded GitHub merge or local sync is wrong: %v.", merged)
	}
	s1RepoRequireMergeCommit(t, f.checkout, "main", merged.GetMergeCommit(), second)
	pulls.muPull.Lock()
	defer pulls.muPull.Unlock()
	if pulls.openedBy != "owner" || pulls.mergedBy != "owner" || pulls.attempts != 2 {
		t.Fatalf("GitHub saw open by %q, merge by %q and %d merge attempts.", pulls.openedBy, pulls.mergedBy, pulls.attempts)
	}
}

type mergeReviewGitHub struct {
	*botGitHub
	muPull                                              sync.Mutex
	head, base, title, body, commit, openedBy, mergedBy string
	attempts                                            int
}

func (g *mergeReviewGitHub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	const path = "/repos/Octo/shop/pulls"
	if r.URL.Path != path && !strings.HasPrefix(r.URL.Path, path+"/") {
		// Git sends its credential only after GitHub asks for one.
		g.botGitHub.servePairedRequest(w, r)
		return
	}
	token, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	scope, valid := g.installationScope(token)
	var identity string
	switch {
	case g.isOwnerToken(token):
		identity = "owner"
	case valid && scope == "shop":
		identity = "bot"
	default:
		botError(w, http.StatusForbidden, "The credential cannot reach this pull request.")
		return
	}
	g.muPull.Lock()
	defer g.muPull.Unlock()
	git := func(args ...string) (string, error) {
		env := []string{"GIT_AUTHOR_NAME=Fixture", "GIT_AUTHOR_EMAIL=fixture@example.invalid",
			"GIT_COMMITTER_NAME=Fixture", "GIT_COMMITTER_EMAIL=fixture@example.invalid"}
		return g.gitObject(r.Context(), "shop", env, nil, args...)
	}
	describe := func() map[string]any {
		sha, _ := git("rev-parse", "refs/heads/"+g.head)
		state := "open"
		if g.commit != "" {
			state = "closed"
		}
		repo := map[string]string{"full_name": "Octo/shop"}
		return map[string]any{"number": 1, "state": state, "title": g.title, "body": g.body,
			"head": map[string]any{"ref": g.head, "sha": sha, "repo": repo},
			"base": map[string]any{"ref": g.base, "repo": repo}, "merged": g.commit != "", "merge_commit_sha": g.commit}
	}
	switch r.Method + " " + r.URL.Path {
	case "GET " + path:
		pulls := []any{}
		if g.head != "" && g.commit == "" {
			pulls = append(pulls, describe())
		}
		botJSON(w, http.StatusOK, pulls)
	case "POST " + path:
		var pull struct{ Title, Body, Head, Base string }
		if !botReadJSON(w, r, &pull) {
			return
		}
		if _, err := git("rev-parse", "--verify", "refs/heads/"+pull.Head); err != nil {
			botError(w, http.StatusUnprocessableEntity, "Push the head before opening the pull request.")
			return
		}
		g.head, g.base, g.title, g.body, g.openedBy = pull.Head, pull.Base, pull.Title, pull.Body, identity
		botJSON(w, http.StatusCreated, describe())
	case "GET " + path + "/1":
		botJSON(w, http.StatusOK, describe())
	case "PUT " + path + "/1/merge":
		var args struct {
			SHA    string
			Method string `json:"merge_method"`
		}
		if !botReadJSON(w, r, &args) {
			return
		}
		head, _ := git("rev-parse", "refs/heads/"+g.head)
		if args.SHA != head || args.Method != "merge" {
			botError(w, http.StatusConflict, "Use the reviewed head and a merge commit.")
			return
		}
		g.attempts++
		if g.attempts == 1 {
			botError(w, http.StatusMethodNotAllowed, "The required check is still running.")
			return
		}
		baseRef := "refs/heads/" + g.base
		base, err := git("rev-parse", baseRef)
		if err == nil {
			g.commit, err = git("commit-tree", head+"^{tree}", "-p", base, "-p", head, "-m", "Merge the reviewed pull request")
		}
		if err == nil {
			_, err = git("update-ref", baseRef, g.commit, base)
		}
		if err != nil {
			g.commit = ""
			botError(w, http.StatusInternalServerError, "The stand-in could not merge the pull request.")
			return
		}
		g.mergedBy = identity
		botJSON(w, http.StatusOK, map[string]any{"merged": true, "sha": g.commit})
	default:
		http.NotFound(w, r)
	}
}
