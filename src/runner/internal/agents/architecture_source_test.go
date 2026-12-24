package agents

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	keeperv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/keeper/v1"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/checkout"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/folders"
)

// The secrets of the fixture are built at run time, so that no file of the repository holds a
// text of their shape.
var (
	sourceFixtureToken    = "ghp_" + strings.Repeat("a1B2", 9)
	sourceFixtureValue    = strings.Repeat("9fK2", 6)
	sourceFixtureKeyBegin = "-----BEGIN RSA " + "PRIVATE KEY-----"
	sourceFixtureKeyEnd   = "-----END RSA " + "PRIVATE KEY-----"
	sourceFixtureKeyBody  = strings.Repeat("MIIEvQIBADANBgkq", 3)
)

// sourceFixture is a checkout in the runner's repositories folder, with tracked, untracked,
// ignored, private-looking and binary files, and links that leave it.
type sourceFixture struct {
	git     releaseGit
	locator checkout.Locator
	outside string
}

func newSourceFixture(t *testing.T) sourceFixture {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("Git is unavailable.")
	}
	if runtime.GOOS == "windows" {
		t.Skip("The fixture makes symbolic links.")
	}
	g := newReleaseGit(t)
	f := sourceFixture{git: g, locator: checkout.Locator{Workspace: g.base, StateDir: t.TempDir()}}
	// The file is in the repositories folder, beside the checkout and not inside it.
	f.outside = filepath.Join(g.base, "outside.txt")
	if err := os.WriteFile(f.outside, []byte("outside the checkout\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var main strings.Builder
	main.WriteString("package main\n\n")
	for i := 3; i <= 12; i++ {
		fmt.Fprintf(&main, "// line %d\n", i)
	}
	tracked := map[string]string{
		"server/main.go":     main.String(),
		"server/windows.go":  "package main\r\n\r\nvar crlf = true\r\n",
		"server/empty.go":    "",
		".gitignore":         "build/\n*.log\n",
		".env":               "API_TOKEN=" + sourceFixtureValue + "\n",
		"deploy/cert.pem":    "certificate\n",
		"config/secrets.yml": "password: example\n",
		"keys/id_rsa":        sourceFixtureKeyBegin + "\n" + sourceFixtureKeyBody + "\n" + sourceFixtureKeyEnd + "\n",
		"assets/logo.bin":    "PNG\x00\x01\x02binary",
		"server/keys.go": "package main\n\nconst pem = `" + sourceFixtureKeyBegin + "\n" + sourceFixtureKeyBody + "\n" + sourceFixtureKeyBody + "\n" +
			sourceFixtureKeyEnd + "`\n\nvar after = 1\n",
		"server/config.go": "package main\n\nvar apiToken = \"" + sourceFixtureValue + "\"\nvar password = \"hunter22\"\n" +
			"var tokenKind = \"bearer\"\nvar github = \"" + sourceFixtureToken + "\"\n" +
			"var address = \"postgres://shop:" + "s3cretPass" + "@db.example.invalid/shop\"\nvar known = \"known-client-secret\"\n",
		"deploy/app.yml": "name: shop\napi_key: " + sourceFixtureValue + "\nreplicas: 3\n",
	}
	for name, text := range tracked {
		path := filepath.Join(g.root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for link, target := range map[string]string{
		"server/alias.go":   "main.go",
		"server/leak.txt":   f.outside,
		"server/dotenv.txt": "../.env",
		"server/notes.txt":  "../untracked.txt",
	} {
		if err := os.Symlink(target, filepath.Join(g.root, filepath.FromSlash(link))); err != nil {
			t.Fatal(err)
		}
	}
	g.git(t, g.root, "add", "--all")
	g.commit(t, g.root, "fixture")
	// These files exist in the working tree, and Git does not track them.
	for name, text := range map[string]string{
		"untracked.txt":    "not tracked\n",
		"build/output.go":  "package build\n",
		"server/debug.log": "ignored\n",
	} {
		path := filepath.Join(g.root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return f
}

func (f sourceFixture) grant(path string, start, count uint32) *linkv1.ArchitectureSourceGrant {
	return &linkv1.ArchitectureSourceGrant{CheckoutPath: f.git.root, Path: path, StartLine: start, LineCount: count}
}

func (f sourceFixture) read(t *testing.T, path string, start, count uint32) (string, error) {
	t.Helper()
	return readArchitectureSource(t.Context(), f.locator, f.grant(path, start, count), nil)
}

// TestArchitectureSourceReadsTrackedLines checks the read of a tracked text file: the lines come
// with their numbers, a range is kept, and the answer says where to continue.
func TestArchitectureSourceReadsTrackedLines(t *testing.T) {
	t.Parallel()
	f := newSourceFixture(t)
	text, err := f.read(t, "server/main.go", 1, 3)
	want := "server/main.go, lines 1 to 3 of 12.\n     1\tpackage main\n     2\t\n     3\t// line 3\nMore lines follow. Continue with start_line 4.\n"
	if err != nil || text != want {
		t.Fatalf("the first lines read %q (%v), want %q", text, err, want)
	}
	text, err = f.read(t, "server/main.go", 11, 400)
	if want := "server/main.go, lines 11 to 12 of 12.\n    11\t// line 11\n    12\t// line 12\n"; err != nil || text != want {
		t.Fatalf("the last lines read %q (%v), want %q", text, err, want)
	}
	// A grant without a range reads from the first line, at most 400 lines.
	if text, err = f.read(t, "server/main.go", 0, 0); err != nil || !strings.HasPrefix(text, "server/main.go, lines 1 to 12 of 12.\n") {
		t.Fatalf("a read without a range gave %q (%v)", text, err)
	}
	if text, err = f.read(t, "server/main.go", 13, 5); err != nil || text != "server/main.go has 12 lines. Line 13 does not exist." {
		t.Fatalf("a read past the end gave %q (%v)", text, err)
	}
	if text, err = f.read(t, "server/empty.go", 1, 5); err != nil || text != "server/empty.go is empty." {
		t.Fatalf("an empty file read %q (%v)", text, err)
	}
	if text, err = f.read(t, "server/windows.go", 3, 1); err != nil || !strings.Contains(text, "     3\tvar crlf = true\n") {
		t.Fatalf("a file with Windows line endings read %q (%v)", text, err)
	}
	// A tracked link to a tracked file of the checkout reads that file.
	if text, err = f.read(t, "server/alias.go", 1, 1); err != nil || !strings.Contains(text, "     1\tpackage main\n") {
		t.Fatalf("a link inside the checkout read %q (%v)", text, err)
	}
	// The checkout may be named through a symbolic link, as the runner's other calls allow.
	alias := filepath.Join(t.TempDir(), "alias")
	if err := os.Symlink(f.git.root, alias); err != nil {
		t.Fatal(err)
	}
	grant := f.grant("server/main.go", 1, 1)
	grant.CheckoutPath = alias
	if text, err = readArchitectureSource(t.Context(), f.locator, grant, nil); err != nil || !strings.Contains(text, "package main") {
		t.Fatalf("a checkout named through a link read %q (%v)", text, err)
	}
}

// TestArchitectureSourceRefusals checks every rule that the runner enforces by itself, whatever
// the server granted.
func TestArchitectureSourceRefusals(t *testing.T) {
	t.Parallel()
	f := newSourceFixture(t)
	for _, tc := range []struct {
		name, path string
		want       error
	}{
		{"an untracked file", "untracked.txt", errSourceUntracked},
		{"an ignored file", "build/output.go", errSourceUntracked},
		{"an ignored log", "server/debug.log", errSourceUntracked},
		{"a tracked environment file", ".env", errSourcePrivate},
		{"a tracked certificate", "deploy/cert.pem", errSourcePrivate},
		{"a tracked secrets file", "config/secrets.yml", errSourcePrivate},
		{"a tracked key", "keys/id_rsa", errSourcePrivate},
		{"a path above the checkout", "../outside.txt", errSourceOutside},
		{"a path that climbs inside", "server/../../outside.txt", errSourceOutside},
		{"a path that returns", "server/../server/main.go", errSourceOutside},
		{"an absolute path", f.outside, errSourceOutside},
		{"a path with a backslash", `server\main.go`, errSourceOutside},
		{"an empty path", "", errSourceOutside},
		{"the Git folder", ".git/config", errSourceOutside},
		{"a tracked link that leaves the checkout", "server/leak.txt", errSourceOutside},
		{"a tracked link to a private file", "server/dotenv.txt", errSourcePrivate},
		{"a tracked link to an untracked file", "server/notes.txt", errSourceUntracked},
		{"a binary file", "assets/logo.bin", errSourceBinary},
		{"a folder", "server", errSourceMissing},
		{"a missing file", "server/none.go", errSourceMissing},
	} {
		if text, err := f.read(t, tc.path, 1, 10); err != tc.want || text != "" {
			t.Errorf("%s read %q with %v, want %v", tc.name, text, err, tc.want)
		}
	}

	// A checkout that this runner does not hold is refused: a repository outside the runner's
	// repositories folder, a folder that is no repository, and a folder inside a checkout.
	other := newReleaseGit(t)
	if err := os.WriteFile(filepath.Join(other.root, "main.go"), []byte("package main\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	other.git(t, other.root, "add", "--all")
	other.commit(t, other.root, "fixture")
	for name, path := range map[string]string{
		"another repository": other.root, "no repository": t.TempDir(), "a folder of the checkout": filepath.Join(f.git.root, "server"),
		"a relative path": "checkout", "no path": "", "a missing folder": filepath.Join(f.git.base, "gone"),
	} {
		grant := f.grant("main.go", 1, 10)
		grant.CheckoutPath = path
		if text, err := readArchitectureSource(t.Context(), f.locator, grant, nil); err != errSourceCheckout || text != "" {
			t.Errorf("%s as the checkout read %q with %v, want %v", name, text, err, errSourceCheckout)
		}
	}
	// A locator without a repositories folder holds no checkout.
	if _, err := readArchitectureSource(t.Context(), checkout.Locator{StateDir: t.TempDir()}, f.grant("server/main.go", 1, 1), nil); err != errSourceCheckout {
		t.Errorf("a runner without a repositories folder answered %v", err)
	}
	// No sentence names a path of the machine.
	for _, err := range []error{errSourceGrant, errSourceCheckout, errSourceGit, errSourceOutside, errSourceMissing, errSourceUntracked,
		errSourcePrivate, errSourceBinary, errSourceLarge, errSourceFailed} {
		if strings.Contains(err.Error(), f.git.base) || strings.Contains(err.Error(), "/") {
			t.Errorf("the sentence %q names a path", err)
		}
	}
}

// TestArchitectureSourcePrivateNames checks the rule about names alone.
func TestArchitectureSourcePrivateNames(t *testing.T) {
	t.Parallel()
	for _, name := range []string{
		".env", ".env.local", "web/.env.production", "prod.env", ".envrc", "id_rsa", "keys/id_ed25519.pub", "deploy/server.key",
		"deploy/tls.crt", "certs/root.pem", "store.p12", "release.jks", ".npmrc", ".netrc", ".git-credentials", "home/.ssh/config",
		"home/.aws/config", ".aws/credentials", "credentials", "config/credentials.json", "secrets.yaml", "app/client_secret.json",
		"terraform.tfstate", "terraform.tfstate.backup", "prod.tfvars", "service-account.json", "service_account-prod.json",
		"passwords.txt", "kubeconfig", "vault/secret", "CONFIG/SECRETS.YML", ".htpasswd", "db/.pgpass", "backup.kdbx",
	} {
		if !privateSourcePath(name) {
			t.Errorf("%s does not count as private", name)
		}
	}
	for _, name := range []string{
		"server/main.go", "web/src/env.ts", "docs/environment.md", "internal/secrets/store.go", "pkg/credentials/provider.go",
		"web/src/PasswordField.tsx", "keys.go", "server/keyring.go", "package.json", "Dockerfile", "deploy/app.yml",
		"internal/token/token.go", "README.md", "src/password_reset.py", "config/settings.toml",
	} {
		if privateSourcePath(name) {
			t.Errorf("%s counts as private", name)
		}
	}
}

// TestArchitectureSourceScreensSecrets checks that a line that looks like a secret is replaced
// before the agent reads it, and that the answer says so.
func TestArchitectureSourceScreensSecrets(t *testing.T) {
	t.Parallel()
	f := newSourceFixture(t)
	text, err := f.read(t, "server/keys.go", 1, 50)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(text, sourceFixtureKeyBody) || strings.Contains(text, "PRIVATE KEY") {
		t.Fatalf("a private key block reached the agent: %q", text)
	}
	if !strings.Contains(text, "     3\tconst pem = `[redacted]\n     4\t[redacted]\n     5\t[redacted]\n     6\t[redacted]`\n") ||
		!strings.Contains(text, "     8\tvar after = 1\n") || !strings.Contains(text, "Values that look like secrets were replaced by [redacted].") {
		t.Fatalf("the key block was not replaced line by line: %q", text)
	}
	// A read that begins inside the block is screened too.
	if text, err = f.read(t, "server/keys.go", 4, 2); err != nil || strings.Contains(text, sourceFixtureKeyBody) ||
		!strings.Contains(text, "     4\t[redacted]\n     5\t[redacted]\n") {
		t.Fatalf("a read inside a key block gave %q (%v)", text, err)
	}

	mask := func(line string) string { return strings.ReplaceAll(line, "known-client-secret", "[hidden]") }
	text, err = readArchitectureSource(t.Context(), f.locator, f.grant("server/config.go", 1, 50), mask)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{sourceFixtureValue, sourceFixtureToken, "hunter22", "s3cretPass", "known-client-secret"} {
		if strings.Contains(text, secret) {
			t.Errorf("the secret %q reached the agent: %q", secret, text)
		}
	}
	for _, kept := range []string{`var apiToken = "[redacted]"`, `var password = "[redacted]"`, `var tokenKind = "bearer"`,
		`var github = "[redacted]"`, `"postgres://shop:[redacted]@db.example.invalid/shop"`, `var known = "[hidden]"`} {
		if !strings.Contains(text, kept) {
			t.Errorf("the screened text lacks %s: %q", kept, text)
		}
	}
	// A settings file holds its values without quotes.
	if text, err = f.read(t, "deploy/app.yml", 1, 10); err != nil || strings.Contains(text, sourceFixtureValue) ||
		!strings.Contains(text, "     2\tapi_key: [redacted]\n") || !strings.Contains(text, "     3\treplicas: 3\n") {
		t.Fatalf("the settings file read %q (%v)", text, err)
	}

	// Ordinary code keeps its text.
	screen := sourceScreen{}
	for _, line := range []string{
		`token := r.Header.Get("Authorization")`, `if password == "" {`, `key := fmt.Sprintf("user:%d", id)`,
		`const tokenHeader = "X-Auth-Token"`, `secretName: orders-db`, `func NewKeyStore(path string) *KeyStore {`,
		`import { signToken } from "./auth/token"`, `keys = append(keys, key)`,
	} {
		if got := screen.line(line); got != line {
			t.Errorf("the line %q became %q", line, got)
		}
	}
	if screen.replaced != 0 {
		t.Errorf("the screen counted %d replaced lines of ordinary code", screen.replaced)
	}
	// A key on one line and an environment line in a script are replaced.
	one := sourceFixtureKeyBegin + `\n` + sourceFixtureKeyBody + `\n` + sourceFixtureKeyEnd
	if got := (&sourceScreen{}).line(`key = "` + one + `" // inline`); got != `key = "[redacted]" // inline` {
		t.Errorf("a key on one line became %q", got)
	}
	if got := (&sourceScreen{}).line("export DATABASE_PASSWORD=" + "tiger"); got != "export DATABASE_PASSWORD=tiger" {
		// A value under eight characters is not replaced: the rule is conservative, not complete.
		t.Errorf("a short value became %q", got)
	}
	if got := (&sourceScreen{}).line("export DATABASE_PASSWORD=" + "tiger-tiger-9"); got != "export DATABASE_PASSWORD=[redacted]" {
		t.Errorf("an environment line became %q", got)
	}
}

// TestArchitectureSourceCaps checks the limits of one read: 400 lines, about 40 KiB, and the
// length of one line.
func TestArchitectureSourceCaps(t *testing.T) {
	t.Parallel()
	var many strings.Builder
	for i := 1; i <= 1000; i++ {
		fmt.Fprintf(&many, "line %d\n", i)
	}
	text := sourceLines("many.txt", []byte(many.String()), 1, 5000, nil)
	if !strings.HasPrefix(text, "many.txt, lines 1 to 400 of 1000.\n") || !strings.Contains(text, "   400\tline 400\n") ||
		strings.Contains(text, "line 401\n") || !strings.HasSuffix(text, "More lines follow. Continue with start_line 401.\n") {
		t.Fatalf("a read of 5000 lines was not cut at 400: %.80q … %q", text, text[max(0, len(text)-80):])
	}
	text = sourceLines("many.txt", []byte(many.String()), 601, 400, nil)
	if !strings.HasPrefix(text, "many.txt, lines 601 to 1000 of 1000.\n") || strings.Contains(text, "More lines follow") {
		t.Fatalf("the last 400 lines read %.80q", text)
	}

	wide := strings.Repeat(strings.Repeat("x", 199)+"\n", 400)
	text = sourceLines("wide.txt", []byte(wide), 1, 400, nil)
	if len(text) > architectureSourceBytes+512 {
		t.Fatalf("a read of %d bytes passed the byte cap", len(text))
	}
	var last int
	if _, err := fmt.Sscanf(text, "wide.txt, lines 1 to %d of 400.", &last); err != nil || last >= 400 || last < 150 {
		t.Fatalf("the byte cap ended the read at line %d (%v)", last, err)
	}
	if !strings.HasSuffix(text, fmt.Sprintf("More lines follow. Continue with start_line %d.\n", last+1)) {
		t.Fatalf("a read cut by bytes does not say where to continue: %q", text[len(text)-80:])
	}

	long := strings.Repeat("y", 5000) + "\nshort\n"
	text = sourceLines("long.txt", []byte(long), 1, 2, nil)
	if strings.Contains(text, strings.Repeat("y", architectureSourceLineBytes+1)) || !strings.Contains(text, "[line cut]") || !strings.Contains(text, "     2\tshort\n") {
		t.Fatalf("a long line was not cut: %d bytes", len(text))
	}
	// One line above the cap is still answered, cut, so that a read always makes progress.
	if text = sourceLines("long.txt", []byte(long), 1, 1, nil); !strings.HasPrefix(text, "long.txt, lines 1 to 1 of 2.\n") {
		t.Fatalf("a read of one long line gave %.60q", text)
	}
}

// architectureSourceRunner is a runner's agent supervisor over the fixture's repositories folder.
func architectureSourceRunner(f sourceFixture, caller ToolCaller) *Runner {
	return &Runner{ctx: context.Background(), opts: Options{Tools: caller, Workspace: f.git.base, StateDir: f.locator.StateDir,
		Filter: OutputFilter{Display: func(text string, _ int) string { return strings.ReplaceAll(text, "known-client-secret", "[hidden]") }}}}
}

func sourceRequest(path string) *linkv1.CallToolRequest {
	return architectureRequest(&linkv1.ArchitectureToolRequest{Action: &linkv1.ArchitectureToolRequest_ReadSource{
		ReadSource: &linkv1.ArchitectureSourceRead{Path: path, StartLine: 1, LineCount: 200}}})
}

func sourceResponse(grant *linkv1.ArchitectureSourceGrant, text string) *linkv1.CallToolResponse {
	return &linkv1.CallToolResponse{Result: &linkv1.CallToolResponse_Architecture{
		Architecture: &linkv1.ArchitectureToolResult{Text: text, Source: grant}}}
}

// TestArchitectureSourceResult checks the step after the server's answer: a grant becomes the
// lines and never reaches the agent, and a grant that the call cannot have earned is refused.
func TestArchitectureSourceResult(t *testing.T) {
	t.Parallel()
	f := newSourceFixture(t)
	r := architectureSourceRunner(f, nil)
	ctx := t.Context()

	got := r.architectureSourceResult(ctx, true, sourceRequest("server/main.go"), sourceResponse(f.grant("server/main.go", 2, 2), "ignored"))
	result := got.GetArchitecture()
	if result == nil || result.GetSource() != nil || !strings.HasPrefix(result.GetText(), "server/main.go, lines 2 to 3 of 12.\n") ||
		strings.Contains(result.GetText(), f.git.base) {
		t.Fatalf("a granted read became %v", got)
	}
	// The runner's filter masks the secrets that this machine knows.
	if text := r.architectureSourceResult(ctx, true, sourceRequest("server/config.go"),
		sourceResponse(f.grant("server/config.go", 1, 50), "")).GetArchitecture().GetText(); !strings.Contains(text, `var known = "[hidden]"`) {
		t.Fatalf("the runner's filter was not applied: %q", text)
	}
	// Without a grant, the server's answer is relayed as it is.
	plain := sourceResponse(nil, "The scan does not list that file.")
	if got := r.architectureSourceResult(ctx, true, sourceRequest("server/none.go"), plain); got != plain {
		t.Fatalf("an answer without a grant was changed: %v", got)
	}
	lookup := architectureRequest(&linkv1.ArchitectureToolRequest{Action: &linkv1.ArchitectureToolRequest_Lookup{Lookup: &linkv1.ArchitectureLookup{}}})
	for name, refused := range map[string]*linkv1.CallToolResponse{
		"a start that is not the Architecture agent's": r.architectureSourceResult(ctx, false, sourceRequest("server/main.go"),
			sourceResponse(f.grant("server/main.go", 1, 5), "")),
		"a grant for another path": r.architectureSourceResult(ctx, true, sourceRequest("server/main.go"),
			sourceResponse(f.grant("server/config.go", 1, 5), "")),
		"a grant for a lookup": r.architectureSourceResult(ctx, true, lookup, sourceResponse(f.grant("server/main.go", 1, 5), "")),
		"a grant for another tool": r.architectureSourceResult(ctx, true, &linkv1.CallToolRequest{
			Tool: &linkv1.CallToolRequest_ListWorkers{ListWorkers: &linkv1.ListWorkersRequest{}}}, sourceResponse(f.grant("server/main.go", 1, 5), "")),
	} {
		if refused.GetArchitecture() != nil || refused.GetRefusal().GetSentence() != errSourceGrant.Error() {
			t.Errorf("%s was answered %v", name, refused)
		}
	}
	// A refused file is a refusal with its sentence, and the grant is gone.
	if got := r.architectureSourceResult(ctx, true, sourceRequest(".env"), sourceResponse(f.grant(".env", 1, 5), "")); got.GetArchitecture() != nil ||
		got.GetRefusal().GetSentence() != errSourcePrivate.Error() {
		t.Fatalf("a private file was answered %v", got)
	}
	// An agent supervisor inside a keeper holds no checkout: its runner reads the lines.
	keeper := architectureSourceRunner(f, nil)
	keeper.opts.keeperCheckout = &folders.Reserved{}
	if got := keeper.architectureSourceResult(ctx, true, sourceRequest("server/main.go"), sourceResponse(f.grant("server/main.go", 1, 5), "")); got.GetArchitecture() != nil ||
		got.GetRefusal().GetSentence() != errSourceGrant.Error() {
		t.Fatalf("a keeper read source lines: %v", got)
	}
}

// TestArchitectureToolsRelay runs the tools end to end inside the runner: the tool server of an
// Architecture start lists the ten tools, a lookup relays the server's text, a source read
// returns numbered lines in place of the grant, and the two scopes stay apart.
func TestArchitectureToolsRelay(t *testing.T) {
	t.Parallel()
	f := newSourceFixture(t)
	caller := &fakeToolCaller{replies: []*linkv1.CallToolResponse{
		sourceResponse(nil, "Programs:\n  api  server/main.go:1\n"),
		sourceResponse(f.grant("server/main.go", 1, 2), ""),
		sourceResponse(f.grant("untracked.txt", 1, 2), ""),
		sourceResponse(nil, "The scan does not list that file."),
		{Result: &linkv1.CallToolResponse_Architecture{Architecture: &linkv1.ArchitectureToolResult{Text: "areas[1].paths[1] matches no file."}}},
		{Result: &linkv1.CallToolResponse_Architecture{Architecture: &linkv1.ArchitectureToolResult{Text: "The plan was accepted.", Accepted: true}}},
		{Result: &linkv1.CallToolResponse_Refusal{Refusal: &linkv1.ToolRefusal{Sentence: "The item a:none is not in the graph."}}},
	}}
	r, err := New(t.Context(), Options{
		StateDir: f.locator.StateDir, Workspace: f.git.base, RunID: "run-1", Limit: 4, Tools: caller, toolsSocket: shortRunnerSocket(t),
		Emit: func(context.Context, *linkv1.Event) (uint64, error) { return 1, nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		r.stop()
		r.workers.Wait()
	}()
	grant := func(start string, set linkv1.AgentToolSet) *acpToolServer {
		t.Helper()
		l := newLead("agent-"+start, start, "run-1")
		l.toolScope = testScope{toolSet: set}.scope()
		r.mu.Lock()
		r.leads[start] = l
		r.mu.Unlock()
		server, err := r.grantTools(l)
		if err != nil {
			t.Fatal(err)
		}
		return server
	}
	h := startFixtureTool(t, grant("start-architecture", linkv1.AgentToolSet_AGENT_TOOL_SET_ARCHITECTURE))
	if json := string(h.request("initialize", map[string]any{"protocolVersion": "2025-06-18"})); !strings.Contains(json, "tools") {
		t.Fatalf("the tool server answered initialize with %s", json)
	}
	listed := string(h.request("tools/list", map[string]any{}))
	for _, name := range wantArchitectureTools {
		if strings.Count(listed, `"name":"`+name+`"`) != 1 {
			t.Fatalf("the tool server does not list %s once", name)
		}
	}
	if strings.Count(listed, `"name":"`) != len(wantArchitectureTools) {
		t.Fatalf("the tool server lists other tools: %.200s", listed)
	}

	if text, isError := h.call("architecture_overview", map[string]any{}); isError || text != "Programs:\n  api  server/main.go:1\n" {
		t.Fatalf("the overview read %q (error %t)", text, isError)
	}
	text, isError := h.call("architecture_read_source", map[string]any{"path": "server/main.go", "line_count": 2})
	if isError || text != "server/main.go, lines 1 to 2 of 12.\n     1\tpackage main\n     2\t\nMore lines follow. Continue with start_line 3.\n" {
		t.Fatalf("the source read gave %q (error %t)", text, isError)
	}
	// The server granted a file that Git does not track. The runner refuses it by itself.
	if text, isError = h.call("architecture_read_source", map[string]any{"path": "untracked.txt"}); !isError || text != errSourceUntracked.Error() {
		t.Fatalf("an untracked file read %q (error %t)", text, isError)
	}
	if text, isError = h.call("architecture_read_source", map[string]any{"path": "server/none.go"}); isError || text != "The scan does not list that file." {
		t.Fatalf("an answer without a grant read %q (error %t)", text, isError)
	}
	plan := map[string]any{"name": "Shop", "summary": "A shop.", "areas": []any{
		map[string]any{"id": "api", "label": "Order server", "kind": "service", "summary": "Saves orders.", "paths": []any{"server/**"}}}}
	if text, isError = h.call("architecture_submit_plan", plan); !isError || text != "areas[1].paths[1] matches no file." {
		t.Fatalf("a refused plan read %q (error %t)", text, isError)
	}
	if text, isError = h.call("architecture_submit_plan", plan); isError || text != "The plan was accepted." {
		t.Fatalf("an accepted plan read %q (error %t)", text, isError)
	}
	if text, isError = h.call("architecture_answer", map[string]any{"text": "It is saved here.", "items": []any{"a:none"}}); !isError ||
		text != "The item a:none is not in the graph." {
		t.Fatalf("a refusal read %q (error %t)", text, isError)
	}
	calls := caller.recorded()
	if len(calls) != 7 {
		t.Fatalf("the link received %d calls, want 7", len(calls))
	}
	for i, call := range calls {
		if call.GetAgentId() != "agent-start-architecture" || call.GetStartId() != "start-architecture" || call.GetArchitecture() == nil {
			t.Fatalf("the call %d does not name the Architecture start: %v", i, call)
		}
	}
	if calls[0].GetArchitecture().GetLookup().GetKind() != linkv1.ArchitectureLookupKind_ARCHITECTURE_LOOKUP_KIND_OVERVIEW ||
		calls[1].GetArchitecture().GetReadSource().GetPath() != "server/main.go" || calls[1].GetArchitecture().GetReadSource().GetLineCount() != 2 ||
		calls[4].GetArchitecture().GetSubmitPlan().GetAreas()[0].GetKind().String() != "ARCHITECTURE_AREA_KIND_SERVICE" ||
		calls[6].GetArchitecture().GetAnswer().GetItems()[0].GetItemId() != "a:none" {
		t.Fatal("the typed requests do not hold the agent's arguments")
	}
	// A bad plan is refused before it reaches the link.
	if text, isError = h.call("architecture_submit_plan", map[string]any{"name": "Shop", "summary": "x", "areas": []any{map[string]any{"id": "a", "kind": "module"}}}); !isError ||
		!strings.HasPrefix(text, `The field areas[1].kind is "module", which is not a known value.`) {
		t.Fatalf("a bad plan read %q (error %t)", text, isError)
	}

	// The Architecture agent reaches no other tool, and no other start reaches the Architecture
	// tools. Neither call reaches the link.
	if text, isError = h.call("list_workers", map[string]any{}); !isError || text != errToolsRefused.Error() {
		t.Fatalf("the Architecture agent called list_workers: %q (error %t)", text, isError)
	}
	if text, isError = h.call("read_action_run", map[string]any{"run_id": "run"}); !isError {
		t.Fatalf("the Architecture agent called read_action_run: %q", text)
	}
	lead := startFixtureTool(t, grant("start-lead", linkv1.AgentToolSet_AGENT_TOOL_SET_LEAD))
	lead.request("initialize", map[string]any{"protocolVersion": "2025-06-18"})
	if listed := string(lead.request("tools/list", map[string]any{})); strings.Contains(listed, "architecture_") {
		t.Fatal("a lead's tool server lists an Architecture tool")
	}
	for name, arguments := range map[string]map[string]any{
		"architecture_overview":    {},
		"architecture_read_source": {"path": "server/main.go"},
		"architecture_submit_plan": plan,
	} {
		if text, isError = lead.call(name, arguments); !isError || text != errToolsRefused.Error() {
			t.Fatalf("a lead called %s: %q (error %t)", name, text, isError)
		}
	}
	if got := len(caller.recorded()); got != 7 {
		t.Fatalf("a refused call reached the link: %d calls", got)
	}
}

// TestArchitectureSourceThroughKeeper checks the path of a kept start: the runner reads the
// granted lines before the answer reaches the keeper, and only for the Architecture agent's start.
func TestArchitectureSourceThroughKeeper(t *testing.T) {
	t.Parallel()
	f := newSourceFixture(t)
	tools := &fakeTools{call: func(context.Context, *linkv1.CallToolRequest) (*linkv1.CallToolResponse, error) {
		return sourceResponse(f.grant("server/main.go", 1, 1), ""), nil
	}}
	r, l, link, keeperSide := keeperToolClient(t, t.Context(), tools)
	r.opts.Workspace, r.opts.StateDir = f.git.base, f.locator.StateDir
	answer := func() *keeperv1.ToolAnswer {
		t.Helper()
		id := newToolCallID()
		link.mu.Lock()
		link.tools++
		link.mu.Unlock()
		request := sourceRequest("server/main.go")
		request.CallId = id
		go r.answerKeeperTool(l, link, &keeperv1.ToolCall{CallId: id, Request: request})
		frame, err := readFrameWithin(t, keeperSide, 5*time.Second)
		if err != nil || frame.GetToolAnswer() == nil {
			t.Fatalf("the keeper received no answer: %v", err)
		}
		return frame.GetToolAnswer()
	}
	// The start is not the Architecture agent's: the grant is refused.
	if got := answer().GetResponse(); got.GetArchitecture() != nil || got.GetRefusal().GetSentence() != errSourceGrant.Error() {
		t.Fatalf("a start without the Architecture mark received %v", got)
	}
	r.mu.Lock()
	l.record.ArchitectureTools = true
	r.mu.Unlock()
	got := answer().GetResponse().GetArchitecture()
	if got == nil || got.GetSource() != nil || got.GetText() != "server/main.go, lines 1 to 1 of 12.\n     1\tpackage main\nMore lines follow. Continue with start_line 2.\n" {
		t.Fatalf("the keeper received %v", got)
	}
}
