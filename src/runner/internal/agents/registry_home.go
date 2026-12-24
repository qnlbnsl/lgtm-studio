package agents

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"maps"
	"os"
	"path"
	"strings"

	"github.com/qnlbnsl/lgtm-studio/src/contracts/registryhome"
)

// allowed distinguishes directories (true) from files (false). A nil map admits
// the whole login home; verification admits only previously delivered paths.
func captureRegistryPaths(folder string, account registryhome.Document, allowed map[string]bool) ([]byte, error) {
	data, err := collectRegistryFiles(folder, account, allowed, nil)
	if !errors.Is(err, errRegistryHomeSize) {
		return data, err
	}
	firstLimit := err
	data, err = collectRegistryFiles(folder, account, allowed, func(leaf string) bool {
		for _, word := range []string{"auth", "credential", "token", "session", "account"} {
			if strings.Contains(leaf, word) {
				return true
			}
		}
		return false
	})
	if errors.Is(err, errRegistryHomeEmpty) {
		return nil, firstLimit
	}
	if !errors.Is(err, errRegistryHomeSize) {
		return data, err
	}
	// A large session index or backup can match the broad credential filter.
	// Try conventional credential filenames. The caller verifies the result in an empty home.
	data, compactErr := collectRegistryFiles(folder, account, allowed, func(leaf string) bool {
		stem := strings.TrimPrefix(leaf, ".")
		stem = strings.TrimSuffix(stem, ".json")
		switch stem {
		case "auth", "credentials", "credential", "token", "tokens", "session", "account":
			return true
		}
		return false
	})
	if errors.Is(compactErr, errRegistryHomeEmpty) {
		return nil, err
	}
	return data, compactErr
}

var errRegistryHomeSize = errors.New("portable login exceeds the session document limit")
var errRegistryHomeEmpty = errors.New("no portable account files")

type registryLimitError struct {
	rule            string
	observed, limit int64
}

func (e *registryLimitError) Error() string { return errRegistryHomeSize.Error() }
func (e *registryLimitError) Unwrap() error { return errRegistryHomeSize }

func collectRegistryFiles(folder string, account registryhome.Document, allowed map[string]bool, include func(string) bool) ([]byte, error) {
	root, err := os.OpenRoot(folder)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	doc := registryhome.Document{Agent: account.Agent, NativeACP: account.NativeACP, Files: map[string][]byte{}}
	remaining := int64(registryhome.FileBytes)
	err = fs.WalkDir(root.FS(), ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if allowed != nil {
			dir, ok := allowed[name]
			if !ok || dir != entry.IsDir() {
				if entry.IsDir() {
					return fs.SkipDir
				}
				return nil
			}
		}
		if entry.IsDir() {
			switch entry.Name() {
			case ".cache", "node_modules", "logs", "debug", "telemetry", "tmp", "sessions", "backups":
				return fs.SkipDir
			}
			return nil
		}
		if !entry.Type().IsRegular() || strings.HasSuffix(name, ".log") || strings.HasSuffix(name, ".jsonl") || strings.HasSuffix(name, ".lock") ||
			strings.Contains(path.Base(name), ".sqlite") || strings.HasSuffix(name, ".db-wal") || strings.HasSuffix(name, ".db-shm") {
			return nil
		}
		if include != nil && !include(strings.ToLower(path.Base(name))) {
			return nil
		}
		if !registryhome.ValidName(name) {
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if info.Mode().Perm()&0111 != 0 {
			return nil
		}
		f, err := openRunnerData(root, name)
		if err != nil {
			return err
		}
		defer f.Close()
		size, valid, err := registryDataFile(f)
		if err != nil {
			return err
		}
		if !valid {
			// An installed helper is not account data. Leave it out of the restored home.
			return nil
		}
		if len(doc.Files) >= 128 {
			return &registryLimitError{"account-file-count", 129, 128}
		}
		data, err := io.ReadAll(io.LimitReader(f, remaining+1))
		if err != nil {
			return err
		}
		if int64(len(data)) > remaining {
			return &registryLimitError{"account-file-bytes", registryhome.FileBytes - remaining + max(size, int64(len(data))), registryhome.FileBytes}
		}
		doc.Files[name] = data
		remaining -= int64(len(data))
		return nil
	})
	if err != nil {
		return nil, err
	}
	if len(doc.Files) == 0 {
		return nil, errRegistryHomeEmpty
	}
	data, err := json.Marshal(doc)
	if len(data) > registryhome.Limit {
		return nil, &registryLimitError{"account-encoded-bytes", int64(len(data)), registryhome.Limit}
	}
	if _, ok := registryhome.Decode(data); err != nil || !ok {
		return nil, errHarnessHome
	}
	return data, nil
}

// Restore exclusively into a new account-owned directory, with private permissions.
func restoreRegistryHome(folder, agent string, data []byte) error {
	doc, ok := registryhome.Decode(data)
	if !ok || doc.Agent != agent || !localizeRegistryHome(doc) {
		return errHarnessHome
	}
	root, err := os.OpenRoot(folder)
	if err != nil {
		return err
	}
	defer root.Close()
	for name, value := range doc.Files {
		if cut := strings.LastIndexByte(name, '/'); cut >= 0 {
			if err := root.MkdirAll(name[:cut], 0700); err != nil {
				return err
			}
		}
		f, err := root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			return err
		}
		_, err = f.Write(value)
		closeErr := f.Close()
		if err != nil {
			return err
		}
		if closeErr != nil {
			return closeErr
		}
	}
	return nil
}

// Re-read only the files restored for this check. The same capture rules
// tolerate removed scratch files and compact oversized homes. A smaller
// file set needs another fresh-session check before it can replace the original.
func refreshedRegistryDocument(folder string, saved []byte) (data []byte, changed, reduced bool, err error) {
	prior, ok := registryhome.Decode(saved)
	if !ok || !localizeRegistryHome(prior) {
		return nil, false, false, errHarnessHome
	}
	paths := map[string]bool{".": true}
	for name := range prior.Files {
		paths[name] = false
		for dir := path.Dir(name); !paths[dir]; dir = path.Dir(dir) {
			paths[dir] = true
		}
	}
	data, err = captureRegistryPaths(folder, prior, paths)
	if prior.Agent == "claude-acp" && errors.Is(err, errRegistryHomeEmpty) {
		return nil, false, false, acpSignedOut
	}
	if err != nil {
		return nil, false, false, err
	}
	current, _ := registryhome.Decode(data)
	if current.Agent == "claude-acp" {
		if err := checkClaudeProfile(current.Files[registryClaudeAuth]); err != nil {
			clear(data)
			return nil, false, false, err
		}
	}
	if maps.EqualFunc(current.Files, prior.Files, bytes.Equal) {
		clear(data)
		return saved, false, false, nil
	}
	return data, true, len(current.Files) < len(prior.Files), nil
}
