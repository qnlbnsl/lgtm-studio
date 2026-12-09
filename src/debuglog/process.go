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
	"sync/atomic"
	"time"
)

// The registry enforces MaxSecretBytes for every stored spelling. Percent
// escapes can triple its wire length, so this context covers a secret that
// starts before InputBytes, including an escaped spelling at that boundary.
const MaxSecretBytes = 16 << 10
const CaptureBytes = InputBytes + 3*MaxSecretBytes
const processRawQueueBytes = QueueBytes / 2
const processEncodedQueueBytes = QueueBytes - processRawQueueBytes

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
	f             *Forwarder
	process       string
	cancel        context.CancelFunc
	done          chan struct{}
	once          sync.Once
	input         chan processInput
	inputMu       sync.Mutex
	inputBytes    atomic.Int64
	closed        bool
	stopWork      context.CancelFunc
	shutdownUntil time.Time
}

// Raw input stays inside this process. Only the worker may mask and encode it.
type processInput struct {
	in      Input
	size    int
	prepare func() ([]Input, []string, bool)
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
	workCtx, stopWork := context.WithCancel(context.Background())
	p := &ProcessProducer{f: newForwarder(cfg.Session, cfg.Build, processEncodedQueueBytes), process: RandomID(), cancel: cancel, done: make(chan struct{}), input: make(chan processInput, 256), stopWork: stopWork}
	p.f.stop = workCtx.Done()
	p.f.Register(append(secrets, credential))
	go func() {
		defer close(p.done)
		defer stopWork()
		defer client.CloseIdleConnections()
		ticker := time.NewTicker(20 * time.Millisecond)
		defer ticker.Stop()
		next := time.Time{}
		failed := false
		lastSummary := time.Now()
		for {
			select {
			case item := <-p.input:
				p.consume(workCtx, item)
				continue
			case <-ctx.Done():
				until := p.shutdownUntil
				for len(p.input) > 0 {
					p.consume(workCtx, <-p.input)
				}
				p.f.FlushSources()
				p.f.Summary()
				p.f.Revoke()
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
	p.once.Do(func() {
		p.inputMu.Lock()
		p.closed = true
		p.inputMu.Unlock()
		p.shutdownUntil = time.Now().Add(1500 * time.Millisecond)
		timer := time.AfterFunc(1400*time.Millisecond, p.stopWork)
		defer timer.Stop()
		p.cancel()
		<-p.done
	})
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

// Capture queues a logical message with bounded secret context. The worker
// screens that prefix before applying the marked output limit.
func (p *ProcessProducer) Capture(component, agent, start, text string) {
	if p == nil {
		return
	}
	size := min(len(text), CaptureBytes)
	p.enqueue(size, func() processInput {
		return processInput{in: Input{Component: component, Agent: agent, Start: start, Message: strings.Clone(text[:size]), Final: true, clipped: size < len(text)}}
	})
}

// CaptureLog copies only bounded formatted bytes. Masking and final truncation
// happen in the worker, after the raw queue has charged the copied byte length.
func (p *ProcessProducer) CaptureLog(component, stream string, data []byte) {
	if p == nil {
		return
	}
	size := min(len(data), CaptureBytes)
	p.enqueue(size, func() processInput {
		return processInput{in: Input{Component: component, Stream: stream, Message: string(data[:size]), Final: true, clipped: size < len(data)}}
	})
}

// Writer mirrors normal writes and copies accepted bytes into a bounded local
// queue. Screening, fragment encoding, and transport run only in the worker.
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
	w.p.enqueue(n, func() processInput {
		return processInput{in: Input{Component: w.component, Agent: w.agent, Start: w.start, Stream: w.stream, MessageID: w.message, Continuous: true, Message: string(b[:n])}}
	})
	return n, err
}

func (p *ProcessProducer) lost(size int) {
	p.f.contentionChunks.Add(1)
	p.f.contentionBytes.Add(uint64(size))
}

func (p *ProcessProducer) enqueue(size int, copyInput func() processInput) bool {
	if !p.inputMu.TryLock() {
		p.lost(size)
		return false
	}
	defer p.inputMu.Unlock()
	if p.closed || size < 0 || size > processRawQueueBytes || p.inputBytes.Load()+int64(size) > processRawQueueBytes || len(p.input) == cap(p.input) {
		p.lost(size)
		return false
	}
	item := copyInput()
	item.size = size
	item.in.CapturedNS, _ = monotonicNanos()
	p.inputBytes.Add(int64(size))
	p.input <- item
	return true
}

// CaptureDeferred admits a bounded, privately owned copy of a report. prepare
// runs only in the worker. A false result retries a temporarily busy secret
// snapshot; shutdown counts any input that still cannot be screened as a loss.
// The callback must not block, and size must include all retained report bytes.
func (p *ProcessProducer) CaptureDeferred(size int, copyReport func() func() ([]Input, []string, bool)) bool {
	if p == nil {
		return false
	}
	return p.enqueue(size, func() processInput { return processInput{prepare: copyReport()} })
}

func (p *ProcessProducer) consume(ctx context.Context, item processInput) {
	defer p.inputBytes.Add(-int64(item.size))
	inputs := []Input{item.in}
	if item.prepare != nil {
		for {
			if ctx.Err() != nil {
				p.lost(item.size)
				return
			}
			prepared, secrets, ready := item.prepare()
			if ready {
				p.f.Register(secrets)
				inputs = prepared
				if len(inputs) == 0 {
					p.lost(item.size)
				}
				break
			}
			select {
			case <-ctx.Done():
				p.lost(item.size)
				return
			case <-time.After(time.Millisecond):
			}
		}
	}
	for _, in := range inputs {
		if ctx.Err() != nil {
			p.lost(len(in.Message))
			continue
		}
		in.Process = p.process
		if in.MessageID == "" {
			in.MessageID = RandomID()
		}
		in.CapturedNS = item.in.CapturedNS
		if !in.Continuous {
			in.truncate = true
			if len(in.Message) > CaptureBytes {
				in.Message = in.Message[:CaptureBytes]
				in.clipped = true
			}
			p.f.Capture(in)
			continue
		}
		text := in.Message
		for len(text) > 0 {
			size := min(len(text), 128<<10)
			in.Message = text[:size]
			in.Boundary = text[size-1] == '\n'
			p.f.Capture(in)
			text = text[size:]
		}
	}
}
