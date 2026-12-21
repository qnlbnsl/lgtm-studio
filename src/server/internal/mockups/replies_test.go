package mockups

import (
	"context"
	"errors"
	"reflect"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest/migrated"
)

// A record names its design file and the screens of each component. Both are checked: the file
// is one of the paths of the commit, and a component's screen is one of the record's screens.
func TestRecordNamesItsDesignFileAndComponentUses(t *testing.T) {
	t.Parallel()
	request := &linkv1.RecordMocksRequest{
		Commit:     "0123456789abcdef0123456789abcdef01234567",
		Screens:    []*linkv1.MockScreenRecord{{Id: "home", Name: "Home", Kind: linkv1.ScreenKind_SCREEN_KIND_PHONE, Path: "mock/home.html"}},
		Components: []*linkv1.MockComponentRecord{{Id: "button", Name: "Button", ScreenIds: []string{"home"}}},
		DesignFile: "design/app.fig",
	}
	paths, err := mockPaths(request)
	if want := []string{"mock/home.html", "design/app.fig"}; err != nil || !reflect.DeepEqual(paths, want) {
		t.Fatalf("paths = %v, error = %v, want %v", paths, err, want)
	}
	request.Components[0].ScreenIds = []string{"settings"}
	if _, err := mockPaths(request); err == nil {
		t.Fatal("a component's use of a screen that the record lacks was accepted")
	}
	request.Components[0].ScreenIds = nil
	request.DesignFile = "../app.fig"
	if _, err := mockPaths(request); err == nil {
		t.Fatal("a noncanonical design file was accepted")
	}
	for _, reply := range []*linkv1.ReplyOnMockupRequest{
		{CommentId: "01", Text: "Done."}, {CommentId: "0", Text: "Done."}, {CommentId: "1", Text: " "},
		{CommentId: "1", Text: "Done.", Rev: new(uint32)},
	} {
		if _, err := validReply(reply); err == nil {
			t.Errorf("the reply %v was accepted", reply)
		}
	}
}

// An agent's reply shows under the owner's comment, on a screen and on the whole design. A reply
// under a reply joins the first comment's thread, and only a screen's reply names a revision.
// An approval names the revision that the owner saw, and a newer one refuses it.
func TestRepliesAndApprovalsFollowTheRevision(t *testing.T) {
	t.Parallel()
	db := migrated.NewStore(t, "mockup_reply", projects.Migrations(), Migrations())
	write := func(apply func(context.Context, *store.Tx) error) error {
		t.Helper()
		return db.Write(t.Context(), apply)
	}
	err := write(func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, "INSERT INTO repositories (id, name, main_branch, remote_omitted) VALUES ('repo', 'Repo', 'main', true)"); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, "INSERT INTO projects (id, repository_id, folder_id, machine_id, lead_agent_id, name, goal) VALUES ('project', 'repo', 'folder', 'machine', 'lead', 'Project', 'Goal')")
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	project := target{projectID: "project"}
	lead := caller{target: project, place: place{machine: "machine", agent: "lead", checkout: "/checkout"}}
	req := &linkv1.RecordMocksRequest{
		Commit:     "0123456789abcdef0123456789abcdef01234567",
		Screens:    []*linkv1.MockScreenRecord{{Id: "home", Name: "Home", Kind: linkv1.ScreenKind_SCREEN_KIND_PHONE, Path: "home.html"}},
		Components: []*linkv1.MockComponentRecord{{Id: "button", Name: "Button", ScreenIds: []string{"home"}}},
	}
	for _, object := range []string{"first", "second"} {
		if err := write(func(ctx context.Context, tx *store.Tx) error {
			_, err := saveMocks(ctx, tx, lead, req, map[string]string{"home.html": object})
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
	if err := write(func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, "INSERT INTO mockup_comments (scope, screen_id, text) VALUES ('project:project', 'home', 'Bigger.'), ('project:project', '', 'Calmer.')")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	reply := func(r *linkv1.ReplyOnMockupRequest) (*linkv1.ReplyOnMockupResult, error) {
		t.Helper()
		id, err := validReply(r)
		if err != nil {
			t.Fatalf("validReply(%v) = %v", r, err)
		}
		var result *linkv1.ReplyOnMockupResult
		err = write(func(ctx context.Context, tx *store.Tx) error {
			var err error
			result, err = saveReply(ctx, tx, lead, id, r)
			return err
		})
		return result, err
	}
	rev := uint32(2)
	first, err := reply(&linkv1.ReplyOnMockupRequest{CommentId: "1", Text: "Made it bigger.", Rev: &rev})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := reply(&linkv1.ReplyOnMockupRequest{CommentId: first.GetCommentId(), Text: "And bolder."}); err != nil {
		t.Fatal(err)
	}
	if _, err := reply(&linkv1.ReplyOnMockupRequest{CommentId: "2", Text: "Calmer now."}); err != nil {
		t.Fatal(err)
	}
	if _, err := reply(&linkv1.ReplyOnMockupRequest{CommentId: "2", Text: "See revision 2.", Rev: &rev}); !errors.Is(err, errInvalid) {
		t.Errorf("a revision under a comment on the whole design: %v, want the request refused", err)
	}
	three := uint32(3)
	if _, err := reply(&linkv1.ReplyOnMockupRequest{CommentId: "1", Text: "See revision 3.", Rev: &three}); !errors.Is(err, errInvalid) {
		t.Errorf("a revision that the screen never had: %v, want the request refused", err)
	}
	if _, err := reply(&linkv1.ReplyOnMockupRequest{CommentId: "99", Text: "Done."}); !errors.Is(err, errUnknownComment) {
		t.Errorf("a reply under a missing comment: %v, want the unknown comment", err)
	}

	err = db.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
		m, err := readMocks(ctx, tx, project)
		if err != nil {
			return err
		}
		thread := m.GetScreens()[0].GetComments()
		if len(thread) != 3 || thread[0].GetAgentId() != "" || thread[0].GetReplyTo() != "" ||
			thread[1].GetReplyTo() != thread[0].GetId() || thread[1].GetAgentId() != "lead" || thread[1].GetRev() != 2 ||
			thread[2].GetReplyTo() != thread[0].GetId() || thread[2].Rev != nil {
			t.Errorf("the screen's thread = %v", thread)
		}
		design := m.GetComments()
		if len(design) != 2 || design[0].GetText() != "Calmer." || design[1].GetReplyTo() != design[0].GetId() {
			t.Errorf("the design's thread = %v", design)
		}
		if uses := m.GetComponents()[0].GetScreenIds(); !reflect.DeepEqual(uses, []string{"home"}) {
			t.Errorf("the component's uses = %v", uses)
		}
		if _, err := designToApprove(ctx, tx, project, 1); !errors.Is(err, errStale) {
			t.Errorf("approving revision 1 of the design: %v, want it refused as stale", err)
		}
		if m, err := designToApprove(ctx, tx, project, 2); err != nil || m.number != 2 {
			t.Errorf("approving revision 2 of the design: %d, %v", m.number, err)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	if err := write(func(ctx context.Context, tx *store.Tx) error { return approveScreen(ctx, tx, project, "home", 1) }); !errors.Is(err, errStale) {
		t.Errorf("approving revision 1 of the screen: %v, want it refused as stale", err)
	}
	if err := write(func(ctx context.Context, tx *store.Tx) error { return approveScreen(ctx, tx, project, "home", 2) }); err != nil {
		t.Fatal(err)
	}
	err = db.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
		m, err := readMocks(ctx, tx, project)
		if err == nil && m.GetScreens()[0].GetStatus() != webv1.MockStatus_MOCK_STATUS_APPROVED {
			t.Errorf("the screen's status after the approval = %v", m.GetScreens()[0].GetStatus())
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}
