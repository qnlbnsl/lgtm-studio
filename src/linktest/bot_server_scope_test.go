package linktest

import (
	"net/http/httptest"
	"testing"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/servertest"
)

// The repository agent supplies a real client session. Starting it and enrolling the second
// machine can take more than 20 seconds on a loaded host.
func TestGitHubPushCredentialsStayWithTheMachinesFolder(t *testing.T) {
	t.Parallel()
	github := httptest.NewServer(new(s1RepoGitHub))
	t.Cleanup(github.Close)
	f := newS1RepoFixture(t, lifecycleOptions{server: func(opts *servertest.Options) {
		opts.GitHubAPI, opts.GitHubWeb = github.URL, github.URL
	}})
	connections := lgtmv1connect.NewConnectionServiceClient(copyProjectHTTPClient(f.server.HTTPClient), f.server.URL)
	if _, err := connections.ConnectGitHub(t.Context(), s1RepoKeyed(&webv1.ConnectGitHubRequest{Token: s1RepoGitHubToken})); err != nil {
		t.Fatalf("The server refused the stand-in account (%s).", connect.CodeOf(err))
	}
	if _, err := f.db.Exec(t.Context(), `UPDATE repositories SET remote = $2, remote_omitted = false WHERE id = $1`,
		f.repositoryID, "https://github.com/Octo/shop.git"); err != nil {
		t.Fatal("The check could not save the stand-in repository's remote.")
	}
	f.setTurns(func(_ *linkv1.StartAgent, _ bool) [][]sprintNineAction {
		return [][]sprintNineAction{{nineCall(sprintSevenCall{Tool: "list_projects", Result: "projects"})}}
	})
	_, project, start := f.repositoryAgent(t, "List projects before checking the machine's push credential")
	f.fields(t, start, "projects")
	var sessionToken string
	for _, call := range f.relay.sideCalls() {
		if call.method == "CallTool" && !call.failed {
			sessionToken = call.token
		}
	}
	if sessionToken == "" {
		t.Fatal("The running client sent no authenticated tool call.")
	}
	self := f.project(t, project, "the repository agent's folder", func(p *webv1.Project) bool {
		return p.GetFolderId() != ""
	}).GetFolderId()
	otherMachine := join(t, f.page, newClient(t, new(diagnostics)), f.relay.address)
	otherFolder := newPairedID()
	if _, err := f.db.Exec(t.Context(), `INSERT INTO repository_folders (id, repository_id, machine_id, resolved_path)
VALUES ($1, $2, $3, $4)`, otherFolder, f.repositoryID, otherMachine, t.TempDir()); err != nil {
		t.Fatal("The check could not save the second machine's folder.")
	}
	request := func(folder string) *connect.Request[linkv1.GetPushTokenRequest] {
		req := connect.NewRequest(&linkv1.GetPushTokenRequest{FolderId: folder})
		req.Header().Set(sprintSevenTokenHeader, sessionToken)
		return req
	}
	link := f.server.Link()
	credentials, err := link.GetPushToken(t.Context(), request(self))
	if err != nil || credentials.Msg.GetToken() != s1RepoGitHubToken || credentials.Msg.GetRepository() != "Octo/shop" {
		t.Fatalf("The machine did not receive its folder's GitHub credential (%s).", connect.CodeOf(err))
	}
	if reply, err := link.GetPushToken(t.Context(), request(otherFolder)); reply != nil || connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Fatalf("The server did not deny the same request for the second machine's folder (%s).", connect.CodeOf(err))
	}
}
