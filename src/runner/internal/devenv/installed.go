package devenv

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/toolsets"
)

// Version directory names are hints for ordering only. The executable must
// still report a matching release from outside the checkout.
func versions(root, prefix, suffix string) []string {
	entries, _ := os.ReadDir(root)
	var dirs []string
	for _, entry := range entries {
		if entry.IsDir() && strings.HasPrefix(entry.Name(), prefix) && strings.HasSuffix(entry.Name(), suffix) {
			v := strings.TrimSuffix(strings.TrimPrefix(entry.Name(), prefix), suffix)
			if validVersion(v) {
				dirs = append(dirs, v)
			}
		}
	}
	slices.SortFunc(dirs, func(a, b string) int {
		x, _, _ := parseRelease(a)
		y, _, _ := parseRelease(b)
		return slices.Compare(y[:], x[:])
	})
	for i, v := range dirs {
		dirs[i] = filepath.Join(root, prefix+v+suffix, "bin")
	}
	return dirs
}

func (s *scan) candidates(name string, selected []tool) []string {
	var dirs []string
	haveHome := filepath.IsAbs(s.home) && s.home != "/"
	if name == "pnpm" && haveHome {
		// Probe the installed package before a user PATH shim that may fetch it.
		dirs = installationBins(filepath.Join(s.home, "Library", "pnpm", "global", "v*", "*", "node_modules", "pnpm"),
			filepath.Join(s.home, ".local", "share", "pnpm", "global", "v*", "*", "node_modules", "pnpm"))
	}
	for _, t := range selected {
		if t.name == "node" && nodeManager(name) && !inside(t.bin, s.tools) {
			dirs = append(dirs, t.bin)
		}
	}
	for _, dir := range s.path {
		if !inside(dir, s.tools) {
			dirs = append(dirs, dir)
		}
	}
	switch name {
	case "go":
		dirs = append(dirs, "/usr/local/go/bin", "/opt/homebrew/bin")
	case "node", "pnpm":
		dirs = append(dirs, "/opt/homebrew/bin", "/usr/local/bin")
	case "java":
		dirs = append(dirs, installationBins("/usr/lib/jvm/*/bin", "/Library/Java/JavaVirtualMachines/*/Contents/Home/bin")...)
	}
	if haveHome {
		dirs = append(dirs, s.homeCandidates(name)...)
	}
	// A package manager bundled with a managed Node is itself managed.
	for _, t := range selected {
		if t.name == "node" && nodeManager(name) && inside(t.bin, s.tools) {
			dirs = append(dirs, t.bin)
		}
	}
	if s.tools != "" {
		dirs = append(dirs, versions(filepath.Join(s.tools, name), "", "")...)
	}
	return dirs
}

func installationBins(patterns ...string) []string {
	var dirs []string
	for _, pattern := range patterns {
		matches, _ := filepath.Glob(pattern)
		dirs = append(dirs, matches...)
	}
	return dirs
}

func (s *scan) homeCandidates(name string) []string {
	home := s.home
	node := filepath.Join(home, ".nvm", "versions", "node")
	switch name {
	case "go":
		dirs := []string{filepath.Join(home, ".goroot", "bin")}
		dirs = append(dirs, versions(filepath.Join(home, "sdk"), "go", "")...)
		return append(dirs, versions(filepath.Join(home, "go", "pkg", "mod", "golang.org"), "toolchain@v0.0.1-go", "."+runtime.GOOS+"-"+runtime.GOARCH)...)
	case "node":
		return versions(node, "v", "")
	case "pnpm":
		dirs := []string{filepath.Join(home, ".local", "share", "pnpm", "bin"), filepath.Join(home, "Library", "pnpm", "bin")}
		for _, bin := range versions(node, "v", "") {
			dirs = append(dirs, filepath.Join(filepath.Dir(bin), "lib", "node_modules", "pnpm"))
		}
		return dirs
	case "python":
		return installationBins(filepath.Join(home, ".pyenv", "versions", "*", "bin"),
			filepath.Join(home, ".local", "share", "uv", "python", "*", "bin"))
	case "rust":
		return installationBins(filepath.Join(home, ".rustup", "toolchains", "*", "bin"))
	case "java":
		return installationBins(filepath.Join(home, ".sdkman", "candidates", "java", "*", "bin"),
			filepath.Join(home, "Library", "Java", "JavaVirtualMachines", "*", "Contents", "Home", "bin"))
	case "deno", "bun":
		return []string{filepath.Join(home, "."+name, "bin")}
	}
	return nil
}

func (s *scan) locations(name string) string {
	// Diagnostics can travel to the server. Name the search locations without
	// copying arbitrary entries from the runner's private search path.
	locations := []string{"the runner's PATH"}
	switch name {
	case "node":
		locations = append(locations, "~/.nvm/versions/node", "/opt/homebrew/bin", "/usr/local/bin")
	case "go":
		locations = append(locations, "~/.goroot/bin", "~/sdk", "the local Go toolchain cache", "/usr/local/go/bin", "/opt/homebrew/bin")
	case "pnpm":
		locations = append(locations, "~/.local/share/pnpm", "~/Library/pnpm", "~/.nvm/versions/node",
			"the selected Node.js installation", "/opt/homebrew/bin", "/usr/local/bin")
	case "npm", "yarn":
		locations = append(locations, "the selected Node.js installation")
	case "python":
		locations = append(locations, "~/.pyenv/versions", "~/.local/share/uv/python")
	case "rust":
		locations = append(locations, "~/.rustup/toolchains")
	case "java":
		locations = append(locations, "/usr/lib/jvm", "/Library/Java/JavaVirtualMachines",
			"~/Library/Java/JavaVirtualMachines", "~/.sdkman/candidates/java")
	case "bun", "deno":
		locations = append(locations, "~/."+name+"/bin")
	}
	if s.tools != "" {
		locations = append(locations, "runner tools/"+name)
	}
	return strings.Join(locations, ", ")
}

func executable(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0o111 != 0
}

func inside(path, root string) bool {
	if root == "" {
		return false
	}
	rel, err := filepath.Rel(root, path)
	return err == nil && filepath.IsLocal(rel)
}

func (s *scan) installation(dir, name, programName string) (tool, bool) {
	if !filepath.IsAbs(dir) || dir != filepath.Clean(dir) || dir == "/" || filepath.Base(dir) == "shims" {
		return tool{}, false
	}
	binary := programName
	if binary == "" {
		binary = toolsets.Binary(name)
		if name == "python" && executable(filepath.Join(dir, "python3")) {
			binary = "python3"
		}
	}
	program := filepath.Join(dir, binary)
	if binary == "" || !executable(program) {
		return tool{}, false
	}
	bin, err := filepath.EvalSymlinks(dir)
	if err != nil || strings.ContainsRune(bin, os.PathListSeparator) || strings.ContainsRune(dir, os.PathListSeparator) {
		return tool{}, false
	}
	target, err := filepath.EvalSymlinks(program)
	if err != nil || inside(bin, s.checkout) || inside(target, s.checkout) || strings.Contains(filepath.ToSlash(target), "/node_modules/corepack/") {
		return tool{}, false
	}
	version := filepath.Dir(dir)
	if filepath.Base(dir) == "bin" && toolsets.ManagedVersion(s.tools, version) &&
		(filepath.Base(filepath.Dir(version)) == name || filepath.Base(filepath.Dir(version)) == "node" && nodeManager(name)) {
		resolved, err := filepath.EvalSymlinks(version)
		if err == nil && resolved == version && inside(bin, version) && inside(target, version) {
			return tool{name: name, binary: binary, bin: dir, roots: []string{version}, managed: true}, true
		}
		return tool{}, false
	}
	if !s.trusted(program) || inside(bin, s.state) || inside(target, s.state) || inside(s.state, bin) {
		return tool{}, false
	}
	if name == "rust" {
		programInfo, _ := os.Stat(program)
		if rustup, err := os.Stat(filepath.Join(dir, "rustup")); err == nil && programInfo != nil && os.SameFile(programInfo, rustup) {
			return tool{}, false
		}
	}
	// Only expose a whole installation for known layouts. In particular,
	// selecting a binary in a user's bin directory cannot expose their home.
	root := bin
	parent := filepath.Dir(bin)
	if filepath.Base(bin) == "bin" {
		if name == "go" && regular(filepath.Join(parent, "src", "runtime", "runtime.go")) ||
			filepath.Base(filepath.Dir(parent)) == "node" && executable(filepath.Join(bin, "node")) ||
			name == "java" && regular(filepath.Join(parent, "release")) ||
			name == "rust" && executable(filepath.Join(bin, "cargo")) && regular(filepath.Join(parent, "lib", "rustlib", "components")) ||
			name == "python" && len(installationBins(filepath.Join(parent, "lib", "python*"))) > 0 && !systemPath(bin) {
			root = parent
		}
	}
	// Jobs can read bin directories and specific package installations.
	// Never mount a directory of private data merely because it is on PATH.
	if !systemPath(bin) && filepath.Base(bin) != "bin" && !(filepath.Base(bin) == name && filepath.Base(parent) == "node_modules") {
		return tool{}, false
	}
	if root == "/" || inside(s.home, root) || inside(s.checkout, root) {
		return tool{}, false
	}
	t := tool{name: name, binary: binary, bin: bin}
	if !systemPath(root) {
		t.roots = []string{root}
	}
	if !inside(target, root) && !systemPath(target) {
		// npm and yarn often link to scripts inside their package.
		pkg := filepath.Dir(target)
		if filepath.Base(pkg) == "bin" {
			pkg = filepath.Dir(pkg)
		}
		if filepath.Base(pkg) != name || filepath.Base(filepath.Dir(pkg)) != "node_modules" {
			return tool{}, false
		}
		t.roots = append(t.roots, pkg)
	}
	return t, true
}

func regular(path string) bool {
	info, err := os.Lstat(path)
	return err == nil && info.Mode().IsRegular()
}

func systemPath(path string) bool {
	return inside(path, "/usr") || inside(path, "/opt/homebrew") || inside(path, "/opt/local") || inside(path, "/nix/store")
}
