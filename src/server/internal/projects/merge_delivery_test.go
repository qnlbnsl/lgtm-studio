package projects_test

import (
	"context"
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/connections"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/notify"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/settings"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
)

func TestMergeDeliveryRetainsRemoteMergeWhenLocalSyncFails(t *testing.T) {
	f := newMergeFixture(t)
	if err := f.db.Migrate(t.Context(), auth.Migrations(), machines.Migrations(), link.Migrations(),
		projects.Migrations(), notify.Migrations(), settings.Migrations(), connections.Migrations()); err != nil {
		t.Fatal(err)
	}
	f.exec(t, `UPDATE repositories SET remote = 'https://github.com/Octo/shop.git' WHERE id = $1`, f.repository)
	f.exec(t, `INSERT INTO github_accounts (login_key, login, connected_at, via) VALUES ('octo', 'Octo', now(), 'token')`)
	project, _, branch := f.workProject(t, f.repository, f.main, "main")
	head, remote, merged := strings.Repeat("a", 40), strings.Repeat("b", 40), strings.Repeat("c", 40)
	github := reviewProvider{t: t, branch: branch, remoteHead: remote, mergeCommit: merged}
	f.service.SetMergeDelivery(github, func(context.Context, string) (string, error) { return head, nil }, nil)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		f.service.RunMergeDelivery(ctx, func(err error) { t.Errorf("Merge delivery worker: %v", err) })
	}()
	t.Cleanup(func() { cancel(); <-done })

	if outcome, err := f.request(t, project, "Review text"); err != nil ||
		outcome != linkv1.MergeProjectOutcome_MERGE_PROJECT_OUTCOME_WAITING_FOR_OWNER {
		t.Fatalf("RequestMerge returned %s and %v.", outcome, err)
	}
	storetest.Poll(t, "the queued push", func() bool {
		sent := f.link.sent()
		return len(sent) > 0 && sent[0].command.GetPushBranch().GetBranch() == branch
	})
	push := f.link.sent()[0]
	if err := f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		return f.service.SettleMergePush(ctx, tx, link.Settlement{MachineID: f.machine,
			Command: &linkv1.Command{Id: push.id}, Outcome: link.OutcomeDone,
			PushBranch: &linkv1.PushBranchResult{LocalCommit: head, RemoteCommit: remote}})
	}); err != nil {
		t.Fatal(err)
	}
	storetest.Poll(t, "the open pull request", func() bool {
		merge := f.merge(t, project)
		return merge.GetDelivery().GetGithub().GetNumber() == 19 && merge.GetPublishedHead() == head && !merge.GetDeliveryPending()
	})
	if _, err := f.service.ApproveMerge(t.Context(), keyed(&webv1.ApproveMergeRequest{ProjectId: project, ReviewedHead: head}, "approve-delivery")); err != nil {
		t.Fatal(err)
	}
	storetest.Poll(t, "the sync of the remote merge", func() bool {
		sent := f.link.sent()
		return len(sent) > 1 && sent[1].command.GetMergeBranch().GetGithubSync().GetCommit() == merged
	})
	sync := f.link.sent()[1]
	if err := f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyBranchMerged(ctx, tx, f.machine, &linkv1.BranchMerged{
			CommandId: sync.id, OperationId: sync.command.GetMergeBranch().GetOperationId(),
			Result: &linkv1.BranchMerged_Refusal{Refusal: linkv1.MergeRefusal_MERGE_REFUSAL_NOT_CLEAN},
		})
	}); err != nil {
		t.Fatal(err)
	}
	merge := f.merge(t, project)
	if merge.GetState() != webv1.ProjectMergeState_PROJECT_MERGE_STATE_MERGED || merge.GetMergeCommit() != merged ||
		merge.GetDelivery().GetGithub().GetState() != "MERGED" || !strings.Contains(merge.GetLocalSync(), "left alone") {
		t.Fatalf("The dirty checkout changed the GitHub result: %v.", merge)
	}
}

type reviewProvider struct {
	t                               *testing.T
	branch, remoteHead, mergeCommit string
}

func (g reviewProvider) PrepareMergePull(_ context.Context, _, _ string, pull connections.PullRequest, _ string) (connections.PreparedMergePull, error) {
	if pull.Head != g.branch || pull.Title != "Work" || pull.Body != "Review text" || pull.Base != "main" {
		g.t.Errorf("The review would open a pull request with %+v.", pull)
	}
	return connections.PreparedMergePull{
		Delivery: &webv1.ProjectMerge_GitHub{Number: 19, State: "OPEN", Title: pull.Title, Body: pull.Body},
	}, nil
}

func (g reviewProvider) MergeReviewPull(_ context.Context, _, _ string, number uint64, pull connections.PullRequest, head string) (connections.PullMerge, error) {
	if number != 19 || pull.Head != g.branch || pull.Base != "main" || head != g.remoteHead {
		g.t.Errorf("The review would merge pull %d at %s with %+v.", number, head, pull)
	}
	return connections.PullMerge{Commit: g.mergeCommit}, nil
}
