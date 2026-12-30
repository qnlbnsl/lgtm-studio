package link

import (
	"context"
	"strings"
	"testing"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
)

func TestPreviewPreparationRequiresCapability(t *testing.T) {
	t.Parallel()
	f := newPresenceFixture(t, nil)
	m := f.machine(t, make([]byte, 32), "preview")
	f.approve(t, m.ID)
	storetest.Exec(t, f.obs, "UPDATE machines SET runs_previews=true WHERE id=$1", m.ID)
	stream := f.admit(t, m.ID, 1)
	cursor := new(commandCursor)
	for _, tc := range []struct{ prepare, found, advertised, allowed bool }{
		{prepare: true}, {prepare: true, advertised: true, allowed: true}, {allowed: true},
		{found: true}, {found: true, advertised: true, allowed: true},
	} {
		run := &linkv1.RunPreview{PreviewId: actionRun, CheckoutPath: "/work/import", Command: "go run ./web", Port: 4310,
			FolderTarget:  &linkv1.FolderTarget{Kind: linkv1.FolderTargetKind_FOLDER_TARGET_KIND_WORKTREE},
			ComponentPath: "web", SourceCommit: strings.Repeat("a", 40), PreparePackages: tc.prepare}
		if tc.prepare {
			run.PackageManifests = []string{"web/ui/package.json"}
		}
		if tc.found {
			digest := strings.Repeat("a", 64)
			run.ComponentPath, run.SourceCommit, run.FoundScript = "", "", &digest
		}
		row := seedClaimRow(t, f, m.ID, &linkv1.Command{Action: &linkv1.Command_RunPreview{RunPreview: run}}, time.Now().Add(time.Minute))
		command := claimAt(t, f, m.ID, stream.ID, cursor)
		wrote := false
		handle := &Handle{scopesPreviewPackages: tc.advertised, verifiesFoundPreviews: tc.advertised}
		ctx := context.WithValue(t.Context(), commandSessionKey{}, &commandSession{handle: handle})
		sent, err := f.state.sendClaimed(ctx, m.ID, stream.ID, command, func(context.Context) error { wrote = true; return nil })
		if err != nil || sent != tc.allowed || wrote != tc.allowed {
			t.Fatalf("%+v: sent %v wrote %v err %v", tc, sent, wrote, err)
		}
		if !tc.allowed && !storetest.Scalar[bool](t, f.obs, "SELECT policy_refused AND outcome='failed' AND payload IS NULL AND NOT dispatched FROM link_commands WHERE id=$1", row.id) {
			t.Fatal("the old runner could receive a retry")
		}
	}
}
