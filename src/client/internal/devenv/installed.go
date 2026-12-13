package devenv

import (
	"bytes"
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"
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
	for _, t := range selected {
		if t.name == "node" && name != "go" {
			dirs = append(dirs, t.bin)
		}
	}
	dirs = append(dirs, s.path...)
	if !filepath.IsAbs(s.home) || s.home == "/" {
		return dirs
	}
	switch name {
	case "go":
		dirs = append(dirs, filepath.Join(s.home, ".goroot", "bin"), "/usr/local/go/bin", "/opt/homebrew/bin")
		dirs = append(dirs, versions(filepath.Join(s.home, "sdk"), "go", "")...)
		dirs = append(dirs, versions(filepath.Join(s.home, "go", "pkg", "mod", "golang.org"), "toolchain@v0.0.1-go", "."+runtime.GOOS+"-"+runtime.GOARCH)...)
	case "node":
		dirs = append(dirs, versions(filepath.Join(s.home, ".nvm", "versions", "node"), "v", "")...)
		dirs = append(dirs, "/opt/homebrew/bin", "/usr/local/bin")
	case "pnpm":
		// Use the installed package directly when the launcher is a shell
		// shim. Its private store and unrelated global packages stay hidden.
		for _, root := range []string{filepath.Join(s.home, ".local", "share", "pnpm"), filepath.Join(s.home, "Library", "pnpm")} {
			packages, _ := filepath.Glob(filepath.Join(root, "global", "v*", "*", "node_modules", "pnpm"))
			dirs = append(packages, dirs...)
			dirs = append(dirs, filepath.Join(root, "bin"))
		}
		for _, bin := range versions(filepath.Join(s.home, ".nvm", "versions", "node"), "v", "") {
			dirs = append(dirs, filepath.Join(filepath.Dir(bin), "lib", "node_modules", "pnpm"))
		}
	}
	return dirs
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

func (s *scan) installation(dir, name string) (tool, bool) {
	if !filepath.IsAbs(dir) || dir != filepath.Clean(dir) || dir == "/" || filepath.Base(dir) == "shims" {
		return tool{}, false
	}
	program := filepath.Join(dir, name)
	if !executable(program) || !s.trusted(program) {
		return tool{}, false
	}
	bin, err := filepath.EvalSymlinks(dir)
	if err != nil || strings.ContainsRune(bin, os.PathListSeparator) {
		return tool{}, false
	}
	target, err := filepath.EvalSymlinks(program)
	if err != nil || inside(bin, s.checkout) || inside(target, s.checkout) || strings.Contains(filepath.ToSlash(target), "/node_modules/corepack/") {
		return tool{}, false
	}
	// Only expose a whole installation for known layouts. In particular,
	// selecting a binary in a user's bin directory cannot expose their home.
	root := bin
	parent := filepath.Dir(bin)
	if filepath.Base(bin) == "bin" {
		if name == "go" && regular(filepath.Join(parent, "src", "runtime", "runtime.go")) ||
			filepath.Base(filepath.Dir(parent)) == "node" && executable(filepath.Join(bin, "node")) {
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
	t := tool{name: name, bin: bin}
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

// A probe gets neither the repository's working directory nor the user's
// configuration, credentials, language startup hooks or version selectors.
func (s *scan) probe(t tool, bins []string) string {
	arg := "--version"
	if t.name == "go" {
		arg = "version"
	}
	ctx, cancel := context.WithTimeout(s.ctx, 2*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, filepath.Join(t.bin, t.name), arg)
	cmd.Dir = s.scratch
	cmd.Env = []string{"PATH=" + joinPath(bins, []string{"/usr/bin", "/bin"}),
		"GOTOOLCHAIN=local", "GOENV=off", "GOWORK=off", "COREPACK_ENABLE_NETWORK=0", "COREPACK_ENABLE_AUTO_PIN=0",
		"npm_config_offline=true", "npm_config_manage_package_manager_versions=false", "YARN_IGNORE_PATH=1", "YARN_ENABLE_NETWORK=0"}
	// Go needs no home for a local version check. With a temporary home
	// its background telemetry process can recreate the folder after cleanup.
	if t.name != "go" {
		cmd.Env = append(cmd.Env, "HOME="+s.scratch)
	}
	cmd.WaitDelay = 100 * time.Millisecond
	var out limitedOutput
	cmd.Stdout = &out
	if cmd.Run() != nil {
		return ""
	}
	v := strings.TrimSpace(out.buf.String())
	if t.name == "go" {
		fields := strings.Fields(v)
		if len(fields) < 3 || fields[0] != "go" || fields[1] != "version" || !strings.HasPrefix(fields[2], "go") {
			return ""
		}
		v = strings.TrimPrefix(fields[2], "go")
		if strings.Count(v, ".") == 1 {
			v += ".0"
		}
	} else if t.name == "node" {
		v = strings.TrimPrefix(v, "v")
	}
	if !validVersion(v) {
		return ""
	}
	return v
}

type limitedOutput struct{ buf bytes.Buffer }

func (w *limitedOutput) Write(p []byte) (int, error) {
	if len(p)+w.buf.Len() > 4096 {
		return 0, io.ErrShortWrite
	}
	return w.buf.Write(p)
}
