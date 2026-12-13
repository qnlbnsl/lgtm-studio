package machines

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"
)

const clientPort = "18879"

// ClientAccess binds a single private address selected on the local server.
// The persisted choice is independent of both the website and the database.
type ClientAccess struct {
	mu                 sync.Mutex
	path               string
	addresses          func() []string
	syncDir            func(string) error
	listen             func(string, string) (net.Listener, error)
	baseContext        context.Context
	handler            http.Handler
	server             *http.Server
	leaf               *x509.Certificate
	listener           net.Listener
	active, configured string
	upgrade, closed    bool
}

func NewClientAccess(folder string) *ClientAccess {
	return &ClientAccess{
		path: filepath.Join(folder, "client-access"),
		addresses: func() []string {
			addrs, _ := net.InterfaceAddrs()
			return clientAddresses(addrs)
		},
		listen:  net.Listen,
		syncDir: syncAccessDir,
	}
}

func clientAddresses(addrs []net.Addr) []string {
	var addresses []string
	for _, addr := range addrs {
		network, ok := addr.(*net.IPNet)
		if !ok {
			continue
		}
		ip, ok := netip.AddrFromSlice(network.IP)
		if ok && ip.Unmap().IsPrivate() {
			addresses = append(addresses, "https://"+net.JoinHostPort(ip.Unmap().String(), clientPort))
		}
	}
	slices.Sort(addresses)
	return slices.Compact(addresses)
}

// Start restores only the exact choice. A disconnected interface or a busy port
// leaves Studio usable locally, with the saved choice visible for retry or removal.
func (a *ClientAccess) Start(ctx context.Context, clientsOnly http.Handler) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !filepath.IsAbs(a.path) || a.handler != nil || a.closed {
		return errAccessState
	}
	a.baseContext, a.handler = ctx, clientsOnly
	info, err := os.Lstat(a.path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil || !info.Mode().IsRegular() || info.Size() > 128 {
		return errAccessState
	}
	saved, err := os.ReadFile(a.path)
	if err != nil {
		return errAccessState
	}
	address := strings.TrimSuffix(string(saved), "\n")
	if !remoteAddress(address) {
		return errAccessState
	}
	// Upgrade the saved address from the initial preview without ever
	// opening a cleartext socket. Existing cleartext clients must re-enroll.
	a.upgrade = strings.HasPrefix(address, "http://")
	if a.upgrade {
		address = "https://" + strings.TrimPrefix(address, "http://")
	}
	a.configured = address
	return a.open(address)
}

var (
	errAccessState   = errors.New("Studio could not read or save the client access setting.")
	errAccessAddress = errors.New("Select an available private network address on this computer.")
	errAccessBusy    = errors.New("Studio could not listen at this address. Check the interface and port, then try again.")
)

func (a *ClientAccess) snapshot() (addresses []string, active, configured string, leaf *x509.Certificate) {
	a.mu.Lock()
	defer a.mu.Unlock()
	addresses = a.addresses()
	if slices.Contains(addresses, a.active) {
		active, leaf = a.active, a.leaf
	}
	return addresses, active, a.configured, leaf
}

func (a *ClientAccess) set(address string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.closed || a.handler == nil {
		return errAccessState
	}
	if address == "" {
		if err := os.Remove(a.path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return errAccessState
		}
		a.configured, a.upgrade = "", false
		a.stop()
		if err := a.syncDir(a.path); err != nil {
			return errAccessState
		}
		return nil
	}
	if a.configured != "" && a.configured != address {
		return errors.New("Turn off the existing client address before selecting another one.")
	}
	return a.open(address)
}

func (a *ClientAccess) open(address string) error {
	if !strings.HasPrefix(address, "https://") || !slices.Contains(a.addresses(), address) {
		return errAccessAddress
	}
	if a.active == address {
		return nil
	}
	authority := strings.TrimPrefix(address, "https://")
	host, _, err := net.SplitHostPort(authority)
	if err != nil {
		return errAccessAddress
	}
	listener, err := a.listen("tcp", authority)
	if err != nil {
		return errAccessBusy
	}
	// A retry on a configured installation must never replace a missing key.
	save := a.configured == "" || a.upgrade
	cert, err := a.certificate(host, save)
	if err != nil {
		_ = listener.Close()
		return err
	}
	if save {
		if err := a.saveFile(a.path, []byte(address+"\n")); err != nil {
			_ = listener.Close()
			return errAccessState
		}
		a.configured, a.upgrade = address, false
	}
	protocols := new(http.Protocols)
	protocols.SetHTTP1(true)
	protocols.SetHTTP2(true)
	server := &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.TLS == nil || r.Host != authority || (r.TLS.ServerName != "" && r.TLS.ServerName != host) {
				w.WriteHeader(http.StatusMisdirectedRequest)
				return
			}
			a.handler.ServeHTTP(w, r)
		}),
		BaseContext:       func(net.Listener) context.Context { return a.baseContext },
		Protocols:         protocols,
		TLSConfig:         &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{cert}},
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       2 * time.Minute,
		ErrorLog:          log.New(io.Discard, "", 0),
	}
	a.active, a.server, a.listener, a.leaf = address, server, listener, cert.Leaf
	go func() {
		_ = server.ServeTLS(listener, "", "")
		a.mu.Lock()
		defer a.mu.Unlock()
		// Shutdown closes the listener before it finishes draining handlers.
		// Only an unexpected Serve failure should force active connections closed.
		if a.server == server && !a.closed {
			a.stop()
		}
	}()
	return nil
}

func (a *ClientAccess) saveFile(path string, data []byte) error {
	file, err := os.CreateTemp(filepath.Dir(path), ".client-access-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	_, err = file.Write(data)
	if err == nil {
		err = file.Sync()
	}
	closeErr := file.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if err := os.Rename(file.Name(), path); err != nil {
		return err
	}
	// Publish the key durably before writing the address that depends on it.
	return a.syncDir(path)
}

func syncAccessDir(path string) error {
	// As with the local vault, Windows flushes the file before rename but
	// cannot flush a directory handle.
	if runtime.GOOS == "windows" {
		return nil
	}
	dir, err := os.Open(filepath.Dir(path))
	if err != nil {
		return err
	}
	return errors.Join(dir.Sync(), dir.Close())
}

func (a *ClientAccess) stop() {
	if a.server != nil {
		_ = a.server.Close()
		// Serve may not have registered the socket yet when the owner disables access.
		_ = a.listener.Close()
		a.server, a.listener, a.active, a.leaf = nil, nil, "", nil
	}
}

// Shutdown refuses new invitations and drains active calls. The owner calls
// Close after the shared deadline to interrupt any calls still running.
func (a *ClientAccess) Shutdown(ctx context.Context) error {
	a.mu.Lock()
	a.closed = true
	a.active, a.leaf = "", nil
	server := a.server
	a.mu.Unlock()
	if server == nil {
		return nil
	}
	return server.Shutdown(ctx)
}

// Close stops the listener without changing the saved choice for the next launch.
func (a *ClientAccess) Close() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.closed = true
	a.stop()
}
