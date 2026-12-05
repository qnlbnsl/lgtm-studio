// Package clientinstall hands out the client installer and the client programs that the server's
// image carries, so that a machine without a checkout of the repository can install the client
// (issue 1661). The files hold no secret, so they are served without a sign-in.
package clientinstall

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Prefix starts the path of every file that the server hands out.
const Prefix = "/install/"

// ScriptName is the installer's name on the server. The website's command fetches it.
const ScriptName = "lgtm-client.sh"

// ScriptSource is the installer's file in the folder, a copy of deploy/install-client.sh.
const ScriptSource = "install-client.sh"

// Programs names the client program of each platform that the server hands out. The installer
// asks for lgtm-client-<system>-<processor>.
var Programs = []string{"lgtm-client-darwin-arm64", "lgtm-client-linux-amd64", "lgtm-client-linux-arm64"}

// Templates names the service files that the installer fills in, as in a checkout's deploy folder.
var Templates = []string{"dev.lgtmstudio.client.plist", "lgtm-client.service"}

// marker is the one line of the installer that the server replaces with the checksums of the
// files it hands out. A copy in a checkout keeps the line empty.
const marker = "served_sha256=''\n"

type served struct {
	path string
	sum  string
}

// Installer serves the installer and the files it downloads from one folder.
type Installer struct {
	script  []byte
	modTime time.Time
	files   map[string]served
}

// Load reads the folder that the server's image fills. Every program, both templates and the
// installer must be there, and the installer must hold its marker line once.
func Load(folder string) (*Installer, error) {
	incomplete := func(name string) error {
		return fmt.Errorf("LGTM_CLIENT_DOWNLOADS names a folder without a complete client installer: %s is missing or unreadable.", name)
	}
	installer := &Installer{files: make(map[string]served)}
	names := append(append([]string(nil), Programs...), Templates...)
	for _, name := range names {
		path := filepath.Join(folder, name)
		sum, err := fileSum(path)
		if err != nil {
			return nil, incomplete(name)
		}
		installer.files[name] = served{path: path, sum: sum}
	}
	source := filepath.Join(folder, ScriptSource)
	info, err := os.Lstat(source)
	if err != nil || !info.Mode().IsRegular() {
		return nil, incomplete(ScriptSource)
	}
	script, err := os.ReadFile(source)
	if err != nil {
		return nil, incomplete(ScriptSource)
	}
	if bytes.Count(script, []byte(marker)) != 1 || !bytes.HasPrefix(script, []byte("#!")) {
		return nil, errors.New("LGTM_CLIENT_DOWNLOADS holds an install-client.sh without its one line for the checksums.")
	}
	sort.Strings(names)
	pairs := make([]string, 0, len(names))
	for _, name := range names {
		pairs = append(pairs, name+"="+installer.files[name].sum)
	}
	line := "served_sha256='" + strings.Join(pairs, " ") + "'\n"
	installer.script = bytes.Replace(script, []byte(marker), []byte(line), 1)
	installer.modTime = info.ModTime()
	return installer, nil
}

func fileSum(path string) (string, error) {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return "", errors.New("not a regular file")
	}
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	hash := sha256.New()
	if _, err := io.Copy(hash, file); err != nil {
		return "", err
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

// Sum returns the SHA-256 of a file that the server hands out, as the installer carries it.
func (i *Installer) Sum(name string) (string, bool) {
	file, ok := i.files[name]
	return file.sum, ok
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
		header.Set("Content-Type", "text/plain; charset=utf-8")
		http.ServeContent(w, req, name, i.modTime, bytes.NewReader(i.script))
		return
	}
	opened, err := os.Open(file.path)
	if err != nil {
		http.Error(w, "The file is unavailable.", http.StatusInternalServerError)
		return
	}
	defer opened.Close()
	info, err := opened.Stat()
	if err != nil {
		http.Error(w, "The file is unavailable.", http.StatusInternalServerError)
		return
	}
	header.Set("Content-Type", "application/octet-stream")
	http.ServeContent(w, req, name, info.ModTime(), opened)
}
