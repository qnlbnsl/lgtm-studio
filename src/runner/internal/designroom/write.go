package designroom

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/checkout"
)

// WriteFile serializes a checkout replacement with the room's acceptance of
// edits. A plain import must neither acquire a room nor start a worker.
func (m *Manager) WriteFile(ctx context.Context, opened *checkout.Checkout, req *linkv1.WriteFile, data []byte) (*linkv1.WriteFileReply, error) {
	k := key{opened.Path, req.Path}
	for {
		m.mu.RLock()
		d := m.active[k]
		if d == nil {
			// Keep a first join from reading the old file during replacement.
			defer m.mu.RUnlock()
			return m.writeClosed(k, opened, req, data)
		}
		m.mu.RUnlock()
		d.mu.Lock()
		if d.closed {
			d.mu.Unlock()
			continue
		}
		defer d.mu.Unlock()
		if d.worker == nil {
			return m.writeClosed(k, opened, req, data)
		}
		if d.log.saved < d.log.revision {
			d.flushForRetry(ctx)
			return nil, changed
		}
		reply, err := opened.WriteFile(req, data)
		if err == nil {
			d.releaseWrite()
			if !bytes.Equal(d.log.disk, reply.Sha256) {
				d.stop()
			}
		}
		return reply, err
	}
}

func (m *Manager) writeClosed(k key, opened *checkout.Checkout, req *linkv1.WriteFile, data []byte) (*linkv1.WriteFileReply, error) {
	// Recovery may still be waiting for a slot after a restart.
	if _, err := os.Stat(filepath.Join(m.root, k.folder(), "dirty")); !errors.Is(err, os.ErrNotExist) {
		return nil, changed
	}
	return opened.WriteFile(req, data)
}

// The upload was built from an older drawing. Export first and leave
// time for a fresh read and render. An abandoned retry must not freeze edits.
func (d *drawing) flushForRetry(ctx context.Context) {
	if d.resume != nil {
		return
	}
	resume := make(chan struct{})
	d.resume = resume
	_, err := d.flush(ctx)
	if d.resume != resume {
		return // The room stopped during export.
	}
	if err != nil {
		d.releaseWrite()
		return
	}
	time.AfterFunc(15*time.Second, func() {
		d.mu.Lock()
		defer d.mu.Unlock()
		if d.resume == resume {
			d.releaseWrite()
		}
	})
}

func (d *drawing) releaseWrite() {
	if d.resume != nil {
		close(d.resume)
		d.resume = nil
	}
}

// Wait outside the room lock so the exporter and the retry can finish.
func (d *drawing) waitWrite(ctx context.Context) error {
	for d.resume != nil {
		resume := d.resume
		d.mu.Unlock()
		select {
		case <-resume:
		case <-ctx.Done():
		case <-d.owner.life.Done():
		}
		d.mu.Lock()
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if d.owner.life.Err() != nil {
			return errHelper
		}
	}
	return nil
}
