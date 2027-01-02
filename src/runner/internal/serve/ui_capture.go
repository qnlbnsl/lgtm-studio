package serve

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode/utf16"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/repositoryimport"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/workload"
	capture "github.com/qnlbnsl/lgtm-studio/tools/ui-capture"
	"google.golang.org/protobuf/proto"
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
	if req.Capture != nil && !repositoryimport.ValidScript(req.ComponentCapture, req.Capture) {
		return refused("The capture script is invalid for the assigned preview root.")
	}
	ctx, cancel := context.WithTimeout(ctx, 40*time.Second)
	defer cancel()
	job := uiJob{Capture: req.Capture, Compare: body, LinkClick: req.LinkClick}
	if len(req.Inventory) > 0 || req.ItemKey != "" {
		if req.Capture == nil || req.LinkClick != "" || req.ItemKey == "" || len(req.Inventory) == 0 {
			return refused("The component inventory does not match the capture request.")
		}
		job.Resolve = true
		job.request = req
		if len(req.Capture.Instances) > 0 && req.Capture.Instances[0].Path != "" {
			// Recompute a saved script from today's authorized catalog. Only
			// explicit mappings can act as hints. Prior automatic decisions
			// cannot vouch for themselves or hide newly available components.
			job.request = &link.HttpExchange{Capture: repositoryimport.ReplayHints(req.Capture), ItemKey: req.ItemKey, ComponentCapture: req.ComponentCapture, Inventory: req.Inventory}
			job.prior = req.Capture
		}
		job.Capture = proto.CloneOf(job.request.Capture)
		job.Capture.Observe = true
	}
	var packet uiPacket
	var err error
	if req.CompareUi {
		packet, err = comparePicture(ctx, job)
	} else {
		if provider, ok := p.Previews.(interface{ ManagedCheckout(string) (string, string) }); ok {
			if dir, component := provider.ManagedCheckout(req.PreviewId); filepath.IsAbs(dir) {
				prefix := strings.TrimSuffix(filepath.ToSlash(dir), "/") + "/"
				sum := sha256.Sum256([]byte(prefix))
				job.Checkout = &checkoutPrefix{Length: len(utf16.Encode([]rune(prefix))), Digest: hex.EncodeToString(sum[:]), Component: component}
			}
		}
		job.Priority = repositoryimport.CapturePriority(req)
		packet, err = p.execute(ctx, req.PreviewId, job)
	}
	if err != nil && errors.Is(ctx.Err(), context.DeadlineExceeded) {
		err = errUISlow
	}
	if err != nil {
		return refused(err.Error())
	}
	if req.Capture.GetObserve() && !job.Resolve && req.LinkClick == "" {
		if _, err := repositoryimport.Observations(packet.Result); err != nil {
			return refused("The captured occurrences do not match the editable layers.")
		}
	}
	head := &link.HttpResponseHead{Status: 200}
	if len(packet.Comparator) == 64 {
		head.Headers = []*link.HttpHeader{{Name: "X-Studio-Comparator", Value: packet.Comparator}}
	}
	return head, io.NopCloser(bytes.NewReader(packet.Result)), nil
}

// A preview may expose absolute debug paths. Identify only its own checkout
// prefix, in JavaScript string units, without sending local paths to the page.
type checkoutPrefix struct {
	Component string `json:"component,omitempty"`
	Length    int    `json:"length"`
	Digest    string `json:"digest"`
}

// The browser may prioritize observed tokens by digest. The inventory
// and the authority to bind a component stay with the runner.
type uiJob struct {
	Priority  []string        `json:"priority,omitempty"`
	Checkout  *checkoutPrefix `json:"checkout,omitempty"`
	prior     *link.UiPageScript
	Capture   *link.UiPageScript `json:"capture,omitempty"`
	Compare   json.RawMessage    `json:"compare,omitempty"`
	LinkClick string             `json:"linkClick,omitempty"`
	Resolve   bool               `json:"resolve,omitempty"`
	request   *link.HttpExchange
}

type uiPacket struct {
	NextDebug  string
	Inventory  json.RawMessage
	Comparator string
	Method     string
	Target     string
	Headers    map[string]string
	Result     json.RawMessage
	Failure    bool
	Runtime    string
	Library    string
	TooLarge   bool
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
	errUIRuntime = errors.New("The interface capture runtime could not start. Check the runner installation and temporary folder.")
	// ErrUIBusy says nothing about the installation. A capture can work although the check gave up.
	ErrUIBusy       = errors.New("The interface capture check ran out of time. The runner checks again in a minute.")
	errUISlow       = errors.New("The interface capture ran out of time. The machine may be busy. Try the capture again.")
	errUINode       = errors.New("Interface capture needs a working Node.js executable. Install Node.js and npm and rerun the runner installer.")
	errUIPackage    = errors.New("Interface capture needs @playwright/test 1.64.1. Rerun the runner installer with Node.js and npm or check LGTM_UI_NODE_MODULES.")
	errUIBrowser    = errors.New("The Playwright Chromium executable is missing or cannot run. Rerun the runner installer to install Chromium.")
	errUISandbox    = errors.New("Chromium could not start its sandbox. Install a system Chromium with a working sandbox or allow user namespaces for the capture browser in AppArmor.")
	errUISize       = errors.New("The full page exceeds the capture limit of 4096 pixels wide, 16384 pixels tall or 8,388,608 pixels in total. Use a shorter or narrower sample page.")
	errUICapture    = errors.New("The managed preview could not be captured. Check its sample data, route and selectors.")
	errUIComparison = errors.New("The interface renders could not be compared.")
)

const uiProbeTimeout = 5 * time.Second

// CheckUIRuntime opens the same sandboxed browser as capture without loading a page.
func CheckUIRuntime(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, uiProbeTimeout)
	defer cancel()
	data, err := (uiExchange{}).execute(ctx, "", map[string]bool{"probe": true})
	if err != nil && errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return ErrUIBusy
	}
	if err != nil {
		return err
	}
	if string(data.Result) != "true" {
		return errUIRuntime
	}
	return nil
}

type uiProcess struct {
	writer  *json.Encoder
	scanner *bufio.Scanner
	close   func()
}

func (p uiExchange) execute(ctx context.Context, id string, job any) (uiPacket, error) {
	process, err := startUIProcess()
	if err != nil {
		return uiPacket{}, err
	}
	defer process.close()
	return process.exchange(ctx, p, id, job)
}

// Only comparison processes can be reused. Each comparison consumes one
// line and produces one reply. A timeout discards the entire process.
type comparisonRequest struct {
	ctx      context.Context
	job      any
	done     chan struct{}
	response uiPacket
	err      error
}

var comparisons = make(chan *comparisonRequest)
var comparisonSlots = make(chan struct{}, 2)

func comparePicture(ctx context.Context, job any) (uiPacket, error) {
	r := &comparisonRequest{ctx: ctx, job: job, done: make(chan struct{})}
	select {
	case comparisons <- r:
	default:
		select {
		case <-ctx.Done():
			return uiPacket{}, errUISlow
		case comparisons <- r:
		case comparisonSlots <- struct{}{}:
			go serveComparisons(r)
		}
	}
	select {
	case <-ctx.Done():
		return uiPacket{}, errUISlow
	case <-r.done:
		return r.response, r.err
	}
}

func serveComparisons(r *comparisonRequest) {
	defer func() { <-comparisonSlots }()
	process, err := startUIProcess()
	if err != nil {
		r.err = err
		close(r.done)
		return
	}
	defer process.close()
	for n := 1; ; n++ {
		r.response, r.err = process.exchange(r.ctx, uiExchange{}, "", r.job)
		close(r.done)
		if r.err != nil || n >= 32 {
			return
		}
		select {
		case r = <-comparisons:
		case <-time.After(time.Second):
			return
		}
	}
}

func startUIProcess() (*uiProcess, error) {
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
	if _, err := exec.LookPath(node); err != nil {
		return nil, errUINode
	}
	if !filepath.IsAbs(dependencies) {
		return nil, errUIPackage
	}
	var pkg struct{ Version string }
	meta, err := os.ReadFile(filepath.Join(dependencies, "@playwright", "test", "package.json"))
	if err != nil || json.Unmarshal(meta, &pkg) != nil || pkg.Version != "1.64.1" {
		return nil, errUIPackage
	}
	dir, err := os.MkdirTemp("", "studio-ui-")
	if err != nil {
		return nil, errUIRuntime
	}
	started := false
	defer func() {
		if !started {
			os.RemoveAll(dir)
		}
	}()
	if err = os.CopyFS(dir, capture.Files); err != nil {
		return nil, errUIRuntime
	}
	cmd := exec.Command(node, "studio.mjs")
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
	out, output := io.Pipe()
	cmd.Stdout = output
	prepareCapture(cmd)
	if err = workload.Start(cmd); err != nil {
		return nil, errUINode
	}
	ended := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		output.Close()
		close(ended)
	}()
	started = true
	scanner := bufio.NewScanner(out)
	scanner.Buffer(nil, maxResponseBody)
	return &uiProcess{json.NewEncoder(in), scanner, sync.OnceFunc(func() {
		in.Close()
		out.Close()
		endCapture(cmd, ended)
		os.RemoveAll(dir)
	})}, nil
}

func (proc *uiProcess) exchange(ctx context.Context, p uiExchange, id string, job any) (uiPacket, error) {
	stop := context.AfterFunc(ctx, proc.close)
	defer stop()
	writer, scanner := proc.writer, proc.scanner
	if err := writer.Encode(job); err != nil {
		return uiPacket{}, errUIRuntime
	}
	request, _ := job.(uiJob)
	waiting := request.Resolve
	var debugID string
	var err error
	for i := 0; i < 1024 && scanner.Scan(); i++ {
		var msg uiPacket
		if json.Unmarshal(scanner.Bytes(), &msg) != nil {
			return uiPacket{}, errUIRuntime
		}
		if msg.TooLarge {
			return uiPacket{}, errUISize
		}
		switch msg.Runtime {
		case "package":
			return uiPacket{}, errUIPackage
		case "browser":
			return uiPacket{}, errUIBrowser
		case "sandbox":
			return uiPacket{}, errUISandbox
		case "libraries":
			missing := "system libraries"
			if msg.Library != "" {
				missing = msg.Library
			}
			return uiPacket{}, errors.New("Chromium needs " + missing + ". Install the Playwright system dependencies for Chromium and rerun the runner installer.")
		case "launch":
			return uiPacket{}, errors.New("Chromium is installed but could not launch. Check the browser installation and execution permissions.")
		}
		if msg.Failure {
			if id == "" {
				return uiPacket{}, errUIComparison
			}
			return uiPacket{}, errUICapture
		}
		if msg.Inventory != nil {
			if !waiting || msg.Result != nil {
				return uiPacket{}, errUIRuntime
			}
			plan, e := repositoryimport.ResolveCapture(request.request, msg.Inventory)
			if e != nil {
				return uiPacket{}, errors.New("The captured occurrences do not match the checked component inventory.")
			}
			if request.prior != nil {
				repositoryimport.RestoreOverrides(request.prior, plan.Script)
			}
			if writer.Encode(plan) != nil {
				return uiPacket{}, errUIRuntime
			}
			waiting = false
			continue
		}
		if msg.Result != nil {
			if waiting {
				return uiPacket{}, errUIRuntime
			}
			return msg, nil
		}
		if msg.NextDebug != "" {
			var chunks [][]byte
			if debugID == msg.NextDebug {
				debugID = ""
				chunks = p.nextDebug(ctx, id, msg.NextDebug)
			}
			if err = writer.Encode(map[string]any{"debugChunks": chunks}); err != nil {
				break
			}
			continue
		}
		resource := p.resource(ctx, id, msg)
		if request.Checkout != nil && resource.Status == 200 && strings.HasPrefix(resource.Headers["content-type"], "text/html") {
			debugID = ""
			if match := nextBootstrap.FindSubmatch(resource.Body[:min(len(resource.Body), 512<<10)]); match != nil {
				debugID = string(match[1])
			}
		}
		if err = writer.Encode(resource); err != nil {
			break
		}
	}
	return uiPacket{}, errUIRuntime
}
