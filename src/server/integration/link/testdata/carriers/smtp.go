package carriers

import (
	"bufio"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"fmt"
	"math/big"
	"net"
	"net/textproto"
	"strings"
	"sync"
	"testing"
	"time"
)

type Mail struct {
	Sender, Recipient, Data string
}

type SMTP struct {
	Host  string
	Port  uint32
	Roots *x509.CertPool

	mu       sync.Mutex
	messages []Mail
	replies  []string
}

func NewSMTP(t testing.TB, implicit bool, username, password string) *SMTP {
	t.Helper()
	host := "127.0.0.1"
	listener, err := net.Listen("tcp", net.JoinHostPort(host, "0"))
	if err != nil {
		t.Fatal(err)
	}
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		listener.Close()
		t.Fatal(err)
	}
	now := time.Now()
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1), NotBefore: now.Add(-time.Minute), NotAfter: now.Add(time.Hour),
		IPAddresses: []net.IP{net.ParseIP(host)}, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, public, private)
	if err != nil {
		listener.Close()
		t.Fatal(err)
	}
	certificate, err := x509.ParseCertificate(der)
	if err != nil {
		listener.Close()
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	roots.AddCert(certificate)
	config := &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: private}}}
	sink := &SMTP{Host: host, Port: uint32(listener.Addr().(*net.TCPAddr).Port), Roots: roots}
	done := make(chan struct{})
	go func() {
		defer close(done)
		var connections sync.WaitGroup
		defer connections.Wait()
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			connections.Go(func() {
				defer conn.Close()
				_ = conn.SetDeadline(time.Now().Add(4 * time.Second))
				sink.serve(conn, config, implicit, username, password)
			})
		}
	}()
	t.Cleanup(func() {
		listener.Close()
		<-done
	})
	return sink
}

// ReplyToData sets the replies to the next completed messages. An empty reply disconnects.
func (s *SMTP) ReplyToData(replies ...string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.replies = append(s.replies, replies...)
}

func (s *SMTP) Mail() []Mail {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Mail(nil), s.messages...)
}

func (s *SMTP) serve(conn net.Conn, config *tls.Config, implicit bool, username, password string) {
	secured := implicit
	if implicit {
		conn = tls.Server(conn, config)
	}
	read := textproto.NewReader(bufio.NewReader(conn))
	reply := func(line string) error {
		_, err := fmt.Fprint(conn, line+"\r\n")
		return err
	}
	if reply("220 smtp.fixture ESMTP") != nil {
		return
	}
	var message Mail
	authorized := false
	for {
		line, err := read.ReadLine()
		if err != nil {
			return
		}
		command, value, _ := strings.Cut(line, " ")
		var answer string
		switch strings.ToUpper(command) {
		case "EHLO":
			answer = "250-smtp.fixture\r\n250 STARTTLS"
			if secured {
				answer = "250-smtp.fixture\r\n250 AUTH PLAIN"
			}
		case "STARTTLS":
			if secured || reply("220 Ready") != nil {
				return
			}
			conn = tls.Server(conn, config)
			read = textproto.NewReader(bufio.NewReader(conn))
			secured = true
			continue
		case "AUTH":
			method, encoded, _ := strings.Cut(value, " ")
			decoded, err := base64.StdEncoding.DecodeString(encoded)
			authorized = secured && method == "PLAIN" && err == nil && string(decoded) == "\x00"+username+"\x00"+password
			answer = "235 Authenticated"
			if !authorized {
				answer = "535 " + password
			}
		case "MAIL":
			if !authorized {
				answer = "530 Authentication required"
				break
			}
			message.Sender = strings.Trim(value, " ")
			answer = "250 Sender accepted"
		case "RCPT":
			message.Recipient = strings.Trim(value, " ")
			answer = "250 Recipient accepted"
		case "DATA":
			if !authorized || reply("354 End with a dot") != nil {
				return
			}
			data, err := read.ReadDotBytes()
			if err != nil {
				return
			}
			message.Data = string(data)
			answer = s.dataReply(message)
			if answer == "" {
				return
			}
		case "QUIT":
			_ = reply("221 Closing")
			return
		default:
			answer = "500 Unsupported"
		}
		if reply(answer) != nil {
			return
		}
	}
}

func (s *SMTP) dataReply(message Mail) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	reply := "250 Accepted"
	if len(s.replies) > 0 {
		reply, s.replies = s.replies[0], s.replies[1:]
	}
	if reply == "" || strings.HasPrefix(reply, "250 ") {
		s.messages = append(s.messages, message)
	}
	return reply
}
