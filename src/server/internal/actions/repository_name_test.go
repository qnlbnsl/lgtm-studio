package actions

import (
	"context"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// A run names its repository by the owner and the name of its GitHub remote, and a repository
// without one, such as a repository whose remote is a local path, by "local/" and its own name.
func TestRunRepositoryComesFromTheRecord(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ name, remote, want string }{
		{"shop", "https://github.com/Acme/Shop.git", "Acme/Shop"},
		{"shop", "git@github.com:acme/shop.git", "acme/shop"},
		{"shop", "ssh://git@github.com/acme/shop", "acme/shop"},
		{"shop", "https://github.com/acme/shop/", "acme/shop"},
		{"shop", "", "local/shop"},
		{"shop", "/srv/git/shop.git", "local/shop"},
		{"shop", "file:///srv/git/shop.git", "local/shop"},
		{"shop", "https://gitlab.com/acme/shop.git", "local/shop"},
		{"shop", "https://github.com/acme/shop/tree/main", "local/shop"},
		{"my shop (copy)", "/srv/git/shop.git", "local/my-shop--copy"},
		{"///", "", "local/repository"},
		{"..", "", "local/repository"},
	} {
		if got := runRepository(c.name, c.remote); got != c.want {
			t.Errorf("runRepository(%q, %q) = %q, want %q", c.name, c.remote, got, c.want)
		}
	}
}

// RunAction carries the repository's owner/name from the repository record.
func TestRunActionNamesTheRepository(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	first := f.run("p1", fullPath)
	f.step(f.part.dispatch(t.Context()))
	sent := runActions(f.link.sent())
	if len(sent) != 1 || sent[0].GetRepository() != "local/shop" {
		t.Fatalf("The machine received %v, want the repository local/shop.", sent)
	}
	f.step(f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE repositories SET remote = 'https://github.com/acme/shop.git' WHERE id = 'r1'`)
		return err
	}))
	second := f.run("p1", checkYml)
	f.report(desk, &linkv1.Event{Report: &linkv1.Event_ActionRunEnded{ActionRunEnded: &linkv1.ActionRunEnded{
		RunId: first.GetId(), Outcome: linkv1.RunState_RUN_STATE_PASSED}}}, f.part.runEnded)
	f.step(f.part.dispatch(t.Context()))
	sent = runActions(f.link.sent())
	if len(sent) != 2 || sent[1].GetRunId() != second.GetId() || sent[1].GetRepository() != "acme/shop" {
		t.Fatalf("The machine received %v, want the repository acme/shop.", sent)
	}
}
