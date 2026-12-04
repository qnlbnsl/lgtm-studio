package display

import (
	"net/http"
	"strings"
)

// sentenceNoUpgrade is the answer to a WebSocket upgrade, which no frame passes on, by the owner's
// decision of 2026-12-02.
const sentenceNoUpgrade = "A frame does not pass WebSocket connections."

// serveFrame answers the requests of one frame's port. The first request carries the key in the
// address and receives the frame's cookie; every later request carries the cookie. Any other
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
		key, fromAddress := takeKey(r)
		var own *http.Cookie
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
		f.touch(now, l.options.PreviewIdle)
		stripCookies(r)
		if upgrade(r) {
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			w.WriteHeader(http.StatusNotImplemented)
			_, _ = w.Write([]byte(sentenceNoUpgrade + "\n"))
			return
		}
		f.handler.ServeHTTP(&guard{w: w, own: own}, r)
	})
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
