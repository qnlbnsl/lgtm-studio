package agents

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"google.golang.org/protobuf/proto"

	"github.com/qnlbnsl/lgtm-studio/src/contracts/agentreports"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// usageCompanionThatRuns adds a companion that runs script instead of answering.
func usageCompanionThatRuns(t *testing.T, launch *adapterLaunch, script string) {
	t.Helper()
	path := filepath.Join(claimTestRoot(t), adapterCompanionName)
	content := []byte("#!/bin/sh\n" + script + "\n")
	if err := os.WriteFile(path, content, 0o500); err != nil {
		t.Fatal(err)
	}
	launch.Members[path] = sha256.Sum256(content)
}

// A harness that did not start or that died says nothing about the account, so the start is not refused
// as an account problem. An answer without an identity still is one. The description of a harness
// succeeds in every case.
func TestAccountCheckNamesAHarnessThatDied(t *testing.T) {
	t.Parallel()
	build := buildACPFixture(t)
	died := linkv1.AgentReportReason_AGENT_REPORT_REASON_ACCOUNT_CHECK_DIED
	refusal := `printf '%s\n' '{"type":"control_response","response":{"subtype":"error","request_id":"lgtm-usage-1","error":"unsupported"}}'
while read -r line; do :; done`
	for _, tc := range []struct {
		name, script string
		noStart      error
		reason       linkv1.AgentReportReason
		reads        int
	}{
		{name: "died at once", script: "exit 1", reason: died, reads: 2},
		{name: "died after a line of its own", script: "read -r line; echo '{}'; exit 1", reason: died, reads: 2},
		{name: "did not start", noStart: fmt.Errorf("%w: the helper exited before preparing the launch", errGuardStart), reason: died, reads: 2},
		{name: "did not answer in time", noStart: context.DeadlineExceeded, reason: linkv1.AgentReportReason_AGENT_REPORT_REASON_START_TIMED_OUT, reads: 2},
		{name: "answered without an identity", script: refusal, reason: reasonOther, reads: 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			root := claimTestRoot(t)
			launch := adapterLaunch{Program: build.agent, Args: []string{"unused"}, Members: map[string][32]byte{build.agent: build.digest}}
			usageCompanionThatRuns(t, &launch, tc.script)
			reads := 0
			start := func(ctx context.Context, spec guardSpec) (*guardProcess, error) {
				reads++
				if tc.noStart != nil {
					return nil, tc.noStart
				}
				return startGuard(ctx, spec)
			}
			r := &Runner{opts: Options{StateDir: root, HelperExecutable: build.helper, Env: []string{"HOME=" + root}, Filter: fixtureFilter(), StartGuard: start,
				Launch: func(context.Context, string, *linkv1.StartAgent) (adapterLaunch, error) { return launch, nil }}}
			l := &lead{id: "died-start"}
			got := r.checkStartAccount(t.Context(), l, &linkv1.StartAgent{Harness: "claude", AccountId: proto.String("bound-account")})
			if got != tc.reason || reads != tc.reads {
				t.Errorf("the check gave %v after %d reads, want %v after %d", got, reads, tc.reason, tc.reads)
			}
			if (l.preparationRefusal != "") != (tc.reason == reasonOther) {
				t.Errorf("the check said %q about the account", l.preparationRefusal)
			}
			d := describer{harness: claudeHarness, stateDir: root, helper: build.helper, env: r.opts.Env, filter: r.opts.Filter, start: start}
			if account, err := d.readAccount(t.Context(), launch, true); err != nil || account.known {
				t.Errorf("the description got %v, %v from the read, want no reading", account, err)
			}
		})
	}
}

// An answer that the harness is signed out stands when the second read ends without an answer.
func TestSignedOutAnswerOutlivesADeadHarness(t *testing.T) {
	t.Parallel()
	build := buildACPFixture(t)
	for _, tc := range []struct{ harness, answer string }{
		{claudeHarness, `{"type":"control_response","response":{"subtype":"success","request_id":"lgtm-usage-1","response":{"account":{}}}}`},
		{codexHarness, `{"id":1,"result":{}}` + "' '" + `{"id":2,"result":{"account":null}}`},
	} {
		t.Run(tc.harness, func(t *testing.T) {
			t.Parallel()
			root := claimTestRoot(t)
			once := filepath.Join(claimTestRoot(t), "answered")
			launch := adapterLaunch{Program: build.agent, Args: []string{"unused"}, Members: map[string][32]byte{build.agent: build.digest}}
			usageCompanionThatRuns(t, &launch, "test ! -e '"+once+"' || exit 1\n: > '"+once+"'\nprintf '%s\\n' '"+tc.answer+"'\nwhile read -r line; do :; done")
			if tc.harness == codexHarness {
				for path := range launch.Members {
					if path != build.agent {
						launch.CodexOverride = path
					}
				}
			}
			reads := 0
			r := &Runner{opts: Options{StateDir: root, HelperExecutable: build.helper, Env: []string{"HOME=" + root}, Filter: fixtureFilter(),
				StartGuard: func(ctx context.Context, spec guardSpec) (*guardProcess, error) {
					reads++
					return startGuard(ctx, spec)
				},
				Launch: func(context.Context, string, *linkv1.StartAgent) (adapterLaunch, error) { return launch, nil }}}
			l := &lead{id: "signed-out-start"}
			got := r.checkStartAccount(t.Context(), l, &linkv1.StartAgent{Harness: tc.harness, AccountId: proto.String("bound-account")})
			if got != reasonOther || l.preparationRefusal != agentreports.IdentityUnreadable || reads != 2 {
				t.Errorf("the check gave %v %q after %d reads", got, l.preparationRefusal, reads)
			}
		})
	}
}

// The renewal of an expired profile opens a session first. A harness that dies there is named as well,
// while an ordinary start keeps its own reason.
func TestRenewalNamesAHarnessThatDied(t *testing.T) {
	t.Parallel()
	build := buildACPFixture(t)
	root := claimTestRoot(t)
	r := &Runner{opts: Options{StateDir: root, HelperExecutable: build.helper, Env: []string{"HOME=" + root}, Filter: fixtureFilter(),
		SignIns: claudeRenewalFixture(t, expiredFixture, 7), SignInStore: &signInStoreDouble{stored: true}}}
	request := signInStartRequest(claudeHarness, proto.String(signInTestID))
	l := &lead{id: signInTestStart, agent: signInTestAgent, preparing: true}
	if _, err := r.leadSignIn(t.Context(), l, request); err != nil {
		t.Fatal(err)
	}
	status := func(state string) acpScript {
		return acpScript{}.expect("initialize", nil).frame(acpFields{"method": "auth/status_update", "params": acpFields{"state": state}})
	}
	for name, tc := range map[string]struct {
		script acpScript
		reason linkv1.AgentReportReason
	}{
		"died":            {acpScript{}.closeOutput(), linkv1.AgentReportReason_AGENT_REPORT_REASON_ACCOUNT_CHECK_DIED},
		"died, signed in": {status("authenticated").closeOutput(), linkv1.AgentReportReason_AGENT_REPORT_REASON_ACCOUNT_CHECK_DIED},
		// What the harness said about its sign-in wins over its closed output.
		"signed out": {status("unauthenticated").closeOutput(), linkv1.AgentReportReason_AGENT_REPORT_REASON_SIGNED_OUT},
	} {
		launch := build.launch(t, root, strings.ReplaceAll(name, " ", "-")+".json", "fixture", tc.script)
		r.opts.Launch = func(context.Context, string, *linkv1.StartAgent) (adapterLaunch, error) { return launch, nil }
		if got := r.checkStartAccount(t.Context(), l, request); got != tc.reason {
			t.Errorf("%s: the check gave %v, want %v", name, got, tc.reason)
		}
	}
	if reason := startupReason(fmt.Errorf("%w: %w", errHarnessDied, acpSetupFailed)); reason != reasonOther {
		t.Errorf("an ordinary start is reported as %v", reason)
	}
}
