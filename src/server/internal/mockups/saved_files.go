package mockups

import (
	"bytes"
	"container/list"
	"context"
	"strings"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"
)

const (
	// The pages of one large import share about 17 MiB of scripts and styles.
	savedFilesBytes = 64 << 20
	savedFileLimit  = 8 << 20
	savedFileEntry  = 1 << 10 // The cost of the key and the list, also for an empty file.
	savedFilesIdle  = 10 * time.Minute
	savedReadTime   = 2 * time.Minute
)

type savedFileKey struct{ machine, checkout, commit, name string }

type savedFile struct {
	key  savedFileKey
	data []byte
}

// savedFiles keeps the files of recorded pages, so that a review and the owner
// do not fetch the same files from the machine for every page they open. A file
// of a full commit never changes. Callers must not write to the data.
type savedFiles struct {
	mu    sync.Mutex
	files map[savedFileKey]*list.Element
	order list.List
	bytes int
	clear *time.Timer
	// reads lets the requests for one file that arrive together wait for one read.
	reads singleflight.Group
}

// cost counts the whole buffer, which can be larger than the file in it.
func (f savedFile) cost() int { return cap(f.data) + savedFileEntry }

func (c *savedFiles) get(key savedFileKey) ([]byte, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	entry, ok := c.files[key]
	if !ok {
		return nil, false
	}
	c.clear.Reset(savedFilesIdle)
	c.order.MoveToFront(entry)
	return entry.Value.(savedFile).data, true
}

func (c *savedFiles) put(key savedFileKey, data []byte) {
	if len(data) > savedFileLimit {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, ok := c.files[key]; ok {
		return
	}
	if c.files == nil {
		c.files = make(map[savedFileKey]*list.Element)
	}
	if cap(data)-len(data) > len(data)/8 {
		data = bytes.Clone(data) // The rest of a buffer that grew while it was read is not kept.
	}
	file := savedFile{key, data}
	c.files[key] = c.order.PushFront(file)
	c.bytes += file.cost()
	for c.bytes > savedFilesBytes {
		last := c.order.Back()
		old := c.order.Remove(last).(savedFile)
		delete(c.files, old.key)
		c.bytes -= old.cost()
	}
	if c.clear == nil {
		c.clear = time.AfterFunc(savedFilesIdle, c.drop)
	} else {
		c.clear.Reset(savedFilesIdle)
	}
}

// drop frees the memory after the last page.
func (c *savedFiles) drop() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.files, c.bytes = nil, 0
	c.order.Init()
}

// readSaved reads one file that a recorded page uses. A short name of a commit
// can change its meaning, so only a full one is kept.
func (s *Service) readSaved(ctx context.Context, p place, commit, name string) ([]byte, error) {
	key := savedFileKey{p.machine, p.checkout, commit, name}
	if data, ok := s.saved.get(key); ok {
		return data, nil
	}
	if !fullCommit(commit) {
		return s.readCommitted(ctx, p, commit, name)
	}
	// The read goes on when the request that started it ends, because others wait for it.
	read := s.saved.reads.DoChan(strings.Join([]string{p.machine, p.checkout, commit, name}, "\x00"), func() (any, error) {
		if data, ok := s.saved.get(key); ok {
			return data, nil
		}
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), savedReadTime)
		defer cancel()
		data, err := s.readCommitted(ctx, p, commit, name)
		if err == nil {
			s.saved.put(key, data)
		}
		return data, err
	})
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case result := <-read:
		data, _ := result.Val.([]byte)
		return data, result.Err
	}
}

func fullCommit(commit string) bool { return len(commit) == 40 || len(commit) == 64 }
