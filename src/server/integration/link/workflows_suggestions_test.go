package linktest

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
)

const lessonText = "Name the file before the note."

func (f *workflowsFixture) settings() lgtmv1connect.SettingsServiceClient {
	return lgtmv1connect.NewSettingsServiceClient(copyProjectHTTPClient(f.server.HTTPClient), f.server.URL)
}

func (f *workflowsFixture) recordSessions(t *testing.T) {
	t.Helper()
	if _, err := f.settings().ConfigureSessionReports(t.Context(), partThreeBKeyed(&webv1.ConfigureSessionReportsRequest{Enabled: true})); err != nil {
		t.Fatal(err)
	}
}

// reportingProfile is a profile of the one writer that files closing reports.
func reportingProfile(id, prompt string) *webv1.AgentProfile {
	p := starterProfile(id, prompt)
	p.Tools, p.Permissions = append(p.Tools, "submit_session_report"), append(p.Permissions, "session.record")
	return p
}

func reportTurn(arguments map[string]any) []sprintSevenAction {
	return []sprintSevenAction{sevenCall(sprintSevenCall{Tool: "submit_session_report", Result: "report", Arguments: arguments}), sevenText("Reported")}
}

// suggestion reviews the reports and returns the one suggestion that waits.
func (f *workflowsFixture) suggestion(t *testing.T) *webv1.SessionSuggestion {
	t.Helper()
	if _, err := f.settings().ReviewSessionReports(t.Context(), partThreeBKeyed(&webv1.ReviewSessionReportsRequest{})); err != nil {
		t.Fatal(err)
	}
	reply, err := f.settings().ListSessionReports(t.Context(), connect.NewRequest(&webv1.ListSessionReportsRequest{SuggestionsOnly: true}))
	if err != nil || len(reply.Msg.GetSuggestions()) != 1 {
		t.Fatalf("The review made %v, %v.", reply, err)
	}
	return reply.Msg.GetSuggestions()[0]
}

func (f *workflowsFixture) draft(t *testing.T, ref *webv1.DefinitionRef) *webv1.GetDefinitionResponse {
	t.Helper()
	reply, err := f.flows.GetDefinition(t.Context(), connect.NewRequest(&webv1.GetDefinitionRequest{Ref: ref, Draft: true}))
	if err != nil {
		t.Fatal(err)
	}
	return reply.Msg
}

// change saves a change of a profile over a draft, as the page does.
func (f *workflowsFixture) change(t *testing.T, ref *webv1.DefinitionRef, draft *webv1.GetDefinitionResponse, cause *webv1.DefinitionCause, prompt string) (uint32, error) {
	t.Helper()
	profile := proto.CloneOf(draft.GetProfile())
	profile.Prompt = prompt
	m := &webv1.SaveDefinitionRequest{Ref: ref, Definition: &webv1.SaveDefinitionRequest_Profile{Profile: profile}, Cause: cause,
		Base: draft.GetBase(), BaseSha256: draft.GetBaseSha256()}
	reply, err := f.flows.SaveDefinition(t.Context(), partThreeBKeyed(m))
	if err != nil {
		return 0, err
	}
	return reply.Msg.GetVersion(), nil
}

func (f *workflowsFixture) suggested(t *testing.T) *webv1.SuggestedChange {
	t.Helper()
	reply, err := f.flows.ListSuggestedChanges(t.Context(), connect.NewRequest(&webv1.ListSuggestedChangesRequest{RepositoryId: f.repositoryID}))
	if err != nil || len(reply.Msg.GetChanges()) != 1 {
		t.Fatalf("The changes are %v, %v.", reply, err)
	}
	return reply.Msg.GetChanges()[0]
}

// A session report becomes a suggestion, and the owner approves it as a version of a shipped, a global
// or a repository's profile. A run that started before keeps its text for every later agent, and a run
// after it starts with the new one. The change names the runs that received it. A stale base is refused,
// and a withdrawal and a revert are versions too. A repository's version takes effect only when the
// owner approves it as a commit has it, and Studio writes its files only when the owner asks for it.
func TestWorkflowSuggestionReachesTheNextRun(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct{ profile, base string }{
		"a shipped profile":      {profile: "writer"},
		"a global profile":       {profile: "scribe", base: "global"},
		"a repository's profile": {profile: "scribe", base: "repository"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newWorkflowsFixture(t)
			f.waitChoice(t)
			f.recordSessions(t)
			ref := globalRef(webv1.DefinitionKind_DEFINITION_KIND_AGENT, c.profile)
			first := uint32(0)
			if c.base == "global" {
				first = 1
				f.saveProfile(t, 0, reportingProfile("scribe", "Write the first text."))
			}
			inRepository := c.base == "repository"
			if inRepository {
				first = 1
				f.writeDefinition(t, "agents/scribe/agent.yaml", strings.NewReplacer("[return_result]", "[return_result, submit_session_report, start_worker]",
					"result.return]", "result.return, session.record, agents.start]").Replace(scribeManifest))
				f.writeDefinition(t, "agents/scribe/prompt.md", "Write the first text.")
				f.commit(t, "Add a scribe")
				f.readDefinitions(t)
				ref = &webv1.DefinitionRef{Kind: ref.GetKind(), Scope: webv1.DefinitionScope_DEFINITION_SCOPE_REPOSITORY, RepositoryId: f.repositoryID, Id: "scribe"}
				f.decide(t, ref, 1, webv1.DefinitionDecision_DEFINITION_DECISION_APPROVE)
			}
			flow := &webv1.Workflow{Id: "one", Name: "One", AgentLimit: 3, Agents: []*webv1.WorkflowAgent{ownPlace("main", c.profile, nil)},
				Steps: append(oneStep("main"), &webv1.WorkflowStep{Id: "again", Name: "Again", Agent: "main", After: []string{"do"}, Instructions: "Go on."})}
			f.saveWorkflow(t, 0, flow)
			f.plan7 = func(_ int, id string, start *linkv1.StartAgent) sprintSevenConfig {
				config := f.config(id)
				report := reportTurn(map[string]any{"no_lesson": "Nothing new."})
				if strings.Contains(start.GetGoal(), "Your step is Do.") && strings.Contains(start.GetGoal(), "The first note") {
					report = reportTurn(map[string]any{"outcome": "The note had no file name.", "improvement": lessonText, "category": "rule"})
				}
				config.Turns = [][]sprintSevenAction{{sevenMark("opened"), returnResult("result", "Done."), sevenText("Finished")}, report}
				if session := start.GetResumeSessionId(); session != "" {
					config.SessionID, config.Sessions = session, []string{session}
				}
				if strings.Contains(start.GetGoal(), "Your step is Again.") {
					config.Turns[0] = []sprintSevenAction{sevenMark("opened"), sevenWait("go"), returnResult("result", "Done."), sevenText("Finished")}
				}
				return config
			}
			told := func(run *webv1.WorkflowRun, step string) bool {
				t.Helper()
				start, message := f.startAgentOf(t, runStep(run, step).GetAgentId())
				f.waitMarker(t, start, "opened")
				text := sprintSevenInstructions(t, sprintSevenOpening(t, f.journal(t, start)), message.GetInstructionsSha256())
				return strings.Contains(text, lessonText)
			}
			steps := func(goal string) (*webv1.CreateProjectResponse, *webv1.WorkflowRun) {
				t.Helper()
				project := f.create(t, "one", goal, true)
				return project, f.waitRun(t, project.GetProjectId(), "the second step", stepIs("again", stepWorking, 1))
			}

			// The lead of the first step reports when its run ends, so end this run first.
			before, run := steps("The first note")
			start, _ := f.startAgentOf(t, runStep(run, "again").GetAgentId())
			f.release(t, start, "go")
			f.waitAgent(t, before.GetLeadAgentId(), webv1.AgentState_AGENT_STATE_STOPPED)
			pending := f.suggestion(t)
			if pending.GetSuggestion() != lessonText {
				t.Fatalf("The suggestion is %v.", pending)
			}

			older := f.create(t, "one", "The older run", true)
			olderRun := f.waitRun(t, older.GetProjectId(), "the older run's second step", stepIs("again", stepWorking, 1))
			draft := f.draft(t, ref)
			text := draft.GetProfile().GetPrompt()
			cause := &webv1.DefinitionCause{Cause: &webv1.DefinitionCause_Suggestion{Suggestion: &webv1.AppliedSuggestion{Id: pending.GetId(), Text: pending.GetSuggestion()}}}
			version, err := f.change(t, ref, draft, cause, text+"\n\n"+lessonText)
			if err != nil || version != first+1 {
				t.Fatalf("The approval gave %d, %v.", version, err)
			}
			if _, err := f.change(t, ref, draft, cause, "Another text."); connect.CodeOf(err) != connect.CodeAborted {
				t.Fatalf("A save over the stale base gave %v.", err)
			}
			if s := f.suggested(t); s.GetSuggestion().GetText() != lessonText || len(s.GetSuggestion().GetReportIds()) != 1 || s.GetReceived() != 0 {
				t.Fatalf("The change is %v.", s)
			}

			publish := func(version uint32, want string) {
				t.Helper()
				if !inRepository {
					return
				}
				path := filepath.Join(f.checkout, ".lgtm/agents/scribe/prompt.md")
				before := fileText(path)
				decision := &webv1.DecideDefinitionRequest{Ref: ref, Version: version, Decision: webv1.DefinitionDecision_DEFINITION_DECISION_APPROVE}
				if _, err := f.flows.DecideDefinition(t.Context(), partThreeBKeyed(decision)); connect.CodeOf(err) != connect.CodeFailedPrecondition {
					t.Fatalf("The approval without a commit gave %v.", err)
				}
				if got := f.readDefinitions(t); len(got.GetProposed()) != 0 || workflowGit(t, f.checkout, "status", "--porcelain") != "" {
					t.Fatalf("The proposal touched the checkout, or the commit before it took its place: %v", got)
				}
				reply, err := f.flows.GetDefinition(t.Context(), connect.NewRequest(&webv1.GetDefinitionRequest{Ref: ref, Version: &version}))
				if err != nil || len(reply.Msg.GetFiles()) != 1 || reply.Msg.GetFiles()[0].GetPath() != ".lgtm/agents/scribe/prompt.md" ||
					reply.Msg.GetFiles()[0].GetBefore() != before || reply.Msg.GetFiles()[0].GetContent() != want {
					t.Fatalf("The proposal shows %v, %v.", reply, err)
				}
				// Studio does not write over an edit that somebody made in the checkout.
				if err := os.WriteFile(path, []byte("An edit by hand."), 0o600); err != nil {
					t.Fatal(err)
				}
				write := func(shown *webv1.GetDefinitionResponse) error {
					_, err := f.flows.WriteDefinitionFiles(t.Context(), partThreeBKeyed(&webv1.WriteDefinitionFilesRequest{Ref: ref, Version: version, FilesSha256: shown.GetFilesSha256()}))
					return err
				}
				if err := write(reply.Msg); connect.CodeOf(err) != connect.CodeAborted {
					t.Fatalf("Writing over an edit gave %v.", err)
				}
				workflowGit(t, f.checkout, "checkout", "--", ".lgtm")
				// A comment in the file that the page does not show as changed stays.
				manifest := filepath.Join(f.checkout, ".lgtm/agents/scribe/agent.yaml")
				comment := fileText(manifest) + "# A note of a person.\n"
				if err := os.WriteFile(manifest, []byte(comment), 0o600); err != nil {
					t.Fatal(err)
				}
				if err := write(reply.Msg); connect.CodeOf(err) != connect.CodeAborted || fileText(path) != before {
					t.Fatalf("Writing after a file of the page changed gave %v and %q.", err, fileText(path))
				}
				if reply, err = f.flows.GetDefinition(t.Context(), connect.NewRequest(&webv1.GetDefinitionRequest{Ref: ref, Version: &version})); err != nil {
					t.Fatal(err)
				}
				if err := write(reply.Msg); err != nil || fileText(path) != want || fileText(manifest) != comment {
					t.Fatalf("The files have %q and %q after %v.", fileText(path), fileText(manifest), err)
				}
				commit := f.commit(t, "Take the suggestion")
				got := f.readDefinitions(t)
				if len(got.GetProposed()) != 1 || got.GetProposed()[0].GetProposed().GetVersion() != version || got.GetProposed()[0].GetProposed().GetSourceCommit() != commit {
					t.Fatalf("The commit proposes %v.", got)
				}
				f.decide(t, ref, version, webv1.DefinitionDecision_DEFINITION_DECISION_APPROVE)
			}
			if inRepository {
				waiting, run := steps("While the proposal waits")
				if told(run, "do") || f.suggested(t).GetState() != webv1.SuggestedChangeState_SUGGESTED_CHANGE_STATE_PROPOSED {
					t.Fatalf("The proposal took effect: %v", f.suggested(t))
				}
				f.stopAgent(t, runStep(run, "again").GetAgentId())
				f.stopAgent(t, waiting.GetLeadAgentId())
			}
			publish(version, text+"\n\n"+lessonText)

			after, run := steps("After the approval")
			if !told(run, "do") || !told(run, "again") {
				t.Fatal("An agent of the next run was not told the change.")
			}
			if told(olderRun, "do") || told(olderRun, "again") {
				t.Fatal("An agent of the older run was told the change.")
			}
			// A resume keeps the text of its run, and it is no second receipt.
			for _, run := range []*webv1.WorkflowRun{olderRun, run} {
				agent := runStep(run, "again").GetAgentId()
				f.stopAgent(t, agent)
				f.waitAgent(t, agent, webv1.AgentState_AGENT_STATE_STOPPED)
				before, first := f.startAgentOf(t, agent)
				text := "Go on."
				if _, err := f.resume(t, agent, &text); err != nil {
					t.Fatal(err)
				}
				var start string
				var second *linkv1.StartAgent
				waitFor(t, sprintSixWait, "the start of the resume", func() bool { start, second = f.startAgentOf(t, agent); return start != before })
				f.waitMarker(t, start, "opened")
				if !bytes.Equal(first.GetInstructionsSha256(), second.GetInstructionsSha256()) {
					t.Fatal("The resume got another text.")
				}
			}
			s := f.suggested(t)
			if s.GetState() != webv1.SuggestedChangeState_SUGGESTED_CHANGE_STATE_ACTIVE || s.GetReceived() != 1 || s.GetReceivers()[0].GetProjectId() != after.GetProjectId() {
				t.Fatalf("The change is %v after one run.", s)
			}
			f.stopAgent(t, runStep(run, "again").GetAgentId())

			withdraws := &webv1.DefinitionCause{Cause: &webv1.DefinitionCause_Withdraws{Withdraws: s.GetChange()}}
			if version, err = f.change(t, ref, f.draft(t, ref), withdraws, text); err != nil {
				t.Fatal(err)
			}
			publish(version, text)
			if s := f.suggested(t); s.GetState() != webv1.SuggestedChangeState_SUGGESTED_CHANGE_STATE_ENDED || s.GetReceived() != 1 {
				t.Fatalf("The change is %v after its withdrawal.", s)
			}
			_, run = steps("After the withdrawal")
			if told(run, "do") {
				t.Fatal("A run after the withdrawal was told the change.")
			}
			f.stopAgent(t, runStep(run, "again").GetAgentId())

			back := &webv1.DefinitionCause{Cause: &webv1.DefinitionCause_RevertsTo{RevertsTo: first + 1}}
			if version, err = f.change(t, ref, f.draft(t, ref), back, text+"\n\n"+lessonText); err != nil {
				t.Fatal(err)
			}
			publish(version, text+"\n\n"+lessonText)
			_, run = steps("After the revert")
			if s := f.suggested(t); !told(run, "do") || s.GetState() != webv1.SuggestedChangeState_SUGGESTED_CHANGE_STATE_ACTIVE || s.GetReceived() != 2 {
				t.Fatalf("The change is %v after the revert.", s)
			}
		})
	}
}

// The machine runs one agent. The lead of a finished step files its report before it gives its place
// to the next step, and the next step begins after it. An agent whose profile lacks the reporting tool
// is not asked.
func TestWorkflowStepReportsBeforeItGivesItsPlace(t *testing.T) {
	t.Parallel()
	f := newWorkflowsFixture(t)
	f.limitAgents(t, 1)
	f.recordSessions(t)
	f.saveProfile(t, 0, reportingProfile("reports", "Do your step."))
	f.saveProfile(t, 0, starterProfile("silent", "Do your step."))
	f.saveWorkflow(t, 0, &webv1.Workflow{Id: "three", Name: "Three", Agents: []*webv1.WorkflowAgent{ownPlace("main", "reports", nil), ownPlace("quiet", "silent", nil)},
		Steps: append(oneStep("main"), &webv1.WorkflowStep{Id: "more", Name: "More", Agent: "quiet", After: []string{"do"}, Instructions: "Go on."},
			&webv1.WorkflowStep{Id: "end", Name: "End", Agent: "main", After: []string{"more"}, Instructions: "End it."})})
	f.plan7 = func(_ int, id string, _ *linkv1.StartAgent) sprintSevenConfig {
		config := f.config(id)
		config.Turns = [][]sprintSevenAction{{returnResult("result", "Done."), sevenText("Finished")}, reportTurn(map[string]any{"no_lesson": "The step went well."})}
		return config
	}
	project := f.create(t, "three", "Write a note", true)
	run := f.waitRun(t, project.GetProjectId(), "the end of the run", func(run *webv1.WorkflowRun) bool { return run.GetState() == runFinished })
	for step, want := range map[string]int{"do": 2, "more": 1, "end": 2} {
		agent := runStep(run, step).GetAgentId()
		f.waitAgent(t, agent, webv1.AgentState_AGENT_STATE_STOPPED)
		start, _ := f.startAgentOf(t, agent)
		if got := len(sprintSixCalls(f.journal(t, start), "session/prompt")); got != want {
			t.Errorf("The agent of the step %s received %d messages, want %d.", step, got, want)
		}
	}
	reply, err := f.settings().ListSessionReports(t.Context(), connect.NewRequest(&webv1.ListSessionReportsRequest{}))
	if err != nil || len(reply.Msg.GetUnfiled()) != 0 {
		t.Fatalf("The reports are %v, %v.", reply, err)
	}
	filed := 0
	for _, report := range reply.Msg.GetReports() {
		if !report.GetAgentSubmitted() {
			continue
		}
		filed++
		if names := report.GetAssignments(); len(names) != 1 || names[0] != "Do" && names[0] != "End" {
			t.Errorf("The report covers %q.", names)
		}
	}
	if filed != 2 {
		t.Errorf("The agents filed %d reports, want one for each step with the tool.", filed)
	}
}

// The server asks a finished lead for its report after its other checks, and decides again after the
// answer. A lead that waits for the owner is not asked before the owner answered. A lead whose place
// nobody needs any more keeps it, with its report filed.
func TestWorkflowReportComesBetweenTheChecksAndTheStop(t *testing.T) {
	t.Parallel()
	for name, asks := range map[string]bool{"the place is not needed any more": false, "a question to the owner": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newWorkflowsFixture(t)
			f.limitAgents(t, 1)
			f.recordSessions(t)
			profile := reportingProfile("reports", "Do your step.")
			profile.Tools, profile.Permissions = append(profile.Tools, "ask_owner"), append(profile.Permissions, "owner.ask")
			f.saveProfile(t, 0, profile)
			f.saveProfile(t, 0, starterProfile("silent", "Do your step."))
			f.saveWorkflow(t, 0, &webv1.Workflow{Id: "two", Name: "Two", Agents: []*webv1.WorkflowAgent{ownPlace("main", "reports", nil), ownPlace("quiet", "silent", nil)},
				Steps: append(oneStep("main"), &webv1.WorkflowStep{Id: "more", Name: "More", Agent: "quiet", After: []string{"do"}, Instructions: "Go on."})})
			report := append([]sprintSevenAction{sevenWait("report")}, reportTurn(map[string]any{"no_lesson": "The step went well."})...)
			f.plan7 = func(n int, id string, _ *linkv1.StartAgent) sprintSevenConfig {
				config := f.config(id)
				switch {
				case n > 0:
					config.Turns = [][]sprintSevenAction{{sevenWait("end")}}
				case asks:
					ask := sevenCall(sprintSevenCall{Tool: "ask_owner", Result: "asked", Arguments: map[string]any{"question": "Publish this draft?", "recommendation": "Wait."}})
					config.Turns = [][]sprintSevenAction{{ask, returnResult("result", "A draft."), sevenText("Waiting")}, {sevenText("Thank you")}, report}
				default:
					config.Turns = [][]sprintSevenAction{{returnResult("result", "Done."), sevenText("Finished")}, report}
				}
				return config
			}
			project := f.create(t, "two", "Two steps", true)
			lead := project.GetLeadAgentId()
			start, _ := f.startAgentOf(t, lead)
			messages := func() int { return len(sprintSixCalls(f.journal(t, start), "session/prompt")) }
			filed := func() int {
				return scalar[int](t, f.db, "SELECT count(*) FROM session_closings WHERE agent_id = $1 AND state = 'no_lesson'", lead)
			}
			f.succeeded(t, start, "result")
			before := 1
			if asks {
				request := partThreeAText(f.succeeded(t, start, "asked"), "request_id")
				f.waitRun(t, project.GetProjectId(), "the step that waits for the answer", queueSays("waits for the owner's answer"))
				f.staysIdle(t, lead, "The owner did not answer")
				if got := messages(); got != 1 {
					t.Fatalf("The lead with an open question received %d messages.", got)
				}
				requests := lgtmv1connect.NewRequestServiceClient(copyProjectHTTPClient(f.server.HTTPClient), f.server.URL)
				if _, err := stageOneAnswer(t, requests, &webv1.AnswerRequestRequest{RequestId: request, Answer: &webv1.AnswerRequestRequest_Accept{Accept: true}}); err != nil {
					t.Fatal(err)
				}
				before = 2
			}
			waitFor(t, sprintSixWait, "the request for the report", func() bool { return messages() == before+1 })
			if f.stops(t) != "" || filed() != 0 {
				t.Fatal("The lead was stopped before its report.")
			}
			if asks {
				f.release(t, start, "report")
				f.waitAgent(t, lead, webv1.AgentState_AGENT_STATE_STOPPED)
				f.waitRun(t, project.GetProjectId(), "the next step", stepIs("more", stepWorking, 1))
			} else {
				f.limitAgents(t, 2)
				f.waitRun(t, project.GetProjectId(), "the next step", stepIs("more", stepWorking, 1))
				f.release(t, start, "report")
				waitFor(t, sprintSixWait, "the report", func() bool { return filed() == 1 })
				f.staysIdle(t, lead, "The machine has room")
			}
			if filed() != 1 || messages() != before+1 {
				t.Fatalf("The lead filed %d reports after %d messages.", filed(), messages())
			}
		})
	}
}
