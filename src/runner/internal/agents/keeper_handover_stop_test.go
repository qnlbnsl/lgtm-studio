package agents

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	keeperv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/keeper/v1"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/sandbox"
)

// The tests of issue 2533. A stop reaches the keeper that runs the agent whatever the state of the
// handover, and the preparation of the next keeper ends with it.

func handoverStop(agent, start string, mayRefuse bool) *linkv1.Command {
	return &linkv1.Command{Id: "stop", Action: &linkv1.Command_StopAgent{StopAgent: &linkv1.StopAgent{
		AgentId: agent, StartId: start, MayRefuse: mayRefuse,
	}}}
}

// The older keeper waits for an empty editor before it hands the agent over. An unsent draft holds that
// wait without an end, so the stop must not wait for it.
func TestStopReachesAKeeperWhoseHandoverWaitsForADraft(t *testing.T) {
	t.Parallel()
	const agent, start = "agent-kept", "start-kept"
	always := func() bool { return true }
	waiting := func(t *testing.T) (*Runner, *keeperLink) {
		r, link := keptRunner(t, agent, start)
		link.handover = make(chan struct{})
		return r, link
	}

	t.Run("a stop", func(t *testing.T) {
		t.Parallel()
		r, link := waiting(t)
		run, ok := r.admitKept(handoverStop(agent, start, false), always)
		if !ok {
			t.Fatal("the stop took the path of a start without a keeper")
		}
		if ids := pushedCommands(link); len(ids) != 1 || ids[0] != "stop" {
			t.Fatalf("the keeper got %v, want the stop while its handover waits", ids)
		}
		if reason := r.leads[start].endReason; reason != reasonStopped {
			t.Errorf("the agent ends with %v, want stopped", reason)
		}
		// A session that the keeper handed over before it read the stop is not resumed.
		if !r.handoverStopped(r.leads[start]) {
			t.Error("a late handover would start another keeper")
		}
		link.settle(&keeperv1.CommandDone{CommandId: "stop", Outcome: actionFailed})
		if outcome, err := run(t.Context()); outcome != actionFailed || err != nil {
			t.Errorf("the stop was answered %v (%v), want the answer of the keeper", outcome, err)
		}
	})

	t.Run("a stop that the keeper may refuse", func(t *testing.T) {
		t.Parallel()
		r, link := waiting(t)
		run, ok := r.admitKept(handoverStop(agent, start, true), always)
		if !ok {
			t.Fatal("the stop took the path of a start without a keeper")
		}
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		if outcome, err := run(ctx); outcome != actionFailed || err != nil {
			t.Errorf("the stop was answered %v (%v), want failed at once, so that the server asks again", outcome, err)
		}
		if len(pushedCommands(link)) != 0 || r.leads[start].endReason != 0 {
			t.Error("the older keeper would end the agent without the choice to refuse")
		}
	})

	t.Run("an expired stop", func(t *testing.T) {
		t.Parallel()
		r, link := waiting(t)
		run, _ := r.admitKept(handoverStop(agent, start, false), func() bool { return false })
		if outcome, err := run(t.Context()); outcome != actionExpired || err != nil {
			t.Errorf("the stop was answered %v (%v), want expired", outcome, err)
		}
		if len(pushedCommands(link)) != 0 || r.leads[start].endReason != 0 {
			t.Error("the expired stop ended the agent")
		}
	})

	t.Run("a held end that turns out to be a session", func(t *testing.T) {
		t.Parallel()
		r, link := waiting(t)
		link.heldEnd = true
		if _, ok := r.admitKept(handoverStop(agent, start, false), always); !ok {
			t.Fatal("the stop took the path of a start without a keeper")
		}
		l := r.leads[start]
		if l.endReason != 0 {
			t.Fatal("the stop replaced the reason that the held end may carry")
		}
		r.handedOver(l, link, &keeperv1.HandedOver{SessionId: "session-kept"})
		if !r.handoverStopped(l) || l.endReason != reasonStopped {
			t.Errorf("the session is resumed after the stop, with the reason %v", l.endReason)
		}
	})

	t.Run("a keeper that resumes", func(t *testing.T) {
		t.Parallel()
		r, link := waiting(t)
		link.resuming = true
		if _, ok := r.admitKept(handoverStop(agent, start, false), always); !ok {
			t.Fatal("the stop took the path of a start without a keeper")
		}
		if ids := pushedCommands(link); len(ids) != 1 {
			t.Errorf("the resuming keeper got %v, want the stop", ids)
		}
	})
}

// blockedDownloads holds every request of the tool installer until its context ends.
type blockedDownloads struct{ asked chan struct{} }

func (b blockedDownloads) RoundTrip(request *http.Request) (*http.Response, error) {
	select {
	case b.asked <- struct{}{}:
	default:
	}
	<-request.Context().Done()
	return nil, request.Context().Err()
}

// blockToolDownloads makes the installer of a start wait. Its caller is a serial test, because the installer
// uses the default client of the process.
func blockToolDownloads(t *testing.T) <-chan struct{} {
	t.Helper()
	previous := http.DefaultClient.Transport
	t.Cleanup(func() { http.DefaultClient.Transport = previous })
	blocked := blockedDownloads{asked: make(chan struct{}, 1)}
	http.DefaultClient.Transport = blocked
	return blocked.asked
}

// needTool makes the checkout require a tool that no machine has.
func needTool(t *testing.T, r *Runner, folder string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(folder, ".nvmrc"), []byte("999.0.0"), 0o600); err != nil {
		t.Fatal(err)
	}
	r.opts.Isolation = NewIsolation(t.Context(), IsolationOptions{StateFolder: r.opts.StateDir, Home: t.TempDir(), SearchPath: "/usr/bin:/bin"})
	r.opts.Isolation.record(sandbox.Result{Kind: sandbox.KindNone, State: sandbox.StateMissing})
}

// A stop during the installation of a development tool ends the installation and starts no keeper.
func TestStopEndsTheToolInstallationOfAHandover(t *testing.T) {
	// Serial. This case replaces the transport of the default client.
	asked := blockToolDownloads(t)
	r, _ := newSignInRunner(t, &signInFetcherDouble{})
	r.opts.Keepers, r.opts.HelperExecutable = true, "no-runner"
	l := handoverLead(t, r, filesStart(claudeHarness, nil))
	needTool(t, r, l.checkout.Path)
	session := "session-moving"
	link := &keeperLink{handed: &session, handover: make(chan struct{})}
	l.keeper = link
	r.mu.Lock()
	r.leads[l.id] = l
	r.mu.Unlock()
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		r.resumeHandover(l, link)
	}()
	select {
	case <-asked:
	case <-ended:
		t.Fatal("the handover ended before it installed the tool")
	case <-time.After(30 * time.Second):
		t.Fatal("the handover did not install the tool")
	}
	run, err := r.Admit(handoverStop(l.agent, l.id, false), func() bool { return true })
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-ended:
	case <-time.After(10 * time.Second):
		t.Fatal("the stop waited for the installer")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	if outcome, err := run(ctx); err != nil || outcome != actionDone {
		t.Errorf("the stop was answered with %v (%v), want done", outcome, err)
	}
	if l.keeper != link || l.endReason != reasonStopped {
		t.Errorf("the stopped handover started a keeper or ended with %v", l.endReason)
	}
}
