package linktest

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"connectrpc.com/connect"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// Forward the native session streams without recording the file or the token.
func (r *relay) ListSessionBackupTargets(ctx context.Context, req *connect.Request[linkv1.ListSessionBackupTargetsRequest]) (*connect.Response[linkv1.ListSessionBackupTargetsResponse], error) {
	f := connect.NewRequest(req.Msg)
	f.Header().Set(sprintSevenTokenHeader, req.Header().Get(sprintSevenTokenHeader))
	return r.upstream.ListSessionBackupTargets(ctx, f)
}

func (r *relay) PutSessionBackup(ctx context.Context, down *connect.ClientStream[linkv1.PutSessionBackupRequest]) (*connect.Response[linkv1.PutSessionBackupResponse], error) {
	up := r.upstream.PutSessionBackup(ctx)
	up.RequestHeader().Set(sprintSevenTokenHeader, down.RequestHeader().Get(sprintSevenTokenHeader))
	for down.Receive() {
		if err := up.Send(down.Msg()); err != nil {
			break
		}
	}
	reply, err := up.CloseAndReceive()
	if down.Err() != nil {
		return nil, down.Err()
	}
	return reply, err
}

func (r *relay) GetSessionBackup(ctx context.Context, req *connect.Request[linkv1.GetSessionBackupRequest], down *connect.ServerStream[linkv1.GetSessionBackupResponse]) error {
	f := connect.NewRequest(req.Msg)
	f.Header().Set(sprintSevenTokenHeader, req.Header().Get(sprintSevenTokenHeader))
	up, err := r.upstream.GetSessionBackup(ctx, f)
	if err != nil {
		return err
	}
	defer up.Close()
	for up.Receive() {
		if err := down.Send(up.Msg()); err != nil {
			return err
		}
	}
	return up.Err()
}

func TestNativeRecoveryAfterDisconnect(t *testing.T) {
	t.Parallel()
	f := newSignInFixture(t)
	src, dst := f.addMachine(t, "Travel", false), f.addMachine(t, "Desk", false)
	f.setAccepted(t, signInTokenA)
	for _, m := range []*signInMachine{src, dst} {
		m.mu.Lock()
		m.native = true
		m.mu.Unlock()
		m.writeDescription(t)
	}
	account := f.addSignIn(t, "Personal", signInTokenA)
	for _, m := range []*signInMachine{src, dst} {
		f.waitState(t, account, m.id, works)
		m.waitChoiceWithSignIn(t, true, account)
	}
	checkout, _, _ := gitCheckout(t)
	repo := requireAddReply(t, addFolder(t.Context(), f.projects, src.id, newPairedID(), checkout), src.id, checkout).GetRepository().GetId()
	clone := filepath.Join(t.TempDir(), "desk")
	cmd := exec.CommandContext(t.Context(), "git", "clone", "--no-hardlinks", checkout, clone)
	cmd.Env = fixtureGitEnv()
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	if _, err := f.projects.AddRepository(t.Context(), keyed(&webv1.AddRepositoryRequest{ClientId: dst.id, RepositoryId: &repo, Path: clone})); err != nil {
		t.Fatal(err)
	}
	const fact = "The previous turn contains apricot-845."
	agent := src.createLead(t, repo, fact, &account)
	first, _ := src.latestStart(t, agent, 0)
	f.idle(t, agent, "the original turn")
	cut := func() {
		t.Helper()
		for {
			leg := receive(t, src.relay.legs, "a source stream")
			select {
			case <-leg.done:
				continue
			default:
			}
			src.relay.blockNew.Store(true)
			leg.cut()
			receive(t, leg.done, "the source link to close")
			waitForClient(t, f.page, src.id, webv1.ClientState_CLIENT_STATE_OFFLINE)
			return
		}
	}
	// The immediate reconnect pass checkpoints the live session without stopping it.
	cut()
	src.relay.blockNew.Store(false)
	waitForClient(t, f.page, src.id, webv1.ClientState_CLIENT_STATE_ONLINE)
	waitFor(t, signInWait, "a native checkpoint after reconnect", func() bool {
		var saved bool
		return f.db.QueryRow(t.Context(), "SELECT EXISTS(SELECT FROM native_session_heads WHERE agent_id=$1)", agent).Scan(&saved) == nil && saved
	})
	cut()
	var backup *webv1.SessionBackupSummary
	waitFor(t, signInWait, "the disconnected source to become recoverable", func() bool {
		reply, err := f.projects.ListSessionBackups(t.Context(), connect.NewRequest(&webv1.ListSessionBackupsRequest{RepositoryId: repo, SignInId: account, Harness: "claude", IncludeDisconnected: true}))
		if err != nil {
			t.Fatal(err)
		}
		if len(reply.Msg.Backups) != 1 {
			return false
		}
		backup = reply.Msg.Backups[0]
		return backup.AgentId == agent && backup.DisconnectedStartId == first
	})
	mode := webv1.RunMode_RUN_MODE_ACP
	reply, err := f.projects.CreateProject(t.Context(), keyed(&webv1.CreateProjectRequest{
		ClientId: dst.id, RepositoryId: repo, Goal: "Continue the previous turn.", SignInId: &account, Harness: "claude", RunMode: &mode,
		RecoverAgentId: &agent, RecoverBackupId: backup.BackupId, RecoverDisconnectedStartId: first,
	}))
	if err != nil {
		t.Fatal(err)
	}
	next := reply.Msg.LeadAgentId
	start, action := dst.latestStart(t, next, 0)
	if !action.RestoreSessionBackup || action.GetResumeSessionId() != first {
		t.Fatal("destination was not given the source session")
	}
	f.idle(t, next, "the restored turn")
	requireResumed(t, dst, start, first)
	var seeded bool
	if err := f.db.QueryRow(t.Context(), `SELECT EXISTS (
        SELECT FROM native_session_heads h JOIN native_session_backups b ON b.id=h.backup_id
        JOIN native_session_backups original ON original.id=$2
        WHERE h.agent_id=$1 AND b.agent_id=$1 AND original.transferred AND NOT b.transferred
          AND b.session_id=original.session_id AND b.sign_in_id=original.sign_in_id
          AND b.digest=original.digest AND b.saved_at=original.saved_at AND b.ciphertext<>original.ciphertext
    )`, next, backup.BackupId).Scan(&seeded); err != nil || !seeded {
		t.Fatalf("missing destination checkpoint at confirmation: %v", err)
	}
	files, err := filepath.Glob(filepath.Join(dst.agentHome(next), "projects", "*", first+".jsonl"))
	if err != nil || len(files) != 1 {
		t.Fatal("missing native history in the new checkout")
	}
	data, err := os.ReadFile(files[0])
	if err != nil || !strings.Contains(string(data), fact) || !strings.Contains(string(data), "Continue the previous turn.") {
		t.Fatal("the restored history did not contain both turns")
	}
	src.relay.blockNew.Store(false)
	waitForClient(t, f.page, src.id, webv1.ClientState_CLIENT_STATE_ONLINE)
	f.log.wait(t, signInWait, "exact cleanup of the former writer", agent, func(a *webv1.Agent) bool { return lifecycleStopped(a) && !a.HoldsFolder })
	if _, err := f.agents.ResumeAgent(t.Context(), keyed(&webv1.ResumeAgentRequest{AgentId: agent})); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("source resumed after transfer: %v", err)
	}
}
