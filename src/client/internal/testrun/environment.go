package testrun

import (
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
)

// baseNames are the variables of the client that a test process gets: the search path, who and
// where the user is, and the locale. HOME and the temporary folder are the part's own.
var baseNames = []string{"PATH", "USER", "LOGNAME", "SHELL", "LANG", "LANGUAGE", "TERM", "TZ",
	"LC_ALL", "LC_ADDRESS", "LC_COLLATE", "LC_CTYPE", "LC_IDENTIFICATION", "LC_MEASUREMENT", "LC_MESSAGES",
	"LC_MONETARY", "LC_NAME", "LC_NUMERIC", "LC_PAPER", "LC_TELEPHONE", "LC_TIME"}

// refusedPrefixes start the names that a test process never gets, except the database variable
// that its suite names (rule 11).
var refusedPrefixes = []string{"LGTM_", "CLAUDE_", "CODEX_", "ANTHROPIC_", "OPENAI_"}

// BaseEnvironment picks the variables of the client that a test process may get from getenv.
func BaseEnvironment(getenv func(string) string) []string {
	env := make([]string, 0, len(baseNames))
	for _, name := range baseNames {
		if value := getenv(name); value != "" {
			env = append(env, name+"="+value)
		}
	}
	return env
}

// partFolders are the folders of one part under the client's state folder.
type partFolders struct {
	root   string
	source string
	home   string
	tmp    string
	bin    string
}

func newPartFolders(root string) (partFolders, error) {
	f := partFolders{
		root:   root,
		source: filepath.Join(root, "src"),
		home:   filepath.Join(root, "home"),
		tmp:    filepath.Join(root, "tmp"),
		bin:    filepath.Join(root, "bin"),
	}
	if err := os.MkdirAll(filepath.Dir(root), 0o700); err != nil {
		return f, err
	}
	if err := os.Mkdir(root, 0o700); err != nil {
		return f, err
	}
	for _, dir := range []string{f.source, f.home, f.tmp, f.bin, filepath.Join(root, "caches")} {
		if err := os.Mkdir(dir, 0o700); err != nil {
			_ = os.RemoveAll(root)
			return f, err
		}
	}
	return f, nil
}

// removePartFolder also removes read-only directories left by Go's module cache.
// Repair permissions only on directory handles opened inside the part.
func removePartFolder(path string) error {
	removeErr := os.RemoveAll(path)
	if removeErr == nil {
		return nil
	}
	if info, err := os.Lstat(path); err != nil || !info.IsDir() {
		return removeErr
	}
	root, err := os.OpenRoot(path)
	if err != nil {
		return err
	}
	defer root.Close()
	_ = fs.WalkDir(root.FS(), ".", func(name string, entry fs.DirEntry, err error) error {
		if err == nil && entry.IsDir() {
			if dir, err := root.Open(name); err == nil {
				_ = dir.Chmod(0o700)
				_ = dir.Close()
			}
		}
		return nil
	})
	return os.RemoveAll(path)
}

// cacheVariables are the caches of a part: the Go build and module caches, the
// package stores of Node, the browsers of Playwright, and the caches of uv and pip.
var cacheVariables = [][2]string{
	{"GOCACHE", "go-build"},
	{"GOMODCACHE", "go-mod"},
	{"GOPATH", "go-path"},
	{"npm_config_cache", "npm"},
	{"npm_config_store_dir", "pnpm-store"},
	{"PLAYWRIGHT_BROWSERS_PATH", "playwright"},
	{"UV_CACHE_DIR", "uv"},
	{"PIP_CACHE_DIR", "pip"},
}

// partEnvironment builds the environment of a test process (rule 11): the client's base
// variables, a home folder and a temporary folder of the part, the caches, the variables of the
// suite, and the variable of its database.
func partEnvironment(base []string, folders partFolders, caches string, suite *Suite, database string) []string {
	env := make([]string, 0, len(base)+len(cacheVariables)+len(suite.Env)+8)
	for _, entry := range base {
		name, _, _ := strings.Cut(entry, "=")
		if !refusedName(name) && name != "HOME" && name != "TMPDIR" {
			env = append(env, entry)
		}
	}
	env = append(env, "HOME="+folders.home, "TMPDIR="+folders.tmp, "TMP="+folders.tmp, "TEMP="+folders.tmp)
	if runtime.GOOS == "windows" {
		env = append(env, "USERPROFILE="+folders.home, "LOCALAPPDATA="+folders.home, "APPDATA="+folders.home)
	}
	for _, cache := range cacheVariables {
		env = append(env, cache[0]+"="+filepath.Join(caches, cache[1]))
	}
	names := make([]string, 0, len(suite.Env))
	for name := range suite.Env {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		if !refusedName(name) {
			env = setVariable(env, name, suite.Env[name])
		}
	}
	if suite.Services != nil && suite.Services.Postgres != nil && database != "" {
		env = setVariable(env, suite.Services.Postgres.Variable, database)
	}
	return env
}

func refusedName(name string) bool {
	if runtime.GOOS == "windows" {
		name = strings.ToUpper(name)
		switch name {
		case "USERPROFILE", "HOMEDRIVE", "HOMEPATH", "LOCALAPPDATA", "APPDATA", "HOME", "TMPDIR", "TMP", "TEMP":
			return true
		}
	}
	for _, prefix := range refusedPrefixes {
		if strings.HasPrefix(name, prefix) {
			return true
		}
	}
	return false
}

// setVariable replaces or adds one variable.
func setVariable(env []string, name, value string) []string {
	env = slices.DeleteFunc(env, func(entry string) bool { return strings.HasPrefix(entry, name+"=") })
	return append(env, name+"="+value)
}
