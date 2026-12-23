package testrun

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/harness"
)

// toolProbeLimit bounds one probe of a tool's version (rule 7).
const toolProbeLimit = 2 * time.Second

// toolProbe is how the scan reads one tool's version.
type toolProbe struct {
	// name is the tool's name in the report.
	name string
	// program and args run the probe. Every program in also must be found too.
	program string
	args    []string
	also    []string
	// darwin says that the tool is looked for on macOS only.
	darwin bool
}

// toolProbes are the tools of rule 7. PostgreSQL is one tool, found when both of its programs are.
var toolProbes = []toolProbe{
	{name: "go", program: "go", args: []string{"version"}},
	{name: "node", program: "node", args: []string{"--version"}},
	{name: "pnpm", program: "pnpm", args: []string{"--version"}},
	{name: "npm", program: "npm", args: []string{"--version"}},
	{name: "yarn", program: "yarn", args: []string{"--version"}},
	{name: "python3", program: "python3", args: []string{"--version"}},
	{name: "uv", program: "uv", args: []string{"--version"}},
	{name: "docker", program: "docker", args: []string{"--version"}},
	{name: "git", program: "git", args: []string{"--version"}},
	{name: "postgres", program: "pg_ctl", args: []string{"--version"}, also: []string{"initdb"}},
	{name: "xcodebuild", program: "xcodebuild", args: []string{"-version"}, darwin: true},
}

var versionPattern = regexp.MustCompile(`[0-9]+(?:\.[0-9]+)+|[0-9]+`)

// Tool is one test tool that the runner found, with its version or "".
type Tool struct {
	Name    string
	Version string
}

// ScanTools looks for the test tools on the search path of env and reads their versions, each
// with a probe that stops after 2 seconds. A tool whose probe fails is found without a version.
func ScanTools(ctx context.Context, env []string) []Tool {
	// Native Windows cannot execute isolated test legs. Only the worker
	// that actually runs a leg should probe and report its own tools.
	if runtime.GOOS == "windows" {
		return nil
	}
	// Probes run on the client itself. Neither a checkout nor another
	// account may supply their executables or helper commands.
	home := envValue(env, "HOME")
	trusted := harness.ToolCheck(home)
	path := harness.AgentSearchPath(envValue(env, "PATH"), home)
	env = []string{"PATH=" + path, "HOME=" + home, "LANG=C"}
	tools := make([]Tool, len(toolProbes))
	found := make([]bool, len(toolProbes))
	var wg sync.WaitGroup
	for i, probe := range toolProbes {
		if probe.darwin && runtime.GOOS != "darwin" {
			continue
		}
		path := lookPath(probe.program, env)
		if path == "" || !trusted(path) {
			continue
		}
		missing := false
		for _, other := range probe.also {
			if !trusted(lookPath(other, env)) {
				missing = true
			}
		}
		if missing {
			continue
		}
		found[i] = true
		wg.Go(func() {
			tools[i] = Tool{Name: probe.name, Version: probeVersion(ctx, path, probe.args, env)}
		})
	}
	wg.Wait()
	out := make([]Tool, 0, len(tools))
	for i, tool := range tools {
		if found[i] {
			out = append(out, tool)
		}
	}
	return out
}

func probeVersion(ctx context.Context, path string, args, env []string) string {
	ctx, cancel := context.WithTimeout(ctx, toolProbeLimit)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, args...)
	// Ignore the client's current checkout. A version scan must not switch
	// toolchains or fetch a package manager on its behalf.
	cmd.Dir = "/"
	cmd.Env = append(slices.Clone(env), "GOTOOLCHAIN=local", "GOENV=off", "GOWORK=off",
		"COREPACK_ENABLE_NETWORK=0", "COREPACK_ENABLE_PROJECT_SPEC=0", "COREPACK_DEFAULT_TO_LATEST=0",
		"npm_config_offline=true", "npm_config_manage_package_manager_versions=false",
		"YARN_IGNORE_PATH=1", "YARN_ENABLE_NETWORK=0")
	cmd.WaitDelay = 200 * time.Millisecond
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	version := versionPattern.FindString(string(out))
	if len(version) > toolVersionLimit {
		return ""
	}
	return version
}

// toolsFoundReport turns the scan into the report TestToolsFound.
func toolsFoundReport(tools []Tool, memoryCap bool) *linkv1.TestToolsFound {
	report := &linkv1.TestToolsFound{MemoryCap: memoryCap}
	for _, tool := range tools {
		row := &linkv1.TestTool{Name: tool.Name}
		if tool.Version != "" {
			row.Version = proto.String(tool.Version)
		}
		report.Tools = append(report.Tools, row)
	}
	return report
}

// lookPath finds a program on the search path of env, or returns "".
func lookPath(name string, env []string) string {
	// Only native executables can be invoked directly without a shell.
	if runtime.GOOS == "windows" && !strings.EqualFold(filepath.Ext(name), ".exe") {
		name += ".exe"
	}
	for _, dir := range filepath.SplitList(envValue(env, "PATH")) {
		if dir == "" || !filepath.IsAbs(dir) {
			continue
		}
		path := filepath.Join(dir, name)
		info, err := os.Stat(path)
		if err == nil && info.Mode().IsRegular() && (runtime.GOOS == "windows" || info.Mode()&0o111 != 0) {
			return path
		}
	}
	return ""
}

// envValue returns the value of a variable of env, or "".
func envValue(env []string, name string) string {
	for i := len(env) - 1; i >= 0; i-- {
		if key, value, ok := strings.Cut(env[i], "="); ok && (key == name || runtime.GOOS == "windows" && strings.EqualFold(key, name)) {
			return value
		}
	}
	return ""
}
