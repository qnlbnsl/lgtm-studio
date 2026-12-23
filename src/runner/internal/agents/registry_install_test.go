package agents

import (
	"archive/tar"
	"compress/gzip"
	"os"
	"path/filepath"
	"testing"
)

func TestRegistryArchiveLinksStayInsideDistribution(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, target string
		valid        bool
	}{
		{"bundled companion", "../lib/agent", true},
		{"outside the distribution", "../../unrelated", false},
		{"missing member", "../lib/missing", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			archive, err := os.CreateTemp(t.TempDir(), "agent-*.tgz")
			if err != nil {
				t.Fatal(err)
			}
			defer archive.Close()
			gz := gzip.NewWriter(archive)
			tw := tar.NewWriter(gz)
			if err := tw.WriteHeader(&tar.Header{Name: "bin/agent", Typeflag: tar.TypeSymlink, Linkname: tc.target}); err != nil {
				t.Fatal(err)
			}
			if err := tw.WriteHeader(&tar.Header{Name: "lib/agent", Typeflag: tar.TypeReg, Mode: 0700, Size: 2}); err != nil {
				t.Fatal(err)
			}
			if _, err := tw.Write([]byte("ok")); err != nil {
				t.Fatal(err)
			}
			if err := tw.Close(); err != nil {
				t.Fatal(err)
			}
			if err := gz.Close(); err != nil {
				t.Fatal(err)
			}
			size, err := archive.Seek(0, 1)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := archive.Seek(0, 0); err != nil {
				t.Fatal(err)
			}
			dir := t.TempDir()
			err = extractRegistryBinary(dir, archive.Name(), "bin/agent", archive, size, nil)
			if (err == nil) != tc.valid {
				t.Fatalf("extract: %v", err)
			}
			if tc.valid {
				data, err := os.ReadFile(filepath.Join(dir, "bin/agent"))
				if err != nil || string(data) != "ok" {
					t.Fatalf("bundled command: %q, %v", data, err)
				}
			}
		})
	}
}
