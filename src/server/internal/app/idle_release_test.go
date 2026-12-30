package app

import (
	"strings"
	"testing"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/usage"
)

// The import lead waits for a team that is still working. Age only the lead's
// activity so the server uses its production release threshold on both stores.
func TestIdleImportLeadWakesForTeamResult(t *testing.T) {
	t.Parallel()
	wholeServersWith(t, Limits{AgentSweep: 250 * time.Millisecond}, func(t *testing.T, w wholeServer) {
		i := startWholeImport(t, w)
		i.checkouts.site = &importSite{}
		team, _ := i.pages(4)
		lead := i.lead.GetStartAgent().AgentId
		i.finishSetupTurns(i.lead)
		past := time.Now().Add(-16 * time.Minute)
		i.write("UPDATE thread_items SET began_at=$2, turn_opened_at=$2 WHERE agent_id=$1", lead, past)
		i.write("UPDATE requests SET closed_at=$2 WHERE agent_id=$1 AND NOT open", lead, past)
		i.write("UPDATE agents SET can_resume_session=true, idle_since=$2, created_at=$2, started_at=$2, last_output_at=$2 WHERE id=$1", lead, past)

		stop := i.next(func(c *linkv1.Command) bool { return c.GetStopAgent().GetAgentId() == lead })
		if !stop.GetStopAgent().KeepCheckout || stop.GetStopAgent().StartId != i.lead.Id {
			t.Fatalf("The release did not keep the import checkout: %v", stop)
		}
		i.event(&linkv1.Event{Report: &linkv1.Event_AgentEnded{AgentEnded: &linkv1.AgentEnded{
			AgentId: lead, StartId: i.lead.Id, RunId: i.machine.RunID, Reason: linkv1.AgentReportReason_AGENT_REPORT_REASON_STOPPED,
		}}})
		i.done(stop)
		var waiting bool
		i.read(`SELECT state='idle' AND idle_release='released' AND holds_folder AND run_id IS NULL
            AND NOT EXISTS(SELECT 1 FROM stalled_work WHERE project_id=$2) FROM agents WHERE id=$1`, []any{lead, i.project}, &waiting)
		if !waiting {
			t.Fatal("The import lead did not wait quietly for its team.")
		}

		const result = "The team finished the three page drawings. Check the drawings."
		post := i.tool(team, &linkv1.CallToolRequest{Tool: &linkv1.CallToolRequest_Post{Post: &linkv1.PostRequest{
			ToLead: true, Kind: linkv1.PostKind_POST_KIND_HANDOFF, ActionRequired: true, Text: result,
		}}})
		if post.GetPost().GetPostId() == "" {
			t.Fatalf("The team could not hand its result to the lead: %v", post)
		}
		wake := i.next(func(c *linkv1.Command) bool {
			if c.GetPrompt().GetAgentId() == lead {
				t.Fatal("The result went out before the new start.")
			}
			return c.GetStartAgent().GetAgentId() == lead
		})
		start := wake.GetStartAgent()
		if start.GetResumeSessionId() != "session-"+lead || !start.KeepCheckout || start.Goal != "" || !start.ImportLead {
			t.Fatalf("The lead did not resume the import: %v", start)
		}
		i.read("SELECT EXISTS(SELECT 1 FROM agent_waiting_notices WHERE lead_id=$1 AND post_id=$2)", []any{lead, post.GetPost().PostId}, &waiting)
		if !waiting {
			t.Fatal("The result did not wait for start confirmation.")
		}
		i.started(wake, nil)
		prompt := i.next(func(c *linkv1.Command) bool { return c.GetPrompt().GetAgentId() == lead })
		if prompt.GetPrompt().StartId != wake.Id || !strings.Contains(prompt.GetPrompt().Text, result) {
			t.Fatalf("The resumed lead received %v", prompt)
		}
		i.done(prompt)
	})
}

func (i *wholeImport) finishSetupTurns(start *linkv1.Command) {
	i.t.Helper()
	lead := start.GetStartAgent().AgentId
	// Finish the opening turn, then acknowledge each setup prompt before
	// ending its turn. Unacknowledged messages must prevent release.
	for i.rest(start) {
		var turn uint64
		i.read("SELECT coalesce(active_turn,0) FROM agents WHERE id=$1", []any{lead}, &turn)
		if turn == 0 {
			break
		}
		cmd := i.next(func(c *linkv1.Command) bool { return c.GetPrompt().GetAgentId() == lead && c.GetPrompt().Turn == turn })
		i.event(&linkv1.Event{Report: &linkv1.Event_MessageDelivered{MessageDelivered: &linkv1.MessageDelivered{
			AgentId: lead, StartId: start.Id, RunId: i.machine.RunID, Item: turn,
			Outcome: linkv1.MessageDeliveryOutcome_MESSAGE_DELIVERY_OUTCOME_BEGAN_TURN,
		}}})
		i.done(cmd)
	}
}

// The last part of a usage window remains available to the team's
// existing session, including the final check immediately before dispatch.
func TestIdleWakeUsesRemainingAllowance(t *testing.T) {
	t.Parallel()
	wholeServersWith(t, Limits{AgentSweep: time.Hour}, func(t *testing.T, w wholeServer) {
		i := startWholeImport(t, w)
		i.checkouts.site = &importSite{}
		team, _ := i.pages(4)
		i.finishSetupTurns(team)
		agent := team.GetStartAgent().AgentId
		i.write("UPDATE agents SET idle_release='releasing',can_resume_session=true WHERE id=$1", agent)
		i.event(&linkv1.Event{Report: &linkv1.Event_AgentEnded{AgentEnded: &linkv1.AgentEnded{
			AgentId: agent, StartId: team.Id, RunId: i.machine.RunID, Reason: linkv1.AgentReportReason_AGENT_REPORT_REASON_STOPPED,
		}}})
		placement := team.GetStartAgent().GetLaunchPolicy().GetPlacement()
		if placement.GetSignInId() != claudeAccount {
			t.Fatalf("Unexpected team placement: %v", placement)
		}
		slot := usage.SignInSlotID(claudeAccount)
		i.write(`INSERT INTO usage_accounts(id,machine_id,harness,signed_in,observed_at)
VALUES($1,$1,'claude',true,now()) ON CONFLICT (id) DO UPDATE SET signed_in=true`, slot)
		i.write(`INSERT INTO usage_limits(account_row,key,used_basis_points,observed_at,resets_at,signal)
VALUES($1,'idle-test',9900,now(),$2,0)`, slot, time.Now().Add(time.Hour))
		client := lgtmv1connect.NewAgentServiceClient(w.http, w.cfg.PublicURL)
		_, err := client.SendMessage(t.Context(), projectRequest(&webv1.SendMessageRequest{AgentId: agent, Text: "Continue the import."}, i.key()))
		sqliteCheck(t, err)
		wake := i.next(func(c *linkv1.Command) bool { return c.GetStartAgent().GetAgentId() == agent })
		if wake.GetStartAgent().GetResumeSessionId() != "session-"+agent {
			t.Fatal("The team lost its session.")
		}
		i.started(wake, nil)
		prompt := i.next(func(c *linkv1.Command) bool { return c.GetPrompt().GetAgentId() == agent })
		if prompt.GetPrompt().StartId != wake.Id {
			t.Fatal("The message went to the wrong start.")
		}
		i.done(prompt)
	})
}
