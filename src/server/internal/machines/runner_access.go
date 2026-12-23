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

const runnerPort = "18879"

// RunnerAccess binds a single private address selected on the local server.
// The persisted choice is independent of both the website and the database.
type RunnerAccess struct {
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

func NewRunnerAccess(folder string) *RunnerAccess {
	return &RunnerAccess{
		path: filepath.Join(folder, "runner-access"),
		addresses: func() []string {
			addrs, _ := net.InterfaceAddrs()
			return runnerAddresses(addrs)
		},
		listen:  net.Listen,
		syncDir: syncAccessDir,
	}
}

func runnerAddresses(addrs []net.Addr) []string {
	var addresses []string
	for _, addr := range addrs {
		network, ok := addr.(*net.IPNet)
		if !ok {
			continue
		}
		ip, ok := netip.AddrFromSlice(network.IP)
		if ok && ip.Unmap().IsPrivate() {
			addresses = append(addresses, "https://"+net.JoinHostPort(ip.Unmap().String(), runnerPort))
		}
	}
	slices.Sort(addresses)
	return slices.Compact(addresses)
}

// Start restores only the exact choice. A disconnected interface or a busy port
// leaves Studio usable locally, with the saved choice visible for retry or removal.
func (a *RunnerAccess) Start(ctx context.Context, runnersOnly http.Handler) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !filepath.IsAbs(a.path) || a.handler != nil || a.closed {
		return errAccessState
	}
	a.baseContext, a.handler = ctx, runnersOnly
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
	// opening a cleartext socket. Existing cleartext runners must re-enroll.
	a.upgrade = strings.HasPrefix(address, "http://")
	if a.upgrade {
		address = "https://" + strings.TrimPrefix(address, "http://")
	}
	a.configured = address
	return a.open(address)
}

var (
	errRenameUnsynced      = errors.New("directory sync failed after rename")
	errAccessSavedInactive = errors.New("The runner address was written but is inactive. Access may turn on after restart. Refresh Machines and disable runner access to remove the setting.")
	errAccessOffUnsynced   = errors.New("Runner access is off now, but the setting may return after a crash. Retry disabling runner access.")
	errAccessState         = errors.New("Studio could not read or save the runner access setting.")
	errAccessAddress       = errors.New("Select an available private network address on this computer.")
	errAccessBusy          = errors.New("Studio could not listen at this address. Check the interface and port, then try again.")
)

func (a *RunnerAccess) snapshot() (addresses []string, active, configured string, leaf *x509.Certificate) {
	a.mu.Lock()
	defer a.mu.Unlock()
	addresses = a.addresses()
	if slices.Contains(addresses, a.active) {
		active, leaf = a.active, a.leaf
	}
	return addresses, active, a.configured, leaf
}

func (a *RunnerAccess) set(address string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.closed || a.handler == nil {
		return errAccessState
	}
	if address == "" {
		return a.disable()
	}
	if a.configured != "" && a.configured != address {
		return errors.New("Turn off the existing runner address before selecting another one.")
	}
	return a.open(address)
}

func (a *RunnerAccess) disable() error {
	if err := os.Remove(a.path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return errAccessState
	}
	a.configured, a.upgrade = "", false
	a.stop()
	if err := a.syncDir(a.path); err != nil {
		return errAccessOffUnsynced
	}
	return nil
}

func (a *RunnerAccess) open(address string) error {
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
		if err := a.saveAddress(address); err != nil {
			_ = listener.Close()
			return err
		}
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

func (a *RunnerAccess) saveAddress(address string) error {
	err := a.saveFile(a.path, []byte(address+"\n"))
	if err == nil {
		a.configured, a.upgrade = address, false
		return nil
	}
	if err != errRenameUnsynced {
		return errAccessState
	}
	// The rename succeeded. Preserve an existing preview choice, but
	// roll back a new enable before reporting failure. If removal fails,
	// keep the saved address visible so the owner can disable it.
	a.configured = address
	if a.upgrade {
		return errAccessSavedInactive
	}
	switch a.disable() {
	case nil:
		return errAccessState
	case errAccessOffUnsynced:
		return errAccessOffUnsynced
	default:
		return errAccessSavedInactive
	}
}

func (a *RunnerAccess) saveFile(path string, data []byte) error {
	file, err := os.CreateTemp(filepath.Dir(path), ".runner-access-*")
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
	// A sync failure after rename leaves a visible file. The caller must
	// distinguish this from a failure before publication.
	if err := a.syncDir(path); err != nil {
		return errRenameUnsynced
	}
	return nil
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

func (a *RunnerAccess) stop() {
	if a.server != nil {
		_ = a.server.Close()
		// Serve may not have registered the socket yet when the owner disables access.
		_ = a.listener.Close()
		a.server, a.listener, a.active, a.leaf = nil, nil, "", nil
	}
}

// Shutdown refuses new invitations and drains active calls. The owner calls
// Close after the shared deadline to interrupt any calls still running.
func (a *RunnerAccess) Shutdown(ctx context.Context) error {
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
func (a *RunnerAccess) Close() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.closed = true
	a.stop()
}
