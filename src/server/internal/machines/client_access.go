package machines

import (
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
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
	listen             func(string, string) (net.Listener, error)
	handler            http.Handler
	server             *http.Server
	listener           net.Listener
	active, configured string
	closed             bool
}

func NewClientAccess(folder string) *ClientAccess {
	return &ClientAccess{
		path: filepath.Join(folder, "client-access"),
		addresses: func() []string {
			addrs, _ := net.InterfaceAddrs()
			return clientAddresses(addrs)
		},
		listen: net.Listen,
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
			addresses = append(addresses, "http://"+net.JoinHostPort(ip.Unmap().String(), clientPort))
		}
	}
	slices.Sort(addresses)
	return slices.Compact(addresses)
}

// Start restores only the exact choice. A disconnected interface or a busy port
// leaves Studio usable locally, with the saved choice visible for retry or removal.
func (a *ClientAccess) Start(clientsOnly http.Handler) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !filepath.IsAbs(a.path) || a.handler != nil || a.closed {
		return errAccessState
	}
	a.handler = clientsOnly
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
	a.configured = address
	return a.open(address, false)
}

var (
	errAccessState   = errors.New("Studio could not read or save the client access setting.")
	errAccessAddress = errors.New("Select an available private network address on this computer.")
	errAccessBusy    = errors.New("Studio could not listen at this address. Check the interface and port, then try again.")
)

func (a *ClientAccess) snapshot() (addresses []string, active, configured string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	addresses = a.addresses()
	if slices.Contains(addresses, a.active) {
		active = a.active
	}
	return addresses, active, a.configured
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
		a.configured = ""
		a.stop()
		return nil
	}
	if a.configured != "" && a.configured != address {
		return errors.New("Turn off the existing client address before selecting another one.")
	}
	return a.open(address, true)
}

func (a *ClientAccess) open(address string, save bool) error {
	if !slices.Contains(a.addresses(), address) {
		return errAccessAddress
	}
	if a.active == address {
		return nil
	}
	listener, err := a.listen("tcp", strings.TrimPrefix(address, "http://"))
	if err != nil {
		return errAccessBusy
	}
	if save {
		if err := a.save(address); err != nil {
			_ = listener.Close()
			return errAccessState
		}
		a.configured = address
	}
	protocols := new(http.Protocols)
	protocols.SetHTTP1(true)
	protocols.SetUnencryptedHTTP2(true)
	server := &http.Server{
		Handler: a.handler, Protocols: protocols,
		ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 2 * time.Minute,
		ErrorLog: log.New(io.Discard, "", 0),
	}
	a.active, a.server, a.listener = address, server, listener
	go func() {
		_ = server.Serve(listener)
		a.mu.Lock()
		defer a.mu.Unlock()
		if a.server == server {
			a.stop()
		}
	}()
	return nil
}

func (a *ClientAccess) save(address string) error {
	file, err := os.CreateTemp(filepath.Dir(a.path), ".client-access-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	_, err = file.WriteString(address + "\n")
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
	return os.Rename(file.Name(), a.path)
}

func (a *ClientAccess) stop() {
	if a.server != nil {
		_ = a.server.Close()
		// Serve may not have registered the socket yet when the owner disables access.
		_ = a.listener.Close()
		a.server, a.listener, a.active = nil, nil, ""
	}
}

// Close stops the listener without changing the saved choice for the next launch.
func (a *ClientAccess) Close() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.closed = true
	a.stop()
}
