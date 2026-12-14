package toolsets

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

var descriptions = []description{
	{name: "node", binary: "node", manifests: []string{".nvmrc", ".node-version", "package.json"},
		index: nodeIndex, install: installArchive, probe: probe{pattern: regexp.MustCompile(`^v?([0-9.]+)$`)}},
	{name: "npm", binary: "npm", index: npmIndex("npm"), install: installNPM("npm", "npx")},
	{name: "pnpm", binary: "pnpm", index: npmIndex("pnpm"), install: installNPM("pnpm", "pnpx")},
	{name: "yarn", binary: "yarn", index: yarnIndex, install: installNPM("yarn", "yarnpkg")},
	{name: "bun", binary: "bun", index: bunIndex, install: installBun},
	{name: "deno", binary: "deno", manifests: []string{".dvmrc", "deno.json"}, index: denoIndex, install: installDeno,
		probe: probe{pattern: regexp.MustCompile(`^deno ([0-9.]+)(?:\s|$)`)}},
	{name: "go", binary: "go", manifests: []string{"go.mod", "go.work"}, index: goIndex, install: installArchive,
		probe: probe{args: []string{"version"}, pattern: regexp.MustCompile(`^go version go([0-9.]+)\s`)}},
	{name: "python", binary: "python", manifests: []string{".python-version", "pyproject.toml"}, index: pythonIndex, install: installPython,
		probe: probe{pattern: regexp.MustCompile(`^Python ([0-9.]+)$`)}},
	{name: "rust", binary: "rustc", manifests: []string{"rust-toolchain.toml", "rust-toolchain"}, index: rustIndex, install: installRust,
		probe: probe{pattern: regexp.MustCompile(`^rustc ([0-9.]+)(?:\s|$)`)}},
	{name: "java", binary: "java", manifests: []string{".java-version", ".sdkmanrc"}, index: javaIndex, install: installJava,
		probe: probe{args: []string{"-version"}, java: true, pattern: regexp.MustCompile(`^(?:openjdk|java) version "([^"]+)"`)}},
}

func (p platform) x64() string {
	if p.arch == "amd64" {
		return "x64"
	}
	return "arm64"
}

func (p platform) triple() string {
	cpu := "aarch64"
	if p.arch == "amd64" {
		cpu = "x86_64"
	}
	if p.os == "darwin" {
		return cpu + "-apple-darwin"
	}
	return cpu + "-unknown-linux-gnu"
}

func nodeIndex(f *fetcher, p platform, r request) (release, error) {
	const base = "https://nodejs.org/dist/"
	v := r.exact
	if v == "" {
		type row struct {
			Version string
			Files   []string
		}
		var rows []row
		platformFile := p.os + "-" + p.x64()
		if p.os == "darwin" {
			platformFile = "osx-arm64-tar"
		}
		if err := f.json(base+"index.json", "", &rows); err != nil {
			return release{}, err
		}
		selected, ok := newest(rows, func(item row) string {
			if len(item.Files) > 0 && !slices.Contains(item.Files, platformFile) {
				return ""
			}
			return strings.TrimPrefix(item.Version, "v")
		}, r)
		if !ok {
			return release{}, errNoRelease
		}
		v = strings.TrimPrefix(selected.Version, "v")
	}
	dir := base + "v" + v + "/"
	filename := "node-v" + v + "-" + p.os + "-" + p.x64() + ".tar.gz"
	sum, err := f.checksums(dir+"SHASUMS256.txt", filename)
	return release{v, artifact{dir + filename, sum}}, err
}

type npmVersion struct {
	Dist struct{ Tarball, Integrity string }
}

func npmIndex(name string) func(*fetcher, platform, request) (release, error) {
	return func(f *fetcher, _ platform, r request) (release, error) {
		address := "https://registry.npmjs.org/" + url.PathEscape(name)
		if r.exact != "" {
			var row npmVersion
			if err := f.json(address+"/"+r.exact, "", &row); err != nil {
				return release{}, err
			}
			return npmRelease(r.exact, row), nil
		}
		var index struct{ Versions map[string]npmVersion }
		if err := f.json(address, "application/vnd.npm.install-v1+json", &index); err != nil {
			return release{}, err
		}
		var versions []string
		for v := range index.Versions {
			versions = append(versions, v)
		}
		v, ok := newest(versions, func(v string) string { return v }, r)
		if !ok {
			return release{}, errNoRelease
		}
		return npmRelease(v, index.Versions[v]), nil
	}
}

func npmRelease(v string, row npmVersion) release {
	return release{v, artifact{row.Dist.Tarball, "sri:" + row.Dist.Integrity}}
}

func yarnIndex(f *fetcher, p platform, r request) (release, error) {
	if r.exact != "" && CompareVersions(r.exact, "2.0.0") < 0 {
		return npmIndex("yarn")(f, p, r)
	}
	modern, err := npmIndex("@yarnpkg/cli-dist")(f, p, r)
	if errors.Is(err, errNoRelease) {
		return npmIndex("yarn")(f, p, r)
	}
	return modern, err
}

func installNPM(name, secondary string) func(*installation, platform, release) error {
	return func(i *installation, p platform, r release) error {
		dest := filepath.Join(i.stage, "package")
		if err := i.unpack(r.asset, dest, true); err != nil {
			return err
		}
		f, err := os.Open(filepath.Join(dest, "package.json"))
		if err != nil {
			return errors.New("the verified package has no package.json")
		}
		defer f.Close()
		var spec struct {
			Bin                  map[string]string
			OptionalDependencies map[string]string
		}
		if json.NewDecoder(io.LimitReader(f, 1<<20)).Decode(&spec) != nil {
			return errors.New("the verified package has invalid executable metadata")
		}
		binaries := []string{name, secondary}
		var native string
		if name == "pnpm" {
			packageName := "@pnpm/exe." + p.os + "-" + p.x64()
			if v := spec.OptionalDependencies[packageName]; v != "" {
				if v != r.version {
					return errors.New("the verified pnpm package specifies an unexpected native version")
				}
				rel, err := npmIndex(packageName)(i.fetcher, p, request{exact: v})
				if err != nil {
					return err
				}
				dir := filepath.Join(i.work, "pnpm-native")
				if err := i.unpack(rel.asset, dir, true); err != nil {
					return err
				}
				native = filepath.Join(dir, "pnpm")
				binaries = append(binaries, "pn", "pnx")
			}
		}
		for _, binary := range binaries {
			path := filepath.Clean(spec.Bin[binary])
			if path == "." && binary != name {
				continue
			}
			target := filepath.Join(dest, path)
			if path == "." || !filepath.IsLocal(path) {
				return errors.New("the verified package has an invalid executable path")
			}
			if native != "" {
				// Use the verified platform binary in the launcher package,
				// where pnpm can find its bundled Node build helpers.
				link := filepath.Join(i.work, "native-"+binary)
				if os.Link(native, link) != nil || os.Rename(link, target) != nil {
					return errors.New("cannot place the verified pnpm executable")
				}
			}
			if os.Chmod(target, 0o755) != nil {
				return errors.New("cannot enable the package manager executable")
			}
			if err := makeBinLink(i.stage, binary, filepath.Join("package", path)); err != nil {
				return err
			}
		}
		return nil
	}
}

func githubTags(f *fetcher, repo, prefix string, r request) (string, error) {
	if r.exact != "" {
		return r.exact, nil
	}
	var versions []string
	for page := 1; ; page++ {
		var tags []struct{ Name string }
		endpoint := fmt.Sprintf("https://api.github.com/repos/%s/tags?per_page=100&page=%d", repo, page)
		if err := f.json(endpoint, "application/vnd.github+json", &tags); err != nil {
			return "", err
		}
		for _, tag := range tags {
			if v, ok := strings.CutPrefix(tag.Name, prefix); ok {
				versions = append(versions, v)
			}
		}
		if len(tags) < 100 {
			break
		}
	}
	if v, ok := newest(versions, func(v string) string { return v }, r); ok {
		return v, nil
	}
	return "", errNoRelease
}

func bunIndex(f *fetcher, p platform, r request) (release, error) {
	const repo = "oven-sh/bun"
	v, err := githubTags(f, repo, "bun-v", r)
	if err != nil {
		return release{}, err
	}
	arch := "aarch64"
	if p.arch == "amd64" {
		arch = "x64-baseline"
	}
	filename := "bun-" + p.os + "-" + arch + ".zip"
	base := "https://github.com/" + repo + "/releases/download/bun-v" + v + "/"
	sum, err := f.checksums(base+"SHASUMS256.txt", filename)
	return release{v, artifact{base + filename, sum}}, err
}

func denoIndex(f *fetcher, p platform, r request) (release, error) {
	const base = "https://api.github.com/repos/denoland/deno/releases"
	const accept = "application/vnd.github+json"
	filename := "deno-" + p.triple() + ".zip"
	type githubRelease struct {
		Tag               string `json:"tag_name"`
		Draft, Prerelease bool
		Assets            []struct {
			Name, Digest, State string
			URL                 string `json:"browser_download_url"`
		}
	}
	type candidate struct {
		release
		sidecar string
	}
	var candidates []candidate
	collect := func(row githubRelease) {
		v, _ := strings.CutPrefix(row.Tag, "v")
		if row.Draft || row.Prerelease || !stableVersion(v) || !r.matches(v) {
			return
		}
		c := candidate{release: release{version: v}}
		for _, a := range row.Assets {
			if a.State != "uploaded" || a.URL == "" {
				continue
			}
			switch a.Name {
			case filename:
				c.asset = artifact{a.URL, a.Digest}
			case filename + ".sha256sum":
				c.sidecar = a.URL
			}
		}
		if c.asset.url != "" {
			candidates = append(candidates, c)
		}
	}
	if r.exact != "" {
		var row githubRelease
		if err := f.json(base+"/tags/v"+r.exact, accept, &row); err != nil {
			if errors.Is(err, errSourceNotFound) {
				return release{}, fmt.Errorf("Deno %s: %w", r.exact, errNoRelease)
			}
			return release{}, err
		}
		collect(row)
		if len(candidates) == 0 {
			return release{}, fmt.Errorf("Deno %s has no %s archive: %w", r.exact, filename, errNoRelease)
		}
	} else {
		for page := 1; ; page++ {
			var rows []githubRelease
			if err := f.json(fmt.Sprintf("%s?per_page=30&page=%d", base, page), accept, &rows); err != nil {
				return release{}, err
			}
			for _, row := range rows {
				collect(row)
			}
			if len(rows) < 30 {
				break
			}
		}
	}
	slices.SortFunc(candidates, func(a, b candidate) int { return CompareVersions(b.version, a.version) })
	for _, c := range candidates {
		if _, _, err := digest(c.asset.checksum); err == nil {
			return c.release, nil
		}
		if c.sidecar != "" {
			sum, err := f.checksums(c.sidecar, filename)
			if err != nil && !errors.Is(err, errSourceNotFound) && !errors.Is(err, errArchiveChecksum) {
				return release{}, err
			}
			if _, _, err := digest(sum); err == nil {
				c.asset.checksum = sum
				return c.release, nil
			}
		}
	}
	if r.exact != "" {
		return release{}, fmt.Errorf("Deno %s has no supported archive checksum for %s", r.exact, filename)
	}
	return release{}, fmt.Errorf("%w with a verifiable Deno archive checksum", errNoRelease)
}

func goIndex(f *fetcher, p platform, r request) (release, error) {
	const base = "https://go.dev/dl/"
	type file struct{ Filename, OS, Arch, Kind, SHA256 string }
	var rows []struct {
		Version string
		Files   []file
	}
	if err := f.json(base+"?mode=json&include=all", "", &rows); err != nil {
		return release{}, err
	}
	var releases []release
	for _, row := range rows {
		v := strings.TrimPrefix(row.Version, "go")
		if dotted.MatchString(v) {
			v += ".0"
		}
		for _, file := range row.Files {
			if file.OS == p.os && file.Arch == p.arch && file.Kind == "archive" && strings.HasSuffix(file.Filename, ".tar.gz") {
				releases = append(releases, release{v, artifact{base + file.Filename, "sha256:" + file.SHA256}})
			}
		}
	}
	if rel, ok := newest(releases, func(r release) string { return r.version }, r); ok {
		return rel, nil
	}
	return release{}, errNoRelease
}

func installArchive(i *installation, _ platform, r release) error {
	return i.unpack(r.asset, i.stage, true)
}

func installBun(i *installation, _ platform, r release) error {
	return installBinaryArchive(i, r, "bun", true)
}

func installDeno(i *installation, _ platform, r release) error {
	return installBinaryArchive(i, r, "deno", false)
}

func installBinaryArchive(i *installation, r release, binary string, strip bool) error {
	bin := filepath.Join(i.stage, "bin")
	if err := i.unpack(r.asset, bin, strip); err != nil {
		return err
	}
	if err := os.Chmod(filepath.Join(bin, binary), 0o755); err != nil {
		return errors.New("cannot enable the archive executable")
	}
	return nil
}

func makeBinLink(stage, name, target string) error {
	bin := filepath.Join(stage, "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		return errors.New("cannot create the tool's bin folder")
	}
	if err := os.Symlink(filepath.Join("..", target), filepath.Join(bin, name)); err != nil {
		return errors.New("cannot link the tool's executable")
	}
	return nil
}
