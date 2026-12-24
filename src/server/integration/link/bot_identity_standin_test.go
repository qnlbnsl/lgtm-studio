package linktest

import (
	"bytes"
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"maps"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

const (
	botSlug           = "lgtm-studio-octo"
	botName           = botSlug + "[bot]"
	botEmail          = "417+" + botName + "@users.noreply.github.com"
	botInitialRefresh = "ghr_fixture-refresh-0"
	botClientID       = "Iv1.paired-bot"
	botClientSecret   = "paired-bot-client-secret"
	botInstallID      = "42"
)

var botObjectID = regexp.MustCompile("^[a-f0-9]{40}$")

type botGitHub struct {
	root, git                                        string
	key                                              *rsa.PrivateKey
	clock                                            atomic.Int64
	ownerLifetime, installationLifetime              atomic.Int64
	revoked, rateLimited, refreshDenied, installOnly atomic.Bool
	refusePublication                                atomic.Bool

	mu       sync.Mutex
	manifest struct {
		installed, authorized string
		posted                int
	}
	ownerGeneration    int
	installationTokens map[string]botInstallationToken
	verified           map[string]bool
	gitPushes          map[string]int
}

type botInstallationToken struct {
	repository string
	expiry     time.Time
}

func newBotGitHub(t *testing.T) *botGitHub {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	git, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	g := &botGitHub{
		root: t.TempDir(), git: git, key: key,
		installationTokens: make(map[string]botInstallationToken),
		verified:           make(map[string]bool), gitPushes: make(map[string]int),
	}
	g.setTime(time.Now())
	g.ownerLifetime.Store(8 * 3600)
	g.installationLifetime.Store(3600)
	for _, name := range []string{"shop", "outside"} {
		sprintSevenGit(t, g.root, "init", "--bare", "--initial-branch=main", g.repository(name))
	}
	return g
}

func (g *botGitHub) setTime(now time.Time) { g.clock.Store(now.Unix()) }

func (g *botGitHub) seed(t *testing.T, checkout string) {
	t.Helper()
	for _, name := range []string{"shop", "outside"} {
		sprintSevenGit(t, checkout, "push", g.repository(name), "main:refs/heads/main")
	}
}

func (g *botGitHub) now() time.Time { return time.Unix(g.clock.Load(), 0).UTC() }

func (g *botGitHub) advance(d time.Duration) { g.clock.Add(int64(d / time.Second)) }

func (g *botGitHub) serve(t *testing.T) string {
	t.Helper()
	server := httptest.NewUnstartedServer(g)
	var protocols http.Protocols
	protocols.SetHTTP1(true)
	protocols.SetUnencryptedHTTP2(true)
	server.Config.Protocols = &protocols
	server.Start()
	t.Cleanup(server.Close)
	return server.URL
}

func (g *botGitHub) repository(name string) string {
	return filepath.Join(g.root, "Octo", name+".git")
}

func (g *botGitHub) addInstallationToken(repository string) string {
	g.mu.Lock()
	defer g.mu.Unlock()
	token := fmt.Sprintf("ghs_paired-installation-%d", len(g.installationTokens)+1)
	g.installationTokens[token] = botInstallationToken{repository: repository, expiry: g.installationExpiry()}
	return token
}

func botJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func botError(w http.ResponseWriter, status int, message string) {
	botJSON(w, status, map[string]string{"message": message})
}

func botReadJSON(w http.ResponseWriter, r *http.Request, body any) bool {
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(body) != nil {
		botError(w, http.StatusBadRequest, "Invalid request.")
		return false
	}
	return true
}

func (g *botGitHub) installationExpiry() time.Time {
	return g.now().Add(time.Duration(g.installationLifetime.Load()) * time.Second)
}

func (g *botGitHub) installationScope(token string) (string, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	entry, found := g.installationTokens[token]
	return entry.repository, found && !g.revoked.Load() && g.now().Before(entry.expiry)
}

func (g *botGitHub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	bearer, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	switch r.Method + " " + r.URL.Path {
	case "POST /settings/apps/new", "POST /organizations/Octo/settings/apps/new":
		g.postManifest(w, r)
	case "GET /apps/" + botSlug + "/installations/new":
		g.mu.Lock()
		callback := g.manifest.authorized
		action := url.Values{"state": {r.URL.Query().Get("state")}, "code": {"paired-owner-code"}, "installation_id": {botInstallID}}
		if g.installOnly.Load() {
			callback = g.manifest.installed
			action.Del("code")
			action.Set("setup_action", "install")
		}
		g.mu.Unlock()
		botRedirect(w, r, callback, action)
	case "GET /login/oauth/authorize":
		botRedirect(w, r, r.URL.Query().Get("redirect_uri"), url.Values{
			"state": {r.URL.Query().Get("state")}, "code": {"paired-owner-code"},
		})
	case "POST /app-manifests/expired-manifest-code/conversions":
		botError(w, http.StatusUnprocessableEntity, "The manifest code expired.")
	case "POST /app-manifests/paired-manifest-code/conversions":
		botJSON(w, http.StatusCreated, map[string]any{
			"id": 41, "slug": botSlug, "client_id": botClientID, "client_secret": botClientSecret,
			"owner": g.owner(), "pem": string(pem.EncodeToMemory(&pem.Block{
				Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(g.key),
			})),
		})
	case "GET /users/" + botName:
		botJSON(w, http.StatusOK, map[string]any{"id": 417, "login": botName})
	case "POST /login/oauth/access_token":
		g.exchange(w, r)
	case "GET /user":
		if bearer != s1RepoGitHubToken && !g.isOwnerToken(bearer) {
			botError(w, http.StatusUnauthorized, "Bad credentials.")
			return
		}
		botJSON(w, http.StatusOK, g.owner())
	case "GET /user/repos":
		if bearer != s1RepoGitHubToken {
			botError(w, http.StatusUnauthorized, "Bad credentials.")
			return
		}
		botJSON(w, http.StatusOK, []any{g.repoMetadata("shop"), g.repoMetadata("outside")})
	case "GET /user/installations":
		if !g.isOwnerToken(bearer) {
			botError(w, http.StatusUnauthorized, "Bad credentials.")
			return
		}
		botJSON(w, http.StatusOK, map[string]any{"installations": []any{g.installation()}})
	case "GET /app/installations/" + botInstallID:
		if !g.checkJWT(w, bearer) {
			return
		}
		botJSON(w, http.StatusOK, g.installation())
	case "POST /app/installations/" + botInstallID + "/access_tokens":
		if g.checkJWT(w, bearer) {
			g.mint(w, r)
		}
	case "GET /installation/repositories", "GET /user/installations/" + botInstallID + "/repositories":
		scope, minted := g.installationScope(bearer)
		if (r.URL.Path == "/installation/repositories" && !minted) ||
			(r.URL.Path != "/installation/repositories" && !g.isOwnerToken(bearer)) {
			botError(w, http.StatusUnauthorized, "Bad credentials.")
			return
		}
		var repos []any
		if scope == "" || scope == "shop" {
			repos = []any{g.repoMetadata("shop")}
		}
		botJSON(w, http.StatusOK, map[string]any{"total_count": len(repos), "repositories": repos})
	default:
		if path, ok := strings.CutPrefix(r.URL.Path, "/repos/Octo/"); ok {
			g.gitAPI(w, r, bearer, path)
			return
		}
		g.gitHTTP(w, r)
	}
}

func (g *botGitHub) owner() map[string]any {
	return map[string]any{"id": 7, "login": "Octo", "type": "User"}
}

func (g *botGitHub) installation() map[string]any {
	return map[string]any{"id": 42, "app_id": 41, "account": g.owner(), "repository_selection": "selected"}
}

func (g *botGitHub) repoMetadata(name string) map[string]any {
	return map[string]any{
		"full_name": "Octo/" + name, "default_branch": "main",
		"clone_url": "https://github.com/Octo/" + name + ".git",
		"ssh_url":   "git@github.com:Octo/" + name + ".git",
	}
}

func (g *botGitHub) postManifest(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<16)
	var manifest struct {
		Name        string
		URL         string
		Created     string            `json:"redirect_url"`
		Installed   string            `json:"setup_url"`
		Authorized  []string          `json:"callback_urls"`
		Permissions map[string]string `json:"default_permissions"`
		Events      []string          `json:"default_events"`
	}
	var fields map[string]json.RawMessage
	raw := []byte(r.PostFormValue("manifest"))
	state := r.URL.Query().Get("state")
	decoded, decodeErr := base64.RawURLEncoding.DecodeString(state)
	if json.Unmarshal(raw, &manifest) != nil || json.Unmarshal(raw, &fields) != nil ||
		decodeErr != nil || len(decoded) != 32 || len(r.PostForm) != 1 || len(r.PostForm["manifest"]) != 1 ||
		!strings.HasPrefix(manifest.Name, "lgtm-studio-") || len(manifest.Name) > 34 ||
		manifest.Created != manifest.URL+"/github/app/created" || manifest.Installed != manifest.URL+"/github/app/installed" ||
		!slices.Equal(manifest.Authorized, []string{manifest.URL + "/github/app/authorized"}) ||
		string(fields["setup_on_update"]) != "true" || string(fields["request_oauth_on_install"]) != "true" ||
		string(fields["public"]) != "false" || fields["hook_attributes"] != nil ||
		manifest.Events == nil || len(manifest.Events) != 0 ||
		!maps.Equal(manifest.Permissions, map[string]string{
			"contents": "write", "pull_requests": "write", "workflows": "write", "metadata": "read",
			"emails": "read", "git_signing_ssh_public_keys": "write",
			"checks": "read", "statuses": "read", "actions": "write", "issues": "write",
			"secrets": "write", "actions_variables": "write", "environments": "write",
			"repository_creation": "write", "administration": "read", "deployments": "read",
			"vulnerability_alerts": "read", "security_events": "read", "secret_scanning_alerts": "read",
		}) {
		botError(w, http.StatusUnprocessableEntity, "The manifest has unexpected fields.")
		return
	}
	for _, callback := range []string{manifest.Created, manifest.Installed, manifest.Authorized[0]} {
		if !botLoopback(callback) {
			botError(w, http.StatusUnprocessableEntity, "The callback must use loopback.")
			return
		}
	}
	g.mu.Lock()
	g.manifest.installed, g.manifest.authorized = manifest.Installed, manifest.Authorized[0]
	g.manifest.posted++
	g.mu.Unlock()
	botRedirect(w, r, manifest.Created, url.Values{"state": {state}, "code": {"paired-manifest-code"}})
}

func botLoopback(address string) bool {
	u, err := url.Parse(address)
	return err == nil && u.Scheme == "http" && u.User == nil && u.Hostname() == "127.0.0.1"
}

func botRedirect(w http.ResponseWriter, r *http.Request, address string, query url.Values) {
	if !botLoopback(address) {
		botError(w, http.StatusBadRequest, "The callback must use loopback.")
		return
	}
	http.Redirect(w, r, address+"?"+query.Encode(), http.StatusSeeOther)
}

func (g *botGitHub) checkJWT(w http.ResponseWriter, jwt string) bool {
	if g.revoked.Load() {
		botError(w, http.StatusUnauthorized, "The App was revoked.")
		return false
	}
	parts := strings.Split(jwt, ".")
	if len(parts) == 3 {
		var header struct{ Alg string }
		var claims struct {
			Iss      string
			Iat, Exp int64
		}
		encodedHeader, errHeader := base64.RawURLEncoding.DecodeString(parts[0])
		encodedClaims, errClaims := base64.RawURLEncoding.DecodeString(parts[1])
		signature, errSignature := base64.RawURLEncoding.DecodeString(parts[2])
		hash := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
		now := g.now().Unix()
		if errHeader == nil && errClaims == nil && errSignature == nil &&
			json.Unmarshal(encodedHeader, &header) == nil && json.Unmarshal(encodedClaims, &claims) == nil &&
			header.Alg == "RS256" && claims.Iss == botClientID && claims.Iat == now-60 && claims.Exp == now+540 &&
			rsa.VerifyPKCS1v15(&g.key.PublicKey, crypto.SHA256, hash[:], signature) == nil {
			return true
		}
	}
	botError(w, http.StatusUnauthorized, "Invalid App credential.")
	return false
}

func (g *botGitHub) mint(w http.ResponseWriter, r *http.Request) {
	var request struct {
		Repositories []string
		Permissions  map[string]string
	}
	if !botReadJSON(w, r, &request) {
		return
	}
	var scope string
	switch {
	case len(request.Repositories) == 0 && maps.Equal(request.Permissions, map[string]string{"metadata": "read"}):
	case slices.Equal(request.Repositories, []string{"shop"}) && maps.Equal(request.Permissions,
		map[string]string{"contents": "write", "pull_requests": "write", "workflows": "write"}):
		scope = "shop"
	default:
		botError(w, http.StatusUnprocessableEntity, "The installation cannot reach this repository.")
		return
	}
	botJSON(w, http.StatusCreated, map[string]any{"token": g.addInstallationToken(scope), "expires_at": g.installationExpiry()})
}

func botOwnerAccess(generation int) string  { return fmt.Sprintf("ghu_fixture-owner-%d", generation) }
func botOwnerRefresh(generation int) string { return fmt.Sprintf("ghr_fixture-refresh-%d", generation) }

func (g *botGitHub) isOwnerToken(token string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return token == botOwnerAccess(g.ownerGeneration)
}

func (g *botGitHub) exchange(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<16)
	g.mu.Lock()
	defer g.mu.Unlock()
	if err := r.ParseForm(); err != nil || r.PostForm.Get("client_id") != botClientID ||
		r.PostForm.Get("client_secret") != botClientSecret {
		botError(w, http.StatusUnauthorized, "Invalid runner credential.")
		return
	}
	switch {
	case r.PostForm.Get("code") == "paired-owner-code":
	case r.PostForm.Get("grant_type") == "refresh_token" && !g.refreshDenied.Load() &&
		r.PostForm.Get("refresh_token") == botOwnerRefresh(g.ownerGeneration):
		g.ownerGeneration++
	default:
		botJSON(w, http.StatusOK, map[string]string{"error": "bad_refresh_token"})
		return
	}
	botJSON(w, http.StatusOK, map[string]any{
		"access_token": botOwnerAccess(g.ownerGeneration), "expires_in": g.ownerLifetime.Load(),
		"refresh_token": botOwnerRefresh(g.ownerGeneration), "refresh_token_expires_in": 24 * 3600,
	})
}

func (g *botGitHub) gitHTTP(w http.ResponseWriter, r *http.Request) {
	owner, path, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/"), "/")
	repo, action, _ := strings.Cut(path, "/")
	name, valid := strings.CutSuffix(repo, ".git")
	if owner != "Octo" || !valid || name != "shop" && name != "outside" {
		http.NotFound(w, r)
		return
	}
	receive := action == "git-receive-pack" || r.URL.Query().Get("service") == "git-receive-pack"
	user, token, basic := r.BasicAuth()
	scope, validToken := g.installationScope(token)
	if !basic || user != "x-access-token" ||
		!(token == s1RepoGitHubToken || name == "shop" && g.isOwnerToken(token) || !receive && validToken && scope == name) {
		botError(w, http.StatusForbidden, "The credential cannot reach this repository with Git.")
		return
	}
	if r.Method == http.MethodPost && receive {
		g.mu.Lock()
		g.gitPushes[token]++
		g.mu.Unlock()
	}
	backend := &cgi.Handler{Path: g.git, Dir: g.root, Args: []string{"http-backend"}, Root: "/",
		Env: []string{"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + os.DevNull,
			"GIT_PROJECT_ROOT=" + g.root, "GIT_HTTP_EXPORT_ALL=1", "REMOTE_USER=" + user}}
	backend.ServeHTTP(w, r)
}

func (g *botGitHub) gitAPI(w http.ResponseWriter, r *http.Request, token, path string) {
	repo, action, _ := strings.Cut(path, "/")
	if repo != "shop" && repo != "outside" {
		http.NotFound(w, r)
		return
	}
	scope, validToken := g.installationScope(token)
	if scope != "" && !validToken {
		botError(w, http.StatusUnauthorized, "The installation credential expired or was revoked.")
		return
	}
	installation := validToken && scope == repo
	if !installation && token != s1RepoGitHubToken && !(repo == "shop" && g.isOwnerToken(token)) {
		botError(w, http.StatusForbidden, "The credential cannot reach this repository.")
		return
	}
	if installation && r.Method != http.MethodGet && g.refusePublication.Load() {
		botError(w, http.StatusNotFound, "The installation credential was refused during publication.")
		return
	}
	if g.rateLimited.Load() {
		w.Header().Set("Retry-After", "1")
		w.Header().Set("X-RateLimit-Remaining", "0")
		botError(w, http.StatusTooManyRequests, "The fixture reached its rate limit.")
		return
	}
	var sha string
	var err error
	switch {
	case r.Method == http.MethodGet && action == "":
		botJSON(w, http.StatusOK, g.repoMetadata(repo))
		return
	case r.Method == http.MethodPost && action == "git/blobs":
		var blob struct{ Content, Encoding string }
		if !botReadJSON(w, r, &blob) {
			return
		}
		data, decodeErr := base64.StdEncoding.DecodeString(blob.Content)
		if blob.Encoding != "base64" || decodeErr != nil {
			botError(w, http.StatusUnprocessableEntity, "Invalid blob.")
			return
		}
		sha, err = g.gitObject(r.Context(), repo, nil, data, "hash-object", "-w", "--stdin")
	case r.Method == http.MethodPost && action == "git/trees":
		var tree botTreeRequest
		if !botReadJSON(w, r, &tree) {
			return
		}
		sha, err = g.writeTree(r.Context(), repo, tree)
	case r.Method == http.MethodPost && action == "git/commits":
		g.writeCommit(w, r, repo, installation)
		return
	case r.Method == http.MethodPost && action == "git/refs":
		g.moveRef(w, r, repo, "")
		return
	case r.Method == http.MethodPatch && strings.HasPrefix(action, "git/refs/heads/"):
		g.moveRef(w, r, repo, strings.TrimPrefix(action, "git/"))
		return
	default:
		http.NotFound(w, r)
		return
	}
	if err != nil {
		botError(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	botJSON(w, http.StatusCreated, map[string]string{"sha": sha})
}

func (g *botGitHub) gitObject(ctx context.Context, repo string, env []string, data []byte, args ...string) (string, error) {
	c := exec.CommandContext(ctx, g.git, args...)
	c.Dir, c.Env, c.Stdin = g.repository(repo), append(fixtureGitEnv(), env...), bytes.NewReader(data)
	result, err := c.Output()
	if err != nil {
		return "", fmt.Errorf("The stand-in Git command %s failed: %w", args[0], err)
	}
	return strings.TrimSuffix(string(result), "\n"), nil
}

type botTreeRequest struct {
	BaseTree string `json:"base_tree"`
	Tree     []struct {
		Path, Mode, Type string
		SHA              *string
	}
}

func (g *botGitHub) writeTree(ctx context.Context, repo string, request botTreeRequest) (string, error) {
	dir, err := os.MkdirTemp(g.root, "tree-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(dir)
	env := []string{"GIT_INDEX_FILE=" + filepath.Join(dir, "index")}
	if request.BaseTree != "" {
		if !botObjectID.MatchString(request.BaseTree) {
			return "", fmt.Errorf("Invalid base tree.")
		}
		if _, err := g.gitObject(ctx, repo, env, nil, "read-tree", request.BaseTree); err != nil {
			return "", err
		}
	}
	var index bytes.Buffer
	// Delete before adding, so a file can replace a directory or the reverse.
	for _, deleted := range []bool{true, false} {
		for _, entry := range request.Tree {
			if (entry.SHA == nil) != deleted {
				continue
			}
			if entry.Path == "" || strings.ContainsRune(entry.Path, 0) {
				return "", fmt.Errorf("Invalid tree path.")
			}
			mode, sha := "0", strings.Repeat("0", 40)
			if !deleted {
				mode, sha = entry.Mode, *entry.SHA
				valid := entry.Type == "blob" && slices.Contains([]string{"100644", "100755", "120000"}, mode) ||
					entry.Type == "commit" && mode == "160000"
				if !valid || !botObjectID.MatchString(sha) {
					return "", fmt.Errorf("Invalid tree entry.")
				}
			}
			fmt.Fprintf(&index, "%s %s\t%s\x00", mode, sha, entry.Path)
		}
	}
	if _, err := g.gitObject(ctx, repo, env, index.Bytes(), "update-index", "-z", "--index-info"); err != nil {
		return "", err
	}
	return g.gitObject(ctx, repo, env, nil, "write-tree")
}

func (g *botGitHub) writeCommit(w http.ResponseWriter, r *http.Request, repo string, installation bool) {
	var fields map[string]json.RawMessage
	if !botReadJSON(w, r, &fields) {
		return
	}
	var tree, message string
	var parents []string
	if json.Unmarshal(fields["tree"], &tree) != nil || !botObjectID.MatchString(tree) ||
		json.Unmarshal(fields["message"], &message) != nil || json.Unmarshal(fields["parents"], &parents) != nil {
		botError(w, http.StatusUnprocessableEntity, "Invalid commit.")
		return
	}
	args := []string{"commit-tree", "--no-gpg-sign", tree}
	for _, parent := range parents {
		if !botObjectID.MatchString(parent) {
			botError(w, http.StatusUnprocessableEntity, "Invalid parent.")
			return
		}
		args = append(args, "-p", parent)
	}
	verified := installation && fields["author"] == nil && fields["committer"] == nil && fields["signature"] == nil
	name, email, reason := "Octo", "7+Octo@users.noreply.github.com", "unsigned"
	if installation {
		name, email = botName, botEmail
	}
	if verified {
		reason = "valid"
	}
	date := strconv.FormatInt(g.now().Unix(), 10) + " +0000"
	env := []string{
		"GIT_AUTHOR_NAME=" + name, "GIT_AUTHOR_EMAIL=" + email, "GIT_AUTHOR_DATE=" + date,
		"GIT_COMMITTER_NAME=" + name, "GIT_COMMITTER_EMAIL=" + email, "GIT_COMMITTER_DATE=" + date,
	}
	sha, err := g.gitObject(r.Context(), repo, env, []byte(message), args...)
	if err != nil {
		botError(w, http.StatusUnprocessableEntity, "Git could not write the commit.")
		return
	}
	g.mu.Lock()
	g.verified[sha] = verified || g.verified[sha]
	g.mu.Unlock()
	botJSON(w, http.StatusCreated, map[string]any{
		"sha": sha, "verification": map[string]any{"verified": verified, "reason": reason},
	})
}

func (g *botGitHub) moveRef(w http.ResponseWriter, r *http.Request, repo, ref string) {
	var request struct {
		Ref, SHA string
		Force    *bool
	}
	if !botReadJSON(w, r, &request) {
		return
	}
	create := ref == ""
	if create {
		ref = request.Ref
	}
	ctx := r.Context()
	if !strings.HasPrefix(ref, "refs/heads/") || !botObjectID.MatchString(request.SHA) ||
		(!create && (request.Force == nil || *request.Force)) {
		botError(w, http.StatusUnprocessableEntity, "Invalid branch update.")
		return
	}
	if _, err := g.gitObject(ctx, repo, nil, nil, "check-ref-format", ref); err != nil {
		botError(w, http.StatusUnprocessableEntity, "Invalid branch name.")
		return
	}
	old := strings.Repeat("0", 40)
	if !create {
		var err error
		old, err = g.gitObject(ctx, repo, nil, nil, "rev-parse", "--verify", ref)
		if err != nil {
			botError(w, http.StatusNotFound, "The branch does not exist.")
			return
		}
		if _, err := g.gitObject(ctx, repo, nil, nil, "merge-base", "--is-ancestor", old, request.SHA); err != nil {
			botError(w, http.StatusUnprocessableEntity, "Update is not a fast forward.")
			return
		}
	}
	if _, err := g.gitObject(ctx, repo, nil, nil, "update-ref", ref, request.SHA, old); err != nil {
		botError(w, http.StatusConflict, "The branch already exists or moved.")
		return
	}
	status := http.StatusOK
	if create {
		status = http.StatusCreated
	}
	botJSON(w, status, map[string]any{"ref": ref, "object": map[string]string{"sha": request.SHA}})
}
