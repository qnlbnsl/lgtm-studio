package linktest

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"connectrpc.com/connect"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// G6 drives a rejected push from the website through the real server, runner and Git.
// The paired runner and its stand-in agent can take more than 20 seconds to start under load.
func TestFinalGapsG6GitMachineBrowser(t *testing.T) {
	t.Parallel()
	f := newRestAFixture(t, true)
	lead, project, path := f.lead(t, "Publish to the configured remote.")
	remote := filepath.Join(t.TempDir(), "upstream.git")
	sprintSevenGit(t, f.checkout, "clone", "--bare", f.checkout, remote)
	sprintSevenGit(t, path, "remote", "add", "g6", remote)
	sprintSevenGit(t, path, "push", "g6", "HEAD:refs/heads/delivery")
	sprintSevenGit(t, path, "branch", "--set-upstream-to=g6/delivery")
	ref := restAAgent(lead)
	operate := func(op webv1.GitRemoteOperation) *connect.Request[webv1.OperateGitRemoteRequest] {
		t.Helper()
		status := f.status(t, ref)
		return s1RepoKeyed(&webv1.OperateGitRemoteRequest{
			Checkout: ref, Operation: op, ExpectedHead: status.GetHead(),
			ExpectedBranch: status.GetBranch(), Upstream: status.GetUpstream(),
		})
	}
	call := func(req *connect.Request[webv1.OperateGitRemoteRequest]) *webv1.OperateGitRemoteResponse {
		t.Helper()
		fresh := connect.NewRequest(req.Msg)
		fresh.Header().Set("Lgtm-Request-Key", req.Header().Get("Lgtm-Request-Key"))
		reply, err := f.git.OperateGitRemote(t.Context(), fresh)
		if err != nil {
			t.Fatal(err)
		}
		return reply.Msg
	}

	head := botCommit(t, path, "delivery.txt", "Add the delivery.")
	push := operate(webv1.GitRemoteOperation_GIT_REMOTE_OPERATION_PUSH)
	var published *webv1.OperateGitRemoteResponse
	waitFor(t, sprintSixWait, "the machine's Git push to settle", func() bool {
		published = call(push)
		return published.GetState() != webv1.GitRemoteState_GIT_REMOTE_STATE_PENDING
	})
	if published.GetState() != webv1.GitRemoteState_GIT_REMOTE_STATE_SUCCEEDED ||
		published.GetHead() != head || sprintSevenGit(t, remote, "rev-parse", "refs/heads/delivery") != head {
		t.Fatalf("The machine did not publish the selected head: %v.", published)
	}

	botCommit(t, path, "follow-up.txt", "Follow up on the delivery.")
	// The runner keeps the machine's global Git settings, so the remote's receive-pack reads them too.
	// A global hooks folder there would skip this remote's hook, so the remote names its own folder.
	sprintSevenGit(t, remote, "config", "core.hooksPath", filepath.Join(remote, "hooks"))
	if err := os.WriteFile(filepath.Join(remote, "hooks", "pre-receive"),
		[]byte("#!/bin/sh\nprintf '%s\\n' 'Release check refused this branch.' >&2\nexit 1\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	runPairedBrowser(t, f.server.URL, "G6 configured remote Git failure", gitMachineBrowserScript, "LGTM_G6_PROJECT="+project)
	if got := sprintSevenGit(t, remote, "rev-parse", "refs/heads/delivery"); got != head {
		t.Fatalf("The rejected push changed the remote from %s to %s.", head, got)
	}
	sprintSevenGit(t, path, "remote", "set-url", "g6", filepath.Join(t.TempDir(), "missing.git"))
	fetch := operate(webv1.GitRemoteOperation_GIT_REMOTE_OPERATION_FETCH)
	failed := call(fetch)
	if failed.GetState() != webv1.GitRemoteState_GIT_REMOTE_STATE_FAILED ||
		!strings.Contains(failed.GetFailure(), "does not appear to be a git repository") {
		t.Fatalf("The failed fetch did not report Git's diagnostic: %v.", failed)
	}
	if replay := call(fetch); replay.GetOperationId() != failed.GetOperationId() || replay.GetFailure() != failed.GetFailure() {
		t.Fatalf("The fetch replay lost Git's diagnostic: %v.", replay)
	}
}

const gitMachineBrowserScript = `
import { chromium, expect } from '@playwright/test';
import bridge from './src/client/ui/e2e/real-server/bridge.ts';
import { signIn } from './src/client/ui/e2e/real-server/support.ts';

const closeBridge = await bridge();
let browser;
try {
  browser = await chromium.launch();
  const page = await browser.newPage({ baseURL: process.env.LGTM_POOL_URL });
  const route = '/p/' + process.env.LGTM_G6_PROJECT + '/git';
  await signIn(page, route);
  await page.goto('/#' + route);
  const push = page.getByRole('button', { name: 'Push', exact: true });
  await expect(push).toBeEnabled();
  await push.click();
  await expect(page.getByRole('alert').filter({ hasText: 'Release check refused this branch.' })).toBeVisible();
} finally {
  await browser?.close();
  await closeBridge();
}
`
