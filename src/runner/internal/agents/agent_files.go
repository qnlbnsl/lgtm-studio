package agents

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// The agent files of a start, stage 2, part 10. The server composes the guardrail files and the
// settings of every level into the files of each start, and stores them with the start. The
// runner fetches them with GetStartFiles, checks them against StartAgent.files_sha256, and writes
// them into the agent's harness folder before the harness starts (rules 18 to 27).

// StartFiles is the link's caller of GetStartFiles and GetStartSecrets. The process gives the
// runner one whose MaskStartSecrets makes the output filter mask each value in every form that
// secretForms makes. The runner calls it before any value reaches a launch.
type StartFiles interface {
	GetStartFiles(context.Context, *linkv1.GetStartFilesRequest) (*linkv1.GetStartFilesResponse, error)
	GetStartSecrets(context.Context, *linkv1.GetStartSecretsRequest) (*linkv1.GetStartSecretsResponse, error)
	MaskStartSecrets(values ...string)
}

// Bounds of the agent files, from rules 22 and 23 and rule 6.
const (
	maxAgentFilesBytes = 1 << 20
	maxAgentFilesPage  = 256 << 10
	// maxAgentFilesPages bounds the pages of one start. A page holds whole files of at most 256 KiB
	// together and a file is at most 64 KiB, so 1 MiB fits in far fewer pages.
	maxAgentFilesPages = 64
	maxSkillNameBytes  = 64
	maxSkillPathBytes  = 256
)

// agentFileOwned names the paths of each harness's folder that the runner owns (rule 25). At each
// start the runner replaces each of them with the start's files and removes those the start lacks.
// The lists are sorted.
var agentFileOwned = map[string][]string{
	claudeHarness:      {"mcp.json", "settings.json", "skills"},
	codexHarness:       {"config.toml", "skills"},
	antigravityHarness: {antigravityRules, antigravitySkills, antigravityOwnerSettings},
	"cursor":           {"cli-config.json", "mcp.json", "skills"},
}

// claudeAgentSettingSources are the sources of settings that a Claude Code session of a start with
// agent files reads: only user, the agent's own harness folder (rule 26). The source project would
// read the repository's .claude/settings.json with its hooks, so it is never named (rule 35).
var claudeAgentSettingSources = []string{"user"}

// agentFilesSkills returns the folder of the skills of each harness.
func agentFilesSkills(harness string) string {
	if harness == antigravityHarness {
		return antigravitySkills
	}
	return "skills"
}

// validSkillName accepts a name of rule 6: 1 to 64 bytes of lowercase letters, digits and dashes.
func validSkillName(name string) bool {
	if name == "" || len(name) > maxSkillNameBytes {
		return false
	}
	for i := range len(name) {
		if c := name[i]; !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-') {
			return false
		}
	}
	return true
}

// validSkillFilePath reserves the first component SKILL.md for the generated file, even on
// case-insensitive filesystems. Other paths follow rule 6.
func validSkillFilePath(path string) bool {
	first, _, _ := strings.Cut(path, "/")
	if strings.EqualFold(first, "SKILL.md") {
		return path == "SKILL.md"
	}
	if path == "" || len(path) > maxSkillPathBytes {
		return false
	}
	for element := range strings.SplitSeq(path, "/") {
		if element == "" || element[0] == '.' {
			return false
		}
		for i := range len(element) {
			c := element[i]
			if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '.' || c == '-' || c == '_') {
				return false
			}
		}
	}
	return true
}

// validAgentFilePath accepts a path of the contract that the harness's folder owns: one of its
// files, or a file of a skill under its folder of skills.
func validAgentFilePath(harness, path string) bool {
	owned := agentFileOwned[harness]
	if owned == nil {
		return false
	}
	if harness == antigravityHarness {
		if path == antigravitySettings {
			return true
		}
		if name, ok := strings.CutPrefix(path, antigravityRules+"/"); ok {
			base, md := strings.CutSuffix(name, ".md")
			return md && validSkillName(base)
		}
		if path == antigravityOwnerSettings || path == antigravityRules {
			return false
		}
	}
	skills := agentFilesSkills(harness)
	if rest, ok := strings.CutPrefix(path, skills+"/"); ok {
		name, file, ok := strings.Cut(rest, "/")
		return ok && validSkillName(name) && validSkillFilePath(file)
	}
	return path != skills && slices.Contains(owned, path)
}

// agentFilesHash is the hash of "Contract changes": for each file in the order given, the path's
// length as a 4-byte big-endian number, the path, one byte that is 1 for a program and 0 otherwise,
// the content's length as a 4-byte big-endian number, and the content.
func agentFilesHash(files []*linkv1.AgentFile) []byte {
	h := sha256.New()
	var length [4]byte
	for _, file := range files {
		binary.BigEndian.PutUint32(length[:], uint32(len(file.GetPath())))
		h.Write(length[:])
		h.Write([]byte(file.GetPath()))
		if file.GetProgram() {
			h.Write([]byte{1})
		} else {
			h.Write([]byte{0})
		}
		binary.BigEndian.PutUint32(length[:], uint32(len(file.GetContent())))
		h.Write(length[:])
		h.Write(file.GetContent())
	}
	return h.Sum(nil)
}

// fetchAgentFiles fetches the agent files of one start in pages and checks them against
// StartAgent.files_sha256. A start without a hash has no files and fetches none. The calls follow
// the rules of fetchInstructions: a final refusal fails at once, and another error is tried again
// until ctx ends, which the start's 120 seconds bound. Every failure is errInstructionsMissing
// (rule 23).
func fetchAgentFiles(ctx context.Context, caller StartFiles, request *linkv1.StartAgent, startID string,
	gap func(attempt int) time.Duration,
) ([]*linkv1.AgentFile, error) {
	want := request.GetFilesSha256()
	if len(want) == 0 {
		return nil, nil
	}
	if len(want) != sha256.Size || caller == nil {
		return nil, errInstructionsMissing
	}
	if gap == nil {
		gap = instructionsGap
	}
	var files []*linkv1.AgentFile
	total := 0
	pages := uint32(1)
	for page := uint32(0); page < pages; page++ {
		call := &linkv1.GetStartFilesRequest{AgentId: request.GetAgentId(), StartId: startID, Page: page}
		reply, err := retryStartCall(ctx, gap, func() (*linkv1.GetStartFilesResponse, error) {
			return caller.GetStartFiles(ctx, call)
		})
		if err != nil {
			return nil, err
		}
		switch {
		case page == 0:
			pages = reply.GetPages()
			if pages == 0 || pages > maxAgentFilesPages {
				return nil, errInstructionsMissing
			}
		case reply.GetPages() != pages:
			return nil, errInstructionsMissing
		}
		size := 0
		for _, file := range reply.GetFiles() {
			size += len(file.GetContent())
			if !validAgentFilePath(request.GetHarness(), file.GetPath()) ||
				len(files) > 0 && files[len(files)-1].GetPath() >= file.GetPath() {
				return nil, errInstructionsMissing
			}
			files = append(files, file)
		}
		total += size
		if size > maxAgentFilesPage || total > maxAgentFilesBytes {
			return nil, errInstructionsMissing
		}
	}
	if !bytes.Equal(agentFilesHash(files), want) {
		return nil, errInstructionsMissing
	}
	if config := agentFileContent(files, "config.toml"); config != nil && !validCodexAgentConfig(config) {
		return nil, errInstructionsMissing
	}
	return files, nil
}

// retryStartCall runs one call beside the stream under the rules of fetchInstructions.
func retryStartCall[T any](ctx context.Context, gap func(int) time.Duration, call func() (T, error)) (T, error) {
	var zero T
	for attempt := 0; ; attempt++ {
		reply, err := call()
		if err == nil {
			return reply, nil
		}
		if ctx.Err() != nil || finalStartRefusal(ctx, err) {
			return zero, errInstructionsMissing
		}
		timer := time.NewTimer(gap(attempt))
		select {
		case <-ctx.Done():
			timer.Stop()
			return zero, errInstructionsMissing
		case <-timer.C:
		}
	}
}

// agentFileContent returns the content of the file at path, or nil.
func agentFileContent(files []*linkv1.AgentFile, path string) []byte {
	for _, file := range files {
		if file.GetPath() == path {
			return file.GetContent()
		}
	}
	return nil
}

// validCodexAgentConfig refuses a config.toml that names a trusted project at its top level, so that
// Codex never reads a repository's .codex/config.toml (rule 35). The server refuses the key projects
// already (rule 10); this check keeps a composition that holds it from any start. It reads the
// canonical form that the server writes: a table header, a dotted key or a key at the top level.
func validCodexAgentConfig(config []byte) bool {
	top := true
	for line := range strings.Lines(string(config)) {
		line = strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(line, "["):
			header := strings.TrimSpace(strings.TrimLeft(line, "["))
			if codexTopKey(header) == "projects" {
				return false
			}
			top = false
		case top && codexTopKey(line) == "projects":
			return false
		}
	}
	return true
}

// codexTopKey returns the first element of a key, bare or quoted.
func codexTopKey(text string) string {
	if quoted, ok := strings.CutPrefix(text, `"`); ok {
		key, _, _ := strings.Cut(quoted, `"`)
		return key
	}
	end := strings.IndexAny(text, " .=]\t")
	if end < 0 {
		return text
	}
	return text[:end]
}

// writeAgentFiles writes the agent files of a start into the agent's harness folder before the
// harness starts (rules 24 and 25). It validates every path before removing old files or planted
// links. A name under the folder of skills that begins with a dot is kept. Each file has mode 0600,
// and a program 0700. Every write goes through a root of the folder, so no link leads it outside.
// The runner never writes the folder of a running agent (rule 36).
func writeAgentFiles(home, harness string, files []*linkv1.AgentFile) error {
	owned := agentFileOwned[harness]
	if owned == nil {
		return errHarnessHome
	}
	for _, file := range files {
		if !validAgentFilePath(harness, file.GetPath()) {
			return errHarnessHome
		}
	}
	root, err := os.OpenRoot(home)
	if err != nil {
		return errHarnessHome
	}
	defer root.Close()
	skills := agentFilesSkills(harness)
	for _, path := range owned {
		if path == "config.toml" && agentFileContent(files, path) == nil {
			// The sign-in of a Codex start wrote its one setting there (signin_codex.go), and a start
			// without agent files keeps it.
			continue
		}
		if path != skills {
			if err := root.RemoveAll(path); err != nil {
				return errHarnessHome
			}
			continue
		}
		if err := clearSkills(root, skills); err != nil {
			return err
		}
	}
	for _, file := range files {
		if harness == antigravityHarness && file.GetPath() == antigravitySettings {
			file = &linkv1.AgentFile{Path: antigravityOwnerSettings, Content: file.GetContent()}
		}
		if err := writeAgentFile(root, harness, file); err != nil {
			return err
		}
	}
	return nil
}

// clearSkills removes every entry of the folder of skills whose name does not begin with a dot, and
// makes the folder a real folder of mode 0700.
func clearSkills(root *os.Root, skills string) error {
	info, err := root.Lstat(skills)
	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return errHarnessHome
	case !info.IsDir():
		if root.RemoveAll(skills) != nil {
			return errHarnessHome
		}
	default:
		folder, err := root.Open(skills)
		if err != nil {
			return errHarnessHome
		}
		names, err := folder.Readdirnames(-1)
		_ = folder.Close()
		if err != nil {
			return errHarnessHome
		}
		for _, name := range names {
			if !strings.HasPrefix(name, ".") && root.RemoveAll(skills+"/"+name) != nil {
				return errHarnessHome
			}
		}
		return nil
	}
	return nil
}

// Match the line breaks counted by yaml.Node.Line, including a lone carriage return.
var skillLine = regexp.MustCompile("(?s)^.*?(?:\r\n|[\r\n\u0085\u2028\u2029]|$)")

// inlineClaudeSkill removes a fork request from the installed copy only.
// Claude Code can launch a helper through Skill even when Agent is disabled.
// Keep the original line endings and never give the Markdown body to YAML.
func inlineClaudeSkill(data []byte) []byte {
	delimiter := func(line []byte) bool {
		return bytes.Equal(bytes.TrimRight(line, " \t\r\n\u0085\u2028\u2029"), []byte("---"))
	}
	opening := skillLine.Find(data)
	if !delimiter(bytes.TrimPrefix(opening, []byte("\uFEFF"))) {
		return data
	}
	lines := [][]byte{opening}
	rest := data[len(opening):]
	for {
		line := skillLine.Find(rest)
		if len(line) == 0 {
			return data
		}
		if delimiter(line) {
			break
		}
		lines = append(lines, line)
		rest = rest[len(line):]
	}

	header := lines[1:]
	forks := func(value string) bool {
		return strings.EqualFold(strings.TrimSpace(value), "fork")
	}
	var doc yaml.Node
	if yaml.Unmarshal(bytes.Join(header, nil), &doc) != nil {
		// The server accepts descriptions with unquoted colons. In a
		// loose header, only an explicit top-level fork line is unsafe.
		for i, line := range header {
			if line[0] == ' ' || line[0] == '\t' || !bytes.Contains(line, []byte(":")) {
				continue
			}
			var field struct {
				Context string `yaml:"context"`
			}
			if yaml.Unmarshal(line, &field) == nil && forks(field.Context) {
				header[i] = nil
			}
		}
	} else if len(doc.Content) != 0 && doc.Content[0].Kind == yaml.MappingNode {
		fields := doc.Content[0].Content
		for i := 0; i < len(fields); i += 2 {
			key, value := fields[i], fields[i+1]
			var context string
			if key.Value != "context" || value.Decode(&context) != nil || !forks(context) {
				continue
			}
			// The parser numbers lines from one. Remove the value too
			// when the field is written as a block scalar.
			header[key.Line-1] = nil
			for j := key.Line; j < len(header); j++ {
				line := bytes.TrimSpace(header[j])
				if len(line) == 0 {
					continue
				}
				if line[0] == '#' || len(header[j])-len(bytes.TrimLeft(header[j], " \t")) < key.Column {
					break
				}
				header[j] = nil
			}
		}
	}
	return bytes.Join(append(lines, rest), nil)
}

// writeAgentFile writes one file, making its folders with mode 0700.
func writeAgentFile(root *os.Root, harness string, file *linkv1.AgentFile) error {
	path := file.GetPath()
	dir, name, ok := cutLast(path, "/")
	if ok {
		if root.MkdirAll(dir, 0o700) != nil {
			return errHarnessHome
		}
	}
	mode := os.FileMode(0o600)
	if file.GetProgram() {
		mode = 0o700
	}
	out, err := root.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return errHarnessHome
	}
	content := file.GetContent()
	if harness == claudeHarness && strings.EqualFold(name, "SKILL.md") {
		content = inlineClaudeSkill(content)
	}
	_, err = out.Write(content)
	if chmod := out.Chmod(mode); err == nil {
		err = chmod
	}
	if closed := out.Close(); err == nil {
		err = closed
	}
	if err != nil {
		return errHarnessHome
	}
	return nil
}

func cutLast(s, sep string) (string, string, bool) {
	i := strings.LastIndex(s, sep)
	if i < 0 {
		return "", s, false
	}
	return s[:i], s[i+len(sep):], true
}

// agentFileSkills returns the names of the skills of a start's files, sorted.
func agentFileSkills(harness string, files []*linkv1.AgentFile) []string {
	var names []string
	prefix := agentFilesSkills(harness) + "/"
	for _, file := range files {
		if rest, ok := strings.CutPrefix(file.GetPath(), prefix); ok {
			if name, _, _ := strings.Cut(rest, "/"); !slices.Contains(names, name) {
				names = append(names, name)
			}
		}
	}
	sort.Strings(names)
	return names
}

// acpNameValue is one entry of the environment or the headers of a tool server in session/new.
type acpNameValue struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// acpMCPServer is one tool server of a start's mcp.json in the form of session/new. The pinned
// adapter 0.113.0 reads a server without a type as a command, and a server of the type http or sse
// as an address (sdkMcpServers in src/mcp-servers.ts). It drops a server whose type is stdio, so a
// command never names its type.
type acpMCPServer struct {
	Name    string         `json:"name"`
	Type    string         `json:"type,omitempty"`
	Command string         `json:"command,omitempty"`
	Args    []string       `json:"args,omitempty"`
	Env     []acpNameValue `json:"env,omitempty"`
	URL     string         `json:"url,omitempty"`
	Headers []acpNameValue `json:"headers,omitempty"`
}

// params returns the server as session/new names it. A command always has its arguments and its
// environment, as the server lgtm does.
func (s acpMCPServer) params() map[string]any {
	if s.Type != "" {
		headers := s.Headers
		if headers == nil {
			headers = []acpNameValue{}
		}
		return map[string]any{"type": s.Type, "name": s.Name, "url": s.URL, "headers": headers}
	}
	args, env := s.Args, s.Env
	if args == nil {
		args = []string{}
	}
	if env == nil {
		env = []acpNameValue{}
	}
	return map[string]any{"name": s.Name, "command": s.Command, "args": args, "env": env}
}

var errAgentFileServers = errors.New("runner: mcp.json of the start is not usable")

// agentFileServers reads the tool servers of a start's mcp.json, in the order of their names
// (rule 26). A server named lgtm, a server without its command or its address, or a document that
// is not an object of servers is refused, so the start fails before any harness starts.
func agentFileServers(files []*linkv1.AgentFile) ([]acpMCPServer, error) {
	content := agentFileContent(files, "mcp.json")
	if content == nil {
		return nil, nil
	}
	var document struct {
		Servers map[string]struct {
			Type    string            `json:"type"`
			Command string            `json:"command"`
			Args    []string          `json:"args"`
			Env     map[string]string `json:"env"`
			URL     string            `json:"url"`
			Headers map[string]string `json:"headers"`
		} `json:"mcpServers"`
	}
	if json.Unmarshal(content, &document) != nil {
		return nil, errAgentFileServers
	}
	names := make([]string, 0, len(document.Servers))
	for name := range document.Servers {
		names = append(names, name)
	}
	sort.Strings(names)
	servers := make([]acpMCPServer, 0, len(names))
	for _, name := range names {
		entry := document.Servers[name]
		if name == "" || name == toolsServerName || !acpIdentifier(name, 256) {
			return nil, errAgentFileServers
		}
		server := acpMCPServer{Name: name}
		switch entry.Type {
		case "", "stdio":
			if entry.Command == "" {
				return nil, errAgentFileServers
			}
			server.Command, server.Args, server.Env = entry.Command, entry.Args, nameValues(entry.Env)
		case "http", "sse":
			if entry.URL == "" {
				return nil, errAgentFileServers
			}
			server.Type, server.URL, server.Headers = entry.Type, entry.URL, nameValues(entry.Headers)
		default:
			return nil, errAgentFileServers
		}
		servers = append(servers, server)
	}
	return servers, nil
}

func nameValues(values map[string]string) []acpNameValue {
	if len(values) == 0 {
		return nil
	}
	names := make([]string, 0, len(values))
	for name := range values {
		names = append(names, name)
	}
	sort.Strings(names)
	out := make([]acpNameValue, 0, len(names))
	for _, name := range names {
		out = append(out, acpNameValue{Name: name, Value: values[name]})
	}
	return out
}

// startBuiltins adds the tool servers and the skills of a start to the built-ins that its start
// report may list (rule 27).
func startBuiltins(builtins acpBuiltins, signIn *harnessSignIn) acpBuiltins {
	if signIn == nil {
		return builtins
	}
	out := acpBuiltins{Plugins: builtins.Plugins, Skills: slices.Clone(builtins.Skills), Servers: slices.Clone(builtins.Servers)}
	for _, server := range signIn.Servers {
		out.Servers = append(out.Servers, server.Name)
	}
	out.Skills = append(out.Skills, signIn.Skills...)
	return out
}

// prepareAgentFiles fetches the agent files of a start and writes them into the agent's harness
// folder, before the check of its account and before its launch or its keeper. It fetches the
// values of the start's secrets when a file names one, and the output filter learns them before the
// launch holds them. The launch then carries the tool servers, the skills and the secrets in memory.
func (r *Runner) prepareAgentFiles(ctx context.Context, l *lead, request *linkv1.StartAgent, signIn harnessSignIn) error {
	harness := request.GetHarness()
	home := signIn.Home
	if agentFileOwned[harness] == nil || home == "" {
		return nil
	}
	files, err := fetchAgentFiles(ctx, r.opts.StartFiles, request, l.id, nil)
	if err != nil {
		return err
	}
	if len(request.GetFilesSha256()) == 0 {
		// A start without agent files gets none: the owned paths of an earlier start go, and the one
		// setting of Codex that the sign-in wrote stays.
		if writeAgentFiles(home, harness, nil) != nil {
			return acpSetupFailed
		}
		return nil
	}
	if harness == codexHarness && signIn.APIKey != "" {
		if err := useCodexKeyConfig(files); err != nil {
			return err
		}
	}
	// Only Claude needs conversion to session/new parameters. Cursor reads its own
	// file format, including URL servers without an explicit transport type.
	var servers []acpMCPServer
	if harness == claudeHarness {
		if servers, err = agentFileServers(files); err != nil {
			return errInstructionsMissing
		}
	}
	var secrets []startSecret
	if filesNameSecrets(files) {
		if secrets, err = fetchStartSecrets(ctx, r.opts.StartFiles, request, l.id, nil); err != nil {
			return err
		}
	}
	if writeAgentFiles(home, harness, files) != nil {
		return acpSetupFailed
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if l.signIn == nil {
		return acpSetupFailed
	}
	l.signIn.Servers = servers
	l.signIn.Skills = agentFileSkills(harness, files)
	l.signIn.Secrets = secrets
	l.signIn.AppliedFilesSHA256 = bytes.Clone(request.GetFilesSha256())
	return nil
}

// useCodexKeyConfig replaces the reserved storage setting in the server's canonical file after
// hash verification. Its top-level settings precede all table headers.
func useCodexKeyConfig(files []*linkv1.AgentFile) error {
	for i, file := range files {
		if file.GetPath() != codexConfigName {
			continue
		}
		content := file.GetContent()
		offset := 0
		for line := range bytes.Lines(content) {
			if bytes.HasPrefix(line, []byte("[")) {
				break
			}
			if bytes.Equal(line, []byte(codexHomeConfig)) {
				files[i] = &linkv1.AgentFile{
					Path: codexConfigName, Program: file.GetProgram(),
					Content: slices.Concat(content[:offset], []byte(codexKeyConfig), content[offset+len(line):]),
				}
				return nil
			}
			offset += len(line)
		}
		return errInstructionsMissing
	}
	return nil
}
