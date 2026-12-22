package agents

import (
	"context"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// TestMapToolsBelongToLeadsAndBuildersOnly checks both halves of the map tools' rule of
// 2026-12-18. With the owner's consent on, a team lead and a builder start with map_tools, and a
// reviewer and a test writer do not. On each call, MapToolRepository admits a live lead, team lead
// or builder of a work project with the repository of that project, and refuses every other caller.
func TestMapToolsBelongToLeadsAndBuildersOnly(t *testing.T) {
	t.Parallel()
	f := newWorkersFixture(t, 8)
	lead := f.leadReport
	shareMapWith(t, f.db, f.service, workersParts())(lead.repository, true)
	started := map[webv1.AgentRole]string{}
	reports := map[webv1.AgentRole]reportLead{}
	for _, role := range []webv1.AgentRole{webv1.AgentRole_AGENT_ROLE_BUILDER, webv1.AgentRole_AGENT_ROLE_TEAM_LEAD,
		webv1.AgentRole_AGENT_ROLE_REVIEWER, webv1.AgentRole_AGENT_ROLE_TEST_WRITER} {
		worker := f.startedWorker(t, WorkerStart{LeadID: lead.agent, Role: role, Task: workerTestTask, Harness: "claude"})
		started[role], reports[role] = worker.agent, worker
		want := role == webv1.AgentRole_AGENT_ROLE_BUILDER || role == webv1.AgentRole_AGENT_ROLE_TEAM_LEAD
		if got := f.lastStart(t).GetMapTools(); got != want {
			t.Errorf("A %s starts with map_tools %t, want %t.", role, got, want)
		}
	}

	check := func(machine, agent string) (string, bool) {
		t.Helper()
		var repository string
		var ok bool
		if err := f.write(t, f.connected, func(ctx context.Context, tx *store.Tx, _ projects.AgentLifecycle) error {
			var err error
			repository, ok, err = MapToolRepository(ctx, tx, machine, agent)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return repository, ok
	}
	for who, agent := range map[string]string{
		"the lead":    lead.agent,
		"a builder":   started[webv1.AgentRole_AGENT_ROLE_BUILDER],
		"a team lead": started[webv1.AgentRole_AGENT_ROLE_TEAM_LEAD],
	} {
		if repository, ok := check(f.connected, agent); !ok || repository != lead.repository {
			t.Errorf("%s was not admitted to the map of its repository: %q %t.", who, repository, ok)
		}
	}
	for who, caller := range map[string][2]string{
		"a reviewer":               {f.connected, started[webv1.AgentRole_AGENT_ROLE_REVIEWER]},
		"a test writer":            {f.connected, started[webv1.AgentRole_AGENT_ROLE_TEST_WRITER]},
		"the lead on another host": {f.machine(t), lead.agent},
		"an unknown agent":         {f.connected, "agent-unknown"},
		"no agent":                 {f.connected, ""},
	} {
		if _, ok := check(caller[0], caller[1]); ok {
			t.Errorf("%s was admitted to the map.", who)
		}
	}
	// A builder of an archived project and a builder that stopped are refused.
	builder := started[webv1.AgentRole_AGENT_ROLE_BUILDER]
	exec := func(sql string, args ...any) {
		t.Helper()
		f.apply(t, f.connected, func(ctx context.Context, tx *store.Tx) error {
			_, err := tx.Exec(ctx, sql, args...)
			return err
		})
	}
	exec(`UPDATE projects SET archived = true WHERE id = $1`, lead.project)
	if _, ok := check(f.connected, builder); ok {
		t.Errorf("A builder of an archived project was admitted to the map.")
	}
	exec(`UPDATE projects SET archived = false WHERE id = $1`, lead.project)
	ended := reports[webv1.AgentRole_AGENT_ROLE_BUILDER]
	f.apply(t, ended.machine, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyAgentEnded(ctx, tx, ended.machine, ended.ended(ended.run, linkv1.AgentReportReason_AGENT_REPORT_REASON_PROCESS_ENDED))
	})
	if _, ok := check(f.connected, builder); ok {
		t.Errorf("A stopped builder was admitted to the map.")
	}
}
