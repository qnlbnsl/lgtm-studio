package machines_test

import (
	"context"
	"slices"
	"testing"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
)

func TestLiveTestRunnerRescansWithoutHarnessAccess(t *testing.T) {
	t.Parallel()
	f := newStateCommandsFixture(t, nil)
	storetest.Exec(t, f.obs, "CREATE TABLE repository_folders (machine_id text)")
	storetest.Exec(t, f.obs, "CREATE TABLE agents (machine_id text, state text)")
	id := f.join(t, f.issue(t, false))
	approveActionMachine(t, f, id)
	stream, cancel := f.admit(t, id, 1)
	defer cancel(nil)
	f.apply(t, id, stream.ID, 1, true)
	inventory := func(number uint64) {
		t.Helper()
		report := &linkv1.HarnessesFound{Harnesses: []*linkv1.Harness{{Name: "claude", Version: proto.String("fixture")}}}
		event := &linkv1.Event{Number: number, Report: &linkv1.Event_HarnessesFound{HarnessesFound: report}}
		if _, err := f.presence.ApplyEvent(t.Context(), id, stream.ID, event); err != nil {
			t.Fatal(err)
		}
	}
	inventory(2)
	if len(f.snapshot(t).GetHarnesses()) != 1 {
		t.Fatal("the agent host did not report its harness")
	}
	set := func(key string, slots uint32) {
		t.Helper()
		request := &webv1.SetClientRolesRequest{Id: id, RunsTests: true, TestSlots: slots}
		if _, err := f.clients.SetClientRoles(t.Context(), recordRequest(f.recordsFixture, request, key)); err != nil {
			t.Fatal(err)
		}
	}
	set("change-roles", 1)
	if row := f.snapshot(t); row.RunsAgents || !row.RunsTests || len(row.Harnesses) != 0 {
		t.Fatal("the test runner still advertised its previous harness")
	}
	inventory(3)
	if len(f.mustGet(t, id).Harnesses) != 0 {
		t.Fatal("a late scan restored the previous harness")
	}
	set("change-slots", 2)
	got := storetest.Rows[string](t, f.obs, "SELECT action FROM link_commands WHERE machine_id=$1 ORDER BY seq", id)
	if !slices.Equal(got, []string{"set_state", "scan_harnesses", "set_state"}) {
		t.Fatalf("changing roles and then slots queued %v", got)
	}
	svc := machines.NewService(f.s, nil, f.reg, f.tokens).WithLink(f.presence)
	if err := f.s.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		if err := svc.CheckHarnessInstall(ctx, tx, id, "codex", false); connect.CodeOf(err) != connect.CodeFailedPrecondition {
			t.Errorf("install on test-only machine returned %v", err)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}
