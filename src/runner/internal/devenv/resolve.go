// Package devenv selects development tools for one checkout. The
// checkout may constrain versions, but never supplies a program or a path.
package devenv

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/config"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/toolpath"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/toolsets"
)

// Selection travels with the agent launch. The child environment is rebuilt
// after the guard filters secrets, so never serialize the input environment.
type Selection struct {
	Bins     []string
	ReadOnly []string
	Versions map[string]string
}

// Apply prepends only the selected tools, preserving the caller's isolation
// settings. A pinned Go must not redirect to a different, downloaded compiler.
func (s Selection) Apply(env []string) []string {
	if len(s.Bins) == 0 {
		return slices.Clone(env)
	}
	overrides := []string{"PATH=" + joinPath(s.Bins, filepath.SplitList(variable(env, "PATH")))}
	if s.Versions["go"] != "" {
		overrides = append(overrides, "GOTOOLCHAIN=local", "GOENV=off")
	}
	if s.Versions["node"] != "" {
		overrides = append(overrides, "COREPACK_ENABLE_NETWORK=0", "COREPACK_ENABLE_AUTO_PIN=0", "npm_config_manage_package_manager_versions=false", "YARN_IGNORE_PATH=1")
	}
	out := make([]string, 0, len(env)+len(overrides))
	for _, entry := range env {
		name, _, _ := strings.Cut(entry, "=")
		if name == "GOROOT" && s.Versions["go"] != "" {
			continue
		}
		if !slices.ContainsFunc(overrides, func(item string) bool { return strings.HasPrefix(item, name+"=") }) {
			out = append(out, entry)
		}
	}
	return append(out, overrides...)
}

func variable(env []string, name string) string {
	for i := len(env) - 1; i >= 0; i-- {
		if path, ok := strings.CutPrefix(env[i], name+"="); ok {
			return path
		}
	}
	return ""
}

func joinPath(prefix, rest []string) string {
	dirs := slices.Clone(prefix)
	for _, dir := range rest {
		if filepath.IsAbs(dir) && !slices.Contains(dirs, dir) {
			dirs = append(dirs, dir)
		}
	}
	return strings.Join(dirs, string(os.PathListSeparator))
}

// Options names the runner's state folder and its installation setting.
type Options struct {
	StateDir       string
	DisableInstall bool
	// Installing reports a missing tool just before its installation starts.
	Installing func(name string)
}

// Resolve reads the checkout requirements and selects installed tools from the trusted
// runner environment. Apply its result separately to the scrubbed child environment.
func Resolve(ctx context.Context, checkout string, env []string, opts ...Options) (Selection, error) {
	return ResolveForTest(ctx, checkout, env, nil, opts...)
}

// ResolveForTest intersects the approved suite's minimum versions with the
// checkout's declarations. No tool names from a suite become commands.
func ResolveForTest(ctx context.Context, checkout string, env []string, minimum map[string]string, opts ...Options) (Selection, error) {
	options := scanOptions(env, opts)
	return resolve(ctx, checkout, env, minimum, options,
		toolsets.Engine{Root: toolsFolder(options.StateDir)}.Install)
}

type installer func(context.Context, string, string, func(string) bool, []string) error

func resolve(ctx context.Context, checkout string, env []string, minimum map[string]string, options Options, install installer) (Selection, error) {
	key := resolutionKey{checkout, variable(env, "HOME"), variable(env, "PATH"), options.StateDir}
	var stamp checkoutStamp
	cacheable := len(minimum) == 0 && filepath.IsAbs(checkout)
	if cacheable {
		stamp, cacheable = readCheckoutStamp(checkout)
		if cacheable {
			if cached, ok := key.recall(stamp); ok {
				if err := ctx.Err(); err != nil {
					return Selection{}, err
				}
				return cached, nil
			}
		}
	}
	req, err := readRequirements(checkout)
	if err != nil {
		return Selection{}, fmt.Errorf("development environment: %w", err)
	}
	if err := req.finish(minimum); err != nil {
		return Selection{}, err
	}
	names := req.all()
	if len(names) == 0 {
		if cacheable {
			key.remember(stamp, Selection{}, nil)
		}
		return Selection{}, nil
	}
	root, err := filepath.EvalSymlinks(checkout)
	if err != nil || !filepath.IsAbs(root) {
		return Selection{}, errors.New("cannot locate the checkout for tool selection")
	}
	scan, closeScan, err := newScan(ctx, root, env, options.StateDir)
	if err != nil {
		return Selection{}, err
	}
	selected, missing := scan.collect(&req, names)
	closeScan()
	installErrors := map[string]error{}
	if len(missing) > 0 && !options.DisableInstall && toolsFolder(options.StateDir) != "" {
		// Node goes first so a package manager can be checked against it. A
		// failure leaves independent tools eligible for installation.
		for _, name := range names {
			if _, needed := missing[name]; !needed {
				continue
			}
			if ctx.Err() != nil {
				break
			}
			bins, _ := orderBins(selected)
			want := req.named(name)
			if options.Installing != nil {
				options.Installing(name)
			}
			installErrors[name] = install(ctx, name, want.exact(), want.matches, bins)
			if name == "node" && installErrors[name] == nil {
				scan, closeScan, err := newScan(ctx, root, env, options.StateDir)
				if err != nil {
					return Selection{}, err
				}
				if node, err := scan.find("node", *want, nil, nil); err == nil {
					selected = append(selected, node)
				}
				closeScan()
			}
		}
		scan, closeScan, err := newScan(ctx, root, env, options.StateDir)
		if err != nil {
			return Selection{}, err
		}
		selected, missing = scan.collect(&req, names)
		closeScan()
	}
	if len(missing) > 0 {
		var lines []string
		for _, name := range names {
			if err := missing[name]; err != nil {
				line := err.Error()
				if cause := installErrors[name]; cause != nil {
					line += ". Installation: " + cause.Error()
				}
				lines = append(lines, line)
			}
		}
		if options.DisableInstall {
			lines = append(lines, "Automatic installation is disabled on this runner.")
		}
		return Selection{}, fmt.Errorf("development environment requires these tools:\n%s", strings.Join(lines, "\n"))
	}
	s := Selection{Versions: map[string]string{}}
	for _, t := range selected {
		t.reportVersions(s.Versions)
		for _, root := range t.roots {
			if !slices.Contains(s.ReadOnly, root) {
				s.ReadOnly = append(s.ReadOnly, root)
			}
		}
	}
	var ok bool
	s.Bins, ok = orderBins(selected)
	if !ok {
		return Selection{}, errors.New("installed tools changed during selection")
	}
	if cacheable {
		key.remember(stamp, s, selected)
	}
	return s, nil
}

// Find all requirements even if one tool is absent. A compatible Node
// installation can depend on the required package manager that runs with it.
func (s *scan) collect(req *requirements, names []string) ([]tool, map[string]error) {
	var selected []tool
	missing := map[string]error{}
	var paired tool
	for _, name := range names {
		if name == paired.name {
			continue
		}
		var compatible func(tool) error
		if name == "node" && nodeManager(req.managerName) {
			compatible = func(node tool) error {
				var err error
				paired, err = s.find(req.managerName, req.manager, []tool{node}, nil)
				return err
			}
		}
		t, err := s.find(name, *req.named(name), selected, compatible)
		if err != nil {
			missing[name] = err
			continue
		}
		selected = append(selected, t)
		if name == "node" && paired.name != "" {
			selected = append(selected, paired)
		}
	}
	return selected, missing
}

func scanOptions(env []string, opts []Options) Options {
	options := Options{StateDir: variable(env, config.StateDirVariable)}
	if len(opts) > 0 {
		options = opts[0]
	}
	options.DisableInstall = options.DisableInstall || toolsets.Disabled(variable(env, toolsets.DisableVariable))
	return options
}

func toolsFolder(state string) string {
	if filepath.IsAbs(state) && filepath.Clean(state) != "/" {
		return filepath.Join(state, "tools")
	}
	return ""
}

// Available reports installed capabilities for the server's minimum-version
// check. Each job still checks its own selected versions against its suite.
func Available(ctx context.Context, env []string, opts ...Options) map[string]string {
	scan, closeScan, err := newScan(ctx, "", env, scanOptions(env, opts).StateDir)
	if err != nil {
		return nil
	}
	defer closeScan()
	found := map[string]string{}
	var node []tool
	for _, name := range toolsets.Names() {
		var use []tool
		if nodeManager(name) {
			if len(node) == 0 {
				continue
			}
			use = node
		}
		if t, err := scan.find(name, requirement{}, use, nil); err == nil {
			t.reportVersions(found)
			if name == "node" {
				node = []tool{t}
			}
		}
	}
	return found
}

type tool struct {
	name, binary, version, bin string
	roots                      []string
	probed                     os.FileInfo
	managed                    bool
}

func (t tool) reportVersions(found map[string]string) {
	found[t.name] = t.version
	if t.name == "python" && t.binary == "python3" {
		found["python3"] = t.version
	}
}

// Choose a PATH order in which each selected executable wins. For example,
// an unrelated pnpm beside Node must not shadow the requested pnpm.
func orderBins(tools []tool) ([]string, bool) {
	var bins []string
	for _, t := range tools {
		if !slices.Contains(bins, t.bin) {
			bins = append(bins, t.bin)
		}
	}
	var ordered []string
	for len(bins) > 0 {
		i := slices.IndexFunc(bins, func(dir string) bool {
			for _, t := range tools {
				if t.bin != dir && !slices.Contains(ordered, t.bin) && executable(filepath.Join(dir, t.binary)) {
					return false
				}
			}
			return true
		})
		if i < 0 {
			return nil, false
		}
		ordered = append(ordered, bins[i])
		bins = slices.Delete(bins, i, i+1)
	}
	return ordered, true
}

type scan struct {
	ctx                     context.Context
	home, checkout, scratch string
	state, tools            string
	path                    []string
	trusted                 func(string) bool
}

func newScan(ctx context.Context, checkout string, env []string, state string) (*scan, func(), error) {
	// The isolated worker resolves its own installations. Probing native
	// Windows executables would expose the host and report unusable tools.
	if runtime.GOOS == "windows" {
		return nil, nil, errors.New("development environment: installed tool selection requires an isolated worker on Windows")
	}
	scratch, err := os.MkdirTemp("", "studio-tools-")
	if err != nil {
		return nil, nil, errors.New("cannot prepare a private tool version check")
	}
	home := variable(env, "HOME")
	if resolved, err := filepath.EvalSymlinks(state); state != "" && err == nil {
		state = resolved
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	s := &scan{ctx: ctx, home: home, checkout: checkout, scratch: scratch, state: state, tools: toolsFolder(state),
		path: filepath.SplitList(variable(env, "PATH")), trusted: toolpath.ToolCheck(home)}
	return s, func() { cancel(); _ = os.RemoveAll(scratch) }, nil
}

// With no checkout constraint the capability scan wants the highest
// installed version. A launch wants the first compatible installation.
func (s *scan) find(name string, req requirement, selected []tool, compatible func(tool) error) (tool, error) {
	var fallback, best tool
	var found []string
	var shadowed bool
	seen := map[string]bool{}
	dirs := s.candidates(name, selected)
	for _, dir := range dirs {
		if s.ctx.Err() != nil {
			break
		}
		t, ok := s.installation(dir, name, req.program)
		if !ok || seen[t.bin] {
			continue
		}
		seen[t.bin] = true
		bins, ok := orderBins(append(slices.Clone(selected), t))
		if !ok {
			shadowed = true
			continue
		}
		program := filepath.Join(t.bin, t.binary)
		t.probed, _ = os.Stat(program)
		t.version = toolsets.Probe(s.ctx, name, program, s.scratch, bins)
		if t.version == "" {
			continue
		}
		if versionDir := filepath.Dir(t.bin); toolsets.ManagedVersion(s.tools, versionDir) &&
			filepath.Base(filepath.Dir(versionDir)) == name && filepath.Base(versionDir) != t.version {
			continue
		}
		if !req.matches(t.version) {
			if len(found) < 4 && !slices.Contains(found, t.version) {
				found = append(found, t.version)
			}
			continue
		}
		if compatible != nil {
			if err := compatible(t); err != nil {
				if fallback.version == "" {
					fallback = t
				}
				continue
			}
		}
		if req.required() {
			return t, nil
		}
		if toolsets.CompareVersions(t.version, best.version) > 0 {
			best = t
		}
	}
	if fallback.version != "" {
		return fallback, nil
	}
	if best.version != "" {
		return best, nil
	}
	detail := "no working installation found"
	if len(found) > 0 {
		detail = "found versions " + strings.Join(found, ", ")
	}
	if shadowed {
		detail += " with conflicting executables on the search path"
	}
	if err := s.ctx.Err(); err != nil {
		detail += " (" + err.Error() + ")"
	}
	return tool{}, fmt.Errorf("%s (%s): %s. Looked in %s", name, req, detail, s.locations(name))
}

// InstalledNode searches trusted installations without consulting a checkout
// or downloading a runtime. Prefer the first installation that passes the
// extra check. A caller can still use the fallback for simpler operations.
func InstalledNode(ctx context.Context, env []string, state, minimum, companion string, prefer func(context.Context, string, string) error) (string, bool, error) {
	var req requirement
	if err := req.add("Node.js", ">="+minimum); err != nil {
		return "", false, err
	}
	scan, closeScan, err := newScan(ctx, "", env, state)
	if err != nil {
		return "", false, err
	}
	defer closeScan()
	// The signed desktop carries a standalone Node binary. It need not
	// be a bin directory that could be exposed to an agent's checkout.
	if filepath.IsAbs(companion) && regular(companion) && scan.trusted(companion) && !inside(companion, scan.state) {
		version := toolsets.Probe(scan.ctx, "node", companion, scan.scratch, nil)
		if version != "" && req.matches(version) && (prefer == nil || prefer(scan.ctx, companion, scan.scratch) == nil) {
			return companion, true, nil
		}
	}
	compatible := false
	node, err := scan.find("node", req, nil, func(t tool) error {
		if prefer != nil {
			if err := prefer(scan.ctx, filepath.Join(t.bin, t.binary), scan.scratch); err != nil {
				return err
			}
		}
		compatible = true
		return nil
	})
	if err != nil {
		return "", false, err
	}
	if err := ctx.Err(); err != nil {
		return "", false, err
	}
	return filepath.Join(node.bin, node.binary), compatible, nil
}
