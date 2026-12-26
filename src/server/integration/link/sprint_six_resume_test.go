package linktest

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// The checks M3, M4 and M5 of sprint 6: "Resume" continues the conversation, and a failed start
// resumes once its account is ready.
//
// Each case starts a server, a runner and the stand-in, and waits for no limit of the product.
func TestSprintSixResume(t *testing.T) {
	t.Parallel()
	t.Run("StoppedLead", parallel(testSprintSixResumeStopped))
	t.Run("RunnerRestarted", parallel(testSprintSixResumeAfterRestart))
	t.Run("SignedOutStart", parallel(testSprintSixResumeSignedOut))
	t.Run("SessionMissing", parallel(testSprintSixResumeSessionMissing))
}

func sprintSixResumable(opensNewSession bool) func(*webv1.Agent) bool {
	return func(agent *webv1.Agent) bool {
		return agent.GetCanResume() && agent.GetResumeOpensNewSession() == opensNewSession
	}
}

// requireSprintSixOpened checks how the stand-in of a start opened its session: by the method
// given, in the saved checkout, and by no other method. Since stage 1, part 5, the saved checkout
// of a work project's lead is its worktree, which a resume makes again at the same path ("The
// workers of a lead that works in a worktree" in docs/specs/2026-12-01-repositories-in-full-design.md).
func (s *sprintSixFixture) requireOpened(t *testing.T, startID, method, session string) []sprintSixFrame {
	t.Helper()
	journal := s.journal(t, startID)
	opened := sprintSixCalls(journal, method)
	for _, other := range []string{"session/new", "session/resume", "session/load"} {
		if other != method && sprintSixIndex(journal, other) >= 0 {
			t.Fatalf("The start used %s where it should use %s.", other, method)
		}
	}
	if len(opened) != 1 || opened[0].params(t).CWD != s.folder(startID) ||
		(method != "session/new" && opened[0].params(t).SessionID != session) {
		t.Fatalf("The start did not use %s once for the saved session in the same folder.", method)
	}
	// Every start, new or resumed, gives the session the guide to the tools that it has.
	if guide := string(opened[0].Params); !strings.Contains(guide, "# Your LGTM Studio tools") || !strings.Contains(guide, "`start_worker`: ") {
		t.Fatalf("The session of %s did not receive the guide to its tools.", method)
	}
	var recipe struct {
		Meta struct {
			Claude struct {
				Options struct {
					Denied []string `json:"disallowedTools"`
				} `json:"options"`
			} `json:"claudeCode"`
		} `json:"_meta"`
	}
	if json.Unmarshal(opened[0].Params, &recipe) != nil || !slices.Contains(recipe.Meta.Claude.Options.Denied, "Agent") {
		t.Fatalf("%s lost the Claude Code helper restriction", method)
	}
	return journal
}

// sprintSixPromptTexts returns the texts of prompt frames.
func sprintSixPromptTexts(t *testing.T, frames []sprintSixFrame) []string {
	t.Helper()
	texts := make([]string, 0, len(frames))
	for _, frame := range frames {
		texts = append(texts, frame.text(t))
	}
	return texts
}

// requireSprintSixPrompts checks the prompts that the stand-in of a start received, and that
// they came after the session was opened.
func requireSprintSixPrompts(t *testing.T, journal []sprintSixFrame, opened string, want ...string) {
	t.Helper()
	// A start that opens a new session is a lead's opening, whose first input holds the steps of
	// the project's phase after the goal; a resumed session's prompts are compared whole.
	var prompts []string
	for _, frame := range sprintSixCalls(journal, "session/prompt") {
		prompts = append(prompts, frame.text(t))
	}
	if opened == "session/new" {
		prompts = openingPrompts(t, journal)
	}
	if !slices.Equal(prompts, want) {
		t.Fatalf("The stand-in received the prompts %q, want %q.", prompts, want)
	}
	if len(want) > 0 && sprintSixIndex(journal, "session/prompt") < sprintSixIndex(journal, opened) {
		t.Fatal("The message was written before the session was opened.")
	}
}

// startedSession returns the session that AgentStarted of a start reported.
func (s *sprintSixFixture) startedSession(startID string) string {
	for _, leg := range s.allLegs() {
		for _, report := range sprintFiveReportsAtStage(leg, "forwarded") {
			if report.kind == "agent_started" && report.startID == startID {
				return report.sessionID
			}
		}
	}
	return ""
}

// M3. The owner stops an idle lead and resumes it with a message. The stand-in receives a resume
// of the saved session in the same folder, then the message. The thread shows the resumed note
// and the answer.
func testSprintSixResumeStopped(t *testing.T) {
	const goal, message = "sprint six resume goal", "sprint six resume message"
	f := newSprintSixFixture(t, lifecycleOptions{})
	configureGovernedLead(t, f, false)
	lead, first, _ := f.createLead(t, goal)
	f.idle(t, lead)
	f.stopAgent(t, lead)
	f.log.wait(t, sprintSixWait, "the stopped lead to offer a resume of its session", lead, func(agent *webv1.Agent) bool {
		return lifecycleStopped(agent) && sprintSixResumable(false)(agent)
	})

	text := message
	reply, err := f.resume(t, lead, &text)
	if err != nil || reply.GetTurn() == 0 {
		t.Fatalf("The resume of the stopped lead was refused (%s).", connect.CodeOf(err))
	}
	second := f.start(t, 1)
	if second == first {
		t.Fatal("The resume did not store a new start.")
	}
	items := f.waitThread(t, lead, "the answer to the resume message", func(items []*webv1.ThreadItem) bool {
		return sprintSixItem(items, sprintSixAgentText(reply.GetTurn(), sprintSixAnswer+message)) != nil
	})
	f.idle(t, lead)

	journal := f.requireOpened(t, second, "session/resume", sprintSixSession)
	requireSprintSixPrompts(t, journal, "session/resume", message)
	sent := sprintSixItem(items, sprintSixUser(message))
	if sent == nil || sent.GetNumber() != reply.GetTurn() || sent.GetTurn() != reply.GetTurn() ||
		sent.GetOrigin() != webv1.MessageOrigin_MESSAGE_ORIGIN_OWNER {
		t.Fatal("The owner's message did not begin the first turn of the resumed start.")
	}
	if sprintSixItem(items, sprintSixNote(webv1.ThreadNoteKind_THREAD_NOTE_KIND_AGENT_RESUMED)) == nil {
		t.Fatal("The thread did not show that the lead was resumed.")
	}
	if sprintSixItem(items, sprintSixOpening(goal)) == nil || sprintSixItem(items, sprintSixAgentText(1, sprintSixAnswer+goal)) == nil {
		t.Fatal("The thread lost the conversation before the resume.")
	}
	if f.startedSession(second) != sprintSixSession {
		t.Fatal("The resumed start did not report the saved session.")
	}
}

// M4. The runner is killed in the middle of a turn. After its restart the lead is failed with
// "runner restarted". "Resume" with an empty box writes the carry-on message into the same
// session. The stand-in offers only load, so the agent supervisor loads and discards the replay.
//
// Since stage 1, part 1, the lead lives in a keeper that outlives the runner ("A keeper per agent
// holds the harness session, and it outlives the runner" in
// docs/specs/2026-12-01-full-survival-design.md). The check therefore kills the lead's keeper with
// the runner, as a crash of both does, so that the lead is lost and "Resume" is offered.
func testSprintSixResumeAfterRestart(t *testing.T) {
	const goal, replayed = "sprint six restart goal", "sprint six replayed answer"
	f := newSprintSixFixture(t, lifecycleOptions{process: true})
	configureGovernedLead(t, f, false)
	f.plan = func(n int, id string, _ *linkv1.StartAgent) sprintSixConfig {
		config := f.standIn(id)
		config.Resume = false
		if n == 0 {
			config.Turns = [][]sprintSixAction{{{Text: "working\U0001F600"}, {Mark: "working"}, {Wait: "never"}}}
		} else {
			config.Replay = []string{replayed}
		}
		return config
	}
	lead, first, _ := f.createLead(t, goal)
	f.waitMarker(t, first, "working")
	f.workingOn(t, lead, 1)

	f.proc.kill(t)
	killSurvivalKeeper(t, f.opts.StateDir, first)
	receive(t, f.leg.done, "the killed runner's stream to close")
	f.proc = f.startProcess(t, nil)
	f.leg = f.nextWelcomed(t, "the restarted runner's stream")
	f.log.wait(t, sprintSixWait, "the lead to fail as restarted and offer a resume", lead, func(agent *webv1.Agent) bool {
		return lifecycleFailed(webv1.AgentFailureReason_AGENT_FAILURE_REASON_RUNNER_RESTARTED, false, false)(agent) &&
			sprintSixResumable(false)(agent)
	})

	reply, err := f.resume(t, lead, nil)
	if err != nil || reply.GetTurn() == 0 {
		t.Fatalf("The resume of the restarted lead was refused (%s): %v", connect.CodeOf(err), err)
	}
	second := f.start(t, 1)
	items := f.waitThread(t, lead, "the answer to the carry-on message", func(items []*webv1.ThreadItem) bool {
		return sprintSixItem(items, sprintSixAgentText(reply.GetTurn(), sprintSixAnswer)) != nil
	})
	f.idle(t, lead)

	carry := sprintSixItem(items, func(item *webv1.ThreadItem) bool { return item.GetNumber() == reply.GetTurn() })
	if carry == nil || carry.GetKind() != webv1.ThreadItemKind_THREAD_ITEM_KIND_USER || carry.GetText() == "" ||
		carry.GetOrigin() != webv1.MessageOrigin_MESSAGE_ORIGIN_LGTM_STUDIO {
		t.Fatal("The resume without a message did not store the carry-on message of LGTM Studio.")
	}
	journal := f.requireOpened(t, second, "session/load", sprintSixSession)
	requireSprintSixPrompts(t, journal, "session/load", carry.GetText())
	if slices.ContainsFunc(items, func(item *webv1.ThreadItem) bool { return strings.Contains(item.GetText(), replayed) }) {
		t.Fatal("The replay of the loaded session entered the thread.")
	}
	if f.startedSession(second) != sprintSixSession {
		t.Fatal("The resumed start did not report the saved session.")
	}
}

// M5. The stand-in is described as signed out, and the start fails. ResumeAgent is refused.
// After a scan describes it as signed in, the resume opens a new session with the original goal.
func testSprintSixResumeSignedOut(t *testing.T) {
	const goal = "sprint six signed-out goal"
	f := newSprintSixFixture(t, lifecycleOptions{})
	configureGovernedLead(t, f, false)
	f.plan = func(n int, id string, _ *linkv1.StartAgent) sprintSixConfig {
		config := f.standIn(id)
		config.SignedOut = n == 0
		return config
	}
	lead, _, _ := f.createLead(t, goal)
	f.log.wait(t, sprintSixWait, "the start to fail signed out", lead,
		lifecycleFailed(webv1.AgentFailureReason_AGENT_FAILURE_REASON_SIGNED_OUT, true, false))
	description := filepath.Join(f.scripts, "describe.json")
	signedIn, err := os.ReadFile(description)
	if err != nil {
		t.Fatal(err)
	}
	f.describe(t, false)
	f.log.wait(t, sprintSixWait, "the resume to be off while signed out", lead, func(agent *webv1.Agent) bool {
		return agent.GetState() == webv1.AgentState_AGENT_STATE_FAILED && !agent.GetCanResume()
	})
	_, err = f.resume(t, lead, nil)
	requireItemSevenRefusal(t, err, connect.CodeFailedPrecondition,
		"Claude Code is signed out on Sprint six fixture. The provider refused the sign-in Personal.", "The resume of a signed-out harness")

	// Restore the same approved model options when the account signs in again.
	if err := writeLifecycleFile(description, signedIn); err != nil {
		t.Fatal(err)
	}
	if _, err := f.page.ScanRunnerHarnesses(t.Context(), keyed(&webv1.ScanRunnerHarnessesRequest{Id: f.id})); err != nil {
		t.Fatal(err)
	}
	f.log.wait(t, sprintSixWait, "the resume to open a new session once signed in", lead, sprintSixResumable(true))
	reply, err := f.resume(t, lead, nil)
	if err != nil || reply.GetTurn() == 0 {
		t.Fatalf("The resume once signed in was refused (%s).", connect.CodeOf(err))
	}
	second := f.start(t, 1)
	f.waitThread(t, lead, "the answer to the original goal", func(items []*webv1.ThreadItem) bool {
		return sprintSixItem(items, sprintSixAgentText(reply.GetTurn(), sprintSixAnswer+goal)) != nil
	})
	f.idle(t, lead)
	journal := f.requireOpened(t, second, "session/new", "")
	requireSprintSixPrompts(t, journal, "session/new", goal)
}

// M5. A stand-in that cannot find a session fails the resume with "session missing", and the
// next resume opens a new session with the original goal and the owner's message.
func testSprintSixResumeSessionMissing(t *testing.T) {
	const goal, message = "sprint six missing goal", "sprint six message after the missing session"
	f := newSprintSixFixture(t, lifecycleOptions{})
	configureGovernedLead(t, f, false)
	f.plan = func(n int, id string, _ *linkv1.StartAgent) sprintSixConfig {
		config := f.standIn(id)
		switch n {
		case 1:
			config.Sessions = nil
		case 2:
			config.SessionID = sprintSixFresh
		}
		return config
	}
	lead, first, _ := f.createLead(t, goal)
	f.idle(t, lead)
	f.stopAgent(t, lead)
	f.log.wait(t, sprintSixWait, "the lead to stop", lead, lifecycleStopped)
	opening := sprintSixCalls(f.journal(t, first), "session/prompt")
	if len(opening) != 1 {
		t.Fatal("The lead's first start did not receive one opening input.")
	}
	steps, found := strings.CutPrefix(opening[0].text(t), goal+firstPhaseHeading+"1 Define.")
	if !found {
		t.Fatalf("The lead's first input is %q, want its goal and then the steps of 1 Define.", opening[0].text(t))
	}

	if _, err := f.resume(t, lead, nil); err != nil {
		t.Fatalf("The resume of the stopped lead was refused (%s).", connect.CodeOf(err))
	}
	second := f.start(t, 1)
	f.log.wait(t, sprintSixWait, "the resume to fail with a missing session", lead, func(agent *webv1.Agent) bool {
		return agent.GetState() == webv1.AgentState_AGENT_STATE_FAILED && !agent.GetHoldsFolder() &&
			agent.GetFailure().GetReason() == webv1.AgentFailureReason_AGENT_FAILURE_REASON_SESSION_MISSING &&
			sprintSixResumable(true)(agent)
	})
	missing := f.requireOpened(t, second, "session/resume", sprintSixSession)
	requireSprintSixPrompts(t, missing, "session/resume")

	text := message
	reply, err := f.resume(t, lead, &text)
	if err != nil || reply.GetTurn() == 0 {
		t.Fatalf("The resume after the missing session was refused (%s).", connect.CodeOf(err))
	}
	third := f.start(t, 2)
	f.waitThread(t, lead, "the answer in the new session", func(items []*webv1.ThreadItem) bool {
		return sprintSixItem(items, sprintSixAgentText(reply.GetTurn(), sprintSixAnswer+goal)) != nil
	})
	f.idle(t, lead)
	// Issue 1894, review round 1: the fresh session's one input is the goal, the steps of the phase
	// that the project is in now, and the owner's message. Only the follow-up belongs in the
	// owner's message bubble. The steps of 1 Define stay separate.
	journal := f.requireOpened(t, third, "session/new", "")
	prompts := sprintSixCalls(journal, "session/prompt")
	want := goal + currentPhaseHeading + "1 Define." + steps + "\n\n" + message
	if len(prompts) != 1 || prompts[0].text(t) != want {
		t.Fatalf("The new session began with %q, want the original goal, the steps of 1 Define and the owner's message.", sprintSixPromptTexts(t, prompts))
	}
	if item := sprintSixItem(f.thread(t, lead), func(item *webv1.ThreadItem) bool {
		return item.GetKind() == webv1.ThreadItemKind_THREAD_ITEM_KIND_USER && item.GetTurn() == reply.GetTurn()
	}); item.GetText() != message || item.GetOrigin() != webv1.MessageOrigin_MESSAGE_ORIGIN_OWNER || item.GetPhaseSteps().GetPhaseName() != "1 Define" ||
		item.GetPhaseSteps().GetText() != strings.TrimPrefix(currentPhaseHeading, "\n\n")+"1 Define."+steps {
		t.Fatalf("The opening item of the new session holds %q and the steps %v, want the owner's follow-up and the steps of 1 Define apart.", item.GetText(), item.GetPhaseSteps())
	}
	if f.startedSession(third) != sprintSixFresh {
		t.Fatal("The start after the missing session did not report its new session.")
	}
}
