package checkout

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"google.golang.org/protobuf/proto"
)

const (
	RemoteSucceeded   = linkv1.GitRemoteState_GIT_REMOTE_STATE_SUCCEEDED
	RemoteUpToDate    = linkv1.GitRemoteState_GIT_REMOTE_STATE_UP_TO_DATE
	RemoteNoUpstream  = linkv1.GitRemoteState_GIT_REMOTE_STATE_NO_UPSTREAM
	RemoteChanged     = linkv1.GitRemoteState_GIT_REMOTE_STATE_CHANGED
	RemoteDirty       = linkv1.GitRemoteState_GIT_REMOTE_STATE_DIRTY
	RemoteBusy        = linkv1.GitRemoteState_GIT_REMOTE_STATE_BUSY
	RemoteDiverged    = linkv1.GitRemoteState_GIT_REMOTE_STATE_DIVERGED
	RemoteFailed      = linkv1.GitRemoteState_GIT_REMOTE_STATE_FAILED
	RemoteUnknown     = linkv1.GitRemoteState_GIT_REMOTE_STATE_UNKNOWN
	RemoteProtected   = linkv1.GitRemoteState_GIT_REMOTE_STATE_PROTECTED
	RemoteUnsupported = linkv1.GitRemoteState_GIT_REMOTE_STATE_UNSUPPORTED
)

// RemoteTarget is the configured mapping for the worktree's branch.
type RemoteTarget struct {
	Remote, Ref, Tracking string
}

func (c *Checkout) upstream(ctx context.Context, branch string) RemoteTarget {
	if branch == "" || len(branch) > 1024 {
		return RemoteTarget{}
	}
	localRef := "refs/heads/" + branch
	format := "%(refname)%00%(upstream:remotename)%00%(upstream:remoteref)%00%(upstream)"
	out, err := c.gitRead(ctx, "for-each-ref", "--format="+format, "--", localRef)
	line, _, _ := strings.Cut(string(out), "\n")
	fields := strings.Split(line, "\x00")
	if err != nil || len(fields) != 4 || fields[0] != localRef {
		return RemoteTarget{}
	}
	target := RemoteTarget{Remote: fields[1], Ref: fields[2], Tracking: fields[3]}
	if target.Remote == "" || target.Remote == "." || target.Remote[0] == '-' || len(target.Remote) > 255 ||
		!strings.HasPrefix(target.Ref, "refs/heads/") || len(target.Ref) > 1024 ||
		!strings.HasPrefix(target.Tracking, "refs/remotes/") || strings.HasSuffix(target.Tracking, "/HEAD") {
		return RemoteTarget{}
	}
	// Git describes the first merge ref when a branch has several. A remote operation has one destination.
	merge, err := c.gitRead(ctx, "config", "--null", "--get-all", "branch."+branch+".merge")
	if err != nil || string(merge) != target.Ref+"\x00" {
		return RemoteTarget{}
	}
	if _, err := c.gitRead(ctx, "check-ref-format", target.Tracking); err != nil {
		return RemoteTarget{}
	}
	// A symbolic tracking ref could update a local branch by dereferencing it during fetch.
	_, err = c.gitRead(ctx, "symbolic-ref", "--quiet", "--no-recurse", target.Tracking)
	var exit *exitError
	if !errors.As(err, &exit) || exit.code != 1 {
		return RemoteTarget{}
	}
	return target
}

var remoteOperations sync.Map

// BeginGitRemote serializes remote calls and queued pushes against the same resolved worktree.
func (c *Checkout) BeginGitRemote() (release func(), acquired bool) {
	if _, held := remoteOperations.LoadOrStore(c.Path, struct{}{}); held {
		return nil, false
	}
	return func() { remoteOperations.Delete(c.Path) }, true
}

// CheckRemote checks the path, branch, head and upstream of a remote operation. An observation
// can read the head after a pull. A pull or push that will write requires a clean, idle worktree.
func (c *Checkout) CheckRemote(ctx context.Context, spec *linkv1.GitRemoteSpec, observe, clean bool) (RemoteTarget, *linkv1.GitRemoteResult) {
	target := RemoteTarget{}
	opened, openErr := c.root.Stat(".")
	current, statErr := os.Stat(c.Path)
	if openErr != nil || statErr != nil || !os.SameFile(opened, current) {
		return target, RemoteResult(RemoteChanged, "")
	}
	if c.ReadOnly || isMainWorktree(ctx, c.git, c.Path) {
		return target, RemoteResult(RemoteProtected, "")
	}
	branch, expected := spec.GetExpectedBranch(), spec.GetExpectedHead()
	if branch == "" || len(branch) > 1024 || !validObjectName(expected) {
		return target, RemoteResult(RemoteChanged, "")
	}
	ref, err := c.gitRead(ctx, "symbolic-ref", "--quiet", "HEAD")
	head, ok := c.resolveCommit(ctx, "HEAD")
	if err != nil || !ok || string(ref) != "refs/heads/"+branch+"\n" || !observe && head != expected {
		return target, RemoteResult(RemoteChanged, head)
	}
	target = c.upstream(ctx, branch)
	if target.Remote == "" || spec.GetUpstream() == nil {
		return target, RemoteResult(RemoteNoUpstream, head)
	}
	if target.Remote != spec.GetUpstream().GetRemote() || target.Ref != spec.GetUpstream().GetRef() {
		return target, RemoteResult(RemoteChanged, head)
	}
	if clean {
		state := c.remoteWorktreeState(ctx)
		if state != RemoteSucceeded {
			return target, RemoteResult(state, head)
		}
	}
	return target, nil
}

func (c *Checkout) remoteWorktreeState(ctx context.Context) linkv1.GitRemoteState {
	if c.busy != nil && c.busy(c.Path) {
		return RemoteBusy
	}
	dir, err := c.gitRead(ctx, "rev-parse", "--absolute-git-dir")
	if err != nil {
		return RemoteFailed
	}
	for _, name := range []string{"index.lock", "HEAD.lock", "MERGE_HEAD", "CHERRY_PICK_HEAD", "REVERT_HEAD",
		"REBASE_HEAD", "rebase-merge", "rebase-apply", "sequencer", "BISECT_START"} {
		_, err := os.Lstat(filepath.Join(strings.TrimSuffix(string(dir), "\n"), name))
		if err == nil {
			return RemoteBusy
		}
		if !errors.Is(err, os.ErrNotExist) {
			return RemoteFailed
		}
	}
	out, err := c.gitRead(ctx, "-c", "core.untrackedCache=false", "status", "--porcelain=v1", "-z",
		"--untracked-files=normal", "--ignore-submodules=none")
	if err != nil {
		return RemoteFailed
	}
	if len(out) != 0 {
		return RemoteDirty
	}
	return RemoteSucceeded
}

// RunRemote fetches a single tracking ref, optionally moving the checked-out branch by fast-forward.
func (c *Checkout) RunRemote(ctx context.Context, req *linkv1.GitRemote,
	transfer func(context.Context, RemoteTarget, bool) (string, linkv1.GitRemoteState)) *linkv1.GitRemoteResult {
	pull := req.GetOperation() == linkv1.GitRemoteOperation_GIT_REMOTE_OPERATION_PULL
	if !pull && req.GetOperation() != linkv1.GitRemoteOperation_GIT_REMOTE_OPERATION_FETCH {
		return RemoteResult(RemoteUnsupported, "")
	}
	release, acquired := c.BeginGitRemote()
	if !acquired {
		if req.GetReconcileOnly() {
			return RemoteResult(RemoteUnknown, "")
		}
		return RemoteResult(RemoteBusy, "")
	}
	defer release()

	spec, observe := req.GetSpec(), req.GetReconcileOnly()
	target, refusal := c.CheckRemote(ctx, spec, observe && pull, pull && !observe)
	if refusal != nil {
		if observe {
			return RemoteResult(RemoteUnknown, "")
		}
		return refusal
	}
	tip, state := transfer(ctx, target, observe)
	if state != RemoteSucceeded {
		if observe {
			return RemoteResult(RemoteUnknown, "")
		}
		return RemoteResult(state, "")
	}
	if !validObjectName(tip) {
		return RemoteResult(RemoteFailed, "")
	}
	if observe {
		return c.observeRemote(ctx, spec, target, tip, pull)
	}
	if !pull {
		return RemoteResult(RemoteSucceeded, spec.GetExpectedHead())
	}
	checked, refusal := c.CheckRemote(ctx, spec, false, true)
	if refusal != nil {
		return refusal
	}
	if checked != target {
		return RemoteResult(RemoteChanged, "")
	}
	return c.fastForwardRemote(ctx, spec, tip)
}

func (c *Checkout) observeRemote(ctx context.Context, spec *linkv1.GitRemoteSpec, target RemoteTarget, tip string, pull bool) *linkv1.GitRemoteResult {
	tracking, _ := c.resolveCommit(ctx, target.Tracking)
	head, _ := c.resolveCommit(ctx, "HEAD")
	expected := spec.GetExpectedHead()
	if tracking == tip && head == expected && !pull {
		return RemoteResult(RemoteSucceeded, head)
	}
	if tracking == tip && pull && c.remoteAncestor(ctx, tip, head) &&
		(head == expected || head == tip && c.remoteAncestor(ctx, expected, head)) {
		if head == expected {
			return RemoteResult(RemoteUpToDate, head)
		}
		return RemoteResult(RemoteSucceeded, head)
	}
	return RemoteResult(RemoteUnknown, "")
}

func (c *Checkout) fastForwardRemote(ctx context.Context, spec *linkv1.GitRemoteSpec, tip string) *linkv1.GitRemoteResult {
	expected := spec.GetExpectedHead()
	if c.remoteAncestor(ctx, tip, expected) {
		return RemoteResult(RemoteUpToDate, expected)
	}
	if _, err := c.gitRead(ctx, "--no-replace-objects", "merge-base", "--is-ancestor", expected, tip); err != nil {
		var exit *exitError
		if errors.As(err, &exit) && exit.code == 1 {
			return RemoteResult(RemoteDiverged, expected)
		}
		return RemoteResult(RemoteFailed, "")
	}
	if _, err := c.gitRead(ctx, "--no-replace-objects", "-c", "submodule.recurse=false",
		"-c", "branch."+spec.GetExpectedBranch()+".mergeOptions=", "merge", "--ff-only", "--no-edit",
		"--no-stat", "--no-autostash", "--no-overwrite-ignore", "--no-verify-signatures", tip); err != nil {
		if ctx.Err() != nil || errors.Is(err, context.DeadlineExceeded) {
			return RemoteResult(RemoteUnknown, "")
		}
		return RemoteResult(RemoteFailed, "")
	}
	return RemoteResult(RemoteSucceeded, tip)
}

func (c *Checkout) remoteAncestor(ctx context.Context, ancestor, tip string) bool {
	if !validObjectName(ancestor) || !validObjectName(tip) {
		return false
	}
	_, err := c.gitRead(ctx, "--no-replace-objects", "merge-base", "--is-ancestor", ancestor, tip)
	return err == nil
}

// RemoteResult builds a typed outcome and includes a head only where one was observed.
func RemoteResult(state linkv1.GitRemoteState, head string) *linkv1.GitRemoteResult {
	result := &linkv1.GitRemoteResult{State: state}
	if validObjectName(head) {
		result.Head = proto.String(head)
	}
	return result
}
