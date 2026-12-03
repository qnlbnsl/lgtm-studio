package runner

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// The sign-ins of a harness that the server holds, stage 2, part 6. The server keeps every sign-in,
// and a start or a description names one by its identifier. The client fetches the secret with
// GetSignIn and hands it to the harness in its launch. Each agent runs in a harness folder of its
// own, so that neither the owner's settings nor the owner's sign-in nor the owner's history reach
// it, and its conversations stay out of the owner's history.

// harnessHomesName is the folder of the state folder that holds the harness folder of each agent,
// and of each description while it runs.
const harnessHomesName = "harness-homes"

// claudeTokenLimit is the longest token of a Claude Code sign-in.
const claudeTokenLimit = 4096

var errHarnessHome = errors.New("runner: the harness folder could not be made")

// harnessSignIn is the part of a launch that comes from the client and never from the service's
// environment: the harness folder and the secret of the sign-in. The guard passes Home as
// CLAUDE_CONFIG_DIR to Claude Code and as CODEX_HOME to Codex, and ClaudeToken as
// CLAUDE_CODE_OAUTH_TOKEN. The token lives in memory and in the handoffs that pipes carry to a
// keeper and a guard. It is never written into a file, a journal or a log.
type harnessSignIn struct {
	Home        string `json:",omitempty"`
	ClaudeToken string `json:",omitempty"`
}

// SignInFetcher is the link's caller of GetSignIn. The process gives the runner one that registers
// every secret it returns with the output filter before it returns it.
type SignInFetcher interface {
	GetSignIn(ctx context.Context, signInID string) (*linkv1.GetSignInResponse, error)
}

// signInHarness reports whether starts and descriptions of a harness run with a sign-in of the
// server and a harness folder of their own. Sprint A covers Claude Code. Codex keeps the owner's
// folder until sprint B builds its sessions.
func signInHarness(harness string) bool {
	return harness == claudeHarness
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
	var stat unix.Stat_t
	if unix.Lstat(path, &stat) != nil || stat.Mode&unix.S_IFMT != unix.S_IFDIR ||
		stat.Mode&0o777 != 0o700 || int(stat.Uid) != os.Geteuid() {
		return "", errHarnessHome
	}
	return path, nil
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
// included, finds the same folder and the conversation in it, also after an update of the client.
// The folder lives as long as the state folder. The client writes nothing into it.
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

// fetchClaudeToken fetches the token of a Claude Code sign-in. A sign-in that cannot be fetched,
// that the server refuses or whose material is not a valid token fails as signed out (rule 30). A
// context that ended keeps its own error.
func fetchClaudeToken(ctx context.Context, fetcher SignInFetcher, signInID string) (string, error) {
	if fetcher == nil {
		return "", acpSignedOut
	}
	response, err := fetcher.GetSignIn(ctx, signInID)
	if err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return "", acpSignedOut
	}
	token := response.GetClaudeToken()
	if !validClaudeToken(token) {
		return "", acpSignedOut
	}
	return token, nil
}

// prepareSignIn gives a start of a covered harness its harness folder and the token of its sign-in,
// before the check of its account and its launch. A runner inside a keeper takes both from the
// launch that its client handed over.
func (r *Runner) prepareSignIn(ctx context.Context, l *lead, request *linkv1.StartAgent) linkv1.AgentReportReason {
	if r.opts.keeperCheckout != nil || !signInHarness(request.GetHarness()) {
		return startPrepared
	}
	if _, err := r.leadSignIn(ctx, l, request); err != nil {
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
	home, err := agentHarnessHome(r.opts.StateDir, request.GetAgentId())
	if err != nil {
		return harnessSignIn{}, acpSetupFailed
	}
	signIn := &harnessSignIn{Home: home}
	if request.SignInId != nil {
		token, err := fetchClaudeToken(ctx, r.opts.SignIns, request.GetSignInId())
		if err != nil {
			return harnessSignIn{}, err
		}
		signIn.ClaudeToken = token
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
	if r.opts.keeperCheckout != nil || !signInHarness(request.GetHarness()) {
		return launch, nil
	}
	signIn, err := r.leadSignIn(ctx, l, request)
	if err != nil {
		return adapterLaunch{}, err
	}
	launch.SignIn = &signIn
	return launch, nil
}

// accountSignIn returns the token of a start's sign-in for a reading of its account, which runs in
// a new harness folder of its own, as a description does.
func (r *Runner) accountSignIn(l *lead) *harnessSignIn {
	r.mu.Lock()
	defer r.mu.Unlock()
	if l.signIn == nil {
		return nil
	}
	return &harnessSignIn{ClaudeToken: l.signIn.ClaudeToken}
}

// describeSignIn fetches the sign-in that a description names. A description without one runs
// without a token in its new harness folder.
func (d *describer) describeSignIn(ctx context.Context, command *linkv1.DescribeHarness) (*harnessSignIn, error) {
	if !signInHarness(command.GetHarness()) || command.SignInId == nil {
		return nil, nil
	}
	token, err := fetchClaudeToken(ctx, d.signIns, command.GetSignInId())
	if err != nil {
		return nil, err
	}
	return &harnessSignIn{ClaudeToken: token}, nil
}

// withDescriptionHome gives a Claude Code launch of a description or of a reading of an account a
// new harness folder, with the token that the launch holds. The returned function removes the
// folder; keep says that the folder must stay, because its process group was not proven gone.
func (d *describer) withDescriptionHome(launch adapterLaunch) (adapterLaunch, func(keep bool), error) {
	if launch.Harness != "" && !signInHarness(launch.Harness) {
		return launch, func(bool) {}, nil
	}
	home, err := newDescriptionHome(d.stateDir)
	if err != nil {
		return adapterLaunch{}, nil, err
	}
	signIn := harnessSignIn{Home: home}
	if launch.SignIn != nil {
		signIn.ClaudeToken = launch.SignIn.ClaudeToken
	}
	launch.SignIn = &signIn
	return launch, func(keep bool) {
		if !keep {
			_ = os.RemoveAll(home)
		}
	}, nil
}
