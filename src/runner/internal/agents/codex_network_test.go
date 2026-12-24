package agents

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"
)

func connectCodexNetwork(t *testing.T, port int, request string) net.Conn {
	t.Helper()
	client, err := net.DialTimeout("tcp4", "127.0.0.1:"+strconv.Itoa(port), 3*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })
	_ = client.SetDeadline(time.Now().Add(5 * time.Second))
	if _, err := io.WriteString(client, request); err != nil {
		t.Fatal(err)
	}
	return client
}

func codexNetworkStatus(t *testing.T, client net.Conn) int {
	t.Helper()
	resp, err := http.ReadResponse(bufio.NewReader(client), nil)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode
}

func TestCodexNetworkServices(t *testing.T) {
	t.Parallel()
	for _, target := range []string{"chatgpt.com:443", "api.openai.com:443", "auth.openai.com:443"} {
		t.Run(target, func(t *testing.T) {
			t.Parallel()
			upstream, peer := net.Pipe()
			defer peer.Close()
			_ = peer.SetDeadline(time.Now().Add(5 * time.Second))
			port, stop, err := listenCodexNetwork(func(_ context.Context, network, address string) (net.Conn, error) {
				if network != "tcp" || address != target {
					t.Errorf("dialed %q %q", network, address)
				}
				return upstream, nil
			})
			if err != nil {
				t.Fatal(err)
			}
			defer stop()
			// The first bytes arrive with CONNECT. The rest cross the header limit.
			payload := strings.Repeat("abcd", 4096)
			client := connectCodexNetwork(t, port, "CONNECT "+target+" HTTP/1.1\r\nHost: "+target+"\r\n\r\n"+payload)
			if got := codexNetworkStatus(t, client); got != 200 {
				t.Fatalf("CONNECT returned %d", got)
			}
			buf := make([]byte, len(payload))
			if _, err := io.ReadFull(peer, buf); err != nil || string(buf) != payload {
				t.Fatalf("incorrect forwarded payload, err = %v", err)
			}
			if _, err := io.WriteString(peer, "reply"); err != nil {
				t.Fatal(err)
			}
			if _, err := io.ReadFull(client, buf[:5]); err != nil || string(buf[:5]) != "reply" {
				t.Fatalf("incorrect reply, err = %v", err)
			}
			stop()
			for _, conn := range []net.Conn{peer, client} {
				if _, err := conn.Read(buf); err != io.EOF {
					t.Errorf("read after cleanup = %v, want EOF", err)
				}
			}
		})
	}
}

func TestCodexNetworkRefusesOtherRequests(t *testing.T) {
	t.Parallel()
	port, stop, err := listenCodexNetwork(func(_ context.Context, _, address string) (net.Conn, error) {
		t.Errorf("unexpected dial of %q", address)
		return nil, errors.New("unexpected dial")
	})
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	for _, request := range []string{
		"GET https://chatgpt.com/",
		"CONNECT chatgpt.com",
		"CONNECT chatgpt.com:80",
		"CONNECT chatgpt.com:0443",
		"CONNECT chatgpt.com.example.org:443",
		"CONNECT sub.chatgpt.com:443",
		"CONNECT chatgpt.com@other.example:443",
		"CONNECT other.example@chatgpt.com:443",
		"CONNECT api.openai.com:443/path",
		"CONNECT 127.0.0.1:443",
		"CONNECT [::1]:443",
		"CONNECT example.org:443",
	} {
		client := connectCodexNetwork(t, port, request+" HTTP/1.1\r\nHost: chatgpt.com:443\r\n\r\n")
		if got := codexNetworkStatus(t, client); got != 400 && got != 403 {
			t.Errorf("%q returned %d", request, got)
		}
	}
	for _, header := range []string{"Content-Length: 1", "Transfer-Encoding: chunked", "X-Large: " + strings.Repeat("a", 8<<10)} {
		client := connectCodexNetwork(t, port, "CONNECT chatgpt.com:443 HTTP/1.1\r\n"+header+"\r\n\r\n")
		if got := codexNetworkStatus(t, client); got != 400 {
			t.Errorf("invalid header returned %d", got)
		}
	}
}

func TestCodexNetworkCleanupCancelsDialAndHeaderRead(t *testing.T) {
	t.Parallel()
	dialing := make(chan struct{})
	port, stop, err := listenCodexNetwork(func(ctx context.Context, _, _ string) (net.Conn, error) {
		close(dialing)
		<-ctx.Done()
		return nil, ctx.Err()
	})
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	idle := connectCodexNetwork(t, port, "CONNECT ")
	active := connectCodexNetwork(t, port, "CONNECT chatgpt.com:443 HTTP/1.1\r\n\r\n")
	select {
	case <-dialing:
	case <-time.After(5 * time.Second):
		t.Fatal("dial did not begin")
	}
	stop()
	for _, conn := range []net.Conn{idle, active} {
		if _, err := io.ReadAll(conn); errors.Is(err, os.ErrDeadlineExceeded) {
			t.Error("connection remained open")
		}
	}
}
