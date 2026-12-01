package runner

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
)

// Issue 1852: Codex 0.172.0 runs every tool call through codex-code-mode-host, which it looks for
// beside its own program. Each pinned Codex carries that program as a companion of its part.
func TestCodexPinsCarryCodeModeHost(t *testing.T) {
	for _, platform := range []adapterPlatform{
		{OS: "linux", Arch: "amd64", GNU: true}, {OS: "linux", Arch: "arm64", GNU: true}, {OS: "darwin", Arch: "arm64"},
	} {
		pins, ok := codexPinsForPlatform(platform)
		if !ok {
			t.Fatalf("no Codex pin for %s/%s", platform.OS, platform.Arch)
		}
		host := pins.Codex.Companion
		if host == nil || host.Stored != codexHostName || host.URL == "" || host.Asset == "" || host.Member == "" ||
			host.MemberSize <= 0 || host.ArchiveSHA256 == ([32]byte{}) || host.MemberSHA256 == ([32]byte{}) {
			t.Fatalf("the Codex pin for %s/%s has no complete code-mode host", platform.OS, platform.Arch)
		}
	}
}

func TestCodexHostInstalledBesideCodex(t *testing.T) {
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
		"codex": []byte("#!/bin/sh\n"), "host": []byte("#!/bin/sh\nexit 0\n")}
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
	pins := codexPins{
		Script: part("codex-acp.tgz", "package/dist/index.js", codexScriptName, "script"),
		Node:   part("node.tar.gz", "node-v1/bin/node", codexNodeName, "node"),
		Codex:  part("codex.tar.gz", "codex-target", codexBinaryName, "codex"),
	}
	pins.Codex.Companion = &host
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
	if launch.Members[beside] != sha256.Sum256(contents["host"]) || len(launch.Members) != 4 || !validGuardLaunch(launch) {
		t.Fatal("the code-mode host is not a verified member beside the pinned Codex")
	}
	if data, err := os.ReadFile(beside); err != nil || !bytes.Equal(data, contents["host"]) {
		t.Fatal("the code-mode host was not stored beside the pinned Codex")
	}
	if again, err := resolve(t.Context(), false); err != nil || again.Members[beside] != launch.Members[beside] {
		t.Fatal("a start did not resolve the installed code-mode host")
	}
}
