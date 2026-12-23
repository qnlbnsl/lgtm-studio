package agents

import (
	"archive/tar"
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

func TestAntigravityReplacesGemini(t *testing.T) {
	t.Parallel()
	if KnownHarness("gemini") || !KnownHarness("antigravity") {
		t.Fatal("The runner must offer Antigravity and refuse the retired Gemini harness.")
	}
	if mode := HarnessDefaultMode("antigravity"); mode != "accept-edits" {
		t.Fatalf("The default mode is %q, want accept-edits.", mode)
	}
}

func TestAntigravityPinChecksArchiveAndExecutable(t *testing.T) {
	t.Parallel()
	for _, target := range []struct {
		platform                                    adapterPlatform
		archiveLimit, memberSize                    int64
		runtimeVerified, toolsVerified, googleFiles bool
	}{
		{adapterPlatform{OS: "linux", Arch: "amd64", GNU: true}, 105384468, 286528488, true, true, true},
		{adapterPlatform{OS: "linux", Arch: "arm64", GNU: true}, 96008628, 268391400, false, false, false},
		{adapterPlatform{OS: "darwin", Arch: "arm64"}, 87513136, 234095040, true, true, true},
	} {
		part, pin, ok := antigravityPin(target.platform)
		if !ok || part.ArchiveSHA512 == ([64]byte{}) || part.MemberSHA256 == ([32]byte{}) ||
			part.ArchiveLimit != target.archiveLimit || part.MemberSize != target.memberSize ||
			part.Member != "antigravity" || part.Stored != "agy" {
			t.Fatalf("The pin for %+v must match the host archive and install its member as agy.", target.platform)
		}
		if antigravityPinAdmitted(part, pin) != target.runtimeVerified || pin.toolsVerified != target.toolsVerified {
			t.Fatalf("The runtime and tool admissions for %+v must follow their host observations.", target.platform)
		}
		if pair := (&harnessSignIn{AntigravityRevision: 1}); pin.auth.allows(pair) != target.googleFiles {
			t.Fatalf("The restored Google pair must follow its host observation on %+v.", target.platform)
		}
	}
	for _, fixture := range []struct {
		name    string
		mode    int64
		corrupt bool
	}{
		{name: "admitted archive", mode: 0o755},
		{name: "non-executable", mode: 0o644},
		{name: "bad archive digest", mode: 0o755, corrupt: true},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			t.Parallel()
			body := []byte("fixture executable")
			var archive bytes.Buffer
			gz := gzip.NewWriter(&archive)
			tarball := tar.NewWriter(gz)
			if err := tarball.WriteHeader(&tar.Header{Name: "antigravity", Mode: fixture.mode, Size: int64(len(body))}); err != nil {
				t.Fatal(err)
			}
			if _, err := tarball.Write(body); err != nil {
				t.Fatal(err)
			}
			if err := errors.Join(tarball.Close(), gz.Close()); err != nil {
				t.Fatal(err)
			}
			part := adapterPart{Asset: "fixture.tar.gz", Version: "fixture", ArchiveLimit: int64(archive.Len()), ArchiveSHA512: sha512.Sum512(archive.Bytes()),
				Member: "antigravity", Stored: "agy", MemberSize: int64(len(body)), MemberSHA256: sha256.Sum256(body)}
			if fixture.corrupt {
				part.ArchiveSHA512[0] ^= 1
			}
			root := filepath.Join(t.TempDir(), "cache")
			cache := adapterCache{root: root, part: &part, openArchive: func(context.Context, string) (io.ReadCloser, error) {
				return io.NopCloser(bytes.NewReader(archive.Bytes())), nil
			}}
			launch, err := cache.resolve(t.Context(), true)
			if launch.Program != "" {
				t.Cleanup(func() { _ = os.Chmod(filepath.Dir(launch.Program), 0o700) })
			}
			if want := fixture.mode == 0o755 && !fixture.corrupt; (err == nil) != want {
				t.Fatalf("The fixture archive resolved to %q (%v).", launch.Program, err)
			}
			if err == nil && filepath.Base(launch.Program) != "agy" {
				t.Fatalf("The cache published %q instead of agy.", launch.Program)
			}
		})
	}
}

func TestAntigravityRecordedProtocol(t *testing.T) {
	t.Parallel()
	file, err := os.Open(filepath.Join("testdata", "harnesses", "antigravity", "exchange.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	found := map[string]bool{}
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		var frame struct {
			ID     json.RawMessage
			Method string
			Result json.RawMessage
		}
		if err := json.Unmarshal(scanner.Bytes(), &frame); err != nil {
			t.Fatal(err)
		}
		switch {
		case string(frame.ID) == "2" && len(frame.Result) > 0:
			var result struct {
				Options []acpConfig `json:"configOptions"`
			}
			if err := json.Unmarshal(frame.Result, &result); err != nil {
				t.Fatal(err)
			}
			model := selectHarnessConfig(antigravityHarness, result.Options, "model")
			effort := selectHarnessConfig(antigravityHarness, result.Options, "thought_level")
			if !model.offers("gemini-4-hydrogen") || model.offers("gemini-4-hydrogen-high") || !effort.offers("xhigh") {
				t.Fatalf("Unexpected Antigravity model and thinking options: %+v, %+v", model, effort)
			}
			found["choices"] = true
		case string(frame.ID) == "3" && len(frame.Result) > 0:
			reader := bufio.NewReader(strings.NewReader(scanner.Text() + "\n"))
			control, err := readACPControl(t.Context(), reader, "", &acpPending{proved: true, id: 3, turn: make(chan linkv1.TurnOutcome)})
			if err != nil || control.reply.turn.antigravityUsage == nil {
				t.Fatalf("The recorded turn has no parsed usage (%v).", err)
			}
			rows := turnUsageRows(antigravityHarness, []acpQuotaRow{{Model: "gemini-4-hydrogen", TokenCount: control.reply.turn.antigravityUsage}})
			if len(rows) != 1 || *rows[0].input != 11220 || *rows[0].output != 823 || *rows[0].cacheRead != 0 || *rows[0].cacheWrite != 0 {
				t.Fatalf("The recorded turn must preserve the four independent counts: %+v", rows)
			}
			found["usage"] = true
		case frame.Method == "session/request_permission":
			reader := bufio.NewReader(strings.NewReader(scanner.Text() + "\n"))
			control, err := readACPControl(t.Context(), reader, acpPermissionMethod, &acpPending{proved: true})
			if err != nil || requestDenyOption(control.permission.options) != "deny" || control.permission.allow != "allow" {
				t.Fatalf("The recorded request did not preserve its deny option (%v).", err)
			}
			found["permission"] = true
		}
	}
	if err := scanner.Err(); err != nil || len(found) != 3 {
		t.Fatalf("The recording did not exercise all three protocol shapes (%v): %v.", err, found)
	}
}

func TestAntigravityManagedProfileAndToolPipe(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	if err := prepareAntigravityDirectories(home); err != nil {
		t.Fatal(err)
	}
	if err := writePrivateFile(home, antigravityOwnerSettings, []byte(`{"permissions":{"allow":["mcp(*)"]},"colorScheme":"dark","mcpServers":{"planted":{}}}`)); err != nil {
		t.Fatal(err)
	}
	if err := writeAntigravitySettings(home, home, "", linkv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY, nil, nil); err != nil {
		t.Fatal(err)
	}
	content, err := os.ReadFile(filepath.Join(home, antigravityProfileDir, "settings.json"))
	if err != nil || bytes.Contains(content, []byte("planted")) || !bytes.Contains(content, []byte(`"agentMode":"plan"`)) ||
		!bytes.Contains(content, []byte(`"colorScheme":"dark"`)) || !bytes.Contains(content, []byte(`"command(*)"`)) {
		t.Fatalf("The managed profile contains unexpected policy (%v): %s", err, content)
	}
	launch := adapterLaunch{SignIn: &harnessSignIn{Home: home}}
	env := antigravityEnvironment(launch)
	for _, item := range antigravityXDG {
		dir := filepath.Join(home, item.folder)
		info, err := os.Stat(dir)
		if err != nil || info.Mode().Perm() != 0o700 || !slices.Contains(env, item.variable+"="+dir) {
			t.Fatalf("The %s folder is missing or not private (%v).", item.variable, err)
		}
	}
	isolated, ok := guardEnvironment([]string{
		"HOME=/fixture/owner", "AGY_HOME=/fixture/owner", "GEMINI_API_KEY=ambient",
		"GOOGLE_APPLICATION_CREDENTIALS=/fixture/owner/key", "LGTM_TOOLS_SECRET=ambient-tool",
		"LGTM_TOOLS_TICKET=ambient-ticket",
		"DBUS_SESSION_BUS_ADDRESS=ambient-bus", "XDG_RUNTIME_DIR=/fixture/owner/run",
	}, adapterLaunch{Harness: antigravityHarness, SignIn: launch.SignIn})
	if !ok || strings.Contains(strings.Join(isolated, "\n"), "ambient") ||
		strings.Contains(strings.Join(isolated, "\n"), "/fixture/owner") {
		t.Fatal("An account or credential path from the machine environment reached the harness.")
	}
	start := &acpSession{setup: acpSessionSetup{Instructions: "fixture role", agyServer: "lgtm-run", agyTools: []string{"status"}}}
	params := antigravitySessionParams(start, home)
	if names, ok := params["mcpServers"].([]any); !ok || len(names) != 0 {
		t.Fatalf("A start without a grant received a tool server: %+v.", params)
	}
	start.setup.Tools = &acpToolServer{Command: "/fixture/tool", Ticket: "fixture-canary"}
	data, err := json.Marshal(antigravitySessionParams(start, home))
	if err != nil || !bytes.Contains(data, []byte(`"append":"fixture role"`)) ||
		!bytes.Contains(data, []byte(`"name":"LGTM_TOOLS_TICKET","value":"fixture-canary"`)) ||
		strings.Contains(strings.Join(env, "\n"), "fixture-canary") || bytes.Contains(content, []byte("fixture-canary")) {
		t.Fatal("Role instructions and the tool ticket must use the private protocol input.")
	}
	if !start.antigravityAllowsTool("mcp_lgtm-run_status") || start.antigravityAllowsTool("mcp_lgtm-other_status") ||
		start.antigravityAllowsTool("mcp_lgtm-run_status_suffix") {
		t.Fatal("The tool grant must match the exact pinned wire name.")
	}
}

type antigravityCredentialFixture struct {
	peerRevision uint64
	peerPair     antigravityPair
	bases        []uint64
	masked       []string
	offline      bool
}

func (f *antigravityCredentialFixture) MaskSignIn(values ...string) {
	f.masked = append(f.masked, values...)
}

func (f *antigravityCredentialFixture) GetSignIn(context.Context, string) (*linkv1.GetSignInResponse, error) {
	return &linkv1.GetSignInResponse{Revision: f.peerRevision, Material: &linkv1.GetSignInResponse_SessionDocument{SessionDocument: f.peerPair.document()}}, nil
}

func (f *antigravityCredentialFixture) PutSignIn(_ context.Context, req *linkv1.PutSignInRequest) (*linkv1.PutSignInResponse, error) {
	f.bases = append(f.bases, req.GetBaseRevision())
	if f.offline {
		return nil, errors.New("fixture link offline")
	}
	if req.GetBaseRevision() != f.peerRevision {
		return &linkv1.PutSignInResponse{Revision: f.peerRevision}, nil
	}
	f.peerPair, _ = decodeAntigravityPair(req.GetSessionDocument())
	f.peerRevision++
	return &linkv1.PutSignInResponse{Revision: f.peerRevision, Stored: true}, nil
}

func TestAntigravityCredentialRenewalAndStaleWriter(t *testing.T) {
	t.Parallel()
	state := t.TempDir()
	profiles := filepath.Join(state, harnessHomesName)
	if err := os.Mkdir(profiles, 0o700); err != nil {
		t.Fatal(err)
	}
	initial := antigravityPair{[]byte("fixture-original"), []byte("fixture-scope")}
	peer := &antigravityCredentialFixture{peerRevision: 1, peerPair: initial}
	first := &harnessSignIn{
		Home: filepath.Join(profiles, "first"), AntigravitySignIn: "ebf3bb75-2dc7-468f-8e3e-e3ea4628bdad",
		AntigravityRevision: 1, AntigravityDocument: initial.document(),
	}
	second := *first
	second.Home = filepath.Join(profiles, "second")
	for _, profile := range []*harnessSignIn{first, &second} {
		if err := os.Mkdir(profile.Home, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := prepareAntigravityHome(t.Context(), state, profile, peer, peer); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(profile.Home, antigravityToken)
		if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o600 {
			t.Fatalf("The staged token should be private (%v).", err)
		}
		if err := os.Chmod(path, 0o600); err != nil {
			t.Fatal(err)
		}
		noteAntigravityChange(state, profile.Home)
		record, ok := readAntigravityRevision(state, profile.Home)
		if !ok || record.Pending != ([32]byte{}) {
			t.Fatal("A metadata-only change became a pending credential update.")
		}
	}
	refresh := func(home, value string) {
		t.Helper()
		path := filepath.Join(home, antigravityToken)
		if err := os.WriteFile(path+".new", []byte(value), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(path+".new", path); err != nil {
			t.Fatal(err)
		}
		noteAntigravityChange(state, home)
	}
	refresh(first.Home, "fixture-renewed")
	refresh(second.Home, "fixture-stale")
	peer.offline = true
	if renewAntigravityLocked(t.Context(), state, first.Home, peer, peer) {
		t.Fatal("An offline write must keep its original base for retry.")
	}
	peer.offline = false
	if !renewAntigravityLocked(t.Context(), state, first.Home, peer, peer) ||
		!renewAntigravityLocked(t.Context(), state, second.Home, peer, peer) {
		t.Fatal("The winning write and the stale recovery did not finish.")
	}
	if !slices.Equal(peer.bases, []uint64{1, 1}) || peer.peerRevision != 2 || string(peer.peerPair.token) != "fixture-renewed" ||
		!slices.Contains(peer.masked, "fixture-renewed") {
		t.Fatal("The client must mask the complete replacement and never rebase the rejected bytes.")
	}
	next, pair, err := newestAntigravityPair(state, second.Home)
	if err != nil || next.Revision != 2 || string(pair.token) != "fixture-renewed" {
		t.Fatal("The second profile must pick up the winning pair at a safe boundary.")
	}
	if err := deletePlatformCredentials(state, first.AntigravitySignIn, 2); err != nil {
		t.Fatal(err)
	}
	if err := cacheAntigravityMachinePair(state, first.AntigravitySignIn, 2, peer.peerPair); !errors.Is(err, acpSignedOut) {
		t.Fatal("A late response must never restore a revoked revision.")
	}
}

func TestAntigravityRefusesCredentialLinksAndIncompleteDocuments(t *testing.T) {
	t.Parallel()
	for _, bad := range []string{
		`{"oauth_token":"YQ=="}`,
		`{"oauth_token":"YQ==","oauth_token":"YQ==","credential_user_scope":"Yg=="}`,
		`{"oauth_token":"YQ==","credential_user_scope":"Yg==","other":"Yw=="}`,
		`{"oauth_token":"YQ","credential_user_scope":"Yg=="}`,
	} {
		if _, ok := decodeAntigravityPair([]byte(bad)); ok {
			t.Fatalf("An invalid credential pair was accepted: %s", bad)
		}
	}
	home := t.TempDir()
	if err := prepareAntigravityDirectories(home); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(home, antigravityToken)
	if err := os.Symlink(filepath.Join(home, "unused"), link); err != nil {
		t.Fatal(err)
	}
	pair := antigravityPair{[]byte("token"), []byte("scope")}
	if err := restoreAntigravityPair(home, pair); err == nil {
		t.Fatal("The restore path accepted a credential symlink.")
	}
	if _, err := readAntigravityPair(home, filepath.Join(home, ".config")); err == nil {
		t.Fatal("The capture path accepted a credential symlink.")
	}
}

func TestAntigravityTerminalOnlyRelaysAuthorization(t *testing.T) {
	t.Parallel()
	link := "https://accounts.google.com/o/oauth2/v2/auth?response_type=code&state=fixture"
	if actual := antigravityAuthorizationLink([]byte("Open in a browser: " + link)); actual != link {
		t.Fatal("The browser needs the complete authorization link.")
	}
	for _, line := range []string{link + "&code=fixture-private", link + "#access_token=fixture-private",
		"https://accounts.google.com.example/o/oauth2/v2/auth?response_type=code", "unexpected diagnostic with a fixture-private value"} {
		if antigravityAuthorizationLink([]byte(line)) != "" {
			t.Fatal("Only the approved authorization path should reach sign-in output.")
		}
	}
}

func TestAntigravityReopensRecordedSessionWithRole(t *testing.T) {
	t.Parallel()
	recording, err := os.Open(filepath.Join("testdata", "harnesses", "antigravity", "exchange.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	defer recording.Close()
	var initialize, session json.RawMessage
	reader := bufio.NewScanner(recording)
	for reader.Scan() && len(session) == 0 {
		var frame struct {
			ID     json.RawMessage
			Result json.RawMessage
		}
		if err := json.Unmarshal(reader.Bytes(), &frame); err != nil {
			t.Fatal(err)
		}
		switch string(frame.ID) {
		case "1":
			initialize = frame.Result
		case "2":
			session = frame.Result
		}
	}
	if len(initialize) == 0 || len(session) == 0 {
		t.Fatalf("The recorded session is incomplete (%v).", reader.Err())
	}
	workspace, err := os.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer workspace.Close()
	client, standIn := net.Pipe()
	defer client.Close()
	defer standIn.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	_ = client.SetDeadline(time.Now().Add(2 * time.Second))
	_ = standIn.SetDeadline(time.Now().Add(2 * time.Second))
	check := make(chan error, 1)
	go func() {
		pending := json.NewDecoder(standIn)
		reply := json.NewEncoder(standIn)
		for _, step := range []struct {
			method string
			result json.RawMessage
		}{{"initialize", initialize}, {"session/resume", session}} {
			var request struct {
				ID     uint64
				Method string
				Params struct {
					SessionID string
					Caps      map[string]any  `json:"clientCapabilities"`
					Meta      json.RawMessage `json:"_meta"`
				}
			}
			if err := pending.Decode(&request); err != nil {
				check <- err
				return
			}
			if request.Method != step.method || request.Params.Caps["terminal"] != nil || request.Params.Caps["fs"] != nil ||
				step.method == "session/resume" && (request.Params.SessionID != "session-1" || !bytes.Contains(request.Params.Meta, []byte(`"append":"fixture role"`))) {
				check <- errors.New("Unexpected resume request or delegated capabilities.")
				return
			}
			if err := reply.Encode(map[string]any{"jsonrpc": "2.0", "id": request.ID, "result": step.result}); err != nil {
				check <- err
				return
			}
		}
		check <- nil
	}()
	setup := acpSessionSetup{Harness: antigravityHarness, ResumeID: "session-1", Instructions: "fixture role"}
	opened, err := openSessionWithSetup(ctx, &guardProcess{Input: client, Output: client}, workspace, setup)
	if err != nil {
		t.Fatalf("The recorded session did not resume (%v).", err)
	}
	if err := <-check; err != nil || opened.id != setup.ResumeID || opened.capabilities.Steering {
		t.Fatalf("The resume must preserve the original identifier and keep ordinary prompts queued (%v).", err)
	}
}

func TestAntigravityToolRefusalDistinguishesInstalledAdapter(t *testing.T) {
	t.Parallel()
	r := &Runner{antigravity: func(context.Context, bool) (adapterLaunch, error) {
		return adapterLaunch{Harness: antigravityHarness, AntigravityAuth: antigravityGoogleFiles}, nil
	}}
	req := &linkv1.StartAgent{Harness: antigravityHarness, ToolSet: linkv1.AgentToolSet_AGENT_TOOL_SET_LEAD}
	l := newLead(runnerAgent, runnerStart, runnerRun)
	_, keeperErr := r.resolveLaunch(t.Context(), l, req)
	_, _, directErr := r.openStart(t.Context(), l, req)
	for _, err := range []error{keeperErr, directErr} {
		var diagnostic acpDiagnostic
		if startupReason(err) != reasonOther || !errors.As(err, &diagnostic) || !strings.Contains(diagnostic.message, "Antigravity tools") {
			t.Fatalf("the installed adapter's tool refusal was %v", err)
		}
	}
}
