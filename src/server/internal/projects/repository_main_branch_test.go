package projects_test

import (
	"testing"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
)

// TestUpdateRepositoryMainBranch holds issue 1885: a repository stored with a working branch as its
// main branch is corrected by the owner, and a merge into the corrected main branch then waits
// for the owner's approval.
func TestUpdateRepositoryMainBranch(t *testing.T) {
	t.Parallel()
	f := newMergeFixture(t)
	// The checkout was added while the working branch was checked out.
	f.exec(t, "UPDATE repositories SET main_branch = 'sprint-0' WHERE id = $1", f.repository)
	before, _, _ := f.workProject(t, f.repository, f.main, "dev")
	if outcome, err := f.request(t, before, ""); err != nil || outcome != linkv1.MergeProjectOutcome_MERGE_PROJECT_OUTCOME_SENT {
		t.Fatalf("Before the correction a merge into dev is no merge into the base branch, got %v and %v.", outcome, err)
	}

	for _, tc := range []struct {
		name string
		msg  *webv1.UpdateRepositoryRequest
		key  string
		code connect.Code
	}{
		{"malformed identifier", &webv1.UpdateRepositoryRequest{RepositoryId: "repository", MainBranch: "dev"}, "main-0", connect.CodeInvalidArgument},
		{"invalid branch name", &webv1.UpdateRepositoryRequest{RepositoryId: f.repository, MainBranch: "dev..main"}, "main-1", connect.CodeInvalidArgument},
		{"empty branch name", &webv1.UpdateRepositoryRequest{RepositoryId: f.repository}, "main-2", connect.CodeInvalidArgument},
		{"unknown repository", &webv1.UpdateRepositoryRequest{RepositoryId: mergeID(t), MainBranch: "dev"}, "main-3", connect.CodeNotFound},
		{"missing request key", &webv1.UpdateRepositoryRequest{RepositoryId: f.repository, MainBranch: "dev"}, "", connect.CodeInvalidArgument},
	} {
		if _, err := f.service.UpdateRepository(t.Context(), keyed(tc.msg, tc.key)); connect.CodeOf(err) != tc.code {
			t.Errorf("%s: got %v, want %s.", tc.name, err, tc.code)
		}
	}
	if storetest.Scalar[string](t, f.observer, "SELECT main_branch FROM repositories WHERE id = $1", f.repository) != "sprint-0" {
		t.Fatal("A refused correction must leave the main branch as it was.")
	}

	request := &webv1.UpdateRepositoryRequest{RepositoryId: f.repository, MainBranch: "dev"}
	updated, err := f.service.UpdateRepository(t.Context(), keyed(request, "main-4"))
	if err != nil {
		t.Fatalf("The owner's correction was refused: %v", err)
	}
	if got := updated.Msg.GetRepository(); got.GetId() != f.repository || got.GetMainBranch() != "dev" || len(got.GetFolders()) != 1 {
		t.Fatalf("The reply must carry the repository with its new main branch and its folder, got %v.", got)
	}
	if !storetest.Scalar[bool](t, f.observer, `
SELECT EXISTS (SELECT FROM feed WHERE topic = 'repositories' AND key = $1)`, f.repository) {
		t.Fatal("The correction must publish the repository.")
	}
	again, err := f.service.UpdateRepository(t.Context(), keyed(request, "main-4"))
	if err != nil || again.Msg.GetRepository().GetMainBranch() != "dev" {
		t.Fatalf("A replay of the same key must return the same reply, got %v and %v.", again, err)
	}
	if _, err := f.service.UpdateRepository(t.Context(), keyed(&webv1.UpdateRepositoryRequest{RepositoryId: f.repository, MainBranch: "main"}, "main-4")); connect.CodeOf(err) != connect.CodeAlreadyExists {
		t.Fatalf("The same key for another branch must be refused with already_exists, got %v.", err)
	}

	after, _, _ := f.workProject(t, f.repository, f.main, "dev")
	if outcome, err := f.request(t, after, ""); err != nil || outcome != linkv1.MergeProjectOutcome_MERGE_PROJECT_OUTCOME_WAITING_FOR_OWNER {
		t.Fatalf("After the correction a merge into dev must wait for the owner, got %v and %v.", outcome, err)
	}
	if sent := f.link.sent(); len(sent) != 1 {
		t.Fatalf("Only the merge before the correction may be sent, got %d commands.", len(sent))
	}
}
