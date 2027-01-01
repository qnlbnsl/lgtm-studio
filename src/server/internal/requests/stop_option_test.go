package requests

import (
	"context"
	"slices"
	"strings"
	"testing"

	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/board"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/settings"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// stopFixture is a project whose lead started Team lead 11 and Builder 1. Team lead 11 started
// Builder 3.
type stopFixture struct {
	*fixture
	agents                      *agents.Service
	lead, teamLead, own, worker testAgent
	told                        []string
}

func newStopFixture(t *testing.T, db *store.Store) *stopFixture {
	t.Helper()
	f := &stopFixture{fixture: fixtureOnStore(t, db, nil)}
	f.agents = agents.NewService(db, nil, f.registry, filingCommands{f.commands}, nil, nil, t.Context())
	f.agents.WorkerBoard, f.agents.Closings = board.New(db, f.registry, nil), &settings.Closings{}
	f.service.SetAgentStops(f.agents)
	f.service.SetAgentMessages(func(_ context.Context, _ *store.Tx, _, agent, _, text string) error {
		f.told = append(f.told, agent+" "+text)
		return nil
	})
	f.lead = f.agent(t, "", levelAsk)
	f.exec(t, "UPDATE agents SET name='Project lead' WHERE id=$1", f.lead.id)
	f.teamLead = f.named(t, f.lead, "Team lead 11")
	f.exec(t, "UPDATE agents SET role='team_lead' WHERE id=$1", f.teamLead.id)
	f.own, f.worker = f.named(t, f.lead, "Builder 1"), f.named(t, f.teamLead, "Builder 3")
	return f
}

func (f *stopFixture) exec(t *testing.T, sql string, args ...any) {
	t.Helper()
	f.write(t, func(ctx context.Context, tx *store.Tx) error { _, err := tx.Exec(ctx, sql, args...); return err })
}

func (f *stopFixture) named(t *testing.T, lead testAgent, name string) testAgent {
	t.Helper()
	agent := f.agent(t, lead.id, levelAsk)
	f.exec(t, "UPDATE agents SET name=$2 WHERE id=$1", agent.id, name)
	return agent
}

// stopping lists the agents that the owner stopped.
func (f *stopFixture) stopping(t *testing.T) (stopping []string) {
	t.Helper()
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		for _, agent := range []testAgent{f.lead, f.teamLead, f.own, f.worker} {
			var stored bool
			if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM agent_stop_intents i JOIN agents a ON a.id=i.agent_id
    WHERE a.id=$1 AND a.owner_stopped_start=i.start_id)`, agent.id).Scan(&stored); err != nil {
				return err
			}
			if stored {
				stopping = append(stopping, agent.id)
			}
		}
		return nil
	})
	return stopping
}

// sent counts the stops that an agent's machine received.
func (f *stopFixture) sent(agent string) int {
	sent := 0
	for _, command := range f.commands.commands {
		if command.GetStopAgent().GetAgentId() == agent {
			sent++
		}
	}
	return sent
}

func stopQuestion(agent string) *linkv1.AskOwnerRequest {
	return &linkv1.AskOwnerRequest{Question: "Builder 3 still holds task 1.2. What happens with it?", Recommendation: proto.String("Stop it"),
		Options: []*linkv1.QuestionOption{{Label: "Stop it", Description: "Its task becomes free.", StopAgentId: agent}, {Label: "Keep it"}}}
}

func choose(text *string, options ...uint32) *webv1.AnswerRequestRequest {
	return &webv1.AnswerRequestRequest{Answer: &webv1.AnswerRequestRequest_Answers{Answers: &webv1.QuestionAnswers{
		Answers: []*webv1.QuestionAnswer{{Options: options, Text: text}}}}}
}

var acceptIt = &webv1.AnswerRequestRequest{Answer: &webv1.AnswerRequestRequest_Accept{Accept: true}}

func (f *stopFixture) ask(t *testing.T, asker testAgent, agent string) string {
	t.Helper()
	id, err := f.askOwner(t, asker, stopQuestion(agent))
	if err != nil {
		t.Fatalf("The question was refused: %v", err)
	}
	return id
}

// The chosen option stops exactly the agent that the question named, and the lead reads that the
// stop is under way. Another option and the owner's own words stop nothing.
func TestAnswerStopsTheNamedAgent(t *testing.T) {
	t.Parallel()
	const answered = `The owner answered "Builder 3 still holds task 1.2. What happens with it?": `
	const stopping = "LGTM Studio is stopping Builder 3 of Team lead 11. It has not ended yet. Another message tells you when it has ended."
	for name, c := range map[string]struct {
		answer *webv1.AnswerRequestRequest
		stops  bool
		told   string
	}{
		"option": {choose(nil, 0), true, answered + "Stop Builder 3 of Team lead 11\n" + stopping},
		"recommendation": {acceptIt, true,
			`The owner accepted your recommendation for "Builder 3 still holds task 1.2. What happens with it?": Stop Builder 3 of Team lead 11` + "\n" + stopping},
		"other option": {choose(nil, 1), false, answered + "Keep it"},
		"own words":    {choose(proto.String("Stop Builder 3 of Team lead 11")), false, answered + "Stop Builder 3 of Team lead 11"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			filingBackends(t, func(t *testing.T, db *store.Store) {
				f := newStopFixture(t, db)
				id := f.ask(t, f.lead, f.worker.id)
				shown := f.request(t, id)
				option := shown.GetQuestion().GetQuestions()[0].GetOptions()[0]
				if option.GetLabel() != "Stop Builder 3 of Team lead 11" || option.GetDescription() != "Its task becomes free." || shown.GetRecommendation() != option.GetLabel() {
					t.Fatalf("The owner sees %v with the recommendation %q.", option, shown.GetRecommendation())
				}
				f.answer(t, name, id, c.answer)
				var want []string
				if c.stops {
					want = []string{f.worker.id}
				}
				if got := f.stopping(t); !slices.Equal(got, want) || f.sent(f.worker.id) != len(want) {
					t.Errorf("The answer stops %v with %d commands, want %v.", got, f.sent(f.worker.id), want)
				}
				if len(f.told) != 1 || f.told[0] != f.lead.id+" "+c.told {
					t.Errorf("The lead read %q, want %q.", f.told, c.told)
				}
			})
		})
	}
}

// An agent that changed between the question and the answer. The lead never reads of a stop that
// did not happen.
func TestAnswerAboutAnAgentThatChanged(t *testing.T) {
	t.Parallel()
	const name = "Builder 3 of Team lead 11"
	for scenario, c := range map[string]struct {
		change string
		held   bool
		stops  bool
		told   string
	}{
		"ended": {"UPDATE agents SET state='stopped',active_turn=NULL WHERE id=$1", true, false, name + " had already ended, so LGTM Studio stopped nothing."},
		"starts again": {"UPDATE agents SET state='failed',failure_reason='runner_restarted',active_turn=NULL,resume_mark='without_turn' WHERE id=$1", true, false,
			name + " does not run at this moment, and LGTM Studio starts it again by itself. It is not stopped. Ask again when it runs."},
		"new start": {"UPDATE agents SET start_id='019b0000-0000-7000-8000-000000000001' WHERE id=$1", true, true,
			"LGTM Studio is stopping " + name + ". It has not ended yet. Another message tells you when it has ended."},
		"offline": {"", false, true, "The machine of " + name + " is not connected, so the agent is not stopped yet. " +
			"LGTM Studio stops it when the machine connects again. Another message tells you when it has ended."},
	} {
		t.Run(scenario, func(t *testing.T) {
			t.Parallel()
			filingBackends(t, func(t *testing.T, db *store.Store) {
				f := newStopFixture(t, db)
				id := f.ask(t, f.lead, f.worker.id)
				if c.change != "" {
					f.exec(t, c.change, f.worker.id)
				}
				if scenario == "ended" {
					// Another worker of the same lead now has the name.
					f.own = f.named(t, f.teamLead, "Builder 3")
				}
				if !c.held {
					second := f.secondMachine(t)
					f.exec(t, "UPDATE agents SET machine_id=$2 WHERE id=$1", f.worker.id, second)
				}
				f.answer(t, scenario, id, choose(nil, 0))
				if got := f.stopping(t); len(got) > 1 || c.stops != slices.Contains(got, f.worker.id) {
					t.Errorf("The answer stops %v.", got)
				}
				if want := map[bool]int{true: 1}[c.stops && c.held]; f.sent(f.worker.id) != want {
					t.Errorf("The machine got %d stops, want %d.", f.sent(f.worker.id), want)
				}
				if len(f.told) != 1 || !strings.HasSuffix(f.told[0], "\n"+c.told) {
					t.Errorf("The lead read %q, want %q.", f.told, c.told)
				}
			})
		})
	}
}

// secondMachine approves another machine, which is not connected.
func (f *stopFixture) secondMachine(t *testing.T) (id string) {
	t.Helper()
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		machine, err := f.registry.CreateWaiting(ctx, tx, machines.NewMachine{PublicKey: slices.Repeat([]byte{1}, 32), HostName: "Second machine", TokenID: newID(t)})
		if err != nil {
			return err
		}
		id = machine.ID
		return f.registry.SetApproved(ctx, tx, machine.ID, machine.ID)
	})
	return id
}

// The server names the agent in the label, and refuses an agent that the asking lead may not offer
// to stop.
func TestStopOptionNamesItsAgent(t *testing.T) {
	t.Parallel()
	filingBackends(t, func(t *testing.T, db *store.Store) {
		f := newStopFixture(t, db)
		for agent, want := range map[string]string{f.own.id: "Stop Builder 1 of Project lead", f.teamLead.id: "Stop Team lead 11 of Project lead"} {
			req := stopQuestion(agent)
			req.Recommendation = proto.String("Keep it")
			id, err := f.askOwner(t, f.lead, req)
			if err != nil {
				t.Fatal(err)
			}
			shown := f.request(t, id)
			if got := shown.GetQuestion().GetQuestions()[0].GetOptions()[0].GetLabel(); got != want || shown.GetRecommendation() != "Keep it" {
				t.Errorf("The owner sees %q with the recommendation %q, want %q.", got, shown.GetRecommendation(), want)
			}
		}
		f.ask(t, f.teamLead, f.worker.id)

		ended, elsewhere := f.named(t, f.teamLead, "Builder 4"), f.named(t, f.teamLead, "Builder 5")
		f.exec(t, "UPDATE agents SET state='stopped',active_turn=NULL WHERE id=$1", ended.id)
		f.exec(t, "UPDATE agents SET project_id='another' WHERE id=$1", elsewhere.id)
		const invalid = linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST
		for name, c := range map[string]struct {
			asker testAgent
			agent string
			kind  linkv1.ToolRefusalKind
			says  string
			edit  func(*linkv1.AskOwnerRequest)
		}{
			"a worker asks":        {f.worker, f.own.id, invalid, "Only a lead asks the owner to stop an agent.", nil},
			"another project":      {f.lead, elsewhere.id, linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_UNKNOWN_WORKER, "No agent of this project", nil},
			"no agent":             {f.lead, "nobody", linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_UNKNOWN_WORKER, "No agent of this project", nil},
			"itself":               {f.teamLead, f.teamLead.id, invalid, "names you", nil},
			"the lead itself":      {f.lead, f.lead.id, invalid, "names you", nil},
			"the project's lead":   {f.teamLead, f.lead.id, invalid, "the project's lead", nil},
			"an ended agent":       {f.lead, ended.id, linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_WORKER_ENDED, "already ended", nil},
			"another recommended":  {f.lead, f.worker.id, invalid, "must equal the label", func(r *linkv1.AskOwnerRequest) { r.Recommendation = proto.String("Stop Builder 3") }},
			"the same agent twice": {f.lead, f.worker.id, invalid, "only once", func(r *linkv1.AskOwnerRequest) { r.Options[1].StopAgentId = f.worker.id }},
			"a label that copies it": {f.lead, f.worker.id, invalid, "a label of its own", func(r *linkv1.AskOwnerRequest) {
				r.Options[1].Label = "Stop Builder 3 of Team lead 11"
			}},
			"a grant beside it": {f.lead, f.worker.id, invalid, "no grant", func(r *linkv1.AskOwnerRequest) {
				r.Grant = linkv1.LeadGrantKind_LEAD_GRANT_KIND_PLAN
			}},
		} {
			req := stopQuestion(c.agent)
			if c.edit != nil {
				c.edit(req)
			}
			if _, err := f.askOwner(t, c.asker, req); !refusedWith(err, c.kind) || !strings.Contains(err.Error(), c.says) {
				t.Errorf("With %s the question returned %v, want %q.", name, err, c.says)
			}
		}
		if got := f.stopping(t); len(got) != 0 {
			t.Errorf("A question alone stops %v.", got)
		}
	})
}
