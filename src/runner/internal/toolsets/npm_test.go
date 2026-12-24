package toolsets

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha512"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestRegistryExecutableComesFromVerifiedPackage(t *testing.T) {
	// Serial. A concurrent fork can keep the extracted pnpm executable open for writing during its probe.
	if runtime.GOOS == "windows" {
		t.Skip("The runner resolves tools inside the Linux worker on Windows.")
	}
	var bundle bytes.Buffer
	gz := gzip.NewWriter(&bundle)
	tarball := tar.NewWriter(gz)
	for path, contents := range map[string]string{
		"package/package.json": `{"bin":{"pnpm":"pnpm","pnpx":"pnpx"}}`,
		"package/pnpm":         "#!/bin/sh\necho 12.16.1\n",
		"package/pnpx":         "#!/bin/sh\nexit 0\n",
	} {
		if err := tarball.WriteHeader(&tar.Header{Name: path, Size: int64(len(contents)), Mode: 0o644}); err != nil {
			t.Fatal(err)
		}
		if _, err := tarball.Write([]byte(contents)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tarball.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	sum := sha512.Sum512(bundle.Bytes())
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/pnpm/12.16.1":
			address := "http://" + r.Host + "/pnpm-12.16.1.tgz"
			_, _ = fmt.Fprintf(w, `{"dist":{"tarball":%q,"integrity":%q}}`, address, "sha512-"+base64.StdEncoding.EncodeToString(sum[:]))
		case "/pnpm-12.16.1.tgz":
			_, _ = w.Write(bundle.Bytes())
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	engine := Engine{Root: t.TempDir(), client: server.Client(), redirect: func(address string) string {
		return strings.Replace(address, "https://registry.npmjs.org", server.URL, 1)
	}}
	err := engine.Install(t.Context(), "pnpm", "12.16.1", func(v string) bool { return v == "12.16.1" }, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(engine.Root, "pnpm", "12.16.1", "bin", "pnpx")); err != nil {
		t.Fatal(err)
	}
}
