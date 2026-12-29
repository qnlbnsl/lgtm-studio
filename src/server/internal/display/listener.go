package display

import (
	"context"
	"net/http"
	"strings"
	"time"
)

// Only a preview can upgrade, from its own origin after establishing the frame cookie.
const maxFrameSockets = 4

const sentenceNoUpgrade = "This frame refused the WebSocket connection."

// serveFrame answers the requests of one frame's port. The first request carries the key in the
// address and receives the frame's cookie; every later request carries the cookie. A frame whose
// key is in its path takes every request with that path prefix and sets no cookie. Any other
// request gets 404, as a port without a frame does.
func (l *Listener) serveFrame(f *frame) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		now := l.options.Now()
		if f.isEnded() || f.expired(now) {
			if !f.isEnded() {
				go l.end(f)
			}
			http.NotFound(w, r)
			return
		}
		var own *http.Cookie
		if f.keyInPath {
			if key, ok := takePathKey(r, keyPathPrefix); !ok || !sameKey(key, f.key) {
				http.NotFound(w, r)
				return
			}
			l.pass(w, r, f, now, own)
			return
		}
		key, fromAddress := takeKey(r)
		switch {
		case fromAddress && sameKey(key, f.key):
			own = &http.Cookie{
				Name: cookieName(f.port), Value: f.key, Path: "/", HttpOnly: true,
				Secure: f.secure, SameSite: http.SameSiteLaxMode,
			}
			if f.secure {
				// A website over HTTP embeds an HTTPS frame across schemeful sites.
				own.SameSite = http.SameSiteNoneMode
				own.Partitioned = true
			}
		case !fromAddress && sameKey(cookieKey(r, f.port), f.key):
		default:
			http.NotFound(w, r)
			return
		}
		l.pass(w, r, f, now, own)
	})
}

// Pages serves the recorded pages below /frames/<key>/ in front of the server's other routes. The
// website therefore reaches them wherever it reaches its calls, also behind a proxy that passes on
// one port. The path shares the website's origin, so every answer below it, also a refusal, carries
// the sandbox that takes that origin away.
func (l *Listener) Pages(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path+"/", pagesPrefix) {
			next.ServeHTTP(w, r)
			return
		}
		w.Header().Set("Content-Security-Policy", pageSandbox)
		w.Header().Set("Cache-Control", "no-store")
		key, _ := takePathKey(r, pagesPrefix)
		now := l.options.Now()
		f := l.page(key, now)
		if f == nil {
			http.NotFound(w, r)
			return
		}
		// The end of the last frame at the address ends its running requests, as the end of a display
		// port does.
		ctx, cancel := context.WithCancel(r.Context())
		defer cancel()
		go func() {
			for open := f; open != nil; open = l.page(key, l.options.Now()) {
				select {
				case <-open.life.Done():
				case <-ctx.Done():
					return
				}
			}
			cancel()
		}()
		l.pass(w, r.WithContext(context.WithValue(ctx, onPagesKey{}, true)), f, now, nil)
	})
}

// onPagesKey marks a request that Pages serves.
type onPagesKey struct{}

// page returns an open frame of Pages with a key, or nil.
func (l *Listener) page(key string, now time.Time) *frame {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, f := range l.frames {
		if f.onPages && sameKey(key, f.key) && !f.isEnded() && !f.expired(now) {
			return f
		}
	}
	return nil
}

// pass hands an authorized request to the frame's handler, without the website's cookies.
func (l *Listener) pass(w http.ResponseWriter, r *http.Request, f *frame, now time.Time, own *http.Cookie) {
	stripCookies(r)
	if upgrade(r) {
		if f.kind == KindPreview && own == nil && !f.keyInPath && len(r.Header.Values("Origin")) == 1 && strings.EqualFold(r.Header.Get("Origin"), f.origin) && strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
			f.mu.Lock()
			if f.ended {
				f.mu.Unlock()
				http.NotFound(w, r)
				return
			}
			if f.sockets >= maxFrameSockets {
				f.mu.Unlock()
				http.Error(w, "This frame has reached its preview socket limit.", http.StatusTooManyRequests)
				return
			}
			// A socket consumes a slot until its handler returns. Only a page in
			// a tab of its own lives by its socket.
			f.sockets++
			f.released = false
			f.mu.Unlock()
			defer func() {
				f.mu.Lock()
				f.sockets--
				if f.ownTab {
					f.deadline = l.options.Now().Add(l.options.PreviewIdle)
				}
				f.mu.Unlock()
			}()
			f.handler.ServeHTTP(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusNotImplemented)
		_, _ = w.Write([]byte(sentenceNoUpgrade + "\n"))
		return
	}
	f.touch(now, l.options.PreviewIdle)
	f.handler.ServeHTTP(&guard{w: w, own: own}, r)
}

// upgrade reports whether a request asks to switch protocols, as a WebSocket does.
func upgrade(r *http.Request) bool {
	if r.Header.Get("Upgrade") != "" {
		return true
	}
	for _, line := range r.Header.Values("Connection") {
		for token := range strings.SplitSeq(line, ",") {
			if strings.EqualFold(strings.TrimSpace(token), "upgrade") {
				return true
			}
		}
	}
	return false
}
