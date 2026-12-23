package agents

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"
)

// Issue 1852: Codex 0.172.0 runs every tool call through codex-code-mode-host, which it looks for
// beside its own program. Each pinned Codex carries that program as a companion of its part.
func TestCodexPinsCarryCodeModeHost(t *testing.T) {
	t.Parallel()
	for _, platform := range []adapterPlatform{
		{OS: "linux", Arch: "amd64", GNU: true}, {OS: "linux", Arch: "arm64", GNU: true}, {OS: "darwin", Arch: "arm64"},
	} {
		pins, ok := codexPinsForPlatform(platform)
		if !ok {
			t.Fatalf("no Codex pin for %s/%s", platform.OS, platform.Arch)
		}
		if len(pins.Codex.Companions) == 0 {
			t.Fatalf("the Codex pin for %s/%s has no companions", platform.OS, platform.Arch)
		}
		host := pins.Codex.Companions[0]
		if host.Stored != codexHostName || host.URL == "" || host.Asset == "" || host.Member == "" ||
			host.MemberSize <= 0 || host.ArchiveSHA256 == ([32]byte{}) || host.MemberSHA256 == ([32]byte{}) {
			t.Fatalf("the Codex pin for %s/%s has no complete code-mode host", platform.OS, platform.Arch)
		}
	}
}

func TestCodexHostInstalledBesideCodex(t *testing.T) {
	t.Parallel()
	root := claimTestRoot(t)
	t.Cleanup(func() {
		_ = filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
			if err == nil && entry.IsDir() {
				return os.Chmod(path, 0o700)
			}
			return nil
		})
	})
	contents := map[string][]byte{"node": []byte("#!/bin/sh\n"), "script": []byte("export {};\n"),
		"codex": []byte("#!/bin/sh\n"), "host": []byte("#!/bin/sh\nexit 0\n"), "bwrap": []byte("#!/bin/sh\nexit 1\n"),
		"rg": []byte("#!/bin/sh\nexit 2\n")}
	archives := map[string][]byte{}
	part := func(asset, member, stored, key string) adapterPart {
		archives[asset] = makeAdapterFixtureArchive(t, asset, []adapterFixtureMember{{name: member, data: contents[key]}})
		return adapterPart{
			URL: "https://example.invalid/" + asset, Asset: asset, Version: key + "-1",
			ArchiveSHA256: sha256.Sum256(archives[asset]), Member: member, Stored: stored,
			MemberSHA256: sha256.Sum256(contents[key]), MemberSize: int64(len(contents[key])),
		}
	}
	host := part("host.tar.gz", "codex-code-mode-host-target", codexHostName, "host")
	bwrap := part("bwrap.tar.gz", "bwrap-target", codexBwrapName, "bwrap")
	pins := codexPins{
		Script:  part("codex-acp.tgz", "package/dist/index.js", codexScriptName, "script"),
		Node:    part("node.tar.gz", "node-v1/bin/node", codexNodeName, "node"),
		Codex:   part("codex.tar.gz", "codex-target", codexBinaryName, "codex"),
		Ripgrep: part("ripgrep.tar.gz", "ripgrep-target/rg", codexRipgrepName, "rg"),
	}
	pins.Codex.Companions = []adapterPart{host, bwrap}
	hooks := adapterCacheHooks{openArchive: func(_ context.Context, asset string) (io.ReadCloser, error) {
		data, ok := archives[asset]
		if !ok {
			return nil, errors.New("unknown fixture asset")
		}
		return io.NopCloser(bytes.NewReader(data)), nil
	}}
	resolve := newCodexPartsResolver(filepath.Join(root, "adapter", "codex"), pins, true, hooks)
	launch, err := resolve(t.Context(), true)
	if err != nil {
		t.Fatal("the description did not install Codex with its code-mode host")
	}
	beside := filepath.Join(filepath.Dir(launch.CodexOverride), codexHostName)
	besideBwrap := filepath.Join(filepath.Dir(launch.CodexOverride), codexBwrapName)
	if launch.Members[beside] != sha256.Sum256(contents["host"]) || launch.Members[besideBwrap] != sha256.Sum256(contents["bwrap"]) ||
		len(launch.Members) != 6 || !validGuardLaunch(launch) {
		t.Fatal("the code-mode host and bubblewrap are not verified members beside the pinned Codex")
	}
	if data, err := os.ReadFile(beside); err != nil || !bytes.Equal(data, contents["host"]) {
		t.Fatal("the code-mode host was not stored beside the pinned Codex")
	}
	if again, err := resolve(t.Context(), false); err != nil || again.Members[beside] != launch.Members[beside] {
		t.Fatal("a start did not resolve the installed code-mode host")
	}
}

// Issue 1854: Codex's Linux sandbox needs bubblewrap. Codex uses a bwrap from the search path, and
// otherwise the one beside its own program, so the Codex entry on Linux holds the bwrap of the
// Codex release. macOS uses Seatbelt and gets none.
func TestCodexEntryCarriesBubblewrapOnLinux(t *testing.T) {
	t.Parallel()
	want := map[string]string{
		"amd64": "512b7d47b27de10e13e86525a03d43c1a85422021b013bb15dc6384ae51f6425",
		"arm64": "f5065eb8b9ddd9c89cac0ce79ed1aafab5841c7d9c3e73674c94724d6bf8f7c0",
	}
	for _, platform := range []adapterPlatform{
		{OS: "linux", Arch: "amd64", GNU: true}, {OS: "linux", Arch: "arm64", GNU: true}, {OS: "darwin", Arch: "arm64"},
	} {
		pins, ok := codexPinsForPlatform(platform)
		if !ok {
			t.Fatalf("no Codex pin for %s/%s", platform.OS, platform.Arch)
		}
		var found []string
		for _, member := range (&adapterCache{part: &pins.Codex}).members() {
			if member.storedName() == "bwrap" {
				found = append(found, fmt.Sprintf("%x", member.digest))
			}
		}
		switch {
		case platform.OS == "darwin" && len(found) != 0:
			t.Fatal("the Codex entry for macOS holds a bubblewrap")
		case platform.OS == "linux" && (len(found) != 1 || found[0] != want[platform.Arch]):
			t.Fatalf("the Codex entry for linux/%s does not hold the pinned bubblewrap", platform.Arch)
		}
	}
}

// Issue 1856: a Codex agent expects rg, which Codex's own package ships. The runner pins the same
// ripgrep archives as Codex 0.172.0 (scripts/codex_package/rg), in an entry that holds only rg.
func TestCodexPinsCarryRipgrep(t *testing.T) {
	t.Parallel()
	want := map[string]string{
		"linux/amd64":  "33e15bcf1624b25cdd2a55813a47a2f95dbe126268203e76aa6a585d1e7b149c",
		"linux/arm64":  "a740b91c82eaf9914cfedd353572f2791cbe0162c84101ee0951058f4dcbc90d",
		"darwin/arm64": "3750b2e93f37e0c692657da574d7019a101c0084da05a790c83fd335bad973e4",
	}
	for _, platform := range []adapterPlatform{
		{OS: "linux", Arch: "amd64", GNU: true}, {OS: "linux", Arch: "arm64", GNU: true}, {OS: "darwin", Arch: "arm64"},
	} {
		pins, ok := codexPinsForPlatform(platform)
		if !ok {
			t.Fatalf("no Codex pin for %s/%s", platform.OS, platform.Arch)
		}
		rg := pins.Ripgrep
		if rg.Stored != codexRipgrepName || len(rg.Companions) != 0 || rg.MemberSize <= 0 || rg.MemberSHA256 == ([32]byte{}) ||
			fmt.Sprintf("%x", rg.ArchiveSHA256) != want[platform.OS+"/"+platform.Arch] || filepath.Base(rg.Member) != "rg" {
			t.Fatalf("the Codex pins for %s/%s carry no ripgrep of Codex's own package", platform.OS, platform.Arch)
		}
	}
}
