package runner

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"strings"

	"github.com/qnlbnsl/lgtm-studio/src/contracts/registryhome"
	"golang.org/x/sys/unix"
)

// Capture only the fresh home mounted into the login-only sandbox after its process group exits.
func captureRegistryHome(folder, agent string) ([]byte, error) {
	data, err := collectRegistryFiles(folder, agent, false)
	if errors.Is(err, errRegistryHomeSize) {
		// Some agents also initialize an index or database on their first launch.
		// The caller verifies the smaller document in an empty home before saving.
		return collectRegistryFiles(folder, agent, true)
	}
	return data, err
}

var errRegistryHomeSize = errors.New("portable login exceeds the session document limit")
var errRegistryHomeEmpty = errors.New("no portable account files")

func collectRegistryFiles(folder, agent string, credentialsOnly bool) ([]byte, error) {
	root, err := os.OpenRoot(folder)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	doc := registryhome.Document{Agent: agent, Files: map[string][]byte{}}
	remaining := int64(registryhome.Limit)
	err = fs.WalkDir(root.FS(), ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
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
		if credentialsOnly {
			leaf := strings.ToLower(path.Base(name))
			if !strings.Contains(leaf, "auth") && !strings.Contains(leaf, "credential") && !strings.Contains(leaf, "token") && !strings.Contains(leaf, "session") && !strings.Contains(leaf, "account") {
				return nil
			}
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
		f, err := root.OpenFile(name, os.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
		if err != nil {
			return err
		}
		defer f.Close()
		var st unix.Stat_t
		if err := unix.Fstat(int(f.Fd()), &st); err != nil {
			return err
		}
		if st.Mode&unix.S_IFMT != unix.S_IFREG || st.Nlink != 1 || int(st.Uid) != os.Geteuid() || st.Mode&0111 != 0 {
			// An installed helper is not account data. Leave it out of the restored home.
			return nil
		}
		if len(doc.Files) >= 128 {
			return errRegistryHomeSize
		}
		data, err := io.ReadAll(io.LimitReader(f, remaining+1))
		if err != nil {
			return err
		}
		if int64(len(data)) > remaining {
			return errRegistryHomeSize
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
		return nil, errRegistryHomeSize
	}
	if _, ok := registryhome.Decode(data); err != nil || !ok {
		return nil, errHarnessHome
	}
	return data, nil
}

// Restore exclusively into a new account-owned directory, with private permissions.
func restoreRegistryHome(folder, agent string, data []byte) error {
	doc, ok := registryhome.Decode(data)
	if !ok || doc.Agent != agent {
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

// A fresh session can rotate a refresh token while checking it. Read only files
// from the delivered document, so session histories and tool state never join it.
func refreshedRegistryDocument(folder string, saved []byte) ([]byte, bool, error) {
	doc, ok := registryhome.Decode(saved)
	if !ok {
		return nil, false, errHarnessHome
	}
	root, err := os.OpenRoot(folder)
	if err != nil {
		return nil, false, err
	}
	defer root.Close()
	changed := false
	for name, prior := range doc.Files {
		f, err := root.OpenFile(name, os.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
		if err != nil {
			return nil, false, err
		}
		var st unix.Stat_t
		if unix.Fstat(int(f.Fd()), &st) != nil || st.Mode&unix.S_IFMT != unix.S_IFREG || st.Nlink != 1 || int(st.Uid) != os.Geteuid() || st.Size > registryhome.Limit {
			f.Close()
			return nil, false, errHarnessHome
		}
		b, err := io.ReadAll(io.LimitReader(f, registryhome.Limit+1))
		f.Close()
		if err != nil || len(b) > registryhome.Limit {
			return nil, false, errHarnessHome
		}
		if !bytes.Equal(b, prior) {
			doc.Files[name] = b
			changed = true
		}
	}
	if !changed {
		return saved, false, nil
	}
	data, err := json.Marshal(doc)
	if err != nil || len(data) > registryhome.Limit {
		return nil, false, errHarnessHome
	}
	return data, true, nil
}
