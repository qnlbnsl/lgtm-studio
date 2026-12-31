package previews

import (
	"errors"
	"net"
	"runtime"
	"strings"
	"syscall"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// Only an import that passes PORT as a shell argument can move. Keep owner
// commands, registered sites and cmd.exe launches on their configured port.
func usesImportPort(req *link.RunPreview) bool {
	if runtime.GOOS == "windows" || req.GetUseRunningSite() || req.GetPort() == 0 || req.GetPort() > 65535 ||
		req.GetComponentPath() == "" && req.GetSourceCommit() == "" {
		return false
	}
	// Accept simple arguments, including --port="$PORT". Avoid interpreting
	// comments, escaped dollars and literal strings as an opt-in.
	// Only the final command launches the site in simple command chains.
	cmd := strings.TrimRight(req.GetCommand(), " ;\t\n")
	cmd = cmd[strings.LastIndexAny(cmd, ";&|\n")+1:]
	var quoted bool
	for _, word := range strings.Fields(cmd) {
		if !quoted && strings.HasPrefix(word, "#") {
			break
		}
		if strings.Count(word, "'")%2 != 0 {
			quoted = !quoted
			continue
		}
		if !quoted {
			switch strings.TrimPrefix(word, "--port=") {
			case "$PORT", "${PORT}", `"$PORT"`, `"${PORT}"`:
				return true
			}
		}
	}
	return false
}

// Hold the loopback binding through setup. An admitted preview may have
// reserved a port but not started listening yet, so check both reservations.
func (r *Runner) reserveImportPort(p *preview) func() {
	addr := &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: int(p.port)}
	for range 16 {
		l, err := net.ListenTCP("tcp4", addr)
		if err != nil && addr.Port == 0 {
			return nil
		}
		addr.Port = 0
		if err != nil {
			continue
		}
		port := uint32(l.Addr().(*net.TCPAddr).Port)
		// A server binding localhost may choose either loopback family.
		// A machine without IPv6 can still run an IPv4 preview.
		v6, err := net.ListenTCP("tcp6", &net.TCPAddr{IP: net.IPv6loopback, Port: int(port)})
		if errors.Is(err, syscall.EADDRINUSE) {
			l.Close()
			continue
		}
		release := func() {
			l.Close()
			if v6 != nil {
				v6.Close()
			}
		}
		r.mu.Lock()
		taken := false
		for _, other := range r.previews {
			if other != p && other.port == port {
				taken = true
				break
			}
		}
		if !taken {
			p.port = port
		}
		r.mu.Unlock()
		if !taken {
			return release
		}
		release()
	}
	return nil
}
