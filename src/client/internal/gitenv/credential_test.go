package gitenv

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
)

// fakeGitServer serves the bare repositories of root over Git's HTTP protocol. It asks for a
// credential with 401 as GitHub does, and accepts only the Basic credential of token. It records
// every Authorization header it saw.
type fakeGitServer struct {
	*httptest.Server
	mu   sync.Mutex
	seen []string
}

func newFakeGitServer(t *testing.T, root, token string) *fakeGitServer {
	t.Helper()
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip("Git is not installed.")
	}
	backend := &cgi.Handler{Path: git, Args: []string{"http-backend"}, Root: "/",
		Env: []string{"GIT_PROJECT_ROOT=" + root, "GIT_HTTP_EXPORT_ALL=1",
			"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + os.DevNull}}
	want := "Basic " + base64.StdEncoding.EncodeToString([]byte(TokenUser+":"+token))
	server := &fakeGitServer{}
	server.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got := r.Header.Get("Authorization")
		server.mu.Lock()
		server.seen = append(server.seen, got)
		server.mu.Unlock()
		if got != want {
			w.Header().Set("WWW-Authenticate", `Basic realm="fake"`)
			http.Error(w, "credential needed", http.StatusUnauthorized)
			return
		}
		backend.ServeHTTP(w, r)
	}))
	t.Cleanup(server.Close)
	return server
}

func (s *fakeGitServer) headers() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.seen...)
}

func runGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull,
		"GIT_AUTHOR_NAME=T", "GIT_AUTHOR_EMAIL=t@example.com", "GIT_COMMITTER_NAME=T", "GIT_COMMITTER_EMAIL=t@example.com")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// bareRepository makes root/owner/repo.git with one commit and returns root.
func bareRepository(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	work := t.TempDir()
	runGit(t, work, "init", "-q", "-b", "main")
	runGit(t, work, "commit", "-q", "--allow-empty", "-m", "first")
	runGit(t, root, "clone", "-q", "--bare", work, filepath.Join("owner", "repo.git"))
	return root
}

// userHome makes a home whose global Git settings name a credential helper of the user that
// leaves a mark when Git asks it, and answers a wrong password.
func userHome(t *testing.T) (home, mark string) {
	t.Helper()
	home = t.TempDir()
	mark = filepath.Join(home, "asked")
	config := "[credential]\n\thelper = \"!f() { echo asked >> '" + filepath.ToSlash(mark) + "'; echo username=u; echo password=wrong; }; f\"\n"
	if err := os.WriteFile(filepath.Join(home, ".gitconfig"), []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	return home, mark
}

func gitClone(t *testing.T, home, address, dest string) *exec.Cmd {
	t.Helper()
	cmd := exec.Command("git", "clone", "--quiet", "--", address, dest)
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + home, "GIT_CONFIG_NOSYSTEM=1",
		"GIT_TERMINAL_PROMPT=0", "LC_ALL=C"}
	return cmd
}

func TestLendTokenGivesTheTokenToOneGitCommand(t *testing.T) {
	t.Parallel()
	const token = "ghu_lentTokenForOneCommand0123456789"
	server := newFakeGitServer(t, bareRepository(t), token)
	home, mark := userHome(t)
	dest := filepath.Join(t.TempDir(), "repo")
	address := server.URL + "/owner/repo.git"

	cmd := gitClone(t, home, address, dest)
	release, err := LendToken(cmd, address, token)
	if err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	err = cmd.Run()
	release()
	if err != nil {
		t.Fatalf("The clone with the lent token failed: %v\n%s", err, stderr.String())
	}
	want := "Basic " + base64.StdEncoding.EncodeToString([]byte(TokenUser+":"+token))
	if !slices.Contains(server.headers(), want) {
		t.Fatalf("The server never saw the token. Headers: %q", server.headers())
	}
	if _, err := os.Stat(mark); err == nil {
		t.Fatal("Git asked the user's own credential helper.")
	}
	for _, arg := range cmd.Args {
		if strings.Contains(arg, token) {
			t.Fatal("The token is in an argument of Git.")
		}
	}
	for _, entry := range cmd.Env {
		if strings.Contains(entry, token) {
			t.Fatal("The token is in the environment of Git.")
		}
	}
	config, err := os.ReadFile(filepath.Join(dest, ".git", "config"))
	if err != nil || strings.Contains(string(config), token) {
		t.Fatalf("The clone's settings hold the token, or cannot be read: %v", err)
	}
	if origin := runGit(t, dest, "remote", "get-url", "origin"); origin != address {
		t.Fatalf("The origin is %q, want %q.", origin, address)
	}
	if strings.Contains(stderr.String(), token) {
		t.Fatal("Git wrote the token to its diagnostics.")
	}
}

func TestLendTokenAnswersNoOtherHost(t *testing.T) {
	t.Parallel()
	const token = "ghu_tokenForAnotherHost"
	server := newFakeGitServer(t, bareRepository(t), token)
	home, _ := userHome(t)
	dest := filepath.Join(t.TempDir(), "repo")
	cmd := gitClone(t, home, server.URL+"/owner/repo.git", dest)
	// The token is lent for another port of the same machine, so the helper stays silent.
	release, err := LendToken(cmd, "http://127.0.0.1:1/owner/repo.git", token)
	if err != nil {
		t.Fatal(err)
	}
	err = cmd.Run()
	release()
	if err == nil {
		t.Fatal("The clone succeeded without a credential for its host.")
	}
	for _, header := range server.headers() {
		if header != "" {
			t.Fatalf("The server saw a credential %q.", header)
		}
	}
}

func TestLendTokenRefusesUnusableInput(t *testing.T) {
	t.Parallel()
	for name, input := range map[string][2]string{
		"empty token":       {"https://github.com/o/r.git", ""},
		"token with space":  {"https://github.com/o/r.git", "a b"},
		"long token":        {"https://github.com/o/r.git", strings.Repeat("a", MaxTokenBytes+1)},
		"SSH address":       {"ssh://git@github.com/o/r.git", "t"},
		"plain HTTP":        {"http://github.com/o/r.git", "t"},
		"user in address":   {"https://me@github.com/o/r.git", "t"},
		"quote in the host": {"https://git'hub.com/o/r.git", "t"},
	} {
		cmd := exec.Command("git", "version")
		if release, err := LendToken(cmd, input[0], input[1]); err == nil {
			release()
			t.Fatalf("%s: LendToken accepted it.", name)
		}
		if len(cmd.ExtraFiles) != 0 || cmd.Env != nil {
			t.Fatalf("%s: a refused token changed the command.", name)
		}
	}
}

func TestCredentialQuestionBindsOneProtocolAndHost(t *testing.T) {
	t.Parallel()
	expected := sha256.Sum256([]byte("https\x00example.invalid:443"))
	for _, question := range []string{"protocol=https\nhost=example.invalid:443\n", "host=example.invalid:443\r\nprotocol=https\r\npath=org/repo\r\n\r\n"} {
		if got, ok := credentialQuestion(strings.NewReader(question)); !ok || got != expected {
			t.Fatal("valid credential question rejected")
		}
	}
	for _, question := range []string{"protocol=https\n", "host=example.invalid:443\n", "protocol=https\nhost=example.invalid:443\nhost=other.invalid\n", "protocol=http\nprotocol=https\nhost=example.invalid:443\n", "protocol=https\nhost=example.invalid:443\x00\n", "protocol=https\nhost=example.invalid:443\npath=" + strings.Repeat("x", 1<<16)} {
		if _, ok := credentialQuestion(strings.NewReader(question)); ok {
			t.Fatal("ambiguous or oversized credential question accepted")
		}
	}
}
