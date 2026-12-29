// Package toolsets installs Studio's built-in development tools.
package toolsets

import (
	"context"
	"errors"
	"fmt"
	"go/version"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/gofrs/flock"

	"github.com/qnlbnsl/lgtm-studio/src/contracts/agentreports"
)

const (
	DisableVariable = "LGTM_RUNNER_INSTALL_TOOLS"
	byteLimit       = 2 * 1024 * 1024 * 1024
	installTimeout  = agentreports.ToolInstallLimit
)

// Disabled applies the runner's install switch. Cached tools are still usable.
func Disabled(value string) bool {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "0", "false", "off":
		return true
	}
	return false
}

type platform struct{ os, arch string }

type artifact struct {
	url, checksum string
}

type release struct {
	version string
	asset   artifact
}

type request struct {
	exact   string
	matches func(string) bool
}

type description struct {
	name, binary string
	manifests    []string
	index        func(*fetcher, platform, request) (release, error)
	install      func(*installation, platform, release) error
	probe        probe
}

func lookup(name string) description {
	for _, d := range descriptions {
		if d.name == name {
			return d
		}
	}
	return description{}
}

func Names() []string {
	names := make([]string, 0, len(descriptions))
	for _, d := range descriptions {
		names = append(names, d.name)
	}
	return names
}

func Manifests() []string {
	var names []string
	seen := map[string]bool{}
	for _, d := range descriptions {
		for _, file := range d.manifests {
			if !seen[file] {
				names = append(names, file)
				seen[file] = true
			}
		}
	}
	return names
}

func Binary(name string) string { return lookup(name).binary }

func CompareVersions(a, b string) int { return version.Compare("go"+a, "go"+b) }

func stableVersion(v string) bool {
	return strings.Count(v, ".") == 2 && strings.IndexFunc(v, func(r rune) bool {
		return r != '.' && (r < '0' || r > '9')
	}) == -1 && version.IsValid("go"+v)
}

// ManagedVersion accepts just an individual published installation underneath tools.
func ManagedVersion(root, path string) bool {
	if !filepath.IsAbs(root) || path != filepath.Clean(path) {
		return false
	}
	rel, err := filepath.Rel(root, path)
	if err != nil || !filepath.IsLocal(rel) {
		return false
	}
	name, v, ok := strings.Cut(rel, string(filepath.Separator))
	return ok && Binary(name) != "" && stableVersion(v)
}

func newest[T any](items []T, getVersion func(T) string, r request) (T, bool) {
	var best T
	var v string
	for _, item := range items {
		candidate := getVersion(item)
		if stableVersion(candidate) && r.matches(candidate) && CompareVersions(candidate, v) > 0 {
			best, v = item, candidate
		}
	}
	return best, v != ""
}

var (
	errNoRelease = errors.New("the source has no matching release for this machine")
	errTooSlow   = fmt.Errorf("the installation did not finish within %d minutes", int(installTimeout.Minutes()))
)

type Engine struct {
	Root string

	client    *http.Client
	byteLimit int64
	redirect  func(string) string
}

// Install resolves the newest matching release and publishes it after a successful probe.
// PATH contains only previously selected dependencies, such as Node for pnpm. An installation that
// hangs ends at installTimeout, whatever step it reached.
func (e Engine) Install(ctx context.Context, name, exact string, matches func(string) bool, path []string) error {
	limited, cancel := context.WithTimeout(ctx, installTimeout)
	defer cancel()
	err := e.install(limited, name, exact, matches, path)
	if err != nil && ctx.Err() == nil && limited.Err() != nil {
		return errTooSlow
	}
	return err
}

func (e Engine) install(ctx context.Context, name, exact string, matches func(string) bool, path []string) error {
	if exact != "" && !stableVersion(exact) {
		return errNoRelease
	}
	d := lookup(name)
	if d.index == nil || !filepath.IsAbs(e.Root) || filepath.Clean(e.Root) == filepath.VolumeName(e.Root)+string(filepath.Separator) {
		return errors.New("no installer or runner tools folder is configured")
	}
	p := platform{runtime.GOOS, runtime.GOARCH}
	if p.os != "linux" && p.os != "darwin" || p.arch != "arm64" && (p.os != "linux" || p.arch != "amd64") {
		return errors.New("automatic installation is unavailable on this operating system and processor")
	}
	f := fetcher{ctx: ctx, client: e.client, redirect: e.redirect}
	if f.client == nil {
		f.client = http.DefaultClient
	}
	r, err := d.index(&f, p, request{exact: exact, matches: matches})
	if err != nil {
		return err
	}
	if !stableVersion(r.version) || !matches(r.version) {
		return errNoRelease
	}
	parent := filepath.Join(e.Root, name)
	if err := os.MkdirAll(parent, 0o700); err != nil {
		return errors.New("cannot create the runner tool folder")
	}
	lock := flock.New(filepath.Join(parent, "."+r.version+".lock"))
	if ok, err := lock.TryLockContext(ctx, 50*time.Millisecond); !ok || err != nil {
		return fmt.Errorf("cannot lock the runner tool version: %w", err)
	}
	defer lock.Close()
	final := filepath.Join(parent, r.version)
	if info, err := os.Lstat(final); err == nil {
		if info.IsDir() {
			got, err := probeInstalled(ctx, name, d.binary, final, parent, path)
			if err != nil {
				return err
			}
			if got == r.version {
				return nil
			}
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := os.RemoveAll(final); err != nil {
			return errors.New("cannot remove the broken runner tool version")
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return errors.New("cannot inspect the runner tool version folder")
	}
	stage, err := os.MkdirTemp(parent, ".install-")
	if err != nil {
		return errors.New("cannot prepare the runner tool folder")
	}
	defer os.RemoveAll(stage)
	work := filepath.Join(stage, ".work")
	if err := os.Mkdir(work, 0o700); err != nil {
		return errors.New("cannot prepare download scratch space")
	}
	limit := e.byteLimit
	if limit == 0 {
		limit = byteLimit
	}
	i := installation{fetcher: &f, stage: stage, work: work, downloadLeft: limit, unpackLeft: limit}
	if err := d.install(&i, p, r); err != nil {
		return err
	}
	if err := os.RemoveAll(work); err != nil {
		return errors.New("cannot remove installation scratch files")
	}
	if err := i.checkSize(limit); err != nil {
		return err
	}
	got, err := probeInstalled(ctx, name, d.binary, stage, stage, path)
	if err != nil {
		return err
	}
	if got != r.version {
		return fmt.Errorf("installed tool did not report version %s", r.version)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := os.Rename(stage, final); err != nil {
		return errors.New("cannot publish the installed tool")
	}
	return nil
}

func probeInstalled(ctx context.Context, name, binary, folder, scratchRoot string, path []string) (string, error) {
	program := filepath.Join("bin", binary)
	root, err := os.OpenRoot(folder)
	if err != nil {
		return "", err
	}
	info, err := root.Stat(program)
	root.Close()
	if err != nil || !info.Mode().IsRegular() {
		return "", nil
	}
	scratch, err := os.MkdirTemp(scratchRoot, ".probe-")
	if err != nil {
		return "", errors.New("cannot prepare the installed tool probe")
	}
	got := Probe(ctx, name, filepath.Join(folder, program), scratch, path)
	if err := os.RemoveAll(scratch); err != nil {
		return "", errors.New("cannot remove tool probe scratch files")
	}
	return got, ctx.Err()
}
