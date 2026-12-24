package toolpath

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// SearchPath returns the search path of an agent that the runner's service, whose search path
// is list and whose home is home, starts (issue 1841). It keeps, in their order, the folders of
// list that pass the rule of the scan: a folder that a checkout or another account can write
// supplies no tool to an agent, as it supplies none to the version probe. When no folder passes,
// the trusted system folders take their place.
func SearchPath(list, home string) string {
	return agentSearchPath(list, toolPolicy(home), SystemFolders)
}

func toolPolicy(home string) trustPolicy {
	if runtime.GOOS == "windows" {
		// Windows checks the access list on every component. Unix package
		// manager exemptions and account lookups do not apply.
		return trustPolicy{}
	}
	return servicePolicy(runtime.GOOS, home, loadAccounts())
}

func agentSearchPath(list string, policy trustPolicy, system func() []string) string {
	var dirs []string
	for _, dir := range Clean(filepath.SplitList(list)) {
		// A quoted Windows PATH entry may contain a separator. Rejoining it
		// unquoted would add an unchecked directory. Check trust before Stat
		// so a remote path cannot trigger a network lookup.
		if strings.ContainsRune(dir, os.PathListSeparator) || !walkTrusted(dir, policy) {
			continue
		}
		if info, err := os.Stat(dir); err == nil && info.IsDir() {
			dirs = append(dirs, dir)
		}
	}
	if len(dirs) == 0 {
		dirs = system()
	}
	return strings.Join(dirs, string(os.PathListSeparator))
}

// ToolCheck returns the scan's trust check for installed programs. Reuse the
// account lookup for all the candidates of a single development tool scan.
func ToolCheck(home string) func(string) bool {
	policy := toolPolicy(home)
	return func(path string) bool { return walkTrusted(path, policy) }
}

// StrictCheck uses the same policy when account membership is unknown.
func StrictCheck(home string) func(string) bool {
	policy := servicePolicy(runtime.GOOS, home, accountBook{})
	return func(path string) bool { return walkTrusted(path, policy) }
}

// Clean returns distinct absolute directories in search order.
func Clean(paths []string) []string {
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
