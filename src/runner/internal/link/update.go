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

	"github.com/qnlbnsl/lgtm-studio/src/contracts/runnerupdate"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/enroll"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/transport"
)

var errUpdateFailed = errors.New("could not install the runner release selected by the server")

type managedRunner struct {
	path, artifact string
	digest         []byte
	file           os.FileInfo
}

// updateOffer ends a handshake in which the server selected another runner. Its signature is verified.
type updateOffer struct {
	runner managedRunner
	digest []byte
}

func (*updateOffer) Error() string { return "the server selected another runner release" }

func currentManagedRunner() managedRunner {
	path := os.Getenv("LGTM_MANAGED_RUNNER")
	if path == "" || !filepath.IsAbs(path) {
		return managedRunner{}
	}
	exe, err := os.Executable()
	if err != nil || exe != path {
		return managedRunner{}
	}
	artifact := "lgtm-runner-" + runtime.GOOS + "-" + runtime.GOARCH
	if !runnerupdate.ValidArtifact(artifact) {
		return managedRunner{}
	}
	file, err := os.Open(path)
	if err != nil {
		return managedRunner{}
	}
	defer file.Close()
	info, err := file.Stat()
	if err == nil && runtime.GOOS == "linux" {
		running, statErr := os.Stat("/proc/self/exe")
		if statErr != nil || !os.SameFile(running, info) {
			return managedRunner{}
		}
	}
	if err != nil || !info.Mode().IsRegular() {
		return managedRunner{}
	}
	hash := sha256.New()
	if _, err = io.Copy(hash, file); err != nil {
		return managedRunner{}
	}
	return managedRunner{path: path, artifact: artifact, digest: hash.Sum(nil), file: info}
}

func (c managedRunner) install(ctx context.Context, server enroll.Server, desired []byte) error {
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

func (c managedRunner) replace(src io.Reader, desired []byte) error {
	const limit = 256 << 20
	stage, err := os.CreateTemp(filepath.Dir(c.path), ".lgtm-runner-update-*")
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
