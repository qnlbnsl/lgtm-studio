package agents

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/checkout"
	"google.golang.org/protobuf/proto"
)

// The dedicated Architecture agent has no folder of the checkout. When it asks for source lines,
// the server answers with a grant that names the checkout and the file, and the runner reads the
// lines itself, outside the agent's sandbox (decision of 2026-12-15). The runner does not trust
// the grant. It checks every rule below by itself:
//
//   - The runner holds the checkout: the same check as for a machine call of Files and Git.
//   - The path is relative and stays inside the checkout after its symbolic links are resolved.
//   - The file is a regular file that Git tracks. An untracked or an ignored file is refused.
//   - The name does not look private: no environment file, key, certificate or credential file.
//   - The file is text and at most 8 MiB.
//   - One call returns at most 400 lines and about 40 KiB.
//   - Lines that look like secrets are replaced before the agent reads them.
//
// The modes do not differ. The runner that runs the agent is the runner that holds the checkout,
// in the personal mode and in the connected modes alike.

// Limits of one read.
const (
	// architectureSourceLines is the most lines of one read.
	architectureSourceLines = 400
	// architectureSourceBytes is the most bytes of lines in one answer. The link carries 64 KiB.
	architectureSourceBytes = 40 << 10
	// architectureSourceLineBytes is the most bytes of one line. A longer line is cut.
	architectureSourceLineBytes = 2000
	// architectureSourceFileBytes is the largest file that a read opens.
	architectureSourceFileBytes = 8 << 20
	// architectureRedacted replaces a value that looks like a secret.
	architectureRedacted = "[redacted]"
)

// The sentences that the agent reads when a read is refused. None names a path of the machine.
var (
	errSourceGrant     = errors.New("LGTM Studio did not allow this read.")
	errSourceCheckout  = errors.New("This machine no longer holds the checkout, so the file cannot be read.")
	errSourceGit       = errors.New("Git is not available on this machine, so the file cannot be read.")
	errSourceOutside   = errors.New("The path is not a path inside the repository.")
	errSourceMissing   = errors.New("The path is not a file of the working tree.")
	errSourceUntracked = errors.New("Git does not track this file, so it cannot be read.")
	errSourcePrivate   = errors.New("The file may hold secrets, so it cannot be read.")
	errSourceBinary    = errors.New("The file is not a text file.")
	errSourceLarge     = errors.New("The file is larger than 8 MiB, so it cannot be read.")
	errSourceFailed    = errors.New("The machine could not read the file.")
)

// architectureSourceResult finishes architecture_read_source after the server's answer. When the
// answer carries a grant, the runner reads the lines and returns them in place of the text. The
// grant never reaches the agent, because it names a path of this machine. architecture says
// whether the calling start is the dedicated Architecture agent's.
//
// A keeper holds no checkout and no Git. Its runner reads the lines before the answer reaches the
// keeper (answerKeeperTool), so a grant that reaches a keeper is refused.
func (r *Runner) architectureSourceResult(ctx context.Context, architecture bool, request *linkv1.CallToolRequest, response *linkv1.CallToolResponse) *linkv1.CallToolResponse {
	result := response.GetArchitecture()
	grant := result.GetSource()
	if grant == nil {
		return response
	}
	refuse := func(err error) *linkv1.CallToolResponse {
		return toolsRefusal(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_OTHER, err)
	}
	read := request.GetArchitecture().GetReadSource()
	if !architecture || read == nil || r.opts.keeperCheckout != nil ||
		path.Clean(read.GetPath()) != path.Clean(grant.GetPath()) {
		return refuse(errSourceGrant)
	}
	locator := checkout.Locator{Workspace: r.opts.Workspace, StateDir: r.opts.StateDir}
	text, err := readArchitectureSource(ctx, locator, grant, r.maskSourceLine)
	if err != nil {
		return refuse(err)
	}
	shown := proto.CloneOf(result)
	shown.Source, shown.Text = nil, text
	return &linkv1.CallToolResponse{Result: &linkv1.CallToolResponse_Architecture{Architecture: shown}}
}

// maskSourceLine masks every value that the link's filter knows as a secret, such as a sign-in
// token of this machine.
func (r *Runner) maskSourceLine(line string) string {
	if r.opts.Filter.Display == nil {
		return line
	}
	return r.opts.Filter.Display(line, len(line)+len(architectureRedacted))
}

// readArchitectureSource reads the granted lines of one tracked text file and returns them with
// their line numbers. An error is the sentence that the agent reads. mask screens one line for the
// secrets that the runner knows; it may be nil.
func readArchitectureSource(ctx context.Context, locator checkout.Locator, grant *linkv1.ArchitectureSourceGrant, mask func(string) string) (string, error) {
	name := grant.GetPath()
	if checkout.ValidPath(name) != nil || strings.ContainsRune(name, '\\') || !filepath.IsLocal(filepath.FromSlash(name)) {
		return "", errSourceOutside
	}
	if privateSourcePath(name) {
		return "", errSourcePrivate
	}
	// The locator accepts only a checkout that this runner holds: one in its repositories folder,
	// a saved repository, or a main checkout with a worktree of an agent.
	held, err := locator.Open(ctx, grant.GetCheckoutPath())
	if err != nil {
		var refusal *checkout.Error
		if errors.As(err, &refusal) && refusal.Kind == linkv1.CallErrorKind_CALL_ERROR_KIND_UNSUPPORTED {
			return "", errSourceGit
		}
		return "", errSourceCheckout
	}
	defer held.Close()
	git := locator.Git
	if git == "" {
		git = findWorktreeGit()
	}
	if git == "" {
		return "", errSourceGit
	}

	// Resolve every link of the path. The file that is read is the resolved one, so the rules
	// about the name and about Git apply to it.
	resolved, err := filepath.EvalSymlinks(filepath.Join(held.Path, filepath.FromSlash(name)))
	if err != nil {
		return "", errSourceMissing
	}
	relative, err := filepath.Rel(held.Path, resolved)
	if err != nil || !filepath.IsLocal(relative) {
		return "", errSourceOutside
	}
	relative = filepath.ToSlash(relative)
	if checkout.ValidPath(relative) != nil {
		return "", errSourceOutside
	}
	if privateSourcePath(relative) {
		return "", errSourcePrivate
	}
	named, err := os.Lstat(resolved)
	if err != nil || !named.Mode().IsRegular() {
		return "", errSourceMissing
	}
	// An untracked file, an ignored file and a file of a submodule are not in the index.
	if _, err := worktreeGitOutput(ctx, git, held.Path, "--literal-pathspecs", "ls-files", "--error-unmatch", "--", relative); err != nil {
		if ctx.Err() != nil {
			return "", errSourceFailed
		}
		return "", errSourceUntracked
	}

	// The root refuses a path that leaves the checkout, also when a link changed after the check.
	root, err := os.OpenRoot(held.Path)
	if err != nil {
		return "", errSourceCheckout
	}
	defer root.Close()
	file, err := root.Open(filepath.FromSlash(relative))
	if err != nil {
		return "", errSourceMissing
	}
	defer file.Close()
	opened, err := file.Stat()
	if err != nil || !opened.Mode().IsRegular() || !os.SameFile(named, opened) {
		return "", errSourceMissing
	}
	if opened.Size() > architectureSourceFileBytes {
		return "", errSourceLarge
	}
	data, err := io.ReadAll(io.LimitReader(file, architectureSourceFileBytes+1))
	if err != nil {
		return "", errSourceFailed
	}
	if len(data) > architectureSourceFileBytes {
		return "", errSourceLarge
	}
	if bytes.IndexByte(data, 0) >= 0 {
		return "", errSourceBinary
	}
	return sourceLines(name, data, grant.GetStartLine(), grant.GetLineCount(), mask), nil
}

// sourceLines formats the lines of data from start, at most count of them, with their numbers.
// It screens every line of the file from the first one, because a private key may begin before
// the first line that is shown.
func sourceLines(name string, data []byte, start, count uint32, mask func(string) string) string {
	if start == 0 {
		start = 1
	}
	if count == 0 || count > architectureSourceLines {
		count = architectureSourceLines
	}
	lines := bytes.Split(data, []byte{'\n'})
	if len(lines) > 0 && len(lines[len(lines)-1]) == 0 {
		// The text ends with a line ending, which begins no further line.
		lines = lines[:len(lines)-1]
	}
	total := uint32(len(lines))
	if total == 0 {
		return name + " is empty."
	}
	if start > total {
		return fmt.Sprintf("%s has %d lines. Line %d does not exist.", name, total, start)
	}
	screen := sourceScreen{config: configSourcePath(name)}
	var body strings.Builder
	last := start - 1
	for i, raw := range lines {
		number := uint32(i + 1)
		if number >= start+count {
			break
		}
		line := screen.line(strings.TrimSuffix(string(raw), "\r"))
		if number < start {
			continue
		}
		if mask != nil {
			if masked := mask(line); masked != line {
				line = masked
				screen.replaced++
			}
		}
		line = strings.ToValidUTF8(line, "�")
		if len(line) > architectureSourceLineBytes {
			line = truncateUTF8(line, architectureSourceLineBytes) + " … [line cut]"
		}
		entry := fmt.Sprintf("%6d\t%s\n", number, line)
		if body.Len()+len(entry) > architectureSourceBytes && body.Len() > 0 {
			break
		}
		body.WriteString(entry)
		last = number
	}
	var out strings.Builder
	fmt.Fprintf(&out, "%s, lines %d to %d of %d.\n", name, start, last, total)
	out.WriteString(body.String())
	if last < total {
		fmt.Fprintf(&out, "More lines follow. Continue with start_line %d.\n", last+1)
	}
	if screen.replaced > 0 {
		out.WriteString("Values that look like secrets were replaced by " + architectureRedacted + ".\n")
	}
	return out.String()
}

// privateSourceNames are whole file names that hold credentials by convention.
var privateSourceNames = map[string]bool{
	".npmrc": true, ".yarnrc": true, ".pypirc": true, ".netrc": true, "_netrc": true, ".htpasswd": true, ".pgpass": true,
	".git-credentials": true, ".dockercfg": true, "credentials": true, "kubeconfig": true, "id_rsa": true, "id_dsa": true,
	"id_ecdsa": true, "id_ed25519": true, "terraform.tfstate": true, "htpasswd": true, "shadow": true, "master.key": true,
}

// privateSourceFolders are folders whose files are private settings of a person or a machine.
var privateSourceFolders = map[string]bool{
	".ssh": true, ".aws": true, ".gnupg": true, ".kube": true, ".azure": true, ".gcloud": true, ".docker": true,
}

// privateSourceExtensions are the endings of keys, certificates, key stores and state files.
var privateSourceExtensions = map[string]bool{
	".pem": true, ".key": true, ".p12": true, ".pfx": true, ".jks": true, ".keystore": true, ".crt": true, ".cer": true,
	".der": true, ".p8": true, ".asc": true, ".gpg": true, ".pgp": true, ".kdbx": true, ".ppk": true, ".pkcs12": true,
	".tfvars": true, ".tfstate": true, ".ovpn": true, ".mobileprovision": true,
}

// dataSourceExtensions are the endings of files that hold settings and not code. A settings file
// whose name speaks of secrets or credentials is private.
var dataSourceExtensions = map[string]bool{
	".json": true, ".yml": true, ".yaml": true, ".toml": true, ".ini": true, ".txt": true, ".env": true, ".properties": true,
	".xml": true, ".conf": true, ".cfg": true, ".config": true, ".plist": true, "": true,
}

// privateSourcePath says whether a path of a checkout looks private by its name alone: an
// environment file, a key, a certificate or a credential file. The check is conservative. It
// refuses some harmless files, such as an example environment file, and never opens one to decide.
func privateSourcePath(name string) bool {
	elements := strings.Split(strings.ToLower(name), "/")
	for _, folder := range elements[:len(elements)-1] {
		if privateSourceFolders[folder] {
			return true
		}
	}
	base := elements[len(elements)-1]
	extension := path.Ext(base)
	switch {
	case privateSourceNames[base], privateSourceExtensions[extension]:
		return true
	case base == ".env", strings.HasPrefix(base, ".env."), strings.HasSuffix(base, ".env"), strings.HasPrefix(base, ".envrc"):
		return true
	case strings.HasPrefix(base, "id_rsa"), strings.HasPrefix(base, "id_dsa"), strings.HasPrefix(base, "id_ecdsa"),
		strings.HasPrefix(base, "id_ed25519"):
		return true
	case strings.Contains(base, ".tfstate"), strings.HasPrefix(base, "service-account") && extension == ".json",
		strings.HasPrefix(base, "service_account") && extension == ".json":
		return true
	}
	if dataSourceExtensions[extension] {
		for _, word := range []string{"secret", "credential", "password", "passwd", "private_key", "private-key", "privatekey"} {
			if strings.Contains(base, word) {
				return true
			}
		}
	}
	return false
}

// configSourcePath says whether a file holds settings, where a value stands unquoted after a name.
func configSourcePath(name string) bool {
	base := strings.ToLower(path.Base(name))
	switch path.Ext(base) {
	case ".yml", ".yaml", ".toml", ".ini", ".properties", ".conf", ".cfg", ".config", ".env", ".sh", ".bash", ".zsh", ".service":
		return true
	}
	return base == "dockerfile" || strings.HasPrefix(base, "dockerfile.") || strings.HasPrefix(base, "docker-compose")
}

// The patterns of the screen. They are conservative: they replace some values that are no secret.
var (
	sourceKeyBegin = regexp.MustCompile(`-----BEGIN [A-Z0-9 ]*PRIVATE KEY(?: BLOCK)?-----`)
	sourceKeyEnd   = regexp.MustCompile(`-----END [A-Z0-9 ]*PRIVATE KEY(?: BLOCK)?-----`)
	// Tokens whose shape names their issuer, and signed web tokens.
	sourceKnownToken = regexp.MustCompile(`\b(?:gh[pousr]_[A-Za-z0-9]{30,}|github_pat_[A-Za-z0-9_]{30,}|glpat-[A-Za-z0-9_-]{20,}` +
		`|sk-[A-Za-z0-9_-]{20,}|xox[abprs]-[A-Za-z0-9-]{10,}|AKIA[0-9A-Z]{16}|ASIA[0-9A-Z]{16}|AIza[0-9A-Za-z_-]{35}` +
		`|eyJ[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,})`)
	// A password inside an address, such as scheme://user:password@host.
	sourceAddressPassword = regexp.MustCompile(`([A-Za-z][A-Za-z0-9+.-]*://[^\s/:@"'` + "`" + `]+:)([^\s/@"'` + "`" + `]{3,})@`)
	// A quoted value after a name that speaks of a secret.
	sourceQuotedValue = regexp.MustCompile("(?i)((secret|token|passw(?:or)?d|passphrase|pwd|credential|api[_-]?key|access[_-]?key|" +
		"private[_-]?key|auth|key)[a-z0-9_.-]*[\"']?\\s*(?::=|=>|=|:)\\s*)([\"'`])([^\"'`\\s]{6,})([\"'`])")
	// An unquoted value after such a name, up to the end of the line.
	sourceBareValue = regexp.MustCompile(`(?i)^(\s*(?:export\s+|set\s+|-\s+)?[a-z0-9_.-]*(secret|token|passw(?:or)?d|passphrase|pwd|credential|key|auth)` +
		`[a-z0-9_.-]*\s*[=:]\s*)([A-Za-z0-9+/_.=~:@!%^&*-]{8,})(\s*(?:#.*)?)$`)
	// A name written like a variable of the environment, such as API_TOKEN=.
	sourceEnvironmentName = regexp.MustCompile(`^\s*(?:export\s+)?[A-Z][A-Z0-9_]*=`)
)

// sourceScreen screens the lines of one file in order. It remembers whether a private key block
// is open.
type sourceScreen struct {
	// config is true for a settings file, where an unquoted value after a name is screened.
	config bool
	inKey  bool
	// replaced counts the lines that the screen changed.
	replaced int
}

// passwordWord says whether the name of a value speaks of a password, whose value may be short.
func passwordWord(word string) bool {
	word = strings.ToLower(word)
	return strings.HasPrefix(word, "pass") || word == "pwd"
}

// tokenLike says whether a value has the shape of a generated secret: long, of the characters of
// an encoded token, and with both a letter and a digit.
func tokenLike(value string, length int) bool {
	if len(value) < length {
		return false
	}
	letter, digit := false, false
	for _, r := range value {
		switch {
		case r >= '0' && r <= '9':
			digit = true
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z':
			letter = true
		case strings.ContainsRune("+/_-.=~:", r):
		default:
			return false
		}
	}
	return letter && digit
}

// line returns one line with every value that looks like a secret replaced.
func (s *sourceScreen) line(text string) string {
	screened := s.screen(text)
	if screened != text {
		s.replaced++
	}
	return screened
}

func (s *sourceScreen) screen(text string) string {
	if s.inKey {
		if end := sourceKeyEnd.FindStringIndex(text); end != nil {
			s.inKey = false
			return architectureRedacted + s.screen(text[end[1]:])
		}
		return architectureRedacted
	}
	if begin := sourceKeyBegin.FindStringIndex(text); begin != nil {
		rest := text[begin[1]:]
		if end := sourceKeyEnd.FindStringIndex(rest); end != nil {
			// The whole key stands on one line, as in a quoted text with escaped line endings.
			return s.values(text[:begin[0]]) + architectureRedacted + s.screen(rest[end[1]:])
		}
		s.inKey = true
		return s.values(text[:begin[0]]) + architectureRedacted
	}
	return s.values(text)
}

// values replaces the secrets of a line outside a private key block.
func (s *sourceScreen) values(text string) string {
	text = sourceKnownToken.ReplaceAllString(text, architectureRedacted)
	text = sourceAddressPassword.ReplaceAllString(text, "${1}"+architectureRedacted+"@")
	text = sourceQuotedValue.ReplaceAllStringFunc(text, func(match string) string {
		parts := sourceQuotedValue.FindStringSubmatch(match)
		if !passwordWord(parts[2]) && !tokenLike(parts[4], 16) {
			return match
		}
		return parts[1] + parts[3] + architectureRedacted + parts[5]
	})
	if parts := sourceBareValue.FindStringSubmatch(text); parts != nil && (s.config || sourceEnvironmentName.MatchString(text)) {
		if passwordWord(parts[2]) || tokenLike(parts[3], 12) {
			text = parts[1] + architectureRedacted + parts[4]
		}
	}
	return text
}
