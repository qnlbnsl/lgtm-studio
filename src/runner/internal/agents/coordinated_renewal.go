package agents

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/registryhome"
)

// Intercept a server grant before any caller can give it to a normal agent,
// a registry check, a terminal or an account reader. The underlying fetcher
// has already registered the secrets with the output filter.
type coordinatedSignIns struct {
	source SignInFetcher
	runner *Runner
}

func (f coordinatedSignIns) LocalModelKey(ctx context.Context, base string) (string, error) {
	keys, ok := f.source.(localKeySource)
	if !ok {
		return "", localUnavailable
	}
	return keys.LocalModelKey(ctx, base)
}

func (f coordinatedSignIns) GetSignIn(ctx context.Context, id string) (*linkv1.GetSignInResponse, error) {
	saved, err := f.source.GetSignIn(ctx, id)
	if err != nil || saved.GetRenewalId() == "" {
		return saved, err
	}
	defer clear(saved.GetSessionDocument())
	r := f.runner
	if saved.LoginRevision == 0 || saved.Revision < saved.LoginRevision || r.opts.SignInStore == nil || r.adapter == nil {
		return nil, errSignInUnavailable
	}
	doc, ok := registryhome.Decode(saved.GetSessionDocument())
	if !ok || doc.Agent != "claude-acp" {
		return nil, errClaudeRead
	}
	profile := doc.Files[registryClaudeAuth]
	before, ok := registryhome.ReadClaudeSession(profile)
	if !ok || before.RefreshToken == "" {
		return nil, errClaudeRead
	}

	// Leave time for publication before the server's 90 second lease expires.
	probeCtx, cancel := context.WithTimeout(ctx, 55*time.Second)
	defer cancel()
	launch, err := r.adapter(probeCtx, true)
	if err != nil {
		return nil, errSignInUnavailable
	}
	launch.SignIn = &harnessSignIn{SignInID: id, CredentialRevision: saved.Revision, ClaudeCredentials: profile}
	d := describer{
		harness: profileHarness(claudeHarness), stateDir: r.opts.StateDir, helper: r.opts.HelperExecutable,
		env: r.opts.Env, filter: r.opts.Filter, start: r.opts.StartGuard, startupLimit: r.opts.GuardStartupLimit,
		signInStore: r.opts.SignInStore, stageRenewal: true,
	}
	err = d.renewClaude(probeCtx, launch)
	fresh := launch.SignIn.ClaudeCredentials
	session, ok := registryhome.ReadClaudeSession(fresh)
	if !ok || !session.HasAccess() || session.RefreshToken == "" || session.ExpiresAt <= before.ExpiresAt {
		if err == nil && before.ExpiresAt > time.Now().UnixMilli() {
			// Some adapters wait for expiry. Use the remaining access time
			// without giving the running agent the renewal grant.
			if data, valid := doc.ClaudeDelivery(false); valid {
				return &linkv1.GetSignInResponse{Revision: saved.Revision, LoginRevision: saved.LoginRevision, Material: &linkv1.GetSignInResponse_SessionDocument{SessionDocument: data}}, nil
			}
		}
		if errors.Is(err, acpSignedOut) {
			return &linkv1.GetSignInResponse{Revision: saved.Revision}, acpSignedOut
		}
		if errors.Is(err, errClaudeRead) {
			return nil, errClaudeRead
		}
		return nil, errSignInUnavailable
	}
	// A process may finish rotation just as a user cancels the pending start.
	// Publish the changed file even then so that its predecessor is not reused.
	doc.Files[registryClaudeAuth] = fresh
	data, marshalErr := json.Marshal(doc)
	if marshalErr != nil || len(data) > registryhome.Limit {
		return nil, errClaudeRenewal
	}
	defer clear(data)
	publish, stop := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
	defer stop()
	reply, putErr := r.opts.SignInStore.PutSignIn(publish, &linkv1.PutSignInRequest{
		SignInId: id, BaseRevision: saved.Revision, RenewalId: saved.RenewalId,
		Document: &linkv1.PutSignInRequest_SessionDocument{SessionDocument: data},
	})
	if putErr != nil || reply.GetRevision() <= saved.Revision {
		return nil, errClaudeRenewal
	}
	current, err := f.source.GetSignIn(ctx, id)
	if err != nil || current.GetRenewalId() != "" || current.GetRevision() < reply.Revision {
		return nil, errSignInUnavailable
	}
	if current.LoginRevision != saved.LoginRevision {
		return nil, errSignInStale
	}
	return current, nil
}

// The server advances the login revision on interactive replacement only.
// A launch can follow silent rotations but never cross into another login.
func (s *harnessSignIn) coversRevision(rev uint64) bool {
	return rev == s.CredentialRevision || s.ClaudeLoginRevision > 0 && rev >= s.ClaudeLoginRevision && rev < s.CredentialRevision
}

// Waiting on another machine's renewal must not block Codex session uploads.
func (r *Runner) watchClaudeSessions() {
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-r.ctx.Done():
			return
		case <-ticker.C:
			r.syncLiveClaudeProfiles(r.ctx)
		}
	}
}
