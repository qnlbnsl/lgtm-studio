package runner

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	"connectrpc.com/connect"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"golang.org/x/sys/unix"
)

const (
	antigravityPairLimit     = 24000
	antigravityDocumentLimit = 32768
	antigravityToken         = antigravityProfileDir + "/antigravity-oauth-token"
	antigravityScope         = "antigravity/credential-user-scope"
)

type antigravityPair struct{ token, scope []byte }

func (p antigravityPair) valid() bool {
	return len(p.token) > 0 && len(p.token)+len(p.scope) <= antigravityPairLimit
}

func (p antigravityPair) document() []byte {
	if len(p.scope) == 0 {
		// Distinguish a verified file-storage account from an incomplete legacy pair.
		encoded, _ := json.Marshal(struct {
			Token []byte `json:"file_oauth_token"`
		}{p.token})
		return encoded
	}
	encoded, _ := json.Marshal(struct {
		Token []byte `json:"oauth_token"`
		Scope []byte `json:"credential_user_scope"`
	}{p.token, p.scope})
	return encoded
}

func decodeAntigravityPair(document []byte) (antigravityPair, bool) {
	var pair antigravityPair
	if len(document) == 0 || len(document) > antigravityDocumentLimit {
		return pair, false
	}
	decoder := json.NewDecoder(bytes.NewReader(document))
	if token, err := decoder.Token(); err != nil || token != json.Delim('{') {
		return pair, false
	}
	fileStorage := false
	for decoder.More() {
		key, err := decoder.Token()
		if err != nil {
			return pair, false
		}
		var target *[]byte
		switch key {
		case "file_oauth_token":
			fileStorage = true
			target = &pair.token
		case "oauth_token":
			target = &pair.token
		case "credential_user_scope":
			target = &pair.scope
		default:
			return pair, false
		}
		var value string
		if *target != nil || decoder.Decode(&value) != nil || value == "" {
			return pair, false
		}
		decoded, err := base64.StdEncoding.Strict().DecodeString(value)
		if err != nil || base64.StdEncoding.EncodeToString(decoded) != value {
			return pair, false
		}
		*target = decoded
	}
	_, end := decoder.Token()
	_, trailing := decoder.Token()
	return pair, end == nil && trailing == io.EOF && pair.valid() && (fileStorage == (pair.scope == nil))
}

func antigravityFileSecrets(data []byte) []string {
	if len(data) == 0 {
		return nil
	}
	values := []string{string(data), base64.StdEncoding.EncodeToString(data)}
	// Opaque vendor files can contain JSON. Mask string leaves as well as whole files
	// so diagnostics that print only a field cannot expose its value.
	var decoded any
	if json.Unmarshal(data, &decoded) != nil {
		if line := strings.TrimSpace(string(data)); line != string(data) {
			values = append(values, line)
		}
		return values
	}
	var visit func(any)
	visit = func(value any) {
		switch value := value.(type) {
		case string:
			if value != "" {
				values = append(values, value)
			}
		case map[string]any:
			for _, item := range value {
				visit(item)
			}
		case []any:
			for _, item := range value {
				visit(item)
			}
		}
	}
	visit(decoded)
	return values
}

// AntigravitySessionSecrets validates the paired handoff and returns filter inputs.
func AntigravitySessionSecrets(document []byte) ([]string, bool) {
	pair, ok := decodeAntigravityPair(document)
	if !ok {
		return nil, false
	}
	return append(append([]string{string(document)}, antigravityFileSecrets(pair.token)...), antigravityFileSecrets(pair.scope)...), true
}

// openAntigravityPath traverses each component with links disabled, including the final
// credential folder. Both the terminal capture and the explicit import use this path.
func openAntigravityPath(path string) (*os.File, error) {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return nil, errHarnessHome
	}
	const flags = unix.O_RDONLY | unix.O_DIRECTORY | unix.O_NOFOLLOW | unix.O_CLOEXEC
	fd, err := unix.Open("/", flags, 0)
	if err != nil {
		return nil, err
	}
	for _, part := range strings.Split(strings.TrimPrefix(path, "/"), "/") {
		next, err := unix.Openat(fd, part, flags, 0)
		_ = unix.Close(fd)
		if err != nil {
			return nil, err
		}
		fd = next
	}
	return os.NewFile(uintptr(fd), path), nil
}

func readAntigravityFile(path string) ([]byte, error) {
	dir, err := openAntigravityPath(filepath.Dir(path))
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	return readCredentialCache(dir, filepath.Base(path), antigravityPairLimit)
}

func antigravityConfigHome(home string) string {
	if runtime.GOOS == "darwin" {
		return filepath.Join(home, "Library", "Application Support")
	}
	return filepath.Join(home, ".config")
}

func readAntigravityPair(home, xdg string) (antigravityPair, error) {
	token, tokenErr := readAntigravityFile(filepath.Join(home, antigravityToken))
	scope, scopeErr := readAntigravityFile(filepath.Join(xdg, antigravityScope))
	pair := antigravityPair{token, scope}
	if tokenErr != nil || (scopeErr != nil && !errors.Is(scopeErr, os.ErrNotExist)) || (scopeErr == nil && len(scope) == 0) || !pair.valid() {
		return antigravityPair{}, errHarnessHome
	}
	return pair, nil
}

// Both files are checked before either write. Launch occurs only after both private
// renames and the revision record succeed.
func restoreAntigravityPair(home string, pair antigravityPair) error {
	if (len(pair.token) != 0 || len(pair.scope) != 0) && !pair.valid() {
		return errHarnessHome
	}
	token := filepath.Join(home, antigravityToken)
	scope := filepath.Join(antigravityConfigHome(home), antigravityScope)
	for _, path := range []string{token, scope} {
		if info, err := os.Lstat(path); err == nil {
			if !info.Mode().IsRegular() || info.Mode().Perm() != 0o600 {
				return errHarnessHome
			}
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	for _, item := range []struct {
		path string
		data []byte
	}{{token, pair.token}, {scope, pair.scope}} {
		if len(item.data) == 0 {
			if err := os.Remove(item.path); err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
			continue
		}
		dir, err := openAntigravityPath(filepath.Dir(item.path))
		if err != nil {
			return err
		}
		err = writeCredentialCache(dir, filepath.Base(item.path), item.data)
		dir.Close()
		if err != nil {
			return err
		}
	}
	return nil
}

type antigravityRevision struct {
	SignIn   string
	Revision uint64
	Digest   [32]byte
	Pending  [32]byte
	Stale    bool
}

func antigravityRevisionFolder(state string) string {
	return filepath.Join(state, codexSignInsName, antigravityHarness+"-profiles")
}

// The revision lock also serializes a keeper marking a boundary with its client's
// upload. The locked file has no contents and sits outside every agent profile.
func lockAntigravityRevisions(ctx context.Context, state string) (func(), error) {
	folder := antigravityRevisionFolder(state)
	for _, path := range []string{filepath.Dir(folder), folder} {
		if _, err := privateHarnessFolder(path); err != nil {
			return nil, err
		}
	}
	file, err := os.OpenFile(filepath.Join(folder, ".lock"), os.O_RDWR|os.O_CREATE|unix.O_NOFOLLOW, 0o600)
	if err != nil {
		return nil, err
	}
	if err := lockGuardLease(ctx, file); err != nil {
		_ = file.Close()
		return nil, err
	}
	return func() { _ = file.Close() }, nil
}

func readAntigravityRevision(state, home string) (antigravityRevision, bool) {
	var record antigravityRevision
	data, err := readPrivateFile(filepath.Join(antigravityRevisionFolder(state), filepath.Base(home)), 512)
	ok := err == nil && json.Unmarshal(data, &record) == nil && validSignInID(record.SignIn) && record.Revision != 0
	return record, ok
}

func writeAntigravityRevision(state, home string, record antigravityRevision) error {
	folder := antigravityRevisionFolder(state)
	for _, path := range []string{filepath.Dir(folder), folder} {
		if _, err := privateHarnessFolder(path); err != nil {
			return err
		}
	}
	data, err := json.Marshal(record)
	if err != nil {
		return err
	}
	dir, err := openAntigravityPath(folder)
	if err != nil {
		return err
	}
	defer dir.Close()
	return writeCredentialCache(dir, filepath.Base(home), data)
}

// prepareAntigravityHome restores a server revision into the given profile. An old pending
// change is submitted against its original base before the profile can be overwritten.
func prepareAntigravityHome(ctx context.Context, state string, signIn *harnessSignIn, fetcher SignInFetcher, store SignInStore) error {
	unlock, err := lockAntigravityRevisions(ctx, state)
	if err != nil {
		return err
	}
	defer unlock()
	home := signIn.Home
	if err := prepareAntigravityDirectories(home); err != nil {
		return err
	}
	if signIn.AntigravityRevision == 0 {
		if err := restoreAntigravityPair(home, antigravityPair{}); err != nil {
			return err
		}
		return removeAntigravityRevision(state, home)
	}
	if old, ok := readAntigravityRevision(state, home); ok && old.SignIn == signIn.AntigravitySignIn && !renewAntigravityLocked(ctx, state, home, store, fetcher) {
		return acpSignedOut
	}
	pair, valid := decodeAntigravityPair(signIn.AntigravityDocument)
	if !valid {
		return acpSignedOut
	}
	required := signIn.AntigravityRevision
	current, found := readAntigravityRevision(state, home)
	stale := found && current.SignIn == signIn.AntigravitySignIn && current.Stale
	if found && current.SignIn == signIn.AntigravitySignIn {
		required = max(required, current.Revision)
	}
	if latest, ok := readCodexSessionRecord(antigravityMachineHome(state, signIn.AntigravitySignIn)); ok {
		required = max(required, latest.revision)
	}
	if required > signIn.AntigravityRevision || stale {
		newer, err := fetchSignIn(ctx, fetcher, signIn.AntigravitySignIn)
		if err != nil {
			return err
		}
		pair, valid = decodeAntigravityPair(profileSession(antigravityHarness, newer.GetSessionDocument()))
		if !valid || newer.GetRevision() < required {
			return acpSignedOut
		}
		signIn.AntigravityRevision = newer.GetRevision()
		signIn.AntigravityDocument = profileSession(antigravityHarness, newer.GetSessionDocument())
	}
	if err := cacheAntigravityMachinePair(state, signIn.AntigravitySignIn, signIn.AntigravityRevision, pair); err != nil {
		return err
	}
	if err := restoreAntigravityPair(home, pair); err != nil {
		return err
	}
	return writeAntigravityRevision(state, home, antigravityRevision{
		SignIn: signIn.AntigravitySignIn, Revision: signIn.AntigravityRevision, Digest: sha256.Sum256(pair.document()),
	})
}

func removeAntigravityRevision(state, home string) error {
	err := os.Remove(filepath.Join(antigravityRevisionFolder(state), filepath.Base(home)))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

// noteAntigravityChange records a stable complete pair at a turn or process boundary.
// A keeper only records the digest. The linked client submits the pair.
func noteAntigravityChange(state, home string) {
	if home == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	unlock, err := lockAntigravityRevisions(ctx, state)
	if err != nil {
		return
	}
	defer unlock()
	record, ok := readAntigravityRevision(state, home)
	if !ok || record.Stale {
		return
	}
	pair, err := readAntigravityPair(home, antigravityConfigHome(home))
	if err != nil {
		return
	}
	digest := sha256.Sum256(pair.document())
	if digest != record.Digest {
		if again, err := readAntigravityPair(home, antigravityConfigHome(home)); err == nil &&
			digest == sha256.Sum256(again.document()) {
			record.Pending = digest
			_ = writeAntigravityRevision(state, home, record)
		}
	}
}

func renewAntigravityLocked(ctx context.Context, state, home string, store SignInStore, fetcher SignInFetcher) bool {
	record, ok := readAntigravityRevision(state, home)
	if !ok || record.Pending == ([32]byte{}) {
		return true
	}
	pair, err := readAntigravityPair(home, antigravityConfigHome(home))
	document := pair.document()
	if err != nil || sha256.Sum256(document) != record.Pending {
		record.Stale, record.Pending = true, [32]byte{}
		return writeAntigravityRevision(state, home, record) == nil
	}
	if store == nil {
		return false
	}
	values, _ := AntigravitySessionSecrets(document)
	store.MaskSignIn(values...)
	reply, err := publishProfileSession(ctx, fetcher, store, antigravityHarness, record.SignIn, record.Revision, document)
	switch connect.CodeOf(err) {
	case connect.CodeFailedPrecondition, connect.CodeNotFound, connect.CodePermissionDenied:
		record.Stale, record.Pending = true, [32]byte{}
		return writeAntigravityRevision(state, home, record) == nil
	}
	if err != nil || reply.GetRevision() < record.Revision {
		return false
	}
	if reply.GetStored() {
		if err := cacheAntigravityMachinePair(state, record.SignIn, reply.GetRevision(), pair); err != nil {
			return false
		}
		record.Digest, record.Pending, record.Revision = record.Pending, [32]byte{}, reply.GetRevision()
		return writeAntigravityRevision(state, home, record) == nil
	}
	if reply.GetRevision() > record.Revision {
		// Keep the old local base as evidence of the conflict. A start must fetch
		// the server's newer pair and must never promote the rejected local bytes.
		newer, err := fetchSignIn(ctx, fetcher, record.SignIn)
		if err != nil || newer.GetRevision() < reply.GetRevision() {
			return false
		}
		pair, ok := decodeAntigravityPair(profileSession(antigravityHarness, newer.GetSessionDocument()))
		if !ok || cacheAntigravityMachinePair(state, record.SignIn, newer.GetRevision(), pair) != nil {
			return false
		}
		record.Digest, record.Pending, record.Stale = record.Pending, [32]byte{}, true
		return writeAntigravityRevision(state, home, record) == nil
	}
	return false
}

func (r *Runner) watchAntigravitySessions() {
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		select {
		case <-r.ctx.Done():
			return
		case <-tick.C:
			entries, _ := os.ReadDir(antigravityRevisionFolder(r.opts.StateDir))
			for _, entry := range entries {
				if entry.IsDir() || !harnessHomeAgent(entry.Name()) && !strings.HasPrefix(entry.Name(), "describe-") {
					continue
				}
				home := filepath.Join(r.opts.StateDir, harnessHomesName, entry.Name())
				ctx, cancel := context.WithTimeout(r.ctx, 3*time.Second)
				unlock, err := lockAntigravityRevisions(ctx, r.opts.StateDir)
				if err != nil {
					cancel()
					continue
				}
				record, recorded := readAntigravityRevision(r.opts.StateDir, home)
				if recorded && record.Pending != ([32]byte{}) && renewAntigravityLocked(ctx, r.opts.StateDir, home, r.opts.SignInStore, r.opts.SignIns) &&
					strings.HasPrefix(entry.Name(), "describe-") {
					_ = removeAntigravityRevision(r.opts.StateDir, home)
					_ = os.RemoveAll(home)
				}
				unlock()
				cancel()
			}
		}
	}
}

// AntigravityProfileSecrets reads only the client's private copies, never the host login.
func AntigravityProfileSecrets(state string) ([]string, error) {
	root := filepath.Join(state, harnessHomesName)
	entries, err := os.ReadDir(root)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if errors.Is(err, unix.ENOTDIR) {
		// An unusable state path cannot hold profiles. Leave its diagnosis to state.Open.
		info, stateErr := os.Stat(filepath.Dir(root))
		if errors.Is(stateErr, unix.ENOTDIR) || stateErr == nil && !info.IsDir() {
			return nil, nil
		}
	}
	if err != nil {
		return nil, err
	}
	var values []string
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		home := filepath.Join(root, entry.Name())
		values = append(values, readAntigravitySecrets(home)...)

	}
	return values, nil
}

func readAntigravitySecrets(home string) []string {
	var values []string
	if home != "" {
		for _, file := range []string{filepath.Join(home, antigravityToken), filepath.Join(antigravityConfigHome(home), antigravityScope)} {
			if data, err := readAntigravityFile(file); err == nil {
				values = append(values, antigravityFileSecrets(data)...)
			}
		}
	}
	return values
}

var antigravityLoginURL = regexp.MustCompile(`https://[^[:space:]<>"'\x1b]+`)

// antigravityAuthorizationLink recognizes the Google authorization endpoint and excludes
// callback parameters that carry credentials.
func antigravityAuthorizationLink(line []byte) string {
	for _, candidate := range antigravityLoginURL.FindAll(line, -1) {
		link, err := url.Parse(string(candidate))
		if err != nil || link.User != nil || link.Port() != "" || link.Fragment != "" {
			continue
		}
		if link.Hostname() != "accounts.google.com" || link.Path != "/o/oauth2/v2/auth" && link.Path != "/o/oauth2/auth" {
			continue
		}
		query, err := url.ParseQuery(link.RawQuery)
		if err == nil && query.Get("response_type") == "code" && !query.Has("code") &&
			!query.Has("access_token") && !query.Has("refresh_token") {
			return link.String()
		}
	}
	return ""
}

func (c *signInConversation) runAntigravity(ctx context.Context, home string) {
	stream := c.runner.opts.Filter.NewText()
	mask := keeperText{filter: &c.code}
	addresses := terminalSignInAddress{accept: completeAntigravityAddress}
	sent := false
	pieces := c.startIO(ctx)
	for {
		var piece []byte
		var open bool
		select {
		case <-ctx.Done():
			return
		case piece, open = <-pieces:
		}
		secrets := readAntigravitySecrets(home)
		c.runner.opts.SignInStore.MaskSignIn(secrets...)
		c.code.add(stringBytes(secrets))
		text := stream.Push(piece)
		if !open {
			text += stream.Flush()
		}
		text = mask.Push([]byte(text))
		if !open {
			text += mask.Flush()
		}
		var address string
		if !sent {
			address = addresses.push(text)
			if address != "" {
				// Joining terminal wraps can bring the pieces of a masked value together.
				addressStream := c.runner.opts.Filter.NewText()
				if addressStream.Push([]byte(address))+addressStream.Flush() != address ||
					c.code.mask(address, true) != address || strings.Contains(address, keeperRedacted) {
					address = ""
				}
				sent = address != ""
			}
		}
		c.relay.sendOutput(ctx, text, address)
		if !open {
			return
		}
	}
}

func (r *Runner) importAntigravitySignIn(ctx context.Context, request *linkv1.BeginSignIn) linkv1.SignInOutcome {
	if r.opts.Launch == nil {
		resolve := r.resolver(antigravityHarness)
		if resolve == nil {
			return linkv1.SignInOutcome_SIGN_IN_OUTCOME_HARNESS_MISSING
		}
		launch, err := resolve(ctx, false)
		if err != nil || launch.AntigravityAuth&antigravityGoogleFiles == 0 {
			return linkv1.SignInOutcome_SIGN_IN_OUTCOME_HARNESS_MISSING
		}
	}
	home, xdg := request.GetLoginFolder(), ""
	if home == "" {
		env := r.opts.Env
		if env == nil {
			env = os.Environ()
		}
		home = environmentValue(env, "HOME")
		xdg = r.opts.AntigravityImportXDG
		if xdg == "" {
			xdg = environmentValue(env, "XDG_CONFIG_HOME")
		}
	}
	if xdg == "" || runtime.GOOS == "darwin" {
		xdg = antigravityConfigHome(home)
	}
	pair, err := readAntigravityPair(home, xdg)
	if err != nil {
		return linkv1.SignInOutcome_SIGN_IN_OUTCOME_OTHER
	}
	return r.verifyAntigravitySignIn(ctx, request, pair)
}

func (r *Runner) verifyAntigravitySignIn(ctx context.Context, request *linkv1.BeginSignIn, pair antigravityPair) linkv1.SignInOutcome {
	document := pair.document()
	values, valid := AntigravitySessionSecrets(document)
	if !valid {
		return linkv1.SignInOutcome_SIGN_IN_OUTCOME_OTHER
	}
	store := r.opts.SignInStore
	store.MaskSignIn(values...)
	resolve := r.resolver(antigravityHarness)
	if r.opts.Launch != nil {
		resolve = func(ctx context.Context, _ bool) (adapterLaunch, error) {
			return r.opts.Launch(ctx, "", &linkv1.StartAgent{Harness: antigravityHarness})
		}
	}
	if resolve == nil {
		return linkv1.SignInOutcome_SIGN_IN_OUTCOME_HARNESS_MISSING
	}
	d := describer{harness: antigravityHarness, stateDir: r.opts.StateDir, helper: r.opts.HelperExecutable,
		env: r.signInEnvironment(), start: r.opts.StartGuard, filter: r.opts.Filter,
		startupLimit: r.opts.GuardStartupLimit, resolve: resolve,
		signIn: &harnessSignIn{AntigravityDocument: document}}
	if description, err := d.probe(ctx); err != nil || !description.GetSignedIn() {
		return linkv1.SignInOutcome_SIGN_IN_OUTCOME_OTHER
	}
	attempt := request.GetAttemptId()
	reply, err := store.PutSignIn(ctx, &linkv1.PutSignInRequest{
		SignInId: request.GetSignInId(), AttemptId: &attempt,
		Document: &linkv1.PutSignInRequest_SessionDocument{SessionDocument: document},
	})
	if err != nil || !reply.GetStored() {
		return linkv1.SignInOutcome_SIGN_IN_OUTCOME_OTHER
	}
	if unlock, err := lockAntigravityRevisions(ctx, r.opts.StateDir); err == nil {
		_ = cacheAntigravityMachinePair(r.opts.StateDir, request.GetSignInId(), reply.GetRevision(), pair)
		unlock()
	}
	return linkv1.SignInOutcome_SIGN_IN_OUTCOME_SIGNED_IN
}

func (r *Runner) revokeAntigravityCopies(id string, revision uint64) error {
	ctx, cancel := context.WithTimeout(r.ctx, acpCleanupLimit)
	defer cancel()
	unlock, err := lockAntigravityRevisions(ctx, r.opts.StateDir)
	if err != nil {
		return err
	}
	defer unlock()
	machine := antigravityMachineHome(r.opts.StateDir, id)
	if saved, ok := readCodexSessionRecord(machine); ok && saved.revision <= revision {
		if err := os.RemoveAll(machine); err != nil {
			return err
		}
	}
	entries, err := os.ReadDir(antigravityRevisionFolder(r.opts.StateDir))
	if err != nil {
		return err
	}
	for _, entry := range entries {
		home := filepath.Join(r.opts.StateDir, harnessHomesName, entry.Name())
		record, ok := readAntigravityRevision(r.opts.StateDir, home)
		if ok && record.SignIn == id && record.Revision <= revision {
			record.Stale, record.Pending = true, [32]byte{}
			if err := writeAntigravityRevision(r.opts.StateDir, home, record); err != nil {
				return err
			}
		}
	}
	return nil
}

func antigravityMachineHome(state, id string) string {
	return filepath.Join(state, codexSignInsName, antigravityHarness, id)
}

// The local copy is used by keepers at turn boundaries. It contains the two files,
// and the revision marker is written only once the pair is installed and verified.
func cacheAntigravityMachinePair(state, id string, revision uint64, pair antigravityPair) error {
	if !validSignInID(id) || revision == 0 || !pair.valid() {
		return errHarnessHome
	}
	credentials, err := openSignInHome(state, claudeHarness, id)
	if err != nil {
		return err
	}
	revoked, err := revokedCredentialRevision(credentials)
	_ = credentials.Close()
	if err != nil {
		return err
	}
	if revision <= revoked {
		return acpSignedOut
	}
	home, err := signInHome(state, antigravityHarness, id)
	if err != nil {
		return err
	}
	record, valid := readCodexSessionRecord(home)
	if valid && record.revision > revision {
		return nil
	}
	digest := sha256.Sum256(pair.document())
	if valid && record.revision == revision {
		stored, err := readAntigravityPair(home, antigravityConfigHome(home))
		if err == nil && record.digest == sha256.Sum256(stored.document()) {
			if record.digest != digest {
				return acpSignedOut
			}
			return nil
		}
	}
	if err := prepareAntigravityDirectories(home); err != nil {
		return err
	}
	if err := restoreAntigravityPair(home, pair); err != nil {
		return err
	}
	return writeCodexSessionRecord(home, codexSessionRecord{revision: revision, digest: digest})
}

func newestAntigravityPair(state, home string) (antigravityRevision, antigravityPair, error) {
	record, ok := readAntigravityRevision(state, home)
	if !ok {
		return antigravityRevision{}, antigravityPair{}, nil
	}
	if record.Pending != ([32]byte{}) {
		// A changed local pair keeps its original base until the client uploads it.
		return antigravityRevision{}, antigravityPair{}, nil
	}
	machine := antigravityMachineHome(state, record.SignIn)
	newer, ok := readCodexSessionRecord(machine)
	if !ok || newer.revision <= record.Revision {
		if record.Stale {
			return antigravityRevision{}, antigravityPair{}, acpSignedOut
		}
		return antigravityRevision{}, antigravityPair{}, nil
	}
	pair, err := readAntigravityPair(machine, antigravityConfigHome(machine))
	if err != nil || sha256.Sum256(pair.document()) != newer.digest {
		return antigravityRevision{}, antigravityPair{}, acpSignedOut
	}
	return antigravityRevision{SignIn: record.SignIn, Revision: newer.revision, Digest: newer.digest}, pair, nil
}
