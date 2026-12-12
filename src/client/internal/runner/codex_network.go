package runner

import (
	"bufio"
	"context"
	"io"
	"net"
	"net/http"
	"sync"
	"time"
)

// startCodexNetwork gives one restricted Codex launch a loopback port for its
// service connections. Codex still negotiates TLS directly with each service.
func startCodexNetwork() (port int, close func(), err error) {
	dialer := net.Dialer{Timeout: 10 * time.Second}
	return listenCodexNetwork(dialer.DialContext)
}

type codexDial func(context.Context, string, string) (net.Conn, error)

func listenCodexNetwork(dial codexDial) (int, func(), error) {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return 0, nil, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	slots := make(chan struct{}, 32)
	var workers sync.WaitGroup
	workers.Go(func() {
		for {
			client, err := listener.Accept()
			if err != nil {
				if ctx.Err() != nil {
					return
				}
				time.Sleep(10 * time.Millisecond)
				continue
			}
			select {
			case slots <- struct{}{}:
				workers.Go(func() {
					defer func() { <-slots }()
					serveCodexConnection(ctx, client, dial)
				})
			default:
				_ = client.Close()
			}
		}
	})
	return listener.Addr().(*net.TCPAddr).Port, func() {
		cancel()
		_ = listener.Close()
		workers.Wait()
	}, nil
}

func serveCodexConnection(ctx context.Context, client net.Conn, dial codexDial) {
	defer client.Close()
	stop := context.AfterFunc(ctx, func() { _ = client.Close() })
	defer stop()

	_ = client.SetDeadline(time.Now().Add(15 * time.Second))
	reader := bufio.NewReader(io.LimitReader(client, 8<<10))
	req, err := http.ReadRequest(reader)
	if err != nil || req.ProtoMajor != 1 || req.Method != http.MethodConnect || req.ContentLength != 0 {
		_, _ = io.WriteString(client, "HTTP/1.1 400 Bad Request\r\nConnection: close\r\n\r\n")
		return
	}

	// Match the entire request target, including the port. Never dial a name
	// from a header or a parsed URL that may have discarded part of the target.
	switch req.RequestURI {
	case "chatgpt.com:443", "api.openai.com:443", "auth.openai.com:443":
	default:
		_, _ = io.WriteString(client, "HTTP/1.1 403 Forbidden\r\nConnection: close\r\n\r\n")
		return
	}
	upstream, err := dial(ctx, "tcp", req.RequestURI)
	if err != nil {
		_, _ = io.WriteString(client, "HTTP/1.1 502 Bad Gateway\r\nConnection: close\r\n\r\n")
		return
	}
	defer upstream.Close()
	stopUpstream := context.AfterFunc(ctx, func() { _ = upstream.Close() })
	defer stopUpstream()
	if _, err := io.WriteString(client, "HTTP/1.1 200 Connection Established\r\n\r\n"); err != nil {
		return
	}
	deadline := time.Now().Add(time.Hour)
	_ = client.SetDeadline(deadline)
	_ = upstream.SetDeadline(deadline)

	// Drain any bytes read ahead with the headers before continuing past the
	// header limit. Ending either direction also releases the other copy.
	var copies sync.WaitGroup
	forward := func(dst net.Conn, src io.Reader) {
		_, _ = io.Copy(dst, src)
		_ = client.Close()
		_ = upstream.Close()
	}
	copies.Go(func() { forward(upstream, io.MultiReader(reader, client)) })
	forward(client, upstream)
	copies.Wait()
}
