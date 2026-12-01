package roles

import (
	"bytes"
	"crypto/sha256"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

var allRoles = []webv1.AgentRole{
	webv1.AgentRole_AGENT_ROLE_PROJECT_LEAD, webv1.AgentRole_AGENT_ROLE_BUILDER,
	webv1.AgentRole_AGENT_ROLE_TEST_WRITER, webv1.AgentRole_AGENT_ROLE_REVIEWER,
}

// The four shipped files compose within the limits, each role has its own text, and the lead's
// text lists LGTM Studio's five tools.
func TestShippedInstructions(t *testing.T) {
	library := New("", nil)
	seen := map[[sha256.Size]byte]bool{}
	for _, role := range allRoles {
		file, _ := fileName(role)
		body, err := shipped.ReadFile("shipped/" + file)
		if err != nil || len(body) == 0 || len(body) > MaxRoleFileBytes {
			t.Fatalf("The shipped file %s is missing or larger than a replacing file may be.", file)
		}
		got, err := library.Compose(role, "Builder 1")
		if err != nil {
			t.Fatalf("The shipped instructions of %s did not compose.", file)
		}
		if got.Role != role || !strings.HasPrefix(got.Text, "LGTM Studio calls you Builder 1.\n\n") ||
			!strings.HasSuffix(got.Text, string(body)) || got.SHA256 != sha256.Sum256([]byte(got.Text)) ||
			!bytes.Equal(got.Hash(), got.SHA256[:]) {
			t.Fatalf("The instructions of %s are not the name line, the shipped file and its hash.", file)
		}
		if seen[got.SHA256] {
			t.Fatalf("The instructions of %s repeat another role's.", file)
		}
		seen[got.SHA256] = true
	}
	lead, _ := library.Compose(webv1.AgentRole_AGENT_ROLE_PROJECT_LEAD, "Project lead")
	for _, tool := range []string{"start_worker", "message_worker", "read_worker", "stop_worker", "list_workers"} {
		if !strings.Contains(lead.Text, "`"+tool+"`") {
			t.Errorf("The lead's instructions do not list the tool %s.", tool)
		}
	}
}

func TestComposeRefusesUnknownRoleAndName(t *testing.T) {
	library := New("", nil)
	if _, err := library.Compose(webv1.AgentRole_AGENT_ROLE_UNSPECIFIED, "Builder 1"); err == nil {
		t.Error("A role without a file composed instructions.")
	}
	for _, name := range []string{"", "Builder\n1", strings.Repeat("a", maxNameBytes+1), "\xff"} {
		if _, err := library.Compose(webv1.AgentRole_AGENT_ROLE_BUILDER, name); err == nil {
			t.Errorf("The name %q composed instructions.", name)
		}
	}
}

// A replacing file replaces the shipped file whole. A missing, unsafe or oversized file falls back
// to the shipped one, and only an unsafe or oversized file logs the one fixed line.
func TestReplacingFile(t *testing.T) {
	shippedBuilder, _ := New("", nil).Compose(webv1.AgentRole_AGENT_ROLE_BUILDER, "Builder 1")
	cases := []struct {
		name    string
		prepare func(t *testing.T, path string)
		replace string
		logs    bool
	}{
		{name: "Missing", prepare: func(*testing.T, string) {}},
		{name: "Regular", replace: "Replacing builder text\n", prepare: writeFile("Replacing builder text\n")},
		{name: "AtTheLimit", replace: strings.Repeat("y", MaxRoleFileBytes), prepare: writeFile(strings.Repeat("y", MaxRoleFileBytes))},
		{name: "Oversized", logs: true, prepare: writeFile(strings.Repeat("x", MaxRoleFileBytes+1))},
		{name: "NotUTF8", logs: true, prepare: writeFile("text \xff\xfe")},
		{name: "NUL", logs: true, prepare: writeFile("text \x00")},
		{name: "Link", logs: true, prepare: func(t *testing.T, path string) {
			target := filepath.Join(t.TempDir(), "builder.md")
			if os.WriteFile(target, []byte("Linked text\n"), 0o600) != nil || os.Symlink(target, path) != nil {
				t.Fatal("Could not put a link in the builder file's place.")
			}
		}},
		{name: "Folder", logs: true, prepare: func(t *testing.T, path string) {
			if os.Mkdir(path, 0o700) != nil {
				t.Fatal("Could not put a folder in the builder file's place.")
			}
		}},
		{name: "Pipe", logs: true, prepare: func(t *testing.T, path string) {
			if syscall.Mkfifo(path, 0o600) != nil {
				t.Fatal("Could not put a named pipe in the builder file's place.")
			}
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			folder := t.TempDir()
			c.prepare(t, filepath.Join(folder, "builder.md"))
			var log bytes.Buffer
			got, err := New(folder, slog.New(slog.NewTextHandler(&log, nil))).Compose(webv1.AgentRole_AGENT_ROLE_BUILDER, "Builder 1")
			if err != nil {
				t.Fatal("The builder's instructions did not compose.")
			}
			want := shippedBuilder.Text
			if c.replace != "" {
				want = "LGTM Studio calls you Builder 1.\n\n" + c.replace
			}
			if got.Text != want {
				t.Fatal("The composed text is not the expected file.")
			}
			lines := strings.Count(log.String(), lineReplacingUnusable)
			if (c.logs && (lines != 1 || strings.Count(log.String(), "\n") != 1)) || (!c.logs && log.Len() != 0) {
				t.Fatalf("The log holds %d fixed lines in %q.", lines, log.String())
			}
			if strings.Contains(log.String(), folder) {
				t.Fatal("The log line names the replacing folder.")
			}
		})
	}
}

// A replacing file is read again at each composition, and it replaces only its own role.
func TestReplacingFileIsReadAtEachStart(t *testing.T) {
	folder := t.TempDir()
	library := New(folder, nil)
	path := filepath.Join(folder, "reviewer.md")
	writeFile("first\n")(t, path)
	first, _ := library.Compose(webv1.AgentRole_AGENT_ROLE_REVIEWER, "Reviewer 1")
	writeFile("second\n")(t, path)
	second, _ := library.Compose(webv1.AgentRole_AGENT_ROLE_REVIEWER, "Reviewer 1")
	if !strings.HasSuffix(first.Text, "first\n") || !strings.HasSuffix(second.Text, "second\n") {
		t.Fatal("A changed replacing file did not reach the next composition.")
	}
	builder, _ := library.Compose(webv1.AgentRole_AGENT_ROLE_BUILDER, "Builder 1")
	shippedBuilder, _ := New("", nil).Compose(webv1.AgentRole_AGENT_ROLE_BUILDER, "Builder 1")
	if builder.Text != shippedBuilder.Text {
		t.Fatal("The reviewer's replacing file changed the builder's instructions.")
	}
}

func writeFile(text string) func(*testing.T, string) {
	return func(t *testing.T, path string) {
		t.Helper()
		if os.WriteFile(path, []byte(text), 0o600) != nil {
			t.Fatal("Could not write the replacing file.")
		}
	}
}
