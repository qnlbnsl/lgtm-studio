package toolsets

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

func TestInstallFromNodeIndex(t *testing.T) {
	// Serial. A concurrent fork can keep the extracted Node executable open for writing during its probe.
	if runtime.GOOS == "windows" {
		t.Skip("The runner resolves tools inside the Linux worker on Windows.")
	}
	var bundle bytes.Buffer
	gz := gzip.NewWriter(&bundle)
	tarball := tar.NewWriter(gz)
	script := "#!/bin/sh\necho v26.14.2\n"
	if err := tarball.WriteHeader(&tar.Header{Name: "node-release/bin/node", Size: int64(len(script)), Mode: 0o755}); err != nil {
		t.Fatal(err)
	}
	if _, err := tarball.Write([]byte(script)); err != nil {
		t.Fatal(err)
	}
	if err := tarball.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}

	for _, scenario := range []struct {
		name, digest, wantError string
		limit                   int64
		jobs                    int
	}{
		{name: "concurrent installs and newest matching release", jobs: 2},
		{name: "checksum mismatch", jobs: 1, digest: strings.Repeat("0", 64), wantError: "checksum mismatch"},
		{name: "download too large", jobs: 1, limit: 64, wantError: "size limit"},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			var downloads atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch {
				case r.URL.Path == "/dist/index.json":
					_, _ = fmt.Fprint(w, `[{"version":"v26.2.0"},{"version":"v27.0.0"},{"version":"v26.14.2"},{"version":"v26.13.0"}]`)
				case strings.HasSuffix(r.URL.Path, "/SHASUMS256.txt"):
					digest := scenario.digest
					if digest == "" {
						digest = fmt.Sprintf("%x", sha256.Sum256(bundle.Bytes()))
					}
					_, _ = fmt.Fprintf(w, "%s  node-v26.14.2-%s-%s.tar.gz\n", digest, runtime.GOOS, (platform{arch: runtime.GOARCH}).x64())
				case strings.HasPrefix(r.URL.Path, "/dist/v26.14.2/"):
					downloads.Add(1)
					w.(http.Flusher).Flush()
					_, _ = w.Write(bundle.Bytes())
				default:
					http.NotFound(w, r)
				}
			}))
			defer server.Close()
			root := t.TempDir()
			engine := Engine{Root: root, client: server.Client(), byteLimit: scenario.limit}
			engine.redirect = func(address string) string {
				return strings.Replace(address, "https://nodejs.org", server.URL, 1)
			}
			var jobs sync.WaitGroup
			for range scenario.jobs {
				jobs.Go(func() {
					err := engine.Install(t.Context(), "node", "", func(v string) bool {
						return CompareVersions(v, "26.13.0") >= 0 && CompareVersions(v, "27.0.0") < 0
					}, nil)
					if scenario.wantError == "" && err != nil ||
						scenario.wantError != "" && (err == nil || !strings.Contains(err.Error(), scenario.wantError)) {
						t.Errorf("install returned %v, wanted %q", err, scenario.wantError)
					}
				})
			}
			jobs.Wait()
			if got := downloads.Load(); got != 1 {
				t.Errorf("downloaded %d archives, wanted 1", got)
			}
			if scenario.wantError == "" {
				if _, err := os.Stat(filepath.Join(root, "node", "26.14.2", "bin", "node")); err != nil {
					t.Fatal(err)
				}
			} else {
				entries, err := os.ReadDir(filepath.Join(root, "node"))
				if err != nil {
					t.Fatal(err)
				}
				for _, entry := range entries {
					if entry.IsDir() {
						t.Errorf("failed install left a directory: %s", entry.Name())
					}
				}
			}
		})
	}
}
