package toolsets

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestArchiveRejectsResolvedLinkEscape(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("The installer runs in the Linux worker on Windows.")
	}
	for _, scenario := range []struct {
		name   string
		target string
	}{
		{"in-tree target", "target"},
		{"target outside extraction root", "../target"},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			t.Parallel()
			stage := t.TempDir()
			root, err := os.OpenRoot(stage)
			if err != nil {
				t.Fatal(err)
			}
			defer root.Close()
			a := archiveFixture(t, []tar.Header{
				{Name: "deep/near-root", Typeflag: tar.TypeSymlink, Linkname: ".."},
				{Name: "deep/near-root/link", Typeflag: tar.TypeSymlink, Linkname: scenario.target},
				{Name: "target", Typeflag: tar.TypeReg, Mode: 0o644},
			})
			i := installation{fetcher: &fetcher{ctx: t.Context()}, stage: stage}
			err = i.untar(a, root, false)
			if scenario.target == "target" && err != nil {
				t.Fatalf("in-tree forward link: %v", err)
			}
			if scenario.target != "target" && (err == nil || !strings.Contains(err.Error(), "escapes")) {
				t.Fatalf("resolved out-of-tree link was accepted: %v", err)
			}
		})
	}
}

func TestArchiveEntryLimit(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("The installer runs in the Linux worker on Windows.")
	}
	for _, kind := range []string{"tar", "zip", "delegated"} {
		t.Run(kind, func(t *testing.T) {
			t.Parallel()
			stage := t.TempDir()
			root, err := os.OpenRoot(stage)
			if err != nil {
				t.Fatal(err)
			}
			defer root.Close()
			i := installation{fetcher: &fetcher{ctx: t.Context()}, stage: stage, entryLimit: 2}
			switch kind {
			case "tar":
				a := archiveFixture(t, []tar.Header{
					{Name: "a/b", Typeflag: tar.TypeDir},
					{Name: "c", Typeflag: tar.TypeSymlink, Linkname: "a"},
				})
				err = i.untar(a, root, false)
			case "zip":
				a := filepath.Join(t.TempDir(), "bundle.zip")
				f, openErr := os.Create(a)
				if openErr != nil {
					t.Fatal(openErr)
				}
				z := zip.NewWriter(f)
				if _, err := z.Create("a/b/file"); err != nil {
					t.Fatal(err)
				}
				if err := z.Close(); err != nil {
					t.Fatal(err)
				}
				if err := f.Close(); err != nil {
					t.Fatal(err)
				}
				err = i.unzip(a, root, false)
			default:
				if err := root.MkdirAll("a/b", 0o700); err != nil {
					t.Fatal(err)
				}
				if err := root.Symlink("a", "c"); err != nil {
					t.Fatal(err)
				}
			}
			if kind == "delegated" {
				err = i.checkSize(0)
			}
			if err == nil || !strings.Contains(err.Error(), "entry limit") {
				t.Fatalf("%s extraction accepted more than two entries: %v", kind, err)
			}
		})
	}
}

func archiveFixture(t *testing.T, entries []tar.Header) string {
	t.Helper()
	name := filepath.Join(t.TempDir(), "bundle.tar.gz")
	f, err := os.Create(name)
	if err != nil {
		t.Fatal(err)
	}
	gz := gzip.NewWriter(f)
	archive := tar.NewWriter(gz)
	for _, entry := range entries {
		if err := archive.WriteHeader(&entry); err != nil {
			t.Fatal(err)
		}
	}
	for _, close := range []func() error{archive.Close, gz.Close, f.Close} {
		if err := close(); err != nil {
			t.Fatal(err)
		}
	}
	return name
}
