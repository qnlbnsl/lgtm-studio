package runner

import (
	"bytes"
	"context"
	"crypto/sha256"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

func TestCursorInstallUsesVerifiedArchive(t *testing.T) {
	t.Parallel()
	const asset = "agent-cli-package.tar.gz"
	program, module := []byte("stand-in launcher"), []byte("stand-in runtime")
	archive := makeAdapterFixtureArchive(t, asset, []adapterFixtureMember{
		{name: "dist-package/cursor-agent", data: program},
		{name: "dist-package/node_modules/example/index.js", data: module},
	})
	pin := adapterPart{
		Asset: asset, Version: cursorRelease, Nested: true, ArchiveSHA256: sha256.Sum256(archive),
		Member: "dist-package/cursor-agent", Stored: "cursor-agent", MemberSHA256: sha256.Sum256(program), MemberSize: int64(len(program)),
		Extras: []adapterPartMember{{Member: "dist-package/node_modules/example/index.js", Stored: "node_modules/example/index.js",
			SHA256: sha256.Sum256(module), Size: int64(len(module))}},
	}
	for _, scenario := range []string{"install", "archive_checksum", "member_checksum", "unsupported"} {
		t.Run(scenario, func(t *testing.T) {
			t.Parallel()
			root := filepath.Join(t.TempDir(), "adapter", "cursor")
			t.Cleanup(func() { _ = removeAdapterTree(filepath.Dir(root)) })
			part := pin
			if scenario == "archive_checksum" {
				part.ArchiveSHA256[0] ^= 1
			}
			if scenario == "member_checksum" {
				part.MemberSHA256[0] ^= 1
			}
			fetches := 0
			resolve := newCursorPartsResolver(root, part, scenario != "unsupported", adapterCacheHooks{
				openArchive: func(_ context.Context, got string) (io.ReadCloser, error) {
					if got != asset {
						t.Fatalf("Fetching %q, want %q.", got, asset)
					}
					fetches++
					return io.NopCloser(bytes.NewReader(archive)), nil
				},
			})
			if _, err := resolve(t.Context(), false); err == nil || fetches != 0 {
				t.Fatal("A start fetched or accepted an absent Cursor install.")
			}
			var output bytes.Buffer
			ctx := WithInstallOutput(t.Context(), func(piece []byte) { output.Write(piece) })
			d := describer{harness: cursorHarness, resolve: resolve}
			d.installing(ctx, &linkv1.DescribeHarness{Harness: cursorHarness, Install: true})
			launch, err := d.resolve(ctx, true)
			if scenario != "install" {
				if err == nil || strings.Contains(output.String(), "Installed.\n") {
					t.Fatal("An unsupported target or a changed checksum was installed.")
				}
				if _, err := resolve(ctx, false); err == nil {
					t.Fatal("A failed install published a launch.")
				}
				if scenario == "unsupported" && fetches != 0 {
					t.Fatal("An unsupported target fetched an archive.")
				}
				return
			}
			if err != nil || fetches != 1 || launch.Harness != cursorHarness || launch.Version != cursorRelease ||
				!slices.Equal(launch.Args, []string{"acp", "--disable-project-configs"}) || len(launch.Members) != 2 {
				t.Fatalf("The Cursor install did not produce its verified launch: %v.", err)
			}
			if !strings.Contains(output.String(), "Installing the pinned parts.\nInstalled.\n") {
				t.Fatal("The install did not report its result.")
			}
			if again, err := resolve(ctx, false); err != nil || again.Program != launch.Program || fetches != 1 {
				t.Fatal("A start did not reuse the installed Cursor without fetching.")
			}
			modulePath := filepath.Join(filepath.Dir(launch.Program), "node_modules", "example", "index.js")
			if launch.Members[modulePath] != sha256.Sum256(module) {
				t.Fatal("The launch does not verify the nested runtime.")
			}
			if err := os.Chmod(modulePath, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(modulePath, bytes.Repeat([]byte("x"), len(module)), 0o700); err != nil {
				t.Fatal(err)
			}
			if _, err := resolve(ctx, false); err == nil || fetches != 1 {
				t.Fatal("A start accepted or downloaded a changed runtime.")
			}
		})
	}
}
