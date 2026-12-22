package runner

import (
	"bytes"
	"context"
	"crypto/sha256"
	"io"
	"os"
	"path/filepath"
	"testing"
)

func pastaFixture(t *testing.T) (*adapterCache, []byte) {
	t.Helper()
	data := []byte("#!/bin/sh\nexit 0\n")
	archive := makeAdapterFixtureArchive(t, "pasta.tar.gz", []adapterFixtureMember{
		{name: "package/usr/local/bin/passt", data: data},
		{name: "package/usr/local/bin/unrelated", data: []byte("not installed")},
	})
	part := adapterPart{Asset: "pasta.tar.gz", Version: "fixture", ArchiveSHA256: sha256.Sum256(archive),
		Member: "package/usr/local/bin/passt", Stored: "pasta", MemberSHA256: sha256.Sum256(data), MemberSize: int64(len(data))}
	root := filepath.Join(t.TempDir(), "adapter")
	t.Cleanup(func() { _ = removeAdapterTree(root) })
	cache := newPastaCache(root, part)
	cache.openArchive = func(context.Context, string) (io.ReadCloser, error) {
		return io.NopCloser(bytes.NewReader(archive)), nil
	}
	return cache, archive
}

func TestPastaInstallUsesVerifiedArchive(t *testing.T) {
	t.Parallel()
	for _, scenario := range []string{"install", "archive checksum", "member checksum"} {
		t.Run(scenario, func(t *testing.T) {
			t.Parallel()
			cache, _ := pastaFixture(t)
			if scenario == "archive checksum" {
				cache.part.ArchiveSHA256[0] ^= 1
			}
			if scenario == "member checksum" {
				cache.part.MemberSHA256[0] ^= 1
			}
			if _, err := cache.resolve(t.Context(), false); err == nil {
				t.Fatal("an absent cache resolved")
			}
			launch, err := cache.resolve(t.Context(), true)
			if scenario != "install" {
				if err == nil {
					t.Fatal("a checksum mismatch was installed")
				}
				if _, err := cache.resolve(t.Context(), false); err == nil {
					t.Fatal("a failed install published an entry")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if filepath.Base(launch.Program) != "pasta" || len(launch.Members) != 1 {
				t.Fatalf("unexpected installed members: %+v", launch)
			}
			info, err := os.Stat(launch.Program)
			if err != nil || info.Mode().Perm() != 0o500 {
				t.Fatalf("installed mode: %v, %v", info, err)
			}
			entries, err := os.ReadDir(filepath.Dir(launch.Program))
			if err != nil || len(entries) != 1 {
				t.Fatalf("installed unrelated files: %v, %v", entries, err)
			}
			cache.openArchive = func(context.Context, string) (io.ReadCloser, error) { t.Fatal("reused cache fetched"); return nil, nil }
			if _, err := cache.resolve(t.Context(), true); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestPastaPinsCoverStaticLinuxTargets(t *testing.T) {
	t.Parallel()
	for _, arch := range []string{"amd64", "arm64"} {
		// Static programs work even when neither native dynamic loader is present.
		part, ok := pastaPinForPlatform(adapterPlatform{OS: "linux", Arch: arch})
		if !ok || !validPartMembers(&part) || part.ArchiveSHA256 == ([32]byte{}) || part.MemberSHA256 == ([32]byte{}) || part.MemberSize <= 0 {
			t.Fatalf("missing or incomplete pin for %s", arch)
		}
	}
	for _, target := range []adapterPlatform{{OS: "darwin", Arch: "arm64"}, {OS: "linux", Arch: "386"}} {
		if _, ok := pastaPinForPlatform(target); ok {
			t.Fatalf("unexpected pin for %+v", target)
		}
	}
}
