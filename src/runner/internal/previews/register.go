package previews

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

var siteID = regexp.MustCompile("^[a-f0-9]{8}-[a-f0-9]{4}-7[a-f0-9]{3}-[a-f0-9]{4}-[a-f0-9]{12}$")

// RegisterSite is a local action. The server can request this exact preview
// and port, but cannot create the grant or reuse it with another listener.
func RegisterSite(dir, id string, port uint32) error {
	if !siteID.MatchString(id) || port < 1 || port > 65535 {
		return errors.New("invalid preview")
	}
	identity := listenerID(port)
	if identity == "" {
		return errors.New("no private loopback listener")
	}
	return os.WriteFile(filepath.Join(dir, "site-"+id), []byte(identity), 0600)
}

// UnregisterSite withdraws the local grant. A live share observes removal
// even while the runner is disconnected from Studio.
func UnregisterSite(dir, id string) error {
	if !siteID.MatchString(id) {
		return errors.New("invalid preview")
	}
	err := os.Remove(filepath.Join(dir, "site-"+id))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

func (r *Runner) attach(ctx context.Context, p *preview, emit Emit, canStart func() bool) bool {
	if !siteID.MatchString(p.id) {
		return false
	}
	file := filepath.Join(r.opts.StateDir, "site-"+p.id)
	grant, err := os.ReadFile(file)
	if err != nil || len(grant) == 0 {
		return false
	}
	current := func() bool {
		data, err := os.ReadFile(file)
		return err == nil && string(data) == string(grant) && listenerID(p.port) == string(grant)
	}
	ep := probeSite(ctx, p.port, current)
	if ep == nil {
		return false
	}
	r.mu.Lock()
	if ctx.Err() != nil || !canStart() {
		r.mu.Unlock()
		ep.transport.CloseIdleConnections()
		return false
	}
	ep.stopped, ep.exited = p.stopped, p.exited
	p.endpoint, p.cancelStart = ep, nil
	p.processRecord = record{ID: p.id}
	previous := r.ended[p.id].pending
	delete(r.ended, p.id)
	r.mu.Unlock()
	// A zero group records the share for restart recovery without taking ownership of the app.
	if err := r.remember(p.processRecord); err != nil {
		ep.transport.CloseIdleConnections()
		return false
	}
	r.wait.Go(func() {
		defer ep.transport.CloseIdleConnections()
		if previous != nil {
			<-previous
		}
		r.report(emit, p.id, linkv1.PreviewRunState_PREVIEW_RUN_STATE_RUNNING, failure{})
		timer := time.NewTicker(time.Second)
		defer timer.Stop()
		for {
			select {
			case <-r.ctx.Done():
				return
			case <-p.stopped:
			case <-timer.C:
				if current() {
					continue
				}
			}
			close(p.exited)
			r.finish(p, emit, linkv1.PreviewRunState_PREVIEW_RUN_STATE_STOPPED, failure{})
			return
		}
	})
	return true
}
