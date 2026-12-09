package debuglog

// Temporary process producers. Product code can remove this package's installation
// calls without changing its normal loggers or agent protocol.
import (
	"context"
	"errors"
	"io"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"
)

// ProcessConfig is immutable and scoped to one foreground invocation.
type ProcessConfig struct{ HelperConfig }

// ProcessArgs accepts the same flags for the server and client. A destination is
// the opt-in. Supporting environment values alone never enable shipping.
func ProcessArgs(args []string, lookup func(string) (string, bool)) ([]string, *ProcessConfig, error) {
	names := map[string]string{"debug": "LGTM_DEBUG_DESTINATION", "debug-pin": "LGTM_DEBUG_PIN", "debug-credential-file": "LGTM_DEBUG_CREDENTIAL_FILE", "debug-session": "LGTM_DEBUG_SESSION"}
	values := map[string]string{}
	for name, env := range names {
		values[name], _ = lookup(env)
	}
	seen := map[string]bool{}
	var remaining []string
	for _, arg := range args {
		name, value, has := strings.Cut(strings.TrimPrefix(arg, "--"), "=")
		if _, ok := names[name]; strings.HasPrefix(arg, "--debug") {
			if !ok || !has || value == "" || seen[name] {
				return nil, nil, errors.New("invalid or duplicate debug flag")
			}
			seen[name] = true
			values[name] = value
		} else {
			remaining = append(remaining, arg)
		}
	}
	if values["debug"] == "" {
		return remaining, nil, nil
	}
	host, port, err := net.SplitHostPort(values["debug"])
	n, e := strconv.Atoi(port)
	if err != nil || e != nil || n < 1 || n > 65535 || host == "" {
		return nil, nil, errors.New("invalid debug destination")
	}
	if _, err := PinnedClient(values["debug"], values["debug-pin"], false); err != nil {
		return nil, nil, errors.New("invalid debug certificate pin")
	}
	if values["debug-credential-file"] == "" || !validID(values["debug-session"]) {
		return nil, nil, errors.New("debug credential file and session are required")
	}
	return remaining, &ProcessConfig{HelperConfig: HelperConfig{Destination: values["debug"], Pin: values["debug-pin"], CredentialFile: values["debug-credential-file"], Session: values["debug-session"], Build: "development"}}, nil
}

type ProcessProducer struct {
	f       *Forwarder
	process string
	cancel  context.CancelFunc
	done    chan struct{}
	once    sync.Once
}

// StartProcess performs local validation only. Resolution and collector requests
// happen on the sender goroutine and never delay application startup.
func StartProcess(cfg *ProcessConfig, secrets []string) (*ProcessProducer, error) {
	if cfg == nil {
		return nil, nil
	}
	settings := *cfg
	cfg = &settings
	credential, err := ReadCredential(cfg.CredentialFile)
	if err != nil {
		return nil, err
	}
	client, err := PinnedClient(cfg.Destination, cfg.Pin, false)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	p := &ProcessProducer{f: NewForwarder(cfg.Session, cfg.Build), process: RandomID(), cancel: cancel, done: make(chan struct{})}
	p.f.Register(append(secrets, credential))
	go func() {
		defer close(p.done)
		defer client.CloseIdleConnections()
		ticker := time.NewTicker(20 * time.Millisecond)
		defer ticker.Stop()
		next := time.Time{}
		failed := false
		lastSummary := time.Now()
		for {
			select {
			case <-ctx.Done():
				p.f.FlushSources()
				p.f.Revoke()
				until := time.Now().Add(1500 * time.Millisecond)
				for time.Now().Before(until) {
					batch := p.f.Batch(time.Now())
					if len(batch) == 0 {
						break
					}
					if sendBatch(context.Background(), cfg.HelperConfig, p.f, client, credential, batch, nil, until) != nil {
						break
					}
				}
				p.f.Discard()
				return
			case <-ticker.C:
			}
			p.f.Expire(time.Now())
			if time.Since(lastSummary) >= 5*time.Second {
				p.f.Summary()
				lastSummary = time.Now()
			}
			if time.Now().Before(next) {
				continue
			}
			batch := p.f.Batch(time.Now())
			if len(batch) == 0 {
				continue
			}
			if sendBatch(ctx, cfg.HelperConfig, p.f, client, credential, batch, ctx.Done(), time.Now().Add(5*time.Second)) != nil {
				failed = true
				next = time.Now().Add(time.Second)
			} else {
				next = time.Time{}
				if failed {
					p.f.Summary()
					failed = false
				}
			}
		}
	}()
	return p, nil
}

func (p *ProcessProducer) Close() {
	if p == nil {
		return
	}
	p.once.Do(func() { p.cancel(); <-p.done })
}
func (p *ProcessProducer) Register(values []string) bool {
	if p == nil {
		return false
	}
	return p.f.TryRegister(values)
}

func (p *ProcessProducer) Stats() ForwardStats {
	if p == nil {
		return ForwardStats{}
	}
	return p.f.Stats()
}

// Capture preserves one complete logical message, including its ordinary text.
func (p *ProcessProducer) Capture(component, agent, start, text string) {
	if p == nil {
		return
	}
	p.f.TryCapture(Input{Process: p.process, Component: component, Agent: agent, Start: start, MessageID: RandomID(), Message: text, Final: true})
}

// Writer mirrors normal writes. It retains only the bounded matcher suffix and
// never waits for a pipe, network request, acknowledgement, or sender mutex.
func (p *ProcessProducer) Writer(normal io.Writer, component, stream string) io.Writer {
	return p.Stream(normal, component, stream, "", "")
}

// Stream labels an explicit existing process attachment without running it.
func (p *ProcessProducer) Stream(normal io.Writer, component, stream, agent, start string) io.Writer {
	if p == nil {
		return normal
	}
	return &processWriter{normal: normal, p: p, component: component, stream: stream, agent: agent, start: start, message: RandomID()}
}

type processWriter struct {
	normal                     io.Writer
	p                          *ProcessProducer
	component, stream, message string
	agent, start               string
	mu                         sync.Mutex
}

func (w *processWriter) Write(b []byte) (int, error) {
	n, err := w.normal.Write(b)
	if !w.mu.TryLock() {
		w.p.f.contentionChunks.Add(1)
		w.p.f.contentionBytes.Add(uint64(n))
		return n, err
	}
	defer w.mu.Unlock()
	if !w.p.f.mu.TryLock() {
		w.p.f.contentionChunks.Add(1)
		w.p.f.contentionBytes.Add(uint64(n))
		return n, err
	}
	defer w.p.f.mu.Unlock()
	for b = b[:n]; len(b) > 0; {
		size := min(len(b), 128<<10)
		w.p.f.capture(Input{Process: w.p.process, Component: w.component, Agent: w.agent, Start: w.start, Stream: w.stream, MessageID: w.message, Continuous: true, Boundary: b[size-1] == '\n', Message: string(b[:size])})
		b = b[size:]
	}
	return n, err
}
