package requests

import (
	"slices"
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// TestShellWords checks the parser of shell words: quoting joins words, and a command with a shell
// operator, an expansion or a line break is not simple.
func TestShellWords(t *testing.T) {
	t.Parallel()
	simple := map[string][]string{
		"go test ./src/x":           {"go", "test", "./src/x"},
		"  go   test\t-run 'A B'  ": {"go", "test", "-run", "A B"},
		`go "test" ./...`:           {"go", "test", "./..."},
		`echo "a \"b\" \$c"`:        {"echo", `a "b" $c`},
		`echo 'a$b;c|d'`:            {"echo", "a$b;c|d"},
		`grep a\;b file`:            {"grep", "a;b", "file"},
		"echo ''":                   {"echo", ""},
		"":                          nil,
	}
	for command, want := range simple {
		words, ok := shellWords(command)
		if !ok || !slices.Equal(words, want) {
			t.Errorf("shellWords(%q) = %q, %v, want %q, true.", command, words, ok, want)
		}
	}
	for _, command := range []string{
		"go test ./src/y; rm -rf z", "go test && rm x", "go test | tee out", "go test > out", "go test < in",
		"go test $(rm x)", "go test `rm x`", "go test $HOME", `go test "$HOME"`, `go test "a` + "`" + `b"`,
		"go test\nrm x", "go test 'a\nb'", "(go test)", "go test # comment", "go test 'open", `go test "open`,
		`go test \`, "go test &",
	} {
		if words, ok := shellWords(command); ok {
			t.Errorf("shellWords(%q) = %q, true, want a command that is not simple.", command, words)
		}
	}
}

// TestRuleOptionsAndMatching checks the choices of "always" that each action offers, and which
// requests a rule made from them answers.
func TestRuleOptionsAndMatching(t *testing.T) {
	t.Parallel()
	const folder = "/work/project"
	execute := func(command string) subject {
		return subject{action: linkv1.RequestAction_REQUEST_ACTION_EXECUTE, command: &command, folder: folder}
	}
	files := func(action linkv1.RequestAction, unresolved bool, paths ...string) subject {
		return subject{action: action, files: &linkv1.RequestFiles{Paths: paths, Unresolved: unresolved}, folder: folder}
	}
	matchesOf := func(s subject) []string {
		var out []string
		for i, option := range ruleOptions(s) {
			if option.GetId() != uint32(i+1) {
				t.Errorf("Option %d has the number %d.", i, option.GetId())
			}
			r := ruleFromMatch(option.GetMatch(), true)
			out = append(out, r.kind+":"+r.toolServer+":"+r.text)
		}
		return out
	}

	// A command offers itself, and its first two words when it has three words or more.
	if got := matchesOf(execute("go test ./src/x")); !slices.Equal(got, []string{"command::go test ./src/x", "command_prefix::go test"}) {
		t.Errorf("A command of three words offers %q.", got)
	}
	if got := matchesOf(execute("go test")); !slices.Equal(got, []string{"command::go test"}) {
		t.Errorf("A command of two words offers %q.", got)
	}
	if got := matchesOf(execute("go test ./x; rm -rf z")); !slices.Equal(got, []string{"command::go test ./x; rm -rf z"}) {
		t.Errorf("A command that is not simple offers %q.", got)
	}
	// Files offer their folder inside the agent's folder, and the whole folder.
	edit := linkv1.RequestAction_REQUEST_ACTION_EDIT
	if got := matchesOf(files(edit, false, folder+"/src/a/x.go", folder+"/src/b/y.go")); !slices.Equal(got, []string{"folder::src", "folder::"}) {
		t.Errorf("Two files offer %q.", got)
	}
	if got := matchesOf(files(edit, false, folder+"/x.go")); !slices.Equal(got, []string{"folder::"}) {
		t.Errorf("A file at the top of the folder offers %q.", got)
	}
	for _, s := range []subject{
		files(edit, false, folder+"/x.go", "/elsewhere/y.go"),
		files(edit, true, folder+"/x.go"),
		files(edit, false, "/work/project-other/x.go"),
		{action: edit, files: &linkv1.RequestFiles{Paths: []string{folder + "/x.go"}}},
		{action: linkv1.RequestAction_REQUEST_ACTION_MODE},
		{action: linkv1.RequestAction_REQUEST_ACTION_SANDBOX},
		{action: linkv1.RequestAction_REQUEST_ACTION_EXECUTE},
	} {
		if got := ruleOptions(s); len(got) != 0 {
			t.Errorf("A request that no rule may answer offers %d options.", len(got))
		}
	}
	host := "example.org"
	if got := matchesOf(subject{action: linkv1.RequestAction_REQUEST_ACTION_FETCH, host: &host}); !slices.Equal(got, []string{"host::example.org"}) {
		t.Errorf("A fetch offers %q.", got)
	}
	tool := subject{action: linkv1.RequestAction_REQUEST_ACTION_TOOL, tool: &linkv1.RequestTool{Server: "docs", Name: "search"}}
	if got := matchesOf(tool); !slices.Equal(got, []string{"tool:docs:search"}) {
		t.Errorf("A tool offers %q.", got)
	}

	// The prefix rule matches only simple commands. The exact rule matches only the same text.
	prefix := rule{allow: true, action: linkv1.RequestAction_REQUEST_ACTION_EXECUTE, kind: matchCommandPrefix, text: "go test"}
	exact := rule{allow: true, action: linkv1.RequestAction_REQUEST_ACTION_EXECUTE, kind: matchCommand, text: "go test ./src/x"}
	for command, want := range map[string]bool{
		"go test ./src/y": true, "go test": true, `go "test" -run X`: true,
		"go test ./src/y; rm -rf z": false, "go vet ./src/y": false, "go test $(rm x)": false, "'go test' x": false,
	} {
		if got := prefix.matches(execute(command)); got != want {
			t.Errorf("The prefix rule matches %q: %v, want %v.", command, got, want)
		}
	}
	if !exact.matches(execute("go test ./src/x")) || exact.matches(execute("go test ./src/x ")) {
		t.Error("The exact rule does not compare the text exactly.")
	}
	// A folder rule is relative to the requesting agent's folder, and never matches a path that
	// leaves it or that the runner could not resolve.
	src := rule{allow: true, action: edit, kind: matchFolder, text: "src"}
	whole := rule{allow: true, action: edit, kind: matchFolder, text: ""}
	other := subject{action: edit, files: &linkv1.RequestFiles{Paths: []string{"/tree/worker/src/z.go"}}, folder: "/tree/worker"}
	cases := []struct {
		r    rule
		s    subject
		want bool
	}{
		{src, files(edit, false, folder+"/src/a/x.go"), true},
		{src, other, true},
		{src, files(edit, false, folder+"/srcx/a.go"), false},
		{src, files(edit, false, folder+"/src/a.go", folder+"/doc/b.md"), false},
		{whole, files(edit, false, folder+"/doc/b.md"), true},
		{whole, files(edit, false, "/etc/passwd"), false},
		{whole, files(edit, true, folder+"/doc/b.md"), false},
		{whole, files(linkv1.RequestAction_REQUEST_ACTION_READ, false, folder+"/doc/b.md"), false},
		{rule{allow: true, action: edit, kind: matchFolder, text: "../other"}, files(edit, false, "/work/other/x"), false},
	}
	for i, c := range cases {
		if got := c.r.matches(c.s); got != c.want {
			t.Errorf("Folder case %d matches %v, want %v.", i, got, c.want)
		}
	}

	// A denying rule wins over an allowing rule, whatever their order.
	deny := rule{id: "deny", allow: false, action: linkv1.RequestAction_REQUEST_ACTION_EXECUTE, kind: matchCommand, text: "go test ./src/y"}
	if got, ok := decide([]rule{prefix, deny}, execute("go test ./src/y")); !ok || got.id != "deny" {
		t.Errorf("The rules decided %q, want the denying rule.", got.id)
	}
	if _, ok := decide([]rule{prefix, deny}, execute("go test ./src/y; rm -rf z")); ok {
		t.Error("A rule answered a command with a shell operator.")
	}
	// A rule never answers a Mode or Sandbox request.
	for _, action := range []linkv1.RequestAction{linkv1.RequestAction_REQUEST_ACTION_MODE, linkv1.RequestAction_REQUEST_ACTION_SANDBOX} {
		if (rule{allow: true, action: action, kind: matchCommand, text: "x"}).matches(subject{action: action, command: new(string)}) {
			t.Errorf("A rule answered a request of the action %v.", action)
		}
	}
}

// TestLevelGate checks which requests the effective level refuses without asking.
func TestLevelGate(t *testing.T) {
	t.Parallel()
	readOnly := webv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY
	ask := webv1.PermissionLevel_PERMISSION_LEVEL_ASK_BEFORE_EVERY_CHANGE
	full := webv1.PermissionLevel_PERMISSION_LEVEL_FULL_ACCESS
	permission := func(action linkv1.RequestAction, choices ...*linkv1.RequestChoice) *linkv1.PermissionAsked {
		return &linkv1.PermissionAsked{Action: action, Choices: choices}
	}
	choice := func(level linkv1.PermissionLevel) *linkv1.RequestChoice {
		return &linkv1.RequestChoice{Id: uint32(level), Allows: true, Level: level}
	}
	reject := &linkv1.RequestChoice{Id: 9, Label: "Keep planning"}
	cases := []struct {
		p     *linkv1.PermissionAsked
		level webv1.PermissionLevel
		want  bool
	}{
		{permission(linkv1.RequestAction_REQUEST_ACTION_EXECUTE), readOnly, true},
		{permission(linkv1.RequestAction_REQUEST_ACTION_EDIT), readOnly, true},
		{permission(linkv1.RequestAction_REQUEST_ACTION_SANDBOX), readOnly, true},
		{permission(linkv1.RequestAction_REQUEST_ACTION_READ), readOnly, false},
		{permission(linkv1.RequestAction_REQUEST_ACTION_FETCH), readOnly, false},
		{permission(linkv1.RequestAction_REQUEST_ACTION_TOOL), readOnly, false},
		{permission(linkv1.RequestAction_REQUEST_ACTION_EXECUTE), ask, false},
		{permission(linkv1.RequestAction_REQUEST_ACTION_SANDBOX), ask, false},
		{permission(linkv1.RequestAction_REQUEST_ACTION_MODE, choice(linkv1.PermissionLevel_PERMISSION_LEVEL_EDIT_WITHOUT_ASKING), reject), readOnly, true},
		{permission(linkv1.RequestAction_REQUEST_ACTION_MODE, choice(linkv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY), reject), readOnly, false},
		{permission(linkv1.RequestAction_REQUEST_ACTION_MODE, choice(linkv1.PermissionLevel_PERMISSION_LEVEL_FULL_ACCESS), reject), ask, true},
		{permission(linkv1.RequestAction_REQUEST_ACTION_MODE, choice(linkv1.PermissionLevel_PERMISSION_LEVEL_FULL_ACCESS), choice(linkv1.PermissionLevel_PERMISSION_LEVEL_ASK_BEFORE_EVERY_CHANGE), reject), ask, false},
		{permission(linkv1.RequestAction_REQUEST_ACTION_MODE, choice(linkv1.PermissionLevel_PERMISSION_LEVEL_FULL_ACCESS)), full, false},
	}
	for i, c := range cases {
		if got := refusedByLevel(c.p, c.level); got != c.want {
			t.Errorf("Case %d: the level %v refuses %v: %v, want %v.", i, c.level, c.p.GetAction(), got, c.want)
		}
	}
}

// TestCutCommandHasNoRule reads a command that the runner cut at its limit. The kept text is a
// simple command, while the whole command chains another one after the cut. No rule answers it,
// it offers no rule, and an uncut command of the same text still does both.
func TestCutCommandHasNoRule(t *testing.T) {
	t.Parallel()
	const folder = "/work/project"
	kept := "go test " + strings.Repeat("./x ", 2100)
	kept = kept[:8192]
	asked := func(cut bool) subject {
		return permissionSubject(&linkv1.PermissionAsked{
			Action: linkv1.RequestAction_REQUEST_ACTION_EXECUTE, Subject: &linkv1.PermissionAsked_Command{Command: kept}, Cut: cut, SubjectWhole: !cut,
		}, folder)
	}
	prefix := rule{allow: true, action: linkv1.RequestAction_REQUEST_ACTION_EXECUTE, kind: matchCommandPrefix, text: "go test"}
	exact := rule{allow: true, action: linkv1.RequestAction_REQUEST_ACTION_EXECUTE, kind: matchCommand, text: kept}

	whole := asked(false)
	if !prefix.matches(whole) || !exact.matches(whole) || len(ruleOptions(whole)) != 2 {
		t.Fatal("A whole command of the same text is not answered by its rules or offers no rule.")
	}
	cut := asked(true)
	if prefix.matches(cut) {
		t.Error("A prefix rule answers a cut command.")
	}
	if exact.matches(cut) {
		t.Error("An exact rule answers a cut command.")
	}
	if options := ruleOptions(cut); len(options) != 0 {
		t.Errorf("A cut command offers %d rules, want none.", len(options))
	}
}
