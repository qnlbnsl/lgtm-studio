package agents

import (
	"context"
	"io"
	"net/http"
	"time"
)

// Keep the overall archive deadline for slow transfers that are making progress.
// A stalled host should not consume the entire command before a fallback can run.
const harnessDownloadIdle = 12 * time.Second

type harnessDownload struct {
	io.ReadCloser
	cancel           context.CancelFunc
	timer            *time.Timer
	idle             time.Duration
	length, received int64
	progress         *installProgress
}

func openHarnessDownload(client *http.Client, req *http.Request, idle time.Duration) (io.ReadCloser, error) {
	ctx, cancel := context.WithCancel(req.Context())
	timer := time.AfterFunc(idle, cancel)
	res, err := client.Do(req.WithContext(ctx))
	if !timer.Stop() || err != nil || res.StatusCode != http.StatusOK {
		cancel()
		if err == nil {
			res.Body.Close()
		}
		return nil, errGuardAdapter
	}
	progress, _ := ctx.Value(installProgressKey{}).(*installProgress)
	if progress != nil {
		progress.opened++
	}
	return &harnessDownload{ReadCloser: res.Body, cancel: cancel, timer: timer, idle: idle, length: res.ContentLength, progress: progress}, nil
}

func (d *harnessDownload) Read(buf []byte) (int, error) {
	// Time only the network read. Local writes and verification can take time too.
	d.timer.Reset(d.idle)
	n, err := d.ReadCloser.Read(buf)
	if !d.timer.Stop() {
		return n, errGuardAdapter
	}
	if d.progress != nil && d.length > 0 && n > 0 {
		d.received += int64(n)
		d.progress.percent(uint32(min(d.received*100/d.length, 100)))
	}
	return n, err
}

func (d *harnessDownload) Close() error {
	d.timer.Stop()
	d.cancel()
	return d.ReadCloser.Close()
}
