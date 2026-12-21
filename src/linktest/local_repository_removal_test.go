package linktest

import (
	"os"
	"testing"
	"time"

	"connectrpc.com/connect"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/servertest"
)

func TestLocalRepositoryRemovalAndReplacement(t *testing.T) {
	t.Parallel()
	requirePostgres(t)
	f := newProjectFixture(t, servertest.Options{}, relayControls{})
	approve(t, f.page, f.id, "Repository fixture")
	startClient(t, f.opts)
	_ = receive(t, f.relay.legs, "the approved fixture stream")
	waitFor(t, 10*time.Second, "the machine to come online", func() bool {
		clients, _ := snapshot(t.Context(), f.page)
		for _, client := range clients {
			if client.GetId() == f.id && client.GetState() == webv1.ClientState_CLIENT_STATE_ONLINE {
				return true
			}
		}
		return false
	})

	checkout, _, _ := gitCheckout(t)
	add := func() *webv1.AddRepositoryResponse {
		t.Helper()
		return requireAddReply(t, addFolder(t.Context(), f.projects, f.id, newPairedID(), checkout), f.id, checkout)
	}
	remove := func(repository string) {
		t.Helper()
		if _, err := f.projects.UntrackRepository(t.Context(), s1RepoKeyed(&webv1.UntrackRepositoryRequest{RepositoryId: repository})); err != nil {
			t.Fatalf("Remove refused the local repository: %v.", err)
		}
	}
	first, err := itemSevenGit(checkout, "rev-parse", "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	attached := add()
	if repo := attached.GetRepository(); repo.GetTracked() || repo.GetFirstCommit() != first {
		t.Fatal("Add must attach the original checkout as a local repository.")
	}
	if err := os.Rename(checkout, checkout+"-original"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(checkout, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := itemSevenGit(checkout, "init", "--initial-branch=main"); err != nil {
		t.Fatal(err)
	}
	if _, err := itemSevenGit(checkout, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.test", "-c", "commit.gpgsign=false", "commit", "--allow-empty", "-m", "Replacement checkout."); err != nil {
		t.Fatal(err)
	}
	second, err := itemSevenGit(checkout, "rev-parse", "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	requireAddRefusal(t, addFolder(t.Context(), f.projects, f.id, newPairedID(), checkout),
		connect.CodeFailedPrecondition, "The folder at this path holds another repository.")
	remove(attached.GetRepository().GetId())
	for path, want := range map[string]string{checkout: second, checkout + "-original": first} {
		if got, err := itemSevenGit(path, "rev-parse", "HEAD"); err != nil || got != want {
			t.Fatalf("Remove changed a checkout on disk: got %q, want %q, error %v.", got, want, err)
		}
	}
	replacement := add()
	if replacement.GetRepository().GetId() == attached.GetRepository().GetId() || replacement.GetRepository().GetFirstCommit() != second ||
		replacement.GetFolder().GetId() == attached.GetFolder().GetId() {
		t.Fatal("The reused path must attach the replacement as a new repository and folder.")
	}
	remove(replacement.GetRepository().GetId())
	if restored := add(); restored.GetRepository().GetId() == replacement.GetRepository().GetId() || restored.GetRepository().GetFirstCommit() != second {
		t.Fatal("The same checkout must be attachable after removal.")
	}
}
