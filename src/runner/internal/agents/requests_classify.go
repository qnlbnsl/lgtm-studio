package agents

import (
	"errors"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"google.golang.org/protobuf/proto"
)

// The limits of a reported request, from link revision 4 as amended on 2026-12-01.
const (
	requestTitleLimit   = 512
	requestCommandLimit = 8192
	requestFolderLimit  = 8192
	requestPreviewLimit = 4096
	requestPathLimit    = 1024
	requestPathCount    = 32
	requestHostLimit    = 255
	requestToolLimit    = 128
	requestLabelLimit   = 128
	requestChoiceLimit  = 8
	// requestOptionLimit bounds the options of a request that the runner keeps. Both pinned adapters
	// offer at most eight.
	requestOptionLimit = 16
	// requestPathRead bounds one path as the adapter names it, before it is resolved.
	requestPathRead = 4096
	// requestURLRead bounds a fetched address, of which only the host is reported.
	requestURLRead = 2048
	// requestAskedLimit bounds one encoded RequestAsked.
	requestAskedLimit = 49152
)

// requestInput is what the runner reads from the rawInput of a request's tool call.
type requestInput struct {
	command, cwd, url, host, plan, description  string
	commandCut, cwdCut, planCut, descriptionCut bool
	// commandJoined says that the command was a list of arguments joined by spaces, which loses
	// their boundaries. urlCut and hostCut say that the address or the host was longer than the
	// runner reads. Each leaves the subject not whole. Issue 1904.
	commandJoined, urlCut, hostCut bool
	// files are the paths that the input names: file_path, notebook_path and path.
	files    []string
	filesCut bool
	// additional is Codex's additionalPermissions of a command, which widens its sandbox.
	additional bool
}

// requestOption is one option of a request.
type requestOption struct {
	id, kind, name string
}

// requestString reads a JSON string and keeps at most limit bytes of it, cut at a character's
// boundary. It reports whether the string was longer. Any other value is skipped and reads as "".
func (d *acpDecoder) requestString(limit, depth int) (string, bool, error) {
	next, err := d.peek()
	if err != nil {
		return "", false, err
	}
	if next != '"' {
		return "", false, d.value(depth)
	}
	read := make([]byte, 0, min(limit, 256))
	cut := false
	err = d.stringValue(func(p []byte) error {
		if cut {
			return nil
		}
		n := outputPrefix(p, limit-len(read))
		read = append(read, p[:n]...)
		cut = n < len(p)
		return nil
	})
	return strings.ToValidUTF8(string(read), "�"), cut, err
}

// readRequestInput reads the fields of rawInput that describe a request.
func (p *acpPermission) readRequestInput(d *acpDecoder, depth int) error {
	in := &p.input
	return acpReadFields(d, depth, func(key string) (bool, error) {
		var err error
		switch key {
		case "serverName":
			// The pinned Codex adapter names the tool server of an approval that names no call.
			if next, err := d.peek(); err != nil || next != '"' {
				return false, err
			}
			p.serverName, err = d.boundedString(toolNameRead, false)
			p.serverNameLost = p.serverName == ""
		case "command", "cmd", "CommandLine":
			in.command, in.commandCut, in.commandJoined, err = d.requestCommand(depth + 1)
		case "cwd":
			in.cwd, in.cwdCut, err = d.requestString(requestFolderLimit, depth+1)
		case "url":
			in.url, in.urlCut, err = d.requestString(requestURLRead, depth+1)
		case "host":
			in.host, in.hostCut, err = d.requestString(requestHostLimit+1, depth+1)
		case "plan":
			in.plan, in.planCut, err = d.requestString(requestPreviewLimit, depth+1)
		case "description":
			in.description, in.descriptionCut, err = d.requestString(requestPreviewLimit, depth+1)
		case "file_path", "notebook_path", "path", "Path":
			var path string
			var cut bool
			path, cut, err = d.requestString(requestPathRead, depth+1)
			switch {
			case cut || len(in.files) >= requestPathCount:
				in.filesCut = true
			case path != "":
				in.files = append(in.files, path)
			}
		case "additionalPermissions":
			next, peekErr := d.peek()
			if peekErr != nil {
				return true, peekErr
			}
			in.additional = next == '{'
			return false, nil
		default:
			return false, nil
		}
		return true, err
	})
}

// requestCommand reads a command line, or the words of a command. A shell given a script names
// the script. It reports whether the command was cut, and whether it joined several words, whose
// boundaries the joined line no longer shows.
func (d *acpDecoder) requestCommand(depth int) (string, bool, bool, error) {
	next, err := d.peek()
	if err != nil {
		return "", false, false, err
	}
	if next != '[' {
		line, cut, err := d.requestString(requestCommandLimit, depth)
		return line, cut, false, err
	}
	var words []string
	size, cut := 0, false
	err = acpReadArray(d, func() error {
		word, wordCut, err := d.requestString(requestCommandLimit, depth+1)
		if size+len(word)+1 > requestCommandLimit+1 || wordCut {
			cut = true
		}
		if !cut {
			words = append(words, word)
			size += len(word) + 1
		}
		return err
	})
	if len(words) == 3 && (words[1] == "-c" || words[1] == "-lc") {
		switch filepath.Base(words[0]) {
		case "sh", "bash", "zsh":
			return words[2], cut, false, err
		}
	}
	return strings.Join(words, " "), cut, len(words) > 1, err
}

// readRequestLocations reads the paths of the tool call's locations.
func (p *acpPermission) readRequestLocations(d *acpDecoder, depth int) error {
	if next, err := d.peek(); err != nil || next != '[' {
		if err != nil {
			return err
		}
		return d.value(depth)
	}
	return acpReadArray(d, func() error {
		return acpReadFields(d, depth+1, func(key string) (bool, error) {
			if key != "path" {
				return false, nil
			}
			path, cut, err := d.requestString(requestPathRead, depth+2)
			switch {
			case cut || len(p.paths) >= requestPathCount:
				p.pathsCut = true
			case path != "":
				p.paths = append(p.paths, path)
			}
			return true, err
		})
	})
}

// readRequestContent keeps the first text of the tool call's content, which describes the request.
func (p *acpPermission) readRequestContent(d *acpDecoder, depth int) error {
	if next, err := d.peek(); err != nil || next != '[' {
		if err != nil {
			return err
		}
		return d.value(depth)
	}
	return acpReadArray(d, func() error {
		return acpReadFields(d, depth+1, func(key string) (bool, error) {
			if key != "content" || p.text != "" {
				return false, nil
			}
			return true, acpReadFields(d, depth+2, func(key string) (bool, error) {
				if key != "text" {
					return false, nil
				}
				text, cut, err := d.requestString(requestPreviewLimit, depth+3)
				p.text, p.textCut = text, cut
				return true, err
			})
		})
	})
}

// classifyPermission returns the one action of a request, or the unspecified action for a request
// whose shape the runner does not know. call is what the turn's tool updates said about the call
// that the request names: the pinned adapters leave the kind out of a request about a call that
// they reported before.
func classifyPermission(p *acpPermission, call requestCall) linkv1.RequestAction {
	for _, option := range p.options {
		switch option.id {
		case "allow_permissions_turn", "allow_permissions_turn_strict_auto_review", "allow_permissions_session", "reject_permissions":
			return linkv1.RequestAction_REQUEST_ACTION_SANDBOX
		}
	}
	if p.name == "request_permissions" || p.input.additional {
		return linkv1.RequestAction_REQUEST_ACTION_SANDBOX
	}
	if p.mcpApproval || p.server != "" || strings.HasPrefix(p.name, "mcp_") {
		return linkv1.RequestAction_REQUEST_ACTION_TOOL
	}
	kind := p.kind
	if kind == "" {
		kind = call.kind
	}
	if planExit(p) {
		kind = "switch_mode"
	}
	if kind != "switch_mode" && (p.input.url != "" || p.input.host != "") {
		return linkv1.RequestAction_REQUEST_ACTION_FETCH
	}
	switch kind {
	case "read", "search":
		return linkv1.RequestAction_REQUEST_ACTION_READ
	case "edit", "delete", "move":
		return linkv1.RequestAction_REQUEST_ACTION_EDIT
	case "execute":
		return linkv1.RequestAction_REQUEST_ACTION_EXECUTE
	case "fetch":
		return linkv1.RequestAction_REQUEST_ACTION_FETCH
	case "switch_mode":
		return linkv1.RequestAction_REQUEST_ACTION_MODE
	case "":
		if p.input.command != "" {
			return linkv1.RequestAction_REQUEST_ACTION_EXECUTE
		}
		return linkv1.RequestAction_REQUEST_ACTION_UNSPECIFIED
	default:
		return linkv1.RequestAction_REQUEST_ACTION_TOOL
	}
}

// levelRefuses reports whether the level refuses an action, whoever allows it. The permissions design
// of 2026-12-01 decides it in "The level decides which requests reach the owner": at Read only, a
// change of files, a command and a wider sandbox are refused without asking, so an approval of one
// cannot pass the level either, and the server refuses the same answers (requests.refusedByLevel).
// OpenCode at Read only only reads. The choices of a change of the mode have levels of their own.
func (s *acpSession) levelRefuses(action linkv1.RequestAction, level linkv1.PermissionLevel) bool {
	if level != linkv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY {
		return false
	}
	switch action {
	case linkv1.RequestAction_REQUEST_ACTION_EDIT, linkv1.RequestAction_REQUEST_ACTION_EXECUTE,
		linkv1.RequestAction_REQUEST_ACTION_SANDBOX:
		return true
	}
	return s.harness == openCodeHarness && action != linkv1.RequestAction_REQUEST_ACTION_READ
}

// planExit reports whether a request asks to leave Claude Code's plan mode, as its options say.
func planExit(p *acpPermission) bool {
	return slices.ContainsFunc(p.options, func(option requestOption) bool {
		return strings.HasPrefix(option.id, "exit-plan-")
	})
}

// describePermission makes the report of a request and the record that the runner holds. It
// returns nil for a request that the runner refuses by itself: a shape that it does not know, a
// subject that it cannot read, or a request to change the mode without an allowing choice at or
// below the level.
func (s *acpSession) describePermission(p *acpPermission, call requestCall, level linkv1.PermissionLevel) (*linkv1.PermissionAsked, *heldRequest) {
	action := classifyPermission(p, call)
	if action == linkv1.RequestAction_REQUEST_ACTION_UNSPECIFIED ||
		s.harness == antigravityHarness && (action == linkv1.RequestAction_REQUEST_ACTION_TOOL ||
			action == linkv1.RequestAction_REQUEST_ACTION_SANDBOX || action == linkv1.RequestAction_REQUEST_ACTION_FETCH ||
			level == linkv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY &&
				(action == linkv1.RequestAction_REQUEST_ACTION_EXECUTE || action == linkv1.RequestAction_REQUEST_ACTION_EDIT)) {
		return nil, nil
	}
	asked := &linkv1.PermissionAsked{Action: action}
	held := &heldRequest{action: action, allow: p.allow, deny: requestDenyOption(p.options), planExit: planExit(p)}
	var cut bool
	asked.Title, cut = s.requestDisplay(p.title, requestTitleLimit)
	asked.Cut = cut || p.optionsCut

	preview, previewCut := p.text, p.textCut
	switch {
	case action == linkv1.RequestAction_REQUEST_ACTION_MODE && p.input.plan != "":
		preview, previewCut = p.input.plan, p.input.planCut
	case p.input.description != "":
		preview, previewCut = p.input.description, p.input.descriptionCut
	}
	asked.Preview, cut = s.requestDisplay(preview, requestPreviewLimit)
	asked.Cut = asked.Cut || cut || previewCut

	switch action {
	case linkv1.RequestAction_REQUEST_ACTION_EXECUTE:
		if p.input.command == "" {
			return nil, nil
		}
		command, cut, whole := s.requestSubject(p.input.command, requestCommandLimit)
		asked.Subject = &linkv1.PermissionAsked_Command{Command: command}
		// A command that was cut, joined from words or changed by screening is not the whole
		// subject, so no rule is tested against it. A shortened title or preview leaves the
		// command whole.
		asked.SubjectWhole = whole && !p.input.commandCut && !p.input.commandJoined
		asked.Cut = asked.Cut || cut || p.input.commandCut
		// The folder is a key: a folder that holds a secret, or that was cut, is left out.
		if folder := p.input.cwd; folder != "" && !p.input.cwdCut && utf8.ValidString(folder) && s.safeRequestKey(folder) {
			asked.Folder = proto.String(folder)
		}
	case linkv1.RequestAction_REQUEST_ACTION_READ, linkv1.RequestAction_REQUEST_ACTION_EDIT:
		files := s.requestFiles(p, call)
		asked.Subject = &linkv1.PermissionAsked_Files{Files: files}
		asked.SubjectWhole = !files.Unresolved && len(files.Paths) > 0
	case linkv1.RequestAction_REQUEST_ACTION_FETCH:
		// A Fetch whose host cannot be read, such as Claude Code's web search that names only a
		// query, is reported without a subject. The owner is asked, and no rule for a host
		// answers it.
		host, hostWhole := p.input.host, !p.input.hostCut
		if host == "" {
			if parsed, err := url.Parse(p.input.url); err == nil {
				host = parsed.Hostname()
			}
			// An address cut inside its authority names a shorter host than the one fetched.
			hostWhole = !p.input.urlCut || authorityEnds(p.input.url)
		}
		if host != "" && len(host) <= requestHostLimit {
			shown, cut, whole := s.requestSubject(host, requestHostLimit)
			asked.Subject = &linkv1.PermissionAsked_Host{Host: shown}
			asked.SubjectWhole = whole && hostWhole
			asked.Cut = asked.Cut || cut
		}
	case linkv1.RequestAction_REQUEST_ACTION_TOOL:
		tool, cut, whole := s.requestTool(p, call)
		asked.Subject = &linkv1.PermissionAsked_Tool{Tool: tool}
		asked.SubjectWhole = whole
		asked.Cut = asked.Cut || cut
	case linkv1.RequestAction_REQUEST_ACTION_MODE:
		held.mode = true
		allows := false
		for i, option := range p.options {
			if len(asked.Choices) >= requestChoiceLimit {
				asked.Cut = true
				break
			}
			choice := &linkv1.RequestChoice{Id: uint32(i)}
			switch option.kind {
			case "allow_once", "allow_always":
				choice.Level = harnessModeLevel(s.harness, requestOptionMode(s.harness, option.id))
				if choice.Level == linkv1.PermissionLevel_PERMISSION_LEVEL_UNSPECIFIED || choice.Level > level {
					continue
				}
				choice.Allows, allows = true, true
			case "reject_once":
			default:
				continue
			}
			choice.Label, _ = s.requestDisplay(option.name, requestLabelLimit)
			asked.Choices = append(asked.Choices, choice)
			for len(held.choices) < i {
				held.choices = append(held.choices, "")
				held.levels = append(held.levels, linkv1.PermissionLevel_PERMISSION_LEVEL_UNSPECIFIED)
			}
			held.choices = append(held.choices, option.id)
			held.levels = append(held.levels, choice.Level)
		}
		if !allows {
			return nil, nil
		}
	}
	return asked, held
}

// requestDenyOption returns the option of the kind reject_once that lets the turn continue:
// Codex's decline before its cancel, and otherwise the first option of that kind.
func requestDenyOption(options []requestOption) string {
	first := ""
	for _, option := range options {
		if option.kind != "reject_once" {
			continue
		}
		if option.id == "decline" {
			return option.id
		}
		if first == "" {
			first = option.id
		}
	}
	return first
}

// requestFiles resolves the paths of a request against the session's folder. A path that cannot
// be resolved, that holds a secret, or that is too long is left out and marks the list unresolved,
// so that no rule answers the request. A search that names no path searches the session's folder,
// unless its paths were cut.
func (s *acpSession) requestFiles(p *acpPermission, call requestCall) *linkv1.RequestFiles {
	files := &linkv1.RequestFiles{Unresolved: p.pathsCut || p.input.filesCut}
	base, err := filepath.EvalSymlinks(s.dir.Name())
	if err != nil {
		files.Unresolved = true
		return files
	}
	named := append(append([]string{}, p.input.files...), p.paths...)
	if len(named) == 0 && !files.Unresolved && (p.kind == "search" || p.kind == "" && call.kind == "search") {
		named = []string{"."}
	}
	if len(named) == 0 {
		files.Unresolved = true
	}
	seen := make(map[string]bool, len(named))
	for _, path := range named {
		resolved, ok := resolveRequestPath(base, path)
		if !ok || len(resolved) > requestPathLimit || !utf8.ValidString(resolved) || !s.safeRequestKey(resolved) {
			files.Unresolved = true
			continue
		}
		if seen[resolved] {
			continue
		}
		if len(files.Paths) >= requestPathCount {
			files.Unresolved = true
			break
		}
		seen[resolved] = true
		files.Paths = append(files.Paths, resolved)
	}
	return files
}

// resolveRequestPath resolves a path against the base and follows its links, so that a rule
// compares where a change really lands. A file that does not exist yet resolves through the part
// of its path that exists. A link whose target does not exist cannot be resolved.
func resolveRequestPath(base, path string) (string, bool) {
	if path == "" || strings.ContainsRune(path, 0) {
		return "", false
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(base, path)
	}
	current, rest := filepath.Clean(path), ""
	for {
		resolved, err := filepath.EvalSymlinks(current)
		if err == nil {
			return filepath.Join(resolved, rest), true
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return "", false
		}
		if _, err := os.Lstat(current); err == nil {
			// The name exists, so it is a link whose target is missing.
			return "", false
		}
		parent := filepath.Dir(current)
		if parent == current {
			return "", false
		}
		rest = filepath.Join(filepath.Base(current), rest)
		current = parent
	}
}

// requestTool names the tool of a request. Claude Code marks a tool of a tool server with the
// server's name and titles it "server: tool". On Codex a request names the call that it approves,
// whose server and tool the turn's tool update named. A tool of the harness itself is named by its
// title. It reports whether the server or the name was shortened for display, and whether both are
// whole: no decoder cut or lost them, a title that names the tool was read whole, and screening
// left them unchanged.
func (s *acpSession) requestTool(p *acpPermission, call requestCall) (*linkv1.RequestTool, bool, bool) {
	server, name := p.server, ""
	whole := !p.serverLost
	if p.mcpApproval {
		server, name = call.server, call.tool
		whole = !call.serverCut && !call.toolCut
		if server == "" {
			server = p.serverName
			whole = whole && !p.serverNameLost
		}
	}
	if name == "" {
		name = p.title
		whole = whole && p.titleWhole
		if server != "" {
			name = strings.TrimPrefix(name, server+": ")
		}
	}
	tool := &linkv1.RequestTool{}
	var serverCut, nameCut, serverWhole, nameWhole bool
	tool.Server, serverCut, serverWhole = s.requestSubject(server, requestToolLimit)
	tool.Name, nameCut, nameWhole = s.requestSubject(name, requestToolLimit)
	return tool, serverCut || nameCut, whole && (serverWhole || server == "") && nameWhole
}

// authorityEnds reports whether an address that was cut still holds the end of its authority, so
// that its host is whole.
func authorityEnds(address string) bool {
	_, rest, found := strings.Cut(address, "//")
	return found && strings.ContainsAny(rest, "/?#")
}

// requestSubject masks a subject for display like requestDisplay. It reports whether the text was
// shortened, and whether it is whole: neither shortened nor changed by the mask.
func (s *acpSession) requestSubject(text string, limit int) (string, bool, bool) {
	shown, cut := s.requestDisplay(text, limit)
	return shown, cut, !cut && shown == text
}

// requestDisplay masks a text for display and shortens it to the limit. It reports whether the
// text was shortened.
func (s *acpSession) requestDisplay(text string, limit int) (string, bool) {
	if s.filter.Display == nil {
		return "", text != ""
	}
	masked := strings.ToValidUTF8(s.filter.Display(text, limit), "�")
	n := outputPrefix([]byte(masked), limit)
	return masked[:n], n < len(masked) || len(text) > limit
}

// safeRequestKey says whether a path or folder may leave the machine unchanged.
func (s *acpSession) safeRequestKey(value string) bool {
	return s.filter.SafeKey != nil && s.filter.SafeKey(value)
}

// fitRequestAsked keeps a report within its limit. The preview goes first, and then the paths from
// the end. A shortened list of paths is unresolved, so that no rule answers it.
func fitRequestAsked(report *linkv1.RequestAsked) {
	permission := report.GetPermission()
	if permission == nil || proto.Size(report) <= requestAskedLimit {
		return
	}
	permission.Preview, permission.Cut = "", true
	files := permission.GetFiles()
	for files != nil && len(files.Paths) > 0 && proto.Size(report) > requestAskedLimit {
		files.Paths = files.Paths[:len(files.Paths)-1]
		files.Unresolved, permission.SubjectWhole = true, false
	}
}
