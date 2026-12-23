package linktest

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// restFCheckoutFile is an action file that checks out its own repository with a ref, the whole history and
// a token, as the workflows of many repositories do, and then reads a file of the checkout.
const restFCheckoutFile = `name: Checkout
on: push
jobs:
  read:
    name: Read ${{ matrix.part }}
    runs-on: ubuntu-latest
    strategy:
      matrix:
        part: [one]
    steps:
      - uses: actions/checkout@v4
        with:
          ref: ${{ github.event.pull_request.head.sha || github.sha }}
          fetch-depth: 0
          token: ${{ secrets.PUSH_TOKEN }}
      - name: Read
        run: |
          echo "repository=$GITHUB_REPOSITORY"
          echo "head=$(git rev-parse HEAD)"
          cat unpushed.txt
`

// The repository's actions/checkout uses the run's worktree. The repository was pushed to a local path,
// and the run's commit was never pushed. Its remote then names a GitHub repository whose name differs from
// the checkout's folder, which no run may reach. A run of a file whose checkout names a ref, fetch-depth 0
// and a token passes without a GitHub token and without a fetch. Its next step reads a file that only the
// run's commit holds, sees that commit as HEAD, and sees the repository as the remote's owner/name, not
// the runner's fallback of local/ and the folder's name.
//
// The check starts a server and a runner and runs the pinned agent runner once, so it can take longer than 20
// seconds on a loaded host; it waits for no limit of the product.
func TestStageTwoRestFCheckoutUsesTheLocalWorktree(t *testing.T) {
	t.Parallel()
	restFRequireRunner(t)
	f := newRestFFixture(t, false)

	remote := filepath.Join(f.home, "remote.git")
	if err := os.Mkdir(remote, 0o700); err != nil {
		t.Fatal(err)
	}
	sprintSevenGit(t, remote, "init", "--quiet", "--bare", "--initial-branch=main")
	shop := filepath.Join(f.root, "shop")
	if err := os.MkdirAll(filepath.Join(shop, ".github", "workflows"), 0o700); err != nil {
		t.Fatal(err)
	}
	sprintSevenGit(t, shop, "init", "--quiet", "--initial-branch=main")
	if err := os.WriteFile(filepath.Join(shop, "README.md"), []byte("Pushed.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(shop, ".github", "workflows", "checkout.yml"), []byte(restFCheckoutFile), 0o600); err != nil {
		t.Fatal(err)
	}
	sprintNineCommit(t, shop, "Add the checkout action")
	sprintSevenGit(t, shop, "remote", "add", "origin", remote)
	sprintSevenGit(t, shop, "push", "--quiet", "origin", "main")
	sprintSevenGit(t, shop, "remote", "set-url", "origin", "https://github.com/example-owner/storefront.git")
	head := s1RepoWriteCommit(t, shop, "unpushed.txt", "Only in the local commit.\n")
	if pushed := sprintSevenGit(t, remote, "rev-parse", "main"); pushed == head {
		t.Fatalf("The remote holds the run's commit %s, want it only in the checkout.", head)
	}

	repositoryID := f.addCheckout(t, shop).GetRepository().GetId()
	const path = ".github/workflows/checkout.yml"
	runs := f.watchRuns(t, &webv1.WatchActionRunsRequest{RepositoryId: repositoryID})
	asked := f.run(t, &webv1.RunActionRequest{RepositoryId: repositoryID, Path: path})
	if asked.GetCommit() != head {
		t.Errorf("RunAction returned the run %v, want it on the checkout's commit %s.", asked, head)
	}
	ended := runs.ended(t, asked.GetId())
	if ended.GetState() != webv1.RunState_RUN_STATE_PASSED {
		t.Fatalf("The run ended as %v, want passed. The checkout logged %q.", ended, f.stepLog(t, asked.GetId(), 0, 0))
	}
	if jobs := ended.GetJobs(); len(jobs) != 1 || jobs[0].GetName() != "Read one" {
		t.Errorf("The run has the jobs %v, want the one job Read one.", jobs)
	}
	read := restFStep(t, ended, 0, "Read")
	log := f.stepLog(t, asked.GetId(), 0, read)
	for _, want := range []string{"repository=example-owner/storefront", "head=" + head, "Only in the local commit."} {
		if !strings.Contains(log, want) {
			t.Errorf("The step after the checkout logged %q, want %q in it.", log, want)
		}
	}
}
