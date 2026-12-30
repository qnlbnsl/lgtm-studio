package previews

import (
	"context"
	"strings"
	"testing"

	"connectrpc.com/connect"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machinecalls"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

func (f *fakeLink) SupportsFoundPreviews(id string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.online[id]
}

func TestFoundPreviews(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"Personal", "Connect"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			var f *fixture
			if mode == "Personal" {
				f = personalPreviewFixture(t)
			} else {
				f = newFixture(t)
			}
			f.apply(func(ctx context.Context, tx *store.Tx) error {
				_, err := tx.Exec(ctx, "ALTER TABLE projects ADD COLUMN repository_id text DEFAULT 'r1'")
				return err
			})
			ctx := t.Context()
			find := func(req *web.FindPreviewsRequest) []*web.PreviewCandidate {
				t.Helper()
				reply, err := f.service.FindPreviews(ctx, connect.NewRequest(req))
				if err != nil {
					t.Fatal(err)
				}
				return reply.Msg.Candidates
			}
			project := &web.FindPreviewsRequest{ProjectId: "p1"}
			repo := &web.FindPreviewsRequest{RepositoryId: "r1"}
			f.link.online[desk] = false
			if got := find(project); len(got) > 0 {
				t.Fatal(got)
			}
			f.link.online[desk] = true
			f.link.answer = func(req machinecalls.Request) (machinecalls.Result, error) {
				if req.Call.Changes || req.Call.CheckoutPath != "/work/trees/lead" || req.Call.GetFindPreviews().GetFolderTarget().GetKind() != linkv1.FolderTargetKind_FOLDER_TARGET_KIND_WORKTREE {
					t.Fatal(req.Call)
				}
				return machinecalls.Result{Reply: &linkv1.CallReply{Result: &linkv1.CallReply_Error{Error: &linkv1.CallError{Kind: linkv1.CallErrorKind_CALL_ERROR_KIND_UNSUPPORTED}}}}, nil
			}
			if got := find(project); len(got) > 0 {
				t.Fatal(got)
			}
			digest := strings.Repeat("a", 64)
			f.link.answer = func(req machinecalls.Request) (machinecalls.Result, error) {
				if req.Call.Changes || req.Call.CheckoutPath != "/work/shop" || req.Call.GetFindPreviews().GetFolderTarget().GetFolderId() != "f1" {
					t.Fatal(req.Call)
				}
				return machinecalls.Result{Reply: &linkv1.CallReply{Result: &linkv1.CallReply_FindPreviews{FindPreviews: &web.FindPreviewsResponse{Candidates: []*web.PreviewCandidate{
					{Name: "Web", Command: "pnpm dev", Port: 5173, ScriptDigest: digest},
					{Name: "Admin", Command: "pnpm --filter admin dev", Port: 5174, ScriptDigest: digest},
				}}}}}, nil
			}
			candidates := find(repo)
			if len(candidates) != 2 || candidates[0].RunnerId != laptop || len(f.list(place{repositoryID: "r1"})) != 0 || len(f.link.sent()) != 0 {
				t.Fatal(candidates)
			}
			f.link.answer = nil // Neither start nor repository fallback may scan again.
			start := func(key string, candidates []*web.PreviewCandidate) error {
				req := connect.NewRequest(&web.StartFoundPreviewsRequest{RepositoryId: "r1", Candidates: candidates})
				req.Header().Set(store.RequestKeyHeader, key)
				_, err := f.service.StartFoundPreviews(ctx, req)
				return err
			}
			if err := start("bad", []*web.PreviewCandidate{candidates[0], {Name: "Bad", Port: 0}}); err == nil || len(f.list(place{repositoryID: "r1"})) != 0 || len(f.link.sent()) != 0 {
				t.Fatal(err)
			}
			results := make(chan error, 2)
			for _, key := range []string{"first", "second"} {
				go func() { results <- start(key, candidates) }()
			}
			for range 2 {
				if err := <-results; err != nil {
					t.Fatal(err)
				}
			}
			if err := start("first", candidates); err != nil {
				t.Fatal(err)
			}
			list := f.list(place{repositoryID: "r1"})
			if len(list) != 2 || list[0].State != web.PreviewState_PREVIEW_STATE_STOPPED || list[1].State != web.PreviewState_PREVIEW_STATE_STARTING || len(find(repo)) != 0 || len(f.link.sent()) != 1 {
				t.Fatal(list, f.link.sent())
			}
			run := f.link.sent()[0].command.GetRunPreview()
			if run.Command != "pnpm dev" || run.GetFoundScript() != digest || run.CheckoutPath != "/work/shop" || run.PreparePackages || run.ComponentPath != "" {
				t.Fatal(run)
			}
			inherited := find(project)
			if len(inherited) != 2 || inherited[0].RunnerId != desk || inherited[0].ScriptDigest != "" {
				t.Fatal(inherited)
			}
			if _, err := f.save(&web.SavePreviewRequest{Id: list[0].Id, Command: "make changed", Name: "Admin", Port: 5174}); err != nil {
				t.Fatal(err)
			}
			if _, err := f.service.StartFoundPreviews(ctx, connect.NewRequest(&web.StartFoundPreviewsRequest{ProjectId: "p1", Candidates: inherited})); err != nil {
				t.Fatal(err)
			}
			sent := f.link.sent()
			if len(sent) != 2 || sent[1].machineID != desk || sent[1].command.GetRunPreview().CheckoutPath != "/work/trees/lead" || sent[1].command.GetRunPreview().Command != "pnpm --filter admin dev" {
				t.Fatal(sent)
			}
			if _, err := f.service.StartPreview(ctx, connect.NewRequest(&web.StartPreviewRequest{Id: list[0].Id})); err != nil {
				t.Fatal(err)
			}
			if edited := f.link.sent()[2].command.GetRunPreview(); edited.FoundScript != nil || edited.Command != "make changed" {
				t.Fatal(edited)
			}
		})
	}
}
