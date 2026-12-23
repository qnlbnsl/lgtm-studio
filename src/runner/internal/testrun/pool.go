package testrun

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unicode/utf8"
)

// outputLimit is the most output that a result carries: the last 16 KiB.
const outputLimit = 16 << 10

// processWaitDelay is how long a process's pipes may stay open after it ended, for example held
// by a child that it left behind.
const processWaitDelay = 5 * time.Second

// process is one program that a part runs.
type process struct {
	argv []string
	dir  string
	env  []string
	// limit stops the process when it runs longer. Zero means no limit.
	limit time.Duration
	// loopback restricts the process to local connections (rule 12).
	loopback bool
	// detach leaves the children of the process running after it ended, as a server that the
	// process started.
	detach bool
	// keep is how many bytes of the end of the output the result keeps. Zero means 16 KiB.
	keep int
}

// processResult is how a process ended.
type processResult struct {
	exitCode int
	// signaled says that a signal ended the process.
	signaled bool
	// atLimit says that the runner stopped the process at its limit.
	atLimit bool
	// memoryCap says that the cap of memory of the part ended the process (rule 66).
	memoryCap bool
	output    string
	duration  time.Duration
	// err says that the process could not start.
	err error
}

func (r processResult) failed() bool {
	return r.err != nil || r.signaled || r.exitCode != 0 || r.atLimit || r.memoryCap
}

func (r processResult) failureOutput() string {
	if r.memoryCap {
		return withWords(r.output, memoryCapWords)
	}
	return r.output
}

// launcher starts the processes of a part: inside the scope of the memory cap when the runner
// has one, and with only loopback when the suite asks for it.
type launcher struct {
	peak atomic.Uint64
	cap  *memoryCap
	wrap wrapProcess
	// extraEnv is the environment of the wrappers only, such as the runtime folder that the scope
	// needs to reach the user's service manager. The process itself never sees it.
	extraEnv []string
}

func (l *launcher) run(ctx context.Context, p process) processResult {
	if l != nil && l.wrap != nil {
		wrapped, err := l.wrap(p)
		if err != nil {
			return processResult{exitCode: -1, err: err, output: err.Error()}
		}
		p = wrapped
	}
	argv := p.argv
	env := p.env
	var unit string
	if l != nil && l.cap != nil {
		argv, unit = l.cap.wrap(argv)
		env = append(withoutVariable(env, "DBUS_SESSION_BUS_ADDRESS"), l.extraEnv...)
	}
	// The program is found on the search path of the process, not of the runner.
	program := argv[0]
	if !filepath.IsAbs(program) && !strings.ContainsRune(filepath.ToSlash(program), '/') {
		program = lookPath(program, env)
		if program == "" {
			return processResult{exitCode: -1, err: fmt.Errorf("%w: %s is not on the search path", errNoProgram, argv[0])}
		}
	}
	cmd := exec.Command(program, argv[1:]...)
	cmd.Args[0] = argv[0]
	cmd.Dir, cmd.Env = p.dir, env
	tail := &tailWriter{limit: cmp.Or(p.keep, outputLimit)}
	cmd.Stdout, cmd.Stderr = tail, tail
	cmd.WaitDelay = processWaitDelay
	var capEvents uint64
	if unit != "" {
		capEvents = l.cap.capEvents()
	}
	started := time.Now()
	stopProcess, peakBytes, err := startProcess(cmd, p.detach)
	if err != nil {
		return processResult{exitCode: -1, err: err, duration: time.Since(started)}
	}
	var stopMu sync.Mutex
	atLimit := false
	done := make(chan struct{})
	go func() {
		var timer <-chan time.Time
		if p.limit > 0 {
			t := time.NewTimer(p.limit)
			defer t.Stop()
			timer = t.C
		}
		select {
		case <-done:
		case <-ctx.Done():
			stopProcess()
		case <-timer:
			stopMu.Lock()
			atLimit = true
			stopMu.Unlock()
			stopProcess()
		}
	}()
	err = cmd.Wait()
	if l != nil {
		n := peakBytes()
		for prior := l.peak.Load(); prior < n && !l.peak.CompareAndSwap(prior, n); prior = l.peak.Load() {
		}
	}
	duration := time.Since(started)
	close(done)
	// A process may leave children behind. The part's processes end with the item.
	if !p.detach {
		stopProcess()
	}
	result := processResult{output: tail.String(), duration: duration}
	stopMu.Lock()
	result.atLimit = atLimit
	stopMu.Unlock()
	if state := cmd.ProcessState; state != nil {
		result.exitCode = state.ExitCode()
		if status, ok := state.Sys().(syscall.WaitStatus); ok && status.Signaled() {
			result.signaled = true
		}
	}
	if err != nil && cmd.ProcessState == nil {
		result.err = err
	}
	if unit != "" && l.cap.capEvents() > capEvents {
		killed := l.cap.scopeEndedAtCap(context.WithoutCancel(ctx), unit)
		result.memoryCap = killed && !result.atLimit && ctx.Err() == nil
	}
	return result
}

func withoutVariable(env []string, name string) []string {
	out := make([]string, 0, len(env))
	for _, entry := range env {
		if !strings.HasPrefix(entry, name+"=") {
			out = append(out, entry)
		}
	}
	return out
}

// tailWriter keeps the last bytes written to it.
type tailWriter struct {
	mu    sync.Mutex
	limit int
	buf   []byte
	cut   bool
}

func (w *tailWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	n := len(p)
	if len(p) >= w.limit {
		w.buf = append(w.buf[:0], p[len(p)-w.limit:]...)
		w.cut = true
		return n, nil
	}
	if over := len(w.buf) + len(p) - w.limit; over > 0 {
		w.buf = append(w.buf[:0], w.buf[over:]...)
		w.cut = true
	}
	w.buf = append(w.buf, p...)
	return n, nil
}

// String returns the kept output as text, cut at a character boundary from the start.
func (w *tailWriter) String() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return tailText(string(w.buf), w.limit)
}

// tailText keeps the end of text within limit bytes, cut at a character boundary from the start,
// as valid text without zero bytes.
func tailText(text string, limit int) string {
	text = strings.ReplaceAll(strings.ToValidUTF8(text, "�"), "\x00", "")
	if len(text) <= limit {
		return text
	}
	start := len(text) - limit
	for start < len(text) && !utf8.RuneStart(text[start]) {
		start++
	}
	return text[start:]
}

// itemResult is the result of one item before it becomes a report.
type itemResult struct {
	item     string
	outcome  outcome
	duration time.Duration
	output   string
}

// runPool runs the items with at most slots at a time, each in its own process, in the order
// given, which the caller sorts with the longest expected first. It hands each result to report
// as it ends, from one goroutine at a time, and returns when every started item ended.
func runPool(ctx context.Context, items []string, slots int, runOne func(context.Context, string) itemResult, report func(itemResult)) {
	slots = max(slots, 1)
	var wg sync.WaitGroup
	var reportMu sync.Mutex
	gate := make(chan struct{}, slots)
	for _, item := range items {
		select {
		case <-ctx.Done():
		case gate <- struct{}{}:
		}
		if ctx.Err() != nil {
			break
		}
		wg.Go(func() {
			defer func() { <-gate }()
			result := runOne(ctx, item)
			if ctx.Err() != nil {
				return
			}
			reportMu.Lock()
			defer reportMu.Unlock()
			report(result)
		})
	}
	wg.Wait()
}

var errNoProgram = errors.New("testrun: the program could not start")
