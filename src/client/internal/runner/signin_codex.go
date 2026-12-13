package runner

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/unix"
	"google.golang.org/protobuf/types/known/timestamppb"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/registryhome"
)

// The sign-ins of Codex, stage 2, part 6, sprint B: rules 5, 18 to 20, 25 to 27, 33 and 50 to 58.
//
// A Codex sign-in is one ChatGPT account with one session for each machine. The client keeps this
// machine's session as auth.json in the folder sign-ins/codex/<sign-in id>/ of its state folder,
// with a file revision beside it. Each Codex agent runs with CODEX_HOME set to its own harness
// folder, which holds a config.toml with the one key cli_auth_credentials_store = "file", and the
// links auth.json and auth.lock to the session folder of its sign-in. The pinned Codex 0.172.0
// resolves the link auth.json before it saves a renewal, and it locks auth.lock in its home folder
// for the write (codex-rs/login/src/auth/storage.rs and storage_file.rs of rust-v0.172.0). Every
// agent of one sign-in on this machine therefore shares one session and one lock.
//
// When Codex renews the session, the client sends the new document with PutSignIn and the revision
// that it started from. The device sign-in runs the pinned app-server in a new harness folder and
// asks it for a device code with account/login/start.

const (
	// codexSignInsName and codexSessionsName are the folders sign-ins/codex of the state folder.
	codexSignInsName  = "sign-ins"
	codexSessionsName = "codex"
	codexAuthName     = "auth.json"
	codexLockName     = "auth.lock"
	codexRevisionName = "revision"
	codexConfigName   = "config.toml"
	// codexHomeConfig is the whole config.toml of a Codex harness folder: the sign-in lives in
	// auth.json, also on macOS, where Codex's default may use the keychain.
	codexHomeConfig = "cli_auth_credentials_store = \"file\"\n"
	codexKeyConfig  = "cli_auth_credentials_store = \"ephemeral\"\n"
	// codexSessionLimit is the largest session document.
	codexSessionLimit = 32768
	// codexSessionInterval is how often the client looks for a session that Codex renewed.
	codexSessionInterval = 15 * time.Second

	// codexDeviceHost is the host of the address that the pinned Codex 0.172.0 names for its device
	// sign-in: request_device_code in codex-rs/login/src/device_code_auth.rs returns the issuer's
	// /codex/device, and the default issuer of codex-rs/login/src/server.rs is
	// https://auth.openai.com. A pin update checks it again (rule 53).
	codexDeviceHost = "auth.openai.com"
	// codexDeviceLifetime is how long the pinned Codex polls for the owner's approval, the code's
	// lifetime (poll_for_token).
	codexDeviceLifetime = 15 * time.Minute
	// codexAddressLimit and codexCodeLimit bound the address and the code of SignInCode.
	codexAddressLimit = 512
	codexCodeLimit    = 32
	// codexCancelWait is how long the client waits for the answer of account/login/cancel.
	codexCancelWait = 2 * time.Second
)

var errCodexSession = errors.New("runner: the Codex session could not be kept")

// codexSessionsMu orders the writes of the session folders of this process: a start, a
// description and the search for renewals.
var codexSessionsMu sync.Mutex

// validSignInID accepts a lowercase UUID of 36 bytes, the only name of a session folder.
func validSignInID(id string) bool {
	if len(id) != 36 {
		return false
	}
	for i := range len(id) {
		c := id[i]
		switch i {
		case 8, 13, 18, 23:
			if c != '-' {
				return false
			}
		default:
			if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
				return false
			}
		}
	}
	return true
}

func codexSessionFolder(stateDir, signInID string) (string, error) {
	return signInHome(stateDir, codexHarness, signInID)
}

// codexSessionRecord is the content of the file revision: the session's revision on the server, and
// the digest of the document that has it. A file auth.json with another digest waits to be sent.
type codexSessionRecord struct {
	registry bool
	revision uint64
	digest   [32]byte
}

func readCodexSessionRecord(folder string) (codexSessionRecord, bool) {
	data, err := readPrivateFile(filepath.Join(folder, codexRevisionName), 128)
	if err != nil {
		return codexSessionRecord{}, false
	}
	revision, digest, ok := strings.Cut(strings.TrimSuffix(string(data), "\n"), " ")
	if !ok {
		return codexSessionRecord{}, false
	}
	digest, registry := strings.CutSuffix(digest, " registry")
	n, err := strconv.ParseUint(revision, 10, 64)
	raw, hexErr := hex.DecodeString(digest)
	if err != nil || hexErr != nil || len(raw) != 32 {
		return codexSessionRecord{}, false
	}
	return codexSessionRecord{revision: n, digest: [32]byte(raw), registry: registry}, true
}

func writeCodexSessionRecord(folder string, record codexSessionRecord) error {
	suffix := ""
	if record.registry {
		suffix = " registry"
	}
	text := fmt.Sprintf("%d %s%s\n", record.revision, hex.EncodeToString(record.digest[:]), suffix)
	return writePrivateFile(folder, codexRevisionName, []byte(text))
}

// readPrivateFile reads a regular file of at most limit bytes without following a link.
func readPrivateFile(path string, limit int64) ([]byte, error) {
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_CLOEXEC|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	file := os.NewFile(uintptr(fd), path)
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > limit {
		return nil, errCodexSession
	}
	data, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil || int64(len(data)) > limit {
		return nil, errCodexSession
	}
	return data, nil
}

// writePrivateFile replaces folder/name with data, mode 0600, through a new file and a rename, so
// that a reader sees the whole old or the whole new file.
func writePrivateFile(folder, name string, data []byte) error {
	file, err := os.CreateTemp(folder, "."+name+"-*")
	if err != nil {
		return errCodexSession
	}
	temporary := file.Name()
	_, writeErr := file.Write(data)
	if writeErr == nil {
		writeErr = file.Chmod(0o600)
	}
	if writeErr == nil {
		writeErr = file.Sync()
	}
	if err := file.Close(); writeErr == nil {
		writeErr = err
	}
	if writeErr == nil {
		writeErr = os.Rename(temporary, filepath.Join(folder, name))
	}
	if writeErr != nil {
		_ = os.Remove(temporary)
		return errCodexSession
	}
	return nil
}

// writeCodexSession keeps a document of the server as the session, with its revision. It also makes
// the empty lock file to which the agents' links auth.lock lead.
func writeCodexSession(folder string, document []byte, revision uint64) error {
	return writeProfileCodexSession(folder, document, revision, false)
}

func writeProfileCodexSession(folder string, document []byte, revision uint64, registry bool) error {
	lock, err := os.OpenFile(filepath.Join(folder, codexLockName), os.O_RDWR|os.O_CREATE|unix.O_NOFOLLOW, 0o600)
	if err != nil {
		return errCodexSession
	}
	_ = lock.Close()
	if err := writePrivateFile(folder, codexAuthName, document); err != nil {
		return err
	}
	return writeCodexSessionRecord(folder, codexSessionRecord{revision: revision, digest: sha256.Sum256(document), registry: registry})
}

// codexSessionSecrets checks a session document, one to 32,768 bytes of JSON whose object tokens
// holds access_token and refresh_token, and returns every secret of it for the output filter.
func codexSessionSecrets(document []byte) ([]string, bool) {
	if len(document) == 0 || len(document) > codexSessionLimit {
		return nil, false
	}
	var session struct {
		APIKey *string `json:"OPENAI_API_KEY"`
		Tokens *struct {
			IDToken      string `json:"id_token"`
			AccessToken  string `json:"access_token"`
			RefreshToken string `json:"refresh_token"`
		} `json:"tokens"`
	}
	if json.Unmarshal(document, &session) != nil || session.Tokens == nil ||
		session.Tokens.AccessToken == "" || session.Tokens.RefreshToken == "" {
		return nil, false
	}
	secrets := []string{session.Tokens.AccessToken, session.Tokens.RefreshToken}
	if session.Tokens.IDToken != "" {
		secrets = append(secrets, session.Tokens.IDToken)
	}
	if session.APIKey != nil && *session.APIKey != "" {
		secrets = append(secrets, *session.APIKey)
	}
	return secrets, true
}

// syncCodexSession fetches this machine's session of a Codex sign-in and returns its session
// folder. The client keeps its own file while the server's revision is not newer (rule 20), so that
// a renewal that waits to be sent is never overwritten by an older document. A sign-in that cannot
// be fetched, that the server refuses or whose material is not a session fails as signed out
// (rule 30). A context that ended keeps its own error.
func syncCodexSession(ctx context.Context, fetcher SignInFetcher, stateDir, signInID string) (string, error) {
	response, err := fetchSignIn(ctx, fetcher, signInID)
	if err != nil {
		return "", err
	}
	return cacheCodexSession(stateDir, signInID, response)
}

func cacheCodexSession(stateDir, signInID string, response *linkv1.GetSignInResponse) (string, error) {
	document, registry := nativeCodexDocument(response.GetSessionDocument())
	if _, ok := codexSessionSecrets(document); !ok {
		return "", acpSignedOut
	}
	codexSessionsMu.Lock()
	defer codexSessionsMu.Unlock()
	folder, err := codexSessionFolder(stateDir, signInID)
	if err != nil {
		return "", acpSetupFailed
	}
	record, recorded := readCodexSessionRecord(folder)
	// A newer delivery may have won the lock while this response was in
	// flight. Do not attach its credentials to a stale registry launch.
	if registry && recorded && response.GetRevision() < record.revision {
		return "", acpSetupFailed
	}
	_, fileErr := readPrivateFile(filepath.Join(folder, codexAuthName), codexSessionLimit)
	if recorded && fileErr == nil && response.GetRevision() <= record.revision {
		return folder, nil
	}
	if writeProfileCodexSession(folder, document, response.GetRevision(), registry) != nil {
		return "", acpSetupFailed
	}
	return folder, nil
}

const registryCodexAuth = ".codex/auth.json"

func nativeCodexDocument(data []byte) ([]byte, bool) {
	if doc, ok := registryhome.Decode(data); ok {
		if doc.Agent != "codex-acp" {
			return nil, false
		}
		return doc.Files[registryCodexAuth], true
	}
	return data, false
}

// prepareCodexHome writes the credential-store setting of a Codex harness folder. A subscription
// uses links to its session folder. A key uses the app-server's process-local store.
// The owner's folder itself never becomes the target of a link (rule 67).
func prepareCodexHome(home, session string, key bool) error {
	// Global instructions reach the start in its system prompt. Earlier starts can leave files
	// in the persistent home, so remove anything Codex would read as a global instruction file.
	for _, name := range []string{"AGENTS.md", "AGENTS.override.md"} {
		if os.RemoveAll(filepath.Join(home, name)) != nil {
			return errHarnessHome
		}
	}
	config := codexHomeConfig
	if key {
		config = codexKeyConfig
	}
	if writePrivateFile(home, codexConfigName, []byte(config)) != nil {
		return errHarnessHome
	}
	for _, name := range []string{codexAuthName, codexLockName} {
		path := filepath.Join(home, name)
		if session == "" {
			if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
				return errHarnessHome
			}
			continue
		}
		target := filepath.Join(session, name)
		if current, err := os.Readlink(path); err == nil && current == target {
			continue
		}
		temporary := filepath.Join(home, "."+name+"-link")
		_ = os.Remove(temporary)
		if os.Symlink(target, temporary) != nil {
			return errHarnessHome
		}
		if os.Rename(temporary, path) != nil {
			_ = os.Remove(temporary)
			return errHarnessHome
		}
	}
	return nil
}

// watchCodexSessions looks for renewed sessions until the runner stops (rule 19).
func (r *Runner) watchCodexSessions() {
	ticker := time.NewTicker(codexSessionInterval)
	defer ticker.Stop()
	for {
		select {
		case <-r.ctx.Done():
			return
		case <-ticker.C:
			r.sendRenewedCodexSessions(r.ctx)
			r.syncLiveClaudeProfiles(r.ctx)
		}
	}
}

// sendRenewedCodexSessions sends each session file that Codex rewrote with PutSignIn and the
// revision that the file started from. The filter learns the new tokens first (rule 33). When the
// server stored it, the file has the new revision. When the server has a newer revision, the client
// fetches that document and replaces its file. A call that fails is tried again on the next pass.
func (r *Runner) sendRenewedCodexSessions(ctx context.Context) {
	store, fetcher := r.opts.SignInStore, r.opts.SignIns
	if store == nil || fetcher == nil {
		return
	}
	entries, err := os.ReadDir(filepath.Join(r.opts.StateDir, codexSignInsName, codexSessionsName))
	if err != nil {
		return
	}
	for _, entry := range entries {
		if ctx.Err() != nil {
			return
		}
		if entry.IsDir() && validSignInID(entry.Name()) {
			r.sendRenewedCodexSession(ctx, store, fetcher, entry.Name())
		}
	}
}

func (r *Runner) sendRenewedCodexSession(ctx context.Context, store SignInStore, fetcher SignInFetcher, signInID string) {
	codexSessionsMu.Lock()
	defer codexSessionsMu.Unlock()
	folder := filepath.Join(r.opts.StateDir, codexSignInsName, codexSessionsName, signInID)
	record, ok := readCodexSessionRecord(folder)
	if !ok {
		return
	}
	document, err := readPrivateFile(filepath.Join(folder, codexAuthName), codexSessionLimit)
	if err != nil {
		return
	}
	digest := sha256.Sum256(document)
	if digest == record.digest {
		return
	}
	secrets, ok := codexSessionSecrets(document)
	if !ok {
		return
	}
	store.MaskSignIn(secrets...)
	if record.registry {
		saved, err := fetcher.GetSignIn(ctx, signInID)
		if err != nil {
			return
		}
		if saved.GetRevision() > record.revision {
			newer, registry := nativeCodexDocument(saved.GetSessionDocument())
			if _, valid := codexSessionSecrets(newer); valid && registry {
				_ = writeProfileCodexSession(folder, newer, saved.Revision, true)
			}
			return
		}
		if saved.GetRevision() != record.revision {
			return
		}
		doc, ok := registryhome.Decode(saved.GetSessionDocument())
		if !ok || doc.Agent != "codex-acp" || len(doc.Files[registryCodexAuth]) == 0 {
			return
		}
		doc.Files[registryCodexAuth] = document
		document, err = json.Marshal(doc)
		if err != nil || len(document) > registryhome.Limit {
			return
		}
	}
	response, err := store.PutSignIn(ctx, &linkv1.PutSignInRequest{
		SignInId: signInID, BaseRevision: record.revision,
		Document: &linkv1.PutSignInRequest_SessionDocument{SessionDocument: document},
	})
	switch {
	case err != nil:
		return
	case response.GetStored():
		_ = writeCodexSessionRecord(folder, codexSessionRecord{revision: response.GetRevision(), digest: digest, registry: record.registry})
	case response.GetRevision() > record.revision:
		// Another document is newer on the server, such as the session of a new device sign-in on
		// this machine (rule 58). It replaces the file.
		fetched, err := fetcher.GetSignIn(ctx, signInID)
		if err != nil || fetched.GetRevision() <= record.revision {
			return
		}
		if newer, registry := nativeCodexDocument(fetched.GetSessionDocument()); newer != nil {
			if _, ok := codexSessionSecrets(newer); ok {
				_ = writeProfileCodexSession(folder, newer, fetched.GetRevision(), registry)
			}
		}
	}
}

// validCodexSignInBegin accepts the attempts of Codex: the device sign-in, which "Sign in here" runs
// for Codex (rule 65), and the sign-in of an existing folder. The server offers Codex no terminal.
func validCodexSignInBegin(request *linkv1.BeginSignIn) bool {
	if request.GetHarness() != codexHarness || !validSignInID(request.GetSignInId()) || request.GetAttemptId() == "" {
		return false
	}
	switch request.GetMethod() {
	case linkv1.SignInMethod_SIGN_IN_METHOD_DEVICE_CODE:
		return request.LoginFolder == nil
	case linkv1.SignInMethod_SIGN_IN_METHOD_EXISTING_FOLDER:
		folder := request.GetLoginFolder()
		return request.LoginFolder == nil || filepath.IsAbs(folder) && filepath.Clean(folder) == folder
	default:
		return false
	}
}

// codexSignIn runs an attempt of a Codex sign-in.
func (r *Runner) codexSignIn(ctx context.Context, limit time.Duration, request *linkv1.BeginSignIn, emit SignInEmitter) (linkv1.SignInOutcome, string) {
	if request.GetMethod() == linkv1.SignInMethod_SIGN_IN_METHOD_EXISTING_FOLDER {
		return r.codexFolderSignIn(ctx, request), ""
	}
	return r.codexDeviceSignIn(ctx, limit, request, emit)
}

// codexDeviceSignIn runs the pinned Codex app-server under the guard, in a new harness folder that
// goes with the attempt (rules 27 and 52), and signs it in with a device code. It reports the
// address and the code in SignInCode (rule 54). After the app-server reported the completed sign-in,
// the client reads auth.json of the harness folder, makes the filter mask its tokens, stores it with
// PutSignIn and the attempt (rule 55), and keeps it as this machine's session (rule 58).
func (r *Runner) codexDeviceSignIn(ctx context.Context, limit time.Duration, request *linkv1.BeginSignIn, emit SignInEmitter) (linkv1.SignInOutcome, string) {
	launch, ok := r.codexAppServerLaunch(ctx)
	if !ok {
		return linkv1.SignInOutcome_SIGN_IN_OUTCOME_HARNESS_MISSING, ""
	}
	start := r.opts.StartGuard
	if start == nil {
		start = startGuard
	}
	var home string
	d := describer{
		harness: codexHarness, stateDir: r.opts.StateDir, helper: r.opts.HelperExecutable, env: r.opts.Env,
		filter: r.opts.Filter, startupLimit: r.opts.GuardStartupLimit,
		start: func(ctx context.Context, spec guardSpec) (*guardProcess, error) {
			if spec.Launch.SignIn != nil {
				home = spec.Launch.SignIn.Home
			}
			return start(ctx, spec)
		},
	}
	expires := time.Now().Add(min(limit, codexDeviceLifetime))
	if deadline, ok := ctx.Deadline(); ok && deadline.Before(expires) {
		expires = deadline
	}
	outcome := linkv1.SignInOutcome_SIGN_IN_OUTCOME_OTHER
	var message string
	err := d.guarded(ctx, launch, limit, func(ctx context.Context, process *guardProcess, _ *os.File) error {
		shown := func(address, code string) error {
			_, err := emit(ctx, &linkv1.Event{HappenedAt: timestamppb.Now(), Report: &linkv1.Event_SignInCode{
				SignInCode: &linkv1.SignInCode{
					AttemptId: request.GetAttemptId(), VerificationUrl: address, UserCode: code,
					ExpiresAt: timestamppb.New(expires),
				},
			}})
			return err
		}
		login := codexDeviceLogin(ctx, process, shown)
		message = login.message
		if !login.success || home == "" {
			return nil
		}
		outcome = r.storeCodexAttempt(ctx, request, filepath.Join(home, codexAuthName), false)
		return nil
	})
	if errors.Is(err, errGuardAdapter) {
		return linkv1.SignInOutcome_SIGN_IN_OUTCOME_HARNESS_MISSING, ""
	}
	return outcome, message
}

// codexAppServerLaunch returns the launch of the pinned Codex app-server, or false when Codex is
// not installed.
func (r *Runner) codexAppServerLaunch(ctx context.Context) (adapterLaunch, bool) {
	var launch adapterLaunch
	var err error
	switch {
	case r.opts.Launch != nil:
		launch, err = r.opts.Launch(ctx, "", &linkv1.StartAgent{Harness: codexHarness})
	case r.resolver(codexHarness) != nil:
		launch, err = r.resolver(codexHarness)(ctx, false)
	default:
		return adapterLaunch{}, false
	}
	if err != nil || launch.Harness != codexHarness {
		return adapterLaunch{}, false
	}
	return codexUsageLaunch(launch)
}

// codexFolderSignIn takes the sign-in that a Codex login folder already holds: the owner's .codex
// in the home folder, or the folder that the attempt names (rule 66). The client reads auth.json
// once and keeps it as this machine's session.
func (r *Runner) codexFolderSignIn(ctx context.Context, request *linkv1.BeginSignIn) linkv1.SignInOutcome {
	folder := request.GetLoginFolder()
	if request.LoginFolder == nil {
		env := r.opts.Env
		if env == nil {
			env = os.Environ()
		}
		home := environmentValue(env, "HOME")
		if !filepath.IsAbs(home) {
			return linkv1.SignInOutcome_SIGN_IN_OUTCOME_OTHER
		}
		folder = filepath.Join(home, ".codex")
	}
	return r.storeCodexAttempt(ctx, request, filepath.Join(folder, codexAuthName), true)
}

// storeCodexAttempt reads a session document, makes the filter mask it, stores it with PutSignIn
// and the attempt, and keeps it as this machine's session with the server's revision. An owner's
// file may be a link, as dotfiles often are.
func (r *Runner) storeCodexAttempt(ctx context.Context, request *linkv1.BeginSignIn, path string, followLink bool) linkv1.SignInOutcome {
	var document []byte
	var err error
	if followLink {
		if resolved, resolveErr := filepath.EvalSymlinks(path); resolveErr == nil {
			path = resolved
		}
	}
	document, err = readPrivateFile(path, codexSessionLimit)
	if err != nil {
		return linkv1.SignInOutcome_SIGN_IN_OUTCOME_OTHER
	}
	secrets, ok := codexSessionSecrets(document)
	if !ok {
		return linkv1.SignInOutcome_SIGN_IN_OUTCOME_OTHER
	}
	r.opts.SignInStore.MaskSignIn(secrets...)
	attempt := request.GetAttemptId()
	response, err := r.opts.SignInStore.PutSignIn(ctx, &linkv1.PutSignInRequest{
		SignInId: request.GetSignInId(), AttemptId: &attempt,
		Document: &linkv1.PutSignInRequest_SessionDocument{SessionDocument: document},
	})
	if err != nil || !response.GetStored() {
		return linkv1.SignInOutcome_SIGN_IN_OUTCOME_OTHER
	}
	codexSessionsMu.Lock()
	defer codexSessionsMu.Unlock()
	if folder, err := codexSessionFolder(r.opts.StateDir, request.GetSignInId()); err == nil {
		// The server holds the session. A machine that could not keep it fetches it at its next start.
		_ = writeCodexSession(folder, document, response.GetRevision())
	}
	return linkv1.SignInOutcome_SIGN_IN_OUTCOME_SIGNED_IN
}

type codexLoginResult struct {
	success bool
	message string
}

func codexLoginError(raw json.RawMessage) codexLoginResult {
	var failure struct {
		Message string `json:"message"`
	}
	if json.Unmarshal(raw, &failure) == nil && len(failure.Message) <= DiagnosticMessageLimit {
		return codexLoginResult{message: failure.Message}
	}
	return codexLoginResult{}
}

// codexDeviceLogin runs the device sign-in on a started app-server. It initializes the app-server,
// sends account/login/start with the type chatgptDeviceCode, hands the address and the code to
// shown, and waits for account/login/completed of that login. When the context ends first, it
// sends account/login/cancel (rule 56). The caller screens the diagnostic before reporting it.
func codexDeviceLogin(ctx context.Context, process *guardProcess, shown func(address, code string) error) codexLoginResult {
	lines := make(chan []byte)
	reading, stopReading := context.WithCancel(context.WithoutCancel(ctx))
	defer stopReading()
	go func() {
		defer close(lines)
		reader := usageLines{reader: process.Output}
		for {
			line, err := reader.next()
			if err != nil {
				return
			}
			select {
			case lines <- line:
			case <-reading.Done():
				return
			}
		}
	}()
	send := func(message any) bool {
		frame, err := json.Marshal(message)
		if err != nil {
			return false
		}
		_, err = process.Input.Write(append(frame, '\n'))
		return err == nil
	}
	if !send(map[string]any{"id": 1, "method": "initialize", "params": map[string]any{
		"clientInfo": map[string]any{"name": "lgtm_studio", "title": nil, "version": "1"},
	}}) {
		return codexLoginResult{}
	}

	var loginID string
	completed := map[string]codexLoginResult{}
	sentStart := false
	for {
		var line []byte
		var open bool
		select {
		case <-ctx.Done():
			if loginID != "" {
				cancelCodexLogin(send, lines, loginID)
			}
			return codexLoginResult{}
		case line, open = <-lines:
			if !open {
				return codexLoginResult{}
			}
		}
		var frame struct {
			ID     *int            `json:"id"`
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
			Result json.RawMessage `json:"result"`
			Error  json.RawMessage `json:"error"`
		}
		if json.Unmarshal(line, &frame) != nil {
			continue
		}
		switch {
		case frame.Method == "account/login/completed":
			var done struct {
				LoginID *string `json:"loginId"`
				Success bool    `json:"success"`
				Error   string  `json:"error"`
			}
			if json.Unmarshal(frame.Params, &done) != nil || done.LoginID == nil {
				continue
			}
			result := codexLoginResult{success: done.Success}
			if !done.Success && len(done.Error) <= DiagnosticMessageLimit {
				result.message = done.Error
			}
			if loginID != "" {
				if *done.LoginID == loginID {
					return result
				}
				continue
			}
			// A completion may arrive before the answer that names its login.
			completed[*done.LoginID] = result
		case frame.Method != "" || frame.ID == nil:
		case *frame.ID == 1 && !sentStart:
			if len(frame.Error) != 0 {
				return codexLoginError(frame.Error)
			}
			if len(frame.Result) == 0 || !send(map[string]any{"method": "initialized"}) ||
				!send(map[string]any{"id": 2, "method": "account/login/start", "params": map[string]any{"type": "chatgptDeviceCode"}}) {
				return codexLoginResult{}
			}
			sentStart = true
		case *frame.ID == 2 && sentStart && loginID == "":
			var started struct {
				Type            string `json:"type"`
				LoginID         string `json:"loginId"`
				VerificationURL string `json:"verificationUrl"`
				UserCode        string `json:"userCode"`
			}
			if len(frame.Error) != 0 {
				return codexLoginError(frame.Error)
			}
			if json.Unmarshal(frame.Result, &started) != nil ||
				started.Type != "chatgptDeviceCode" || started.LoginID == "" {
				return codexLoginResult{}
			}
			loginID = started.LoginID
			if !validCodexDeviceAddress(started.VerificationURL) || !validCodexUserCode(started.UserCode) ||
				shown(started.VerificationURL, started.UserCode) != nil {
				cancelCodexLogin(send, lines, loginID)
				return codexLoginResult{}
			}
			if success, ok := completed[loginID]; ok {
				return success
			}
		}
	}
}

// cancelCodexLogin sends account/login/cancel and waits a moment for its answer, so that the
// app-server ends its polling before the guard ends its group.
func cancelCodexLogin(send func(any) bool, lines <-chan []byte, loginID string) {
	if !send(map[string]any{"id": 3, "method": "account/login/cancel", "params": map[string]any{"loginId": loginID}}) {
		return
	}
	timer := time.NewTimer(codexCancelWait)
	defer timer.Stop()
	for {
		select {
		case <-timer.C:
			return
		case line, open := <-lines:
			if !open {
				return
			}
			var frame struct {
				ID *int `json:"id"`
			}
			if json.Unmarshal(line, &frame) == nil && frame.ID != nil && *frame.ID == 3 {
				return
			}
		}
	}
}

// validCodexDeviceAddress accepts an https address of at most 512 bytes on the host of the pinned
// Codex's device sign-in, without a user or a port (rule 53).
func validCodexDeviceAddress(address string) bool {
	if address == "" || len(address) > codexAddressLimit {
		return false
	}
	parsed, err := url.Parse(address)
	return err == nil && parsed.Scheme == "https" && parsed.User == nil && parsed.Host == codexDeviceHost &&
		parsed.Opaque == "" && !bytes.ContainsAny([]byte(address), " \t\r\n")
}

// validCodexUserCode accepts one to 32 letters, digits and dashes.
func validCodexUserCode(code string) bool {
	if code == "" || len(code) > codexCodeLimit {
		return false
	}
	for i := range len(code) {
		c := code[i]
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == '-') {
			return false
		}
	}
	return true
}
