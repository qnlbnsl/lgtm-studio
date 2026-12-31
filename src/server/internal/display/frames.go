// Package display serves frames, stage 2, part 9, sprint G. A frame is an address at which the
// website shows a page that an agent or a running product made. A running product and the design
// editor need an origin of their own, so each of their frames has a display port. A recorded page
// needs none: the server's own listener serves it below /frames/ (Pages), and its sandbox keeps it
// out of the website's origin. The key in the frame's address is its only pass, and the page never
// receives the owner's session.
package display

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base32"
	"errors"
	"mime"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"connectrpc.com/connect"
	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/api"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// Kind says how long a frame lives.
type Kind int

const (
	// KindPage is a page of an agent, such as a mockup. It ends a fixed time
	// after it opens. A page that is open keeps working, because it needs no further request.
	KindPage Kind = iota + 1
	// KindPreview is a running product. Its viewer renews it.
	KindPreview
	// KindEditor has the page lifetime, extended only by the mounted design editor.
	KindEditor
)

// The production limits of frames, from the design of part 9.
const (
	// MaxFrames is the most frames that are open at once.
	MaxFrames = 20
	// defaultPageLife is how long a page frame lives after it opens.
	defaultPageLife = 10 * time.Minute
	// defaultPreviewIdle limits an inactive frame after its last request or socket.
	defaultPreviewIdle = 10 * time.Minute
	// defaultSweep is how often the listener ends frames whose time is up.
	defaultSweep = 15 * time.Second
	// keyBytes is the length of a frame's key before its encoding.
	keyBytes = 32
)

// The fixed sentences of display ports.
const (
	sentenceNoPorts   = "The server has no display ports."
	sentencePortsUsed = "Every display port is in use."
)

var keyEncoding = base32.StdEncoding.WithPadding(base32.NoPadding)

// Options configure the listener. A zero duration means the production value.
type Options struct {
	Sessions *auth.Sessions
	Follower *store.Follower
	// Ports are the display ports, from LGTM_DISPLAY_PORTS. A port 0 takes a free port of the
	// system, for tests. At most MaxFrames are used.
	Ports []int
	// BindHost is the host that each port listens on, the host of the server's listen address.
	BindHost string
	// Address returns the public address, whose scheme and host make each frame's address.
	Address func(context.Context) (string, error)
	// HTTPS advertises HTTPS when the stack's proxy terminates TLS on the display ports.
	HTTPS bool
	// PlainPorts are the ports on which the stack's web server passes plain HTTP to the display
	// ports, in their order: PlainPorts[i] reaches Ports[i]. Empty means that a plain frame is
	// reached at its display port itself, which holds only when HTTPS is false.
	PlainPorts []int
	// PageOrigin returns the plain HTTP origin of the page that asks for a frame. Such a page gets a
	// plain frame at its own host, so that a second computer of the local network reaches it.
	PageOrigin func(context.Context) (string, bool)
	// LoopbackPageOrigin returns the HTTPS origin of a page at a loopback host that asks for a frame
	// at its own address. Such a page gets an HTTPS frame at its own host, because the HTTPS display
	// ports are published only on loopback.
	LoopbackPageOrigin func(context.Context) (string, bool)
	// Listen opens a port. Nil uses net.Listen.
	Listen func(network, address string) (net.Listener, error)
	// Now is the clock. Nil uses time.Now.
	Now func() time.Time
	// PageLife, PreviewIdle and Sweep shorten the limits in tests.
	PageLife, PreviewIdle, Sweep time.Duration
}

// Spec is what a new frame shows.
type Spec struct {
	// Internal is reserved for the server-owned review browser.
	Internal bool
	Kind     Kind
	// OwnTab marks a preview that fills a browser tab outside Studio.
	OwnTab bool
	// The desktop cannot observe when a tab in an external browser closes.
	ExternalBrowser bool
	// Owner is what the frame shows, such as a preview's identifier. EndOwner ends every frame of
	// one owner.
	Owner string
	// Handler answers every request that carries the frame's key or cookie. The listener has
	// removed the website's cookies and the frame's key from the request.
	Handler http.Handler
	// KeyInPath puts the frame's key in the path of its address. A sandboxed page without an origin
	// of its own sends no cookie, so its relative assets carry the key in their path instead. Such a
	// frame is served by Pages at /frames/<key>/ and takes no display port. A frame of the review
	// browser is the exception: it is at /lgtm-frame/<key>/ on a display port.
	KeyInPath bool
	// Share names the folder of a recorded page at its commit. The frames of one session with the
	// same Share have the same address, one after the other and side by side, so the browser fetches
	// each of the folder's files once. The address answers while one of them is open. Empty means an
	// address of its own.
	Share string
}

// Frame is an open frame as the website receives it.
type Frame struct {
	ID string
	// URL is the whole address of a frame on a display port, or the path of a frame that Pages
	// serves, which holds at every address of the server.
	URL string
	// RelayPath is the alternative path that a desktop can give its own origin.
	RelayPath *string
	// Port is the display port, or 0 without one.
	Port      int
	ExpiresAt time.Time
}

// Listener holds the open frames and their ports.
type Listener struct {
	options Options
	// shareSecret makes the keys of shared addresses, so that nobody can guess one.
	shareSecret []byte

	mu     sync.Mutex
	frames map[string]*frame
	// busy holds the configured ports that serve a frame.
	busy   map[int]bool
	closed bool
	// beforeReclaim lets a test act between the choice of a released tab and its end.
	beforeReclaim func(*frame)
}

// frame is one open frame on its own port.
type frame struct {
	id, key, owner  string
	session         auth.Verifier
	life            context.Context
	origin, address string
	cancel          context.CancelFunc
	kind            Kind
	ownTab          bool
	port            int
	handler         http.Handler
	server          *http.Server
	// secure is true when the frame's address is https, so that its cookie needs a secure transport.
	secure bool
	// keyInPath is true when the frame's address carries its key in a path prefix.
	keyInPath bool
	// onPages is true when Pages serves the frame, so that it has no server and no slot.
	onPages bool
	// relay also admits an embedded preview or editor on the main listener. It still occupies one slot.
	relay bool
	// slot is the configured port that the frame holds.
	slot int

	mu       sync.Mutex
	deadline time.Time
	// For an external tab, only real requests and sockets extend this time.
	externalActiveUntil time.Time
	sockets             int
	// released offers the port of an own tab to the next viewer. A request, a
	// socket or a renewal takes it back.
	released bool
	ended    bool
}

// New creates the listener. No port is opened before a frame needs it.
func New(options Options) *Listener {
	if options.Now == nil {
		options.Now = time.Now
	}
	if options.Listen == nil {
		options.Listen = net.Listen
	}
	if options.PageLife <= 0 {
		options.PageLife = defaultPageLife
	}
	if options.PreviewIdle <= 0 {
		options.PreviewIdle = defaultPreviewIdle
	}
	if options.Sweep <= 0 {
		options.Sweep = defaultSweep
	}
	if len(options.Ports) > MaxFrames {
		options.Ports = options.Ports[:MaxFrames]
	}
	secret := make([]byte, keyBytes)
	_, _ = rand.Read(secret) // It never fails: the runtime ends the program instead.
	return &Listener{options: options, shareSecret: secret, frames: make(map[string]*frame), busy: make(map[int]bool)}
}

// Open gives a new frame a free display port and returns its address.
func (l *Listener) Open(ctx context.Context, spec Spec) (Frame, error) {
	verifier, ok := api.SessionVerifier(ctx)
	bind := l.options.Sessions != nil && !spec.Internal
	if bind && !ok {
		return Frame{}, connect.NewError(connect.CodeUnauthenticated, auth.ErrNoSession)
	}
	result, err := l.open(ctx, spec, verifier)
	if err != nil || !bind {
		return result, err
	}
	// Publish the frame to EndSession before checking the permit. Its key
	// stays private until the permit and the expiry timer are in place.
	l.mu.Lock()
	f := l.frames[result.ID]
	l.mu.Unlock()
	if f == nil {
		return Frame{}, connect.NewError(connect.CodeUnavailable, errors.New("The frame has ended."))
	}
	if err := l.options.Sessions.WatchFrame(ctx, f.life, l.options.Follower, verifier, func() { l.end(f) }); err != nil {
		l.end(f)
		return Frame{}, connect.NewError(connect.CodeUnauthenticated, auth.ErrNoSession)
	}
	return result, nil
}

func (l *Listener) open(ctx context.Context, spec Spec, verifier auth.Verifier) (Frame, error) {
	if spec.Handler == nil || (spec.Kind != KindPage && spec.Kind != KindPreview && spec.Kind != KindEditor) {
		return Frame{}, errors.New("A frame needs a handler and a kind.")
	}
	onPages := spec.KeyInPath && !spec.Internal
	if len(l.options.Ports) == 0 && !onPages {
		return Frame{}, connect.NewError(connect.CodeUnavailable, errors.New(sentenceNoPorts))
	}
	scheme, host, plain := "http", "", false
	if onPages {
		// The website knows the address at which it reaches the server.
	} else if host, plain = l.pageHost(ctx); !plain {
		var err error
		if loopback, ok := l.loopbackPageHost(ctx); ok {
			scheme, host = "https", loopback
		} else if scheme, host, err = l.displayHost(ctx); err != nil {
			return Frame{}, err
		}
	}
	id, err := store.NewID()
	if err != nil {
		return Frame{}, err
	}
	raw := make([]byte, keyBytes)
	if _, err := rand.Read(raw); err != nil {
		return Frame{}, err
	}
	if onPages && spec.Share != "" {
		mac := hmac.New(sha256.New, l.shareSecret)
		mac.Write(verifier[:])
		mac.Write([]byte(spec.Share))
		raw = mac.Sum(nil)
	}
	f := &frame{
		id: id, key: strings.ToLower(keyEncoding.EncodeToString(raw)), owner: spec.Owner, kind: spec.Kind, ownTab: spec.OwnTab,
		relay:   (spec.Kind == KindPreview || spec.Kind == KindEditor) && !spec.Internal && !spec.OwnTab && !spec.KeyInPath,
		handler: spec.Handler, secure: scheme == "https", keyInPath: spec.KeyInPath, onPages: onPages,
	}
	f.deadline = l.options.Now().Add(l.life(spec.Kind))
	if spec.OwnTab && spec.ExternalBrowser {
		f.externalActiveUntil = f.deadline
	}

	l.mu.Lock()
	defer l.mu.Unlock()
	take := l.takePort
	if onPages {
		take = func() (net.Listener, int, int, error) { return nil, 0, 0, l.admit() }
	}
	listener, slot, index, err := take()
	for err != nil {
		l.mu.Unlock()
		reclaimed := l.reclaim()
		l.mu.Lock()
		if !reclaimed {
			return Frame{}, err
		}
		listener, slot, index, err = take()
	}
	life, cancel := context.WithCancel(context.Background())
	f.life, f.cancel, f.session = life, cancel, verifier
	if onPages {
		l.frames[id] = f
		f.address = pagesPrefix + f.key + "/"
		return Frame{ID: id, URL: f.address, ExpiresAt: f.deadline}, nil
	}
	f.slot = slot
	f.port = listener.Addr().(*net.TCPAddr).Port
	published := f.port
	if plain && index < len(l.options.PlainPorts) {
		published = l.options.PlainPorts[index]
	}
	f.origin = scheme + "://" + net.JoinHostPort(host, strconv.Itoa(published))
	f.server = &http.Server{
		BaseContext:       func(net.Listener) context.Context { return life },
		Handler:           l.serveFrame(f),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       2 * time.Minute,
	}
	l.frames[id] = f
	go func() { _ = f.server.Serve(listener) }()

	address := url.URL{Scheme: scheme, Host: net.JoinHostPort(host, strconv.Itoa(published)), Path: "/",
		RawQuery: keyParameter + "=" + f.key}
	if f.keyInPath {
		address.Path, address.RawQuery = keyPathPrefix+f.key+"/", ""
	}
	f.address = address.String()
	return f.description(), nil
}

// description is read while opening the frame or under its lock during renewal.
func (f *frame) description() Frame {
	result := Frame{ID: f.id, URL: f.address, Port: f.port, ExpiresAt: f.deadline}
	if f.relay {
		path := pagesPrefix + f.key + "/"
		result.RelayPath = &path
	}
	return result
}

// admit refuses a frame above the limit of open frames. The caller holds the lock.
func (l *Listener) admit() error {
	if l.closed {
		return connect.NewError(connect.CodeUnavailable, errors.New(sentenceNoPorts))
	}
	used := 0
	for _, f := range l.frames {
		if !f.isEnded() {
			used++
		}
	}
	if used >= MaxFrames {
		return connect.NewError(connect.CodeResourceExhausted, errors.New(sentencePortsUsed))
	}
	return nil
}

// takePort opens the first free display port and returns its slot and its index among the
// configured ports. The caller holds the lock.
func (l *Listener) takePort() (net.Listener, int, int, error) {
	if err := l.admit(); err != nil {
		return nil, 0, 0, err
	}
	for i, port := range l.options.Ports {
		// A port 0 is a free port of the system, so each of them is its own slot.
		slot := port
		if port == 0 {
			slot = -1 - i
		}
		if l.busy[slot] {
			continue
		}
		listener, err := l.options.Listen("tcp", net.JoinHostPort(l.options.BindHost, strconv.Itoa(port)))
		if err != nil {
			// Something else holds the port, so the next one is tried.
			continue
		}
		l.busy[slot] = true
		return listener, slot, i, nil
	}
	return nil, 0, 0, connect.NewError(connect.CodeResourceExhausted, errors.New(sentencePortsUsed))
}

// pageHost returns the host of a page over plain HTTP that asks for a frame, when a plain frame
// can reach it: through the plain ports of the stack's web server, or at the display port itself
// when no proxy holds TLS on it.
func (l *Listener) pageHost(ctx context.Context) (string, bool) {
	if l.options.PageOrigin == nil || (l.options.HTTPS && len(l.options.PlainPorts) == 0) {
		return "", false
	}
	origin, ok := l.options.PageOrigin(ctx)
	if !ok {
		return "", false
	}
	parsed, err := url.Parse(origin)
	if err != nil || parsed.Scheme != "http" || parsed.Hostname() == "" {
		return "", false
	}
	return parsed.Hostname(), true
}

// loopbackPageHost returns the host of an HTTPS page at a loopback host, when display frames are
// served over HTTPS.
func (l *Listener) loopbackPageHost(ctx context.Context) (string, bool) {
	if l.options.LoopbackPageOrigin == nil || !l.options.HTTPS {
		return "", false
	}
	origin, ok := l.options.LoopbackPageOrigin(ctx)
	if !ok {
		return "", false
	}
	parsed, err := url.Parse(origin)
	if err != nil || parsed.Scheme != "https" || !loopbackHost(parsed.Hostname()) {
		return "", false
	}
	return parsed.Hostname(), true
}

// loopbackHost reports whether a host name names this computer.
func loopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// displayHost returns the scheme and the host of frame addresses.
func (l *Listener) displayHost(ctx context.Context) (string, string, error) {
	address := ""
	if l.options.Address != nil {
		var err error
		if address, err = l.options.Address(ctx); err != nil {
			return "", "", err
		}
	}
	scheme, host := "http", "127.0.0.1"
	parsed, err := url.Parse(address)
	if err == nil && parsed.Hostname() != "" && (parsed.Scheme == "http" || parsed.Scheme == "https") {
		scheme, host = parsed.Scheme, parsed.Hostname()
	}
	if l.options.HTTPS {
		scheme = "https"
	}
	return scheme, host, nil
}

func (l *Listener) life(kind Kind) time.Duration {
	if kind == KindPreview {
		return l.options.PreviewIdle
	}
	return l.options.PageLife
}

// A viewer may renew or release only a frame of its own session.
func (l *Listener) viewerFrame(ctx context.Context, id string) *frame {
	verifier, ok := api.SessionVerifier(ctx)
	if !ok && l.options.Sessions != nil {
		return nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	f := l.frames[id]
	if f == nil || f.session != verifier {
		return nil
	}
	return f
}

// RenewPreview extends a visible page without opening another port.
func (l *Listener) RenewPreview(ctx context.Context, id, owner string) (Frame, bool) {
	return l.renew(ctx, id, owner, KindPreview)
}

// RenewEditor extends a mounted editor without reloading the drawing.
func (l *Listener) RenewEditor(ctx context.Context, id, owner string) (Frame, bool) {
	return l.renew(ctx, id, owner, KindEditor)
}

func (l *Listener) renew(ctx context.Context, id, owner string, kind Kind) (Frame, bool) {
	f := l.viewerFrame(ctx, id)
	if f == nil || f.kind != kind || f.owner != owner {
		return Frame{}, false
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	now := l.options.Now()
	if f.ended || f.expiredLocked(now) {
		return Frame{}, false
	}
	f.deadline, f.released = now.Add(l.life(kind)), false
	return f.description(), true
}

// ReleasePreview ends a viewer's frame. A tab of its own only offers its port.
func (l *Listener) ReleasePreview(ctx context.Context, id string) {
	f := l.viewerFrame(ctx, id)
	if f == nil || f.kind != KindPreview {
		return
	}
	if !f.ownTab {
		l.end(f)
		return
	}
	// The browser cannot tell a closed tab from one that visited an isolated
	// page, such as a sign-in page, and comes back.
	f.mu.Lock()
	f.released = true
	f.mu.Unlock()
}

// reclaim ends the released tab without a socket whose lease ends first. A
// tab that comes back before its end is kept, and the next one is tried.
func (l *Listener) reclaim() bool {
	for {
		l.mu.Lock()
		var oldest *frame
		var ends time.Time
		for _, f := range l.frames {
			f.mu.Lock()
			if f.abandonedLocked() && !f.ended && (oldest == nil || f.deadline.Before(ends)) {
				oldest, ends = f, f.deadline
			}
			f.mu.Unlock()
		}
		l.mu.Unlock()
		if oldest == nil {
			return false
		}
		if l.beforeReclaim != nil {
			l.beforeReclaim(oldest)
		}
		if l.endWhen(oldest, (*frame).abandonedLocked) {
			return true
		}
	}
}

func (f *frame) abandonedLocked() bool { return f.released && f.sockets == 0 }

// ReleasePage retires a recorded page or design editor of this viewer.
func (l *Listener) ReleasePage(ctx context.Context, id string) {
	if f := l.viewerFrame(ctx, id); f != nil && (f.kind == KindPage || f.kind == KindEditor) {
		l.end(f)
	}
}

// Release ends one frame. It reports whether the frame was open.
func (l *Listener) Release(id string) bool {
	l.mu.Lock()
	f := l.frames[id]
	l.mu.Unlock()
	if f == nil {
		return false
	}
	return l.end(f)
}

// HasPreview reports whether a viewer still needs a team's process.
// A desktop heartbeat keeps the port, even after the external tab closed.
func (l *Listener) HasPreview(id string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.options.Now()
	for _, f := range l.frames {
		if f.kind != KindPreview || f.owner != id {
			continue
		}
		f.mu.Lock()
		active := !f.ended && (f.externalActiveUntil.IsZero() || f.sockets != 0 || now.Before(f.externalActiveUntil))
		f.mu.Unlock()
		if active {
			return true
		}
	}
	return false
}

// EndOwner ends every frame of one owner, such as a preview that stopped.
func (l *Listener) EndOwner(owner string) {
	l.endMatching(func(f *frame) bool { return f.owner == owner })
}

// EndSession retires the pages and sockets opened by the departing session.
func (l *Listener) EndSession(verifier auth.Verifier) {
	l.endMatching(func(f *frame) bool { return f.session == verifier })
}

func (l *Listener) endMatching(matches func(*frame) bool) {
	l.mu.Lock()
	var ending []*frame
	for _, f := range l.frames {
		if matches(f) {
			ending = append(ending, f)
		}
	}
	l.mu.Unlock()
	for _, f := range ending {
		l.end(f)
	}
}

// Owner returns the owner of an open frame.
func (l *Listener) Owner(id string) (string, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	f := l.frames[id]
	if f == nil || f.isEnded() {
		return "", false
	}
	return f.owner, true
}

// end closes a frame and its port. It reports whether this call ended it.
func (l *Listener) end(f *frame) bool {
	return l.endWhen(f, func(*frame) bool { return true })
}

// endWhen decides and ends in one step under the frame's lock, so a sign of
// life either comes before the decision or finds the frame ended.
func (l *Listener) endWhen(f *frame, due func(*frame) bool) bool {
	f.mu.Lock()
	if f.ended || !due(f) {
		f.mu.Unlock()
		return false
	}
	f.ended = true
	f.cancel()
	f.mu.Unlock()
	if !f.onPages {
		_ = f.server.Close()
	}
	l.mu.Lock()
	delete(l.frames, f.id)
	if !f.onPages {
		delete(l.busy, f.slot)
	}
	l.mu.Unlock()
	return true
}

// Run ends the frames whose time is up until ctx ends, and then ends every frame.
func (l *Listener) Run(ctx context.Context) {
	ticker := time.NewTicker(l.options.Sweep)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			l.Close()
			return
		case <-ticker.C:
			l.sweep()
		}
	}
}

// sweep ends every frame whose time is up.
func (l *Listener) sweep() {
	now := l.options.Now()
	l.mu.Lock()
	var ending []*frame
	for _, f := range l.frames {
		if f.expired(now) {
			ending = append(ending, f)
		}
	}
	l.mu.Unlock()
	for _, f := range ending {
		l.endWhen(f, func(f *frame) bool { return f.expiredLocked(now) })
	}
}

// Close ends every frame and refuses new ones.
func (l *Listener) Close() {
	l.mu.Lock()
	l.closed = true
	ending := make([]*frame, 0, len(l.frames))
	for _, f := range l.frames {
		ending = append(ending, f)
	}
	l.mu.Unlock()
	for _, f := range ending {
		l.end(f)
	}
}

func (f *frame) isEnded() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.ended
}

func (f *frame) expired(now time.Time) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.expiredLocked(now)
}

func (f *frame) expiredLocked(now time.Time) bool {
	// The socket of a page in its own tab proves that the tab exists, also
	// after the window of Studio that renews it was closed or loaded again.
	return (!f.ownTab || f.sockets == 0) && !now.Before(f.deadline)
}

// touch moves a preview frame's end after a request.
func (f *frame) touch(now time.Time, idle time.Duration) {
	if f.kind != KindPreview {
		return
	}
	f.mu.Lock()
	f.extendActivityLocked(now.Add(idle))
	f.released = false
	f.mu.Unlock()
}

func (f *frame) extendActivityLocked(until time.Time) {
	f.deadline = until
	if !f.externalActiveUntil.IsZero() {
		f.externalActiveUntil = until
	}
}

// pageSandbox gives a recorded page an opaque origin, also in a tab of its own.
const pageSandbox = "sandbox allow-scripts allow-popups allow-forms"

const mockPagePolicy = "default-src 'none'; script-src 'self' 'unsafe-inline'; style-src 'self' 'unsafe-inline'; " +
	"img-src 'self' data: blob:; font-src 'self' data:; media-src 'self' data: blob:; " +
	"frame-src blob: data:; connect-src 'none'; form-action 'none'; base-uri 'none'; webrtc 'block'; " + pageSandbox

// paintedScript tells the website that a page has drawn something. The website cannot look into the
// page, and a page can finish loading long before it draws. It removes itself, and a page in a tab of
// its own has nobody to tell.
const paintedScript = `<script>document.currentScript.remove();if(parent!==window)new PerformanceObserver((list,observer)=>{` +
	`if(list.getEntriesByName("first-contentful-paint").length){observer.disconnect();parent.postMessage("lgtm-frame-painted","*")}` +
	`}).observe({type:"paint",buffered:true})</script>`

// withPaintedScript adds the script to a page: at its end, or before a content policy of the page's
// own, which would refuse the script after it.
func withPaintedScript(page []byte) []byte {
	at, offset := len(page), 0
	for tokens := html.NewTokenizer(bytes.NewReader(page)); tokens.Next() != html.ErrorToken; {
		start := offset
		offset += len(tokens.Raw())
		token := tokens.Token()
		if token.DataAtom == atom.Body {
			break
		}
		if token.DataAtom == atom.Meta && slices.ContainsFunc(token.Attr, func(a html.Attribute) bool {
			return a.Key == "http-equiv" && strings.EqualFold(strings.TrimSpace(a.Val), "content-security-policy")
		}) {
			at = start
			break
		}
	}
	return slices.Concat(page[:at], []byte(paintedScript), page[at:])
}

// CommitPage serves an entry page and its assets from one folder at a fixed commit. Read returns
// the contents of a file inside that commit.
func CommitPage(entry string, read func(context.Context, string) ([]byte, error)) http.Handler {
	folder := path.Dir(entry)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		name := entry
		if r.URL.Path != "/" {
			relative := strings.TrimPrefix(r.URL.Path, "/")
			if !frameFilePath(relative) {
				http.NotFound(w, r)
				return
			}
			name = path.Join(folder, relative)
		}
		data, err := read(r.Context(), name)
		if err != nil {
			if connect.CodeOf(err) == connect.CodeNotFound {
				http.NotFound(w, r)
				return
			}
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		header := w.Header()
		media := mime.TypeByExtension(path.Ext(name))
		if media == "" {
			media = http.DetectContentType(data)
		}
		header.Set("Content-Type", media)
		// Sandboxed modules, stylesheets and fonts are fetched from an
		// opaque origin. A proxy can replace the Origin of a request, so the
		// answer does not depend on it. The key in the address is the pass,
		// and a wildcard never carries credentials.
		// A file of a commit never changes. The browser keeps the files beside a
		// page, and asks for the page itself, so a released address stays closed.
		if ext := path.Ext(name); ext != ".html" && ext != ".htm" {
			header.Set("Access-Control-Allow-Origin", "*")
			header.Set("Cache-Control", "private, max-age=3600, immutable")
		} else {
			header.Set("Cache-Control", "no-store")
			if r.Context().Value(onPagesKey{}) != nil {
				data = withPaintedScript(data)
			}
		}
		header.Set("Content-Security-Policy", mockPagePolicy)
		header.Set("X-Content-Type-Options", "nosniff")
		header.Set("Referrer-Policy", "no-referrer")
		data = compress(r, header, media, data)
		header.Set("Content-Length", strconv.Itoa(len(data)))
		if r.Method == http.MethodGet {
			_, _ = w.Write(data)
		}
	})
}

func frameFilePath(name string) bool {
	if name == "" || strings.ContainsAny(name, "\x00\\") {
		return false
	}
	for element := range strings.SplitSeq(name, "/") {
		if element == "" || element == "." || element == ".." || strings.EqualFold(element, ".git") {
			return false
		}
	}
	return true
}

// EditorPage passes the static editor through the frame port and routes its one design file to
// the server. The editor receives neither cookies nor browser authorization headers.
func EditorPage(upstream *url.URL, filePath string, file http.Handler) http.Handler {
	proxy := &httputil.ReverseProxy{
		Rewrite: func(request *httputil.ProxyRequest) {
			request.SetURL(upstream)
			query := request.Out.URL.Query()
			query.Del("file")
			request.Out.URL.RawQuery = query.Encode()
			request.Out.Header.Del("Cookie")
			request.Out.Header.Del("Authorization")
			request.Out.Header.Del("Referer")
		},
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, _ error) {
			http.Error(w, "The design editor is not available.", http.StatusBadGateway)
		},
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Referrer-Policy", "no-referrer")
		if r.URL.Path == filePath && frameFilePath(strings.TrimPrefix(filePath, "/")) {
			file.ServeHTTP(w, r)
			return
		}
		if strings.HasPrefix(r.URL.Path, "/files/") {
			http.NotFound(w, r)
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		proxy.ServeHTTP(w, r)
	})
}
