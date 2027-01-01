package designsession

import (
	"bufio"
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"sync"

	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/checkout"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/workload"
)

const maxResult = 48 << 10 // Same as OpenPencil's tool adapter.
var errProtocol = errors.New("invalid design worker response")

// ToolError is a bounded editor refusal. The runner screens its text before
// returning it to the agent. Process and protocol errors remain private.
type ToolError string

func (e ToolError) Error() string { return string(e) }

type worker struct {
	key       string
	cmd       *exec.Cmd
	in        io.WriteCloser
	out       *bufio.Reader
	interrupt func()
}

type response struct {
	Layer     string          `json:"layer"`
	Result    json.RawMessage `json:"result"`
	Document  []byte          `json:"document"`
	Error     string          `json:"error"`
	Unchanged bool            `json:"unchanged"`
}

func startWorker(command []string, key string) (*worker, error) {
	dir, err := os.MkdirTemp("", "studio-design-")
	if err != nil {
		return nil, err
	}
	return startWorkerAt(command, key, dir)
}
func startWorkerAt(command []string, key, dir string) (*worker, error) {
	cmd := exec.Command(command[0], command[1:]...)
	cmd.Dir = dir
	cmd.Env = []string{"HOME=" + dir, "XDG_CACHE_HOME=" + dir}
	for _, name := range []string{"PATH", "TMP", "TEMP", "SystemRoot"} {
		if v, ok := os.LookupEnv(name); ok {
			cmd.Env = append(cmd.Env, name+"="+v)
		}
	}
	defer func() {
		if cmd.Process == nil {
			_ = os.RemoveAll(dir)
		}
	}()
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		_ = in.Close()
		return nil, err
	}
	if err = workload.Start(cmd); err != nil {
		return nil, err
	}
	return &worker{
		key: key, cmd: cmd, in: in, out: bufio.NewReader(out),
		interrupt: sync.OnceFunc(func() {
			_ = cmd.Process.Kill()
			_ = in.Close()
			_ = out.Close()
		}),
	}, nil
}

func (w *worker) close() {
	w.interrupt()
	_ = w.cmd.Wait()
	_ = os.RemoveAll(w.cmd.Dir)
}

// Stream the initial snapshot to avoid buffering another base64 copy of up to
// 64 MiB of checkout bytes. Base64 never needs JSON string escaping.
func (w *worker) open(document []byte) error {
	stream := bufio.NewWriterSize(w.in, 32<<10)
	stream.WriteString(`{"op":"open","document":"`)
	encoded := base64.NewEncoder(base64.StdEncoding, stream)
	if _, err := encoded.Write(document); err != nil {
		return err
	}
	if err := encoded.Close(); err != nil {
		return err
	}
	stream.WriteString("\"}\n")
	if err := stream.Flush(); err != nil {
		return err
	}
	_, err := w.receive(false, false)
	return err
}

func (w *worker) call(actor, tool string, arguments json.RawMessage, canSave bool) (response, error) {
	request := map[string]any{
		"op": "call", "actor": actor, "tool": tool, "arguments": arguments, "canSave": canSave,
	}
	encoder := json.NewEncoder(w.in)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(request); err != nil {
		return response{}, errors.New("could not send design tool request")
	}
	return w.receive(true, canSave)
}

func (w *worker) receive(toolCall, canSave bool) (response, error) {
	// A read never needs room for a snapshot. Keep the large line buffer
	// local so idle workers hold only their small buffered pipe readers.
	limit := maxResult + 1024
	if canSave {
		limit += base64.StdEncoding.EncodedLen(checkout.MaxDesignFileBytes)
	}
	line, err := readLine(w.out, limit)
	if err != nil {
		return response{}, err
	}
	var reply response
	if json.Unmarshal(line, &reply) != nil || len(reply.Result) > maxResult || len(reply.Error) > 1024 ||
		(reply.Document != nil && (!canSave || len(reply.Document) == 0 || len(reply.Document) > checkout.MaxDesignFileBytes)) {
		return response{}, errProtocol
	}
	if reply.Error != "" {
		if reply.Document != nil || reply.Result != nil {
			return response{}, errProtocol
		}
		if toolCall && reply.Error == "unsupported" {
			return response{}, ErrUnsupported
		}
		if toolCall {
			return reply, ToolError(reply.Error)
		}
		return response{}, errProtocol
	}
	if reply.Result == nil || reply.Unchanged {
		return response{}, errProtocol
	}
	return reply, nil
}

func readLine(reader *bufio.Reader, limit int) ([]byte, error) {
	var line bytes.Buffer
	for {
		part, err := reader.ReadSlice('\n')
		if len(part) > limit-line.Len() {
			return nil, errors.New("design worker output too large")
		}
		line.Write(part)
		if err == nil {
			return line.Bytes(), nil
		}
		if err != bufio.ErrBufferFull {
			return nil, errors.New("design worker closed the response stream")
		}
	}
}
