package runner

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/qnlbnsl/lgtm-studio/src/client/internal/sandbox"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/registryhome"
	"golang.org/x/sys/unix"
	"google.golang.org/protobuf/proto"
)

func TestRegistryLoginRestoresAndVerifiesBeforeSaving(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"agent", "terminal", "cursor browser", "failed exit", "unusable session", "removed scratch", "grown settings", "required settings"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()
			state := t.TempDir()
			var homes []string
			var calls []string
			start := func(_ context.Context, spec guardSpec) (*guardProcess, error) {
				home := spec.Launch.SignIn.Home
				if !slices.Contains(homes, home) {
					homes = append(homes, home)
				}
				reader, stdin := io.Pipe()
				stdout, writer := io.Pipe()
				control, closer, _ := os.Pipe()
				proc := &guardProcess{Input: stdin, Output: stdout, control: control, done: make(chan struct{})}
				if spec.Terminal != nil {
					if mode == "cursor browser" {
						if !slices.Equal(spec.Launch.Args, []string{"login"}) || spec.Launch.RegistryEnv["NO_OPEN_BROWSER"] != "1" {
							t.Error("Cursor did not run its browserless login command")
						}
					} else if !slices.Equal(spec.Launch.Args, []string{"stdio", "login"}) || spec.Launch.RegistryEnv["ACP_LOGIN"] != "1" {
						t.Error("terminal did not reproduce the configured launch")
					}
					fd, err := unix.Dup(int(spec.Terminal.Fd()))
					if err != nil {
						return nil, err
					}
					terminal := os.NewFile(uintptr(fd), "fixture-terminal")
					calls = append(calls, "terminal")
					go func() {
						defer close(proc.done)
						defer closer.Close()
						defer writer.Close()
						defer reader.Close()
						defer terminal.Close()
						_, _ = terminal.WriteString("Login complete\r\n")
						if err := os.WriteFile(filepath.Join(home, "session.json"), []byte(`{"fixture":"account-one"}`), 0600); err != nil {
							t.Error(err)
						}
						proc.commandSucceeded = mode != "failed exit"
					}()
					return proc, nil
				}
				go func() {
					defer close(proc.done)
					defer closer.Close()
					defer writer.Close()
					defer reader.Close()
					dec := json.NewDecoder(reader)
					enc := json.NewEncoder(writer)
					for {
						var msg struct {
							ID     int
							Method string
							Params map[string]json.RawMessage
						}
						if dec.Decode(&msg) != nil {
							return
						}
						calls = append(calls, msg.Method)
						var result any = map[string]any{}
						switch msg.Method {
						case "initialize":
							method := map[string]any{"id": "browser", "name": "Browser"}
							if mode == "cursor browser" {
								method["id"] = "cursor_login"
								if !slices.Equal(spec.Launch.Args, []string{"acp"}) {
									t.Error("the ACP launch was changed by terminal login")
								}
							}
							if mode == "terminal" || mode == "failed exit" {
								method["type"] = "terminal"
								method["args"] = []string{"login"}
								method["env"] = map[string]string{"ACP_LOGIN": "1"}
							}
							result = map[string]any{"protocolVersion": 1, "authMethods": []any{method}}
						case "authenticate":
							if string(msg.Params["methodId"]) != `"browser"` {
								t.Error("wrong login method")
							}
							if err := os.WriteFile(filepath.Join(home, "session.json"), []byte(`{"fixture":"account-one"}`), 0600); err != nil {
								t.Error(err)
							}
							if mode == "removed scratch" || mode == "grown settings" || mode == "required settings" {
								if err := os.WriteFile(filepath.Join(home, "settings.json"), []byte("{}"), 0600); err != nil {
									t.Error(err)
								}
							}
						case "session/new":
							file, err := os.ReadFile(filepath.Join(home, "session.json"))
							if err != nil || !bytes.Contains(file, []byte("account-one")) {
								t.Error("verification did not receive the signed-in account")
							}
							if mode != "unusable session" {
								result = map[string]string{"sessionId": "verified"}
							}
							settings := filepath.Join(home, "settings.json")
							if _, err := os.Stat(settings); mode == "required settings" && errors.Is(err, os.ErrNotExist) {
								result = map[string]any{}
							}
							if len(homes) == 2 {
								switch mode {
								case "removed scratch":
									if err := os.Remove(settings); err != nil {
										t.Error(err)
									}
								case "grown settings", "required settings":
									if err := os.WriteFile(settings, make([]byte, registryhome.FileBytes+1), 0600); err != nil {
										t.Error(err)
									}
								}
							}
							if mode == "removed scratch" || mode == "grown settings" {
								if err := os.WriteFile(filepath.Join(home, "session.json"), []byte(fmt.Sprintf("account-one-rotated-%d", len(homes))), 0600); err != nil {
									t.Error(err)
								}
								if err := os.WriteFile(filepath.Join(home, "new-private-history"), []byte("session output"), 0600); err != nil {
									t.Error(err)
								}
							}
						default:
							t.Errorf("unexpected method %q", msg.Method)
						}
						if enc.Encode(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": result}) != nil {
							return
						}
					}
				}()
				return proc, nil
			}
			sink := &signInStoreDouble{stored: true}
			runner := Runner{opts: Options{StateDir: state, Filter: fixtureFilter(), StartGuard: start, SignInStore: sink}}
			request := &linkv1.BeginSignIn{Harness: "fixture-acp", SignInId: "00000000-0000-0000-0000-000000000001", AttemptId: "00000000-0000-0000-0000-000000000002"}
			attempt := &signInAttempt{input: make(chan *linkv1.SignInInput, 1)}
			relay := signInRelay{attempt: request.AttemptId, emit: func(_ context.Context, e *linkv1.Event) (uint64, error) {
				if strings.Contains(string(e.GetSignInOutput().GetData()), "account-one") {
					t.Error("session reached terminal output")
				}
				return 1, nil
			}}
			launch := adapterLaunch{Registry: true, Harness: request.Harness, Args: []string{"stdio"}}
			if mode == "cursor browser" {
				request.Harness = cursorHarness
				launch = adapterLaunch{Registry: true, Harness: cursorHarness, Program: "/fixture/dist-package/cursor-agent", RegistryBundle: "/fixture", Args: []string{"acp"}}
			}
			outcome, diagnostic := runner.loginWithRegistryAgent(ctx, attempt, request, relay, registryAccountRuntime{launch: launch, native: mode == "terminal" || mode == "grown settings"}, nil)
			reduced := mode == "removed scratch" || mode == "grown settings"
			success := mode == "terminal" || mode == "cursor browser" || mode == "agent" || reduced
			if (outcome == linkv1.SignInOutcome_SIGN_IN_OUTCOME_SIGNED_IN) != success || (len(sink.puts) == 1) != success {
				t.Fatalf("outcome %s, writes %d, %s; methods %s", outcome, len(sink.puts), diagnostic, fmt.Sprint(calls))
			}
			if success {
				doc, ok := registryhome.Decode(sink.puts[0].GetSessionDocument())
				if !ok || doc.NativeACP != (mode == "terminal" || mode == "grown settings") {
					t.Fatal("saved account changed runtime")
				}
			}
			wantHomes := 2
			if reduced || mode == "required settings" {
				wantHomes = 3
			}
			if (success || mode == "required settings") && (len(homes) != wantHomes || calls[len(calls)-1] != "session/new") {
				t.Fatalf("login did not verify a restored account: %v", calls)
			}
			if reduced {
				doc, ok := registryhome.Decode(sink.puts[0].GetSessionDocument())
				if !ok || len(doc.Files) != 1 || string(doc.Files["session.json"]) != "account-one-rotated-3" {
					t.Fatal("save did not preserve just the reverified, rotated account")
				}
			}
		})
	}
}

// Set LGTM_TEST_REGISTRY_AGENT to smoke-test a published distribution with a fresh,
// empty account. LGTM_TEST_REGISTRY_LOGIN_METHOD also checks the provider URL
// and cancels immediately, before a user can authorize the account.
func TestPublishedRegistryAuthenticationMethods(t *testing.T) {
	// Serial. This case changes the process environment.
	id := os.Getenv("LGTM_TEST_REGISTRY_AGENT")
	if id == "" {
		t.Skip("live registry smoke test")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Minute)
	defer cancel()
	// Seatbelt permits writes to the macOS temporary directory. Its probe
	// needs the simulated owner home outside that directory.
	if runtime.GOOS == "darwin" {
		home, err := os.UserHomeDir()
		if err != nil {
			t.Fatal(err)
		}
		root, err := os.MkdirTemp(home, ".lgtm-registry-test-")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.RemoveAll(root) })
		t.Setenv("TMPDIR", root)
	}
	layout := newSandboxTestLayout(t)
	helper := buildACPFixture(t).helper
	opts := IsolationOptions{StateFolder: layout.state, Home: layout.home, ClientProgram: helper, SearchPath: "/usr/bin:/bin"}
	if runtime.GOOS == "linux" {
		opts.Bubblewrap = testSandboxProgram(t)
	}
	iso := NewIsolation(ctx, opts)
	if result := iso.Probe(ctx); result.State != sandbox.StateWorks {
		t.Fatalf("isolation: %v", result.State)
	}
	r := Runner{opts: Options{StateDir: layout.state}}
	entry, err := lookupRegistryEntry(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	launch, err := r.registryLaunch(ctx, entry)
	if err != nil {
		t.Fatal(err)
	}
	account, err := signInHome(layout.state, id, "00000000-0000-0000-0000-000000000001")
	if err != nil {
		t.Fatal(err)
	}
	folder, err := os.MkdirTemp(account, "login-")
	if err != nil {
		t.Fatal(err)
	}
	launch.SignIn = &harnessSignIn{Home: folder}
	flow := registryLogin{launch: launch, d: describer{stateDir: layout.state, helper: helper, env: []string{"PATH=/usr/bin:/bin"}, filter: fixtureFilter(), start: sandboxStartGuard(iso, startGuard)}}
	selected := os.Getenv("LGTM_TEST_REGISTRY_LOGIN_METHOD")
	var terminal *acpAuthMethod
	reachedProvider := false
	flow.request = &linkv1.BeginSignIn{AttemptId: "00000000-0000-0000-0000-000000000002"}
	flow.runner = &r
	flow.attempt = &signInAttempt{input: make(chan *linkv1.SignInInput)}
	flow.relay = signInRelay{emit: func(_ context.Context, e *linkv1.Event) (uint64, error) {
		if registryWebAddress(e.GetSignInOutput().GetAuthorizationUrl()) {
			reachedProvider = true
			cancel()
		}
		return 1, nil
	}}
	err = flow.wire(ctx, func(w *registryWire, methods []acpAuthMethod) error {
		if len(methods) == 0 {
			return errNoRegistryAuth
		}
		for _, m := range methods {
			t.Logf("%s %s advertises %s (%s)", id, entry.Version, m.ID, m.Type)
			if selected == m.ID {
				if m.Type == "agent" && !cursorRegistryBrowserLogin(launch, m) {
					return w.call(ctx, "authenticate", map[string]string{"methodId": m.ID}, &struct{}{})
				}
				terminal = &m
			}
		}
		return nil
	})
	if terminal != nil && err == nil {
		err = flow.terminal(ctx, *terminal)
	}
	if selected != "" {
		if !reachedProvider {
			t.Fatalf("provider approval address not received: %v", err)
		}
		if id == "codex-acp" {
			// Exercise the actual first-run directory layout without using a provider account.
			auth := filepath.Join(folder, registryCodexAuth)
			if err := os.MkdirAll(filepath.Dir(auth), 0700); err != nil {
				t.Fatal(err)
			}
			sample := codexTestSession("registry-smoke")
			if err := os.WriteFile(auth, sample, 0600); err != nil {
				t.Fatal("could not create the fixture account")
			}
			data, err := captureRegistryPaths(folder, registryhome.Document{Agent: id}, nil)
			doc, ok := registryhome.Decode(data)
			if err != nil || !ok || !bytes.Equal(doc.Files[registryCodexAuth], sample) {
				t.Fatalf("could not save fixture account from the real first-run layout: %v", err)
			}
		}
		t.Log("Received the provider approval address and canceled before consent.")
		return
	}
	if err != nil {
		t.Fatal(err)
	}
}

func TestNativeProfilesRenewTheSelectedRegistryAccount(t *testing.T) {
	t.Parallel()
	for _, harness := range []string{codexHarness, claudeHarness} {
		t.Run(harness, func(t *testing.T) {
			t.Parallel()
			member := registryCodexAuth
			before, after := codexTestSession("before"), codexTestSession("after")
			if harness == claudeHarness {
				member = registryClaudeAuth
				before = []byte(`{"claudeAiOauth":{"accessToken":"before-access","refreshToken":"before-refresh"}}`)
				after = []byte(`{"claudeAiOauth":{"accessToken":"after-access","refreshToken":"after-refresh"}}`)
			}
			doc := registryhome.Document{Agent: harness + "-acp", Files: map[string][]byte{member: before, "account-id": []byte("account-one")}}
			data, err := json.Marshal(doc)
			if err != nil {
				t.Fatal(err)
			}
			fetcher := &signInFetcherDouble{reply: codexSessionReply(data, 7)}
			store := &signInStoreDouble{stored: true}
			r := &Runner{opts: Options{StateDir: t.TempDir(), SignIns: fetcher, SignInStore: store}, leads: map[string]*lead{}}
			l := &lead{agent: signInTestAgent, id: signInTestStart, run: runnerRun}
			m, err := r.leadSignIn(t.Context(), l, signInStartRequest(harness, proto.String(signInTestID)))
			if err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(m.Home, ".credentials.json")
			if harness == codexHarness {
				path = filepath.Join(m.CodexSession, codexAuthName)
			}
			got, err := os.ReadFile(path)
			if err != nil || !bytes.Equal(got, before) {
				t.Fatal("selected profile did not receive this account")
			}
			if err := os.WriteFile(path, after, 0600); err != nil {
				t.Fatal(err)
			}
			r.mu.Lock()
			r.leads[l.id] = l
			r.mu.Unlock()
			if harness == codexHarness {
				r.sendRenewedCodexSessions(t.Context())
			} else {
				r.syncLiveClaudeProfiles(t.Context())
			}
			_, writes, _ := store.state()
			if len(writes) != 1 || writes[0].GetSignInId() != signInTestID || writes[0].BaseRevision != 7 {
				t.Fatal("refresh did not preserve account and base revision")
			}
			renewed, ok := registryhome.Decode(writes[0].GetSessionDocument())
			if !ok || renewed.Agent != doc.Agent || !bytes.Equal(renewed.Files[member], after) || !bytes.Equal(renewed.Files["account-id"], doc.Files["account-id"]) {
				t.Fatal("refresh lost part of the original account")
			}
		})
	}
}

func TestRegistryCaptureWithLargeFirstRunDatabase(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, "first-run.db"), make([]byte, registryhome.Limit*2), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "auth.json"), []byte("fixture only"), 0600); err != nil {
		t.Fatal(err)
	}
	data, err := captureRegistryPaths(home, registryhome.Document{Agent: "example-acp"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	doc, ok := registryhome.Decode(data)
	if !ok || len(doc.Files) != 1 || string(doc.Files["auth.json"]) != "fixture only" {
		t.Fatal("the agent's first-run database crowded out the portable credential")
	}
}

func TestRegistryMenuAcceptsButtonAfterInvalidTerminalInput(t *testing.T) {
	t.Parallel()
	input := make(chan *linkv1.SignInInput, 3)
	input <- &linkv1.SignInInput{Data: []byte("invalid\r")}
	input <- &linkv1.SignInInput{Data: []byte("\x1b[I")}
	input <- &linkv1.SignInInput{RegistryChoice: 1, Data: []byte("1\r")}
	flow := registryLogin{attempt: &signInAttempt{input: input}, d: describer{filter: fixtureFilter()}}
	labels := []string{"Subscription", "Console"}
	menus := 0
	flow.relay.emit = func(_ context.Context, e *linkv1.Event) (uint64, error) {
		out := e.GetSignInOutput()
		if strings.Contains(string(out.Data), "Choose a sign-in method") {
			menus++
			if !slices.Equal(out.AuthMethods, labels) {
				t.Error("the menu was displayed without its buttons")
			}
		}
		return 1, nil
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	method, err := flow.choose(ctx, []acpAuthMethod{{ID: "subscription", Name: labels[0]}, {ID: "console", Name: labels[1]}})
	if err != nil || method.ID != "subscription" || menus != 2 {
		t.Fatalf("selection %q after %d menus: %v", method.ID, menus, err)
	}
}

func TestRegistryLoginEndsWhenMenuCannotBeDelivered(t *testing.T) {
	t.Parallel()
	flow := registryLogin{d: describer{filter: fixtureFilter()}}
	flow.relay.emit = func(context.Context, *linkv1.Event) (uint64, error) {
		return 0, io.ErrClosedPipe
	}
	_, err := flow.choose(t.Context(), []acpAuthMethod{{ID: "one", Name: "One"}, {ID: "two", Name: "Two"}})
	if !errors.Is(err, errRegistryMenuUnavailable) {
		t.Fatalf("missing menu returned %v", err)
	}
}

func TestRegistryCodexHomeKeepsOnlySelectedAccount(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	dir := filepath.Join(home, ".codex")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := captureRegistryPaths(home, registryhome.Document{Agent: "codex-acp"}, nil); !errors.Is(err, errRegistryHomeEmpty) {
		t.Fatal("empty profile mistaken for an account")
	}
	account := codexTestSession(strings.Repeat("f", 9000))
	if len(account) <= 24<<10 || len(account) > 32<<10 {
		t.Fatalf("invalid regression fixture size: %d", len(account))
	}
	if err := os.WriteFile(filepath.Join(home, registryCodexAuth), account, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "helper"), []byte("fixture"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(filepath.Join(dir, "helper"), filepath.Join(dir, "credential-helper")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "session-index.json"), make([]byte, registryhome.Limit*2), 0600); err != nil {
		t.Fatal(err)
	}
	doc, err := captureRegistryPaths(home, registryhome.Document{Agent: "codex-acp"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	saved, ok := registryhome.Decode(doc)
	if !ok || len(saved.Files) != 1 || !bytes.Equal(saved.Files[registryCodexAuth], account) {
		t.Fatal("the portable profile must contain only the selected account")
	}
	restored := t.TempDir()
	if err := restoreRegistryHome(restored, "codex-acp", doc); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(restored, registryCodexAuth))
	if err != nil || !bytes.Equal(got, account) {
		t.Fatal("restored account differs from signed-in account")
	}
}

func TestResolveNativeRegistryAccount(t *testing.T) {
	t.Parallel()
	const id = "antigravity-acp"
	r := Runner{antigravity: func(_ context.Context, install bool) (adapterLaunch, error) {
		if !install {
			t.Fatal("client did not request installation")
		}
		return adapterLaunch{Program: "pinned-fixture", Args: []string{"acp"}}, nil
	}}
	doc := registryhome.Document{Agent: id, NativeACP: true, Files: map[string][]byte{"session": []byte("fixture")}}
	data, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	for _, saved := range [][]byte{nil, data} {
		program, err := r.resolveRegistryAccount(t.Context(), id, saved)
		if err != nil || !program.native || !program.launch.Registry || program.launch.Harness != id || program.launch.Program != "pinned-fixture" {
			t.Fatal("new and restored native accounts must use the pinned executable in the registry sandbox")
		}
	}
	if _, err := r.resolveRegistryAccount(t.Context(), "other-agent", data); err == nil {
		t.Fatal("a different registry agent received the account")
	}
	// A document from before native routing always goes back to the registry,
	// even on a machine that can now install the pinned native program.
	offline, cancel := context.WithCancel(t.Context())
	cancel()
	legacy := []byte(`{"acpRegistryAccount":"antigravity-acp","files":{"session":"eA=="}}`)
	if _, err := r.resolveRegistryAccount(offline, id, legacy); !errors.Is(err, errRegistryLookup) {
		t.Fatal("existing account did not use its original registry distribution")
	}
	r.antigravity = nil
	if _, err := r.resolveRegistryAccount(t.Context(), id, data); err == nil {
		t.Fatal("restoring an unavailable native account changed its runtime")
	}
}

func TestPrintedRegistryApprovalAddress(t *testing.T) {
	t.Parallel()
	scanner := terminalSignInAddress{accept: registryApprovalAddress}
	first := "https://example.test/authorize?response_type=code&client_id=app"
	if got := scanner.push(first + "\r\n"); got != "" {
		t.Fatal("an incomplete link was promoted")
	}
	if got := scanner.push("&redirect_uri=https%3A%2F%2Fexample.test%2Fapproved\r\nEnter code: "); got != first+"&redirect_uri=https%3A%2F%2Fexample.test%2Fapproved" {
		t.Fatal("missing complete printed OAuth link")
	}
	if registryApprovalAddress(first + "&redirect_uri=return&code=fixture") {
		t.Fatal("callback was offered as an approval link")
	}
}

func TestCursorRegistryHomeFromAnotherPlatform(t *testing.T) {
	t.Parallel()
	local, foreign := ".config/cursor/auth.json", ".cursor/auth.json"
	if runtime.GOOS == "darwin" {
		local, foreign = foreign, local
	}
	doc := registryhome.Document{Agent: cursorHarness, Files: map[string][]byte{foreign: []byte("first")}}
	saved, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	if err := restoreRegistryHome(home, cursorHarness, saved); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(home, local)
	if got, err := os.ReadFile(file); err != nil || string(got) != "first" {
		t.Fatal("the Cursor credential was not restored in the local file store")
	}
	if _, changed, _, err := refreshedRegistryDocument(home, saved); err != nil || changed {
		t.Fatal("moving platforms changed the account revision without a credential change")
	}
	if err := os.WriteFile(file, []byte("second"), 0600); err != nil {
		t.Fatal(err)
	}
	updated, changed, reduced, err := refreshedRegistryDocument(home, saved)
	next, ok := registryhome.Decode(updated)
	if err != nil || !changed || reduced || !ok || len(next.Files) != 1 || string(next.Files[local]) != "second" {
		t.Fatal("refresh lost the credential rotated on the new platform")
	}
}

func TestRegistryWireOnlyReportsExplicitAuthenticationRefusal(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		reply string
		want  error
	}{
		{`{"jsonrpc":"2.0","id":1,"error":{"code":-32000}}`, acpSignedOut},
		{`{"jsonrpc":"2.0","id":1,"error":{"code":-32603}}`, acpSetupFailed},
		{`{"jsonrpc":"2.0","id":2,"error":{"code":-32000}}`, acpSetupFailed},
	} {
		w := registryWire{in: json.NewEncoder(io.Discard), out: bufio.NewScanner(strings.NewReader(tc.reply))}
		if err := w.call(t.Context(), "session/new", map[string]any{}, &struct{}{}); !errors.Is(err, tc.want) {
			t.Fatalf("got %v, want %v", err, tc.want)
		}
	}
}

func TestAntigravityAccountUsesSameFileStoreForLoginAndChat(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	launch := adapterLaunch{Registry: true, Harness: antigravityProfile.nativeRegistryID, SignIn: &harnessSignIn{Home: home}}
	env, ok := registryEnvironment(nil, launch)
	if !ok || !slices.Contains(env, antigravityFileStorage) || !slices.Contains(antigravityEnvironment(launch), antigravityFileStorage) {
		t.Fatal("registry and profile must both use the private file store")
	}
	local := filepath.Join(antigravityConfigHome(home), antigravityScope)
	foreign := agyScopeMac
	if runtime.GOOS == "darwin" {
		foreign = agyScopeLinux
	}
	doc := registryhome.Document{Agent: launch.Harness, NativeACP: true, Files: map[string][]byte{antigravityToken: []byte("fixture-token"), foreign: []byte("fixture-scope")}}
	raw, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	if err = restoreRegistryHome(home, doc.Agent, raw); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(local); err != nil || string(b) != "fixture-scope" {
		t.Fatal("restored scope unavailable on this platform")
	}
	if _, changed, _, err := refreshedRegistryDocument(home, raw); err != nil || changed {
		t.Fatal("relocation changed the saved account")
	}
}
