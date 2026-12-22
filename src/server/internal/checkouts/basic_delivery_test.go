package checkouts

import (
	"context"
	"strings"
	"testing"

	wire "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/connections"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

type basicProvider struct {
	t     *testing.T
	calls int
}

func (p *basicProvider) PrepareMergePull(_ context.Context, project, address string, pull connections.PullRequest, tip string) (connections.PreparedMergePull, error) {
	p.calls++
	if project != "" || address != "https://github.com/team/shop.git" || pull.Base != "main" || pull.Head != setupBranch || pull.ExpectedBase != strings.Repeat("a", 40) || tip != strings.Repeat("c", 40) {
		p.t.Fatalf("Unexpected basic pull: %v", pull)
	}
	return connections.PreparedMergePull{Delivery: &web.ProjectMerge_GitHub{Number: 42}}, nil
}
func (p *basicProvider) MergeReviewPull(_ context.Context, _, _ string, n uint64, _ connections.PullRequest, tip string) (connections.PullMerge, error) {
	p.calls++
	if n != 42 || tip != strings.Repeat("c", 40) {
		p.t.Fatal("Did not merge the accepted remote commit")
	}
	return connections.PullMerge{Commit: strings.Repeat("d", 40)}, nil
}
func TestBasicGithub(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.exec(`CREATE TABLE repository_imports(repository_id text PRIMARY KEY,folder_id text,state text,basic_branch text,basic_base text,commit_id text);
 CREATE TABLE basic_import_delivery(repository_id text PRIMARY KEY,destination text,base_branch text,base_commit text,local_commit text,command_id text,state text,remote_commit text,problem text);`)
	ctx := t.Context()
	base, tip, remote := strings.Repeat("a", 40), strings.Repeat("b", 40), strings.Repeat("c", 40)
	f.exec(`INSERT INTO repository_imports VALUES('r1','f1','ready','main',$1,$2)`, base, tip)
	queue := new(remoteQueue)
	provider := &basicProvider{t: t}
	f.files.SetRemoteCommands(queue)
	f.files.SetBasicDelivery(provider)
	m := &web.RepositorySetupRequest{Checkout: &web.CheckoutRef{Place: &web.CheckoutRef_FolderId{FolderId: mainCheck}}, BasicDestination: "team/shop", ExpectedBasicCommit: tip}
	out := &web.RepositorySetupResponse{MachineId: machine, State: "ready", BasicBase: base, BasicBranch: "main", Commit: tip, Inventory: &web.RepositoryInventory{ImportGithubRepository: "team/shop", Branch: "main", Head: base, ImportTip: tip}}
	if err := f.db.Write(ctx, func(ctx context.Context, tx *store.Tx) error { return f.files.pushBasic(ctx, tx, "r1", m, out) }); err != nil {
		t.Fatal(err)
	}
	if len(queue.commands) != 1 || !queue.commands[0].GetPushBranch().GetVerifiedImport().GetBasicOnly() || provider.calls != 0 {
		t.Fatal("Skip must only queue the single-file push")
	}
	if err := f.db.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		if err := SettleBasicPush(ctx, tx, link.Settlement{Command: queue.commands[0], Outcome: link.OutcomeDone, PushBranch: &wire.PushBranchResult{LocalCommit: tip, RemoteCommit: remote}}); err != nil {
			return err
		}
		return tx.QueryRow(ctx, "SELECT state,remote_commit FROM basic_import_delivery WHERE repository_id='r1'").Scan(&out.BasicPublication, &out.BasicRemote)
	}); err != nil {
		t.Fatal(err)
	}
	if out.BasicPublication != "published" || out.BasicRemote != remote || provider.calls != 0 {
		t.Fatal("Unexpected merge or missing publication")
	}
	m.Action = "merge_basic_github"
	if _, err := f.files.basicDecision(ctx, "r1", m, out); err == nil || provider.calls != 0 {
		t.Fatal("Unconfirmed tip accepted")
	}
	m.ExpectedBasicRemote = remote
	out.Inventory.ImportGithubRepository = "other/shop"
	if _, err := f.files.basicDecision(ctx, "r1", m, out); err == nil || provider.calls != 0 {
		t.Fatal("Changed destination accepted")
	}
	out.Inventory.ImportGithubRepository = "team/shop"
	m.Action = "own_basic_merge"
	if _, err := f.files.basicDecision(ctx, "r1", m, out); err != nil || out.BasicPublication != "manual" || provider.calls != 0 {
		t.Fatal("Manual merge contacted the provider", err)
	}
	m.Action = "merge_basic_github"
	if _, err := f.files.basicDecision(ctx, "r1", m, out); err != nil || out.BasicPublication != "merged" || provider.calls != 2 {
		t.Fatal("Explicit basic merge failed", err)
	}
	if _, err := f.files.basicDecision(ctx, "r1", m, out); err == nil || provider.calls != 2 {
		t.Fatal("Basic merge was repeated")
	}
}
