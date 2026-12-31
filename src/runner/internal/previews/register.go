package previews

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

type listener struct {
	host, id, socket string
	wildcard6        bool
}

var siteID = regexp.MustCompile("^[a-f0-9]{8}-[a-f0-9]{4}-7[a-f0-9]{3}-[a-f0-9]{4}-[a-f0-9]{12}$")

// RegisterSite is a local action. The server can request this exact preview
// and port, but cannot create the grant or reuse it with another listener.
func RegisterSite(dir, id string, port uint32) error {
	if !siteID.MatchString(id) || port < 1 || port > 65535 {
		return errors.New("invalid preview")
	}
	site, err := localListener(port)
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, "site-"+id), []byte(site.id), 0600); err != nil {
		return errors.New("The runner state directory is missing or not writable.")
	}
	return nil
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

func (r *Runner) attach(ctx context.Context, p *preview, emit Emit, canStart func() bool) error {
	if !siteID.MatchString(p.id) {
		return errors.New("The preview identifier is invalid.")
	}
	file := filepath.Join(r.opts.StateDir, "site-"+p.id)
	grant, err := os.ReadFile(file)
	if errors.Is(err, os.ErrNotExist) {
		return errors.New("This site has no local registration on the runner.")
	}
	if err != nil || len(grant) == 0 {
		return errors.New("The runner could not read the site registration.")
	}
	if !strings.HasPrefix(string(grant), strconv.Itoa(int(p.port))+" ") {
		return errors.New("The registration is for a different port.")
	}
	site, err := localListener(p.port)
	if err != nil {
		return err
	}
	if site.id != string(grant) {
		return errors.New("The listening application has changed since registration.")
	}
	current := func() bool {
		data, err := os.ReadFile(file)
		if err != nil || string(data) != site.id {
			return false
		}
		active, err := localListener(p.port)
		return err == nil && active == site
	}
	ep := probeSite(ctx, site.host, p.port, current)
	if ep == nil {
		return errors.New("The registered site did not answer the local web request.")
	}
	r.mu.Lock()
	if ctx.Err() != nil || !canStart() || r.previews[p.id] != p {
		r.mu.Unlock()
		ep.transport.CloseIdleConnections()
		return errors.New("Sharing was canceled.")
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
		return errors.New("The runner could not save the active share.")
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
			if !r.finish(p, emit, linkv1.PreviewRunState_PREVIEW_RUN_STATE_STOPPED, failure{}) {
				r.forgetRecord(p.processRecord)
			}
			return
		}
	})
	return nil
}
