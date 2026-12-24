package linktest

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// The paired checks G1 to G6 of stage 2, part 6 (docs/specs/2026-12-02-server-holds-every-sign-in-
// design.md, "How part 6 is proven done"). The fixture is in sign_ins_fixture_test.go.
//
// The checks act through the calls that the website makes; the browser specs of s2-signin-web
// cover the pages themselves. Each check builds the real runner and the stand-in once, which takes
// most of its time on a loaded host, and then runs two or more machines and several starts, so
// each takes longer than 20 seconds.

const (
	works   = webv1.SignInMachineState_SIGN_IN_MACHINE_STATE_WORKS
	refused = webv1.SignInMachineState_SIGN_IN_MACHINE_STATE_REFUSED
)

// G1. A Claude Code sign-in reaches every machine. Two machines run the scripted Claude Code, and
// neither has a sign-in of its own. The owner adds a sign-in, and both machines show "Works". A
// lead starts on each with the token in CLAUDE_CODE_OAUTH_TOKEN and a CLAUDE_CONFIG_DIR inside the
// runner's state folder. No record holds any form of the token.
//
// The second half is the server's part of G6: a machine's details count the sign-ins of each
// harness that work there, from the states that the watch of sign-ins shows.
func TestSignInReachesEveryMachine(t *testing.T) {
	t.Parallel()
	f := newSignInFixture(t)
	studio := f.addMachine(t, "Studio", false)
	laptop := f.addMachine(t, "Laptop", false)
	machines := []*signInMachine{studio, laptop}
	for _, m := range machines {
		m.waitChoice(t, false)
		if !m.hasMachineUsage(t) {
			t.Fatal("The initial description did not create a signed-out usage row.")
		}
	}

	f.setAccepted(t, signInTokenA)
	for _, m := range machines {
		m.writeDescription(t)
	}
	personal := f.addSignIn(t, "Personal", signInTokenA)
	for _, m := range machines {
		if m.hasMachineUsage(t) {
			t.Error("The signed-out usage row stayed after the server's sign-in covered the machine.")
		}
	}
	for _, m := range machines {
		f.waitState(t, personal, m.id, works)
		m.waitChoice(t, true)
	}

	var leads []string
	for _, m := range machines {
		lead := m.createLead(t, m.addRepository(t), "sign-in goal on "+m.id, nil)
		leads = append(leads, lead)
		startID, start := m.latestStart(t, lead, 0)
		if start.GetSignInId() != personal {
			t.Fatalf("The lead's start names the sign-in %q, want %q.", start.GetSignInId(), personal)
		}
		seen := m.seen(t, startID)
		if seen.TokenSHA256 != signInDigest(signInTokenA) || !seen.Accepted {
			t.Fatal("The scripted Claude Code did not receive the server's token in CLAUDE_CODE_OAUTH_TOKEN.")
		}
		if seen.ConfigDir != m.agentHome(lead) {
			t.Fatalf("The scripted Claude Code ran with CLAUDE_CONFIG_DIR %q, want the agent's own folder.", seen.ConfigDir)
		}
		requireInside(t, seen.ConfigDir, m.opts.StateDir, "CLAUDE_CONFIG_DIR")
		f.idle(t, lead, "the lead to answer its first prompt")
	}
	for _, m := range machines {
		f.waitState(t, personal, m.id, works)
	}

	// G6, the machine's details. A second sign-in whose token the harness refuses shows "Refused"
	// after "Check", so each machine counts one sign-in of Claude Code that works there.
	spare := f.addSignIn(t, "Spare", signInTokenB)
	for _, m := range machines {
		m.writeDescription(t)
	}
	if _, err := f.signIns.CheckSignIn(t.Context(), keyed(&webv1.CheckSignInRequest{SignInId: spare})); err != nil {
		t.Fatalf("CheckSignIn failed (%s).", connect.CodeOf(err))
	}
	for _, m := range machines {
		f.waitState(t, spare, m.id, refused)
		count := 0
		for _, signIn := range signInsOf(t, f.signIns) {
			for _, machine := range signIn.GetMachines() {
				if signIn.GetHarness() == "claude" && machine.GetRunnerId() == m.id && machine.GetState() == works {
					count++
				}
			}
		}
		if count != 1 {
			t.Fatalf("The machine counts %d sign-ins of Claude Code that work there, want 1.", count)
		}
	}
	f.setAccepted(t, signInTokenA, signInTokenB)
	laptop.writeDescription(t)
	f.prefer(t, spare, laptop.id, true)
	f.waitState(t, spare, laptop.id, works)
	laptop.waitChoiceWithSignIn(t, true, spare)
	studio.waitChoiceWithSignIn(t, true, personal)

	f.requireNoSecret(t, signInTokenA, machines, leads...)
	f.requireNoSecret(t, signInTokenB, machines, leads...)
}

// G2. The owner's Claude Code folder stays apart. After a turn of a lead, the owner's .claude is
// unchanged, and the agent's own folder holds its conversation. A resume continues it, also after
// the runner is replaced by a newer build. A description leaves no folder behind.
func TestSignInOwnerFolderStaysApart(t *testing.T) {
	t.Parallel()
	f := newSignInFixture(t)
	studio := f.addMachine(t, "Studio", false)
	owner := ownerClaudeDigest(t, studio.home)
	f.setAccepted(t, signInTokenA)
	f.addSignIn(t, "Personal", signInTokenA)
	studio.rescan(t)
	studio.waitChoice(t, true)

	lead := studio.createLead(t, studio.addRepository(t), "owner folder goal", nil)
	first, _ := studio.latestStart(t, lead, 0)
	f.idle(t, lead, "the lead to answer its first prompt")
	f.send(t, lead, "second message of the owner")
	waitFor(t, signInWait, "the lead's answer to the second message", func() bool {
		return hasText(f.thread(t, lead), "answer: second message of the owner")
	})
	f.idle(t, lead, "the lead to finish its second turn")

	if ownerClaudeDigest(t, studio.home) != owner {
		t.Fatal("The owner's .claude folder changed during the lead's turns.")
	}
	conversation := filepath.Join(studio.agentHome(lead), "projects", "sign-in-session-"+first+".jsonl")
	data, err := os.ReadFile(conversation)
	if err != nil || !strings.Contains(string(data), "second message of the owner") {
		t.Fatal("The agent's own harness folder does not hold its conversation.")
	}
	if info, err := os.Stat(studio.agentHome(lead)); err != nil || info.Mode().Perm() != 0o700 {
		t.Fatal("The agent's harness folder is missing or not private.")
	}

	// A resume finds the conversation in the agent's folder, because the stand-in looks nowhere
	// else.
	f.stop(t, lead)
	before := studio.startCount()
	f.resume(t, lead)
	resumed, _ := studio.latestStart(t, lead, before)
	f.idle(t, lead, "the resumed lead")
	requireResumed(t, studio, resumed, "sign-in-session-"+first)

	// The runner is replaced by a newer build on the same state folder, and the resume still finds
	// the conversation (rule 61).
	f.stop(t, lead)
	studio.run.stop(t)
	studio.opts.Version = "0.0.1-linktest"
	studio.run = startRunner(t, studio.opts)
	waitForClient(t, f.page, studio.id, webv1.RunnerState_RUNNER_STATE_ONLINE)
	before = studio.startCount()
	f.resume(t, lead)
	updated, _ := studio.latestStart(t, lead, before)
	f.idle(t, lead, "the lead resumed after the update")
	requireResumed(t, studio, updated, "sign-in-session-"+first)

	// A description runs in a folder of its own and removes it (rule 27).
	studio.rescan(t)
	studio.waitChoice(t, true)
	waitFor(t, signInWait, "the description's folder to go", func() bool {
		return slices.Equal(studio.homes(t), []string{lead})
	})
	if ownerClaudeDigest(t, studio.home) != owner {
		t.Fatal("The owner's .claude folder changed.")
	}
}

// requireResumed fails unless the stand-in of a start reopened the session and received no
// session/new.
func requireResumed(t *testing.T, m *signInMachine, startID, session string) {
	t.Helper()
	frames := m.journal(t, startID)
	if sprintSixIndex(frames, "session/new") >= 0 {
		t.Fatal("The resumed start opened a new session instead of its saved conversation.")
	}
	opened := slices.ContainsFunc(frames, func(frame sprintSixFrame) bool {
		return (frame.Method == "session/resume" || frame.Method == "session/load") && frame.params(t).SessionID == session
	})
	if !opened {
		t.Fatal("The resumed start did not reopen the agent's conversation.")
	}
	if seen := m.seen(t, startID); !seen.Accepted {
		t.Fatal("The resumed start did not receive the server's token.")
	}
}

// G3. A refused sign-in is named and repaired. The scripted harness refuses the token: the start
// fails as signed out, its thread names the sign-in, and the sign-in shows "Refused" for that
// machine. After "Replace token", "Resume" starts the lead with the new token. A second lead that
// was working during the replacement finishes its turn with the old token; its next turn reaches
// the scripted harness with the new token, on the same conversation, and its thread holds the note
// of rule 21. An idle third lead takes the new token before its next message.
func TestSignInRefusedAndRepaired(t *testing.T) {
	t.Parallel()
	for name, local := range map[string]bool{"PostgreSQL": false, "SQLite": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			requirePostgres(t)
			checkSignInRefusedAndRepaired(t, startSignInFixture(t, local))
		})
	}
}

func checkSignInRefusedAndRepaired(t *testing.T, f *signInFixture) {
	studio := f.addMachine(t, "Studio", false)
	f.setAccepted(t, signInTokenA)
	personal := f.addSignIn(t, "Personal", signInTokenA)
	studio.rescan(t)
	studio.waitChoice(t, true)

	// The second lead's first turn waits for the check, so that it works while the token changes.
	f.plan = func(_ *signInMachine, _ string, start *linkv1.StartAgent) [][]sprintSevenAction {
		if openingGoal(start) == "working lead goal" && start.GetResumeSessionId() == "" {
			return [][]sprintSevenAction{{sevenMark("turn-began"), sevenWait("turn-may-end"), sevenText("the working lead's turn ended")}}
		}
		return nil
	}
	refusedLead := studio.createLead(t, studio.addRepository(t), "refused lead goal", nil)
	f.idle(t, refusedLead, "the first lead's first turn")
	working := studio.createLead(t, studio.addRepository(t), "working lead goal", nil)
	workingStart, _ := studio.latestStart(t, working, 0)
	studio.waitMarker(t, workingStart, "turn-began")
	workingSince := f.log.wait(t, signInWait, "the working lead's first turn", working, lifecycleWorking).GetStartedAt()
	f.mu.Lock()
	f.plan = nil
	f.mu.Unlock()
	idleLead := studio.createLead(t, studio.addRepository(t), "idle lead goal", nil)
	idleStart, _ := studio.latestStart(t, idleLead, 0)
	f.idle(t, idleLead, "the third lead's first turn")
	idleSince := f.log.latest(idleLead).GetStartedAt()

	// The vendor refuses the old token from now on. The first lead's resume fails as signed out.
	f.stop(t, refusedLead)
	f.setAccepted(t, signInTokenB)
	studio.writeDescription(t)
	f.resume(t, refusedLead)
	f.log.wait(t, signInWait, "the resumed lead to fail as signed out", refusedLead, func(agent *webv1.Agent) bool {
		return agent.GetState() == webv1.AgentState_AGENT_STATE_FAILED &&
			agent.GetFailure().GetReason() == webv1.AgentFailureReason_AGENT_FAILURE_REASON_SIGNED_OUT
	})
	note := f.waitNote(t, refusedLead, "the note of the refused start", webv1.ThreadNoteKind_THREAD_NOTE_KIND_AGENT_FAILED)
	waitFor(t, signInWait, "the note of the refused start to name the sign-in", func() bool {
		note = f.waitNote(t, refusedLead, "the note of the refused start", webv1.ThreadNoteKind_THREAD_NOTE_KIND_AGENT_FAILED)
		return note.GetSubject() == "Personal"
	})
	f.waitState(t, personal, studio.id, refused)
	// The machine's own check with the old token is stored before the owner replaces it, which is
	// the usual order for a person (issue 2577).
	studio.waitChoice(t, false)

	// "Replace token".
	before := studio.startCount()
	if _, err := f.signIns.ReplaceSignInSecret(t.Context(), keyed(&webv1.ReplaceSignInSecretRequest{
		SignInId: personal, Secret: &webv1.ReplaceSignInSecretRequest_ClaudeToken{ClaudeToken: signInTokenB}})); err != nil {
		t.Fatalf("ReplaceSignInSecret failed (%s).", connect.CodeOf(err))
	}

	// The idle lead takes the new token at once, before its next message.
	idleRenewed, _ := studio.latestStart(t, idleLead, before)
	if idleRenewed == idleStart {
		t.Fatal("The idle lead was not started again with the new token.")
	}
	f.waitNote(t, idleLead, "the renewal note of the idle lead", webv1.ThreadNoteKind_THREAD_NOTE_KIND_SIGN_IN_RENEWED)
	if seen := studio.seen(t, idleRenewed); seen.TokenSHA256 != signInDigest(signInTokenB) || !seen.Accepted {
		t.Fatal("The idle lead's new start did not receive the new token.")
	}
	f.idleAgain(t, idleLead, "the renewed idle lead", idleSince)
	f.send(t, idleLead, "message after the renewal")
	waitFor(t, signInWait, "the renewed idle lead's answer", func() bool {
		return hasText(f.thread(t, idleLead), "answer: message after the renewal")
	})
	requireResumed(t, studio, idleRenewed, "sign-in-session-"+idleStart)

	// The working lead finishes its turn with the old token, and is then started again.
	if latest, _ := studio.latestStart(t, working, 0); latest != workingStart {
		t.Fatal("The working lead was started again during its turn.")
	}
	studio.release(t, workingStart, "turn-may-end")
	waitFor(t, signInWait, "the working lead's turn to end", func() bool {
		return hasText(f.thread(t, working), "the working lead's turn ended")
	})
	workingRenewed, _ := studio.latestStart(t, working, before)
	f.waitNote(t, working, "the renewal note of the working lead", webv1.ThreadNoteKind_THREAD_NOTE_KIND_SIGN_IN_RENEWED)
	f.idleAgain(t, working, "the renewed working lead", workingSince)
	f.send(t, working, "next turn of the working lead")
	waitFor(t, signInWait, "the working lead's next answer", func() bool {
		return hasText(f.thread(t, working), "answer: next turn of the working lead")
	})
	requireResumed(t, studio, workingRenewed, "sign-in-session-"+workingStart)
	if seen := studio.seen(t, workingRenewed); seen.TokenSHA256 != signInDigest(signInTokenB) {
		t.Fatal("The working lead's next turn did not run with the new token.")
	}
	renewed := f.waitNote(t, working, "the renewal note", webv1.ThreadNoteKind_THREAD_NOTE_KIND_SIGN_IN_RENEWED)
	if renewed.GetSubject() != "Personal" {
		t.Fatalf("The renewal note names %q, want the sign-in's name.", renewed.GetSubject())
	}

	// "Resume" of the refused lead now starts it with the new token.
	before = studio.startCount()
	f.resume(t, refusedLead)
	repaired, _ := studio.latestStart(t, refusedLead, before)
	f.idle(t, refusedLead, "the repaired lead")
	if seen := studio.seen(t, repaired); seen.TokenSHA256 != signInDigest(signInTokenB) || !seen.Accepted {
		t.Fatal("The repaired lead did not start with the new token.")
	}
	f.waitState(t, personal, studio.id, works)
	if f.db != nil {
		f.requireNoSecret(t, signInTokenB, []*signInMachine{studio}, refusedLead, working, idleLead)
	}
}

// A new token of a sign-in that is not the preferred one of the machine is checked there, and the
// idle agent of that sign-in starts again when the check is answered (issue 2577).
func TestSignInRenewalOfAnotherAccount(t *testing.T) {
	t.Parallel()
	f := newSignInFixture(t)
	studio := f.addMachine(t, "Studio", false)
	f.setAccepted(t, signInTokenA, signInOwnerToken)
	preferred := f.addSignIn(t, "Preferred", signInTokenA)
	other := f.addSignIn(t, "Other", signInOwnerToken)
	studio.rescan(t)
	studio.waitChoiceWithSignIn(t, true, preferred)
	f.check(t, other)
	f.waitState(t, other, studio.id, works)
	lead := studio.createLead(t, studio.addRepository(t), "other account goal", &other)
	first, _ := studio.latestStart(t, lead, 0)
	f.idle(t, lead, "the lead's first turn")
	since := f.log.latest(lead).GetStartedAt()

	f.setAccepted(t, signInTokenA, signInTokenB)
	studio.writeDescription(t)
	f.check(t, other)
	f.waitState(t, other, studio.id, refused)
	before := studio.startCount()
	if _, err := f.signIns.ReplaceSignInSecret(t.Context(), keyed(&webv1.ReplaceSignInSecretRequest{
		SignInId: other, Secret: &webv1.ReplaceSignInSecretRequest_ClaudeToken{ClaudeToken: signInTokenB}})); err != nil {
		t.Fatalf("ReplaceSignInSecret failed (%s).", connect.CodeOf(err))
	}
	renewed, start := studio.latestStart(t, lead, before)
	if start.GetSignInId() != other {
		t.Fatal("The renewed lead started with another account.")
	}
	note := f.waitNote(t, lead, "the renewal note", webv1.ThreadNoteKind_THREAD_NOTE_KIND_SIGN_IN_RENEWED)
	if note.GetSubject() != "Other" {
		t.Fatalf("The renewal note names %q, want the sign-in's name.", note.GetSubject())
	}
	f.idleAgain(t, lead, "the renewed lead", since)
	requireResumed(t, studio, renewed, "sign-in-session-"+first)
	if seen := studio.seen(t, renewed); seen.TokenSHA256 != signInDigest(signInTokenB) {
		t.Fatal("The renewed lead did not receive the new token.")
	}
}

// G4. The owner manages the sign-ins. With two sign-ins, the first turned off, a new worker gets
// the second. With the first turned on and above the usage threshold, a worker gets the second. A
// model for new agents reaches a start that names none. New project starts a lead with the chosen
// sign-in. The agents of a sign-in are known for the removal dialog; after the removal they are
// stopped, and a resume uses the preferred sign-in.
func TestSignInOwnerManagesSignIns(t *testing.T) {
	t.Parallel()
	f := newSignInFixture(t)
	studio := f.addMachine(t, "Studio", true)
	f.setAccepted(t, signInTokenA, signInTokenB)
	studio.writeDescription(t)
	first := f.addSignIn(t, "First", signInTokenA)
	second := f.addSignIn(t, "Second", signInTokenB)
	f.update(t, &webv1.UpdateSignInRequest{SignInId: first, Enabled: new(false)})
	f.update(t, &webv1.UpdateSignInRequest{SignInId: second, DefaultModelId: new(signInModel)})
	if f.signIn(t, second).GetDefaultModelId() != signInModel {
		t.Fatal("The second account did not retain the selected model.")
	}
	f.prefer(t, second, studio.id, true)
	studio.waitChoiceWithSignIn(t, true, second)

	f.plan = func(_ *signInMachine, _ string, start *linkv1.StartAgent) [][]sprintSevenAction {
		if openingGoal(start) != "manage goal" || start.GetResumeSessionId() != "" {
			return nil
		}
		return [][]sprintSevenAction{{
			sevenCall(sprintSevenCall{Tool: "start_worker", Result: "off", Arguments: modelPolicyWorkerArguments("builder", "task while first is off")}),
			sevenWait("first-on"),
			sevenCall(sprintSevenCall{Tool: "start_worker", Result: "limited", Arguments: modelPolicyWorkerArguments("builder", "task while first is limited")}),
			sevenText("the lead started its workers"),
		}}
	}
	lead := studio.createLead(t, studio.addRepository(t), "manage goal", nil)
	leadStart, start := studio.latestStart(t, lead, 0)
	if start.GetSignInId() != second {
		t.Fatal("The lead did not get the preferred sign-in while the first is turned off.")
	}
	if start.GetModelId() != signInModel {
		t.Fatalf("The lead's start names the model %q, want the sign-in's model for new agents.", start.GetModelId())
	}

	// The first sign-in is turned off: the worker gets the second.
	studio.requireCall(t, leadStart, "off")
	worker := f.workerWithTask(t, lead, "task while first is off")
	if _, start := studio.latestStart(t, worker, 0); start.GetSignInId() != second {
		t.Fatal("A worker got a sign-in that is turned off.")
	}

	// The first sign-in is turned on and above the usage threshold. The worker gets the second.
	f.update(t, &webv1.UpdateSignInRequest{SignInId: first, Enabled: new(true)})
	studio.setUsage(t, 95, 10)
	f.check(t, first)
	f.waitAccount(t, first, "the first sign-in above the threshold", 9500, 1000)
	studio.release(t, leadStart, "first-on")
	studio.requireCall(t, leadStart, "limited")
	limited := f.workerWithTask(t, lead, "task while first is limited")
	if _, start := studio.latestStart(t, limited, 0); start.GetSignInId() != second {
		t.Fatal("A worker got a sign-in above the usage threshold.")
	}

	// New project names the first sign-in.
	studio.setUsage(t, 10, 5)
	f.check(t, first)
	f.waitAccount(t, first, "the first sign-in below the threshold", 1000, 500)
	// Both sign-ins read the machine's one usage figure, so the second may have stored the high one.
	f.check(t, second)
	f.waitAccount(t, second, "the second sign-in below the threshold", 1000, 500)
	named := studio.createLead(t, studio.addRepository(t), "named goal", &first)
	if _, start := studio.latestStart(t, named, 0); start.GetSignInId() != first {
		t.Fatal("New project did not start the lead with the chosen sign-in.")
	}
	f.idle(t, named, "the named lead")

	// The removal dialog and "Used by 2 agents" list the agents of the sign-in from their records
	// (agentsOf in src/client/ui/src/signins.tsx). The check goes on after a failure here, so that
	// the removal itself is checked too.
	if agent := f.log.latest(named); agent.GetSignInId() != first {
		t.Errorf("The record of the lead names the sign-in %q, want %q, so the removal dialog cannot list it.", agent.GetSignInId(), first)
	}
	if _, err := f.signIns.RemoveSignIn(t.Context(), keyed(&webv1.RemoveSignInRequest{SignInId: first})); err != nil {
		t.Fatalf("RemoveSignIn failed (%s).", connect.CodeOf(err))
	}
	f.waitStopped(t, named, "the agent of the removed sign-in to stop")
	if !slices.ContainsFunc(f.thread(t, named), func(item *webv1.ThreadItem) bool {
		return item.GetNote().GetKind() == webv1.ThreadNoteKind_THREAD_NOTE_KIND_SIGN_IN_REMOVED
	}) {
		t.Error("The stopped lead's thread does not record that its sign-in was removed.")
	}
	if f.signIn(t, first) != nil {
		t.Fatal("The removed sign-in is still listed.")
	}
	before := studio.startCount()
	f.resume(t, named)
	if _, start := studio.latestStart(t, named, before); start.GetSignInId() != second {
		t.Fatal("The resume did not use the preferred sign-in after the removal.")
	}
	f.idle(t, named, "the resumed lead")
}

// G5. Usage counts a sign-in once. Two machines report readings for one sign-in. Usage shows one
// row for the sign-in, with the newer reading of each window.
func TestSignInUsageCountedOnce(t *testing.T) {
	t.Parallel()
	f := newSignInFixture(t)
	studio := f.addMachine(t, "Studio", true)
	laptop := f.addMachine(t, "Laptop", true)
	f.setAccepted(t, signInTokenA)
	studio.writeDescription(t)
	laptop.writeDescription(t)
	shared := f.addSignIn(t, "Shared", signInTokenA)
	studio.waitChoiceWithSignIn(t, true, shared)
	laptop.waitChoiceWithSignIn(t, true, shared)

	studio.setUsage(t, 30, 10)
	studio.rescan(t)
	f.waitAccount(t, shared, "the reading of the first machine", 3000, 1000)
	laptop.setUsage(t, 60, 20)
	laptop.rescan(t)
	f.waitAccount(t, shared, "the newer reading of the second machine", 6000, 2000)
	studio.setUsage(t, 40, 25)
	studio.rescan(t)
	f.waitAccount(t, shared, "the newest reading of the first machine", 4000, 2500)
}
