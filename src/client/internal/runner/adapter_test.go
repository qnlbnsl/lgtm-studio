package runner

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"golang.org/x/sys/unix"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

const (
	pinFixtureVersion   = "0.119.2"
	pinFixtureAdapter   = "claude-agent-acp"
	pinFixtureCompanion = "claude"
)

func TestSprint5AdapterPin(t *testing.T) {
	t.Parallel()
	t.Run("targets", testAdapterPinTargets)
	t.Run("transfer", testAdapterTransferBudget)
	t.Run("cache", func(t *testing.T) {
		t.Parallel()
		build := buildACPFixture(t)
		for _, suffix := range []string{"linux-x64.tar.gz", "darwin-arm64.zip"} {
			t.Run("describe_"+suffix, func(t *testing.T) {
				t.Parallel()
				f := newAdapterPinFixture(t, build, suffix)
				f.requireMissing(t)
				if f.fetches != 0 {
					t.Fatal("a start fetched the missing archive")
				}
				for range 2 {
					f.describe(t, true)
					f.requireMarker(t)
					if os.Remove(f.marker) != nil {
						t.Fatal("could not reset the execution marker")
					}
				}
				launch := f.cached(t)
				if f.fetches != 1 {
					t.Fatalf("two descriptions and one start fetched the archive %d times, want one", f.fetches)
				}
				f.requirePrivateLaunch(t, launch)
				f.guard(t, launch, true)
			})
		}

		t.Run("install_into_a_new_state_folder", func(t *testing.T) {
			t.Parallel()
			// The pinned bubblewrap's cache sits in the adapter cache, which a new client has not
			// made when its first probe installs the pinned copy.
			f := newAdapterPinFixture(t, build, "linux-x64.tar.gz")
			f.cache.root = filepath.Join(f.root, "adapter", "bubblewrap")
			launch, err := f.cache.resolve(context.Background(), true)
			if err != nil || launch.Program == "" {
				t.Fatalf("installing into a state folder without its adapter cache failed: %v", err)
			}
			if f.fetches != 1 {
				t.Fatalf("the install fetched the archive %d times, want one", f.fetches)
			}
		})

		t.Run("start_does_not_fetch", func(t *testing.T) {
			t.Parallel()
			f := newAdapterPinFixture(t, build, "linux-x64.tar.gz")
			f.requireMissing(t)
			if f.fetches != 0 {
				t.Fatal("a start fetched the missing archive")
			}
			f.requireNoMarker(t)
			f.describe(t, true)
			if f.fetches != 1 {
				t.Fatal("the following description did not fetch the missing archive exactly once")
			}
			f.requireMarker(t)
		})

		for _, name := range []string{
			"archive_digest", "malformed_archive", "member_size", "adapter_digest", "companion_digest",
			"unexpected_member", "duplicate_member", "nonregular_member",
		} {
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				f := newAdapterPinFixture(t, build, "linux-x64.tar.gz")
				switch name {
				case "archive_digest":
					f.cache.pin.ArchiveSHA256[0] ^= 1
				case "malformed_archive":
					f.archive = []byte("this fixture is not a compressed archive")
					f.cache.pin.ArchiveSHA256 = sha256.Sum256(f.archive)
				case "member_size":
					f.cache.pin.CompanionSize++
				case "adapter_digest":
					f.cache.pin.AdapterSHA256 = sha256.Sum256(changedFixtureBytes(f.adapter))
				case "companion_digest":
					f.cache.pin.CompanionSHA256 = sha256.Sum256(changedFixtureBytes(f.companion))
				default:
					members := f.members()
					switch name {
					case "unexpected_member":
						members = append(members, adapterFixtureMember{name: "unexpected", data: []byte("fixture")})
					case "duplicate_member":
						members = append(members, members[1])
					case "nonregular_member":
						members[1].kind = tar.TypeSymlink
						members[1].data = nil
						// The size fits the malformed entry. Its type must be refused.
						f.cache.pin.CompanionSize = 0
						f.cache.pin.CompanionSHA256 = sha256.Sum256(nil)
					}
					f.archive = makeAdapterFixtureArchive(t, f.cache.pin.Asset, members)
					f.cache.pin.ArchiveSHA256 = sha256.Sum256(f.archive)
				}
				f.describe(t, false)
				f.requireMissing(t)
				f.requireNoMarker(t)
				f.requireNoPublishedMembers(t)
				if f.fetches != 1 {
					t.Fatal("the rejected description did not exercise the local installer exactly once")
				}
			})
		}

		t.Run("interrupted_install", func(t *testing.T) {
			t.Parallel()
			f := newAdapterPinFixture(t, build, "linux-x64.tar.gz")
			f.interrupt = true
			f.describe(t, false)
			f.requireMissing(t)
			f.requireNoMarker(t)
			f.requireNoPublishedMembers(t)
			if f.fetches != 1 {
				t.Fatal("the interrupted download was fetched again on start")
			}
			f.interrupt = false
			f.describe(t, true)
			f.requireMarker(t)
			if f.fetches != 2 {
				t.Fatal("the next description did not replace the incomplete download with one fresh archive")
			}
		})

		for _, name := range []string{"cached_adapter_bytes", "cached_companion_bytes", "incomplete_cache"} {
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				f := newAdapterPinFixture(t, build, "linux-x64.tar.gz")
				launch := f.installForStart(t)
				switch name {
				case "cached_adapter_bytes":
					changeAdapterFixtureFile(t, launch.Program, f.adapter)
				case "cached_companion_bytes":
					changeAdapterFixtureFile(t, f.companionPath(launch), f.companion)
				case "incomplete_cache":
					path := f.companionPath(launch)
					if os.Chmod(filepath.Dir(path), 0o700) != nil || os.Remove(path) != nil {
						t.Fatal("could not remove the companion from the fixture cache")
					}
				}
				f.requireUnusableStart(t)
				f.requireNoMarker(t)
				if f.fetches != 1 {
					t.Fatal("a start fetched an archive after cache damage")
				}
			})
		}

		for _, name := range []string{"adapter_bytes_at_launch", "companion_bytes_at_launch",
			"runtime_bytes_at_launch", "cache_identity_at_launch"} {
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				f := newAdapterPinFixture(t, build, "linux-x64.tar.gz")
				launch := f.installForStart(t)
				switch name {
				case "adapter_bytes_at_launch":
					changeAdapterFixtureFile(t, launch.Program, f.adapter)
				case "companion_bytes_at_launch":
					changeAdapterFixtureFile(t, f.companionPath(launch), f.companion)
				case "runtime_bytes_at_launch":
					// The accepted recipes use an adjacent companion. Add a local
					// selected override only to exercise the guard's launch closure.
					path := filepath.Join(f.root, "selected-runtime")
					if os.WriteFile(path, f.companion, 0o500) != nil {
						t.Fatal("could not stage the selected runtime fixture")
					}
					launch.ClaudeOverride = path
					launch.Members[path] = sha256.Sum256(f.companion)
					f.guard(t, launch, true)
					if os.Remove(f.marker) != nil {
						t.Fatal("could not reset the selected runtime control marker")
					}
					changeAdapterFixtureFile(t, path, f.companion)
				case "cache_identity_at_launch":
					replaceAdapterFixtureEntry(t, f, launch)
				}
				f.guard(t, launch, false)
			})
		}
	})
}

type adapterPinFixture struct {
	cache              adapterCache
	root, marker       string
	build              acpFixtureBuild
	adapter, companion []byte
	archive            []byte
	fetches, launches  int
	interrupt          bool
}

type adapterFixtureMember struct {
	name string
	data []byte
	kind byte
}

func newAdapterPinFixture(t *testing.T, build acpFixtureBuild, suffix string) *adapterPinFixture {
	t.Helper()
	root := claimTestRoot(t)
	f := &adapterPinFixture{
		root: root, marker: filepath.Join(root, "adapter-entered"), build: build,
		companion: []byte("#!/bin/sh\nexit 0\n"),
	}
	if os.Mkdir(filepath.Join(root, "runner"), 0o700) != nil {
		t.Fatal("could not prepare the fixture journal directory")
	}
	script := acpScript{}.mark(f.marker)
	script = append(script, describeACPChoices(pinFixtureVersion, true,
		acpSelect("mode", "mode", "auto", acpChoice("auto", "Automatic review")))...)
	scenario := build.launch(t, root, "adapter-scenario.json", pinFixtureVersion, script.wait("never-release-adapter"))
	quote := func(path string) string { return "'" + strings.ReplaceAll(path, "'", "'\\''") + "'" }
	f.adapter = []byte("#!/bin/sh\nexec " + quote(scenario.Program) + " " + quote(scenario.Args[0]) + "\n")
	asset := pinFixtureAdapter + "-" + suffix
	f.archive = makeAdapterFixtureArchive(t, asset, f.members())
	f.cache = adapterCache{
		root: filepath.Join(root, "cache"),
		pin: adapterPin{
			Asset: asset, Version: pinFixtureVersion,
			ArchiveSHA256: sha256.Sum256(f.archive),
			AdapterSHA256: sha256.Sum256(f.adapter), CompanionSHA256: sha256.Sum256(f.companion),
			AdapterSize: int64(len(f.adapter)), CompanionSize: int64(len(f.companion)),
		},
		openArchive: func(_ context.Context, asset string) (io.ReadCloser, error) {
			f.fetches++
			if asset != f.cache.pin.Asset {
				return nil, errors.New("the cache requested the wrong fixture asset")
			}
			if f.interrupt {
				return io.NopCloser(io.MultiReader(bytes.NewReader(f.archive[:len(f.archive)/2]), adapterFixtureReadError{})), nil
			}
			return io.NopCloser(bytes.NewReader(f.archive)), nil
		},
	}
	t.Cleanup(func() {
		// The installer can publish directories that are read-only to their owner.
		_ = filepath.WalkDir(f.root, func(path string, entry os.DirEntry, err error) error {
			if err == nil && entry.IsDir() {
				return os.Chmod(path, 0o700)
			}
			return nil
		})
	})
	return f
}

func (f *adapterPinFixture) members() []adapterFixtureMember {
	return []adapterFixtureMember{
		{name: pinFixtureAdapter, data: f.adapter},
		{name: pinFixtureCompanion, data: f.companion},
	}
}

func makeAdapterFixtureArchive(t *testing.T, asset string, members []adapterFixtureMember) []byte {
	t.Helper()
	var data bytes.Buffer
	if strings.HasSuffix(asset, ".zip") {
		archive := zip.NewWriter(&data)
		for _, member := range members {
			header := &zip.FileHeader{Name: member.name, Method: zip.Deflate}
			header.SetMode(0o755)
			writer, err := archive.CreateHeader(header)
			if err != nil {
				t.Fatal("could not create a fixture Zip member")
			}
			if _, err := writer.Write(member.data); err != nil {
				t.Fatal("could not write a fixture Zip member")
			}
		}
		if archive.Close() != nil {
			t.Fatal("could not finish the fixture Zip archive")
		}
		return data.Bytes()
	}
	compressed := gzip.NewWriter(&data)
	archive := tar.NewWriter(compressed)
	for _, member := range members {
		header := &tar.Header{Name: member.name, Mode: 0o755, Size: int64(len(member.data)), Typeflag: member.kind}
		if member.kind == tar.TypeSymlink {
			header.Linkname = pinFixtureAdapter
		}
		if archive.WriteHeader(header) != nil {
			t.Fatal("could not create a fixture tar member")
		}
		if len(member.data) != 0 {
			if _, err := archive.Write(member.data); err != nil {
				t.Fatal("could not write a fixture tar member")
			}
		}
	}
	if archive.Close() != nil || compressed.Close() != nil {
		t.Fatal("could not finish the fixture tar archive")
	}
	return data.Bytes()
}

type adapterFixtureReadError struct{}

func (adapterFixtureReadError) Read([]byte) (int, error) {
	return 0, errors.New("the local fixture transfer was interrupted")
}

func (f *adapterPinFixture) describe(t *testing.T, success bool) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	d := describer{stateDir: f.root, helper: f.build.helper, env: []string{"HOME=" + f.root}, resolve: f.cache.resolve, filter: fixtureFilter()}
	report, err := d.Describe(ctx, acpDescriptionID, &linkv1.DescribeHarness{Harness: "claude"})
	requireDescriptionIdentity(t, report, err)
	if success {
		if report.GetDescription().GetAdapterVersion() != pinFixtureVersion || !report.GetDescription().GetSignedIn() {
			t.Fatal("describe did not run the pinned local adapter and return its description")
		}
		return
	}
	if report.GetFailure() != linkv1.HarnessDescriptionFailure_HARNESS_DESCRIPTION_FAILURE_ADAPTER_MISSING {
		t.Error("describe did not report adapter missing for the rejected fixture")
	}
}

func (f *adapterPinFixture) cached(t *testing.T) adapterLaunch {
	t.Helper()
	launch, err := f.cache.resolve(t.Context(), false)
	if err != nil {
		t.Fatal("start could not resolve the verified cached adapter")
	}
	return launch
}

func (f *adapterPinFixture) requireMissing(t *testing.T) {
	t.Helper()
	launch, err := f.cache.resolve(t.Context(), false)
	if !errors.Is(err, errGuardAdapter) || launch.Program != "" {
		t.Error("start did not refuse the unusable cache as adapter missing")
	}
}

func (f *adapterPinFixture) requireUnusableStart(t *testing.T) {
	t.Helper()
	launch, err := f.cache.resolve(t.Context(), false)
	if err == nil {
		f.guard(t, launch, false)
	} else if !errors.Is(err, errGuardAdapter) || launch.Program != "" {
		t.Error("the damaged cache did not settle as adapter missing")
	}
}

func (f *adapterPinFixture) installForStart(t *testing.T) adapterLaunch {
	t.Helper()
	f.describe(t, true)
	f.requireMarker(t)
	if os.Remove(f.marker) != nil {
		t.Fatal("could not reset the execution marker before changing the cache")
	}
	return f.cached(t)
}

func (f *adapterPinFixture) companionPath(launch adapterLaunch) string {
	return filepath.Join(filepath.Dir(launch.Program), pinFixtureCompanion)
}

func (f *adapterPinFixture) requirePrivateLaunch(t *testing.T, launch adapterLaunch) {
	t.Helper()
	relative, err := filepath.Rel(f.cache.root, launch.Program)
	if err != nil || !filepath.IsLocal(relative) || !filepath.IsAbs(launch.Program) ||
		filepath.Base(launch.Program) != pinFixtureAdapter || launch.Version != pinFixtureVersion ||
		len(launch.Args) != 0 || launch.ClaudeOverride != "" {
		t.Fatal("the cache did not return the adjacent companion recipe under its private root")
	}
	if len(launch.Members) != 2 || launch.Members[launch.Program] != sha256.Sum256(f.adapter) ||
		launch.Members[f.companionPath(launch)] != sha256.Sum256(f.companion) {
		t.Fatal("the launch record did not carry both absolute member paths and digests")
	}
	for _, path := range []string{f.cache.root, filepath.Dir(launch.Program)} {
		var stat unix.Stat_t
		if unix.Lstat(path, &stat) != nil || stat.Mode&unix.S_IFMT != unix.S_IFDIR ||
			stat.Mode&0o077 != 0 || int(stat.Uid) != os.Geteuid() {
			t.Fatal("the cache directory leaked access outside its owner")
		}
	}
	for path := range launch.Members {
		var stat unix.Stat_t
		if unix.Lstat(path, &stat) != nil || stat.Mode&unix.S_IFMT != unix.S_IFREG ||
			stat.Mode&0o777 != 0o500 || int(stat.Uid) != os.Geteuid() {
			t.Fatal("a published executable was not an owner-controlled, read-only regular file")
		}
	}
}

func (f *adapterPinFixture) guard(t *testing.T, launch adapterLaunch, success bool) {
	t.Helper()
	f.launches++
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	dir := newClaimTestDirectory(t, filepath.Join(f.root, fmt.Sprintf("checkout-%d", f.launches)))
	journal := filepath.Join(f.root, "runner", fmt.Sprintf("probe-%d.json", f.launches))
	process, err := startGuard(ctx, guardSpec{
		Helper: f.build.helper, Launch: launch, Directory: dir, Env: []string{"HOME=" + f.root}, JournalPath: journal,
	})
	if process != nil {
		if !guardFixtureWait(ctx, func() bool {
			_, err := os.Stat(f.marker)
			return err == nil
		}) {
			t.Error("the running scripted adapter did not write its marker")
		}
		stopACPFixture(t, process)
	}
	if success {
		if err != nil || process == nil {
			t.Fatal("the guard did not start the verified cached adapter")
		}
		f.requireMarker(t)
		return
	}
	if _, statErr := os.Lstat(journal); statErr == nil && process == nil {
		cleanup, finish := context.WithTimeout(context.Background(), 8*time.Second)
		defer finish()
		if recoverGuard(cleanup, journal, nil) != nil {
			t.Error("the guard did not prove group exit after refusing the cache")
		}
	}
	if !errors.Is(err, errGuardAdapter) || process != nil {
		t.Error("the guard did not refuse the changed launch closure as adapter missing")
	}
	f.requireNoMarker(t)
}

func (f *adapterPinFixture) requireMarker(t *testing.T) {
	t.Helper()
	if _, err := os.Stat(f.marker); err != nil {
		t.Fatal("the verified adapter did not write its execution marker")
	}
}

func (f *adapterPinFixture) requireNoMarker(t *testing.T) {
	t.Helper()
	if _, err := os.Stat(f.marker); !errors.Is(err, os.ErrNotExist) {
		t.Error("the rejected adapter left an execution marker or its absence could not be verified")
	}
}

func (f *adapterPinFixture) requireNoPublishedMembers(t *testing.T) {
	t.Helper()
	err := filepath.WalkDir(f.cache.root, func(path string, entry os.DirEntry, err error) error {
		if path == f.cache.root && errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if !entry.IsDir() && (entry.Name() == pinFixtureAdapter || entry.Name() == pinFixtureCompanion) {
			t.Error("a rejected archive left an adapter cache member on disk")
		}
		return nil
	})
	if err != nil {
		t.Error("the rejected cache could not be inspected")
	}
}

func changedFixtureBytes(data []byte) []byte {
	changed := bytes.Clone(data)
	// Changing the final newline to a space keeps the shell fixture runnable at the same size.
	changed[len(changed)-1] = ' '
	return changed
}

func changeAdapterFixtureFile(t *testing.T, path string, data []byte) {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil || os.Chmod(path, 0o700) != nil ||
		os.WriteFile(path, changedFixtureBytes(data), 0o700) != nil || os.Chmod(path, info.Mode().Perm()) != nil {
		t.Fatal("could not change the bytes of the fixture launch member")
	}
}

func replaceAdapterFixtureEntry(t *testing.T, f *adapterPinFixture, launch adapterLaunch) {
	t.Helper()
	entry := filepath.Dir(launch.Program)
	info, err := os.Stat(entry)
	if err != nil {
		t.Fatal("could not inspect the verified cache entry")
	}
	// Keep the old identity alive so a new entry cannot reuse its inode. macOS
	// refuses to rename a directory that its owner cannot write.
	if os.Chmod(entry, 0o700) != nil || os.Rename(entry, entry+".held") != nil || os.Mkdir(entry, 0o700) != nil ||
		os.WriteFile(launch.Program, f.adapter, 0o500) != nil ||
		os.WriteFile(f.companionPath(launch), f.companion, 0o500) != nil || os.Chmod(entry, info.Mode().Perm()) != nil {
		t.Fatal("could not replace the cache entry with the same verified bytes")
	}
}

func testAdapterPinTargets(t *testing.T) {
	t.Parallel()
	for _, want := range []struct {
		platform adapterPlatform
		suffix   string
		archive  string
		adapter  string
		claude   string
		aSize    int64
		cSize    int64
	}{
		{adapterPlatform{OS: "darwin", Arch: "arm64"}, "darwin-arm64.zip",
			"0a17566de066e66845f328516ac9aa0bb9831c9abc3232efdf8762359d4ef294",
			"749646540a2e459b093ad2d83d9bad4d540eae75f7452ac4e97488f7536a280d",
			"6242fc4c883d615fa49ad051efe64b5879bc8d580252cf5e85ebb6860ee64853", 143_343_954, 339_611_984},
		{adapterPlatform{OS: "darwin", Arch: "amd64"}, "darwin-x64.zip",
			"f6fe77f61ccb7c2e723fcd554c1c244cdce3332d2817c32ccbc7a6eb61d52021",
			"347f415e02afa78c4227c6e18ef764cc12a5ad2df0d1137a0f3e87af41b2f54f",
			"fe99e8b15d56c7411accf28e98ad0d72975520690b4f609ff44e0438d7347ec9", 154_534_416, 318_132_368},
		{adapterPlatform{OS: "linux", Arch: "arm64", GNU: true}, "linux-arm64.tar.gz",
			"aabd21e155e23adcc9ee79eb832ea5da3f7a5abf163638472b762c7c2a47cf64",
			"07c913aae636108ef2e402b358be43e89923403867bbfabda5ae5d5d71b64285",
			"9122e782be1afe2477fc686d38ef821670a92d5a9ae1b7a24835bf924b4d9947", 148_426_160, 350_545_480},
		// The GNU C Library wins when the host can use both loaders.
		{adapterPlatform{OS: "linux", Arch: "amd64", GNU: true, Musl: true}, "linux-x64.tar.gz",
			"ab2a823c1f5d6c724b2fdea075ee8c7998f4a0507357d574c94f01cd71d36979",
			"f3bf3361fda9202a42e05ada4134de00297ed654821ca91ec973273a1556472e",
			"74c5538dddbdbacc701f55ada9b49f5b28790929678fcefe7e2e0c0331e48eb2", 164_964_880, 326_361_776},
		{adapterPlatform{OS: "linux", Arch: "arm64", Musl: true}, "linux-arm64-musl.tar.gz",
			"f608095ad8607143fdddb5b4ddb9153c0bebe5f8a3fa1f46e50aa973fe7000bf",
			"35add35580ba9ba24ac431875d8d49a5e7114c15ace0db8f5d11e85a26b03887",
			"5e2998af7aca24fd14b62700389a056dcced847ebafc610a09e73c5002436b1c", 137_489_936, 341_865_496},
		{adapterPlatform{OS: "linux", Arch: "amd64", Musl: true}, "linux-x64-musl.tar.gz",
			"1dcbdc0f06caa7123a9ce8fc17dbed25965ce3e2b8ca01cc40af0ded644d0fd8",
			"8d043acb57a0983116e50a23b8209df9aa18516a39e569235f97d2dce77531dc",
			"9379e8d2af9f9c0f5ee053d18facf0b6eac6b230fbf2333a519a030e4aff2b18", 151_027_280, 317_002_960},
	} {
		t.Run(want.suffix, func(t *testing.T) {
			t.Parallel()
			pin, ok := adapterPinForPlatform(want.platform)
			if !ok || pin.Asset != pinFixtureAdapter+"-"+want.suffix || pin.Version != pinFixtureVersion ||
				pin.AdapterSize != want.aSize || pin.CompanionSize != want.cSize {
				t.Fatal("the target did not select the pinned release asset and member sizes")
			}
			if fmt.Sprintf("%x", pin.ArchiveSHA256) != want.archive ||
				fmt.Sprintf("%x", pin.AdapterSHA256) != want.adapter || fmt.Sprintf("%x", pin.CompanionSHA256) != want.claude {
				t.Fatal("the target did not select the three pinned digests")
			}
		})
	}
	for _, platform := range []adapterPlatform{
		{OS: "linux", Arch: "amd64"},
		{OS: "linux", Arch: "riscv64", GNU: true},
		{OS: "windows", Arch: "amd64"},
	} {
		pin, ok := adapterPinForPlatform(platform)
		if ok {
			t.Fatal("an unsupported target selected a release asset")
		}
		fetches := 0
		cache := adapterCache{
			root: filepath.Join(claimTestRoot(t), "cache"), pin: pin,
			openArchive: func(context.Context, string) (io.ReadCloser, error) {
				fetches++
				return nil, errors.New("the unsupported fixture has no archive")
			},
		}
		for _, install := range []bool{false, true} {
			launch, err := cache.resolve(t.Context(), install)
			if !errors.Is(err, errGuardAdapter) || launch.Program != "" {
				t.Error("an unsupported target did not fail as adapter missing")
			}
		}
		if fetches != 0 {
			t.Error("an unsupported target tried to fetch an archive")
		}
	}
}

func testAdapterTransferBudget(t *testing.T) {
	t.Parallel()
	t.Run("bytes", func(t *testing.T) {
		t.Parallel()
		const limit = 256 << 20
		stream := &adapterFixtureTransfer{remaining: limit + (1 << 20)}
		cache := adapterCache{
			root: filepath.Join(claimTestRoot(t), "cache"), pin: adapterTransferFixturePin(t),
			openArchive: func(context.Context, string) (io.ReadCloser, error) {
				return io.NopCloser(stream), nil
			},
		}
		launch, err := cache.resolve(t.Context(), true)
		if !errors.Is(err, errGuardAdapter) || launch.Program != "" {
			t.Error("the oversize fixture transfer did not fail as adapter missing")
		}
		if stream.read == 0 || stream.read > limit+1 {
			t.Error("the installer did not exercise and bound the 256 mebibyte transfer")
		}
	})
	t.Run("time", func(t *testing.T) {
		t.Parallel()
		root := filepath.Join(claimTestRoot(t), "cache")
		pin := adapterTransferFixturePin(t)
		synctest.Test(t, func(t *testing.T) {
			start := time.Now()
			parent, cancel := context.WithTimeout(t.Context(), 6*time.Minute)
			defer cancel()
			fetches := 0
			cache := adapterCache{
				root: root, pin: pin,
				openArchive: func(ctx context.Context, _ string) (io.ReadCloser, error) {
					fetches++
					<-ctx.Done()
					return nil, ctx.Err()
				},
			}
			launch, err := cache.resolve(parent, true)
			if !errors.Is(err, errGuardAdapter) || launch.Program != "" {
				t.Error("the expired fixture transfer did not fail as adapter missing")
			}
			if fetches != 1 || time.Since(start) != 5*time.Minute {
				t.Error("the installer did not cancel the one local transfer at five minutes")
			}
		})
	})
}

func adapterTransferFixturePin(t *testing.T) adapterPin {
	t.Helper()
	member := []byte("local member")
	asset := pinFixtureAdapter + "-linux-x64.tar.gz"
	archive := makeAdapterFixtureArchive(t, asset, []adapterFixtureMember{
		{name: pinFixtureAdapter, data: member}, {name: pinFixtureCompanion, data: member},
	})
	return adapterPin{
		Asset: asset, Version: pinFixtureVersion, ArchiveSHA256: sha256.Sum256(archive),
		AdapterSHA256: sha256.Sum256(member), CompanionSHA256: sha256.Sum256(member),
		AdapterSize: int64(len(member)), CompanionSize: int64(len(member)),
	}
}

type adapterFixtureTransfer struct {
	remaining, read int
}

func (r *adapterFixtureTransfer) Read(p []byte) (int, error) {
	if r.remaining == 0 {
		return 0, io.EOF
	}
	n := min(len(p), r.remaining)
	clear(p[:n])
	r.remaining -= n
	r.read += n
	return n, nil
}
