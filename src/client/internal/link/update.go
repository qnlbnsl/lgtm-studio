package link

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/qnlbnsl/lgtm-studio/src/client/internal/enroll"
	"github.com/qnlbnsl/lgtm-studio/src/client/internal/transport"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/clientupdate"
)

var errClientUpdated = errors.New("server-authorized client update installed")
var errUpdateFailed = errors.New("could not install the client release selected by the server")

type managedClient struct {
	path, artifact string
	digest         []byte
	file           os.FileInfo
}

func currentManagedClient() managedClient {
	path := os.Getenv("LGTM_MANAGED_CLIENT")
	if path == "" || !filepath.IsAbs(path) {
		return managedClient{}
	}
	exe, err := os.Executable()
	if err != nil || exe != path {
		return managedClient{}
	}
	artifact := "lgtm-client-" + runtime.GOOS + "-" + runtime.GOARCH
	if !clientupdate.ValidArtifact(artifact) {
		return managedClient{}
	}
	file, err := os.Open(path)
	if err != nil {
		return managedClient{}
	}
	defer file.Close()
	info, err := file.Stat()
	if err == nil && runtime.GOOS == "linux" {
		running, statErr := os.Stat("/proc/self/exe")
		if statErr != nil || !os.SameFile(running, info) {
			return managedClient{}
		}
	}
	if err != nil || !info.Mode().IsRegular() {
		return managedClient{}
	}
	hash := sha256.New()
	if _, err = io.Copy(hash, file); err != nil {
		return managedClient{}
	}
	return managedClient{path: path, artifact: artifact, digest: hash.Sum(nil), file: info}
}

func (c managedClient) install(ctx context.Context, server enroll.Server, desired []byte) error {
	client, err := transport.NewHTTPClient(server.Address, server.CertificateKeySHA256)
	if err != nil {
		return errUpdateFailed
	}
	defer client.CloseIdleConnections()
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(server.Address, "/")+"/install/"+c.artifact, nil)
	if err != nil {
		return errUpdateFailed
	}
	res, err := client.Do(req)
	if err != nil {
		return errUpdateFailed
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return errUpdateFailed
	}
	return c.replace(res.Body, desired)
}

func (c managedClient) replace(src io.Reader, desired []byte) error {
	const limit = 256 << 20
	stage, err := os.CreateTemp(filepath.Dir(c.path), ".lgtm-client-update-*")
	if err != nil {
		return errUpdateFailed
	}
	defer os.Remove(stage.Name())
	defer stage.Close()
	hash := sha256.New()
	size, err := io.Copy(io.MultiWriter(stage, hash), io.LimitReader(src, limit+1))
	if err != nil || size == 0 || size > limit || !bytes.Equal(hash.Sum(nil), desired) {
		return errUpdateFailed
	}
	if stage.Chmod(c.file.Mode().Perm()) != nil || stage.Sync() != nil || stage.Close() != nil {
		return errUpdateFailed
	}
	info, err := os.Lstat(c.path)
	if err != nil || !os.SameFile(c.file, info) || info.ModTime() != c.file.ModTime() || info.Size() != c.file.Size() {
		return errUpdateFailed
	}
	if os.Rename(stage.Name(), c.path) != nil {
		return errUpdateFailed
	}
	return nil
}
