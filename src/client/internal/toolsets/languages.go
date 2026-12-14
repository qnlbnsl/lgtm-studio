package toolsets

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/BurntSushi/toml"
)

func pythonPlatform(p platform) (cpu, libc string) {
	cpu, _, _ = strings.Cut(p.triple(), "-")
	libc = "gnu"
	if p.os == "darwin" {
		libc = "none"
	}
	return cpu, libc
}

func pythonIndex(f *fetcher, p platform, r request) (release, error) {
	const address = "https://raw.githubusercontent.com/astral-sh/uv/main/crates/uv-python-managed/download-metadata.json"
	type entry struct {
		Name, OS, Libc, Prerelease, URL, SHA256 string
		Major, Minor, Patch                     int
		Variant                                 *string
		Arch                                    struct{ Family string }
	}
	var index map[string]entry
	if err := f.json(address, "", &index); err != nil {
		return release{}, err
	}
	cpu, libc := pythonPlatform(p)
	var releases []release
	for _, row := range index {
		if row.Name == "cpython" && row.OS == p.os && row.Arch.Family == cpu && row.Libc == libc &&
			row.Variant == nil && row.Prerelease == "" && strings.HasSuffix(row.URL, ".tar.gz") {
			v := fmt.Sprintf("%d.%d.%d", row.Major, row.Minor, row.Patch)
			releases = append(releases, release{v, artifact{row.URL, "sha256:" + row.SHA256}})
		}
	}
	if rel, ok := newest(releases, func(r release) string { return r.version }, r); ok {
		return rel, nil
	}
	return release{}, errNoRelease
}

func installPython(i *installation, p platform, r release) error {
	const uv = "https://api.github.com/repos/astral-sh/uv/releases/latest"
	var latest struct {
		Assets []struct {
			Name, Digest string
			URL          string `json:"browser_download_url"`
		}
	}
	if err := i.json(uv, "application/vnd.github+json", &latest); err != nil {
		return err
	}
	uvName := "uv-" + p.triple() + ".tar.gz"
	for _, a := range latest.Assets {
		if a.Name == uvName {
			if err := i.unpack(artifact{a.URL, a.Digest}, filepath.Join(i.stage, "bin"), true); err != nil {
				return err
			}
			return i.uvPython(p, r)
		}
	}
	return errors.New("the uv release has no archive for this machine")
}

func (i *installation) uvPython(p platform, r release) error {
	archive := filepath.Join(i.work, assetName(r.asset.url))
	if err := i.download(r.asset, archive); err != nil {
		return err
	}
	if err := i.measureGzip(archive); err != nil {
		return err
	}
	cpu, libc := pythonPlatform(p)
	parts := strings.Split(r.version, ".")
	major, _ := strconv.Atoi(parts[0])
	minor, _ := strconv.Atoi(parts[1])
	patch, _ := strconv.Atoi(parts[2])
	key := "cpython-" + r.version + "-" + p.os + "-" + cpu + "-" + libc
	entry := map[string]any{
		"name": "cpython", "arch": map[string]string{"family": cpu}, "os": p.os, "libc": libc,
		"major": major, "minor": minor, "patch": patch, "url": localURL(archive),
		"sha256": strings.TrimPrefix(r.asset.checksum, "sha256:"),
	}
	data, err := json.Marshal(map[string]any{key: entry})
	if err != nil {
		return err
	}
	catalog := filepath.Join(i.work, "python.json")
	if os.WriteFile(catalog, data, 0o600) != nil {
		return errors.New("cannot prepare offline Python release metadata")
	}
	managed := filepath.Join(i.stage, "python")
	env := []string{
		"UV_PYTHON_DOWNLOADS_JSON_URL=" + catalog,
		"UV_PYTHON_INSTALL_DIR=" + managed,
		"UV_CACHE_DIR=" + filepath.Join(i.work, "cache"),
	}
	if err := i.run(filepath.Join(i.stage, "bin", "uv"), env, "--no-config", "python", "install", "--no-bin", r.version); err != nil {
		return err
	}
	if err := i.checkSize(byteLimit); err != nil {
		return err
	}
	// uv can produce absolute links to its staging directory. Link directly to the
	// versioned interpreter so that the published layout remains relocatable.
	target := "python/" + key + "/bin/python" + parts[0] + "." + parts[1]
	for _, name := range []string{"python", "python3", "python" + parts[0] + "." + parts[1]} {
		if err := makeBinLink(i.stage, name, target); err != nil {
			return err
		}
	}
	return nil
}

const rustDist = "https://static.rust-lang.org/dist/"

func rustIndex(f *fetcher, _ platform, r request) (release, error) {
	v := r.exact
	if v == "" {
		var stable struct {
			Pkg struct {
				Rust struct{ Version string }
			}
		}
		data, err := f.metadata(rustDist+"channel-rust-stable.toml", "")
		if err != nil {
			return release{}, err
		}
		if toml.Unmarshal(data, &stable) != nil {
			return release{}, errors.New("invalid Rust release metadata")
		}
		v, _, _ = strings.Cut(stable.Pkg.Rust.Version, " ")
		if !stableVersion(v) || !r.matches(v) {
			v, err = githubTags(f, "rust-lang/rust", "", r)
			if err != nil {
				return release{}, err
			}
		}
	}
	name := "channel-rust-" + v + ".toml"
	address := rustDist + name
	sum, err := f.checksums(address+".sha256", name)
	return release{v, artifact{address, sum}}, err
}

func installRust(i *installation, p platform, r release) error {
	dist := filepath.Join(i.work, "mirror", "dist")
	manifest := filepath.Join(dist, assetName(r.asset.url))
	original := filepath.Join(i.work, "original.toml")
	if err := i.download(r.asset, original); err != nil {
		return err
	}
	if err := i.rustMirror(p, original, manifest); err != nil {
		return err
	}
	init := filepath.Join(i.work, "rustup-init")
	address := "https://static.rust-lang.org/rustup/dist/" + p.triple() + "/rustup-init"
	sum, err := i.checksums(address+".sha256", "rustup-init")
	if err != nil {
		return err
	}
	if err := i.download(artifact{address, sum}, init); err != nil {
		return err
	}
	if os.Chmod(init, 0o700) != nil {
		return errors.New("cannot enable the verified rustup installer")
	}
	env := []string{"CARGO_HOME=" + filepath.Join(i.stage, "cargo"), "RUSTUP_HOME=" + filepath.Join(i.stage, "rustup"),
		"RUSTUP_DIST_SERVER=" + localURL(filepath.Dir(dist)), "RUSTUP_INIT_SKIP_PATH_CHECK=yes"}
	if err := i.run(init, env, "-y", "--no-modify-path", "--profile", "minimal",
		"--default-host", p.triple(), "--default-toolchain", r.version); err != nil {
		return err
	}
	if err := i.checkSize(byteLimit); err != nil {
		return err
	}
	toolchain := filepath.Join("rustup", "toolchains", r.version+"-"+p.triple(), "bin")
	return os.Symlink(toolchain, filepath.Join(i.stage, "bin"))
}

func (i *installation) rustMirror(p platform, original, manifest string) error {
	data, err := os.ReadFile(original)
	if err != nil {
		return errors.New("cannot read the verified Rust manifest")
	}
	var index struct {
		Pkg map[string]struct {
			Target map[string]map[string]any
		}
		Raw map[string]any `toml:"-"`
	}
	if toml.Unmarshal(data, &index) != nil || toml.Unmarshal(data, &index.Raw) != nil {
		return errors.New("invalid Rust release manifest")
	}
	// rustup installs the minimal profile from a local mirror. Each archive
	// is bounded and verified with the hash from the already verified manifest.
	for _, name := range []string{"rustc", "rust-std", "cargo"} {
		target := index.Pkg[name].Target[p.triple()]
		source, _ := target["url"].(string)
		hash, _ := target["hash"].(string)
		asset := assetName(source)
		if !strings.HasSuffix(asset, ".tar.gz") {
			return errNoRelease
		}
		file := filepath.Join(filepath.Dir(manifest), asset)
		if err := i.download(artifact{source, "sha256:" + hash}, file); err != nil {
			return err
		}
		if err := i.measureGzip(file); err != nil {
			return err
		}
		pkg, _ := index.Raw["pkg"].(map[string]any)
		component, _ := pkg[name].(map[string]any)
		targets, _ := component["target"].(map[string]any)
		entry, ok := targets[p.triple()].(map[string]any)
		if !ok {
			return errors.New("invalid Rust component metadata")
		}
		entry["url"] = localURL(file)
		for _, field := range []string{"xz_url", "xz_hash", "zst_url", "zst_hash"} {
			delete(entry, field)
		}
	}
	data, err = toml.Marshal(index.Raw)
	if err != nil || os.WriteFile(manifest, data, 0o600) != nil {
		return errors.New("cannot prepare the offline Rust manifest")
	}
	sum := fmt.Sprintf("%x  %s\n", sha256.Sum256(data), filepath.Base(manifest))
	if os.WriteFile(manifest+".sha256", []byte(sum), 0o600) != nil {
		return errors.New("cannot prepare the offline Rust checksum")
	}
	return nil
}

func localURL(path string) string { return (&url.URL{Scheme: "file", Path: path}).String() }

func (i *installation) run(program string, env []string, args ...string) error {
	cmd := exec.CommandContext(i.ctx, program, args...)
	cmd.Dir = i.work
	cmd.Env = append([]string{"PATH=/usr/bin:/bin", "HOME=" + i.work, "TMPDIR=" + i.work,
		"XDG_CACHE_HOME=" + i.work, "XDG_CONFIG_HOME=" + i.work, "XDG_DATA_HOME=" + i.work}, env...)
	cmd.WaitDelay = time.Second
	if err := cmd.Run(); err != nil {
		if i.ctx.Err() != nil {
			return i.ctx.Err()
		}
		return fmt.Errorf("verified %s installer did not complete: %w", filepath.Base(program), err)
	}
	return nil
}

func javaIndex(f *fetcher, p platform, r request) (release, error) {
	const base = "https://api.adoptium.net/v3/"
	features := []int{}
	if r.exact != "" {
		first, _, _ := strings.Cut(r.exact, ".")
		major, _ := strconv.Atoi(first)
		features = append(features, major)
	} else {
		var info struct {
			Available []int `json:"available_releases"`
		}
		if err := f.json(base+"info/available_releases", "", &info); err != nil {
			return release{}, err
		}
		features = info.Available
		slices.Sort(features)
		slices.Reverse(features)
	}
	osName, arch := p.os, p.x64()
	if osName == "darwin" {
		osName = "mac"
	}
	if arch == "arm64" {
		arch = "aarch64"
	}
	for _, feature := range features {
		endpoint := fmt.Sprintf("%sassets/feature_releases/%d/ga", base, feature)
		const sort = "sort_method=DEFAULT&sort_order=DESC"
		for page := 0; ; page++ {
			var rows []struct {
				Version  struct{ Major, Minor, Security int } `json:"version_data"`
				Binaries []struct {
					Package struct{ Link, Checksum string }
				}
			}
			address := fmt.Sprintf("%s?architecture=%s&os=%s&image_type=jdk&jvm_impl=hotspot&%s&page_size=20&page=%d",
				endpoint, arch, osName, sort, page)
			headers, err := f.jsonResponse(address, "", &rows)
			if page == 0 && errors.Is(err, errSourceNotFound) {
				// Adoptium returns 404 when a filter finds no builds. Confirm
				// that the feature endpoint works without the platform filter.
				var builds []json.RawMessage
				if lookupErr := f.json(endpoint+"?"+sort+"&page_size=1", "", &builds); lookupErr != nil {
					return release{}, fmt.Errorf("Java %d release lookup: %w", feature, lookupErr)
				}
				break
			}
			if err != nil {
				return release{}, fmt.Errorf("Java %d release lookup: %w", feature, err)
			}
			for _, row := range rows {
				v := fmt.Sprintf("%d.%d.%d", row.Version.Major, row.Version.Minor, row.Version.Security)
				for _, binary := range row.Binaries {
					pkg := binary.Package
					if r.matches(v) && pkg.Link != "" && pkg.Checksum != "" {
						return release{v, artifact{pkg.Link, "sha256:" + pkg.Checksum}}, nil
					}
				}
			}
			if !strings.Contains(headers.Get("Link"), `rel="next"`) {
				break
			}
		}
	}
	return release{}, errNoRelease
}

func installJava(i *installation, p platform, r release) error {
	if p.os != "darwin" {
		return installArchive(i, p, r)
	}
	if err := i.unpack(r.asset, i.stage, true); err != nil {
		return err
	}
	if err := os.Symlink("Contents/Home/bin", filepath.Join(i.stage, "bin")); err != nil {
		return errors.New("cannot link the Java executable folder")
	}
	return nil
}
