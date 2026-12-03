// Package app owns the enrollment and foreground client lifecycle.
package app

import (
	"context"
	"encoding/base64"
	"errors"
	"io"
	"log/slog"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/qnlbnsl/lgtm-studio/src/client/internal/checkout"
	"github.com/qnlbnsl/lgtm-studio/src/client/internal/config"
	"github.com/qnlbnsl/lgtm-studio/src/client/internal/enroll"
	"github.com/qnlbnsl/lgtm-studio/src/client/internal/folders"
	"github.com/qnlbnsl/lgtm-studio/src/client/internal/harness"
	"github.com/qnlbnsl/lgtm-studio/src/client/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/client/internal/runner"
	"github.com/qnlbnsl/lgtm-studio/src/client/internal/serve"
	"github.com/qnlbnsl/lgtm-studio/src/client/internal/state"
)

// Options configures the client lifecycle.
type Options struct {
	StateDir string
	Version  string
	Getenv   func(string) string
	Stderr   io.Writer

	OnFolderInspectionStart func(context.Context, string, string)
	AfterFolderReport       func(context.Context, uint64) error
	// AfterHistoryAdoption observes durable Welcome reconciliation in tests.
	AfterHistoryAdoption func(context.Context)
	// Runner replaces the adapter with a scripted agent in tests. A nil fixture uses normal settings.
	Runner *RunnerFixture
	// GuardStartupLimit bounds the setup of an agent's guarded start, as runner.Options.GuardStartupLimit.
	// Zero means the production value of 120 seconds.
	GuardStartupLimit time.Duration
	// ReconnectDelays sets the intervals between connection attempts after failures. The last interval repeats.
	// An empty slice uses the production intervals of 1, 2, 4, 8 and 15 seconds.
	ReconnectDelays []time.Duration
}

// RunnerFixture supplies the built client for private helpers, the scripted adapter and its
// required Secure Hash Algorithm digest, and scratch inputs.
type RunnerFixture struct {
	HelperExecutable string
	AdapterPath      string
	AdapterSHA256    [32]byte
	// ScriptDirectory holds describe.json and one <start-id>.json for each start.
	ScriptDirectory string
	SignInPath      string
	// BufferBytes is the outbox cap. It must allow the largest single event of the scenario.
	BufferBytes int
	// Checkpoint receives context, checkpoint, agent, start-or-command and number.
	Checkpoint func(context.Context, string, string, string, uint64) error
}

var (
	closeCreatedStore = (*link.Store).Close
	runLink           = link.Run
)

// Join enrolls the machine and publishes its identity after its store is ready.
func Join(ctx context.Context, opts Options, address, token string) (result error) {
	opts = withDefaults(opts)
	filter := link.NewOutgoingFilter()
	// An enrollment token has room for at least its 32-byte secret.
	if body, ok := strings.CutPrefix(token, "lgtm1_"); ok && len(body) >= base64.RawURLEncoding.EncodedLen(32) {
		filter.AddSecrets(token, body)
	}
	logger := newOutgoingLogger(opts.Stderr, filter)
	folder, err := openState(opts)
	if err != nil {
		return joinFailure(logger, "state_open_failed", err.Error())
	}
	defer func() {
		if err := folder.Close(); err != nil && result == nil {
			result = joinFailure(logger, "state_close_failed", "Could not close the client state folder.")
		}
	}()

	hostName, _ := os.Hostname()
	_, keyErr := os.Lstat(folder.Paths().Key)
	pending := keyErr == nil
	server, err := enroll.Join(ctx, folder, address, token, hostName, func() {
		pending = true
		logger.Info("join_retrying", "message", "The server has not answered. Retrying enrollment.")
	})
	if err != nil {
		return reportJoinError(logger, err, address, pending)
	}

	store, err := link.CreateStore(folder, link.StoreOptions{})
	if err != nil {
		return joinFailure(logger, "store_failed", "Could not prepare client.db.")
	}
	if err := closeCreatedStore(store); err != nil {
		return joinFailure(logger, "store_failed", "Could not close client.db.")
	}
	if err := enroll.SaveServer(folder, server); err != nil {
		return joinFailure(logger, "identity_save_failed", "Could not save the verified enrollment.")
	}
	return nil
}

// Run connects a previously enrolled machine and returns its process status.
func Run(ctx context.Context, opts Options) (status int) {
	opts = withDefaults(opts)
	filter := link.NewCheckedOutgoingFilter(runnerSignInSource(opts))
	logger := newOutgoingLogger(opts.Stderr, filter)
	folder, err := openState(opts)
	if err != nil {
		logger.Error("client_start_failed", "message", err.Error())
		return 1
	}
	var outcome link.RunOutcome
	defer func() {
		if err := folder.Close(); err != nil && outcome != link.RunRecoveryStop {
			logger.Error("client_stop_failed", "message", "Could not close the client state folder.")
			status = 1
		}
	}()

	paths := folder.Paths()
	server, err := enroll.LoadServer(folder)
	if err == nil {
		err = state.SyncDir(paths.Dir)
	}
	if err != nil {
		logger.Error("client_start_failed", "message", "No usable saved enrollment. Run lgtm-client join to enroll this machine.")
		return 1
	}
	credential, err := enroll.LoadVerified(paths.Key, server.ClientPublicKey, func(values ...string) {
		filter.AddSecrets(secretForms(values...)...)
	})
	if err != nil {
		logger.Error("client_start_failed", "message", "The saved enrollment has no matching machine key. Run lgtm-client join with a fresh state folder.")
		return 1
	}

	settings, err := config.LoadSettings(paths.Settings, opts.Getenv("HOME"))
	if err != nil {
		// The reason names a refused field or name of agent_environment, never a value.
		logger.Error("client_start_failed", "message", "Could not load the client settings.", "reason", err.Error())
		return 1
	}
	logger.Info("client_starting", "state_dir", paths.Dir, "repositories_folder", settings.RepositoriesFolder)
	// A clone that a stop of the client cut off left its temporary folder, which its note names.
	if err := folders.RemoveCutClones(paths.Dir); err != nil {
		logger.Warn("clone_cleanup_failed", "message", "Could not remove the temporary folder of a clone that was cut off.")
	}
	// A merge that a stop of the client cut off left its temporary worktree, which would refuse
	// every later merge into its target as busy.
	if err := folders.RemoveCutMerges(ctx, settings.RepositoriesFolder); err != nil {
		logger.Warn("merge_cleanup_failed", "message", "Could not remove the temporary worktree of a merge that was cut off.")
	}
	linkOptions := link.RunOptions{
		Server: server, Credential: credential, Folder: folder, Settings: settings,
		ScanOptions: harness.DefaultScanOptions(opts.Getenv), Version: opts.Version, Logger: logger,
		Filter:                  filter,
		OnFolderInspectionStart: opts.OnFolderInspectionStart,
		AfterFolderReport:       opts.AfterFolderReport,
		AfterHistoryAdoption:    opts.AfterHistoryAdoption,
		ReconnectDelays:         opts.ReconnectDelays,
		// The runner reaches the calls beside the stream through the link's Runtime.
		Calls: link.NewCalls(),
	}
	if err := configureRunner(&linkOptions, opts, paths.Dir); err != nil {
		logger.Error("client_start_failed", "code", "runner_failed")
		return 1
	}
	// The service stream answers the calls of Files and Git in the checkouts that the client knows
	// (part 9 of stage 2). Text leaves the machine through the link's filter.
	services := serve.New(serve.Options{
		Locator: checkout.Locator{Workspace: filepath.Clean(settings.RepositoriesFolder)},
		Screen:  filter.ScreenServeText,
	})
	linkOptions.Serve = func(ctx context.Context, stream link.ServiceStream) error { return services.Serve(ctx, stream) }
	outcome, err = runLink(ctx, linkOptions)
	if err != nil {
		return 1
	}
	switch outcome {
	case link.RunStopped, link.RunRecoveryStop:
		return 0
	case link.RunRestart:
		logger.Info("link_restart_requested", "message", "The server requested a client restart.")
		return 75
	default:
		logger.Error("link_stopped", "code", "invalid_outcome", "message", "The link returned an invalid outcome.")
		return 1
	}
}

// runnerSignInSource reads the sign-in values of every harness that an agent may run: Claude Code
// and Codex. The output filter masks each of them.
func runnerSignInSource(opts Options) func() ([]string, error) {
	home := opts.Getenv("HOME")
	var codex func() ([]string, error)
	if home != "" {
		codex = codexRunnerSignInReader(filepath.Join(home, ".codex", "auth.json"))
	}
	if fixture := opts.Runner; fixture != nil && fixture.SignInPath != "" {
		return joinSignInSources(claudeRunnerSignInReader(opts.Getenv, fixture.SignInPath, true), codex)
	}
	if home == "" {
		return nil
	}
	return joinSignInSources(claudeRunnerSignInReader(opts.Getenv, claudeSignInPath(home), true), codex)
}

// claudeSignInPath returns the owner's own sign-in file of Claude Code. An agent runs in a harness
// folder of its own with a sign-in of the server since stage 2, part 6, but it still runs as the
// owner's user and could read this file, so the filter keeps masking it (rule 34, issue 1791).
func claudeSignInPath(home string) string {
	return filepath.Join(home, ".claude", ".credentials.json")
}

// fixtureKeeperClientWait is how long a keeper of a scripted test client waits without a client.
const fixtureKeeperClientWait = 2 * time.Minute

// KeeperLogName is the file of the state folder to which the keepers of the client's agents append
// their log, for example the refusal of a start report (issue 1819).
const KeeperLogName = "keepers.log"

// runnerOptions holds the runner's options that every client shares: its limits, its environment
// and the output filter of the link, which the keepers of its agents apply too.
func runnerOptions(linkOptions *link.RunOptions, opts Options, stateDir string) runner.Options {
	filter := linkOptions.Filter
	settings := runner.Options{
		StateDir: stateDir, Limit: int(linkOptions.Settings.AgentLimit), Env: runnerEnvironment(opts.Getenv, linkOptions.Settings.AgentEnvironment),
		Filter: runner.OutputFilter{
			NewText: func() runner.TextStream { return filter.NewTextStream() },
			Display: func(text string, limit int) string {
				text = filter.MaskText(text)
				if len(text) <= limit {
					return text
				}
				return strings.ToValidUTF8(text[:limit], "")
			},
			SafeKey: func(key string) bool { return !filter.ContainsSecret(key) },
		},
		Refresh:           filter.Refresh,
		GuardStartupLimit: opts.GuardStartupLimit,
		// Every agent runs in a keeper, which outlives this process. The client's end detaches.
		Keepers: true,
		// The keepers mask every value that the link's filter masks: the sign-in values that its
		// source reads, the machine key and each connection token, also one that rotated (issue 1866).
		Secrets: filter.Secrets,
		// An agent's refusals reach the client's log (issue 1819).
		Logger: linkOptions.Logger,
		// A keeper writes its log to a file of the state folder, not to this process's standard
		// error, which a parent can wait on until every holder closes it (issue 1819).
		KeeperLog: filepath.Join(stateDir, KeeperLogName),
	}
	if calls := linkOptions.Calls; calls != nil {
		// A start or a description fetches the sign-in that it names, and the filter learns the
		// secret first (stage 2, part 6).
		settings.SignIns = filteredSignIns{calls: calls, filter: filter}
	}
	return settings
}

func configureRunner(linkOptions *link.RunOptions, opts Options, stateDir string) error {
	settings := runnerOptions(linkOptions, opts, stateDir)
	if fixture := opts.Runner; fixture != nil {
		settings.HelperExecutable = fixture.HelperExecutable
		settings.Launch = runner.ScriptedLaunch(fixture.AdapterPath, fixture.AdapterSHA256, fixture.ScriptDirectory)
		settings.Checkpoint = fixture.Checkpoint
		// A keeper of a scripted test client ends within minutes when its test is gone.
		settings.KeeperClientWait = fixtureKeeperClientWait
		linkOptions.RunnerCheckpoint = fixture.Checkpoint
		linkOptions.StoreOptions.MaxBytes = int64(fixture.BufferBytes)
	} else {
		// The normal client runs the pinned adapter from its private cache in the state folder.
		settings.AdapterCacheDir = filepath.Join(stateDir, "adapter")
	}
	if settings.HelperExecutable == "" {
		helper, err := os.Executable()
		if err != nil {
			return err
		}
		settings.HelperExecutable = helper
	}
	linkOptions.RunnerHelper = settings.HelperExecutable
	linkOptions.NewRunner = func(ctx context.Context, runtime runner.Runtime) (*runner.Runner, error) {
		options := settings
		options.RunID, options.Emit, options.SpaceAvailable = runtime.RunID, runtime.Emit, runtime.SpaceAvailable
		options.Workspace, options.Instructions, options.Tools = runtime.Workspace, runtime.Instructions, runtime.Tools
		options.KeeperTaken = runtime.KeeperTaken
		return runner.New(ctx, options)
	}
	return nil
}

// runnerEnvironment returns the environment of every agent: the fixed names, the user's runtime
// folder and session bus from the client's service when it has them, and the owner's pairs of
// agent_environment with the entry that declares their names to the runner's guard. An owner's
// pair replaces the service's value of the same name.
func runnerEnvironment(getenv func(string) string, owner []string) []string {
	// The locale categories are named here, so that their names and values come from getenv alone
	// (issue 1791).
	names := []string{"PATH", "HOME", "USER", "LOGNAME", "SHELL", "LANG", "LANGUAGE", "TERM", "TMPDIR", "TMP", "TEMP", "TZ",
		"XDG_RUNTIME_DIR", "DBUS_SESSION_BUS_ADDRESS",
		"LC_ALL", "LC_ADDRESS", "LC_COLLATE", "LC_CTYPE", "LC_IDENTIFICATION", "LC_MEASUREMENT", "LC_MESSAGES",
		"LC_MONETARY", "LC_NAME", "LC_NUMERIC", "LC_PAPER", "LC_TELEPHONE", "LC_TIME"}
	listed := make(map[string]bool, len(owner))
	for _, entry := range owner {
		name, _, _ := strings.Cut(entry, "=")
		listed[name] = true
	}
	env := make([]string, 0, len(names)+len(owner))
	for _, name := range names {
		value := getenv(name)
		if name == "PATH" && value != "" {
			// An agent finds its tools only in the folders that the harness scan trusts (issue 1841).
			value = harness.AgentSearchPath(value, getenv("HOME"))
		}
		if value != "" && !listed[name] {
			env = append(env, name+"="+value)
		}
	}
	return append(env, runner.AgentEnvironment(owner)...)
}

func withDefaults(opts Options) Options {
	if opts.Getenv == nil {
		opts.Getenv = os.Getenv
	}
	if opts.Version == "" {
		opts.Version = "0.0.0-dev"
	}
	if opts.Stderr == nil {
		opts.Stderr = io.Discard
	}
	return opts
}

func openState(opts Options) (*state.Folder, error) {
	dir := opts.StateDir
	if dir == "" {
		var err error
		dir, err = config.StateDir(opts.Getenv)
		if err != nil {
			return nil, errors.New("Set LGTM_CLIENT_STATE_DIR to an absolute state folder path.")
		}
	} else if !filepath.IsAbs(dir) {
		return nil, errors.New("The client state folder path must be absolute.")
	}
	folder, err := state.Open(dir)
	switch {
	case errors.Is(err, state.ErrFolderLocked):
		return nil, errors.New("Another client is using the state folder.")
	case err != nil:
		return nil, errors.New("Could not open the private client state folder.")
	default:
		return folder, nil
	}
}

func joinFailure(logger *slog.Logger, code, message string) error {
	logger.Error("join_failed", "code", code, "message", message)
	return errors.New(message)
}

func reportJoinError(logger *slog.Logger, err error, address string, pending bool) error {
	var refusal enroll.JoinError
	switch {
	case errors.As(err, &refusal):
		code, message := joinRefusalDiagnostic(refusal.Code, address, pending)
		logger.Error("join_refused", "code", code, "message", message)
		return errors.New(message)
	case errors.Is(err, enroll.ErrEnrollmentExists):
		const message = "This folder is already joined."
		logger.Error("join_refused", "code", "already_joined", "message", message)
		return errors.New(message)
	case errors.Is(err, context.Canceled):
		return joinFailure(logger, "join_canceled", "Enrollment was canceled.")
	case errors.Is(err, context.DeadlineExceeded):
		return joinFailure(logger, "join_timeout", "Enrollment timed out.")
	case errors.Is(err, enroll.CheckFrameDebug()):
		return joinFailure(logger, "frame_debug_enabled", "Disable HTTP/2 frame debugging before enrolling.")
	default:
		return joinFailure(logger, "join_failed", "Could not enroll this machine.")
	}
}

func joinRefusalDiagnostic(code, address string, pending bool) (string, string) {
	switch code {
	case "token_unknown":
		return code, "The server did not recognize the join token."
	case "token_expired":
		if pending {
			return code, "The join token expired. The server may know the saved key. Match the waiting or approved machine by host name and join time. Remove it if present, then use a new token and a fresh folder."
		}
		return code, "The join token expired."
	case "token_revoked":
		return code, "The join token was revoked."
	case "token_used":
		return code, "The join token was already used."
	case "machine_removed":
		return code, "The server has removed the machine that used this join token."
	case "invalid_argument":
		return code, "The server rejected the enrollment request."
	case "invalid_token":
		return code, "The join token is invalid."
	case "origin_mismatch":
		return code, "The address does not match the join token."
	case "certificate_key_mismatch":
		return code, "The server certificate key does not match the join token."
	case "server_key_mismatch":
		// Enrollment returns this error only after validating the origin.
		origin, _ := url.Parse(address)
		host := origin.Hostname()
		ip, _ := netip.ParseAddr(host)
		if strings.EqualFold(host, "localhost") || ip.Unmap().IsLoopback() {
			return code, "The server signing key does not match the join token. Revoke the token."
		}
		return code, "The server signing key does not match the join token."
	case "invalid_reply":
		return code, "The server sent an invalid enrollment reply."
	case "join_timeout":
		return code, "The server did not answer before enrollment timed out."
	default:
		return "token_refused", "The server refused the join token."
	}
}
