// Package devenv selects already installed tools for one checkout. The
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

	"github.com/qnlbnsl/lgtm-studio/src/client/internal/harness"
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

// Resolve reads only PATH and HOME from the trusted client environment.
// Apply the returned selection separately to the scrubbed child environment.
func Resolve(ctx context.Context, checkout string, env []string) (Selection, error) {
	return ResolveForTest(ctx, checkout, env, nil)
}

// ResolveForTest intersects the approved suite's minimum versions with the
// checkout's declarations. No tool names from a suite become commands.
func ResolveForTest(ctx context.Context, checkout string, env []string, minimum map[string]string) (Selection, error) {
	req, err := readRequirements(checkout)
	if err != nil {
		return Selection{}, fmt.Errorf("development environment: %w", err)
	}
	if err := req.includeMinimums(minimum); err != nil {
		return Selection{}, err
	}
	if !req.node.required() && !req.goTool.required() {
		return Selection{}, nil
	}
	root, err := filepath.EvalSymlinks(checkout)
	if err != nil || !filepath.IsAbs(root) {
		return Selection{}, errors.New("cannot locate the checkout for tool selection")
	}
	scan, closeScan, err := newScan(ctx, root, env)
	if err != nil {
		return Selection{}, err
	}
	defer closeScan()
	var selected []tool
	if req.node.required() {
		// A broad engine range can admit several Node installations.
		// Pick one whose package manager can run under the very same PATH.
		var manager tool
		node, err := scan.find("node", req.node, nil, func(node tool) error {
			if !req.manager.required() {
				return nil
			}
			var err error
			manager, err = scan.find(req.managerName, req.manager, []tool{node}, nil)
			return err
		})
		if err != nil {
			return Selection{}, err
		}
		selected = append(selected, node)
		if req.manager.required() {
			selected = append(selected, manager)
		}
	}
	if req.goTool.required() {
		goTool, err := scan.find("go", req.goTool, selected, nil)
		if err != nil {
			return Selection{}, err
		}
		selected = append(selected, goTool)
	}
	s := Selection{Versions: map[string]string{}}
	for _, t := range selected {
		s.Versions[t.name] = t.version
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
	return s, nil
}

// Available reports installed capabilities for the server's minimum-version
// check. Each job still checks its own selected versions against its suite.
func Available(ctx context.Context, env []string) map[string]string {
	scan, closeScan, err := newScan(ctx, "", env)
	if err != nil {
		return nil
	}
	defer closeScan()
	found := map[string]string{}
	var node []tool
	for _, name := range []string{"node", "go", "pnpm", "npm", "yarn"} {
		var use []tool
		if name != "node" && name != "go" {
			if len(node) == 0 {
				continue
			}
			use = node
		}
		if t, err := scan.find(name, requirement{}, use, nil); err == nil {
			found[name] = t.version
			if name == "node" {
				node = []tool{t}
			}
		}
	}
	return found
}

type tool struct {
	name, version, bin string
	roots              []string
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
				if t.bin != dir && !slices.Contains(ordered, t.bin) && executable(filepath.Join(dir, t.name)) {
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
	path                    []string
	trusted                 func(string) bool
}

func newScan(ctx context.Context, checkout string, env []string) (*scan, func(), error) {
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
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	s := &scan{ctx: ctx, home: home, checkout: checkout, scratch: scratch,
		path: filepath.SplitList(variable(env, "PATH")), trusted: harness.ToolCheck(home)}
	return s, func() { cancel(); _ = os.RemoveAll(scratch) }, nil
}

// With no checkout constraint the capability scan wants the highest
// installed version. A launch wants the first compatible installation.
func (s *scan) find(name string, req requirement, selected []tool, compatible func(tool) error) (tool, error) {
	var incompatible error
	var best tool
	var found []string
	var shadowed bool
	seen := map[string]bool{}
	for _, dir := range s.candidates(name, selected) {
		if s.ctx.Err() != nil {
			break
		}
		t, ok := s.installation(dir, name)
		if !ok || seen[t.bin] {
			continue
		}
		seen[t.bin] = true
		bins, ok := orderBins(append(slices.Clone(selected), t))
		if !ok {
			shadowed = true
			continue
		}
		t.version = s.probe(t, bins)
		if t.version == "" {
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
				incompatible = err
				continue
			}
		}
		if req.required() {
			return t, nil
		}
		prev, _, _ := parseRelease(best.version)
		next, _, _ := parseRelease(t.version)
		if best.version == "" || prev.less(next) {
			best = t
		}
	}
	if incompatible != nil {
		return tool{}, incompatible
	}
	if best.version != "" {
		return best, nil
	}
	if err := s.ctx.Err(); err != nil {
		return tool{}, fmt.Errorf("checking installed %s: %w", name, err)
	}
	detail := "no working installation found"
	if len(found) > 0 {
		detail = "found " + strings.Join(found, ", ")
	}
	if shadowed {
		detail += "; conflicting executables share a bin directory"
	}
	return tool{}, fmt.Errorf("this checkout requires %s (%s), but %s. Install a matching version on this client", name, req, detail)
}
