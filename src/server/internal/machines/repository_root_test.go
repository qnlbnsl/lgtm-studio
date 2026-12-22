package machines_test

import (
	"context"
	"fmt"
	"testing"

	"google.golang.org/protobuf/proto"

	"github.com/qnlbnsl/lgtm-studio/src/contracts/agentcapacity"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
)

func TestMachineRepositoryRootFacts(t *testing.T) {
	t.Parallel()
	e := newRegEnv(t)
	if err := e.s.Migrate(t.Context(), machines.Migrations(), agents.Migrations()); err != nil {
		t.Fatal("The fixture could not migrate the Agents schema.")
	}
	m := e.create(t, 1, "Scripted machine", false)
	if err := e.write(t, func(ctx context.Context, tx *store.Tx) error {
		return e.reg.SetApproved(ctx, tx, m.ID, "Scripted machine")
	}); err != nil {
		t.Fatal("The fixture could not approve the machine.")
	}
	// The saved starting and failed leads both reserve a slot before capacity is lowered.
	storetest.Exec(t, e.obs, `
INSERT INTO agents (id, project_id, machine_id, name, harness, permission_level, state, holds_folder,
                    failure_reason, failure_before_start, last_turn, last_item_number,
                    thread_revision, state_thread_revision)
VALUES ('10000000-0000-7000-8000-000000000001', '20000000-0000-7000-8000-000000000001', $1, 'Starting lead', 'claude', 1, 'starting', true, NULL, false, 1, 1, 1, 1),
       ('10000000-0000-7000-8000-000000000002', '20000000-0000-7000-8000-000000000002', $1, 'Failed lead', 'claude', 1, 'failed', true, 'other', true, 1, 1, 1, 1)`, m.ID)

	const workspace = "/display/workspace"
	for _, tc := range []struct {
		advertised, limit uint32
		root              *string
	}{
		{4, 4, proto.String("/repositories/first")},
		{65, 65, proto.String("/repositories/replacement")},
		{64, 64, nil},
		{agentcapacity.Max + 1, agentcapacity.Max, nil},
		{1, 1, proto.String("/repositories/restored")},
		{0, 0, nil},
	} {
		t.Run(fmt.Sprintf("Limit%d", tc.advertised), func(t *testing.T) {
			// Serial. The cases share the machine records and their state.
			report := &linkv1.Facts{Os: "Linux", Cores: 4, Workspace: workspace, AgentLimit: tc.advertised, RepositoryRoot: tc.root}
			err := e.write(t, func(ctx context.Context, tx *store.Tx) error {
				if _, err := e.reg.Lock(ctx, tx, m.ID); err != nil {
					return err
				}
				return e.reg.ApplyFacts(ctx, tx, m.ID, report)
			})
			if err != nil {
				t.Fatal("Applying repository facts failed.")
			}

			saved := e.mustGet(t, m.ID)
			var facts linkv1.Facts
			if err := proto.Unmarshal(saved.Facts, &facts); err != nil {
				t.Fatal("The saved machine facts could not be decoded.")
			}
			if !sameRepositoryRoot(facts.RepositoryRoot, tc.root) {
				t.Error("The stored Facts lost the reported repository root or its presence.")
			}
			if facts.GetAgentLimit() != tc.limit {
				t.Errorf("The stored limit is %d, want %d.", facts.GetAgentLimit(), tc.limit)
			}
			if facts.GetWorkspace() != workspace {
				t.Error("The stored Facts changed the display workspace.")
			}
			client := machines.Project(saved)
			if client.GetWorkspace() != workspace || client.GetAgentLimit() != tc.limit {
				t.Error("The Machines page record did not preserve the display workspace and normalized limit.")
			}

			// Assert the future method without adding a stub to the frozen machine store.
			readRoot, ok := any(saved).(interface{ RepositoryRoot() *string })
			if !ok {
				t.Error("The saved Machine lacks its repository root accessor.")
			} else if !sameRepositoryRoot(readRoot.RepositoryRoot(), tc.root) {
				t.Error("The machine accessor did not return the reported repository root and presence.")
			}

			held := storetest.Scalar[int](t, e.obs, `SELECT count(*) FROM agents
WHERE machine_id = $1 AND id IN ('10000000-0000-7000-8000-000000000001', '10000000-0000-7000-8000-000000000002') AND holds_folder`, m.ID)
			if held != 2 {
				t.Error("Applying facts changed an existing lead hold.")
			}
		})
	}
}

func sameRepositoryRoot(got, want *string) bool {
	if got == nil || want == nil {
		return got == want
	}
	return *got == *want
}
