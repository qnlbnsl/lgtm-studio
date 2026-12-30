package display

import (
	"crypto/subtle"
	"net/http"
	"strconv"
	"strings"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth"
)

// keyParameter is the query parameter that carries a frame's key in its address.
const keyParameter = "lgtm_frame"

// frameCookiePrefix opens the name of each frame's cookie. A browser sends the cookies of a host to
// every port of it, so the name carries the port.
const frameCookiePrefix = "lgtm_frame_"

// sentenceForbiddenCookie is the answer to a page that sets a cookie of the website.
const sentenceForbiddenCookie = "The page set a cookie of the website."

// cookieName is the name of the cookie of the frame on one port.
func cookieName(port int) string { return frameCookiePrefix + strconv.Itoa(port) }

// websiteCookie reports whether a cookie name belongs to the website or to a frame: the website's
// session cookies, and every frame's cookie.
func websiteCookie(name string) bool {
	switch name {
	case auth.CookieName, auth.SecureCookieName, auth.CrossSiteCookieName:
		return true
	}
	return strings.HasPrefix(name, frameCookiePrefix)
}

// sameKey compares a key without telling its length or its first difference by time.
func sameKey(got, want string) bool {
	return len(got) == len(want) && subtle.ConstantTimeCompare([]byte(got), []byte(want)) == 1
}

// keyPathPrefix opens the path of a frame on a display port whose address carries its key in the
// path, and pagesPrefix the path of a frame that Pages serves.
const (
	keyPathPrefix = "/lgtm-frame/"
	pagesPrefix   = "/frames/"
)

// takePathKey removes a prefix and the key after it from the request's path and returns the key.
func takePathKey(r *http.Request, prefix string) (string, bool) {
	rest, ok := strings.CutPrefix(r.URL.Path, prefix)
	if !ok {
		return "", false
	}
	key, tail, _ := strings.Cut(rest, "/")
	if key == "" {
		return "", false
	}
	// An escaped slash can be data in a preview route. Keep its original spelling.
	raw, _ := strings.CutPrefix(r.URL.EscapedPath(), prefix+key)
	r.URL.Path, r.URL.RawPath = "/"+tail, raw
	r.RequestURI = r.URL.RequestURI()
	return key, true
}

// takeKey removes the key parameter from the request's address and returns its value. The other
// parameters keep their order and spelling.
func takeKey(r *http.Request) (string, bool) {
	raw := r.URL.RawQuery
	if raw == "" {
		return "", false
	}
	var kept []string
	key, found := "", false
	for pair := range strings.SplitSeq(raw, "&") {
		name, value, _ := strings.Cut(pair, "=")
		if name == keyParameter {
			if found {
				// Two keys make the request ambiguous, so neither counts.
				key = ""
			} else {
				key = value
			}
			found = true
			continue
		}
		kept = append(kept, pair)
	}
	r.URL.RawQuery = strings.Join(kept, "&")
	r.RequestURI = r.URL.RequestURI()
	return key, found && key != ""
}

// cookieKey returns the value of the frame's cookie, or "" when the request carries none or more
// than one.
func cookieKey(r *http.Request, port int) string {
	name := cookieName(port)
	value := ""
	count := 0
	for _, cookie := range r.Cookies() {
		if cookie.Name == name {
			value = cookie.Value
			count++
		}
	}
	if count != 1 {
		return ""
	}
	return value
}

// stripCookies removes the website's cookies and every frame's cookie from the request, so that a
// page never receives the owner's session or another frame's pass.
func stripCookies(r *http.Request) {
	lines := r.Header.Values("Cookie")
	if len(lines) == 0 {
		return
	}
	var kept []string
	for _, line := range lines {
		for pair := range strings.SplitSeq(line, ";") {
			pair = strings.TrimSpace(pair)
			if pair == "" {
				continue
			}
			name, _, _ := strings.Cut(pair, "=")
			if websiteCookie(strings.TrimSpace(name)) {
				continue
			}
			kept = append(kept, pair)
		}
	}
	r.Header.Del("Cookie")
	if len(kept) > 0 {
		r.Header.Set("Cookie", strings.Join(kept, "; "))
	}
}

// ForbiddenSetCookie reports whether a response sets a cookie of the website or of a frame.
func ForbiddenSetCookie(header http.Header) bool {
	for _, line := range header.Values("Set-Cookie") {
		name, _, _ := strings.Cut(line, "=")
		if websiteCookie(strings.TrimSpace(name)) {
			return true
		}
	}
	return false
}

// guard is the response writer of a frame. It refuses a response that sets a cookie of the website,
// and adds the frame's own cookie after the check.
type guard struct {
	w       http.ResponseWriter
	own     *http.Cookie
	product http.Header
	wrote   bool
	refused bool
}

func (g *guard) Header() http.Header {
	if g.product != nil {
		return g.product
	}
	return g.w.Header()
}

func (g *guard) WriteHeader(status int) {
	if g.wrote {
		return
	}
	g.wrote = true
	if ForbiddenSetCookie(g.Header()) {
		g.refused = true
		header := g.w.Header()
		for name := range header {
			delete(header, name)
		}
		header.Set("Content-Type", "text/plain; charset=utf-8")
		header.Set("X-Content-Type-Options", "nosniff")
		header.Set("Content-Security-Policy", pageSandbox)
		g.w.WriteHeader(http.StatusBadGateway)
		_, _ = g.w.Write([]byte(sentenceForbiddenCookie + "\n"))
		return
	}
	if g.product != nil {
		// Carry the product's policy separately even when it equals Studio's sandbox.
		// A shared cache must never serve an answer after the frame has ended.
		for name, values := range g.product {
			g.w.Header()[name] = values
		}
		header := g.w.Header()
		header["X-Lgtm-Frame-Policy"] = g.product.Values("Content-Security-Policy")
		header["X-Lgtm-Frame-Cache"] = g.product.Values("Cache-Control")
		header.Set("Content-Security-Policy", pageSandbox)
		header.Set("Cache-Control", "no-store")
	}
	if g.own != nil {
		http.SetCookie(g.w, g.own)
	}
	g.w.WriteHeader(status)
}

func (g *guard) Write(data []byte) (int, error) {
	if !g.wrote {
		g.WriteHeader(http.StatusOK)
	}
	if g.refused {
		// The page's body is dropped, and the handler sees it as written.
		return len(data), nil
	}
	return g.w.Write(data)
}

// Flush passes a flush on when the page's answer is allowed.
func (g *guard) Flush() {
	if !g.wrote {
		g.WriteHeader(http.StatusOK)
	}
	if flusher, ok := g.w.(http.Flusher); ok && !g.refused {
		flusher.Flush()
	}
}
