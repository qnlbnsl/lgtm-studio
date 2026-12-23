// Package runnerinstall hands out the client installer and the client programs that the server's
// image carries, so that a machine without a checkout of the repository can install the client
// (issue 1661). The files hold no secret, so they are served without a sign-in.
package runnerinstall

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/qnlbnsl/lgtm-studio/src/internal/platform"
)

// Prefix starts the path of every file that the server hands out.
const Prefix = "/install/"

// ScriptName is the installer's name on the server. The website's command fetches it.
const ScriptName = "lgtm-runner.sh"

// ScriptSource is the installer's file in the folder, a copy of deploy/install-runner.sh.
const ScriptSource = "install-runner.sh"

// Programs names the client program of each platform that the server hands out. The installer
// asks for lgtm-runner-<system>-<processor>.
var Programs = []string{"lgtm-runner-darwin-arm64", "lgtm-runner-linux-amd64", "lgtm-runner-linux-arm64"}

// ActRunners names the pinned Actions runner of each platform, which the image fetched with the pins of
// deploy/act.sha256. The installer asks for lgtm-act-<system>-<processor>.
var ActRunners = []string{"lgtm-act-darwin-arm64", "lgtm-act-linux-amd64", "lgtm-act-linux-arm64"}

// Templates names the service files that the installer fills in, as in a checkout's deploy folder.
var Templates = []string{"dev.lgtmstudio.runner.plist", "lgtm-runner.service"}

// marker is the one line of the installer that the server replaces with the checksums of the
// files it hands out. A copy in a checkout keeps it empty.
const marker = "served_sha256=''\n"

// served is one file that Load opened. Every request reads the same open file, so a later change
// of the folder cannot pair the checksum in the installer with other bytes.
type served struct {
	file    *os.File
	size    int64
	modTime time.Time
	sum     string
}

func (f served) content() *io.SectionReader { return io.NewSectionReader(f.file, 0, f.size) }

// Installer serves the installer and the files it downloads from one folder.
type Installer struct {
	script  []byte
	digest  string
	modTime time.Time
	files   map[string]served
}

var errLink = errors.New("a symbolic link")

// Load opens every file of the folder once, without following a link, and keeps them open for the
// server's life. A file that is a symbolic link is not served, and log records one line that names
// it, and the installer itself is then not served. A missing or unreadable file, or an installer
// without its marker line, stops the start.
func Load(folder string, log *slog.Logger) (*Installer, error) {
	incomplete := func(name string) error {
		return fmt.Errorf("LGTM_RUNNER_DOWNLOADS names a folder without a complete client installer: %s is missing or unreadable.", name)
	}
	skipped := false
	skip := func(name string) {
		skipped = true
		if log != nil {
			log.Warn("client_download_link", "message", "A file of LGTM_RUNNER_DOWNLOADS is a symbolic link and is not served.", "file", name)
		}
	}
	installer := &Installer{files: make(map[string]served)}
	opened := []*os.File{}
	failed := func(err error) (*Installer, error) {
		for _, file := range opened {
			_ = file.Close()
		}
		return nil, err
	}
	names := append(append(append([]string(nil), Programs...), ActRunners...), Templates...)
	for _, name := range names {
		file, err := openSnapshot(filepath.Join(folder, name))
		if errors.Is(err, errLink) {
			skip(name)
			continue
		}
		if err != nil {
			return failed(incomplete(name))
		}
		opened = append(opened, file.file)
		installer.files[name] = file
	}
	source, err := openSnapshot(filepath.Join(folder, ScriptSource))
	if errors.Is(err, errLink) {
		skip(ScriptSource)
		return installer, nil
	}
	if err != nil {
		return failed(incomplete(ScriptSource))
	}
	defer source.file.Close()
	if skipped {
		// An installer without a required file would fail on the machine, so the server hands out
		// none, and the website shows the build from a checkout.
		return installer, nil
	}
	script, err := io.ReadAll(source.content())
	if err != nil {
		return failed(incomplete(ScriptSource))
	}
	if bytes.Count(script, []byte(marker)) != 1 || !bytes.HasPrefix(script, []byte("#!")) {
		return failed(errors.New("LGTM_RUNNER_DOWNLOADS holds an install-runner.sh without its one line for the checksums."))
	}
	present := make([]string, 0, len(installer.files))
	for name := range installer.files {
		present = append(present, name)
	}
	sort.Strings(present)
	pairs := make([]string, 0, len(present))
	for _, name := range present {
		pairs = append(pairs, name+"="+installer.files[name].sum)
	}
	line := "served_sha256='" + strings.Join(pairs, " ") + "'\n"
	installer.script = bytes.Replace(script, []byte(marker), []byte(line), 1)
	digest := sha256.Sum256(installer.script)
	installer.digest = hex.EncodeToString(digest[:])
	installer.modTime = source.modTime
	return installer, nil
}

// openSnapshot opens a regular file without following a link and computes its SHA-256 from the
// open file.
func openSnapshot(path string) (served, error) {
	file, err := platform.Open(path, os.O_RDONLY, 0)
	if errors.Is(err, syscall.ELOOP) {
		return served{}, errLink
	}
	if err != nil {
		return served{}, err
	}
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		_ = file.Close()
		return served{}, errors.New("not a regular file")
	}
	snapshot := served{file: file, size: info.Size(), modTime: info.ModTime()}
	hash := sha256.New()
	if _, err := io.Copy(hash, snapshot.content()); err != nil {
		_ = file.Close()
		return served{}, err
	}
	snapshot.sum = hex.EncodeToString(hash.Sum(nil))
	return snapshot, nil
}

// Close closes the files that Load opened.
func (i *Installer) Close() error {
	for _, file := range i.files {
		_ = file.file.Close()
	}
	return nil
}

// Sum returns the SHA-256 of a file that the server hands out, as the installer carries it.
func (i *Installer) Sum(name string) (string, bool) {
	file, ok := i.files[name]
	return file.sum, ok
}

// Digest identifies the exact script with the program and service checksums filled in.
// A server without a complete installer has no version to offer.
func (i *Installer) Digest() string {
	if i == nil {
		return ""
	}
	return i.digest
}

// Wrap serves the paths under Prefix and passes every other request on to next.
func (i *Installer) Wrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if strings.HasPrefix(req.URL.Path, Prefix) {
			i.ServeHTTP(w, req)
			return
		}
		next.ServeHTTP(w, req)
	})
}

// ServeHTTP answers a download. Only the names that Load read exist; every other path is unknown.
func (i *Installer) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	name, ok := strings.CutPrefix(req.URL.Path, Prefix)
	if !ok || req.URL.RawPath != "" {
		http.NotFound(w, req)
		return
	}
	if i.digest != "" && name == i.digest+"/"+ScriptName {
		name = ScriptName
	}
	file, known := i.files[name]
	if name != ScriptName && !known {
		http.NotFound(w, req)
		return
	}
	if req.Method != http.MethodGet && req.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "Method not allowed.", http.StatusMethodNotAllowed)
		return
	}
	header := w.Header()
	// The files hold no secret, and a website on another origin checks that the installer exists.
	header.Set("Access-Control-Allow-Origin", "*")
	header.Set("Cache-Control", "no-cache")
	header.Set("X-Content-Type-Options", "nosniff")
	if name == ScriptName {
		if i.script == nil {
			http.NotFound(w, req)
			return
		}
		header.Set("Content-Type", "text/plain; charset=utf-8")
		http.ServeContent(w, req, name, i.modTime, bytes.NewReader(i.script))
		return
	}
	header.Set("Content-Type", "application/octet-stream")
	http.ServeContent(w, req, name, file.modTime, file.content())
}
