package agents

import (
	"bytes"
	"crypto/sha256"
	"os"
	"path/filepath"
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// Tests of the repository file (stage 2, part 10, rules 30 to 34a).

func plantRepository(t *testing.T, files map[string]string) *os.File {
	t.Helper()
	root := t.TempDir()
	for path, text := range files {
		full := filepath.Join(root, path)
		_ = os.MkdirAll(filepath.Dir(full), 0o700)
		if os.WriteFile(full, []byte(text), 0o600) != nil {
			t.Fatal("plant a file of the repository")
		}
	}
	dir, err := os.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = dir.Close() })
	return dir
}

func sum(text string) []byte {
	s := sha256.Sum256([]byte(text))
	return s[:]
}

func TestRepositoryFileAutomaticImport(t *testing.T) {
	t.Parallel()
	agents := "# Rules\nRun the tests.\n"
	repo := map[string]string{"CLAUDE.md": "@AGENTS.md\n", "AGENTS.md": agents}
	dir := plantRepository(t, repo)

	t.Run("no approval or upload is needed", func(t *testing.T) {
		// Serial. The cases change files in the same directory.
		report, given := readRepositoryFile(dir, claudeHarness, nil)
		if report.GetName() != "AGENTS.md" || !report.GetGiven() || given != agents || report.Text != nil ||
			!bytes.Equal(report.GetSha256(), sum(agents)) || report.GetSize() != uint64(len(agents)) {
			t.Fatalf("the report is %v and the agent got %q", report, given)
		}
	})

	for _, invalid := range []string{strings.Repeat("x", repositoryFileLimit+1), "\xff"} {
		d := plantRepository(t, map[string]string{"AGENTS.md": invalid})
		if report, given := readRepositoryFile(d, claudeHarness, nil); report == nil || report.GetGiven() || report.Text != nil || given != "" {
			t.Fatal("Invalid instructions must not be used or uploaded")
		}
	}

	t.Run("an approved file reaches the agent", func(t *testing.T) {
		// Serial. The cases change files in the same directory.
		text := strings.TrimSuffix(agents, "\n") + "\n"
		report, given := readRepositoryFile(dir, claudeHarness, [][]byte{sum("other"), sum(text)})
		if !report.GetGiven() || given != text || report.Text != nil {
			t.Fatalf("the approved file gave %q, report %v", given, report)
		}
	})

	t.Run("Codex reads AGENTS.md first", func(t *testing.T) {
		// Serial. The cases change files in the same directory.
		report, given := readRepositoryFile(dir, codexHarness, nil)
		if report.GetName() != "AGENTS.md" || !report.GetGiven() || given != agents || report.Text != nil {
			t.Fatalf("Codex read %q: %q", report.GetName(), report.GetText())
		}
		only := plantRepository(t, map[string]string{"CLAUDE.md": "Only Claude.\n"})
		if report, _ := readRepositoryFile(only, codexHarness, nil); report.GetName() != "CLAUDE.md" {
			t.Fatalf("Codex without AGENTS.md read %q", report.GetName())
		}
	})

	t.Run("an import is replaced once and only inside the folder", func(t *testing.T) {
		t.Parallel()
		outside := filepath.Join(t.TempDir(), "secret.md")
		_ = os.WriteFile(outside, []byte("outside"), 0o600)
		d := plantRepository(t, map[string]string{
			"CLAUDE.md": "@docs/a.md\n@../x.md\n@" + outside + "\n @docs/a.md\n@link.md\n",
			"docs/a.md": "A\n@docs/b.md\n",
			"docs/b.md": "B\n",
		})
		_ = os.Symlink(outside, filepath.Join(d.Name(), "link.md"))
		report, _ := readRepositoryFile(d, claudeHarness, nil)
		want := "A\n@docs/b.md\n@../x.md\n@" + outside + "\n @docs/a.md\n@link.md\n"
		if report.GetText() != want {
			t.Fatalf("the text is %q, want %q", report.GetText(), want)
		}
	})

	t.Run("a file too large or not UTF-8 is not given", func(t *testing.T) {
		t.Parallel()
		large := strings.Repeat("x", repositoryFileLimit+1)
		for name, files := range map[string]map[string]string{
			"too large":           {"CLAUDE.md": large},
			"too large by import": {"AGENTS.md": "@rules.md\n", "rules.md": large},
			"not UTF-8":           {"CLAUDE.md": "\xff\xfe"},
		} {
			report, given := readRepositoryFile(plantRepository(t, files), claudeHarness, [][]byte{sum(files["CLAUDE.md"])})
			if report == nil || report.GetGiven() || given != "" || report.Text != nil || len(report.GetSha256()) != sha256.Size {
				t.Errorf("%s: the report is %v and the agent got %d bytes", name, report, len(given))
			}
		}
	})

	t.Run("a repository without a file names none", func(t *testing.T) {
		t.Parallel()
		if report, given := readRepositoryFile(plantRepository(t, map[string]string{"README.md": "x"}), claudeHarness, nil); report != nil || given != "" {
			t.Fatalf("a repository without a file named %v", report)
		}
	})

	if got := withRepositoryFile("role", "rules"); got != "role\n\nrules" {
		t.Errorf("the system prompt is %q, want the file after a blank line", got)
	}
	if got := withRepositoryFile("", "rules"); got != "rules" {
		t.Errorf("a start without instructions has the prompt %q", got)
	}
}

// TestStartReportsItsRepositoryFile checks rules 33 and 34 through a whole start: the file is read
// from the start's folder after it is ready, its approved text follows the instructions in the
// session's system prompt, and AgentStarted names it.
func TestStartReportsItsRepositoryFile(t *testing.T) {
	t.Parallel()
	build := buildACPFixture(t)
	f := newRunnerFixture(t, build, 2)
	dir := f.repo(t, "lead")
	text := "Run the tests.\n"
	if os.WriteFile(filepath.Join(dir, "AGENTS.md"), []byte(text), 0o600) != nil ||
		os.WriteFile(filepath.Join(dir, "CLAUDE.md"), []byte("@AGENTS.md\n"), 0o600) != nil {
		t.Fatal("plant the repository file")
	}
	f.script(t, runnerStart, acpAutoScript().turn(runnerGoal).reply(acpFields{"stopReason": "end_turn"}).wait("stay"), false)
	command := runnerStartCommand(runnerAgent, runnerStart, dir, nil)
	f.admit(t, command, nil).require(t, runnerDone)
	started := f.waitReport(t, func(event *linkv1.Event) bool { return event.GetAgentStarted() != nil }).GetAgentStarted()
	file := started.GetRepositoryFile()
	if file == nil || file.GetName() != "AGENTS.md" || !file.GetGiven() || file.GetSize() != uint64(len(text)) || file.Text != nil {
		t.Fatalf("AgentStarted names the repository file %v", file)
	}
	f.runner.mu.Lock()
	l := f.runner.leads[runnerStart]
	instructions := ""
	if l != nil && l.session != nil {
		instructions = l.session.setup.Instructions
	}
	f.runner.mu.Unlock()
	if instructions != text {
		t.Errorf("the session's system prompt is %q, want the approved file", instructions)
	}
}

// Issues 2124 and 2125: every harness uses the same expanded, approved content.
func TestRepositoryFileSharedSelection(t *testing.T) {
	t.Parallel()
	for _, harness := range []string{claudeHarness, codexHarness, antigravityHarness, cursorHarness} {
		t.Run(harness, func(t *testing.T) {
			t.Parallel()
			for name, files := range map[string]map[string]string{
				"different files":   {"AGENTS.md": "Shared rules.\n", "CLAUDE.md": "Other rules.\n"},
				"fallback":          {"CLAUDE.md": "Shared rules.\n"},
				"one level":         {"AGENTS.md": "@rules.md\n", "rules.md": "Shared rules.\n@nested.md\n", "nested.md": "Do not expand.\n"},
				"no symbolic links": {"CLAUDE.md": "@AGENTS.md\n", "AGENTS.md": "Shared rules.\n"},
			} {
				t.Run(name, func(t *testing.T) {
					t.Parallel()
					dir := plantRepository(t, files)
					wantName := "AGENTS.md"
					if _, ok := files[wantName]; !ok {
						wantName = "CLAUDE.md"
					}
					want := "Shared rules.\n"
					if name == "one level" {
						want += "@nested.md\n"
					}
					report, given := readRepositoryFile(dir, harness, nil)
					if wantName == "AGENTS.md" {
						if report.GetName() != wantName || report.Text != nil || !report.GetGiven() || given != want {
							t.Fatalf("automatic selection: %v, given %q", report, given)
						}
					} else if report.GetName() != wantName || report.GetText() != want || report.GetGiven() || given != "" {
						t.Fatalf("unapproved selection: %v, given %q", report, given)
					}
					report, given = readRepositoryFile(dir, harness, [][]byte{sum(want)})
					if !report.GetGiven() || given != want {
						t.Fatalf("approved selection: %v, given %q", report, given)
					}
					if name == "one level" {
						if err := os.WriteFile(filepath.Join(dir.Name(), "rules.md"), []byte("Changed.\n"), 0o600); err != nil {
							t.Fatal(err)
						}
						report, given = readRepositoryFile(dir, harness, [][]byte{sum(want)})
						if !report.GetGiven() || given != "Changed.\n" || report.Text != nil {
							t.Fatalf("changed import was not applied: %v", report)
						}
					}
				})
			}
			if report, given := readRepositoryFile(plantRepository(t, nil), harness, nil); report != nil || given != "" {
				t.Fatal("missing files must not request approval")
			}
		})
	}
}

func TestRepositoryFileClaudeLink(t *testing.T) {
	t.Parallel()
	for _, target := range []string{"inside", "outside", "directory"} {
		t.Run(target, func(t *testing.T) {
			t.Parallel()
			dir := plantRepository(t, map[string]string{"rules.md": "Shared rules.\n"})
			path := "rules.md"
			if target == "outside" {
				path = filepath.Join(t.TempDir(), "rules.md")
				if err := os.WriteFile(path, []byte("Outside.\n"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if target == "directory" {
				path = "."
			}
			if err := os.Symlink(path, filepath.Join(dir.Name(), "CLAUDE.md")); err != nil {
				t.Skipf("symbolic links unavailable: %v", err)
			}
			for _, harness := range []string{claudeHarness, codexHarness, antigravityHarness, cursorHarness} {
				report, given := readRepositoryFile(dir, harness, [][]byte{sum("Shared rules.\n")})
				if target == "inside" {
					if report.GetName() != "CLAUDE.md" || !report.GetGiven() || given != "Shared rules.\n" {
						t.Fatalf("in-folder link: %v, given %q", report, given)
					}
				} else if report != nil || given != "" {
					t.Fatalf("invalid link was selected: %v", report)
				}
			}
		})
	}
}

func TestRepositorySetupEvidence(t *testing.T) {
	t.Parallel()
	dir := plantRepository(t, map[string]string{
		".lgtm/tests.json": "private contents", ".lgtm/build-loop.json": "private contents",
		".lgtm/studio.json": "private contents",
	})
	request := &linkv1.StartAgent{ToolSet: linkv1.AgentToolSet_AGENT_TOOL_SET_REPOSITORY}
	text := repositorySetupEvidence(dir, request)
	for _, path := range []string{".lgtm/tests.json", ".lgtm/build-loop.json", ".lgtm/studio.json"} {
		if !strings.Contains(text, path) {
			t.Fatalf("Missing %s in %q", path, text)
		}
	}
	if strings.Contains(text, "private contents") {
		t.Fatal("The scan copied file contents.")
	}
	if got := repositorySetupEvidence(plantRepository(t, nil), request); got != "" {
		t.Fatal(got)
	}
	request.ChatId = "side-chat"
	if repositorySetupEvidence(dir, request) != "" {
		t.Fatal("Repository chat received setup instructions.")
	}
	request.ChatId = ""
	session := "resumed"
	request.ResumeSessionId = &session
	if repositorySetupEvidence(dir, request) != "" {
		t.Fatal("Resume repeated the setup scan.")
	}
	request.ResumeSessionId = nil
	request.ToolSet = linkv1.AgentToolSet_AGENT_TOOL_SET_LEAD
	if repositorySetupEvidence(dir, request) != "" {
		t.Fatal("A project received repository setup evidence.")
	}
}
