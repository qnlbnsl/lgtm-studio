package requests

import (
	"path"
	"strings"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// The kinds of a rule's match, as the table permission_rules stores them.
const (
	matchCommand       = "command"
	matchCommandPrefix = "command_prefix"
	matchFolder        = "folder"
	matchHost          = "host"
	matchTool          = "tool"
)

// rule is one standing rule of a project.
type rule struct {
	id         string
	allow      bool
	action     linkv1.RequestAction
	kind       string
	text       string
	toolServer string
}

// subject is what a permission request acts on, with the folder of the agent that asked.
type subject struct {
	action  linkv1.RequestAction
	command *string
	files   *linkv1.RequestFiles
	host    *string
	tool    *linkv1.RequestTool
	// folder is the agent's folder, which a folder rule is relative to. Empty when unknown.
	folder string
}

// permissionSubject returns what the request acts on. A subject that the report does not mark
// whole (subject_whole) is left out, because it may not be what the agent acts on: no rule answers
// it and it offers no rule. An unset mark reads as not whole, so the safe side is the default. A
// shortened title or preview leaves the subject whole. Review round 2 of issue 1904.
func permissionSubject(permission *linkv1.PermissionAsked, folder string) subject {
	s := subject{action: permission.GetAction(), folder: folder}
	if !permission.GetSubjectWhole() {
		return s
	}
	switch body := permission.GetSubject().(type) {
	case *linkv1.PermissionAsked_Command:
		s.command = &body.Command
	case *linkv1.PermissionAsked_Files:
		s.files = body.Files
	case *linkv1.PermissionAsked_Host:
		s.host = &body.Host
	case *linkv1.PermissionAsked_Tool:
		s.tool = body.Tool
	}
	return s
}

// wholeSubject reports whether every rule of the request's action can be tested against the
// subject: a whole command, a list of files that all resolved, a host, or a tool's name.
func wholeSubject(s subject) bool {
	switch s.action {
	case linkv1.RequestAction_REQUEST_ACTION_EXECUTE:
		return s.command != nil
	case linkv1.RequestAction_REQUEST_ACTION_READ, linkv1.RequestAction_REQUEST_ACTION_EDIT:
		return s.files != nil && !s.files.GetUnresolved() && len(s.files.GetPaths()) > 0
	case linkv1.RequestAction_REQUEST_ACTION_FETCH:
		return s.host != nil && *s.host != ""
	case linkv1.RequestAction_REQUEST_ACTION_TOOL:
		return s.tool != nil && s.tool.GetName() != ""
	default:
		return false
	}
}

// ruleAction reports whether a rule may answer requests of the action. A rule never answers a
// request to change the mode or to widen the sandbox.
func ruleAction(action linkv1.RequestAction) bool {
	switch action {
	case linkv1.RequestAction_REQUEST_ACTION_READ, linkv1.RequestAction_REQUEST_ACTION_EDIT,
		linkv1.RequestAction_REQUEST_ACTION_EXECUTE, linkv1.RequestAction_REQUEST_ACTION_FETCH,
		linkv1.RequestAction_REQUEST_ACTION_TOOL:
		return true
	default:
		return false
	}
}

// ruleOptions returns the choices of "always for this project" that a request offers, numbered
// from 1. The first choice is the narrower one. A request without a subject, a Mode or Sandbox
// request, and a request of files that leave the agent's folder or could not be resolved offer
// none.
func ruleOptions(s subject) []*webv1.RuleOption {
	if !ruleAction(s.action) {
		return nil
	}
	action := webv1.RequestAction(s.action)
	var matches []*webv1.RuleMatch
	switch {
	case s.command != nil && s.action == linkv1.RequestAction_REQUEST_ACTION_EXECUTE:
		matches = append(matches, &webv1.RuleMatch{Action: action, Match: &webv1.RuleMatch_Command{Command: *s.command}})
		if prefix, ok := commandPrefix(*s.command, 3); ok {
			matches = append(matches, &webv1.RuleMatch{Action: action, Match: &webv1.RuleMatch_CommandPrefix{CommandPrefix: prefix}})
		}
	case s.files != nil && (s.action == linkv1.RequestAction_REQUEST_ACTION_READ || s.action == linkv1.RequestAction_REQUEST_ACTION_EDIT):
		folder, ok := filesFolder(s.folder, s.files)
		if !ok {
			return nil
		}
		if folder != "" {
			matches = append(matches, &webv1.RuleMatch{Action: action, Match: &webv1.RuleMatch_Folder{Folder: folder}})
		}
		matches = append(matches, &webv1.RuleMatch{Action: action, Match: &webv1.RuleMatch_Folder{Folder: ""}})
	case s.host != nil && s.action == linkv1.RequestAction_REQUEST_ACTION_FETCH && *s.host != "":
		matches = append(matches, &webv1.RuleMatch{Action: action, Match: &webv1.RuleMatch_Host{Host: *s.host}})
	case s.tool != nil && s.action == linkv1.RequestAction_REQUEST_ACTION_TOOL && s.tool.GetName() != "":
		matches = append(matches, &webv1.RuleMatch{Action: action, Match: &webv1.RuleMatch_Tool{
			Tool: &webv1.RequestTool{Server: s.tool.GetServer(), Name: s.tool.GetName()},
		}})
	}
	options := make([]*webv1.RuleOption, 0, len(matches))
	for i, match := range matches {
		options = append(options, &webv1.RuleOption{Id: uint32(i + 1), Match: match})
	}
	return options
}

// ruleFromMatch turns a rule option's match into the stored form of a rule.
func ruleFromMatch(match *webv1.RuleMatch, allow bool) rule {
	r := rule{allow: allow, action: linkv1.RequestAction(match.GetAction())}
	switch m := match.GetMatch().(type) {
	case *webv1.RuleMatch_Command:
		r.kind, r.text = matchCommand, m.Command
	case *webv1.RuleMatch_CommandPrefix:
		r.kind, r.text = matchCommandPrefix, m.CommandPrefix
	case *webv1.RuleMatch_Folder:
		r.kind, r.text = matchFolder, m.Folder
	case *webv1.RuleMatch_Host:
		r.kind, r.text = matchHost, m.Host
	case *webv1.RuleMatch_Tool:
		r.kind, r.text, r.toolServer = matchTool, m.Tool.GetName(), m.Tool.GetServer()
	}
	return r
}

// publicMatch returns the rule's match as the website reads it.
func (r rule) publicMatch() *webv1.RuleMatch {
	match := &webv1.RuleMatch{Action: webv1.RequestAction(r.action)}
	switch r.kind {
	case matchCommand:
		match.Match = &webv1.RuleMatch_Command{Command: r.text}
	case matchCommandPrefix:
		match.Match = &webv1.RuleMatch_CommandPrefix{CommandPrefix: r.text}
	case matchFolder:
		match.Match = &webv1.RuleMatch_Folder{Folder: r.text}
	case matchHost:
		match.Match = &webv1.RuleMatch_Host{Host: r.text}
	case matchTool:
		match.Match = &webv1.RuleMatch_Tool{Tool: &webv1.RequestTool{Server: r.toolServer, Name: r.text}}
	}
	return match
}

// matches reports whether the rule answers a request of the subject.
//   - A command rule compares the text exactly.
//   - A prefix rule matches only a simple command whose first two words are the rule's.
//   - A folder rule matches when every file resolves inside that folder of the requesting agent.
//     Files that leave the agent's folder, or that the runner could not resolve, never match.
//   - A host rule and a tool rule compare the host and the tool.
func (r rule) matches(s subject) bool {
	if !ruleAction(s.action) || r.action != s.action {
		return false
	}
	switch r.kind {
	case matchCommand:
		return s.command != nil && *s.command == r.text
	case matchCommandPrefix:
		if s.command == nil {
			return false
		}
		prefix, ok := commandPrefix(*s.command, 2)
		return ok && prefix == r.text
	case matchFolder:
		if s.files == nil || s.files.GetUnresolved() || len(s.files.GetPaths()) == 0 || !validFolder(s.folder) {
			return false
		}
		root := s.folder
		if r.text != "" {
			root = path.Join(s.folder, r.text)
		}
		for _, p := range s.files.GetPaths() {
			if !inside(root, p) || !inside(s.folder, p) {
				return false
			}
		}
		return true
	case matchHost:
		return s.host != nil && strings.EqualFold(*s.host, r.text)
	case matchTool:
		return s.tool != nil && s.tool.GetServer() == r.toolServer && s.tool.GetName() == r.text
	default:
		return false
	}
}

// decide returns the rule that answers a request of the subject: a denying rule before an
// allowing one, and an older rule before a newer one. The rules are in the order they were made.
func decide(rules []rule, s subject) (rule, bool) {
	var allowing *rule
	for i := range rules {
		if !rules[i].matches(s) {
			continue
		}
		if !rules[i].allow {
			return rules[i], true
		}
		if allowing == nil {
			allowing = &rules[i]
		}
	}
	if allowing != nil {
		return *allowing, true
	}
	return rule{}, false
}

// filesFolder returns the folder of the files relative to the agent's folder: the deepest folder
// that holds every file. It returns false when a file leaves the agent's folder, a path could not
// be resolved, or the agent's folder is not known.
func filesFolder(folder string, files *linkv1.RequestFiles) (string, bool) {
	if files.GetUnresolved() || len(files.GetPaths()) == 0 || !validFolder(folder) {
		return "", false
	}
	common := ""
	for i, p := range files.GetPaths() {
		if !inside(folder, p) {
			return "", false
		}
		dir := path.Clean(p)
		if dir != folder {
			dir = path.Dir(dir)
		}
		if i == 0 {
			common = dir
			continue
		}
		for !inside(common, dir) {
			common = path.Dir(common)
		}
	}
	if common == folder {
		return "", true
	}
	return strings.TrimPrefix(common, strings.TrimSuffix(folder, "/")+"/"), true
}

// validFolder reports whether a folder is an absolute, clean path.
func validFolder(folder string) bool {
	return folder != "" && path.IsAbs(folder) && path.Clean(folder) == folder
}

// inside reports whether the path is the folder or lies within it. Both are absolute, and a path
// that is not clean is never inside.
func inside(folder, p string) bool {
	if !path.IsAbs(p) || path.Clean(p) != p {
		return false
	}
	if p == folder || folder == "/" {
		return true
	}
	return strings.HasPrefix(p, folder+"/")
}

// refusedByLevel reports whether the agent's effective level refuses a permission request without
// asking. At Read only, a change of files, a command and a wider sandbox are refused. At every
// level, a change of mode is refused when none of its allowing choices is at or below the level.
func refusedByLevel(permission *linkv1.PermissionAsked, level webv1.PermissionLevel) bool {
	readOnly := level <= webv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY
	switch permission.GetAction() {
	case linkv1.RequestAction_REQUEST_ACTION_EDIT, linkv1.RequestAction_REQUEST_ACTION_EXECUTE,
		linkv1.RequestAction_REQUEST_ACTION_SANDBOX:
		return readOnly
	case linkv1.RequestAction_REQUEST_ACTION_MODE:
		for _, choice := range permission.GetChoices() {
			if choice.GetAllows() && choiceWithin(choice, level) {
				return false
			}
		}
		return true
	default:
		return false
	}
}

// choiceWithin reports whether an allowing choice sets a mode at or below the level.
func choiceWithin(choice *linkv1.RequestChoice, level webv1.PermissionLevel) bool {
	chosen := webv1.PermissionLevel(choice.GetLevel())
	return chosen != webv1.PermissionLevel_PERMISSION_LEVEL_UNSPECIFIED && chosen <= level
}
