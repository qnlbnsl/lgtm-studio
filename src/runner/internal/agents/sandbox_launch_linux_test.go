package agents

import (
	"bytes"
	"context"
	"crypto/sha256"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/sandbox"
)

// A missing system pasta is installed before the result is reported, then reused by launches.
func TestIsolationInstallsPinnedPasta(t *testing.T) {
	// Serial. Bubblewrap discovery reads the account's shared adapter cache.
	source := os.Getenv("LGTM_TEST_PASTA")
	if source == "" {
		var ok bool
		source, ok = sandbox.ChoosePasta("")
		if !ok {
			t.Skip("no real pasta; set LGTM_TEST_PASTA")
		}
	}
	data, err := os.ReadFile(source)
	if err != nil {
		t.Fatal(err)
	}
	program := testSandboxProgram(t)
	build := buildACPFixture(t)
	layout := newSandboxTestLayout(t)
	cache, _ := pastaFixture(t)
	part := *cache.part
	archive := makeAdapterFixtureArchive(t, part.Asset, []adapterFixtureMember{{name: part.Member, data: data}})
	part.ArchiveSHA256 = sha256.Sum256(archive)
	part.MemberSHA256 = sha256.Sum256(data)
	part.MemberSize = int64(len(data))
	cache.part = &part
	fetches := 0
	cache.openArchive = func(context.Context, string) (io.ReadCloser, error) {
		fetches++
		return io.NopCloser(bytes.NewReader(archive)), nil
	}
	iso := NewIsolation(t.Context(), IsolationOptions{StateFolder: layout.state, Home: layout.home, ClientProgram: build.helper,
		SearchPath: "/usr/bin:/bin", Bubblewrap: program, Pasta: filepath.Join(layout.root, "missing-pasta")})
	iso.pasta = cache
	result := iso.Probe(t.Context())
	if result.State != sandbox.StateWorks || result.PrivateNetwork != sandbox.StateWorks || result.Pasta == "" || fetches != 1 {
		t.Fatalf("first probe: %+v, fetches=%d", result, fetches)
	}
	if got := iso.Probe(t.Context()); got.Pasta != result.Pasta || fetches != 1 {
		t.Fatalf("cache not reused: %+v, fetches=%d", got, fetches)
	}
	checkout := filepath.Join(layout.home, "checkout")
	if err := os.MkdirAll(checkout, 0o700); err != nil {
		t.Fatal(err)
	}
	base := adapterLaunch{Program: "/usr/bin/true", Members: map[string][32]byte{}}
	launch, err := iso.otherLaunch(base, "pinned-pasta-launch", checkout)
	if err != nil {
		t.Fatal(err)
	}
	if !validSandboxLaunch(launch) || launch.Sandbox.Pasta != result.Pasta || launch.Members[result.Pasta] != part.MemberSHA256 {
		t.Fatalf("launch lost its verified pasta: %+v", launch.Sandbox)
	}
	dir, err := os.Open(checkout)
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	cmd, plan, err := sandboxCommand(launch, []string{"PATH=/usr/bin:/bin", "HOME=" + layout.home}, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer plan.Close()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	plan.Close()
	if err := cmd.Wait(); err != nil {
		t.Fatal(err)
	}
	delete(launch.Members, result.Pasta)
	if validSandboxLaunch(launch) {
		t.Fatal("guard accepted a pin without its launch digest")
	}
	// Replace the file, as an update might, even if a just-ended namespace still holds its inode.
	folder := filepath.Dir(result.Pasta)
	if err := os.Chmod(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	replacement := filepath.Join(folder, "changed-pasta")
	if err := os.WriteFile(replacement, []byte("#!/bin/sh\nexit 0\n"), 0o500); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(replacement, result.Pasta); err != nil {
		t.Fatal(err)
	}
	if _, plan, err := sandboxCommand(launch, []string{"PATH=/usr/bin:/bin"}, dir); err == nil {
		plan.Close()
		t.Fatal("launch accepted a changed pasta")
	}
}
