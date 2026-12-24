package actions

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const (
	actionCacheFolder = "action-cache"
	actionCacheLimit  = int64(5 << 30)
)

type actionCache struct {
	root  string
	limit int64
}

// copy prepares one private clone. Only downloads made by the runner can enter the shared cache.
func (c actionCache) copy(ctx context.Context, ref actionRef, scratch, dest string, fetch func(context.Context, string, actionRef) error) error {
	if err := os.MkdirAll(c.root, 0o700); err != nil {
		return err
	}
	key := fmt.Sprintf("%x", sha256.Sum256([]byte(ref.repository+"@"+ref.version)))
	entry := filepath.Join(c.root, key)
	lock, err := c.lockEntry(ctx, key)
	if err != nil {
		return err
	}
	defer c.releaseEntry(lock, entry)

	if _, err := os.Lstat(entry); err == nil {
		now := time.Now()
		if err := os.Chtimes(entry, now, now); err != nil {
			return err
		}
		return copyActionTree(dest, entry)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}

	stage, err := os.MkdirTemp(scratch, "action-clone-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	if err := fetch(ctx, stage, ref); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := copyActionTree(dest, stage); err != nil {
		return err
	}
	return c.publish(ctx, stage, entry)
}

func copyActionTree(dest, source string) error {
	if err := os.Mkdir(dest, 0o700); err != nil {
		return err
	}
	if err := os.CopyFS(dest, os.DirFS(source)); err != nil {
		return errors.Join(err, os.RemoveAll(dest))
	}
	return nil
}

// The index lock protects eviction and the lifetime of each lock file. Entry locks cover downloads
// and copies. A process never waits for an entry lock while it holds the index lock.
func (c actionCache) lockIndex() (*os.File, error) {
	return lockActionCacheFile(filepath.Join(c.root, "index.lock"), false)
}

func (c actionCache) lockEntry(ctx context.Context, key string) (*os.File, error) {
	path := filepath.Join(c.root, key+".lock")
	for ctx.Err() == nil {
		index, err := c.lockIndex()
		if err != nil {
			return nil, err
		}
		entry, err := lockActionCacheFile(path, true)
		_ = index.Close()
		if !errors.Is(err, lockBusy) {
			return entry, err
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(25 * time.Millisecond):
		}
	}
	return nil, ctx.Err()
}

func (c actionCache) releaseEntry(lock *os.File, entry string) {
	index, err := c.lockIndex()
	_ = lock.Close()
	if err != nil {
		return
	}
	defer index.Close()
	if _, err := os.Lstat(entry); errors.Is(err, fs.ErrNotExist) {
		_ = os.Remove(lock.Name())
	}
}

func lockActionCacheFile(path string, try bool) (*os.File, error) {
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	err = lockFile(file, try)
	if err != nil {
		_ = file.Close()
		return nil, err
	}
	return file, nil
}

type cachedAction struct {
	path string
	size int64
	used time.Time
}

func (c actionCache) publish(ctx context.Context, stage, dest string) error {
	size, err := actionTreeSize(stage)
	if err != nil || size > c.limit {
		return err
	}
	index, err := c.lockIndex()
	if err != nil {
		return err
	}
	defer index.Close()
	if err := ctx.Err(); err != nil {
		return err
	}
	entries, err := os.ReadDir(c.root)
	if err != nil {
		return err
	}
	var total int64
	var cached []cachedAction
	for _, entry := range entries {
		if !entry.IsDir() || len(entry.Name()) != 64 || !ValidCommit(entry.Name()) {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		path := filepath.Join(c.root, entry.Name())
		bytes, err := actionTreeSize(path)
		if err != nil {
			return err
		}
		total += bytes
		cached = append(cached, cachedAction{path, bytes, info.ModTime()})
	}
	sort.SliceStable(cached, func(i, j int) bool { return cached[i].used.Before(cached[j].used) })
	for _, entry := range cached {
		if total <= c.limit-size {
			break
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		path := entry.path + ".lock"
		lock, err := lockActionCacheFile(path, true)
		if errors.Is(err, lockBusy) {
			continue
		}
		if err != nil {
			return err
		}
		err = os.RemoveAll(entry.path)
		_ = lock.Close()
		if err == nil {
			err = os.Remove(path)
		}
		if err != nil {
			return err
		}
		total -= entry.size
	}
	if total > c.limit-size {
		return nil
	}
	now := time.Now()
	if err := os.Chtimes(stage, now, now); err != nil {
		return err
	}
	return os.Rename(stage, dest)
}

// actionTreeSize counts stored bytes without following links in a checked-out repository.
func actionTreeSize(root string) (int64, error) {
	var size int64
	err := filepath.WalkDir(root, func(_ string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := entry.Info()
		if err == nil {
			size += storedSize(info)
		}
		return err
	})
	return size, err
}

// actionRef identifies a public GitHub repository at a tag or full commit.
type actionRef struct {
	repository string
	version    string
}

func (r actionRef) url() string { return "https://github.com/" + r.repository }

// parseActionRef also returns the action's path within the repository. The accepted characters
// keep the Git refspec literal and match act's cache directory after replacing slashes with dashes.
func parseActionRef(uses string) (ref actionRef, subpath string, ok bool) {
	name, version, found := strings.Cut(uses, "@")
	if !found || version == "" || len(uses) > 240 {
		return ref, "", false
	}
	for _, part := range strings.Split(version, "/") {
		if part == "" || strings.HasPrefix(part, ".") || strings.HasSuffix(part, ".lock") || strings.Contains(part, "..") {
			return ref, "", false
		}
		for _, ch := range part {
			if !nameCharacter(ch) && ch != '+' {
				return ref, "", false
			}
		}
	}
	if strings.HasSuffix(version, ".") || strings.HasPrefix(version, "refs/") {
		return ref, "", false
	}
	parts := strings.Split(name, "/")
	if len(parts) < 2 {
		return ref, "", false
	}
	for _, part := range parts {
		if !slugPart(part) {
			return ref, "", false
		}
	}
	return actionRef{parts[0] + "/" + parts[1], version}, strings.Join(parts[2:], "/"), true
}
