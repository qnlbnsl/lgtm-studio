package agents

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/registryhome"
	"github.com/qnlbnsl/lgtm-studio/src/internal/platform"
)

// The sign-ins of a harness that the server holds, stage 2, part 6. The server keeps every sign-in,
// and a start or a description names one by its identifier. The runner fetches the secret with
// GetSignIn and hands it to the harness in its launch. Each agent runs in a harness folder of its
// own, so that neither the owner's settings nor the owner's sign-in nor the owner's history reach
// it, and its conversations stay out of the owner's history.

// harnessHomesName is the folder of the state folder that holds the harness folder of each agent,
// and of each description while it runs.
const harnessHomesName = "harness-homes"

// claudeTokenLimit is the longest token of a Claude Code sign-in.
const claudeTokenLimit = 4096

var errHarnessHome = errors.New("runner: the harness folder could not be made")

// harnessSignIn is the part of a launch that comes from the runner and never from the service's
// environment: the harness folder and the secret of the sign-in. The guard passes Home as
// CLAUDE_CONFIG_DIR to Claude Code and as CODEX_HOME to Codex, and ClaudeToken as
// CLAUDE_CODE_OAUTH_TOKEN. The token lives in memory and in the handoffs that pipes carry to a
// keeper and a guard. It is never written into a file, a journal or a log.
//
// APIKey and CloudEnv also travel through the pipes. CloudFile names the separately cached
// credential document that the sandbox exposes read-only.
//
// CodexSession is the machine's session folder of a Codex sign-in, sign-ins/codex/<sign-in id> in
// the state folder, to which the links auth.json and auth.lock of the harness folder lead
// (signin_codex.go). It holds no secret itself, and the sandbox shows it writable, so that a renewal
// of Codex reaches the shared session.
//
// The agent files of a start (agent_files.go, stage 2, part 10) add the rest of the launch that the
// runner gives a start's harness: AppliedFilesSHA256 identifies the files written into Home,
// Servers are the tool servers of its mcp.json in the form of session/new, Skills the names of its
// skills, which the start report may list, and Secrets the values of its secret references, which
// the guard passes in the harness's environment (start_secrets.go). The values live as the token
// does: in memory and in the handoffs that pipes carry.
type harnessSignIn struct {
	LocalCredential    *localCredential `json:",omitempty"`
	SignInID           string           `json:",omitempty"`
	CredentialRevision uint64           `json:",omitempty"`
	Home               string           `json:",omitempty"`
	// CredentialRevision remains the revision authorized by the launch policy.
	ClaudeLoginRevision uint64         `json:"-"`
	ClaudeSyncRevision  uint64         `json:"-"`
	ClaudeCredentials   []byte         `json:"-"`
	ClaudeToken         string         `json:",omitempty"`
	AntigravitySignIn   string         `json:",omitempty"`
	AntigravityRevision uint64         `json:",omitempty"`
	AntigravityDocument []byte         `json:"-"`
	CursorSession       string         `json:",omitempty"`
	CodexSession        string         `json:",omitempty"`
	APIKey              string         `json:",omitempty"`
	CloudEnv            []string       `json:",omitempty"`
	CloudFile           string         `json:",omitempty"`
	AppliedFilesSHA256  []byte         `json:",omitempty"`
	Servers             []acpMCPServer `json:",omitempty"`
	Skills              []string       `json:",omitempty"`
	Secrets             []startSecret  `json:",omitempty"`
}

// SignInFetcher is the link's caller of GetSignIn. The process gives the runner one that registers
// every secret it returns with the output filter before it returns it.
type SignInFetcher interface {
	GetSignIn(ctx context.Context, signInID string) (*linkv1.GetSignInResponse, error)
}

// signInHarness reports whether the harness needs its own private home.
// OpenCode uses that home for session history without a service sign-in.
func signInHarness(harness string) bool {
	return harness == claudeHarness || harness == codexHarness || harness == cursorHarness || harness == antigravityHarness || harness == openCodeHarness
}

// validClaudeToken accepts one to 4,096 bytes of printable ASCII without spaces.
func validClaudeToken(token string) bool {
	if token == "" || len(token) > claudeTokenLimit {
		return false
	}
	for i := range len(token) {
		if c := token[i]; c < 0x21 || c > 0x7e {
			return false
		}
	}
	return true
}

// harnessHomeAgent accepts an agent identifier as the name of a harness folder: at most 128
// letters, digits, dashes and underscores. The link admits only UUIDs, and a test may name an agent
// otherwise. A description's folder starts with "describe-", which no agent's folder does.
func harnessHomeAgent(agent string) bool {
	if agent == "" || len(agent) > 128 || strings.HasPrefix(agent, "describe-") {
		return false
	}
	for i := range len(agent) {
		c := agent[i]
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == '-' || c == '_') {
			return false
		}
	}
	return true
}

// privateHarnessFolder makes path with mode 0700 when it is missing, and accepts it only as a
// folder of this user with mode 0700 and not a link.
func privateHarnessFolder(path string) (string, error) {
	switch err := os.Mkdir(path, 0o700); {
	case err == nil:
		if os.Chmod(path, 0o700) != nil {
			return "", errHarnessHome
		}
	case !errors.Is(err, os.ErrExist):
		return "", errHarnessHome
	}
	if !isPrivateHarnessFolder(path) {
		return "", errHarnessHome
	}
	return path, nil
}

// hasManagedCodexHome keeps a Codex launch from falling back to the user's own home.
func hasManagedCodexHome(launch adapterLaunch) bool {
	if launch.Harness != codexHarness {
		return true
	}
	if launch.SignIn == nil || !cleanSandboxPath(launch.SignIn.Home) {
		return false
	}
	home := launch.SignIn.Home
	parent := filepath.Dir(home)
	if launch.Sandbox != nil && parent != filepath.Join(launch.Sandbox.StateFolder, harnessHomesName) {
		return false
	}
	return filepath.Base(parent) == harnessHomesName && isPrivateHarnessFolder(parent) && isPrivateHarnessFolder(home)
}

// harnessHomes returns the folder harness-homes of the state folder, made when it is missing.
func harnessHomes(stateDir string) (string, error) {
	if !filepath.IsAbs(stateDir) || filepath.Clean(stateDir) != stateDir {
		return "", errHarnessHome
	}
	return privateHarnessFolder(filepath.Join(stateDir, harnessHomesName))
}

// agentHarnessHome returns the harness folder of an agent, harness-homes/<agent id> in the state
// folder. The first start of the agent on this machine makes it. Every later start, a resume
// included, finds the same folder and the conversation in it, also after an update of the runner.
// The folder lives as long as the state folder. The runner writes nothing into it.
func agentHarnessHome(stateDir, agent string) (string, error) {
	if !harnessHomeAgent(agent) {
		return "", errHarnessHome
	}
	homes, err := harnessHomes(stateDir)
	if err != nil {
		return "", err
	}
	return privateHarnessFolder(filepath.Join(homes, agent))
}

// newDescriptionHome makes a new harness folder for one description or one reading of an account.
// The caller removes it when the work ends.
func newDescriptionHome(stateDir string) (string, error) {
	homes, err := harnessHomes(stateDir)
	if err != nil {
		return "", err
	}
	home, err := os.MkdirTemp(homes, "describe-")
	if err != nil {
		return "", errHarnessHome
	}
	return home, nil
}

func fetchSignIn(ctx context.Context, fetcher SignInFetcher, signInID string) (*linkv1.GetSignInResponse, error) {
	if fetcher == nil || !validSignInID(signInID) {
		return nil, acpSignedOut
	}
	response, err := fetcher.GetSignIn(ctx, signInID)
	if signInDiagnostic(err) != "" {
		return nil, err
	}
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		switch connect.CodeOf(err) {
		case connect.CodeUnavailable, connect.CodeDeadlineExceeded, connect.CodeResourceExhausted, connect.CodeCanceled, connect.CodeInternal:
			return nil, errSignInUnavailable
		}
		return nil, acpSignedOut
	}
	return response, nil
}

// prepareSignIn gives a start of a covered harness its harness folder and sign-in,
// before the check of its account and its launch. An agent supervisor inside a keeper takes both from the
// launch that its runner handed over.
func (r *Runner) prepareSignIn(ctx context.Context, l *lead, request *linkv1.StartAgent) linkv1.AgentReportReason {
	if r.opts.keeperCheckout != nil || !signInHarness(request.GetHarness()) {
		return startPrepared
	}
	signIn, err := r.leadSignIn(ctx, l, request)
	if detail := signInDiagnostic(err); detail != "" {
		l.preparationRefusal = detail
		return startupReason(acpSetupFailed)
	}
	if err != nil {
		return startupReason(err)
	}
	if request.RestoreSessionBackup {
		if r.opts.RestoreSession == nil || r.opts.RestoreSession(ctx, l.agent, l.id, request.Harness, request.GetResumeSessionId(), l.checkout.Path) != nil {
			return linkv1.AgentReportReason_AGENT_REPORT_REASON_SESSION_MISSING
		}
	}
	// The agent files reach the harness folder before the launch or the keeper (part 10, rule 24).
	if err := r.prepareAgentFiles(ctx, l, request, signIn); err != nil {
		return startupReason(err)
	}
	return startPrepared
}

// leadSignIn returns the sign-in of a start, which is fetched once for its lead. A start without a
// sign-in gets its harness folder without a token, so that it never runs with the machine's own
// sign-in or the owner's harness folder (rule 29); the harness then reports itself signed out.
func (r *Runner) leadSignIn(ctx context.Context, l *lead, request *linkv1.StartAgent) (harnessSignIn, error) {
	r.mu.Lock()
	held := l.signIn
	r.mu.Unlock()
	if held != nil {
		return *held, nil
	}
	homeID := request.GetAgentId()
	if request.GetGlobalChat() {
		homeID = globalChatKey(homeID, request.GetChatId())
	}
	home, err := agentHarnessHome(r.opts.StateDir, homeID)
	if err != nil {
		return harnessSignIn{}, acpSetupFailed
	}
	signIn := &harnessSignIn{Home: home}
	if request.Harness == openCodeHarness {
		credential, err := fetchLocalCredential(ctx, r.opts.StateDir, r.opts.SignIns)
		if err != nil {
			return harnessSignIn{}, err
		}
		signIn.LocalCredential = &credential
	}
	if request.SignInId != nil {
		fetched, err := fetchHarnessSignIn(ctx, r.opts.SignIns, r.opts.StateDir, request.GetHarness(), request.GetSignInId())
		if err != nil {
			return harnessSignIn{}, err
		}
		if revision := request.GetOwnerAccountRevision(); revision != 0 && !fetched.coversRevision(revision) {
			return harnessSignIn{}, errSignInStale
		}
		signIn = fetched
	}
	signIn.Home = home
	if request.GetHarness() == claudeHarness {
		if err := prepareClaudeCredentials(home, signIn.ClaudeCredentials); err != nil {
			return harnessSignIn{}, acpSetupFailed
		}
	}
	if request.GetHarness() == antigravityHarness {
		if err := prepareAntigravityHome(ctx, r.opts.StateDir, signIn, r.opts.SignIns, r.opts.SignInStore); err != nil {
			return harnessSignIn{}, err
		}
		signIn.AntigravityDocument = nil
	}
	if request.GetHarness() == codexHarness {
		// The runner writes the one setting of Codex and the links to the machine's session into the
		// agent's folder at every start, so that a resume with another sign-in finds its session
		// (rule 25). A start without a sign-in gets no links (rule 29).
		if prepareCodexHome(home, signIn.CodexSession, signIn.APIKey != "") != nil {
			return harnessSignIn{}, acpSetupFailed
		}
	}
	if request.GetHarness() == cursorHarness && prepareCursorHome(home, signIn.CursorSession) != nil {
		return harnessSignIn{}, acpSetupFailed
	}
	r.mu.Lock()
	if l.signIn == nil {
		l.signIn = signIn
	}
	signIn = l.signIn
	r.mu.Unlock()
	return *signIn, nil
}

// signInLaunch adds the start's sign-in to its launch. A launch inside a keeper already holds it.
func (r *Runner) signInLaunch(ctx context.Context, l *lead, request *linkv1.StartAgent, launch adapterLaunch) (adapterLaunch, error) {
	if r.opts.keeperCheckout == nil && signInHarness(request.GetHarness()) {
		signIn, err := r.leadSignIn(ctx, l, request)
		if err != nil {
			return adapterLaunch{}, err
		}
		if err := validatePolicyCredentials(request, &signIn); err != nil {
			return adapterLaunch{}, err
		}
		launch.SignIn = &signIn
		if launch.Harness == antigravityHarness && !launch.AntigravityAuth.allows(launch.SignIn) {
			return adapterLaunch{}, errAntigravityNotAdmitted
		}
	}
	// The keeper reuses the prepared home without fetching files. Never acknowledge an
	// unprepared launch or a handoff that carries another revision.
	var applied []byte
	if launch.SignIn != nil && launch.SignIn.Home != "" {
		applied = launch.SignIn.AppliedFilesSHA256
	}
	if !bytes.Equal(applied, request.GetFilesSha256()) {
		return adapterLaunch{}, errInstructionsMissing
	}
	return launch, nil
}

// accountSignIn returns the material of a start's sign-in for a reading of its account, which runs in
// a new harness folder of its own, as a description does.
func (r *Runner) accountSignIn(l *lead) *harnessSignIn {
	r.mu.Lock()
	defer r.mu.Unlock()
	if l.signIn == nil {
		return nil
	}
	signIn := l.signIn.material()
	return &signIn
}

// material copies the sign-in for a temporary harness home.
func (s *harnessSignIn) material() harnessSignIn {
	if s == nil {
		return harnessSignIn{}
	}
	return harnessSignIn{
		SignInID: s.SignInID, CredentialRevision: s.CredentialRevision, ClaudeLoginRevision: s.ClaudeLoginRevision,
		ClaudeToken: s.ClaudeToken, ClaudeCredentials: s.ClaudeCredentials, CodexSession: s.CodexSession, APIKey: s.APIKey,
		CloudEnv: s.CloudEnv, CloudFile: s.CloudFile, CursorSession: s.CursorSession,
		AntigravitySignIn: s.AntigravitySignIn, AntigravityRevision: s.AntigravityRevision, AntigravityDocument: s.AntigravityDocument,
	}
}

// fetchHarnessSignIn reads the material for a start or a description once, then prepares it for
// the selected harness.
func fetchHarnessSignIn(ctx context.Context, fetcher SignInFetcher, stateDir, harness, signInID string) (material *harnessSignIn, resultErr error) {
	response, err := fetchSignIn(ctx, fetcher, signInID)
	if err != nil {
		return nil, err
	}
	defer func() {
		if resultErr == nil && material != nil {
			material.SignInID = signInID
			material.CredentialRevision = response.GetRevision()
		}
	}()
	switch {
	case response.GetApiKey() != "" && validClaudeToken(response.GetApiKey()) && signInHarness(harness):
		return &harnessSignIn{APIKey: response.GetApiKey()}, nil
	case harness == claudeHarness && len(response.GetSessionDocument()) > 0:
		doc, ok := registryhome.Decode(response.GetSessionDocument())
		if _, _, valid := claudeCredentials(doc.Files[registryClaudeAuth]); !ok || doc.Agent != "claude-acp" || !valid {
			return nil, acpSignedOut
		}
		return &harnessSignIn{ClaudeCredentials: doc.Files[registryClaudeAuth], ClaudeLoginRevision: response.LoginRevision}, nil
	case harness == claudeHarness && validClaudeToken(response.GetClaudeToken()):
		return &harnessSignIn{ClaudeToken: response.GetClaudeToken()}, nil
	case (harness == claudeHarness || harness == antigravityHarness) && response.GetPlatform() != nil:
		return platformSignInForHarness(stateDir, signInID, response.GetRevision(), response.GetPlatform(), harness)
	case harness == antigravityHarness && response.GetRevision() != 0:
		document := profileSession(antigravityHarness, response.GetSessionDocument())
		if _, valid := decodeAntigravityPair(document); !valid {
			return nil, acpSignedOut
		}
		return &harnessSignIn{AntigravitySignIn: signInID, AntigravityRevision: response.GetRevision(),
			AntigravityDocument: document}, nil
	case harness == cursorHarness && len(response.GetSessionDocument()) != 0:
		folder, err := cacheCursorSession(stateDir, signInID, response)
		if err != nil {
			return nil, err
		}
		return &harnessSignIn{CursorSession: folder}, nil
	case harness == codexHarness && len(response.GetSessionDocument()) != 0:
		folder, err := cacheCodexSession(stateDir, signInID, response)
		if err != nil {
			return nil, err
		}
		return &harnessSignIn{CodexSession: folder}, nil
	}
	return nil, acpSignedOut
}

// describeSignIn fetches the sign-in that a description names. A description without one runs
// without a token in its new harness folder.
func (d *describer) describeSignIn(ctx context.Context, command *linkv1.DescribeHarness) (*harnessSignIn, error) {
	if !signInHarness(command.GetHarness()) || command.SignInId == nil {
		return nil, nil
	}
	signIn, err := fetchHarnessSignIn(ctx, d.signIns, d.stateDir, command.GetHarness(), command.GetSignInId())
	if err == nil && command.AccountRevision != 0 && command.AccountRevision != signIn.CredentialRevision {
		return nil, errSignInStale
	}
	return signIn, err
}

// withDescriptionHome gives a Claude Code launch of a description or of a reading of an account a
// new harness folder, with the token that the launch holds. The returned function removes the
// folder; keep says that the folder must stay, because its process group was not proven gone.
func (d *describer) withDescriptionHome(ctx context.Context, launch adapterLaunch) (adapterLaunch, func(keep bool), error) {
	if launch.Registry && launch.SignIn != nil && isPrivateHarnessFolder(launch.SignIn.Home) {
		return launch, func(bool) {}, nil
	}
	if launch.Harness != "" && !signInHarness(launch.Harness) {
		return launch, func(bool) {}, nil
	}
	home, err := newDescriptionHome(d.stateDir)
	if err != nil {
		return adapterLaunch{}, nil, err
	}
	signIn := launch.SignIn.material()
	signIn.Home = home
	// The pinned Claude adapter uses the default profile (an empty harness name).
	if (launch.Harness == "" || launch.Harness == claudeHarness) && prepareClaudeCredentials(home, signIn.ClaudeCredentials) != nil {
		_ = os.RemoveAll(home)
		return adapterLaunch{}, nil, errHarnessHome
	}
	if launch.Harness == codexHarness && prepareCodexHome(home, signIn.CodexSession, signIn.APIKey != "") != nil {
		_ = os.RemoveAll(home)
		return adapterLaunch{}, nil, errHarnessHome
	}
	launch.SignIn = &signIn
	if launch.Harness == antigravityHarness {
		if err := prepareAntigravityDirectories(home); err != nil {
			_ = os.RemoveAll(home)
			return adapterLaunch{}, nil, err
		}
		if len(signIn.AntigravityDocument) != 0 {
			if signIn.AntigravityRevision > 0 {
				if err := prepareAntigravityHome(ctx, d.stateDir, &signIn, d.signIns, d.signInStore); err != nil {
					_ = os.RemoveAll(home)
					return adapterLaunch{}, nil, err
				}
			} else {
				pair, valid := decodeAntigravityPair(signIn.AntigravityDocument)
				if !valid || restoreAntigravityPair(home, pair) != nil {
					_ = os.RemoveAll(home)
					return adapterLaunch{}, nil, errHarnessHome
				}
			}
		}
		signIn.AntigravityDocument = nil
	}
	if launch.Harness == cursorHarness && !cursorLoginLaunch(launch) &&
		(prepareCursorHome(home, signIn.CursorSession) != nil ||
			prepareCursorLaunch(launch, linkv1.PermissionLevel_PERMISSION_LEVEL_AUTOMATIC_REVIEW) != nil) {
		_ = os.RemoveAll(home)
		return adapterLaunch{}, nil, errHarnessHome
	}
	return launch, func(keep bool) {
		if !keep {
			_ = os.RemoveAll(home)
		}
	}, nil
}

// A native Claude profile receives only its credential file. Settings, hooks and
// other files from the login sandbox never become executable project configuration.
func prepareClaudeCredentials(home string, document []byte) error {
	const name = ".credentials.json"
	if len(document) > 0 {
		return writePrivateFile(home, name, document)
	}
	err := os.Remove(filepath.Join(home, name))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

const registryClaudeAuth = registryhome.ClaudeProfile

// Pull rotated access credentials for managed profiles. The old, runner-driven
// upload path applies only when connected to a server without renewal support.
func (r *Runner) syncLiveClaudeProfiles(ctx context.Context) {
	if r.opts.SignIns == nil || r.opts.SignInStore == nil {
		return
	}
	r.mu.Lock()
	active := map[*lead]*harnessSignIn{}
	for _, l := range r.leads {
		if !l.preparing && l.signIn != nil && len(l.signIn.ClaudeCredentials) > 0 {
			active[l] = l.signIn
		}
	}
	r.mu.Unlock()
	current := map[string]*harnessSignIn{}
	for l, account := range active {
		if account.ClaudeLoginRevision != 0 {
			session, ok := registryhome.ReadClaudeSession(account.ClaudeCredentials)
			if !ok || session.ExpiresAt <= 0 || session.ExpiresAt > time.Now().Add(2*time.Minute).UnixMilli() {
				continue
			}
			id := account.SignInID
			saved, fetched := current[id]
			if !fetched {
				saved, _ = fetchHarnessSignIn(ctx, r.opts.SignIns, r.opts.StateDir, claudeHarness, id)
				current[id] = saved
			}
			if saved == nil || saved.ClaudeLoginRevision != account.ClaudeLoginRevision ||
				saved.CredentialRevision <= max(account.ClaudeSyncRevision, account.CredentialRevision) {
				continue
			}
			r.mu.Lock()
			if r.leads[l.id] == l && !l.preparing && l.signIn == account && prepareClaudeCredentials(account.Home, saved.ClaudeCredentials) == nil {
				next := *account
				next.ClaudeCredentials, next.ClaudeSyncRevision = saved.ClaudeCredentials, saved.CredentialRevision
				l.signIn = &next
			}
			r.mu.Unlock()
			continue
		}
		document, err := readPrivateFile(filepath.Join(account.Home, ".credentials.json"), claudeSessionLimit)
		if err != nil || bytes.Equal(document, account.ClaudeCredentials) {
			continue
		}
		revision, err := saveClaudeRenewal(ctx, r.opts.SignIns, r.opts.SignInStore, account, document)
		if err != nil {
			continue
		}
		r.mu.Lock()
		if l.signIn == account {
			next := *account
			next.ClaudeCredentials, next.ClaudeSyncRevision = document, revision
			l.signIn = &next
		}
		r.mu.Unlock()
	}
}

var (
	errSignInStale       = errors.New("The saved sign-in changed before launch. Retry with the current sign-in.")
	errSignInUnavailable = errors.New("Studio could not retrieve the saved sign-in. Check the server connection and retry.")
	errClaudeRead        = errors.New("Studio could not read the Claude profile after checking the account. Retry the check in Harnesses.")
	errClaudeLock        = errors.New("Studio could not lock the Claude profile for renewal. Retry the account check in Harnesses.")
	errClaudeRenewal     = errors.New("Studio could not save the renewed Claude sign-in. Check the account in Harnesses and retry.")
)

// Only these fixed messages may leave the runner. Wrapped errors may contain
// process output, paths or server details.
func signInDiagnostic(err error) string {
	for _, safe := range []error{errSignInStale, errSignInUnavailable, errClaudeRead, errClaudeLock, errClaudeRenewal} {
		if errors.Is(err, safe) {
			return safe.Error()
		}
	}
	return ""
}

func (s *harnessSignIn) needsClaudeRenewal() bool {
	if s == nil || len(s.ClaudeCredentials) == 0 {
		return false
	}
	session, ok := registryhome.ReadClaudeSession(s.ClaudeCredentials)
	return ok && session.RefreshToken != "" && session.ExpiresAt > 0 && session.ExpiresAt <= time.Now().UnixMilli()
}

// A completed probe may remove the profile or clear its OAuth object. Only
// those outcomes request reauthentication. I/O and parse failures are retryable.
func checkClaudeProfile(profile []byte) error {
	if profile == nil {
		return acpSignedOut
	}
	session, ok := registryhome.ReadClaudeSession(profile)
	if !ok {
		return errClaudeRead
	}
	if !session.HasAccess() {
		return acpSignedOut
	}
	return nil
}

// A native probe only owns the credentials file. Keep every other file from
// the registry document and refuse a concurrent replacement, even on retry.
func saveClaudeRenewal(ctx context.Context, fetcher SignInFetcher, store SignInStore, account *harnessSignIn, document []byte) (uint64, error) {
	_, secrets, valid := claudeCredentials(document)
	if !valid || fetcher == nil || store == nil {
		return 0, errClaudeRenewal
	}
	store.MaskSignIn(secrets...)
	base := account.CredentialRevision
	if account.ClaudeSyncRevision != 0 {
		base = account.ClaudeSyncRevision
	}
	saved, err := fetcher.GetSignIn(ctx, account.SignInID)
	if err != nil {
		return 0, errSignInUnavailable
	}
	home, ok := registryhome.Decode(saved.GetSessionDocument())
	if !ok || home.Agent != "claude-acp" || saved.GetRevision() != base || !bytes.Equal(home.Files[registryClaudeAuth], account.ClaudeCredentials) {
		return 0, errSignInStale
	}
	home.Files[registryClaudeAuth] = document
	updated, err := json.Marshal(home)
	if err != nil || len(updated) > registryhome.Limit {
		return 0, errClaudeRenewal
	}
	defer clear(updated)
	reply, err := store.PutSignIn(ctx, &linkv1.PutSignInRequest{SignInId: account.SignInID, BaseRevision: base, Document: &linkv1.PutSignInRequest_SessionDocument{SessionDocument: updated}})
	if err != nil || !reply.GetStored() || reply.Revision <= base {
		return 0, errClaudeRenewal
	}
	return reply.Revision, nil
}

// Only read the temporary profile after the guard proved that its process exited.
// source belongs to the caller of guarded. It is never the live lead.
func (d *describer) captureClaudeRenewal(ctx context.Context, source *harnessSignIn, home string) error {
	document, err := readPrivateFile(filepath.Join(home, ".credentials.json"), claudeSessionLimit)
	if errors.Is(err, os.ErrNotExist) {
		return acpSignedOut
	}
	if err != nil {
		return errClaudeRead
	}
	if bytes.Equal(document, source.ClaudeCredentials) {
		return nil
	}
	if err := checkClaudeProfile(document); err != nil {
		return err
	}
	if source.ClaudeLoginRevision != 0 {
		// An ordinary profile has no authority to replace the server grant.
		return nil
	}
	if d.stageRenewal {
		_, secrets, _ := claudeCredentials(document)
		d.signInStore.MaskSignIn(secrets...)
	} else {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), acpCleanupLimit)
		defer cancel()
		revision, err := saveClaudeRenewal(cleanup, d.signIns, d.signInStore, source, document)
		if err != nil {
			return err
		}
		source.CredentialRevision = revision
	}
	source.ClaudeCredentials = document
	return nil
}

// Serialize probes of an expired profile on this runner. A waiter must check
// its pinned revision again before letting Claude use a rotating refresh token.
func lockClaudeRenewal(ctx context.Context, state, id string) (func(), error) {
	folder, err := signInHome(state, "claude-acp", id)
	if err != nil {
		return nil, err
	}
	file, err := platform.Open(filepath.Join(folder, ".renew.lock"), os.O_RDWR|os.O_CREATE, 0600)
	if err != nil {
		return nil, err
	}
	if err := lockGuardLease(ctx, file); err != nil {
		_ = file.Close()
		return nil, err
	}
	return func() { _ = file.Close() }, nil
}

func (d *describer) claimClaudeRenewal(ctx context.Context, s *harnessSignIn) (func(), error) {
	unlock, err := lockClaudeRenewal(ctx, d.stateDir, s.SignInID)
	if err != nil {
		return nil, errClaudeLock
	}
	current, err := fetchSignIn(ctx, d.signIns, s.SignInID)
	if err != nil {
		unlock()
		return nil, err
	}
	if current.GetRevision() != s.CredentialRevision {
		unlock()
		return nil, errSignInStale
	}
	return unlock, nil
}
