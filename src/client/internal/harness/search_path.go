package harness

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// AgentSearchPath returns the search path of an agent that the client's service, whose search path
// is list and whose home is home, starts (issue 1841). It keeps, in their order, the folders of
// list that pass the rule of the scan: a folder that a checkout or another account can write
// supplies no tool to an agent, as it supplies none to the version probe. When no folder passes,
// the trusted system folders take their place.
func AgentSearchPath(list, home string) string {
	return agentSearchPath(list, servicePolicy(runtime.GOOS, home, loadAccounts()), trustedSystemFolders)
}

func agentSearchPath(list string, policy trustPolicy, system func() []string) string {
	var dirs []string
	for _, dir := range cleanSearchPath(filepath.SplitList(list)) {
		if info, err := os.Stat(dir); err == nil && info.IsDir() && walkTrusted(dir, policy) {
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
	policy := servicePolicy(runtime.GOOS, home, loadAccounts())
	return func(path string) bool { return walkTrusted(path, policy) }
}
