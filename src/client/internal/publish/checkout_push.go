package publish

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/qnlbnsl/lgtm-studio/src/client/internal/checkout"
	"github.com/qnlbnsl/lgtm-studio/src/client/internal/state"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

type checkoutPublication struct {
	dir, name, binding string
	upstream           checkout.RemoteTarget
	previous           string
	check              func(context.Context) *linkv1.GitRemoteResult
	refusal            *linkv1.GitRemoteResult
	mappings           map[string]string
	attempted, updated bool
}

type publicationIntent struct {
	Binding  string
	Tip      string
	Mappings map[string]string
}

var errPublishFence = errors.New("The checkout changed before publication.")

// PushCheckout publishes the accepted head to an existing upstream through the normal publisher.
func PushCheckout(ctx context.Context, locator checkout.Locator, req *linkv1.PushCheckout, machine string,
	getCredentials RemoteCredentials) *linkv1.PushBranchResult {
	c, err := locator.Open(ctx, req.GetResolvedPath())
	if err != nil {
		return checkoutPushFailure(checkout.RemoteResult(checkout.RemoteFailed, ""), nil)
	}
	defer c.Close()
	release, ok := c.BeginGitRemote()
	if !ok {
		return checkoutPushFailure(checkout.RemoteResult(checkout.RemoteBusy, ""), nil)
	}
	defer release()

	spec := req.GetSpec()
	upstream, refusal := c.CheckRemote(ctx, spec, false, true)
	if refusal != nil {
		return checkoutPushFailure(refusal, nil)
	}
	target, credential, err := checkoutTransfer(ctx, c.Path, upstream, true, getCredentials)
	if err != nil {
		return checkoutPushFailure(checkout.RemoteResult(remoteReadFailure(ctx, err), ""), err)
	}
	publication, err := newCheckoutPublication(locator, c, req, upstream, target)
	if err != nil {
		return checkoutPushFailure(checkout.RemoteResult(checkout.RemoteFailed, ""), err)
	}
	target.publication = publication
	ready, err := publication.readIntent()
	if !errors.Is(err, os.ErrNotExist) {
		result := observeCheckoutPush(ctx, target, ready)
		if err != nil || result.GetState() != checkout.RemoteSucceeded {
			return checkoutPushFailure(checkout.RemoteResult(checkout.RemoteUnknown, ""), err)
		}
		return checkoutPushSuccess(spec, result.GetHead(), 0, checkout.RemoteSucceeded)
	}
	previous, err := target.remoteTip(ctx)
	switch {
	case err != nil:
		return checkoutPushFailure(checkout.RemoteResult(checkout.RemoteFailed, ""), err)
	case previous == "":
		return checkoutPushFailure(checkout.RemoteResult(checkout.RemoteNoUpstream, ""), errRemoteMissing)
	}
	if spec.GetStudioSetup() && previous != spec.GetExpectedHead() && !c.SetupCommit(ctx, spec.GetExpectedHead(), previous) {
		return checkoutPushFailure(checkout.RemoteResult(checkout.RemoteProtected, ""), nil)
	}
	publication.previous = previous
	var result *linkv1.PushBranchResult
	if credential.GetMachineCredentials() {
		err = target.push(ctx, spec.GetExpectedHead(), machine)
		result = &linkv1.PushBranchResult{RemoteCommit: spec.GetExpectedHead()}
	} else {
		result, err = target.local.pushTo(ctx, target, spec.GetExpectedHead(), credential, machine)
	}
	if err != nil {
		if publication.refusal != nil {
			return checkoutPushFailure(publication.refusal, err)
		}
		var refusal *githubResponseError
		var pushErr *pushFailure
		switch {
		case publication.updated:
			return checkoutPushFailure(checkout.RemoteResult(checkout.RemoteUnknown, ""), err)
		case errors.Is(err, errRemoteMoved) || errors.Is(err, errForgeMoved):
			return checkoutPushFailure(checkout.RemoteResult(checkout.RemoteDiverged, ""), err)
		case errors.Is(err, errRemoteMissing):
			return checkoutPushFailure(checkout.RemoteResult(checkout.RemoteNoUpstream, ""), err)
		case errors.As(err, &pushErr), errors.As(err, &refusal) && refusal.status < 500:
			return checkoutPushFailure(checkout.RemoteResult(checkout.RemoteFailed, ""), err)
		case publication.attempted:
			return checkoutPushFailure(checkout.RemoteResult(checkout.RemoteUnknown, ""), err)
		default:
			return checkoutPushFailure(checkout.RemoteResult(checkout.RemoteFailed, ""), err)
		}
	}
	outcome := checkout.RemoteSucceeded
	if result.GetRemoteCommit() == previous {
		outcome = checkout.RemoteUpToDate
	}
	return checkoutPushSuccess(spec, result.GetRemoteCommit(), result.GetPublished(), outcome)
}

func checkoutPushFailure(remote *linkv1.GitRemoteResult, err error) *linkv1.PushBranchResult {
	out := &linkv1.PushBranchResult{}
	if err != nil {
		out = FailedResult(err)
	}
	out.GitRemote = remote
	return out
}

func checkoutPushSuccess(spec *linkv1.GitRemoteSpec, tip string, count uint32, outcome linkv1.GitRemoteState) *linkv1.PushBranchResult {
	return &linkv1.PushBranchResult{LocalCommit: spec.GetExpectedHead(), RemoteCommit: tip, Published: count,
		GitRemote: checkout.RemoteResult(outcome, tip)}
}

func newCheckoutPublication(locator checkout.Locator, c *checkout.Checkout, req *linkv1.PushCheckout,
	upstream checkout.RemoteTarget, target transfer) (*checkoutPublication, error) {
	if locator.StateDir == "" || req.GetOperationId() == "" {
		return nil, errPublishFence
	}
	// Store the exact intended commit before trying the remote write. GitHub and signing can both
	// change its object name. Bind the receipt without storing a URL or a checkout path in it.
	spec := req.GetSpec()
	digest := sha256.Sum256([]byte(strings.Join([]string{c.Path, req.GetFolderId(),
		spec.GetExpectedBranch(), spec.GetExpectedHead(), upstream.Remote, upstream.Ref,
		upstream.Tracking, target.destination}, "\x00")))
	id := sha256.Sum256([]byte(req.GetOperationId()))
	return &checkoutPublication{
		dir: locator.StateDir, name: "git-push-" + hex.EncodeToString(id[:]),
		binding: hex.EncodeToString(digest[:]), upstream: upstream,
		check: func(ctx context.Context) *linkv1.GitRemoteResult {
			fresh, refusal := c.CheckRemote(ctx, spec, false, true)
			if refusal != nil {
				return refusal
			}
			fetchURL, fetchErr := target.local.checkoutRemoteURL(ctx, fresh.Remote, false)
			pushURL, pushErr := target.local.checkoutRemoteURL(ctx, fresh.Remote, true)
			if fresh != upstream || fetchErr != nil || pushErr != nil ||
				fetchURL != target.source || pushURL != target.pushURL {
				return checkout.RemoteResult(checkout.RemoteChanged, "")
			}
			return nil
		},
	}, nil
}

func (p *checkoutPublication) readIntent() (publicationIntent, error) {
	var intent publicationIntent
	data, err := os.ReadFile(filepath.Join(p.dir, p.name))
	if err != nil {
		return intent, err
	}
	if json.Unmarshal(data, &intent) != nil || intent.Binding != p.binding || !objectID(intent.Tip) {
		return publicationIntent{}, errPublishFence
	}
	for local, remote := range intent.Mappings {
		if !objectID(local) || !objectID(remote) {
			return publicationIntent{}, errPublishFence
		}
	}
	return intent, nil
}

func (target transfer) beforeCheckoutPush(ctx context.Context, tip string) error {
	p := target.publication
	if p == nil {
		return nil
	}
	previous, err := target.remoteTip(ctx)
	if err != nil {
		return err
	}
	if previous == "" {
		return errRemoteMissing
	}
	if previous != p.previous {
		return target.moved()
	}
	if p.refusal = p.check(ctx); p.refusal != nil {
		return errPublishFence
	}
	data, err := json.Marshal(publicationIntent{Binding: p.binding, Tip: tip, Mappings: p.mappings})
	if err != nil || state.CreateExclusive(p.dir, p.name, data) != nil {
		return errPublishFence
	}
	p.attempted = true
	return nil
}

// ReconcileCheckoutPush observes a previously attempted publication without pushing again.
func ReconcileCheckoutPush(ctx context.Context, locator checkout.Locator, req *linkv1.PushCheckout,
	getCredentials RemoteCredentials) *linkv1.GitRemoteResult {
	unknown := checkout.RemoteResult(checkout.RemoteUnknown, "")
	c, err := locator.Open(ctx, req.GetResolvedPath())
	if err != nil {
		return unknown
	}
	defer c.Close()
	release, ok := c.BeginGitRemote()
	if !ok {
		return unknown
	}
	defer release()
	upstream, refusal := c.CheckRemote(ctx, req.GetSpec(), true, false)
	if refusal != nil {
		return unknown
	}
	target, _, err := checkoutTransfer(ctx, c.Path, upstream, true, getCredentials)
	if err != nil {
		return unknown
	}
	publication, err := newCheckoutPublication(locator, c, req, upstream, target)
	if err != nil {
		return unknown
	}
	intent, err := publication.readIntent()
	if errors.Is(err, os.ErrNotExist) {
		// Publication never crosses the write boundary without the synced intent.
		return checkout.RemoteResult(checkout.RemoteFailed, "")
	}
	if err != nil {
		return unknown
	}
	return observeCheckoutPush(ctx, target, intent)
}

func observeCheckoutPush(ctx context.Context, target transfer, intent publicationIntent) *linkv1.GitRemoteResult {
	unknown := checkout.RemoteResult(checkout.RemoteUnknown, "")
	if intent.Tip == "" {
		return unknown
	}
	current, err := target.remoteTip(ctx)
	if err != nil || current != intent.Tip {
		return unknown
	}
	if len(intent.Mappings) != 0 {
		// Restore only the publisher's bookkeeping after the remote confirms the write. Fetch
		// objects without updating any refs. Later pushes need the mapping to preserve ancestry.
		if _, err := target.local.output(ctx, "cat-file", "-e", intent.Tip+"^{commit}"); err != nil {
			if _, err := target.repo.networkOutput(ctx, "fetch", "--refmap=", "--no-tags", "--no-prune",
				"--no-write-fetch-head", "--no-recurse-submodules", "--no-auto-maintenance",
				"--no-write-commit-graph", "--", target.destination, intent.Tip); err != nil {
				return unknown
			}
		}
		if err := target.local.savePublished(ctx, copies{new: intent.Mappings}); err != nil {
			return unknown
		}
	}
	return checkout.RemoteResult(checkout.RemoteSucceeded, intent.Tip)
}
