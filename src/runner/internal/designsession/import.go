package designsession

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/checkout"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/workload"
)

const maxImportBytes = 16 << 20

// ErrImportWait means the runner never started the operation.
var ErrImportWait = errors.New("no drawing worker slot available")

// ErrImportSetup is a local storage or launch failure. Repeating or
// splitting an unchanged drawing cannot compensate for it.
var ErrImportSetup = errors.New("cannot prepare drawing worker")

type importReply struct {
	Saved, Check, Spent bool
	Memory              int64
}

func (m *Manager) importCommand(dir, script string) ([]string, error) {
	if m.ImportIssue() != nil {
		return nil, ErrUnsupported
	}
	bundle := filepath.Dir(m.command[len(m.command)-1])
	if !filepath.IsAbs(bundle) {
		return nil, ErrUnsupported
	}
	return []string{m.command[0], "--permission", "--allow-fs-read=" + bundle, "--allow-fs-read=" + dir, "--allow-fs-write=" + dir, "--disallow-code-generation-from-strings", "--max-old-space-size=1280", "--expose-gc", filepath.Join(bundle, script+".mjs")}, nil
}

func step(ctx context.Context, w *worker, command string) (importReply, error) {
	var r importReply
	stop := context.AfterFunc(ctx, w.interrupt)
	defer stop()
	if _, err := io.WriteString(w.in, command+"\n"); err != nil {
		return r, err
	}
	line, err := w.out.ReadSlice('\n')
	if err != nil || json.Unmarshal(line, &r) != nil {
		return r, errProtocol
	}
	return r, ctx.Err()
}
func readPart(path string, limit int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() || st.Size() < 1 || st.Size() > limit {
		return nil, errProtocol
	}
	b := make([]byte, int(st.Size()))
	_, err = io.ReadFull(f, b)
	return b, err
}

// Import shares the file lock with editing. The one import slot covers all
// checkouts and stays reserved through verification and process teardown.
func (m *Manager) Import(ctx context.Context, key string, document, args []byte, save bool) (json.RawMessage, []byte, error) {
	if key == "" || len(document) > checkout.MaxDesignFileBytes || len(args) > maxImportBytes || !json.Valid(args) {
		return nil, nil, errProtocol
	}
	// Keep queueing inside the ten seconds of link overhead. A busy
	// checkout must not spend any of the five-minute execution budget.
	wait, endWait := context.WithTimeoutCause(ctx, 5*time.Second, ErrImportWait)
	defer endWait()
	select {
	case m.importSlot <- struct{}{}:
	case <-wait.Done():
		return nil, nil, context.Cause(wait)
	case <-m.ctx.Done():
		return nil, nil, errClosed
	}
	defer func() { <-m.importSlot }()
	s, err := m.acquire(wait, key)
	if err != nil {
		if context.Cause(wait) == ErrImportWait {
			return nil, nil, ErrImportWait
		}
		return nil, nil, err
	}
	endWait()
	defer m.release(s)
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	stop := context.AfterFunc(m.ctx, cancel)
	defer stop()
	// An idle import worker on another checkout holds a separate drawing.
	// Evict it before allocating this job's working set.
	m.mu.Lock()
	var idle *slot
	for i := range m.slots {
		other := &m.slots[i]
		if other != s && !other.busy && other.importing && m.ctx.Err() == nil {
			if other.timer != nil {
				other.timer.Stop()
			}
			other.busy = true
			m.active.Add(1)
			idle = other
			break
		}
	}
	m.mu.Unlock()
	if idle != nil {
		idle.discard()
		m.release(idle)
	}
	digest := sha256.Sum256(document)
	if s.editor != nil && (!s.importing || s.editor.key != key || s.digest != digest) {
		s.discard()
	}
	keep := false
	dir := ""
	if s.editor != nil {
		dir = s.editor.cmd.Dir
	} else {
		dir, err = os.MkdirTemp("", "studio-import-*")
		if err != nil {
			return nil, nil, ErrImportSetup
		}
		created := dir
		dir, err = filepath.EvalSymlinks(dir)
		if err != nil {
			_ = os.RemoveAll(created)
			return nil, nil, ErrImportSetup
		}
	}
	part := func(name string) string { return filepath.Join(dir, name) }
	defer func() {
		if !keep {
			s.discard()
			_ = os.RemoveAll(dir)
			return
		}
		for _, name := range []string{"arguments.json", "drawn.json", "document.fig", "edited.fig", "check.bin", "result.json"} {
			_ = os.Remove(part(name))
		}
	}()
	open := func(command string) error {
		cmd, e := m.importCommand(dir, "ui-worker")
		if e != nil {
			return ErrImportSetup
		}
		s.editor, e = startWorkerAt(cmd, key, dir)
		if e != nil {
			return ErrImportSetup
		}
		s.importing = true
		_, e = step(ctx, s.editor, command)
		return e
	}
	if s.editor == nil {
		command := "new"
		if len(document) > 0 {
			command = "load"
			if err = os.WriteFile(part("document.fig"), document, 0600); err != nil {
				return nil, nil, ErrImportSetup
			}
		}
		if err = open(command); err != nil {
			return nil, nil, err
		}
	}
	if err = os.WriteFile(part("arguments.json"), args, 0600); err != nil {
		return nil, nil, ErrImportSetup
	}
	reply, err := step(ctx, s.editor, "run")
	if err != nil {
		return nil, nil, err
	}
	var updated []byte
	if reply.Saved {
		if !save {
			return nil, nil, errProtocol
		}
		// Keep the private files, but never trust the graph used for the edit.
		s.editor.interrupt()
		_ = s.editor.cmd.Wait()
		s.editor = nil
		updated, err = readPart(part("edited.fig"), checkout.MaxDesignFileBytes)
		if err != nil {
			return nil, nil, err
		}
		digest = sha256.Sum256(updated)
		if err = open("reopen"); err != nil {
			return nil, nil, err
		}
		reply, err = step(ctx, s.editor, "confirm")
		if err != nil || reply.Saved {
			return nil, nil, errProtocol
		}
	}
	if reply.Check {
		command, e := m.importCommand(dir, "ui-check")
		if e != nil {
			return nil, nil, ErrImportSetup
		}
		cmd := exec.CommandContext(ctx, command[0], command[1:]...)
		cmd.Dir = dir
		cmd.Env = []string{"HOME=" + dir, "XDG_CACHE_HOME=" + dir}
		if e = workload.Start(cmd); e != nil {
			return nil, nil, ErrImportSetup
		}
		if e = cmd.Wait(); e != nil {
			return nil, nil, e
		}
	}
	data, err := readPart(part("result.json"), maxImportBytes)
	if err != nil || !json.Valid(data) || !bytes.HasPrefix(bytes.TrimSpace(data), []byte("{")) {
		return nil, nil, errProtocol
	}
	var problem struct{ Error string }
	if json.Unmarshal(data, &problem) != nil {
		return nil, nil, errProtocol
	}
	if problem.Error != "" {
		if len(problem.Error) > 1024 {
			return nil, nil, errProtocol
		}
		return nil, nil, ToolError(problem.Error)
	}
	if err = ctx.Err(); err != nil {
		return nil, nil, err
	}
	keep = !reply.Spent && reply.Memory > 0 && reply.Memory < 512<<20
	s.digest = digest
	return data, updated, nil
}
