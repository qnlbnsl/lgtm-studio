package folders

import (
	"context"
	"errors"
	"io/fs"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/qnlbnsl/lgtm-studio/src/client/internal/gitenv"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"golang.org/x/sys/unix"
)

// lender gives one Git command a credential before it starts, and returns the release that the
// caller runs after the command ended.
type lender func(*exec.Cmd) (func(), error)

// cloneCredentialsLimit bounds the call that asks the server for the credentials of a clone.
const cloneCredentialsLimit = 30 * time.Second

// openCloneParent opens the parent folder that a person chose for a clone. The folder is absolute
// or starts with "~/", at most 4,096 bytes. It returns the expanded path, the open folder and its
// path after following links, or a fixed refusal: PARENT_MISSING when nothing or no folder is
// there, PARENT_NOT_WRITABLE when the client's user cannot make a folder in it, NOT_READABLE when
// it cannot be read, and PATH_NOT_USABLE for any other path.
func openCloneParent(ctx context.Context, parent, home string) (string, *os.File, string, linkv1.CloneRefusal) {
	const (
		pathRefuse  = linkv1.CloneRefusal_CLONE_REFUSAL_PATH_NOT_USABLE
		missing     = linkv1.CloneRefusal_CLONE_REFUSAL_PARENT_MISSING
		notWritable = linkv1.CloneRefusal_CLONE_REFUSAL_PARENT_NOT_WRITABLE
		readRefuse  = linkv1.CloneRefusal_CLONE_REFUSAL_NOT_READABLE
	)
	path, ok := expandFolderPath(parent, home)
	if !ok {
		return "", nil, "", pathRefuse
	}
	dir, canonical, err := openFolderDirectory(ctx, path)
	if err != nil {
		switch {
		case errors.Is(err, fs.ErrNotExist), errors.Is(err, syscall.ENOTDIR):
			return "", nil, "", missing
		case errors.Is(err, syscall.ELOOP), errors.Is(err, syscall.ENAMETOOLONG), errors.Is(err, syscall.EINVAL):
			return "", nil, "", pathRefuse
		default:
			return "", nil, "", readRefuse
		}
	}
	if !validFolderPath(canonical, maxResolvedFolderBytes) || !reservedPathMatches(ctx, dir, canonical) {
		_ = dir.Close()
		return "", nil, "", pathRefuse
	}
	if unix.Faccessat(int(dir.Fd()), ".", unix.W_OK|unix.X_OK, unix.AT_EACCESS) != nil {
		_ = dir.Close()
		return "", nil, "", notWritable
	}
	return path, dir, canonical, linkv1.CloneRefusal_CLONE_REFUSAL_UNSPECIFIED
}

// expandFolderPath checks a typed folder under the rules of LookAtFolder.path: absolute, "~", or
// starting with "~/", at most 4,096 bytes of valid UTF-8 without a NUL. It replaces the tilde with
// home.
func expandFolderPath(path, home string) (string, bool) {
	if !validFolderPath(path, maxTypedFolderBytes) {
		return "", false
	}
	if path == "~" || strings.HasPrefix(path, "~/") {
		if !filepath.IsAbs(home) {
			return "", false
		}
		path = home + path[1:]
	}
	if !filepath.IsAbs(path) || !utf8.ValidString(path) || strings.ContainsRune(path, 0) {
		return "", false
	}
	return path, true
}

// gitHubRepository returns owner/name of a link on github.com: https://github.com/owner/name,
// ssh://git@github.com/owner/name or git@github.com:owner/name, each with an optional ".git".
func gitHubRepository(link string) (string, bool) {
	if rest, ok := strings.CutPrefix(link, "git@github.com:"); ok {
		link = "ssh://git@github.com/" + rest
	}
	parsed, err := url.Parse(link)
	if err != nil || !strings.EqualFold(parsed.Host, "github.com") {
		return "", false
	}
	switch {
	case parsed.Scheme == "https" && parsed.User == nil:
	case parsed.Scheme == "ssh" && parsed.User.String() == "git":
	default:
		return "", false
	}
	slug := strings.TrimSuffix(strings.Trim(parsed.Path, "/"), ".git")
	owner, name, ok := strings.Cut(slug, "/")
	if !ok || !slugPart(owner) || !slugPart(name) {
		return "", false
	}
	return slug, true
}

func slugPart(part string) bool {
	if part == "" || part == "." || part == ".." {
		return false
	}
	for _, c := range part {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_' || c == '.') {
			return false
		}
	}
	return true
}

// cloneSource chooses what Git clones and how it gets a credential. A link that is not on GitHub,
// a clone without credentials, a failed call and a reply with machine_credentials clone the link
// itself with the machine's own keys. A token clones the HTTPS address of the same repository, or
// the address of the loopback stand-in that a reply's api_base names in a test, and is lent to
// that one command. It reports false for a reply whose token cannot be used for the link.
func cloneSource(ctx context.Context, link string, credentials func(context.Context) (*linkv1.GetPushTokenResponse, error)) (string, lender, bool) {
	slug, onGitHub := gitHubRepository(link)
	if !onGitHub || credentials == nil {
		return link, nil, true
	}
	callCtx, cancel := context.WithTimeout(ctx, cloneCredentialsLimit)
	reply, err := credentials(callCtx)
	cancel()
	if err != nil || reply == nil || reply.GetMachineCredentials() {
		// A server without the sign-in of 2026-12-07 refuses the call. The clone keeps the
		// machine's own keys, as before.
		return link, nil, true
	}
	token := reply.GetToken()
	if token == "" || !reply.GetExpiresAt().IsValid() || !reply.GetExpiresAt().AsTime().After(time.Now()) ||
		reply.GetRepository() != "" && !strings.EqualFold(reply.GetRepository(), slug) {
		return "", nil, false
	}
	source := "https://github.com/" + slug + ".git"
	if api, err := url.Parse(reply.GetApiBase()); err == nil && api.User == nil && loopbackHost(api.Hostname()) &&
		(api.Scheme == "http" || api.Scheme == "https") {
		source = api.Scheme + "://" + api.Host + "/" + slug + ".git"
	}
	return source, func(cmd *exec.Cmd) (func(), error) { return gitenv.LendToken(cmd, source, token) }, true
}

func loopbackHost(host string) bool { return host == "localhost" || net.ParseIP(host).IsLoopback() }
