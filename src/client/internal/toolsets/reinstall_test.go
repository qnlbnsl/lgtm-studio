package toolsets

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
)

func TestInstallRepairsBrokenCachedVersion(t *testing.T) {
	// Serial. A concurrent fork can keep the newly installed executable open for writing during its probe.
	if runtime.GOOS == "windows" || runtime.GOOS == "darwin" && runtime.GOARCH != "arm64" {
		t.Skip("Automatic installation is unavailable on this platform.")
	}
	for _, broken := range []string{"missing", "failed probe", "wrong version"} {
		t.Run(broken, func(t *testing.T) {
			script := []byte("#!/bin/sh\necho v26.14.2\n")
			bundle := new(strings.Builder)
			gz := gzip.NewWriter(bundle)
			a := tar.NewWriter(gz)
			if err := a.WriteHeader(&tar.Header{Name: "node/bin/node", Size: int64(len(script)), Mode: 0o755}); err != nil {
				t.Fatal(err)
			}
			if _, err := a.Write(script); err != nil {
				t.Fatal(err)
			}
			for _, close := range []func() error{a.Close, gz.Close} {
				if err := close(); err != nil {
					t.Fatal(err)
				}
			}
			var downloads atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch {
				case strings.HasSuffix(r.URL.Path, "SHASUMS256.txt"):
					fmt.Fprintf(w, "%x\n", sha256.Sum256([]byte(bundle.String())))
				case strings.HasSuffix(r.URL.Path, ".tar.gz"):
					downloads.Add(1)
					fmt.Fprint(w, bundle.String())
				default:
					http.NotFound(w, r)
				}
			}))
			defer server.Close()
			root := t.TempDir()
			final := filepath.Join(root, "node", "26.14.2")
			bin := filepath.Join(final, "bin")
			if err := os.MkdirAll(bin, 0o700); err != nil {
				t.Fatal(err)
			}
			if broken != "missing" {
				content := "#!/bin/sh\nexit 1\n"
				if broken == "wrong version" {
					content = "#!/bin/sh\necho v26.13.0\n"
				}
				if err := os.WriteFile(filepath.Join(bin, "node"), []byte(content), 0o700); err != nil {
					t.Fatal(err)
				}
			}
			e := Engine{Root: root, client: server.Client(), redirect: func(s string) string {
				return strings.Replace(s, "https://nodejs.org", server.URL, 1)
			}}
			for range 2 {
				if err := e.Install(t.Context(), "node", "26.14.2", func(v string) bool { return v == "26.14.2" }, nil); err != nil {
					t.Fatal(err)
				}
			}
			if got := downloads.Load(); got != 1 {
				t.Fatalf("downloaded %d archives, want one replacement", got)
			}
			if got := Probe(t.Context(), "node", filepath.Join(bin, "node"), t.TempDir(), nil); got != "26.14.2" {
				t.Fatalf("cached version reports %q", got)
			}
		})
	}
}

func TestInstallCancellationLeavesNoPublishedVersion(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" || runtime.GOOS == "darwin" && runtime.GOARCH != "arm64" {
		t.Skip("Automatic installation is unavailable on this platform.")
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "SHASUMS256.txt") {
			fmt.Fprint(w, strings.Repeat("a", 64))
			return
		}
		w.(http.Flusher).Flush()
		cancel()
		<-r.Context().Done()
	}))
	defer server.Close()
	root := t.TempDir()
	e := Engine{Root: root, client: server.Client(), redirect: func(s string) string {
		return strings.Replace(s, "https://nodejs.org", server.URL, 1)
	}}
	if err := e.Install(ctx, "node", "26.14.2", func(v string) bool { return v == "26.14.2" }, nil); err == nil {
		t.Fatal("interrupted installation reported success")
	}
	entries, err := os.ReadDir(filepath.Join(root, "node"))
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if entry.IsDir() {
			t.Errorf("installation left folder %q after cancellation", entry.Name())
		}
	}
	if _, err := os.Stat(filepath.Join(root, "node", "26.14.2")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("interrupted version is visible: %v", err)
	}
}
