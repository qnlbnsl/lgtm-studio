package runner

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

const (
	credentialPrefix = "credentials-"
	credentialSuffix = ".json"
	revokedThrough   = "revoked-through"
)

// Fetches and revocations share this lock. The revocation marker survives a restart, so a
// delayed fetch can never re-create a removed revision.
var platformCredentialsMu sync.Mutex

func revokedCredentialRevision(dir credentialDirectory) (uint64, error) {
	data, err := dir.read(revokedThrough, 20)
	if errors.Is(err, os.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	return strconv.ParseUint(string(data), 10, 64)
}

func cachePlatformCredentials(state, id string, revision uint64, data []byte) (string, error) {
	platformCredentialsMu.Lock()
	defer platformCredentialsMu.Unlock()
	dir, err := openSignInHome(state, claudeHarness, id)
	if err != nil {
		return "", acpSetupFailed
	}
	defer dir.Close()
	revoked, err := revokedCredentialRevision(dir)
	if err != nil {
		return "", acpSetupFailed
	}
	if revision <= revoked {
		return "", acpSignedOut
	}
	if len(data) == 0 {
		return "", nil
	}
	name := credentialPrefix + strconv.FormatUint(revision, 10) + credentialSuffix
	switch current, err := dir.read(name, platformFileLimit); {
	case err == nil && bytes.Equal(current, data):
	case errors.Is(err, os.ErrNotExist):
		if dir.write(name, data) != nil {
			return "", acpSetupFailed
		}
	default:
		return "", acpSetupFailed
	}
	return filepath.Join(dir.Name(), name), nil
}

// DeleteSignInCredentials removes cached files and partial writes of the revoked revisions.
// Each newer revision has its own filename, so a delayed command cannot remove a new secret.
func (r *Runner) DeleteSignInCredentials(request *linkv1.DeleteSignInCredentials) linkv1.CommandOutcome {
	if request.GetHarness() != claudeHarness && request.GetHarness() != antigravityHarness || !validSignInID(request.GetSignInId()) || request.GetThroughRevision() == 0 {
		return actionFailed
	}
	if deletePlatformCredentials(r.opts.StateDir, request.GetSignInId(), request.GetThroughRevision()) != nil {
		return actionFailed
	}
	if request.GetHarness() == antigravityHarness && r.revokeAntigravityCopies(request.GetSignInId(), request.GetThroughRevision()) != nil {
		return actionFailed
	}
	return actionDone
}

func deletePlatformCredentials(state, id string, through uint64) error {
	platformCredentialsMu.Lock()
	defer platformCredentialsMu.Unlock()
	dir, err := openSignInHome(state, claudeHarness, id)
	if err != nil {
		return err
	}
	defer dir.Close()
	revoked, err := revokedCredentialRevision(dir)
	if err != nil {
		return err
	}
	if through > revoked {
		if err := dir.write(revokedThrough, []byte(strconv.FormatUint(through, 10))); err != nil {
			return err
		}
	}
	entries, err := dir.ReadDir(-1)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		name := entry.Name()
		if strings.HasPrefix(name, ".") && strings.HasSuffix(name, ".tmp") {
			name = strings.TrimSuffix(name[1:], ".tmp")
		}
		number, ok := strings.CutPrefix(name, credentialPrefix)
		if !ok {
			continue
		}
		number, ok = strings.CutSuffix(number, credentialSuffix)
		revision, err := strconv.ParseUint(number, 10, 64)
		if !ok || err != nil || revision > max(through, revoked) {
			continue
		}
		if err := dir.remove(entry.Name()); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return dir.Sync()
}
