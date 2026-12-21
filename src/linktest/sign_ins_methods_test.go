package linktest

import (
	"bytes"
	"context"
	"encoding/json"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// G11 exercises the real server and client with the scripted harnesses. The keys and cloud
// cases have separate fixtures so that a missing platform catalogue cannot hide a key failure.
// Each builds the client helper, enrols a machine, and starts multiple leads.
const (
	methodClaudeKey   = "fixture-Anthropic-key-G11-S0nt+ab/"
	methodCodexKey    = "fixture-OpenAI-key-G11-So72+cd/"
	methodAWSKeyID    = "fixture-AWS-key-id-G11-5pm1+xy/"
	methodAWSSecret   = "fixture-AWS-secret-G11-xje1+ef/"
	methodFoundryKey  = "fixture-Foundry-key-G11-C1re+gh/"
	methodPrivateBody = "fixture-Vertex-private-key-G11-mHo4+ij/"
	methodPrivateKey  = "-----BEGIN PRIVATE KEY-----\n" + methodPrivateBody + "\n-----END PRIVATE KEY-----\n"
	methodDelivered   = "G11 redaction probe delivered."
	methodUsageTokens = 42
)

type methodCase struct {
	harness, name, key, platform, selector, fileEnv string
	variables                                       map[string]string
	credentials                                     []byte
	secrets                                         []string
}

func methodCases() []methodCase {
	vertexFile, err := json.Marshal(map[string]string{"type": "service_account", "private_key": methodPrivateKey})
	if err != nil {
		panic("The synthetic credentials could not be encoded.")
	}
	return []methodCase{
		{harness: "claude", name: "Claude key", key: methodClaudeKey, secrets: []string{methodClaudeKey}},
		{harness: "codex", name: "Codex key", key: methodCodexKey, secrets: []string{methodCodexKey}},
		{harness: "claude", name: "Bedrock account", platform: "bedrock", selector: "CLAUDE_CODE_USE_BEDROCK",
			variables: map[string]string{
				"AWS_REGION": "us-east-1", "AWS_ACCESS_KEY_ID": methodAWSKeyID, "AWS_SECRET_ACCESS_KEY": methodAWSSecret,
			},
			secrets: []string{methodAWSKeyID, methodAWSSecret}},
		{harness: "claude", name: "Vertex account", platform: "vertex", selector: "CLAUDE_CODE_USE_VERTEX",
			variables: map[string]string{"CLOUD_ML_REGION": "us-east5", "ANTHROPIC_VERTEX_PROJECT_ID": "fixture-project"},
			fileEnv:   "GOOGLE_APPLICATION_CREDENTIALS", credentials: vertexFile,
			secrets: []string{string(vertexFile), methodPrivateKey, methodPrivateBody}},
		{harness: "claude", name: "Foundry account", platform: "foundry", selector: "CLAUDE_CODE_USE_FOUNDRY",
			variables: map[string]string{"ANTHROPIC_FOUNDRY_RESOURCE": "fixture-resource", "ANTHROPIC_FOUNDRY_API_KEY": methodFoundryKey},
			secrets:   []string{methodFoundryKey}},
	}
}

func (c methodCase) request() *webv1.AddSignInRequest {
	request := &webv1.AddSignInRequest{Harness: c.harness, Name: c.name}
	if c.key != "" {
		request.Secret = &webv1.AddSignInRequest_ApiKey{ApiKey: c.key}
		return request
	}
	document := &webv1.PlatformSecret{Platform: c.platform, CredentialsFile: c.credentials}
	for _, name := range slices.Sorted(maps.Keys(c.variables)) {
		document.Variables = append(document.Variables, &webv1.SecretVariable{Name: name, Value: c.variables[name]})
	}
	request.Secret = &webv1.AddSignInRequest_Platform{Platform: document}
	return request
}

func (c methodCase) expectedEnvironment() map[string]string {
	env := maps.Clone(c.variables)
	if env == nil {
		env = make(map[string]string)
	}
	switch {
	case c.harness == "codex":
		env["OPENAI_API_KEY"] = c.key
	case c.key != "":
		env["ANTHROPIC_API_KEY"] = c.key
	default:
		env[c.selector] = "1"
	}
	return env
}

func (c methodCase) forms() []string {
	var forms []string
	for _, secret := range c.secrets {
		forms = append(forms, signInForms(secret)...)
	}
	slices.Sort(forms)
	return slices.Compact(forms)
}

// methodFramesConfig opts the scripted harness into G11 and names the variables to observe.
type methodFramesConfig struct {
	Methods   bool     `json:"methods"`
	Variables []string `json:"variables,omitempty"`
	FileEnv   string   `json:"file_env,omitempty"`
	Report    string   `json:"report,omitempty"`
}

type methodSeen struct {
	Accepted        bool              `json:"accepted"`
	Environment     map[string]string `json:"environment"`
	CredentialsPath string            `json:"credentials_path"`
	CredentialsMode uint32            `json:"credentials_mode"`
	CredentialsSHA  string            `json:"credentials_sha256"`
	CodexHome       string            `json:"codex_home"`
}

type methodLoginSeen struct {
	Method    string `json:"method"`
	Type      string `json:"type"`
	KeySHA256 string `json:"key_sha256"`
}

func methodFrames(c methodCase, report string) methodFramesConfig {
	return methodFramesConfig{
		Methods: true, Variables: slices.Sorted(maps.Keys(c.expectedEnvironment())),
		FileEnv: c.fileEnv, Report: report,
	}
}

func readMethodReport(t *testing.T, path string, report any) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil || json.Unmarshal(data, report) != nil {
		t.Fatal("The scripted harness did not write a readable sign-in report.")
	}
}

func requireMethodReport(t *testing.T, c methodCase, path string) methodSeen {
	t.Helper()
	var seen methodSeen
	readMethodReport(t, path, &seen)
	if !seen.Accepted {
		t.Fatal("The scripted harness refused the launch's sign-in.")
	}
	for name, value := range c.expectedEnvironment() {
		if seen.Environment[name] != signInDigest(value) {
			t.Errorf("The scripted harness did not receive the expected value of %s.", name)
		}
	}
	if c.fileEnv != "" && (seen.CredentialsPath == "" ||
		seen.CredentialsMode != 0o600 || seen.CredentialsSHA != signInDigest(string(c.credentials))) {
		t.Fatal("The scripted harness did not read the expected credentials file with mode 0600.")
	}
	if c.harness == "codex" {
		var login methodLoginSeen
		readMethodReport(t, path+".login", &login)
		if login.Method != "account/login/start" || login.Type != "apiKey" || login.KeySHA256 != signInDigest(c.key) {
			t.Fatal("The scripted Codex app-server did not receive account/login/start with the expected apiKey.")
		}
	}
	return seen
}

// TestSignInMethodFrames verifies that the scripted harness reports the actual launch values and
// that the Codex report comes from an app-server receiving a frame. It needs no server or client.
func TestSignInMethodFrames(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	standIn := buildSprintSixStandIn(t, dir)
	codex := filepath.Join(dir, "codex")
	if err := os.Link(standIn, codex); err != nil {
		t.Fatal("Could not install the scripted Codex app-server.")
	}
	for _, c := range methodCases() {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			work := t.TempDir()
			report := filepath.Join(work, "observed.json")
			scenario, err := json.Marshal(map[string]any{
				"codex": c.harness == "codex", "sign_ins": methodFrames(c, report),
			})
			if err != nil || os.WriteFile(filepath.Join(work, "scenario.json"), scenario, 0o600) != nil {
				t.Fatal("Could not write the method scenario.")
			}
			command := exec.CommandContext(t.Context(), standIn, filepath.Join(work, "scenario.json"))
			command.Env = []string{"HOME=" + work, "CODEX_HOME=" + work, "CODEX_PATH=" + codex,
				"DEFAULT_AUTH_REQUEST={\"methodId\":\"api-key\"}"}
			if c.harness == "claude" {
				command.Env = []string{"HOME=" + work, "CLAUDE_CONFIG_DIR=" + work}
			} else if os.WriteFile(filepath.Join(work, "config.toml"),
				[]byte("cli_auth_credentials_store = \"ephemeral\"\n"), 0o600) != nil {
				t.Fatal("Could not configure the scripted Codex home.")
			}
			for name, value := range c.expectedEnvironment() {
				command.Env = append(command.Env, name+"="+value)
			}
			if c.fileEnv != "" {
				file := filepath.Join(work, "credentials.json")
				if os.WriteFile(file, c.credentials, 0o600) != nil {
					t.Fatal("Could not write the synthetic credentials file.")
				}
				command.Env = append(command.Env, c.fileEnv+"="+file)
			}
			command.Stdin = strings.NewReader("{\"id\":1,\"method\":\"initialize\"}\n")
			if err := command.Run(); err != nil {
				t.Fatalf("The scripted harness exited with %v.", err)
			}
			requireMethodReport(t, c, report)
		})
	}
}

func TestSignInMethodsKeys(t *testing.T) {
	t.Parallel()
	f := newSignInFixture(t)
	for _, c := range methodCases() {
		if c.key == "" {
			continue
		}
		t.Run(c.name, func(t *testing.T) {
			// Serial. The cases share the parent fixture (f).
			m := newMethodMachine(t, f, c.harness, []methodCase{c})
			signIn := addMethodSignIn(t, f, c)
			agent, start, _ := runMethodLead(t, m, signIn.GetId(), c)
			requireWindowlessUsage(t, f, signIn.GetId())
			requireNoMethodSecrets(t, m, c.forms(), "", start, agent)
		})
	}
}

func TestSignInMethodsCloudPlatforms(t *testing.T) {
	t.Parallel()
	f := newSignInFixture(t)
	platforms := watchedMethodPlatforms(t, f)
	if len(platforms) == 0 {
		t.Skip("The server advertises no Claude Code cloud platforms. This check waits for s2-signin-methods-preflight.")
	}
	m := newMethodMachine(t, f, "claude", methodCases())
	for _, c := range methodCases() {
		if c.platform == "" {
			continue
		}
		t.Run(c.platform, func(t *testing.T) {
			// Serial. The cases share the parent fixture (f, m).
			fields := platforms[c.platform]
			if fields == nil {
				t.Errorf("WatchSignInMethods did not offer %s for Claude Code.", c.platform)
			} else {
				for name := range c.variables {
					if !slices.Contains(fields.GetVariables(), name) {
						t.Errorf("The %s catalogue did not offer %s.", c.platform, name)
					}
				}
				if c.fileEnv != "" && !fields.GetCredentialsFile() {
					t.Errorf("The %s catalogue did not offer a credentials file.", c.platform)
				}
			}
			signIn := addMethodSignIn(t, f, c)

			// The same accepted document becomes invalid with one foreign variable.
			rejected := c.request()
			rejected.Name += " invalid"
			rejected.GetPlatform().Variables = append(rejected.GetPlatform().Variables,
				&webv1.SecretVariable{Name: "LGTM_G11_UNLISTED", Value: "fixture-outside-platform-list"})
			if _, err := f.signIns.AddSignIn(t.Context(), keyed(rejected)); connect.CodeOf(err) != connect.CodeInvalidArgument {
				t.Errorf("AddSignIn with an unlisted %s variable returned %s, want invalid_argument.", c.platform, connect.CodeOf(err))
			}

			agent, start, seen := runMethodLead(t, m, signIn.GetId(), c)
			requireWindowlessUsage(t, f, signIn.GetId())
			if c.fileEnv != "" {
				requireInside(t, seen.CredentialsPath, filepath.Join(m.opts.StateDir, "sign-ins", "claude", signIn.GetId()), c.fileEnv)
				info, err := os.Lstat(seen.CredentialsPath)
				if err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0o600 {
					t.Fatal("The credential path does not name a regular file with mode 0600.")
				}
			}
			requireNoMethodSecrets(t, m, c.forms(), seen.CredentialsPath, start, agent)
		})
	}
}

func watchedMethodPlatforms(t *testing.T, f *signInFixture) map[string]*webv1.PlatformFields {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), signInWait)
	defer cancel()
	watch, err := f.signIns.WatchSignInMethods(ctx, connect.NewRequest(&webv1.WatchSignInMethodsRequest{}))
	if err != nil {
		t.Fatalf("Could not watch sign-in methods (%s).", connect.CodeOf(err))
	}
	defer watch.Close()
	if !watch.Receive() || watch.Msg().GetAll() == nil {
		t.Fatal("The sign-in methods watch did not send its catalogue.")
	}
	fields := make(map[string]*webv1.PlatformFields)
	for _, harness := range watch.Msg().GetAll().GetHarnesses() {
		if harness.GetHarness() == "claude" {
			for _, platform := range harness.GetPlatforms() {
				fields[platform.GetPlatform()] = platform
			}
		}
	}
	return fields
}

// newMethodMachine reuses the sign-in fixture's real link relay and start tracking. G11 supplies
// its own scenario so that the older subscription checks keep their original frames.
func newMethodMachine(t *testing.T, f *signInFixture, harness string, cases []methodCase) *signInMachine {
	t.Helper()
	m := &signInMachine{f: f, log: &rawLog{next: new(diagnostics)}, commands: make(map[string]*linkv1.StartAgent)}
	m.opts = newClient(t, m.log.next)
	m.opts.Stderr = m.log
	installVersionProbe(t, &m.opts)
	m.home = m.opts.Getenv("HOME")
	m.root = filepath.Join(m.home, "repositories")
	m.scripts = filepath.Join(m.home, "scripts")
	m.markers = filepath.Join(m.home, "markers")
	for _, dir := range []string{m.root, m.scripts, m.markers} {
		if os.Mkdir(dir, 0o700) != nil {
			t.Fatal("Could not create a folder of the machine's home.")
		}
	}
	plantOwnerClaude(t, m.home)
	plantOwnerCodex(t, m.home)
	if harness == "codex" {
		probe := "#!/bin/sh\nprintf '%s\\n' '" + sprintEightCodexVersion + "'\n"
		if os.WriteFile(filepath.Join(m.home, "bin", "codex"), []byte(probe), 0o700) != nil ||
			os.Link(f.tools.AdapterPath, filepath.Join(m.scripts, "codex")) != nil {
			t.Fatal("Could not install the scripted Codex and its version probe.")
		}
	}
	session := modelPolicySession()
	session.modes = append(slices.Clone(session.modes), sprintEightCodexModes...)
	writeMethodScenario(t, filepath.Join(m.scripts, "describe.json"), map[string]any{
		"version": session.version, "session_id": "describe-methods",
		"options":  session.config(session.modes[0].id, session.models[0].id, session.efforts[0].id, session.efforts),
		"sign_ins": methodFramesConfig{Methods: true},
	})
	m.relay = startRelayWithControls(t, f.server.Link(), relayControls{beforeReply: func(_ context.Context, frame *linkv1.OpenResponse) bool {
		command := frame.GetCommand()
		start := command.GetStartAgent()
		if start == nil {
			return true
		}
		m.mu.Lock()
		defer m.mu.Unlock()
		id := command.GetId()
		if _, written := m.commands[id]; written {
			return true
		}
		index := slices.IndexFunc(cases, func(c methodCase) bool { return c.name == openingGoal(start) })
		if index < 0 {
			m.failed = true
			return true
		}
		var scenario map[string]any
		if json.Unmarshal(m.config(id, start), &scenario) != nil {
			m.failed = true
			return true
		}
		c := cases[index]
		scenario["sign_ins"] = methodFrames(c, m.marker(id, "sign-in.json"))
		model := accountUsageOpus
		if harness == "codex" {
			scenario["codex"], scenario["options"] = true, sprintEightCodexOptions()
			model = accountUsageSol
		}
		usage := accountUsageTurn{Quota: []map[string]any{quotaRow(model, 30, 0, 0, 12)}}
		if harness == "claude" {
			usage.RateLimits = []map[string]any{claudeRateLimit("five_hour", "allowed_warning", 0.93, accountUsageHours(3))}
		}
		scenario["usage"] = map[string]any{"turns": []accountUsageTurn{usage}}
		scenario["turns"] = [][]sprintSevenAction{{sevenText(strings.Join(c.forms(), " | ") + " | " + methodDelivered)}}
		body, err := json.Marshal(scenario)
		if err != nil || writeLifecycleFile(filepath.Join(m.scripts, id+".json"), body) != nil {
			m.failed = true
		}
		m.starts = append(m.starts, id)
		m.commands[id] = start
		return true
	}})
	joinOptions := m.opts
	joinOptions.Stderr = m.log.next
	m.id = join(t, f.page, joinOptions, m.relay.address)
	writeItemSevenSettings(t, m.opts.StateDir, m.root, 8)
	tools := f.tools
	tools.ScriptDirectory = m.scripts
	attachSprintFiveRunner(&m.opts, tools)
	approve(t, f.page, m.id, "Method fixture "+harness)
	m.run = startClient(t, m.opts)
	waitFor(t, signInWait, "the online machine to report "+harness, func() bool {
		machines, _ := snapshot(t.Context(), f.page)
		for _, machine := range machines {
			if machine.GetId() == m.id && machine.GetState() == webv1.ClientState_CLIENT_STATE_ONLINE {
				return slices.ContainsFunc(machine.GetHarnesses(), func(installed *webv1.InstalledHarness) bool {
					return installed.GetHarness() == harness
				})
			}
		}
		return false
	})
	return m
}

func writeMethodScenario(t *testing.T, path string, scenario map[string]any) {
	t.Helper()
	body, err := json.Marshal(scenario)
	if err != nil || writeLifecycleFile(path, body) != nil {
		t.Fatal("Could not write the method description scenario.")
	}
}

func addMethodSignIn(t *testing.T, f *signInFixture, c methodCase) *webv1.SignIn {
	t.Helper()
	reply, err := f.signIns.AddSignIn(t.Context(), keyed(c.request()))
	if err != nil {
		t.Fatalf("The server refused AddSignIn for %s (%s).", c.name, connect.CodeOf(err))
	}
	want := webv1.SignInKind_SIGN_IN_KIND_KEY
	if c.platform != "" {
		want = webv1.SignInKind_SIGN_IN_KIND_PLATFORM
	}
	signIn := reply.Msg.GetSignIn()
	if signIn.GetId() == "" || signIn.GetKind() != want || signIn.GetPlatform() != c.platform {
		t.Fatal("AddSignIn returned the wrong sign-in kind or platform.")
	}
	return signIn
}

func runMethodLead(t *testing.T, m *signInMachine, signInID string, c methodCase) (agent, startID string, seen methodSeen) {
	t.Helper()
	m.f.check(t, signInID)
	m.f.waitState(t, signInID, m.id, works)
	m.f.modelsOnce.Do(func() { m.f.server.KeepModelDefaults(t, newPairedID()) })
	repository := m.addRepository(t)
	waitFor(t, signInWait, "the machine to accept the "+c.name+" project", func() bool {
		reply, err := m.f.projects.CreateProject(t.Context(), keyed(&webv1.CreateProjectRequest{
			ClientId: m.id, RepositoryId: repository, Goal: c.name, Harness: c.harness, SignInId: &signInID,
		}))
		if connect.CodeOf(err) == connect.CodeUnavailable {
			return false
		}
		if err != nil || reply.Msg.GetLeadAgentId() == "" {
			t.Fatalf("CreateProject refused the %s lead (%s).", c.name, connect.CodeOf(err))
		}
		agent = reply.Msg.GetLeadAgentId()
		return true
	})
	startID, start := m.latestStart(t, agent, 0)
	if start.GetSignInId() != signInID {
		t.Fatal("The start did not name the sign-in the owner selected.")
	}
	m.waitMarker(t, startID, "sign-in.json")
	seen = requireMethodReport(t, c, m.marker(startID, "sign-in.json"))
	m.f.idle(t, agent, "the "+c.name+" lead to finish its first turn")
	waitFor(t, signInWait, "the redaction probe to reach the thread", func() bool {
		return hasText(m.f.thread(t, agent), methodDelivered)
	})
	if c.harness == "codex" {
		if seen.CodexHome != m.agentHome(agent) {
			t.Fatal("The key start did not use the agent's own Codex home.")
		}
		if _, err := os.Lstat(filepath.Join(seen.CodexHome, "auth.json")); !os.IsNotExist(err) {
			t.Fatal("The Codex key start left auth.json in its home.")
		}
	}
	return agent, startID, seen
}

func requireWindowlessUsage(t *testing.T, f *signInFixture, signInID string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), signInWait)
	defer cancel()
	watch, err := f.usage.WatchAccountUsage(ctx, connect.NewRequest(&webv1.WatchAccountUsageRequest{}))
	if err != nil {
		t.Fatalf("Could not watch account usage (%s).", connect.CodeOf(err))
	}
	defer watch.Close()
	if !watch.Receive() {
		t.Fatal("The account usage watch did not send its snapshot.")
	}
	var accounts []*webv1.AccountUsage
	for _, account := range watch.Msg().GetAll().GetAccounts() {
		if account.GetSignInId() == signInID {
			accounts = append(accounts, account)
		}
	}
	if len(accounts) != 1 || !accounts[0].GetSignedIn() || accounts[0].GetAccountId() == "" {
		t.Fatal("Usage did not show one signed-in account tied to the sign-in.")
	}
	if len(accounts[0].GetLimits()) != 0 {
		t.Error("Usage reported limit windows for a key or a cloud platform.")
	}

	now := time.Now()
	for _, days := range []int{1, 7, 30} {
		reply, err := f.usage.GetUsage(ctx, connect.NewRequest(&webv1.GetUsageRequest{
			From: timestamppb.New(now.AddDate(0, 0, -days)), Until: timestamppb.New(now),
			Filters: []*webv1.UsageFilter{usageFilter(webv1.UsageDimension_USAGE_DIMENSION_ACCOUNT, accounts[0].GetAccountId())},
		}))
		if err != nil {
			t.Fatalf("Could not read %d days of account usage (%s).", days, connect.CodeOf(err))
		}
		if got := reply.Msg.GetParentTotal().GetTokens(); got != methodUsageTokens {
			t.Errorf("Usage for %d days counted %d tokens for the sign-in, want %d.", days, got, methodUsageTokens)
		}
	}
}

func requireNoMethodSecrets(t *testing.T, m *signInMachine, forms []string, credentialsPath, start, agent string) {
	t.Helper()
	contains := func(body []byte) bool {
		return slices.ContainsFunc(forms, func(form string) bool { return bytes.Contains(body, []byte(form)) })
	}
	db := m.f.db
	ctx := t.Context()
	tables, err := db.Query(ctx, `SELECT quote_ident(table_schema) || '.' || quote_ident(table_name)
FROM information_schema.tables WHERE table_type = 'BASE TABLE'
AND table_schema NOT IN ('pg_catalog', 'information_schema')`)
	if err != nil {
		t.Fatal("Could not list the tables for the database dump.")
	}
	names, err := pgx.CollectRows(tables, pgx.RowTo[string])
	if err != nil || len(names) == 0 {
		t.Fatal("Could not read the table names for the database dump.")
	}
	for _, name := range names {
		rows, err := db.Query(ctx, "SELECT t::text FROM "+name+" t")
		if err != nil {
			t.Fatalf("Could not dump the rows of %s.", name)
		}
		found := false
		for rows.Next() {
			var row string
			if err := rows.Scan(&row); err != nil {
				rows.Close()
				t.Fatalf("Could not read a row from %s.", name)
			}
			found = found || contains([]byte(row))
		}
		if rows.Err() != nil {
			t.Fatalf("Could not finish reading the rows of %s.", name)
		}
		if found {
			t.Errorf("The database table %s contains a form of a sign-in secret.", name)
		}
	}
	if contains([]byte(m.log.String())) || contains([]byte(m.f.serverLog.String())) {
		t.Error("A client or server log contains a form of a sign-in secret.")
	}
	thread := m.f.thread(t, agent)
	if !hasText(thread, methodDelivered) {
		t.Fatal("Could not read the thread containing the delivered redaction probe.")
	}
	for _, item := range thread {
		raw, err := proto.Marshal(item)
		jsonBody, jsonErr := protojson.Marshal(item)
		if err != nil || jsonErr != nil {
			t.Fatal("Could not read a recorded thread item.")
		}
		if contains(raw) || contains(jsonBody) {
			t.Error("The thread contains a form of a sign-in secret.")
			break
		}
	}
	journal, err := os.ReadFile(m.marker(start, "journal"))
	if err != nil || len(journal) == 0 {
		t.Fatal("Could not read the scripted harness's journal.")
	}
	if contains(journal) {
		t.Error("The scripted harness's journal contains a form of a sign-in secret.")
	}
	err = filepath.WalkDir(m.opts.StateDir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || !entry.Type().IsRegular() || path == credentialsPath {
			return err
		}
		raw, err := os.ReadFile(path)
		if err == nil && contains(raw) {
			relative, _ := filepath.Rel(m.opts.StateDir, path)
			t.Errorf("The client state file %s contains a form of a sign-in secret.", relative)
		}
		return err
	})
	if err != nil {
		t.Fatal("Could not inspect all regular files of the client's state folder.")
	}
}
