package main

// The stand-in's part of the paired checks of sign-ins held by the server (stage 2, part 6,
// docs/specs/2026-12-02-server-holds-every-sign-in-design.md, checks G1 to G6).
//
// A start's configuration may hold the object sign_ins. The stand-in then plays Claude Code with a
// sign-in that the client hands it:
//
//   - It reads CLAUDE_CODE_OAUTH_TOKEN and CLAUDE_CONFIG_DIR from its environment, as Claude Code
//     does. A token whose SHA-256 digest is not in accept makes it report that it is signed out, as
//     Claude Code does with a token that its vendor refuses. Without a token it is signed out too,
//     whatever the machine's own sign-in holds.
//   - It writes what it saw into the marker file report: the token's digest, never the token, and
//     the harness folder.
//   - With home, it keeps each conversation in projects/<session>.jsonl of its harness folder, as
//     Claude Code keeps its history there. A resume or a load finds a session only in that folder.
//
// A start of Codex (its configuration sets codex) and a description that runs with CODEX_HOME play
// Codex with a sign-in instead (checks G7 to G9, see signInCodexStart):
//
//   - Codex reads its home from CODEX_HOME, or from .codex in the home folder without it. It signs in
//     with the session document auth.json there, through a link when the client made one. A session
//     whose access token's digest is not in accept makes it report that it is signed out.
//   - It reports the home, the keys of the home's config.toml, whether the home holds the owner's
//     AGENTS.md or skills, and the tool servers of the session: those of the home's config.toml and
//     those of CODEX_CONFIG, merged key by key as Codex merges them.
//   - With renew, the prompt whose text is renew_on writes that session document through the link
//     auth.json, as Codex writes a renewal: it resolves the link and replaces the file it names.

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
)

// signInConfig is the part of a start's configuration that the checks of sign-ins add.
type signInConfig struct {
	SignIns *struct {
		// Accept holds the SHA-256 digests, in lowercase hexadecimal, of the tokens that the
		// harness accepts.
		Accept []string `json:"accept"`
		// Report names the marker file into which the stand-in writes what it saw.
		Report string `json:"report"`
		// Home keeps the conversations in the harness folder.
		Home   bool `json:"home"`
		Native bool `json:"native"`
		// Renew is the session document that a Codex start writes through its link auth.json at
		// the prompt whose text is RenewOn.
		Renew   json.RawMessage `json:"renew"`
		RenewOn string          `json:"renew_on"`
		// Methods enables the key and cloud launch frames for check G11.
		Methods   bool     `json:"methods"`
		Variables []string `json:"variables"`
		FileEnv   string   `json:"file_env"`
	} `json:"sign_ins"`
}

// signInSeen is what the stand-in writes into its report.
type signInSeen struct {
	TokenSHA256 string `json:"token_sha256"`
	ConfigDir   string `json:"config_dir"`
	Accepted    bool   `json:"accepted"`
	// The fields of Codex. CodexHome is CODEX_HOME as the stand-in received it. ConfigKeys are the
	// keys outside every table of config.toml in the home that Codex used. Instructions and Skills
	// say whether that home holds AGENTS.md or skills. Servers are the names of the session's tool
	// servers, LgtmKeys the keys of its server lgtm, and RunnerKeys the keys of lgtm in CODEX_CONFIG.
	Codex        bool     `json:"codex,omitempty"`
	CodexHome    string   `json:"codex_home,omitempty"`
	ConfigKeys   []string `json:"config_keys,omitempty"`
	Instructions bool     `json:"instructions,omitempty"`
	Skills       bool     `json:"skills,omitempty"`
	Servers      []string `json:"servers,omitempty"`
	LgtmKeys     []string `json:"lgtm_keys,omitempty"`
	RunnerKeys   []string `json:"runner_keys,omitempty"`
}

// signInHome is the harness folder whose projects hold the conversations, or empty.
var signInHome, signInProject string
var nativeClaude bool

// signInStart reads the sign-in part of the configuration at path. It reports what the stand-in
// saw, and marks the configuration signed out when the token is missing or refused.
func signInStart(path string, cfg *config) {
	data, err := os.ReadFile(path)
	if err != nil {
		return
	}
	var parsed signInConfig
	if json.Unmarshal(data, &parsed) != nil || parsed.SignIns == nil {
		return
	}
	if parsed.SignIns.Methods {
		signInMethodStart(cfg, parsed.SignIns.Variables, parsed.SignIns.FileEnv, parsed.SignIns.Report)
		return
	}
	if cfg.Codex || os.Getenv("CODEX_HOME") != "" {
		seen := signInCodexStart(parsed.SignIns.Accept, parsed.SignIns.Renew, parsed.SignIns.RenewOn)
		if !seen.Accepted {
			cfg.SignedOut = true
		}
		signInReport(parsed.SignIns.Report, seen)
		return
	}
	token, dir := os.Getenv("CLAUDE_CODE_OAUTH_TOKEN"), os.Getenv("CLAUDE_CONFIG_DIR")
	seen := signInSeen{ConfigDir: dir}
	if token != "" {
		digest := sha256.Sum256([]byte(token))
		seen.TokenSHA256 = hex.EncodeToString(digest[:])
		seen.Accepted = slices.Contains(parsed.SignIns.Accept, seen.TokenSHA256)
	}
	if !seen.Accepted {
		cfg.SignedOut = true
	}
	if parsed.SignIns.Home && filepath.IsAbs(dir) {
		signInHome = dir
		nativeClaude = parsed.SignIns.Native
	}
	signInReport(parsed.SignIns.Report, seen)
}

// signInReport writes what the stand-in saw into the marker file report, when one is named.
func signInReport(report string, seen signInSeen) {
	if report == "" {
		return
	}
	if body, err := json.Marshal(seen); err == nil {
		_ = os.WriteFile(report, body, 0o600)
	}
}

// signInConversation is the file of a session's conversation in the harness folder, or empty.
func signInConversation(session string) string {
	if signInHome == "" || session == "" || strings.ContainsAny(session, `/\`) || session == "." || session == ".." {
		return ""
	}
	return filepath.Join(signInHome, "projects", signInProject, session+".jsonl")
}

// signInSessionSaved reports whether the harness folder holds the conversation of the session.
func signInSessionSaved(session string) bool {
	path := signInConversation(session)
	if path == "" {
		return false
	}
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}

// signInRecord appends one line to the conversation of the session in the harness folder.
func signInRecord(session, kind, text string) {
	if kind == "prompt" {
		signInCodexRenew(text)
	}
	path := signInConversation(session)
	if path == "" || os.MkdirAll(filepath.Dir(path), 0o700) != nil {
		return
	}
	line, err := json.Marshal(map[string]string{"type": kind, "text": text})
	if err != nil {
		return
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return
	}
	defer file.Close()
	_, _ = file.Write(append(line, '\n'))
}

// The renewal that a Codex start writes, and whether it was written.
var (
	codexRenewMu   sync.Mutex
	codexRenewHome string
	codexRenewal   []byte
	codexRenewOn   string
)

// signInCodexHome is the home that Codex uses: CODEX_HOME, or .codex in the home folder.
func signInCodexHome() string {
	if home := os.Getenv("CODEX_HOME"); home != "" {
		return home
	}
	return filepath.Join(os.Getenv("HOME"), ".codex")
}

// signInCodexStart reads the sign-in and the settings of Codex as Codex 0.172.0 finds them.
func signInCodexStart(accept []string, renew json.RawMessage, renewOn string) signInSeen {
	home := signInCodexHome()
	seen := signInSeen{Codex: true, CodexHome: os.Getenv("CODEX_HOME")}
	if access := codexAccessToken(filepath.Join(home, "auth.json")); access != "" {
		digest := sha256.Sum256([]byte(access))
		seen.TokenSHA256 = hex.EncodeToString(digest[:])
		seen.Accepted = slices.Contains(accept, seen.TokenSHA256)
	}
	top, servers := codexTOML(filepath.Join(home, "config.toml"))
	seen.ConfigKeys = top
	_, err := os.Stat(filepath.Join(home, "AGENTS.md"))
	seen.Instructions = err == nil
	_, err = os.Stat(filepath.Join(home, "skills"))
	seen.Skills = err == nil
	var runner struct {
		Servers map[string]map[string]json.RawMessage `json:"mcp_servers"`
	}
	_ = json.Unmarshal([]byte(os.Getenv("CODEX_CONFIG")), &runner)
	for name, keys := range runner.Servers {
		if servers[name] == nil {
			servers[name] = map[string]bool{}
		}
		for key := range keys {
			servers[name][key] = true
			if name == "lgtm" {
				seen.RunnerKeys = append(seen.RunnerKeys, key)
			}
		}
	}
	for name, keys := range servers {
		seen.Servers = append(seen.Servers, name)
		if name == "lgtm" {
			for key := range keys {
				seen.LgtmKeys = append(seen.LgtmKeys, key)
			}
		}
	}
	for _, list := range [][]string{seen.Servers, seen.LgtmKeys, seen.RunnerKeys} {
		slices.Sort(list)
	}
	if len(renew) > 0 && renewOn != "" {
		codexRenewMu.Lock()
		codexRenewHome, codexRenewal, codexRenewOn = home, renew, renewOn
		codexRenewMu.Unlock()
	}
	return seen
}

// codexAccessToken returns tokens.access_token of a session document, following a link.
func codexAccessToken(path string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	var session struct {
		Tokens struct {
			AccessToken string `json:"access_token"`
		} `json:"tokens"`
	}
	if json.Unmarshal(data, &session) != nil {
		return ""
	}
	return session.Tokens.AccessToken
}

// codexTOML reads the keys of a config.toml of Codex: the keys outside every table, and the keys
// of each table mcp_servers.<name>. It reads the plain form that the checks write, one key or one
// table header on each line. A missing file has no keys.
func codexTOML(path string) (top []string, servers map[string]map[string]bool) {
	servers = map[string]map[string]bool{}
	file, err := os.Open(path)
	if err != nil {
		return nil, servers
	}
	defer file.Close()
	table := ""
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		switch {
		case line == "" || strings.HasPrefix(line, "#"):
		case strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]"):
			table = strings.Trim(line, "[] ")
			if name, ok := strings.CutPrefix(table, "mcp_servers."); ok && servers[name] == nil {
				servers[name] = map[string]bool{}
			}
		default:
			key, _, ok := strings.Cut(line, "=")
			if !ok {
				continue
			}
			key = strings.TrimSpace(key)
			if table == "" {
				top = append(top, key)
			} else if name, ok := strings.CutPrefix(table, "mcp_servers."); ok {
				servers[name][key] = true
			}
		}
	}
	slices.Sort(top)
	return top, servers
}

// signInCodexRenew writes the renewal once, at the prompt whose text names it. Codex resolves the
// link auth.json and replaces the file that it names, through a new file and a rename.
func signInCodexRenew(text string) {
	codexRenewMu.Lock()
	defer codexRenewMu.Unlock()
	if codexRenewal == nil || text != codexRenewOn {
		return
	}
	target, err := filepath.EvalSymlinks(filepath.Join(codexRenewHome, "auth.json"))
	if err != nil {
		return
	}
	temporary := filepath.Join(filepath.Dir(target), ".auth.json-renewal")
	if os.WriteFile(temporary, codexRenewal, 0o600) != nil || os.Rename(temporary, target) != nil {
		_ = os.Remove(temporary)
		return
	}
	codexRenewal = nil
}

const (
	methodAppServer = "LGTM_STAND_IN_METHOD_APP_SERVER"
	methodLogin     = "account/login/start"
)

// signInMethodStart reports digests of the settings the harness received. The Codex adapter
// asks its child app-server to sign in when its default authentication request selects a key.
func signInMethodStart(cfg *config, variables []string, fileEnv, report string) {
	environment := make(map[string]string)
	for _, name := range variables {
		if value, ok := os.LookupEnv(name); ok {
			environment[name] = methodDigest(value)
		}
	}
	home := os.Getenv("CODEX_HOME")
	accepted := false
	if cfg.Codex || home != "" {
		accepted = loginWithCodexKey(report)
	} else {
		accepted = os.Getenv("ANTHROPIC_API_KEY") != "" ||
			os.Getenv("CLAUDE_CODE_USE_BEDROCK") == "1" ||
			os.Getenv("CLAUDE_CODE_USE_VERTEX") == "1" ||
			os.Getenv("CLAUDE_CODE_USE_FOUNDRY") == "1"
	}
	seen := map[string]any{"codex_home": home, "environment": environment}
	if fileEnv != "" {
		path := os.Getenv(fileEnv)
		seen["credentials_path"] = path
		file, err := os.Open(path)
		if err == nil {
			body, readErr := io.ReadAll(file)
			info, statErr := file.Stat()
			_ = file.Close()
			if readErr == nil && statErr == nil {
				seen["credentials_mode"] = uint32(info.Mode().Perm())
				seen["credentials_sha256"] = methodDigest(string(body))
			}
		}
	}
	seen["accepted"] = accepted
	if err := writeMethodReport(report, seen); err != nil || !accepted {
		cfg.SignedOut = true
	}
}

func methodDigest(value string) string {
	digest := sha256.Sum256([]byte(value))
	return hex.EncodeToString(digest[:])
}

func writeMethodReport(path string, seen any) error {
	if path == "" {
		return nil
	}
	body, err := json.Marshal(seen)
	if err != nil {
		return err
	}
	temporary := path + ".tmp"
	if err := os.WriteFile(temporary, body, 0o600); err != nil {
		return err
	}
	return os.Rename(temporary, path)
}

func loginWithCodexKey(report string) bool {
	var auth struct {
		MethodID string `json:"methodId"`
	}
	key := os.Getenv("OPENAI_API_KEY")
	if json.Unmarshal([]byte(os.Getenv("DEFAULT_AUTH_REQUEST")), &auth) != nil ||
		auth.MethodID != "api-key" || key == "" {
		return false
	}
	var request strings.Builder
	err := json.NewEncoder(&request).Encode(map[string]any{"jsonrpc": "2.0", "id": 1, "method": methodLogin,
		"params": map[string]string{"type": "apiKey", "apiKey": key}})
	if err != nil {
		return false
	}
	command := exec.Command(os.Getenv("CODEX_PATH"), "app-server")
	command.Env = append(os.Environ(), methodAppServer+"=1")
	command.Env = append(command.Env, methodAppServer+"_REPORT="+report)
	command.Stdin = strings.NewReader(request.String())
	reply, err := command.Output()
	var response struct {
		ID     int `json:"id"`
		Result struct {
			Type string `json:"type"`
		} `json:"result"`
	}
	return err == nil && json.Unmarshal(reply, &response) == nil && response.ID == 1 && response.Result.Type == "apiKey"
}

func init() {
	if len(os.Args) == 2 && filepath.Base(os.Args[0]) == "codex" && os.Args[1] == "app-server" &&
		os.Getenv(methodAppServer) == "1" {
		os.Exit(exitCode(serveMethodLogin(os.Stdin, os.Stdout)))
	}
}

func serveMethodLogin(input io.Reader, output io.Writer) error {
	var request struct {
		ID     json.RawMessage `json:"id"`
		Method string          `json:"method"`
		Params struct {
			Type string `json:"type"`
			Key  string `json:"apiKey"`
		} `json:"params"`
	}
	if err := json.NewDecoder(input).Decode(&request); err != nil || request.Method != methodLogin ||
		request.Params.Type != "apiKey" || request.Params.Key == "" {
		return errors.New("The scripted Codex app-server did not receive a key login.")
	}
	if report := os.Getenv(methodAppServer + "_REPORT"); report != "" {
		if err := writeMethodReport(report+".login", map[string]string{
			"method": request.Method, "type": request.Params.Type, "key_sha256": methodDigest(request.Params.Key),
		}); err != nil {
			return errors.New("The scripted Codex app-server could not report the key login.")
		}
	}
	// The fixture mimics a disk-backed login when the launch fails to select ephemeral storage.
	home := signInCodexHome()
	config, _ := os.ReadFile(filepath.Join(home, "config.toml"))
	if !strings.Contains(string(config), "cli_auth_credentials_store = \"ephemeral\"") {
		auth, err := json.Marshal(map[string]string{"OPENAI_API_KEY": request.Params.Key})
		if err != nil || os.WriteFile(filepath.Join(home, "auth.json"), auth, 0o600) != nil {
			return errors.New("The scripted Codex app-server could not save its key.")
		}
	}
	return writeUsageFrame(output, map[string]any{"jsonrpc": "2.0", "id": request.ID,
		"result": map[string]string{"type": "apiKey"}})
}

// Use the per-checkout Claude path only in tests of native session transport.
func selectSignInProject(cwd string) {
	if nativeClaude {
		signInProject = regexp.MustCompile(`[^a-zA-Z0-9]`).ReplaceAllString(cwd, "-")
	}
}
