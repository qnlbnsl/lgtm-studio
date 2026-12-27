package agents

import (
	"archive/tar"
	"archive/zip"
	"compress/bzip2"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/qnlbnsl/lgtm-studio/src/contracts/registryhome"
	acpregistry "github.com/qnlbnsl/lgtm-studio/third_party/acp_registry"
)

const registryArchiveLimit = 512 << 20

type registryPackage struct {
	Package string
	Args    []string
	Env     map[string]string
	Cmd     string
	Archive string
	SHA256  string
}
type registryEntry struct {
	ID, Version  string
	Distribution struct {
		Binary   map[string]registryPackage
		Npx, Uvx *registryPackage
	}
}

func lookupRegistryEntry(ctx context.Context, id string) (registryEntry, error) {
	var empty registryEntry
	if id == openCodeHarness || id == "opencode-v2" || !registryhome.ValidID(id) {
		return empty, errGuardAdapter
	}
	if err := ctx.Err(); err != nil {
		return empty, err
	}
	var index struct{ Agents []registryEntry }
	if err := json.Unmarshal([]byte(acpregistry.Snapshot()), &index); err != nil {
		return empty, errGuardAdapter
	}
	for _, entry := range index.Agents {
		if entry.ID == id {
			return entry, nil
		}
	}
	return empty, errGuardAdapter
}

func registryDownload(ctx context.Context, address string) (io.ReadCloser, error) {
	u, err := url.Parse(address)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Hostname() == "" {
		return nil, errGuardAdapter
	}
	req, err := http.NewRequestWithContext(ctx, "GET", address, nil)
	if err != nil {
		return nil, errGuardAdapter
	}
	client := http.Client{CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) > 8 || req.URL.Scheme != "https" || req.URL.User != nil {
			return errGuardAdapter
		}
		return nil
	}}
	return openHarnessDownload(&client, req, harnessDownloadIdle)
}

func registryPlatform() string {
	arch := map[string]string{"amd64": "x86_64", "arm64": "aarch64"}[runtime.GOARCH]
	return runtime.GOOS + "-" + arch
}

// registryAccountRuntime keeps a native account with its original executable on
// every runner. Older documents belong to the registry distribution.
type registryAccountRuntime struct {
	launch adapterLaunch
	native bool
}

func (r *Runner) nativeRegistryResolver(agent string) func(context.Context, bool) (adapterLaunch, error) {
	for _, profile := range harnessProfiles {
		if profile.nativeRegistryID == agent && agent != "" {
			return profile.resolver(r)
		}
	}
	return nil
}

var errRegistryLookup = errors.New("registry entry unavailable")

func (r *Runner) resolveRegistryAccount(ctx context.Context, agent string, saved []byte) (registryAccountRuntime, error) {
	var account registryhome.Document
	if saved != nil {
		var ok bool
		account, ok = registryhome.Decode(saved)
		if !ok || account.Agent != agent {
			return registryAccountRuntime{}, errHarnessHome
		}
	}
	if resolve := r.nativeRegistryResolver(agent); resolve != nil && (saved == nil || account.NativeACP) {
		launch, err := resolve(ctx, true)
		if err == nil {
			launch.Registry, launch.Harness = true, agent
			return registryAccountRuntime{launch: launch, native: true}, nil
		}
		if account.NativeACP {
			return registryAccountRuntime{}, err
		}
	}
	if account.NativeACP {
		return registryAccountRuntime{}, errGuardAdapter
	}
	entry, err := lookupRegistryEntry(ctx, agent)
	if err != nil {
		return registryAccountRuntime{}, errors.Join(errRegistryLookup, err)
	}
	launch, err := r.registryLaunch(ctx, entry)
	return registryAccountRuntime{launch: launch}, err
}

// Registry commands are argv vectors. Package tools run inside the same isolated
// environment as the agent. Their cache lives outside the account's portable home.
func (r *Runner) registryLaunch(ctx context.Context, entry registryEntry) (adapterLaunch, error) {
	base := adapterLaunch{Registry: true, Harness: entry.ID, Version: entry.Version}
	if dist, ok := entry.Distribution.Binary[registryPlatform()]; ok {
		cache, err := privateHarnessFolder(filepath.Join(r.opts.StateDir, "registry"))
		if err != nil {
			return base, err
		}
		launch, err := registryBinary(ctx, cache, entry, dist)
		if err == nil || ctx.Err() != nil || entry.Distribution.Npx == nil && entry.Distribution.Uvx == nil {
			return launch, err
		}
		if write, _ := ctx.Value(installOutputKey{}).(func([]byte)); write != nil {
			write([]byte("The binary was unavailable. Trying the registry package installer…\r\n"))
		}
	}
	for _, option := range []struct {
		name string
		dist *registryPackage
	}{{"npx", entry.Distribution.Npx}, {"uvx", entry.Distribution.Uvx}} {
		dist := option.dist
		if dist == nil || dist.Package == "" || strings.HasPrefix(dist.Package, "-") {
			continue
		}
		runtimeLaunch, err := r.registryPackageRuntime(ctx, option.name)
		if err != nil {
			continue
		}
		base.Program, base.Members = runtimeLaunch.Program, runtimeLaunch.Members
		base.RegistryRuntime, base.RegistryBundle = runtimeLaunch.RegistryRuntime, runtimeLaunch.RegistryBundle
		pkg := dist.Package
		if option.name == "uvx" {
			// uv tool accepts a PEP 508 name==version, and the registry also permits name@version.
			if name, version, ok := strings.Cut(pkg, "@"); ok && name != "" && version != "" && !strings.ContainsAny(name+version, "/: ") {
				pkg = name + "==" + version
			}
		}
		base.Args = append(runtimeLaunch.Args, pkg)
		base.Args = append(base.Args, dist.Args...)
		base.RegistryEnv = dist.Env
		return base, nil
	}
	return base, errors.New("This runner has no runtime for the agent's published distributions.")
}

func registryBinary(ctx context.Context, cache string, entry registryEntry, dist registryPackage) (adapterLaunch, error) {
	launch := adapterLaunch{Registry: true, Harness: entry.ID, Version: entry.Version, Args: dist.Args, RegistryEnv: dist.Env}
	command, err := registryMember(dist.Cmd)
	if err != nil {
		return launch, err
	}
	key := sha256.Sum256([]byte(entry.ID + "\x00" + entry.Version + "\x00" + dist.Archive + "\x00" + dist.SHA256))
	folder := filepath.Join(cache, hex.EncodeToString(key[:]))
	if _, err := os.Stat(folder); errors.Is(err, os.ErrNotExist) {
		stage, err := os.MkdirTemp(cache, ".install-")
		if err != nil {
			return launch, err
		}
		defer os.RemoveAll(stage)
		if err := downloadRegistryBinary(ctx, stage, dist, command); err != nil {
			return launch, err
		}
		if err = os.Rename(stage, folder); err != nil {
			if _, statErr := os.Stat(folder); statErr != nil {
				return launch, err
			}
		}
	}
	launch.Program, err = filepath.EvalSymlinks(filepath.Join(folder, command))
	if err != nil {
		return launch, err
	}
	digest, ok := signInProgramDigest(launch.Program)
	if !ok {
		return launch, errGuardAdapter
	}
	launch.RegistryBundle = folder
	launch.Members = map[string][32]byte{launch.Program: digest}
	return launch, nil
}

func registryMember(name string) (string, error) {
	name = strings.TrimPrefix(name, "./")
	if !filepath.IsLocal(name) || path.Clean(name) != name || name == "." || strings.ContainsAny(name, "\\\x00") {
		return "", errGuardAdapter
	}
	return name, nil
}

// The package runtimes are owned by Studio. A fresh runner never depends on a
// system npm installation or on packages from the owner's home.
func (r *Runner) registryPackageRuntime(ctx context.Context, name string) (adapterLaunch, error) {
	cache, err := privateHarnessFolder(filepath.Join(r.opts.StateDir, "registry"))
	if err != nil {
		return adapterLaunch{}, err
	}
	if name == "uvx" {
		digest := map[string]string{
			"linux-x86_64":   "9d643b9d7195db774996f9d1eaf6a3ca9e0a48dded21572014cc0b24ef551c26",
			"linux-aarch64":  "1ab3f15aa9ab8bb856dc183edd2348e4e0f6ec26733d89e3ebd1de4f4611c66f",
			"darwin-aarch64": "698daab0890891db80485b6f400c1952b322c651f0a2a0213ce933da91e6a368",
			"darwin-x86_64":  "6d070845aa31c6733cc1e6e1900ffbbbfbaad6069a5a52a6ce5f745f179c9c3b",
		}[registryPlatform()]
		if digest == "" {
			return adapterLaunch{}, errGuardAdapter
		}
		const version = "0.13.14"
		arch := map[string]string{"amd64": "x86_64", "arm64": "aarch64"}[runtime.GOARCH]
		target := "uv-" + arch + "-" + map[string]string{"linux": "unknown-linux-musl", "darwin": "apple-darwin"}[runtime.GOOS]
		return registryBinary(ctx, cache, registryEntry{ID: "uv-runtime", Version: version}, registryPackage{
			Cmd: target + "/uvx", Archive: "https://github.com/astral-sh/uv/releases/download/" + version + "/" + target + ".tar.gz", SHA256: digest})
	}
	pins, ok := codexPinsForPlatform(hostAdapterPlatform())
	if !ok {
		return adapterLaunch{}, errGuardAdapter
	}
	pin := pins.Node
	// Extract only the verified runtime and its npm distribution. npm's bin
	// symlinks are unnecessary because node invokes npx-cli.js directly.
	digest := hex.EncodeToString(pin.ArchiveSHA256[:])
	folder := filepath.Join(cache, digest)
	base := strings.TrimSuffix(pin.Member, "/bin/node")
	npx := filepath.Join(folder, base, "lib/node_modules/npm/bin/npx-cli.js")
	if _, err := os.Stat(folder); errors.Is(err, os.ErrNotExist) {
		stage, err := os.MkdirTemp(cache, ".runtime-")
		if err != nil {
			return adapterLaunch{}, err
		}
		defer os.RemoveAll(stage)
		dist := registryPackage{Archive: pin.URL, SHA256: digest}
		if err := downloadRegistryArchive(ctx, stage, dist, pin.Member, func(name string) bool {
			return name == pin.Member || strings.HasPrefix(name, base+"/lib/node_modules/npm/")
		}); err != nil {
			return adapterLaunch{}, err
		}
		if err = os.Rename(stage, folder); err != nil {
			if _, statErr := os.Stat(folder); statErr != nil {
				return adapterLaunch{}, err
			}
		}
	}
	node := filepath.Join(folder, pin.Member)
	npxDigest, ok := signInProgramDigest(npx)
	if !ok {
		return adapterLaunch{}, errGuardAdapter
	}
	return adapterLaunch{Program: node, Members: map[string][32]byte{node: pin.MemberSHA256, npx: npxDigest}, RegistryRuntime: folder, Args: []string{npx, "--yes", "--"}}, nil
}

func downloadRegistryBinary(ctx context.Context, stage string, dist registryPackage, command string) error {
	return downloadRegistryArchive(ctx, stage, dist, command, nil)
}

func downloadRegistryArchive(ctx context.Context, stage string, dist registryPackage, command string, include func(string) bool) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	body, err := registryDownload(ctx, dist.Archive)
	if err != nil {
		return err
	}
	defer body.Close()
	// Keep the downloaded archive outside the extraction directory.
	f, err := os.CreateTemp(filepath.Dir(stage), ".archive-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	sum := sha256.New()
	n, err := io.Copy(io.MultiWriter(sum, f), io.LimitReader(body, registryArchiveLimit+1))
	if err != nil || n > registryArchiveLimit || n == 0 {
		return errGuardAdapter
	}
	if dist.SHA256 != "" && !strings.EqualFold(hex.EncodeToString(sum.Sum(nil)), dist.SHA256) {
		return errGuardAdapter
	}
	if _, err = f.Seek(0, io.SeekStart); err != nil {
		return err
	}
	u, _ := url.Parse(dist.Archive)
	return extractRegistryBinary(stage, u.Path, command, f, n, include)
}

func extractRegistryBinary(stage, name, command string, f *os.File, size int64, include func(string) bool) error {
	// Only new regular files and directories can be created in this private staging directory.
	remaining := int64(2 << 30)
	count := 0
	write := func(raw string, n int64, mode os.FileMode, reader io.Reader) error {
		member, err := registryMember(raw)
		if err != nil {
			return err
		}
		count++
		if count > 32768 || n < 0 || n > remaining {
			return errGuardAdapter
		}
		remaining -= n
		target := filepath.Join(stage, member)
		if err = os.MkdirAll(filepath.Dir(target), 0700); err != nil {
			return err
		}
		perm := os.FileMode(0400)
		if mode&0111 != 0 || member == command {
			perm = 0500
		}
		out, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, perm)
		if err != nil {
			return err
		}
		_, copyErr := io.CopyN(out, reader, n)
		return errors.Join(copyErr, out.Close())
	}
	// Delay links until every archive write has finished. A link can name
	// only a member of this distribution, including through a chain of links.
	links := map[string]string{}
	addLink := func(raw, target string, hard bool) error {
		member, err := registryMember(raw)
		if err != nil || len(target) == 0 || len(target) > 1024 || filepath.IsAbs(target) || strings.ContainsAny(target, "\\\x00") {
			return errGuardAdapter
		}
		if _, exists := links[member]; exists {
			return errGuardAdapter
		}
		resolved := path.Clean(path.Join(path.Dir(member), target))
		if hard {
			resolved = path.Clean(target)
		}
		if !filepath.IsLocal(resolved) || resolved == "." || len(links) >= 4096 {
			return errGuardAdapter
		}
		// Store a normalized relative target, so '..' can never traverse a link
		// that the archive supplied as an intermediate component.
		rel, err := filepath.Rel(filepath.Dir(member), resolved)
		if err != nil {
			return err
		}
		links[member] = rel
		return nil
	}
	finishLinks := func() error {
		destinations := make([]string, 0, len(links))
		for member := range links {
			parent := filepath.Dir(filepath.Join(stage, member))
			if err := os.MkdirAll(parent, 0700); err != nil {
				return err
			}
			destinations = append(destinations, member)
		}
		slices.Sort(destinations)
		for _, member := range destinations {
			if err := os.Symlink(links[member], filepath.Join(stage, member)); err != nil {
				return err
			}
		}
		for _, member := range destinations {
			target, err := filepath.EvalSymlinks(filepath.Join(stage, member))
			if err != nil {
				return err
			}
			rel, err := filepath.Rel(stage, target)
			if err != nil || !filepath.IsLocal(rel) || rel == "." {
				return errGuardAdapter
			}
		}
		return nil
	}
	if strings.HasSuffix(name, ".zip") {
		z, err := zip.NewReader(f, size)
		if err != nil {
			return err
		}
		for _, item := range z.File {
			if item.FileInfo().IsDir() {
				continue
			}
			if item.Mode()&os.ModeSymlink != 0 {
				r, err := item.Open()
				if err != nil {
					return err
				}
				target, readErr := io.ReadAll(io.LimitReader(r, 1025))
				r.Close()
				if readErr != nil {
					return readErr
				}
				if err := addLink(item.Name, string(target), false); err != nil {
					return err
				}
				continue
			}
			if !item.Mode().IsRegular() {
				return errGuardAdapter
			}
			r, err := item.Open()
			if err != nil {
				return err
			}
			err = write(item.Name, int64(item.UncompressedSize64), item.Mode(), r)
			r.Close()
			if err != nil {
				return err
			}
		}
		return finishLinks()
	}
	var reader io.Reader
	switch {
	case strings.HasSuffix(name, ".tgz"), strings.HasSuffix(name, ".tar.gz"):
		gz, err := gzip.NewReader(f)
		if err != nil {
			return err
		}
		defer gz.Close()
		reader = gz
	case strings.HasSuffix(name, ".tbz2"), strings.HasSuffix(name, ".tar.bz2"):
		reader = bzip2.NewReader(f)
	default:
		return write(command, size, 0500, f)
	}
	tarfile := tar.NewReader(reader)
	for {
		header, err := tarfile.Next()
		if errors.Is(err, io.EOF) {
			return finishLinks()
		}
		if err != nil {
			return err
		}
		if include != nil && (!include(header.Name) || header.Typeflag == tar.TypeSymlink) {
			continue
		}
		switch header.Typeflag {
		case tar.TypeDir:
			continue
		case tar.TypeSymlink, tar.TypeLink:
			if err := addLink(header.Name, header.Linkname, header.Typeflag == tar.TypeLink); err != nil {
				return err
			}
		case tar.TypeReg, tar.TypeRegA:
			if err = write(header.Name, header.Size, header.FileInfo().Mode(), tarfile); err != nil {
				return err
			}
		default:
			return fmt.Errorf("unsupported registry archive member type %d", header.Typeflag)
		}
	}
}

func validRegistryLaunch(launch adapterLaunch) bool {
	if launch.Sandbox == nil || !registryhome.ValidID(launch.Harness) || launch.Tools != nil || launch.Native != nil || launch.ClaudeOverride != "" || launch.CodexOverride != "" || launch.CodexSearchPath != "" || launch.SignIn == nil {
		return false
	}
	box := launch.Sandbox
	// The account folder is created by Studio. It is the only persistent writable mount.
	relative, err := filepath.Rel(filepath.Join(box.StateFolder, codexSignInsName, launch.Harness), launch.SignIn.Home)
	if err != nil {
		return false
	}
	parts := strings.Split(relative, string(filepath.Separator))
	if len(parts) != 2 || !validSignInID(parts[0]) || !strings.HasPrefix(parts[1], "login-") || !isPrivateHarnessFolder(launch.SignIn.Home) {
		return false
	}
	if !reflect.DeepEqual(*launch.SignIn, harnessSignIn{Home: launch.SignIn.Home}) {
		return false
	}
	if folder := launch.RegistryBundle; folder != "" {
		key, err := hex.DecodeString(filepath.Base(folder))
		relative, relErr := filepath.Rel(folder, launch.Program)
		if err != nil || len(key) != sha256.Size || filepath.Dir(folder) != filepath.Join(box.StateFolder, "registry") || !isPrivateHarnessFolder(folder) || relErr != nil || !filepath.IsLocal(relative) || relative == "." {
			return false
		}
	}
	if runtimeFolder := launch.RegistryRuntime; runtimeFolder != "" {
		pins, ok := codexPinsForPlatform(hostAdapterPlatform())
		if !ok {
			return false
		}
		want := filepath.Join(box.StateFolder, "registry", hex.EncodeToString(pins.Node.ArchiveSHA256[:]))
		if runtimeFolder != want || launch.Program != filepath.Join(want, pins.Node.Member) || launch.Members[launch.Program] != pins.Node.MemberSHA256 {
			return false
		}
	}
	for file := range launch.Members {
		if !cleanSandboxPath(file) {
			return false
		}
	}
	return true
}

func registryEnvironment(source []string, launch adapterLaunch) ([]string, bool) {
	if launch.SignIn == nil || !cleanSandboxPath(launch.SignIn.Home) {
		return nil, false
	}
	home := launch.SignIn.Home
	env := []string{"HOME=" + home, "XDG_CONFIG_HOME=" + filepath.Join(home, ".config"), "XDG_DATA_HOME=" + filepath.Join(home, ".local", "share"), "XDG_CACHE_HOME=/tmp/cache", "XDG_STATE_HOME=" + filepath.Join(home, ".local", "state"), "npm_config_cache=/tmp/npm-cache", "UV_CACHE_DIR=/tmp/uv-cache", "TERM=xterm-256color", "LANG=C.UTF-8"}
	// Use each runtime’s private file store during login and verification.
	switch launch.Harness {
	case cursorHarness:
		env = append(env, "AGENT_CLI_CREDENTIAL_STORE=file")
	case antigravityProfile.nativeRegistryID:
		env = append(env, antigravityFileStorage)
	}
	path := "/usr/local/bin:/usr/bin:/bin"
	if launch.RegistryRuntime != "" {
		path = filepath.Dir(launch.Program) + ":" + path
	}
	env = append(env, "PATH="+path)
	if box := launch.Sandbox; box != nil {
		env = box.Development.Apply(env)
	}
	return env, true
}

// Assign registry-supplied variables only after entering the OS sandbox.
func registryArgv(launch adapterLaunch, argv []string) ([]string, error) {
	env, ok := registryEnvironment(nil, launch)
	if !ok {
		return nil, errGuardAdapter
	}
	if len(launch.RegistryEnv) > 64 || len(argv) > 256 {
		return nil, errGuardAdapter
	}
	for _, value := range argv {
		if len(value) > 8192 || strings.ContainsRune(value, 0) {
			return nil, errGuardAdapter
		}
	}
	for key, value := range launch.RegistryEnv {
		// The private account store is selected by Studio on both operating systems.
		if launch.Harness == cursorHarness && key == "AGENT_CLI_CREDENTIAL_STORE" ||
			launch.Harness == antigravityProfile.nativeRegistryID && key == "AGY_CLI_FORCE_FILE_TOKEN_STORAGE" {
			continue
		}
		if !registryEnvKey(key) || len(value) > 4096 || strings.ContainsRune(value, 0) {
			return nil, errGuardAdapter
		}
		env = append(env, key+"="+value)
	}
	slices.Sort(env)
	return append(append([]string{"/usr/bin/env"}, env...), argv...), nil
}

func registryEnvKey(key string) bool {
	if len(key) == 0 || len(key) > 128 {
		return false
	}
	for i, c := range key {
		if c != '_' && (c < 'A' || c > 'Z') && (i == 0 || c < '0' || c > '9') {
			return false
		}
	}
	for _, prefix := range []string{"LD_", "DYLD_", "NODE_", "NPM_", "PYTHON", "RUBY", "PERL", "BASH", "ENV", "XDG_", "LGTM_", "GIT_", "SSL_", "CURL_", "UV_", "SSH_", "TMP", "ZDOTDIR", "SHELLOPTS", "BUN_", "JAVA_", "JDK_", "GODEBUG", "GOTOOL", "GRADLE_", "DOTNET_"} {
		if strings.HasPrefix(key, prefix) {
			return false
		}
	}
	return key != "HOME" && key != "PATH" && key != "SHELL" && !strings.Contains(key, "PROXY") && !strings.Contains(key, "CERT") && !strings.HasSuffix(key, "_HOME") && !strings.HasSuffix(key, "_PATH") && !strings.HasSuffix(key, "_DIR") && !strings.HasSuffix(key, "_EXECUTABLE")
}
