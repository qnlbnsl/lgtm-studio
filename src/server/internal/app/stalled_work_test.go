package app

import (
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// A person starts the agent that stalled work lacks. The start follows the rules of the team lead's own
// start_worker, although the lead is idle: it takes the task once, it waits for a place, and a review stays
// with another vendor.
func TestPersonStartsTheAgentOfStalledWork(t *testing.T) {
	t.Parallel()
	// The sweep would take a notice away that no recovery put there.
	wholeServersWith(t, Limits{AgentSweep: time.Hour}, func(t *testing.T, w wholeServer) {
		i := startWholeImport(t, w)
		i.checkouts.site = &importSite{}
		team, tasks := i.pages(2)
		stall := func(task string) *webv1.ActOnStalledWorkRequest {
			t.Helper()
			id := projectTestID(t)
			i.write("DELETE FROM stalled_work WHERE project_id=$1", i.project)
			i.write("DELETE FROM project_stalls WHERE project_id=$1", i.project)
			i.write("INSERT INTO project_stalls(project_id,id,announced_at) VALUES($1,$2,$3)", i.project, id, time.Now())
			var revision string
			i.read(`SELECT (SELECT coalesce(max(e.number),0) FROM task_events e WHERE e.task_id=t.id AND e.kind IN (3,4,8))::text||'/'||coalesce(a.id,'')||'/'||coalesce(a.start_id,'')||'//'
 FROM tasks t LEFT JOIN agents a ON a.id=t.holder_agent_id WHERE t.id=$1`, []any{task}, &revision)
			i.write("INSERT INTO stalled_work(project_id,work_key,kind,title,body,task_id,since) VALUES($1,$2,1,'Page','It is stalled.',$3,$4)", i.project, "task/"+task, task, time.Now())
			return &webv1.ActOnStalledWorkRequest{ProjectId: i.project, StallId: id, WorkId: "task/" + task, Action: webv1.StalledWorkAction_STALLED_WORK_ACTION_START_AGENT, Revision: revision}
		}
		act := func(request *webv1.ActOnStalledWorkRequest, key string) (*webv1.ActOnStalledWorkResponse, error) {
			t.Helper()
			reply, err := w.web.ActOnStalledWork(t.Context(), projectRequest(request, key))
			if err != nil {
				return nil, err
			}
			return reply.Msg, nil
		}
		holder := func(task string) (id string) {
			t.Helper()
			i.read("SELECT coalesce(holder_agent_id,'') FROM tasks WHERE id=$1", []any{task}, &id)
			return id
		}

		builder, _ := i.begin(team, buildTask(tasks[0]))
		i.event(&linkv1.Event{Report: &linkv1.Event_AgentEnded{AgentEnded: &linkv1.AgentEnded{AgentId: builder.GetStartAgent().AgentId, StartId: builder.Id, RunId: i.machine.RunID,
			WorktreeRemoved: true, Reason: linkv1.AgentReportReason_AGENT_REPORT_REASON_STOPPED}}})
		i.write("UPDATE agents SET state='stopped',failure_reason=NULL WHERE id=$1", builder.GetStartAgent().AgentId)
		i.begin(team, buildTask(tasks[1]))
		i.quiet(team)
		request, key := stall(tasks[0].TaskId), i.key()
		reply, err := act(request, key)
		sqliteCheck(t, err)
		if reply.WaitsBecause != nil {
			t.Fatalf("The start waits: %s", reply.GetWaitsBecause())
		}
		next := i.arrives()
		if id := next.GetStartAgent().AgentId; id == builder.GetStartAgent().AgentId || holder(tasks[0].TaskId) != id {
			t.Fatalf("The task is held by %s, not by the new builder %s.", holder(tasks[0].TaskId), id)
		}
		_, err = act(request, key)
		sqliteCheck(t, err)
		if _, err := act(request, i.key()); connect.CodeOf(err) != connect.CodeFailedPrecondition {
			t.Fatalf("The second start gave %v.", err)
		}
		if id := next.GetStartAgent().AgentId; holder(tasks[0].TaskId) != id {
			t.Fatal("A repeated call started another builder.")
		}

		// The review needs another vendor, which this server does not have.
		i.submit(next, tasks[0].TaskId, submitted)
		var review string
		i.read("SELECT id FROM tasks WHERE subject_task_id=$1 AND state='queued'", []any{tasks[0].TaskId}, &review)
		i.quiet(team)
		request = stall(review)
		request.Action = webv1.StalledWorkAction_STALLED_WORK_ACTION_START_REVIEWER
		if _, err := act(request, i.key()); connect.CodeOf(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), "vendor") {
			t.Fatalf("The review by the same vendor gave %v.", err)
		}

		// The machine has no room for the third builder, so it waits.
		i.event(&linkv1.Event{Report: &linkv1.Event_Facts{Facts: &linkv1.Facts{Os: "Fixture", Cores: 8, AgentLimit: 1}}})
		reply, err = act(stall(tasks[2].TaskId), i.key())
		sqliteCheck(t, err)
		if reply.GetWaitsBecause() == "" || holder(tasks[2].TaskId) != "" {
			t.Fatalf("The start without a place gave %v.", reply)
		}
	})
}
