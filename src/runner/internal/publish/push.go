// Package publish pushes branches from a machine's main checkout.
package publish

import (
	"context"
	"encoding/base64"
	"errors"
	"net"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/importdestination"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/checkout"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/gitenv"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/signing"
)

var (
	errGit          = errors.New("Git could not push the branch.")
	errRemoteMoved  = errors.New("The branch moved on GitHub.")
	errForgeMoved   = errors.New("The remote branch moved.")
	errRemoteChange = errors.New("The checkout's remote does not match the push credentials.")
	errExpired      = errors.New("The push credentials expired.")
)

type repository struct {
	dir     string
	git     string
	env     []string
	options []string
	// token is the scoped credential of a GitHub remote, and tokenAddress the address it is for.
	// Only networkCommand lends it, to one Git command at a time (gitenv.LendToken).
	token, tokenAddress string
}

type remote struct {
	repo        repository
	destination string
	github      bool
	expires     time.Time
}

type transfer struct {
	remote
	branch, tracking string
	// onRemote is a commit that the remote is known to hold, even if no remote-tracking reference has it.
	onRemote        string
	local           repository
	source, pushURL string
	pushDestination string
	publication     *checkoutPublication
}

type pushFailure struct {
	sentence string
	reason   linkv1.PushFailureReason
}

func (e *pushFailure) Error() string { return e.sentence }

type gitDiagnostic struct{ message string }

func (e *gitDiagnostic) Error() string { return e.message }

func (target transfer) gitFailure(err error) error {
	var exit *exec.ExitError
	if target.local.git != "" && errors.As(err, &exit) {
		if message := checkout.GitFailureText(string(exit.Stderr)); message != "" {
			return &gitDiagnostic{message}
		}
	}
	return errGit
}

// FailedResult carries the push error's text and any action the server must take.
func FailedResult(err error) *linkv1.PushBranchResult {
	result := &linkv1.PushBranchResult{Failure: err.Error()}
	var failure *pushFailure
	if errors.As(err, &failure) {
		result.FailureReason = failure.reason
	}
	return result
}

func signingFailure(machine string) error {
	return &pushFailure{signing.Message(machine), linkv1.PushFailureReason_PUSH_FAILURE_REASON_SIGNING_NEEDS_UNLOCK}
}

// BasicSecret returns the encoded credential Git sends in the Authorization header.
func BasicSecret(token string) string {
	return base64.StdEncoding.EncodeToString([]byte("x-access-token:" + token))
}

// Push uses a single credential delivery and leaves the local branch at its original commit. The key
// is the machine's signing key, or empty without one. It signs only the one commit of an import.
func Push(ctx context.Context, dir string, request *linkv1.PushBranch, credentials *linkv1.GetPushTokenResponse, machine, key string) (result *linkv1.PushBranchResult, pushErr error) {
	git, err := exec.LookPath("git")
	if err != nil {
		return nil, errGit
	}
	repo := repository{dir: dir, git: git, env: environment()}
	local, destination := request.GetBranch(), request.GetRemoteBranch()
	if c := request.GetImportCommit(); !importdestination.ValidCommit(request) || c != nil && !repo.validBranch(ctx, c.BaseBranch) {
		return nil, errImportChanged
	}
	if v := request.GetVerifiedImport(); v != nil {
		if !importdestination.ValidPush(request) || !repo.validBranch(ctx, v.BaseBranch) {
			return nil, errImportChanged
		}
		local = importdestination.LocalBranch(v.ReplacementProjectId)
	}
	if !repo.validBranch(ctx, local) || !repo.validBranch(ctx, destination) {
		return nil, errors.New("The push does not name valid branches.")
	}
	tip, err := repo.output(ctx, "rev-parse", "--verify", "refs/heads/"+local+"^{commit}")
	if err != nil || !objectID(tip) {
		return nil, errors.New("The local branch does not exist.")
	}
	defer func() {
		if result != nil && pushErr == nil {
			result.LocalCommit = tip
		}
	}()
	if v := request.GetVerifiedImport(); v != nil {
		return repo.pushVerifiedImport(ctx, v, request.GetImportCommit(), tip, credentials, machine, key)
	}
	remote, err := repo.remote(ctx, credentials)
	if err != nil {
		return nil, err
	}
	target := transfer{remote: remote, branch: "refs/heads/" + destination, tracking: "refs/remotes/origin/" + destination}
	if c := request.GetImportCommit(); c != nil {
		return repo.pushImportCommit(ctx, target, c, tip, credentials, machine, key)
	}
	return repo.pushTo(ctx, target, tip, credentials, machine)
}

func (repo repository) pushTo(ctx context.Context, target transfer, tip string, credentials *linkv1.GetPushTokenResponse, machine string) (*linkv1.PushBranchResult, error) {
	switch credentials.GetPushPath() {
	case linkv1.PushPath_PUSH_PATH_GITHUB_API:
		return repo.publish(ctx, target, tip, credentials)
	case linkv1.PushPath_PUSH_PATH_GIT, linkv1.PushPath_PUSH_PATH_UNSPECIFIED:
		wanted, err := signing.Wanted(ctx, repo.git, repo.dir, repo.env)
		if err != nil {
			return nil, errGit
		}
		if wanted {
			return repo.pushSigned(ctx, target, tip, machine)
		}
		if err := target.push(ctx, tip, machine); err != nil {
			return nil, err
		}
		return &linkv1.PushBranchResult{RemoteCommit: tip}, nil
	default:
		return nil, errors.New("The push credentials name an unknown push path.")
	}
}

func environment() []string {
	var env []string
	for _, entry := range os.Environ() {
		name, _, _ := strings.Cut(entry, "=")
		switch {
		case strings.HasPrefix(name, "GIT_"), name == "SSH_ASKPASS", name == "SSH_ASKPASS_REQUIRE",
			name == "DISPLAY", name == "WAYLAND_DISPLAY", name == "LC_ALL":
			continue
		}
		env = append(env, entry)
	}
	return append(env, "LC_ALL=C", "GIT_TERMINAL_PROMPT=0", "SSH_ASKPASS_REQUIRE=never",
		"GIT_NO_REPLACE_OBJECTS=1", "GIT_NO_LAZY_FETCH=1")
}

func (repo repository) gitCommand(ctx context.Context, args ...string) *exec.Cmd {
	safety := []string{"-c", "core.hooksPath=" + os.DevNull, "-c", "core.fsmonitor=false"}
	cmd := signing.Command(ctx, repo.git, append(append(safety, repo.options...), args...)...)
	cmd.Dir, cmd.Env = repo.dir, repo.env
	return cmd
}

func (repo repository) output(ctx context.Context, args ...string) (string, error) {
	out, err := repo.gitCommand(ctx, args...).Output()
	return strings.TrimSuffix(string(out), "\n"), err
}

// networkCommand is gitCommand for a command that reaches the remote. With a scoped credential it
// lends the token to this one command, through a credential helper that reads it from a pipe, as
// the owner decided on 2026-12-07; the caller runs release after the command ended. The token is
// never in an argument, the environment, a file or the remote's address.
func (repo repository) networkCommand(ctx context.Context, args ...string) (*exec.Cmd, func(), error) {
	cmd := repo.gitCommand(ctx, args...)
	if repo.token == "" {
		return cmd, func() {}, nil
	}
	release, err := gitenv.LendToken(cmd, repo.tokenAddress, repo.token)
	if err != nil {
		return nil, nil, errGit
	}
	return cmd, release, nil
}

// networkOutput is output for a command that reaches the remote.
func (repo repository) networkOutput(ctx context.Context, args ...string) (string, error) {
	cmd, release, err := repo.networkCommand(ctx, args...)
	if err != nil {
		return "", err
	}
	defer release()
	out, err := cmd.Output()
	return strings.TrimSuffix(string(out), "\n"), err
}

func (repo repository) validBranch(ctx context.Context, branch string) bool {
	return branch != "" && len(branch) <= 255 && !strings.HasPrefix(branch, "-") && branch != "HEAD" &&
		repo.gitCommand(ctx, "check-ref-format", "refs/heads/"+branch).Run() == nil
}

// remote verifies the checkout's push URL before attaching any token. For a GitHub SSH origin the
// token is used with the HTTPS address of the same repository.
func (repo repository) remote(ctx context.Context, credentials *linkv1.GetPushTokenResponse) (remote, error) {
	address, err := repo.output(ctx, "remote", "get-url", "--push", "--all", "origin")
	if err != nil || address == "" || strings.ContainsAny(address, "\r\n") {
		return remote{}, errRemoteChange
	}
	return repo.remoteAt(ctx, address, credentials)
}

// remoteAt binds a scoped credential to a previously selected address.
func (repo repository) remoteAt(ctx context.Context, address string, credentials *linkv1.GetPushTokenResponse) (remote, error) {
	if credentials.GetMachineCredentials() {
		if credentials.GetToken() != "" || credentials.GetPushPath() == linkv1.PushPath_PUSH_PATH_GITHUB_API {
			return remote{}, errRemoteChange
		}
		return remote{repo: repo, destination: address, github: credentials.GetRepository() != ""}, nil
	}

	token := credentials.GetToken()
	if token == "" || !credentials.GetExpiresAt().IsValid() || !credentials.GetExpiresAt().AsTime().After(time.Now()) {
		return remote{}, errExpired
	}
	remoteURL, err := url.Parse(address)
	if strings.HasPrefix(address, "git@github.com:") {
		remoteURL, err = url.Parse("ssh://git@github.com/" + strings.TrimPrefix(address, "git@github.com:"))
	}
	if err != nil || remoteURL.RawQuery != "" || remoteURL.Fragment != "" {
		return remote{}, errRemoteChange
	}
	repositoryName := strings.TrimSuffix(strings.TrimPrefix(remoteURL.Path, "/"), ".git")
	if !repositorySlug(repositoryName) || !strings.EqualFold(credentials.GetRepository(), repositoryName) {
		return remote{}, errRemoteChange
	}
	api, apiErr := url.Parse(credentials.GetApiBase())
	standIn := apiErr == nil && api.User == nil && loopback(api.Hostname()) &&
		(api.Scheme == "http" || api.Scheme == "https")
	hosted := strings.EqualFold(remoteURL.Host, "github.com") &&
		(remoteURL.Scheme == "https" && remoteURL.User == nil || remoteURL.Scheme == "ssh" && remoteURL.User.String() == "git")
	switch {
	case hosted && standIn:
		address = api.Scheme + "://" + api.Host + "/" + repositoryName + ".git"
	case hosted:
		address = "https://github.com/" + repositoryName + ".git"
	case standIn && remoteURL.Host == api.Host && remoteURL.Scheme == api.Scheme && remoteURL.User == nil:
	default:
		return remote{}, errRemoteChange
	}
	expanded, err := repo.output(ctx, "ls-remote", "--get-url", "--", address)
	if err != nil || expanded != address {
		return remote{}, errRemoteChange
	}
	// The token stays in memory. Each command that reaches the remote borrows it for its own run.
	repo.env = gitenv.AppendConfig(append(append([]string(nil), repo.env...), "GIT_ALLOW_PROTOCOL=http:https"),
		gitenv.Setting{Key: "http.followRedirects", Value: "false"},
		gitenv.Setting{Key: "credential.helper", Value: ""},
		gitenv.Setting{Key: "core.askPass", Value: ""})
	repo.token, repo.tokenAddress = token, address
	return remote{repo: repo, destination: address, github: true, expires: credentials.GetExpiresAt().AsTime()}, nil
}

func loopback(host string) bool { return host == "localhost" || net.ParseIP(host).IsLoopback() }

func repositorySlug(name string) bool {
	owner, project, ok := strings.Cut(name, "/")
	for _, part := range []string{owner, project} {
		if part == "" || part == "." || part == ".." {
			return false
		}
		for _, c := range part {
			if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' ||
				c == '-' || c == '_' || c == '.') {
				return false
			}
		}
	}
	return ok
}

func (target transfer) push(ctx context.Context, tip, machine string) error {
	if target.expired() {
		return errExpired
	}
	bounded, cancel := context.WithTimeout(ctx, signing.Limit)
	defer cancel()
	if err := target.beforeCheckoutPush(bounded, tip); err != nil {
		return err
	}
	// The explicit refspec is never forced. Porcelain status identifies definite rejections.
	destination := target.destination
	if target.pushDestination != "" {
		destination = target.pushDestination
	}
	cmd, release, err := target.repo.networkCommand(bounded, "-c", "push.followTags=false", "-c", "push.recurseSubmodules=no",
		"push", "--porcelain", "--no-verify", "--", destination, tip+":"+target.branch)
	if err != nil {
		return err
	}
	out, err := cmd.CombinedOutput()
	release()
	if err == nil {
		if target.publication != nil {
			target.publication.updated = true
		}
		return nil
	}
	rejected := false
	for line := range strings.SplitSeq(string(out), "\n") {
		if !strings.HasPrefix(line, "!\t") {
			continue
		}
		if strings.HasSuffix(line, "(non-fast-forward)") || strings.HasSuffix(line, "(fetch first)") {
			return target.moved()
		}
		rejected = true
	}
	if signing.Failed(string(out)) {
		return signingFailure(machine)
	}
	if target.publication != nil {
		if message := checkout.GitFailureText(string(out)); message != "" {
			if rejected {
				return &pushFailure{sentence: message}
			}
			return &gitDiagnostic{message}
		}
	}
	return errGit
}

func (target transfer) moved() error {
	if target.github {
		return errRemoteMoved
	}
	return errForgeMoved
}

func (target transfer) expired() bool {
	return !target.expires.IsZero() && !target.expires.After(time.Now())
}

// fetch reads the destination before rewriting and updates its normal remote-tracking reference.
func (target transfer) fetch(ctx context.Context) (string, error) {
	id, err := target.remoteTip(ctx)
	if err != nil || id == "" {
		return id, err
	}
	if target.expired() {
		return "", errExpired
	}
	args := []string{"fetch", "--no-tags", "--no-write-fetch-head", "--no-recurse-submodules"}
	if len(target.repo.options) != 0 {
		args = append(args, "--refmap=", "--no-prune", "--no-auto-maintenance", "--no-write-commit-graph")
	}
	if _, err := target.repo.networkOutput(ctx, append(args, "--", target.destination, "+"+target.branch+":"+target.tracking)...); err != nil {
		return "", target.gitFailure(err)
	}
	id, err = target.repo.output(ctx, "rev-parse", "--verify", target.tracking)
	if err != nil || !objectID(id) {
		return "", target.gitFailure(err)
	}
	return id, nil
}

func (target transfer) remoteTip(ctx context.Context) (string, error) {
	if target.expired() {
		return "", errExpired
	}
	out, err := target.repo.networkOutput(ctx, "ls-remote", "--exit-code", "--refs", "--", target.destination, target.branch)
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 2 {
		return "", nil
	}
	id, ref, ok := strings.Cut(out, "\t")
	if err != nil || !ok || !objectID(id) || ref != target.branch {
		return "", target.gitFailure(err)
	}
	return id, nil
}
