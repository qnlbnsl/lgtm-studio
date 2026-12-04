package publish

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"net/url"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/qnlbnsl/lgtm-studio/src/client/internal/checkout"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

var (
	errRemoteCredential  = errors.New("The machine could not get Git remote credentials.")
	errRemoteMissing     = errors.New("The upstream branch no longer exists.")
	errRemoteUnsupported = errors.New("The checkout has no supported publishing identity.")
)

// RemoteCredentials requests a credential for a single accepted remote operation.
type RemoteCredentials func(context.Context) (*linkv1.GetPushTokenResponse, error)

// ReadCheckoutRemote reads the selected ref or fetches it into its one tracking ref.
func ReadCheckoutRemote(ctx context.Context, dir string, upstream checkout.RemoteTarget, observe bool,
	getCredentials RemoteCredentials) (string, linkv1.GitRemoteState, string) {
	ctx, cancel := context.WithTimeout(ctx, 50*time.Second)
	defer cancel()
	target, _, err := checkoutTransfer(ctx, dir, upstream, false, getCredentials)
	if err != nil {
		return "", remoteReadFailure(ctx, err), ""
	}
	var tip string
	if observe {
		tip, err = target.remoteTip(ctx)
	} else {
		tip, err = target.fetch(ctx)
	}
	if err != nil {
		var diagnostic *gitDiagnostic
		if errors.As(err, &diagnostic) {
			return "", remoteReadFailure(ctx, err), diagnostic.Error()
		}
		return "", remoteReadFailure(ctx, err), ""
	}
	if tip == "" {
		return "", checkout.RemoteNoUpstream, ""
	}
	return tip, checkout.RemoteSucceeded, ""
}

func remoteReadFailure(ctx context.Context, err error) linkv1.GitRemoteState {
	switch {
	case ctx.Err() != nil:
		return checkout.RemoteUnknown
	case errors.Is(err, errRemoteUnsupported):
		return checkout.RemoteUnsupported
	case errors.Is(err, errRemoteChange):
		return checkout.RemoteChanged
	default:
		return checkout.RemoteFailed
	}
}

func checkoutTransfer(ctx context.Context, dir string, upstream checkout.RemoteTarget, push bool,
	getCredentials RemoteCredentials) (transfer, *linkv1.GetPushTokenResponse, error) {
	git, err := exec.LookPath("git")
	if err != nil {
		return transfer{}, nil, errGit
	}
	repo := repository{dir: dir, git: git, env: append(environment(),
		"GIT_SSH_COMMAND=ssh -oBatchMode=yes", "GIT_ALLOW_PROTOCOL=file:git:http:https:ssh"),
		options: []string{"-c", "core.askPass=", "-c", "credential.interactive=false"}}
	fetchURL, err := repo.checkoutRemoteURL(ctx, upstream.Remote, false)
	if err != nil {
		return transfer{}, nil, err
	}
	address := fetchURL
	if push {
		address, err = repo.checkoutRemoteURL(ctx, upstream.Remote, true)
		if err != nil {
			return transfer{}, nil, err
		}
		fetchSlug, pushSlug := githubSlug(fetchURL), githubSlug(address)
		if fetchURL != address && (fetchSlug == "" || !strings.EqualFold(fetchSlug, pushSlug)) {
			return transfer{}, nil, errRemoteChange
		}
	}
	credentials := &linkv1.GetPushTokenResponse{MachineCredentials: true}
	slug := githubSlug(address)
	if slug != "" {
		if getCredentials == nil {
			return transfer{}, nil, errRemoteUnsupported
		}
		credentials, err = getCredentials(ctx)
		if err != nil {
			return transfer{}, nil, errRemoteCredential
		}
		if credentials == nil {
			return transfer{}, nil, errRemoteUnsupported
		}
		if !credentials.GetMachineCredentials() && !strings.EqualFold(slug, credentials.GetRepository()) {
			return transfer{}, nil, errRemoteChange
		}
	}
	admitted, err := repo.remoteAt(ctx, address, credentials)
	if err != nil {
		return transfer{}, nil, err
	}
	if !credentials.GetMachineCredentials() {
		admitted.repo.options = append(admitted.repo.options,
			"-c", "http."+admitted.destination+".followRedirects=false",
			"-c", "http."+admitted.destination+".sslVerify=true")
	}
	target := transfer{remote: admitted, branch: upstream.Ref, tracking: upstream.Tracking,
		local: repo, source: fetchURL, pushURL: address}
	if push {
		// An explicit push URL on a temporary remote prevents pushInsteadOf from redirecting the
		// verified destination. Check its effective URL before Git can use the credential.
		var random [16]byte
		rand.Read(random[:])
		name := "lgtm-checkout-" + hex.EncodeToString(random[:])
		config := "remote." + name
		target.repo.options = append(target.repo.options,
			"-c", config+".url="+admitted.destination, "-c", config+".pushurl="+admitted.destination)
		listed, err := target.repo.output(ctx, "remote", "-v")
		if err != nil || !onePushURL(listed, name, admitted.destination) {
			return transfer{}, nil, errRemoteChange
		}
		target.pushDestination = name
	}
	return target, credentials, nil
}

// Git lists command-scoped remotes in remote -v, even when remote get-url cannot name them.
func onePushURL(listed, name, address string) bool {
	count := 0
	for line := range strings.SplitSeq(listed, "\n") {
		if value, ok := strings.CutPrefix(line, name+"\t"); ok && strings.HasSuffix(value, " (push)") {
			if value != address+" (push)" {
				return false
			}
			count++
		}
	}
	return count == 1
}

func (repo repository) checkoutRemoteURL(ctx context.Context, name string, push bool) (string, error) {
	args := []string{"remote", "get-url", "--all"}
	if push {
		args = append(args, "--push")
	}
	address, err := repo.output(ctx, append(args, "--", name)...)
	if err != nil || address == "" || len(address) > 8192 || strings.ContainsAny(address, "\r\n\x00") {
		return "", errRemoteChange
	}
	if !supportedRemoteAddress(address) {
		return "", errRemoteUnsupported
	}
	expanded, err := repo.output(ctx, "ls-remote", "--get-url", "--", address)
	if err != nil || expanded != address {
		return "", errRemoteChange
	}
	return address, nil
}

func supportedRemoteAddress(address string) bool {
	if strings.Contains(address, "::") && !strings.Contains(address, "://") {
		return false
	}
	if filepath.IsAbs(address) {
		return true
	}
	if strings.Contains(address, "://") {
		parsed, err := url.Parse(address)
		if err != nil {
			return false
		}
		switch parsed.Scheme {
		case "file":
			return parsed.User == nil && (parsed.Host == "" || parsed.Host == "localhost")
		case "http", "https", "ssh", "git":
			return parsed.Hostname() != ""
		default:
			return false
		}
	}
	return !strings.HasPrefix(address, "-")
}

func githubSlug(address string) string {
	if strings.HasPrefix(address, "git@github.com:") {
		address = "ssh://git@github.com/" + strings.TrimPrefix(address, "git@github.com:")
	}
	parsed, err := url.Parse(address)
	if err != nil || !strings.EqualFold(parsed.Hostname(), "github.com") {
		return ""
	}
	slug := strings.TrimSuffix(strings.TrimPrefix(parsed.Path, "/"), ".git")
	if !repositorySlug(slug) {
		return ""
	}
	return slug
}
