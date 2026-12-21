package serve

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	capture "github.com/qnlbnsl/lgtm-studio/tools/ui-capture"
)

// Route all browser requests back through the same managed preview as the
// review browser. The page cannot supply an address, preview ID or program.
type uiExchange struct{ Previews }

func (p uiExchange) Exchange(ctx context.Context, req *link.HttpExchange, body []byte) (*link.HttpResponseHead, io.ReadCloser, *link.CallError) {
	refused := func(detail string) (*link.HttpResponseHead, io.ReadCloser, *link.CallError) {
		return nil, nil, &link.CallError{Kind: link.CallErrorKind_CALL_ERROR_KIND_OTHER, Detail: detail}
	}
	if req.DevelopmentSite != nil || (req.Capture != nil) == req.CompareUi || (req.Capture != nil && (req.PreviewId == "" || len(body) != 0)) || (req.CompareUi && !json.Valid(body)) {
		return refused("The capture request is invalid.")
	}
	ctx, cancel := context.WithTimeout(ctx, 40*time.Second)
	defer cancel()
	job := struct {
		Capture *link.UiPageScript `json:"capture,omitempty"`
		Compare json.RawMessage    `json:"compare,omitempty"`
	}{req.Capture, body}
	data, err := p.execute(ctx, req.PreviewId, job)
	if err != nil {
		return refused(err.Error())
	}
	return &link.HttpResponseHead{Status: 200}, io.NopCloser(bytes.NewReader(data)), nil
}

type uiPacket struct {
	Method  string
	Target  string
	Headers map[string]string
	Result  json.RawMessage
	Failure bool
	Runtime bool
}
type uiResource struct {
	Status  uint32            `json:"status"`
	Headers map[string]string `json:"headers"`
	Body    []byte            `json:"body"`
}

func (p uiExchange) resource(ctx context.Context, id string, msg uiPacket) uiResource {
	if id == "" || (msg.Method != "GET" && msg.Method != "HEAD") || !strings.HasPrefix(msg.Target, "/") || strings.HasPrefix(msg.Target, "//") {
		return uiResource{}
	}
	req := &link.HttpExchange{PreviewId: id, Method: msg.Method, Target: msg.Target}
	for k, v := range msg.Headers {
		switch strings.ToLower(k) {
		case "accept", "accept-language", "content-type", "cookie", "range":
			req.Headers = append(req.Headers, &link.HttpHeader{Name: k, Value: v})
		}
	}
	head, reader, refusal := p.Previews.Exchange(ctx, req, nil)
	if refusal != nil {
		return uiResource{}
	}
	defer reader.Close()
	data, err := io.ReadAll(io.LimitReader(reader, maxResponseBody+1))
	if err != nil || len(data) > maxResponseBody {
		return uiResource{}
	}
	headers := map[string]string{}
	for _, field := range head.Headers {
		switch k := strings.ToLower(field.Name); k {
		case "content-type", "location", "set-cookie", "content-range", "access-control-allow-origin", "content-security-policy":
			headers[k] = field.Value
		}
	}
	return uiResource{head.Status, headers, data}
}

var (
	errUIRuntime    = errors.New("The machine needs Node, @playwright/test 1.64.1 and Chromium for interface capture. LGTM_UI_NODE_MODULES names the trusted dependency directory.")
	errUICapture    = errors.New("The managed preview could not be captured. Check its sample data, route and selectors.")
	errUIComparison = errors.New("The interface renders could not be compared.")
)

// CheckUIRuntime checks the pinned modules and Chromium without opening a browser.
func CheckUIRuntime(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	data, err := (uiExchange{}).execute(ctx, "", map[string]bool{"probe": true})
	if err != nil || string(data) != "true" {
		return errUIRuntime
	}
	return nil
}

func (p uiExchange) execute(ctx context.Context, id string, job any) (json.RawMessage, error) {
	// Never load Node packages from the project being imported.
	node, browsers := "node", os.Getenv("PLAYWRIGHT_BROWSERS_PATH")
	dependencies := os.Getenv("LGTM_UI_NODE_MODULES")
	if dependencies == "" {
		exe, err := os.Executable()
		if err != nil {
			return nil, errUIRuntime
		}
		runtime := filepath.Join(filepath.Dir(exe), "lgtm-ui")
		dependencies = filepath.Join(runtime, "node_modules")
		browsers = filepath.Join(runtime, "browsers")
		candidate := filepath.Join(runtime, "node")
		if _, err := os.Stat(candidate); err == nil {
			node = candidate
		}
	}
	if !filepath.IsAbs(dependencies) {
		return nil, errUIRuntime
	}
	var pkg struct{ Version string }
	meta, err := os.ReadFile(filepath.Join(dependencies, "@playwright", "test", "package.json"))
	if err != nil || json.Unmarshal(meta, &pkg) != nil || pkg.Version != "1.64.1" {
		return nil, errUIRuntime
	}
	dir, err := os.MkdirTemp("", "studio-ui-")
	if err != nil {
		return nil, errUIRuntime
	}
	defer os.RemoveAll(dir)
	if err = os.CopyFS(dir, capture.Files); err != nil {
		return nil, errUIRuntime
	}
	cmd := exec.CommandContext(ctx, node, "studio.mjs")
	cmd.Dir = dir
	cmd.Env = []string{"NODE_PATH=" + dependencies}
	for _, name := range []string{"PATH", "HOME", "USERPROFILE", "SystemRoot", "TEMP", "TMP", "XDG_CACHE_HOME"} {
		if v, ok := os.LookupEnv(name); ok {
			cmd.Env = append(cmd.Env, name+"="+v)
		}
	}
	if browsers != "" {
		cmd.Env = append(cmd.Env, "PLAYWRIGHT_BROWSERS_PATH="+browsers)
	}
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, errUIRuntime
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, errUIRuntime
	}
	if err = cmd.Start(); err != nil {
		return nil, errUIRuntime
	}
	defer func() { in.Close(); _ = cmd.Process.Kill(); _ = cmd.Wait() }()
	writer := json.NewEncoder(in)
	if err = writer.Encode(job); err != nil {
		return nil, errUIRuntime
	}
	scanner := bufio.NewScanner(out)
	scanner.Buffer(nil, maxResponseBody)
	for i := 0; i < 1024 && scanner.Scan(); i++ {
		var msg uiPacket
		if json.Unmarshal(scanner.Bytes(), &msg) != nil {
			return nil, errUIRuntime
		}
		if msg.Runtime {
			return nil, errUIRuntime
		}
		if msg.Failure {
			if id == "" {
				return nil, errUIComparison
			}
			return nil, errUICapture
		}
		if msg.Result != nil {
			return msg.Result, nil
		}
		if err = writer.Encode(p.resource(ctx, id, msg)); err != nil {
			break
		}
	}
	return nil, errUIRuntime
}
