// Package sessionfiles handles native session files inside a single agent's private home.
package sessionfiles

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"os"
	slash "path"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/qnlbnsl/lgtm-studio/src/contracts/sessionbackup"
)

var errFile = errors.New("native session file unavailable")
var projectChar = regexp.MustCompile(`[^a-zA-Z0-9]`)

func sessionHome(state, agent string) (*os.File, error) {
	if !sessionbackup.ValidID(agent) {
		return nil, errFile
	}
	root, err := os.Open(state)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	homes, err := directory(root, "harness-homes", false)
	if err != nil {
		return nil, err
	}
	defer homes.Close()
	return directory(homes, agent, false)
}

func Snapshot(state, agent, harness, session string) (string, []byte, error) {
	if !sessionbackup.ValidID(session) {
		return "", nil, errFile
	}
	home, err := sessionHome(state, agent)
	if err != nil {
		return "", nil, err
	}
	defer home.Close()
	root, depth := "projects", 1
	if harness == "codex" {
		root, depth = "sessions", 3
	} else if harness != "claude" {
		return "", nil, errFile
	}
	start, err := directory(home, root, false)
	if err != nil {
		return "", nil, err
	}
	defer start.Close()
	var name string
	var data []byte
	entries := 0
	var visit func(*os.File, int, string) error
	visit = func(dir *os.File, left int, path string) error {
		for {
			list, err := dir.ReadDir(128)
			if err != nil && err != io.EOF {
				return err
			}
			for _, item := range list {
				entries++
				if entries > 20000 {
					return errFile
				}
				if item.IsDir() && left > 0 {
					sub, e := directory(dir, item.Name(), false)
					if e != nil {
						return e
					}
					e = visit(sub, left-1, slash.Join(path, item.Name()))
					sub.Close()
					if e != nil {
						return e
					}
				} else if left == 0 && item.Type().IsRegular() {
					want, ok := sessionbackup.RelativeDir(harness, session, item.Name())
					if !ok || harness == "codex" && want != path {
						continue
					}
					if name != "" {
						return errFile
					}
					data, err = readFile(dir, item.Name())
					if err != nil {
						return err
					}
					name = item.Name()
				}
			}
			if err == io.EOF {
				return nil
			}
		}
	}
	if err := visit(start, depth, root); err != nil {
		return "", nil, err
	}
	if name == "" {
		return "", nil, os.ErrNotExist
	}
	// Snapshot only complete native records. The next pass picks up an in-flight line.
	end := bytes.LastIndexByte(data, '\n')
	if end < 0 {
		return "", nil, errFile
	}
	return name, data[:end+1], nil
}

func Restore(state, agent, harness, session, checkout, name string, data []byte) error {
	path, ok := sessionbackup.RelativeDir(harness, session, name)
	if !ok || len(data) == 0 || len(data) > sessionbackup.MaxBytes || data[len(data)-1] != '\n' || !filepath.IsAbs(checkout) {
		return errFile
	}
	if harness == "claude" {
		path = slash.Join(path, projectChar.ReplaceAllString(checkout, "-"))
	}
	dir, err := sessionHome(state, agent)
	if err != nil {
		return err
	}
	for _, part := range strings.Split(path, "/") {
		next, err := directory(dir, part, true)
		dir.Close()
		if err != nil {
			return err
		}
		dir = next
	}
	defer dir.Close()
	// Never replace local progress. A retry after a completed write can reuse it.
	if prior, err := readFile(dir, name); err == nil {
		defer clear(prior)
		if bytes.Equal(prior, data) {
			return syncDirectory(dir)
		}
		return errFile
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	var random [16]byte
	if _, err = rand.Read(random[:]); err != nil {
		return err
	}
	temp := ".restore-" + hex.EncodeToString(random[:])
	return writeNew(dir, temp, name, data)
}
