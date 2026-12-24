package agents

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/creack/pty"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/registryhome"
)

type registryLogin struct {
	verifyStage webv1.RegistryCheckFailure
	d           describer
	launch      adapterLaunch
	relay       signInRelay
	attempt     *signInAttempt
	runner      *Runner
	request     *linkv1.BeginSignIn
}

func (r *Runner) registrySignIn(ctx context.Context, attempt *signInAttempt, request *linkv1.BeginSignIn, emit SignInEmitter) (linkv1.SignInOutcome, string) {
	failure := linkv1.SignInOutcome_SIGN_IN_OUTCOME_OTHER
	if r.opts.Isolation == nil || !r.opts.Filter.complete() {
		return failure, "The runner needs working process isolation to sign in."
	}
	relay := signInRelay{attempt: request.AttemptId, emit: emit}
	relay.send(ctx, "Installing the selected registry agent…\r\n")
	var saved *linkv1.GetSignInResponse
	var data []byte
	if request.RestoreExisting {
		if r.opts.SignIns == nil {
			return failure, "The runner cannot fetch the saved account."
		}
		var err error
		saved, err = r.opts.SignIns.GetSignIn(ctx, request.SignInId)
		data = saved.GetSessionDocument()
		if err != nil || len(data) == 0 {
			return failure, "The runner could not restore the saved account."
		}
	}
	installCtx := WithInstallOutput(ctx, func(chunk []byte) { relay.send(ctx, string(chunk)) })
	program, err := r.resolveRegistryAccount(installCtx, request.Harness, data)
	if errors.Is(err, errRegistryLookup) {
		return failure, "The runner could not load this agent from the ACP registry."
	}
	if errors.Is(err, errHarnessHome) {
		return failure, "The runner could not restore the saved account."
	}
	if err != nil {
		return linkv1.SignInOutcome_SIGN_IN_OUTCOME_HARNESS_MISSING, "The runner could not install a compatible distribution of this agent."
	}
	relay.send(ctx, "Starting the registry agent to check its sign-in methods…\r\n")
	return r.loginWithRegistryAgent(ctx, attempt, request, relay, program, saved)
}

func (r *Runner) loginWithRegistryAgent(ctx context.Context, attempt *signInAttempt, request *linkv1.BeginSignIn, relay signInRelay, program registryAccountRuntime, saved *linkv1.GetSignInResponse) (linkv1.SignInOutcome, string) {
	failure := linkv1.SignInOutcome_SIGN_IN_OUTCOME_OTHER
	account, err := signInHome(r.opts.StateDir, request.Harness, request.SignInId)
	if err != nil {
		return failure, "The runner could not open the account home."
	}
	folder, err := os.MkdirTemp(account, "login-")
	if err != nil {
		return failure, "The runner could not prepare the account home."
	}
	flow := registryLogin{launch: program.launch, relay: relay, attempt: attempt, request: request, runner: r,
		d: describer{stateDir: r.opts.StateDir, helper: r.opts.HelperExecutable, env: r.signInEnvironment(), filter: r.opts.Filter, start: r.opts.StartGuard, startupLimit: r.opts.GuardStartupLimit}}
	// A failed guard proof retains its directories for runner recovery.
	safe := true
	defer func() {
		if safe {
			_ = os.RemoveAll(folder)
		}
	}()
	flow.launch.SignIn = &harnessSignIn{Home: folder}
	if request.RestoreExisting {
		if restoreRegistryHome(folder, request.Harness, saved.GetSessionDocument()) != nil {
			return failure, "The runner could not restore the saved account."
		}
		err = flow.verify(ctx)
		if err != nil {
			safe = !errors.Is(err, errGuardUnproved)
			return failure, "The saved account could not open a session on this runner."
		}
		revision, err := flow.syncCheckedRegistryHome(ctx, request.SignInId, saved)
		if err != nil {
			return failure, "The saved account changed during verification. Try again."
		}
		result, err := r.opts.SignInStore.PutSignIn(ctx, &linkv1.PutSignInRequest{AttemptId: &request.AttemptId, SignInId: request.SignInId, Document: &linkv1.PutSignInRequest_VerifiedRevision{VerifiedRevision: revision}})
		if err != nil || !result.GetStored() {
			return failure, "The account changed during verification. Try again."
		}
		return linkv1.SignInOutcome_SIGN_IN_OUTCOME_SIGNED_IN, ""
	}
	var selected *acpAuthMethod
	err = flow.wire(ctx, func(w *registryWire, methods []acpAuthMethod) error {
		if program.native {
			// The terminal method runs on the selected runner and delivers its browser link to Studio.
			terminal := slices.DeleteFunc(slices.Clone(methods), func(m acpAuthMethod) bool { return m.Type != "terminal" })
			if len(terminal) > 0 {
				methods = terminal
			}
		}
		method, err := flow.choose(ctx, methods)
		if err != nil {
			return err
		}
		if method.Type == "terminal" || cursorRegistryBrowserLogin(flow.launch, method) {
			selected = &method
			return nil
		}
		return w.call(ctx, "authenticate", map[string]string{"methodId": method.ID}, &struct{}{})
	})
	if err == nil && selected != nil {
		err = flow.terminal(ctx, *selected)
	}
	if err != nil {
		safe = !errors.Is(err, errGuardUnproved)
		if errors.Is(err, errNoRegistryAuth) {
			return failure, "This agent did not advertise an interactive ACP sign-in method."
		}
		if errors.Is(err, errRegistryMenuUnavailable) {
			return failure, "Studio could not deliver the sign-in choices. Start the sign-in again."
		}
		attempt.registryRefusal = "registry-login-method"
		return failure, "The agent could not complete its login method."
	}
	var allowed map[string]bool
	if request.Harness == "claude-acp" {
		// Verify the minimal profile in a fresh home before publishing it.
		// Other files include UI preferences, model history and cache markers.
		allowed = map[string]bool{".": true, ".claude": true, registryClaudeAuth: false}
	}
	document, err := captureRegistryPaths(folder, registryhome.Document{Agent: request.Harness, NativeACP: program.native}, allowed)
	if err != nil {
		switch {
		case errors.Is(err, errRegistryHomeSize):
			var size *registryLimitError
			if errors.As(err, &size) {
				attempt.registryRefusal = size.rule
				if r.opts.Logger != nil {
					r.opts.Logger.Info("registry_account_limit", "attempt_id", request.AttemptId,
						"rule", size.rule, "observed", size.observed, "limit", size.limit)
				}
			}
			return failure, "The saved account exceeds Studio’s session storage limit."
		case errors.Is(err, errRegistryHomeEmpty):
			attempt.registryRefusal = "account-home-empty"
			return failure, "The provider login ended without saving an account file in this account’s private home."
		default:
			return failure, "Studio could not read the account files created by the login."
		}
	}
	defer clear(document)
	if saved, ok := registryhome.Decode(document); ok {
		r.opts.SignInStore.MaskSignIn(saved.SecretValues()...)
	}
	verify, err := os.MkdirTemp(account, "login-")
	if err != nil {
		return failure, "The runner could not prepare to check the account."
	}
	defer func() {
		if safe {
			_ = os.RemoveAll(verify)
		}
	}()
	if restoreRegistryHome(verify, request.Harness, document) != nil {
		return failure, "The runner could not restore the signed-in home."
	}
	flow.launch.SignIn = &harnessSignIn{Home: verify}
	flow.relay.send(ctx, "Checking the account in a fresh session…\r\n")
	err = flow.verify(ctx)
	if err != nil {
		safe = !errors.Is(err, errGuardUnproved)
		return failure, "The agent could not open an ACP session with the restored account."
	}
	verified, changed, err := flow.refreshedDocument(ctx, document)
	if err != nil {
		var message string
		attempt.registryRefusal, message = registrySaveFailure(err)
		return failure, message
	}
	if changed {
		document = verified
		defer clear(verified)
		doc, _ := registryhome.Decode(verified)
		r.opts.SignInStore.MaskSignIn(doc.SecretValues()...)
	}
	result, err := r.opts.SignInStore.PutSignIn(ctx, &linkv1.PutSignInRequest{AttemptId: &request.AttemptId, SignInId: request.SignInId, Document: &linkv1.PutSignInRequest_SessionDocument{SessionDocument: document}})
	if err != nil || !result.GetStored() {
		return failure, "The server could not save the verified account."
	}
	return linkv1.SignInOutcome_SIGN_IN_OUTCOME_SIGNED_IN, ""
}

var errNoRegistryAuth = errors.New("no interactive authentication method")
var errRegistryMenuUnavailable = errors.New("could not deliver sign-in prompt")

func (flow *registryLogin) choose(ctx context.Context, methods []acpAuthMethod) (acpAuthMethod, error) {
	if len(methods) == 0 {
		return acpAuthMethod{}, errNoRegistryAuth
	}
	if len(methods) == 1 {
		return methods[0], nil
	}
	var labels []string
	var menu strings.Builder
	menu.WriteString("Choose a sign-in method:\r\n")
	for i, method := range methods {
		name := strings.Map(func(c rune) rune {
			if c < 32 || c == 127 {
				return -1
			}
			return c
		}, flow.d.display(method.Name))
		labels = append(labels, name)
		fmt.Fprintf(&menu, "%d. %s\r\n", i+1, name)
	}
	for {
		flow.relay.methods = labels
		flow.relay.send(ctx, menu.String()+"Enter the method number and press Return.\r\n")
		if flow.relay.stopped {
			return acpAuthMethod{}, errRegistryMenuUnavailable
		}
		line, err := flow.line(ctx)
		if err != nil {
			return acpAuthMethod{}, err
		}
		n, err := strconv.Atoi(line)
		if err == nil && n >= 1 && n <= len(methods) {
			flow.relay.send(ctx, "Starting "+labels[n-1]+"…\r\n")
			return methods[n-1], nil
		}
	}
}

func (flow *registryLogin) line(ctx context.Context) (string, error) {
	var line []byte
	for {
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case input := <-flow.attempt.input:
			if choice := input.GetRegistryChoice(); choice != 0 {
				return strconv.FormatUint(uint64(choice), 10), nil
			}
			for _, ch := range input.Data {
				switch ch {
				case '\r', '\n':
					return strings.TrimSpace(string(line)), nil
				case 127, 8:
					if len(line) > 0 {
						line = line[:len(line)-1]
					}
				default:
					if len(line) < 32 {
						line = append(line, ch)
					}
				}
			}
		}
	}
}

func (flow *registryLogin) verify(ctx context.Context) error {
	flow.verifyStage = webv1.RegistryCheckFailure_REGISTRY_CHECK_FAILURE_START_PROCESS
	return flow.wire(ctx, func(w *registryWire, _ []acpAuthMethod) error {
		if w.status {
			flow.verifyStage = webv1.RegistryCheckFailure_REGISTRY_CHECK_FAILURE_AUTH_STATUS
			var status struct{ State string }
			if err := w.call(ctx, "auth/status", map[string]any{}, &status); err != nil {
				return err
			}
			if status.State == "unauthenticated" {
				return acpSignedOut
			}
		}
		flow.verifyStage = webv1.RegistryCheckFailure_REGISTRY_CHECK_FAILURE_OPEN_SESSION
		var session struct {
			SessionID string `json:"sessionId"`
		}
		err := w.call(ctx, "session/new", map[string]any{"cwd": w.directory, "mcpServers": []any{}}, &session)
		if err != nil {
			return err
		}
		if !acpIdentifier(session.SessionID, 256) {
			return acpSetupFailed
		}
		return nil
	})
}

func (flow *registryLogin) wire(ctx context.Context, work func(*registryWire, []acpAuthMethod) error) error {
	return flow.d.guarded(ctx, flow.launch, signInAttemptLimit, func(ctx context.Context, proc *guardProcess, dir *os.File) error {
		stop := context.AfterFunc(ctx, func() { _ = proc.Output.Close(); _ = proc.Input.Close() })
		defer stop()
		w := registryWire{in: json.NewEncoder(proc.Input), out: bufio.NewScanner(proc.Output), flow: flow, directory: dir.Name()}
		w.out.Buffer(make([]byte, 8192), 1<<20)
		var init struct {
			ProtocolVersion   int
			AuthMethods       []json.RawMessage
			AgentCapabilities struct{ Auth struct{ Status *struct{} } }
		}
		flow.verifyStage = webv1.RegistryCheckFailure_REGISTRY_CHECK_FAILURE_INITIALIZE
		if err := w.call(ctx, "initialize", map[string]any{"protocolVersion": 1, "clientCapabilities": map[string]any{"auth": map[string]bool{"terminal": true}, "elicitation": map[string]any{"url": map[string]any{}}}}, &init); err != nil {
			return err
		}
		if init.ProtocolVersion != 1 {
			return acpSetupFailed
		}
		w.status = init.AgentCapabilities.Auth.Status != nil
		return work(&w, parseAuthMethods(init.AuthMethods))
	})
}

type registryWire struct {
	next      int
	in        *json.Encoder
	out       *bufio.Scanner
	flow      *registryLogin
	directory string
	status    bool
}

// Login runs before there is any workspace or agent session. It grants no file or tool requests.
func (w *registryWire) call(ctx context.Context, method string, params, result any) error {
	w.next++
	if err := w.in.Encode(map[string]any{"jsonrpc": "2.0", "id": w.next, "method": method, "params": params}); err != nil {
		return err
	}
	for w.out.Scan() {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		var msg struct {
			Version                   string `json:"jsonrpc"`
			ID, Params, Error, Result json.RawMessage
			Method                    string
		}
		if json.Unmarshal(w.out.Bytes(), &msg) != nil || msg.Version != "2.0" {
			return acpSetupFailed
		}
		if msg.Method == "" {
			if string(msg.ID) != strconv.Itoa(w.next) {
				return acpSetupFailed
			}
			if len(msg.Error) > 0 {
				var rpcError struct{ Code int }
				if json.Unmarshal(msg.Error, &rpcError) == nil && rpcError.Code == acpAuthRequired {
					return acpSignedOut
				}
				return acpSetupFailed
			}
			if len(msg.Result) == 0 || json.Unmarshal(msg.Result, result) != nil {
				return acpSetupFailed
			}
			return nil
		}
		if len(msg.ID) == 0 {
			continue
		}
		reply := map[string]any{"jsonrpc": "2.0", "id": msg.ID}
		if msg.Method == "elicitation/create" {
			var p struct{ Mode, URL, Message string }
			action := "decline"
			if json.Unmarshal(msg.Params, &p) == nil && w.flow.attempt != nil && p.Mode == "url" && registryWebAddress(p.URL) {
				message := strings.Map(func(c rune) rune {
					if c < 32 || c == 127 {
						return ' '
					}
					return c
				}, p.Message)
				if len(message) > 2048 {
					message = ""
				}
				w.flow.relay.methods = []string{"I have approved the sign-in"}
				w.flow.relay.sendOutput(ctx, w.flow.d.display(message)+"\r\nOpen the authorization page. Press Return after you approve the sign-in.\r\n", p.URL)
				if w.flow.relay.stopped {
					return errRegistryMenuUnavailable
				}
				if _, err := w.flow.line(ctx); err != nil {
					return err
				}
				action = "accept"
			}
			reply["result"] = map[string]string{"action": action}
		} else {
			reply["error"] = map[string]any{"code": -32601, "message": "Method unavailable during login"}
		}
		if err := w.in.Encode(reply); err != nil {
			return err
		}
	}
	return io.ErrUnexpectedEOF
}
func registryWebAddress(address string) bool {
	u, err := url.Parse(address)
	return err == nil && len(address) <= signInAddressLimit && u.Scheme == "https" && u.Hostname() != "" && u.User == nil
}

// A printed URL may wrap across terminal rows. Only promote a complete
// authorization request, never a callback carrying the provider's answer.
func registryApprovalAddress(address string) bool {
	if !registryWebAddress(address) || strings.HasSuffix(address, "&") {
		return false
	}
	u, err := url.Parse(address)
	if err != nil || u.Fragment != "" {
		return false
	}
	q, err := url.ParseQuery(u.RawQuery)
	return err == nil && q.Get("response_type") == "code" && q.Get("client_id") != "" && q.Get("redirect_uri") != "" &&
		!q.Has("code") && !q.Has("access_token") && !q.Has("refresh_token") && !q.Has("id_token")
}

func (flow *registryLogin) terminal(ctx context.Context, method acpAuthMethod) error {
	launch := flow.launch
	launch.Args = append(slices.Clone(launch.Args), method.Args...)
	launch.RegistryEnv = maps.Clone(launch.RegistryEnv)
	if launch.RegistryEnv == nil {
		launch.RegistryEnv = map[string]string{}
	}
	maps.Copy(launch.RegistryEnv, method.Env)
	acceptAddress := registryApprovalAddress
	if cursorRegistryBrowserLogin(flow.launch, method) {
		launch.Args = []string{"login"}
		launch.RegistryEnv["NO_OPEN_BROWSER"] = "1"
		acceptAddress = cursorLoginAddress
	}
	master, slave, err := pty.Open()
	if err != nil {
		return err
	}
	defer slave.Close()
	_ = pty.Setsize(slave, &pty.Winsize{Rows: 24, Cols: 80})
	// Disable terminal echo for authorization codes and other interactive answers.
	if err = disableAntigravityEcho(slave); err != nil {
		master.Close()
		return err
	}
	d := flow.d
	start := d.start
	d.start = func(ctx context.Context, spec guardSpec) (*guardProcess, error) {
		spec.Terminal = slave
		spec.CommandFileLimit = registryArchiveLimit
		p, err := start(ctx, spec)
		slave.Close()
		return p, err
	}
	c := signInConversation{runner: flow.runner, request: flow.request, attempt: flow.attempt, master: master, readDone: make(chan struct{})}
	defer c.close()
	return d.guarded(ctx, launch, signInAttemptLimit, func(ctx context.Context, p *guardProcess, _ *os.File) error {
		pieces := c.startIO(ctx)
		filtered := flow.d.filter.NewText()
		masked := keeperText{filter: &c.code}
		var link claudeSignInAddress
		printed := terminalSignInAddress{accept: acceptAddress}
		for {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case data, open := <-pieces:
				if !open {
					flow.relay.send(ctx, masked.Push([]byte(filtered.Flush()))+masked.Flush())
					if err := p.GroupGone(ctx); err != nil {
						return err
					}
					if !p.commandSucceeded {
						return acpSetupFailed
					}
					return nil
				}
				value := masked.Push([]byte(filtered.Push(data)))
				address := link.push(value)
				if address == "" && !link.found {
					address = printed.push(value)
					link.found = address != ""
				}
				flow.relay.sendOutput(ctx, value, address)
			}
		}
	})
}

// A newly approved runner verifies the vault session in the same isolated environment as login.
func (r *Runner) describeRegistry(ctx context.Context, id string, cmd *linkv1.DescribeHarness) (*linkv1.HarnessDescribed, error) {
	report := &linkv1.HarnessDescribed{CommandId: id, Harness: cmd.Harness, Result: &linkv1.HarnessDescribed_RegistryAccount{RegistryAccount: &linkv1.RegistryAccountCheck{}}}
	if r.opts.SignIns == nil || !validSignInID(cmd.GetSignInId()) || !registryhome.ValidID(cmd.RegistryId) {
		return report, nil
	}
	if cmd.RegistryId == "claude-acp" {
		unlock, err := lockClaudeRenewal(ctx, r.opts.StateDir, cmd.GetSignInId())
		if err != nil {
			return report, nil
		}
		defer unlock()
	}
	saved, err := r.opts.SignIns.GetSignIn(ctx, cmd.GetSignInId())
	check := report.GetRegistryAccount()
	check.Revision = saved.GetRevision()
	if err != nil {
		if errors.Is(err, acpSignedOut) {
			check.Failure = webv1.RegistryCheckFailure_REGISTRY_CHECK_FAILURE_AUTH_REQUIRED
		}
		return report, nil
	}
	check.Failure = webv1.RegistryCheckFailure_REGISTRY_CHECK_FAILURE_ACCOUNT_HOME
	if len(saved.GetSessionDocument()) == 0 {
		return report, nil
	}
	check.Failure = webv1.RegistryCheckFailure_REGISTRY_CHECK_FAILURE_RUNTIME
	program, err := r.resolveRegistryAccount(ctx, cmd.RegistryId, saved.GetSessionDocument())
	if err != nil {
		return report, nil
	}
	check.Failure = webv1.RegistryCheckFailure_REGISTRY_CHECK_FAILURE_ACCOUNT_HOME
	root, err := signInHome(r.opts.StateDir, cmd.RegistryId, cmd.GetSignInId())
	if err != nil {
		return report, nil
	}
	home, err := os.MkdirTemp(root, "login-")
	if err != nil {
		return report, nil
	}
	defer func() {
		if !errors.Is(err, errGuardUnproved) {
			_ = os.RemoveAll(home)
		}
	}()
	if restoreRegistryHome(home, cmd.RegistryId, saved.GetSessionDocument()) != nil {
		return report, nil
	}
	launch := program.launch
	launch.SignIn = &harnessSignIn{Home: home}
	flow := registryLogin{launch: launch, runner: r, d: describer{stateDir: r.opts.StateDir, helper: r.opts.HelperExecutable, env: r.signInEnvironment(), filter: r.opts.Filter, start: r.opts.StartGuard}}
	err = flow.verify(ctx)
	check.Failure = flow.verifyStage
	if err == nil {
		check.Failure = webv1.RegistryCheckFailure_REGISTRY_CHECK_FAILURE_SAVE_REVISION
		var revision uint64
		revision, err = flow.syncCheckedRegistryHome(ctx, cmd.GetSignInId(), saved)
		if err == nil {
			check.Revision = revision
			check.Failure = webv1.RegistryCheckFailure_REGISTRY_CHECK_FAILURE_UNSPECIFIED
		}
	}
	if errors.Is(err, errGuardUnproved) {
		return nil, err
	}
	if errors.Is(err, acpSignedOut) {
		check.Failure = webv1.RegistryCheckFailure_REGISTRY_CHECK_FAILURE_AUTH_REQUIRED
	} else if errors.Is(err, errClaudeRead) {
		check.Failure = webv1.RegistryCheckFailure_REGISTRY_CHECK_FAILURE_ACCOUNT_HOME
	}
	report.GetRegistryAccount().Works = err == nil
	return report, nil
}

var errRegistryAccountRecheck = errors.New("reduced account could not be verified")

func registrySaveFailure(err error) (string, string) {
	var size *registryLimitError
	switch {
	case errors.Is(err, acpSignedOut):
		return "verified-home-signed-out", "The agent signed out during verification. Sign in again in Harnesses."
	case errors.As(err, &size):
		return size.rule, "The verified account files exceed Studio’s session storage limit."
	case errors.Is(err, errRegistryHomeEmpty):
		return "verified-home-empty", "The agent left no portable account files after opening the verification session."
	case errors.Is(err, errRegistryAccountRecheck):
		return "verified-home-recheck", "The remaining account files could not reopen a session in a fresh home."
	case errors.Is(err, os.ErrPermission):
		return "verified-home-permission", "The runner could not read the verified account files with its current permissions."
	default:
		return "verified-home-read", "The runner could not read the verified account files."
	}
}

// A rotated credential can be saved directly, but a reduced file set must
// work on its own. Only run this extra check once and never ask for consent.
func (flow registryLogin) refreshedDocument(ctx context.Context, saved []byte) ([]byte, bool, error) {
	home := flow.launch.SignIn.Home
	data, changed, reduced, err := refreshedRegistryDocument(home, saved)
	if err != nil || !reduced {
		return data, changed, err
	}
	defer clear(data)
	doc, _ := registryhome.Decode(data)
	if flow.runner.opts.SignInStore == nil {
		return nil, false, acpSetupFailed
	}
	flow.runner.opts.SignInStore.MaskSignIn(doc.SecretValues()...)
	check, err := os.MkdirTemp(filepath.Dir(home), "login-")
	if err != nil {
		return nil, false, err
	}
	defer func() {
		if !errors.Is(err, errGuardUnproved) {
			_ = os.RemoveAll(check)
		}
	}()
	if err = restoreRegistryHome(check, doc.Agent, data); err != nil {
		return nil, false, err
	}
	flow.launch.SignIn = &harnessSignIn{Home: check}
	flow.attempt = nil
	if err = flow.verify(ctx); err != nil {
		return nil, false, errors.Join(errRegistryAccountRecheck, err)
	}
	final, rotated, reduced, err := refreshedRegistryDocument(check, data)
	if err != nil {
		return nil, false, err
	}
	if reduced {
		clear(final)
		return nil, false, errRegistryAccountRecheck
	}
	if !rotated {
		// The caller owns the returned document.
		return slices.Clone(data), true, nil
	}
	return final, true, nil
}

// Publish rotated credentials against exactly the revision delivered to this runner.
func (flow *registryLogin) syncCheckedRegistryHome(ctx context.Context, id string, saved *linkv1.GetSignInResponse) (uint64, error) {
	r := flow.runner
	document, changed, err := flow.refreshedDocument(ctx, saved.GetSessionDocument())
	if !changed || err != nil {
		return saved.GetRevision(), err
	}
	defer clear(document)
	if saved.LoginRevision != 0 {
		// Do not upload the access-only copy or incidental registry metadata.
		return saved.Revision, nil
	}
	if r.opts.SignInStore == nil {
		return 0, acpSetupFailed
	}
	doc, _ := registryhome.Decode(document)
	r.opts.SignInStore.MaskSignIn(doc.SecretValues()...)
	reply, err := r.opts.SignInStore.PutSignIn(ctx, &linkv1.PutSignInRequest{SignInId: id, BaseRevision: saved.Revision, Document: &linkv1.PutSignInRequest_SessionDocument{SessionDocument: document}})
	if err != nil || !reply.GetStored() {
		return 0, acpSetupFailed
	}
	return reply.Revision, nil
}
