package harness

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/config"
)

// Problem says why a harness is not installed. It stays on the machine.
type Problem string

// The problems a scan can report.
const (
	ProblemNone      Problem = ""
	ProblemNotFound  Problem = "not found"
	ProblemTimedOut  Problem = "timed out"
	ProblemFailed    Problem = "failed to run"
	ProblemNoVersion Problem = "no version in output"
	ProblemUntrusted Problem = "untrusted folder"
)

// Found is the result of the scan for one harness. Only Harness, Version and Path leave the machine.
// The path leaves it since stage 2, part 10, rule 50. A harness that runs from the runner's cache of
// pinned parts has no path.
type Found struct {
	Harness   Name
	Installed bool
	Version   string
	Path      string
	Problem   Problem
}

// ScanOptions say where to look. A Timeout of 0 means DefaultTimeout. Retries is how many more
// times the scan probes a harness whose probe failed to run, timed out or met an untrusted folder,
// each time with a fresh Timeout. Logger receives one line for each failed probe; nil logs nothing.
type ScanOptions struct {
	SearchPath []string
	Home       string
	Timeout    time.Duration
	Retries    int
	Logger     *slog.Logger
	// AdapterCache is the runner's cache of pinned parts, the folder adapter of its state folder.
	AdapterCache string
	// Pinned reports the version of a harness whose pinned parts are in the runner's cache. A
	// harness without a program on the search path counts as installed when it reports one (stage 2,
	// part 10, rule 51). The scan calls it from several goroutines at once. Nil looks only on the
	// search path.
	Pinned func(Name) (string, bool)
}

// The limits of one scan.
const (
	DefaultTimeout = 3 * time.Second
	WaitDelay      = time.Second
	// DefaultRetries gives a probe that failed under load, or while its program was still being
	// written, two more tries (issue 1848).
	DefaultRetries = 2
	// RetryDelay is the pause before the first retry. Each later retry waits one more RetryDelay.
	RetryDelay = 250 * time.Millisecond
)

// DefaultScanOptions splits PATH, reads HOME, and names the cache of pinned parts in the runner's
// state folder, where the runner's agent supervisor keeps it.
func DefaultScanOptions(getenv func(string) string) ScanOptions {
	options := ScanOptions{
		SearchPath: filepath.SplitList(getenv("PATH")),
		Home:       getenv("HOME"),
		Timeout:    DefaultTimeout,
		Retries:    DefaultRetries,
	}
	if state, err := config.StateDir(getenv); err == nil {
		options.AdapterCache = filepath.Join(state, "adapter")
	}
	return options
}

// Scan looks for the supported harnesses and returns one result for each, in the order of Definitions.
// It runs a harness only from a trusted folder (see walkTrusted), and the harness then finds
// its tools in its own folder, the trusted folders on the runner's search path, and the
// trusted system folders. A harness found only in an untrusted folder is reported with ProblemUntrusted.
func Scan(ctx context.Context, opts ScanOptions) []Found {
	return scan(ctx, opts, servicePolicy(runtime.GOOS, opts.Home, loadAccounts()), trustedSystemFolders())
}

func scan(ctx context.Context, opts ScanOptions, policy trustPolicy, system []string) []Found {
	dirs := cleanSearchPath(opts.SearchPath)
	var tools []string
	for _, dir := range dirs {
		if info, err := os.Stat(dir); err == nil && info.IsDir() && walkTrusted(dir, policy) {
			tools = append(tools, dir)
		}
	}
	probe := versionProbe{home: opts.Home, tools: cleanSearchPath(append(tools, system...)), policy: policy}
	timeout := opts.Timeout
	if timeout == 0 {
		timeout = DefaultTimeout
	}

	logger := opts.Logger
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}

	defs := Definitions()
	found := make([]Found, len(defs))
	var scans sync.WaitGroup
	for i, def := range defs {
		scans.Go(func() {
			// OpenCode always launches from the pin, even when another version is on PATH.
			if def.Name == OpenCode && opts.Pinned != nil && ctx.Err() == nil {
				if version, ok := opts.Pinned(def.Name); ok && version != "" {
					found[i] = Found{Harness: def.Name, Installed: true, Version: version}
					return
				}
			}
			found[i] = scanWithRetries(ctx, def, dirs, probe, timeout, max(opts.Retries, 0), logger)
			if def.Name == OpenCode || found[i].Installed || opts.Pinned == nil || ctx.Err() != nil {
				return
			}
			if version, ok := opts.Pinned(def.Name); ok && version != "" {
				found[i] = Found{Harness: def.Name, Installed: true, Version: version}
			}
		})
	}
	scans.Wait()
	return found
}

// scanWithRetries probes one harness, and probes it again after a problem that another try can
// solve: a program that failed to run, a spent budget, or an untrusted folder that a concurrent
// change of a parent folder can cause. A missing program and an output without a version are final.
// Each failed probe is logged with its cause, never with the path, which can name the home folder.
func scanWithRetries(ctx context.Context, def Definition, dirs []string, probe versionProbe, timeout time.Duration, retries int, logger *slog.Logger) Found {
	for attempt := 1; ; attempt++ {
		budget, cancel := context.WithTimeout(ctx, timeout)
		result, cause := scanHarness(budget, def, dirs, probe)
		cancel()
		if result.Problem == ProblemNone || result.Problem == ProblemNotFound {
			return result
		}
		logger.Warn("harness_probe_failed", "harness", string(def.Name), "problem", string(result.Problem),
			"cause", cause, "attempt", attempt)
		if result.Problem == ProblemNoVersion || attempt > retries || ctx.Err() != nil {
			return result
		}
		pause := time.NewTimer(time.Duration(attempt) * RetryDelay)
		select {
		case <-ctx.Done():
			pause.Stop()
			return result
		case <-pause.C:
		}
	}
}

func cleanSearchPath(paths []string) []string {
	var dirs []string
	seen := make(map[string]bool, len(paths))
	for _, dir := range paths {
		if !filepath.IsAbs(dir) {
			continue
		}
		dir = filepath.Clean(dir)
		if !seen[dir] {
			seen[dir] = true
			dirs = append(dirs, dir)
		}
	}
	return dirs
}

// versionProbe holds what every version probe of one scan shares.
type versionProbe struct {
	home   string
	tools  []string
	policy trustPolicy
}

// env returns the environment of a probe of a harness in dir: its own folder first,
// then the trusted service and system folders.
func (p versionProbe) env(dir string) []string {
	path := []string{dir}
	for _, tools := range p.tools {
		if tools != dir {
			path = append(path, tools)
		}
	}
	return []string{"PATH=" + strings.Join(path, string(os.PathListSeparator)), "HOME=" + p.home, "LANG=C"}
}

// The causes that a failed probe logs beside its problem.
const (
	causeBudget    = "the time budget ran out"
	causeUntrusted = "a folder from the program up to the root is not trusted"
	causeNoVersion = "the first line of the output has no version"
	causeNoStart   = "the program could not start"
)

// scanHarness returns the result of one probe and, for a problem, its cause. A budget that ends
// before the scan has tried every candidate is a timeout, not a missing program.
func scanHarness(ctx context.Context, def Definition, dirs []string, probe versionProbe) (Found, string) {
	result := Found{Harness: def.Name, Problem: ProblemNotFound}
	var cause string
	for _, program := range def.Programs {
		for _, dir := range dirs {
			if ctx.Err() != nil {
				if result.Problem == ProblemNotFound {
					result.Problem, cause = ProblemTimedOut, causeBudget
				}
				return result, cause
			}
			path := filepath.Join(dir, program)
			if _, err := os.Lstat(path); err != nil {
				continue
			}
			if !walkTrusted(path, probe.policy) {
				if result.Problem == ProblemNotFound {
					result.Problem, cause = ProblemUntrusted, causeUntrusted
					result.Path = path
				}
				continue
			}
			version, problem, why := readVersion(ctx, def, path, probe.home, probe.env(dir))
			if problem == ProblemNone {
				return Found{Harness: def.Name, Installed: true, Version: version, Path: path}, ""
			}
			if result.Problem == ProblemNotFound {
				result.Problem, cause = problem, why
				result.Path = path
			}
		}
	}
	return result, cause
}

// readVersion returns the version, or the problem and its cause. The cause of a program that ran
// is its exit status; the cause of one that could not start is the system's error number, such as
// "text file busy", because the whole error names the path.
func readVersion(ctx context.Context, def Definition, path, home string, env []string) (string, Problem, string) {
	if def.Name == Antigravity || def.Name == OpenCode {
		private, err := os.MkdirTemp("", "lgtm-harness-version-")
		if err != nil {
			return "", ProblemFailed, causeNoStart
		}
		defer os.RemoveAll(private)
		home = private
		env = []string{env[0], "HOME=" + home, "LANG=C"}
		if def.Name == OpenCode {
			env = append(env, "OPENCODE_DISABLE_AUTOUPDATE=1", "OPENCODE_DISABLE_MODELS_FETCH=1", "OPENCODE_DISABLE_PROJECT_CONFIG=1")
		} else {
			env = append(env, "AGY_CLI_DISABLE_AUTO_UPDATE=true")
		}
	}
	cmd := exec.CommandContext(ctx, path, "--version")
	cmd.Dir = home
	cmd.Env = env
	cmd.WaitDelay = WaitDelay
	var output firstLine
	cmd.Stdout = &output
	err := cmd.Run()
	if err != nil && !errors.Is(err, exec.ErrWaitDelay) {
		var exit *exec.ExitError
		if ctx.Err() != nil && (!errors.As(err, &exit) || exit.ExitCode() < 0) {
			return "", ProblemTimedOut, causeBudget
		}
		var errno syscall.Errno
		switch {
		case errors.As(err, &exit):
			return "", ProblemFailed, exit.String()
		case errors.As(err, &errno):
			return "", ProblemFailed, causeNoStart + ": " + errno.Error()
		default:
			return "", ProblemFailed, causeNoStart
		}
	}
	if !output.overflow {
		line := bytes.TrimSuffix(output.data[:output.size], []byte("\r"))
		if match := def.Version.FindSubmatch(line); len(match) > 1 {
			return string(match[1]), ProblemNone, ""
		}
	}
	return "", ProblemNoVersion, causeNoVersion
}

// firstLine captures at most four kibibytes while allowing the child to finish writing.
type firstLine struct {
	data     [4 * 1024]byte
	size     int
	done     bool
	overflow bool
}

func (w *firstLine) Write(p []byte) (int, error) {
	if !w.done {
		space := len(w.data) - w.size
		prefix := p[:min(len(p), space)]
		if newline := bytes.IndexByte(prefix, '\n'); newline >= 0 {
			prefix = prefix[:newline]
			w.done = true
		} else if len(p) > space {
			w.done = true
			w.overflow = true
		}
		w.size += copy(w.data[w.size:], prefix)
	}
	return len(p), nil
}
