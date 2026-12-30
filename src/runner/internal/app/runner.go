// Package app owns the enrollment and foreground runner lifecycle.
package app

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"syscall"

	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/actions"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/checkout"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/config"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/designroom"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/designsession"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/diagnostics"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/enroll"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/folders"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/harness"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/labels"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/previews"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/serve"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/state"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/sysinfo"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/terminal"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/testrun"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/toolpath"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/toolsets"
)

// Options configures the runner lifecycle.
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

// RunnerFixture supplies the built runner for private helpers, the scripted adapter and its
// required Secure Hash Algorithm digest, and scratch inputs.
type RunnerFixture struct {
	// Archive supplies a real pinned runtime from a local test archive instead of a scripted adapter.
	Archive          func(context.Context, string) (io.ReadCloser, error)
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
	// Bubblewrap is the sandbox program of the scripted runner (stage 2, part 12). The runner
	// probes it and runs every launch inside it. Empty means a stand-in that reports a working
	// sandbox and confines nothing, for the paired checks that do not check isolation.
	Bubblewrap string
	// Pasta replaces the system's pasta of the private network (sprint B of part 12). Empty means
	// the system's. A missing system copy uses the pinned adapter cache copy.
	Pasta string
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
		reportStateFailure(logger, "join_failed", err)
		return err
	}
	defer func() {
		if err := folder.Close(); err != nil && result == nil {
			result = joinFailure(logger, "state_close_failed", "Could not close the runner state folder.")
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
		return joinFailure(logger, "store_failed", "Could not prepare runner.db.")
	}
	if err := closeCreatedStore(store); err != nil {
		return joinFailure(logger, "store_failed", "Could not close runner.db.")
	}
	if err := enroll.SaveServer(folder, server); err != nil {
		return joinFailure(logger, "identity_save_failed", "Could not save the verified enrollment.")
	}
	return nil
}

// CheckFolder reports whether Run could open the state folder, and it leaves the folder as it was.
func CheckFolder(opts Options) int {
	opts = withDefaults(opts)
	folder, err := openState(opts)
	if err != nil {
		reportStateFailure(newOutgoingLogger(opts.Stderr, link.NewOutgoingFilter()), "runner_start_failed", err)
		return 1
	}
	if folder.Close() != nil {
		return 1
	}
	return 0
}

// The systemd unit leaves the runner stopped after this status.
const unsafeStoreExitStatus = 78

// Run connects a previously enrolled machine and returns its process status.
func Run(ctx context.Context, opts Options) (status int) {
	opts = withDefaults(opts)
	filter := link.NewCheckedOutgoingFilter(runnerSignInSource(opts))
	capture := new(diagnostics.Buffer)
	logger := newOutgoingLogger(opts.Stderr, filter, capture.Handler())
	folder, err := openState(opts)
	if err != nil {
		reportStateFailure(logger, "runner_start_failed", err)
		return 1
	}
	var outcome link.RunOutcome
	defer func() {
		if err := folder.Close(); err != nil && outcome != link.RunRecoveryStop {
			logger.Error("runner_stop_failed", "message", "Could not close the runner state folder.")
			if status != unsafeStoreExitStatus {
				status = 1
			}
		}
	}()

	paths := folder.Paths()
	server, err := enroll.LoadServer(folder)
	if err == nil {
		err = state.SyncDir(paths.Dir)
	}
	if err != nil {
		logger.Error("runner_start_failed", "message", "No usable saved enrollment. Run lgtm-runner join to enroll this machine.")
		return 1
	}
	credential, err := enroll.LoadVerified(paths.Key, server.RunnerPublicKey, func(values ...string) {
		filter.AddSecrets(secretForms(values...)...)
	})
	if err != nil {
		logger.Error("runner_start_failed", "message", "The saved enrollment has no matching machine key. Run lgtm-runner join with a fresh state folder.")
		return 1
	}

	settings, err := config.LoadSettings(paths.Settings, opts.Getenv("HOME"))
	if err != nil {
		// The reason names a refused field or name of agent_environment, never a value.
		logger.Error("runner_start_failed", "message", "Could not load the runner settings.", "reason", err.Error())
		return 1
	}
	logger.Info("runner_starting", "state_dir", paths.Dir, "repositories_folder", settings.RepositoriesFolder)
	captureCtx, stopCapture := context.WithCancel(ctx)
	captureChecked := make(chan struct{})
	go func() {
		defer close(captureChecked)
		watchUICapture(captureCtx, logger, serve.CheckUIRuntime, time.Minute)
	}()
	defer func() { stopCapture(); <-captureChecked }()
	// A clone that a stop of the runner cut off left its temporary folder, which its note names.
	if err := folders.RemoveCutClones(paths.Dir); err != nil {
		logger.Warn("clone_cleanup_failed", "message", "Could not remove the temporary folder of a clone that was cut off.")
	}
	// The files that the owner attached to an agent's messages live 30 days after the newest of them
	// was written (stage 2, part 8).
	if err := agents.SweepAttachments(agents.AttachmentsRoot(paths.Dir), time.Now()); err != nil {
		logger.Warn("attachments_cleanup_failed", "message", "Could not remove the attached files of an agent.")
	}
	// A merge that a stop of the runner cut off left its temporary worktree, which would refuse
	// every later merge into its target as busy.
	if err := folders.RemoveCutMerges(ctx, settings.RepositoriesFolder); err != nil {
		logger.Warn("merge_cleanup_failed", "message", "Could not remove the temporary worktree of a merge that was cut off.")
	}
	linkOptions := link.RunOptions{Diagnostics: capture,
		Server: server, Credential: credential, Folder: folder, Settings: settings,
		ScanOptions: scanOptions(opts.Getenv, paths.Dir), Version: opts.Version, Logger: logger,
		Filter:                  filter,
		OnFolderInspectionStart: opts.OnFolderInspectionStart,
		AfterFolderReport:       opts.AfterFolderReport,
		AfterHistoryAdoption:    opts.AfterHistoryAdoption,
		ReconnectDelays:         opts.ReconnectDelays,
		// The runner reaches the calls beside the stream through the link's Runtime.
		Calls: link.NewCalls(),
	}
	if err := configureRunner(&linkOptions, opts, paths.Dir); err != nil {
		logger.Error("runner_start_failed", "code", "runner_failed")
		return 1
	}
	// The service stream answers the calls of Files and Git in the checkouts that the runner knows
	// (part 9 of stage 2). Text leaves the machine through the link's filter.
	// "Generate" in Git runs on the agent supervisor of the current link run (part 9 of stage 2).
	generator := new(agents.Generator)
	if newRunner := linkOptions.NewRunner; newRunner != nil {
		linkOptions.NewRunner = func(ctx context.Context, runtime agents.Runtime) (*agents.Runner, error) {
			made, err := newRunner(ctx, runtime)
			generator.Keep(made)
			return made, err
		}
	}
	// The preview, test and action runners use the same verified sandbox executable
	// as the agents, with a filesystem policy of their own.
	linkOptions.Isolation = newIsolation(ctx, opts, paths.Dir, linkOptions.RunnerHelper)
	// The previews of the machine (stage 2, part 9, sprint G). The agent supervisor stops the previews that an
	// earlier runner left running, the link reports them as stopped at its start, and this runner's
	// previews stop when it ends.
	previewRunner, err := newPreviewRunner(opts, paths.Dir, settings, linkOptions.Isolation, logger)
	if err != nil {
		logger.Error("runner_start_failed", "code", "preview_runner_failed", "message", err.Error())
		return 1
	}
	defer previewRunner.Shutdown()
	linkOptions.Previews = previewRunner
	// The actions of the machine (stage 2, part 9, sprint F). The agent supervisor stops a run that an earlier
	// runner left, the link reports it as errored at its start, and this runner's run stops when it
	// ends. The logs of the steps live 7 days.
	actionRunner, err := newActionRunner(opts, paths.Dir, settings, linkOptions.Calls, linkOptions.Isolation, logger)
	if err != nil {
		logger.Error("runner_start_failed", "code", "action_runner_failed", "message", err.Error())
		return 1
	}
	defer actionRunner.Shutdown()
	linkOptions.Actions = actionRunner
	actionLogs, stopActionLogs := context.WithCancel(ctx)
	defer stopActionLogs()
	go sweepActionLogs(actionLogs, actions.LogsRoot(paths.Dir), logger)
	// The owner's shells run in keepers that outlive the runner, and a restarted runner finds them
	// again in its state folder (part 9 of stage 2, sprint C).
	terminals := terminal.NewManager(terminal.Options{StateDir: paths.Dir, Helper: linkOptions.RunnerHelper})
	if held := terminals.Recover(); held > 0 {
		logger.Info("terminals_recovered", "count", held)
	}
	// The labels of files of each repository (part 9 of stage 2, sprint J): FileLabels, the archive
	// calls, and the hourly sweep of scratch files.
	fileLabels := labels.Open(paths.Dir)
	linkOptions.Labels = fileLabels
	sweepInterval, err := scratchSweepInterval(opts)
	if err != nil {
		logger.Error("runner_start_failed", "message", err.Error())
		return 1
	}
	sweeps, stopSweeps := context.WithCancel(ctx)
	defer stopSweeps()
	go fileLabels.Run(sweeps, sweepInterval, logger)
	remoteLocator := checkout.Locator{Workspace: filepath.Clean(settings.RepositoriesFolder), StateDir: paths.Dir,
		Busy: generator.CheckoutBusy}
	linkOptions.GitRemoteLocator = &remoteLocator
	serviceOptions := serve.Options{
		Locator:             remoteLocator,
		RemoteCredentials:   linkOptions.Calls.GetRemotePushToken,
		Screen:              filter.ScreenServeText,
		Generate:            generator.GenerateText,
		GenerationStateDir:  filepath.Join(paths.Dir, "generation-receipts"),
		ReconcileGeneration: generator.ReconcileGeneration,
		Previews:            previewRunner,
		BrowserPages:        generator,
		ActionLogs:          actions.LogsRoot(paths.Dir),
		Terminals:           terminals,
		Archive:             fileLabels,
	}
	// Only a worker that owns the chat ledger can stage a promotion.
	if runtime.GOOS == "linux" || runtime.GOOS == "darwin" {
		serviceOptions.StageChatPromotion = agents.StageChatPromotion
	}
	// Accept a single installed executable, never a shell command supplied by a checkout.
	if worker := opts.Getenv("LGTM_OPENPENCIL_WORKER"); worker != "" {
		if !filepath.IsAbs(worker) {
			logger.Error("runner_start_failed", "message", "LGTM_OPENPENCIL_WORKER must name an absolute executable path.")
			return 1
		}
		if info, err := os.Stat(worker); err != nil || !info.Mode().IsRegular() || (runtime.GOOS != "windows" && info.Mode().Perm()&0111 == 0) {
			logger.Error("runner_start_failed", "message", "The OpenPencil worker executable is unavailable.")
			return 1
		}
		editor := designsession.New([]string{worker})
		defer editor.Close()
		rooms := designroom.New(editor, remoteLocator)
		defer rooms.Close()
		serviceOptions.Designs = rooms
	}
	services := serve.New(serviceOptions)
	linkOptions.Serve = func(ctx context.Context, stream link.ServiceStream) error { return services.Serve(ctx, stream) }
	// The test runner takes the jobs of a machine with the role Tests (stage 2, part 11).
	tests, err := newTestRunner(opts, paths.Dir, linkOptions.Calls, linkOptions.Isolation, logger)
	if err != nil {
		logger.Error("runner_start_failed", "code", "test_runner_failed", "message", err.Error())
		return 1
	}
	linkOptions.Tests = tests
	// The sandbox of the machine (stage 2, part 12). The first Facts of the run probes it, and the
	// agents' slice follows the free memory while the link runs.
	limits, stopLimits := context.WithCancel(ctx)
	go linkOptions.Isolation.RunLimits(limits)
	outcome, err = runLink(ctx, linkOptions)
	stopLimits()
	return linkExitStatus(outcome, err, logger)
}

// watchUICapture writes whether the machine can capture an interface. A check that ran out of time
// on a busy machine leaves that open, so it runs again until it has an answer. A capture never waits
// for this check: it opens its own browser.
func watchUICapture(ctx context.Context, logger *slog.Logger, check func(context.Context) error, again time.Duration) {
	for {
		err := check(ctx)
		if ctx.Err() != nil {
			return
		}
		if err == nil {
			logger.Info("ui_capture_available")
			return
		}
		if !errors.Is(err, serve.ErrUIBusy) {
			logger.Warn("ui_capture_unavailable", "message", err.Error())
			return
		}
		logger.Warn("ui_capture_unchecked", "message", err.Error())
		select {
		case <-ctx.Done():
			return
		case <-time.After(again):
		}
	}
}

func linkExitStatus(outcome link.RunOutcome, err error, logger *slog.Logger) int {
	if errors.Is(err, link.ErrStoreUnsafe) {
		return unsafeStoreExitStatus
	}
	if err != nil {
		return 1
	}
	switch outcome {
	case link.RunStopped, link.RunRecoveryStop:
		return 0
	case link.RunRestart:
		logger.Info("link_restart_requested", "message", "The server requested a runner restart.")
		return 75
	default:
		logger.Error("link_stopped", "code", "invalid_outcome", "message", "The link returned an invalid outcome.")
		return 1
	}
}

// newActionRunner makes the agent supervisor of the machine's actions. A run gets the agents' environment, in
// a checkout that the runner knows.
func newActionRunner(opts Options, stateDir string, settings config.Settings, calls *link.Calls, isolation *agents.Isolation, logger *slog.Logger) (*actions.Runner, error) {
	locator := checkout.Locator{Workspace: filepath.Clean(settings.RepositoriesFolder), StateDir: stateDir}
	return actions.New(actions.Options{
		SandboxProgram:     isolation.JobSandboxProgram,
		DisableToolInstall: toolsets.Disabled(opts.Getenv(toolsets.DisableVariable)),
		StateDir:           stateDir,
		Workspace:          filepath.Clean(settings.RepositoriesFolder),
		Env:                runnerEnvironment(opts.Getenv, settings.AgentEnvironment),
		Check: func(ctx context.Context, path string) (string, error) {
			opened, err := locator.Open(ctx, path)
			if err != nil {
				return "", err
			}
			defer opened.Close()
			return opened.Path, nil
		},
		Token: func(ctx context.Context, folderID string) (string, error) {
			reply, err := calls.GetPushToken(ctx, folderID)
			return reply.GetToken(), err
		},
		Logger: logger,
	})
}

// sweepActionLogs removes the logs of action runs 7 days after their last change, at the start and
// then each hour.
func sweepActionLogs(ctx context.Context, root string, logger *slog.Logger) {
	ticker := time.NewTicker(time.Hour)
	defer ticker.Stop()
	for {
		if err := actions.SweepLogs(root, time.Now()); err != nil {
			logger.Warn("action_logs_cleanup_failed", "message", "Could not remove the old logs of action runs.")
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// Managed launches receive the runner's base environment without agent settings.
func newPreviewRunner(opts Options, stateDir string, settings config.Settings, isolation *agents.Isolation, logger *slog.Logger) (*previews.Runner, error) {
	locator := checkout.Locator{Workspace: filepath.Clean(settings.RepositoriesFolder), StateDir: stateDir}
	return previews.New(previews.Options{
		SandboxProgram: isolation.JobSandboxProgram,
		Scripted:       opts.Runner != nil && opts.Runner.Bubblewrap == "",
		StateDir:       stateDir,
		Env:            runnerEnvironment(opts.Getenv, nil),
		Check: func(ctx context.Context, path string) (string, error) {
			opened, err := locator.Open(ctx, path)
			if err != nil {
				return "", err
			}
			defer opened.Close()
			return opened.Path, nil
		},
		Logger: logger,
	})
}

// runnerSignInSource reads the known sign-in files of the owner's harnesses and the cached
// sessions of this runner. The output filter masks the credentials from those files.
func runnerSignInSource(opts Options) func() ([]string, error) {
	home := opts.Getenv("HOME")
	var codex, sessions, cursor, cursorSessions, antigravitySessions func() ([]string, error)
	if home != "" {
		codex = codexRunnerSignInReader(filepath.Join(home, ".codex", "auth.json"))
	}
	if runtime.GOOS == "linux" {
		xdg := opts.Getenv("XDG_CONFIG_HOME")
		if xdg == "" && home != "" {
			xdg = filepath.Join(home, ".config")
		}
		if filepath.IsAbs(xdg) {
			cursor = func() ([]string, error) {
				return readCursorSignInValues(filepath.Join(xdg, "cursor", "auth.json"))
			}
		}
	}
	// These are the cached sessions that the runner holds for the server's sign-ins.
	stateDir := opts.StateDir
	if stateDir == "" {
		stateDir, _ = config.StateDir(opts.Getenv)
	}
	if filepath.IsAbs(stateDir) {
		sessions = codexSessionsReader(filepath.Clean(stateDir))
		antigravitySessions = func() ([]string, error) {
			return agents.AntigravityProfileSecrets(stateDir)
		}
		root := filepath.Join(stateDir, "sign-ins", "cursor")
		cursorSessions = func() ([]string, error) {
			entries, err := os.ReadDir(root)
			if errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
				// There are no cached sessions when the state path is a file.
				return nil, nil
			}
			if err != nil {
				return nil, link.ErrCredentialScreening
			}
			var values []string
			for _, entry := range entries {
				if !entry.IsDir() {
					continue
				}
				more, err := readCursorSignInValues(filepath.Join(root, entry.Name(), "credentials", "auth.json"))
				if err != nil {
					return nil, err
				}
				values = append(values, more...)
			}
			return values, nil
		}
	}
	if fixture := opts.Runner; fixture != nil && fixture.SignInPath != "" {
		return joinSignInSources(claudeRunnerSignInReader(opts.Getenv, fixture.SignInPath, true), codex, sessions, cursor, cursorSessions, antigravitySessions)
	}
	if home == "" {
		return joinSignInSources(sessions, cursor, cursorSessions, antigravitySessions)
	}
	return joinSignInSources(claudeRunnerSignInReader(opts.Getenv, claudeSignInPath(home), true), codex, sessions, cursor, cursorSessions, antigravitySessions)
}

func readCursorSignInValues(path string) ([]string, error) {
	file, err := openScreeningFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, link.ErrCredentialScreening
	}
	defer file.Close()
	const limit = 32768
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > limit {
		return nil, link.ErrCredentialScreening
	}
	data, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil || len(data) > limit {
		return nil, link.ErrCredentialScreening
	}
	values, _ := agents.CursorSessionSecrets(data)
	if values == nil {
		return nil, link.ErrCredentialScreening
	}
	return secretForms(values...), nil
}

// claudeSignInPath returns the owner's own sign-in file of Claude Code. An agent runs in a harness
// folder of its own with a sign-in of the server since stage 2, part 6, but it still runs as the
// owner's user and could read this file, so the filter keeps masking it (rule 34, issue 1791).
func claudeSignInPath(home string) string {
	return filepath.Join(home, ".claude", ".credentials.json")
}

// fixtureKeeperClientWait is how long a keeper of a scripted test runner waits without a runner.
const fixtureKeeperClientWait = 2 * time.Minute

// KeeperLogName is the file of the state folder to which the keepers of the runner's agents append
// their log, for example the refusal of a start report (issue 1819).
const KeeperLogName = "keepers.log"

// scanOptions returns where the runner's scan looks for harnesses. The cache of pinned parts is the
// folder adapter of the state folder that the runner opened, where the agent supervisor installs them, also
// when Options.StateDir names a folder apart from the environment's.
func scanOptions(getenv func(string) string, stateDir string) harness.ScanOptions {
	options := harness.DefaultScanOptions(getenv)
	options.AdapterCache = filepath.Join(stateDir, "adapter")
	return options
}

// runnerOptions holds the agent supervisor's options that every runner shares: its limits, its environment
// and the output filter of the link, which the keepers of its agents apply too.
func runnerOptions(linkOptions *link.RunOptions, opts Options, stateDir string) agents.Options {
	filter := linkOptions.Filter
	settings := agents.Options{
		StateDir: stateDir, Limit: int(linkOptions.Settings.AgentLimit), Env: runnerEnvironment(opts.Getenv, linkOptions.Settings.AgentEnvironment),
		AntigravityImportXDG: opts.Getenv("XDG_CONFIG_HOME"),
		Filter: agents.OutputFilter{
			NewText: func() agents.TextStream { return filter.NewTextStream() },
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
		// Every agent runs in a keeper, which outlives this process. The runner's end detaches.
		Keepers: true,
		// The keepers mask every value that the link's filter masks: the sign-in values that its
		// source reads, the machine key and each connection token, also one that rotated (issue 1866).
		Secrets:        filter.Secrets,
		SecretsChanged: filter.Changed(),
		// An agent's refusals reach the runner's log (issue 1819).
		Logger: linkOptions.Logger,
		// A keeper writes its log to a file of the state folder, not to this process's standard
		// error, which a parent can wait on until every holder closes it (issue 1819).
		KeeperLog: filepath.Join(stateDir, KeeperLogName),
	}
	if calls := linkOptions.Calls; calls != nil {
		// A start or a description fetches the sign-in that it names, and the filter learns the
		// secret first (stage 2, part 6).
		settings.SignIns = filteredSignIns{calls: calls, filter: filter}
		// A sign-in attempt stores what it read, after the filter learned it (rules 64, 66 and 74).
		settings.SignInStore = filteredSignIns{calls: calls, filter: filter, puts: calls}
		// A start fetches its agent files and the values of its secrets, and the filter learns each
		// value before a launch holds it (stage 2, part 10, rules 15e, 15f and 23).
		settings.StartFiles = filteredStartFiles{Calls: calls, filter: filter}
		stateDir := settings.StateDir
		settings.RestoreSession = func(ctx context.Context, agent, start, harness, session, checkout string) error {
			return calls.RestoreSession(ctx, stateDir, agent, start, harness, session, checkout)
		}
	}
	return settings
}

// filteredStartFiles is the runner's caller of GetStartFiles and GetStartSecrets. MaskStartSecrets
// adds every form that secretForms makes of each value to the output filter, so the keepers get it
// through FilterSecrets (stage 2, part 10, rule 15f).
type filteredStartFiles struct {
	*link.Calls
	filter *link.OutgoingFilter
}

func (s filteredStartFiles) MaskStartSecrets(values ...string) {
	s.filter.AddSecrets(secretForms(values...)...)
}

func configureRunner(linkOptions *link.RunOptions, opts Options, stateDir string) error {
	settings := runnerOptions(linkOptions, opts, stateDir)
	if fixture := opts.Runner; fixture != nil {
		settings.HelperExecutable = fixture.HelperExecutable
		if fixture.Archive != nil {
			settings.AdapterCacheDir = filepath.Join(stateDir, "adapter")
		} else {
			settings.Launch = agents.ScriptedLaunch(fixture.AdapterPath, fixture.AdapterSHA256, fixture.ScriptDirectory)
		}
		settings.Checkpoint = fixture.Checkpoint
		// A keeper of a scripted test runner ends within minutes when its test is gone.
		settings.KeeperClientWait = fixtureKeeperClientWait
		linkOptions.RunnerCheckpoint = fixture.Checkpoint
		linkOptions.StoreOptions.MaxBytes = int64(fixture.BufferBytes)
	} else {
		// The normal runner runs the pinned adapter from its private cache in the state folder.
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
	linkOptions.NewRunner = func(ctx context.Context, runtime agents.Runtime) (*agents.Runner, error) {
		options := settings
		options.MachineID = runtime.MachineID
		options.RunID, options.Emit, options.SpaceAvailable = runtime.RunID, runtime.Emit, runtime.SpaceAvailable
		options.Workspace, options.Instructions, options.Tools = runtime.Workspace, runtime.Instructions, runtime.Tools
		options.KeeperTaken, options.Previews = runtime.KeeperTaken, runtime.Previews
		// Every launch runs in the machine's sandbox (stage 2, part 12).
		options.Isolation = linkOptions.Isolation
		return agents.New(ctx, options)
	}
	return nil
}

// newIsolation returns the sandbox of the runner's agents. The normal runner probes the system's
// bubblewrap or the pinned one of its adapter cache, and puts its agents into the agents' slice. A
// scripted runner of a test probes the program of its fixture, or stands in for a working sandbox.
func newIsolation(ctx context.Context, opts Options, stateDir, helper string) *agents.Isolation {
	home := opts.Getenv("HOME")
	searchPath := opts.Getenv("PATH")
	if searchPath != "" {
		searchPath = toolpath.SearchPath(searchPath, home)
	}
	options := agents.IsolationOptions{StateFolder: stateDir, Home: home, RunnerProgram: helper, SearchPath: searchPath,
		DisableToolInstall: toolsets.Disabled(opts.Getenv(toolsets.DisableVariable))}
	if fixture := opts.Runner; fixture != nil {
		options.Bubblewrap = fixture.Bubblewrap
		options.Pasta = fixture.Pasta
		options.StandIn = fixture.Bubblewrap == ""
	} else {
		options.AdapterCacheDir = filepath.Join(stateDir, "adapter")
		options.Limits = true
		for _, name := range []string{"XDG_RUNTIME_DIR", "DBUS_SESSION_BUS_ADDRESS"} {
			if value := opts.Getenv(name); value != "" {
				options.ScopeVariables = append(options.ScopeVariables, name+"="+value)
			}
		}
	}
	return agents.NewIsolation(ctx, options)
}

// runnerEnvironment returns the environment of every agent: the fixed names, the user's runtime
// folder and session bus from the runner's service when it has them, and the owner's pairs of
// agent_environment with the entry that declares their names to the agent supervisor's guard. An owner's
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
			value = toolpath.SearchPath(value, getenv("HOME"))
		}
		if value != "" && !listed[name] {
			env = append(env, name+"="+value)
		}
	}
	return append(env, agents.AgentEnvironment(owner)...)
}

func withDefaults(opts Options) Options {
	if opts.Getenv == nil {
		opts.Getenv = runnerEnv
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
			return nil, errors.New("Set LGTM_RUNNER_STATE_DIR to an absolute state folder path.")
		}
	} else if !filepath.IsAbs(dir) {
		return nil, errors.New("The runner state folder path must be absolute.")
	}
	folder, err := state.Open(dir)
	var refused *state.RefusedFolder
	switch {
	case errors.As(err, &refused):
		return nil, refused
	case errors.Is(err, state.ErrFolderLocked):
		return nil, errors.New("Another runner is using the state folder.")
	case err != nil:
		return nil, errors.New("Could not open the private runner state folder.")
	default:
		return folder, nil
	}
}

// reportStateFailure names a refused folder. The desktop reads the code, the folder and the
// permissions of this record, and shows them to the person.
func reportStateFailure(logger *slog.Logger, event string, err error) {
	var refused *state.RefusedFolder
	if !errors.As(err, &refused) {
		logger.Error(event, "code", "state_open_failed", "message", err.Error())
		return
	}
	details := []any{"code", "folder_refused", "message", "Another account owns, can open or can change a folder that this runner needs.",
		"folder", refused.Path, "foreign", refused.Foreign}
	if refused.Permissions != 0 {
		details = append(details, "permissions", fmt.Sprintf("%03o", refused.Permissions))
	}
	logger.Error(event, details...)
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
	case "wrong_computer":
		return code, "The join token is for another computer."
	case "host_already_joined":
		return code, "This computer is already a machine of this server."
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

// The test options of the test runner, read from the runner's environment, because runnertest
// mirrors Options field by field. The paired checks set them through their Getenv.
const (
	// testStopMinimumVariable replaces the least time after which the runner stops a test, 60
	// seconds (stage 2, part 11, rule 34), with a duration such as 2s.
	testStopMinimumVariable = "LGTM_RUNNER_TEST_STOP_MINIMUM"
	// testMemoryCapVariable replaces the cap of memory of a run (rule 64) with a number of bytes.
	testMemoryCapVariable = "LGTM_RUNNER_TEST_MEMORY_CAP_BYTES"
	// testOSVariable replaces the operating system that the runner reports and whose legs its
	// agent supervisor takes, linux or macos, so that a paired check has an agent supervisor of macOS on Linux (check
	// T8).
	testOSVariable = "LGTM_RUNNER_TEST_OS"
	// scratchSweepVariable replaces the hour between two sweeps of scratch files (stage 2, part 9,
	// sprint J) with a duration such as 1s, so that a paired check sees a sweep at once.
	scratchSweepVariable = "LGTM_RUNNER_SCRATCH_SWEEP_INTERVAL"
)

// testSystemNames are the variables of the runner that the test runner's own helpers get: Docker,
// systemd and the PostgreSQL programs. A test process never sees them.
var testSystemNames = []string{"HOME", "XDG_RUNTIME_DIR", "DOCKER_HOST", "DOCKER_CONTEXT", "DOCKER_CONFIG", "DOCKER_CERT_PATH", "DOCKER_TLS_VERIFY"}

// scratchSweepInterval returns the time between two sweeps of scratch files: an hour, or the
// duration of LGTM_RUNNER_SCRATCH_SWEEP_INTERVAL.
func scratchSweepInterval(opts Options) (time.Duration, error) {
	value := opts.Getenv(scratchSweepVariable)
	if value == "" {
		return labels.SweepInterval, nil
	}
	interval, err := time.ParseDuration(value)
	if err != nil || interval <= 0 {
		return 0, errors.New(scratchSweepVariable + " is not a positive duration")
	}
	return interval, nil
}

// newTestRunner makes the test runner of the runner. Its sources come through the calls beside
// the stream.
func newTestRunner(opts Options, stateDir string, calls *link.Calls, isolation *agents.Isolation, logger *slog.Logger) (*testrun.Runner, error) {
	env := testrun.BaseEnvironment(opts.Getenv)
	system := append([]string(nil), env...)
	for _, name := range testSystemNames {
		if value := opts.Getenv(name); value != "" {
			system = append(system, name+"="+value)
		}
	}
	runnerOptions := testrun.Options{
		StateDir: stateDir, Env: env, SystemEnv: system, Logger: logger,
		SandboxProgram:     isolation.JobSandboxProgram,
		DisableToolInstall: toolsets.Disabled(opts.Getenv(toolsets.DisableVariable)),
	}
	if value := opts.Getenv(testStopMinimumVariable); value != "" {
		minimum, err := time.ParseDuration(value)
		if err != nil || minimum <= 0 {
			return nil, errors.New(testStopMinimumVariable + " is not a positive duration")
		}
		runnerOptions.StopMinimum = minimum
	}
	if value := opts.Getenv(testMemoryCapVariable); value != "" {
		capBytes, err := strconv.ParseUint(value, 10, 64)
		if err != nil || capBytes == 0 {
			return nil, errors.New(testMemoryCapVariable + " is not a positive number of bytes")
		}
		runnerOptions.MemoryCapBytes = capBytes
	}
	switch value := opts.Getenv(testOSVariable); value {
	case "":
	case "linux", "macos":
		runnerOptions.OS = value
	default:
		return nil, errors.New(testOSVariable + " is neither linux nor macos")
	}
	if facts, err := sysinfo.ReadFacts(opts.Version); err == nil {
		runnerOptions.Processors, runnerOptions.MemoryBytes = int(facts.Cores), facts.MemoryBytes
	}
	if calls != nil {
		runnerOptions.Fetch = func(ctx context.Context, jobID, treeID string, out io.Writer) error {
			_, err := calls.GetTestSource(ctx, jobID, treeID, out)
			return err
		}
	}
	return testrun.New(runnerOptions)
}
