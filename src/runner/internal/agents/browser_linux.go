package agents

import (
	"bufio"
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// Exchange handles only a read from a development server launched by the
// selected live start. An arbitrary listener on the runner is never enough.
func (g *Generator) Exchange(ctx context.Context, req *linkv1.HttpExchange, body []byte) (*linkv1.HttpResponseHead, io.ReadCloser, *linkv1.CallError) {
	denied := &linkv1.CallError{Kind: linkv1.CallErrorKind_CALL_ERROR_KIND_NOT_FOUND}
	site := req.GetDevelopmentSite()
	r := g.current.Load()
	if site == nil || site.AgentId == "" || site.StartId == "" || site.Port < 1024 || site.Port > 65535 || r == nil ||
		req.PreviewId != "" || req.Method != "GET" || len(req.Headers) != 0 || len(body) != 0 ||
		len(req.Target) > 8192 || !strings.HasPrefix(req.Target, "/") || strings.HasPrefix(req.Target, "//") ||
		strings.ContainsAny(req.Target, "#\\\r\n\x00") {
		return nil, nil, denied
	}
	r.mu.Lock()
	lead := r.leads[site.StartId]
	current := lead != nil && lead.agent == site.AgentId && lead.held && !r.closing
	r.mu.Unlock()
	if !current {
		return nil, nil, denied
	}

	record, err := readGuardJournal(r.journalPath(site.StartId))
	if err != nil || record.AgentID != site.AgentId || record.StartID != site.StartId ||
		record.GroupGone || record.GlobalChatID != "" || record.CheckoutPath == "" {
		return nil, nil, denied
	}
	root, start, boot := record.GuardPID, record.GuardStartTime, record.BootIdentity
	if record.Phase == guardKept {
		root, start, boot = record.KeeperPID, record.KeeperStartTime, record.KeeperBoot
	}
	currentBoot, err := nativeGuardBoot()
	if err != nil || boot != currentBoot || root <= 1 || start == 0 {
		return nil, nil, denied
	}
	port := int(site.Port)
	address := "127.0.0.1:" + strconv.Itoa(port)
	scheme := "http"
	if site.Tls {
		scheme = "https"
	}
	outgoing, err := http.NewRequestWithContext(ctx, http.MethodGet, scheme+"://"+address+req.Target, nil)
	if err != nil || outgoing.URL.Host != address {
		return nil, nil, denied
	}

	// Each request uses a fresh, fixed connection. No system proxy, ambient
	// cookies, credentials, redirect handling, pooled sockets or global TLS
	// changes. For self-signed development sites the server identity is the
	// verified accepted socket, not the machine's certificate trust store.
	transport := &http.Transport{DisableKeepAlives: true, MaxResponseHeaderBytes: 64 << 10,
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return dialAgentSite(ctx, root, start, port)
		},
		TLSClientConfig: &tls.Config{InsecureSkipVerify: true, MinVersion: tls.VersionTLS12}, // #nosec G402 -- see socket identity check above.
	}
	response, err := transport.RoundTrip(outgoing)
	if err != nil {
		return nil, nil, denied
	}
	if response.StatusCode < 200 || response.ContentLength > 8<<20 {
		response.Body.Close()
		return nil, nil, denied
	}
	head := &linkv1.HttpResponseHead{Status: uint32(response.StatusCode)}
	for _, name := range []string{"Content-Type", "Location"} {
		if value := response.Header.Get(name); value != "" && len(value) <= 8192 {
			head.Headers = append(head.Headers, &linkv1.HttpHeader{Name: name, Value: value})
		}
	}
	return head, response.Body, nil
}

// Check the listener before dialing and the peer's accepted socket before
// writing even a TLS handshake. A listener could be replaced between either
// check. Once connected the socket cannot be reassigned by rebinding a port.
func dialAgentSite(ctx context.Context, root int, start uint64, port int) (net.Conn, error) {
	if !ownsBrowserSocket(ctx, root, start, port, 0) {
		return nil, errGuardUnproved
	}
	conn, err := (&net.Dialer{Timeout: time.Second}).DialContext(ctx, "tcp4", "127.0.0.1:"+strconv.Itoa(port))
	if err != nil {
		return nil, err
	}
	peer := conn.LocalAddr().(*net.TCPAddr).Port
	deadline := time.Now().Add(time.Second)
	for ctx.Err() == nil && time.Now().Before(deadline) {
		if ownsBrowserSocket(ctx, root, start, port, peer) {
			return conn, nil
		}
		time.Sleep(15 * time.Millisecond)
	}
	conn.Close()
	return nil, errGuardUnproved
}

func ownsBrowserSocket(ctx context.Context, root int, start uint64, port, peer int) bool {
	socket := browserSocket(port, peer)
	if socket == "" {
		return false
	}
	// Walk the process tree from the journaled supervisor. Shell scripts can
	// start a new process group, so a group number alone is insufficient.
	type child struct{ pid, parent int }
	todo := []child{{root, 0}}
	for visited := 0; len(todo) > 0 && visited < 512 && ctx.Err() == nil; visited++ {
		next := todo[0]
		todo = todo[1:]
		pid := next.pid
		proc, err := nativeGuardProcess(pid)
		if err != nil || proc.exited || pid == root && proc.start != start || pid != root && proc.parent != next.parent {
			continue
		}
		base := "/proc/" + strconv.Itoa(pid)
		fds, _ := os.ReadDir(base + "/fd")
		for _, fd := range fds {
			link, err := os.Readlink(base + "/fd/" + fd.Name())
			if err == nil && link == socket {
				// Recheck the chain after looking up the descriptor.
				for parent := pid; parent > 1; {
					identity, err := nativeGuardProcess(parent)
					if err != nil || identity.exited || identity.start < start {
						return false
					}
					if parent == root {
						return identity.start == start
					}
					parent = identity.parent
				}
				return false
			}
		}
		tasks, _ := os.ReadDir(base + "/task")
		for _, task := range tasks {
			ids, _ := os.ReadFile(base + "/task/" + task.Name() + "/children")
			for _, id := range strings.Fields(string(ids)) {
				if childPID, err := strconv.Atoi(id); err == nil && len(todo) < 512 {
					todo = append(todo, child{childPID, pid})
				}
			}
		}
	}
	return false
}

// /proc/net/tcp represents addresses in native byte order. Match only the
// IPv4 loopback address and never a wildcard or an external interface.
func browserSocket(port, peer int) string {
	f, err := os.Open("/proc/net/tcp")
	if err != nil {
		return ""
	}
	defer f.Close()
	local := fmt.Sprintf("0100007F:%04X", port)
	remote, state := "00000000:0000", "0A"
	if peer != 0 {
		remote, state = fmt.Sprintf("0100007F:%04X", peer), "01"
	}
	lines := bufio.NewScanner(f)
	for lines.Scan() {
		fields := strings.Fields(lines.Text())
		if len(fields) > 9 && fields[1] == local && fields[2] == remote && fields[3] == state && fields[9] != "0" {
			return "socket:[" + fields[9] + "]"
		}
	}
	return ""
}
