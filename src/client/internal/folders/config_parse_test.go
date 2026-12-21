package folders

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Issue 1679: the client reads a checkout's configuration without handing it to a Git process,
// so a credential in an origin address stays inside the client.
func TestFolderConfigReadWithoutGit(t *testing.T) {
	t.Parallel()
	f := newCheckoutFixture(t)
	root := f.repo(t, "checkout", "main")
	f.gitCommand(t, root, "remote", "add", "origin", "https://user:secret@example.com/team/repo.git")
	gitDir := filepath.Join(root, ".git")
	view := &checkoutView{
		ctx:     t.Context(),
		paths:   checkoutPaths{root: root, gitDir: gitDir, commonDir: gitDir},
		git:     filepath.Join(t.TempDir(), "no-git-here"),
		sources: make(map[string]folderSource),
	}
	view.snapshot.gitDir = t.TempDir()
	config := make(folderConfig)
	if err := view.readConfig(relativeGitPath(gitDir, "config"), config); err != nil {
		t.Fatal("reading the configuration needed a Git process")
	}
	if got := config.get("remote.origin.url"); got != "https://user:secret@example.com/team/repo.git" {
		t.Fatalf("the origin read without Git is %q", got)
	}
	if bare, err := config.boolean("core.bare"); err != nil || bare {
		t.Fatal("the configuration read without Git lost core.bare")
	}
}

// The client's parser reads every file of this list as the installed Git reads it, and refuses
// every file that Git refuses.
func TestFolderConfigParserMatchesGit(t *testing.T) {
	t.Parallel()
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip("Git is not installed")
	}
	for _, text := range []string{
		"",
		"[core]\n\tbare = false\n\trepositoryformatversion = 0\n",
		"[remote \"origin\"]\n\turl = https://user:pass@example.com/r.git\n\tfetch = +refs/heads/*:refs/remotes/origin/*\n",
		"[Remote \"Or\\\"ig\\\\in\\x\"]\n URL=x",
		"[core] bare=true\n",
		"[core]bare=true",
		"[core.Sub]\nkey=v\n",
		"[Core]\nBare = True\n",
		"[core]\nflag\n",
		"[core]\nflag = \n",
		"[core]\nflag =",
		"[core]\nkey = \"a  b\" c\t d ; comment\n",
		"[core]\nkey = a\t\tb   \n",
		"[core]\nkey = a\\\nb\n",
		"[core]\nkey = a \\\n  b\n",
		"[core]\nkey = \"a\\\nb\"\n",
		"[core]\nkey = \"\\t\\n\\b\\\\\\\"\"\n",
		"[core]\nkey = \"  \"  \n",
		"[core]\nkey = \"\" x\n",
		"[core]\nkey = \\x\n",
		"[core]\nkey = \"abc\n",
		"key = v\n",
		"[core]\n1key = v\n",
		"[core]\nkey # c\n",
		"[core]\n  =v\n",
		"\xef\xbb\xbf[core]\nk=v\n",
		"\xef\xbb[core]\nk=v\n",
		"[core]\r\nk = v\r\nl = w\r\n",
		"[core]\nk = a\rb\n",
		"[core \"a\nb\"]\nk=v\n",
		"[]\nk=v\n",
		"[a b]\nk=v\n",
		"[section \"sub\"x]\nk=v\n",
		"[section \"sub\"\n",
		"[section\n",
		"# comment\n; comment\n[core] ; c\n k = v # c\n",
		"[core]\n\tk-e-y = v\n",
		"[core]\nk=v\n[core]\nk=w\n",
		"[sec \"sub\"] key = v\n",
		"[sec \"Sub\"]\nkey = v\n[sec \"sub\"]\nkey = w\n",
		"[sec.]\nkey = v\n",
		"[.sec]\nkey = v\n",
		"[sec-1.x-2]\nkey = v\n",
		"[sec_1]\nkey = v\n",
		"[sec]\nke_y = v\n",
		"[includeIf \"gitdir:~/x/\"]\npath = y\n",
		"[sec]\nkey = a#b\nother = \"a#b\"\n",
		"[sec]\nkey=\"unterminated\\",
		"[sec]\nkey=v\\",
		"[sec]\n\n\n   \t\nkey=v",
		"[sec]\nkey = é ü\n",
		"[sec] [other] key = v\n",
		"[sec]\nkey = v]\n",
		"[sec]\nkey\t=\tv\n",
		"[sec]\nkey\t\n",
		"[sec]\nkey \\\n= v\n",
	} {
		want, gitErr := gitConfigListing(t, git, text)
		entries, err := parseFolderConfig([]byte(text))
		if (gitErr != nil) != (err != nil) {
			t.Errorf("for %q Git refused %t and the client refused %t", text, gitErr != nil, err != nil)
			continue
		}
		if err != nil {
			continue
		}
		var got strings.Builder
		for _, entry := range entries {
			got.WriteString(entry.key)
			if entry.value != nil {
				got.WriteString("\n" + *entry.value)
			}
			got.WriteByte(0)
		}
		if got.String() != want {
			t.Errorf("for %q the client read %q, Git read %q", text, got.String(), want)
		}
	}
}

func TestFolderConfigParserRefusesNul(t *testing.T) {
	t.Parallel()
	if _, err := parseFolderConfig([]byte("[core]\nkey = a\x00b\n")); err == nil {
		t.Fatal("a configuration with a NUL byte must be refused")
	}
}

func gitConfigListing(t *testing.T, git, text string) (string, error) {
	t.Helper()
	cmd := exec.Command(git, "config", "--no-includes", "--file", "-", "--null", "--list")
	cmd.Dir = t.TempDir()
	cmd.Env = []string{"HOME=" + os.DevNull, "XDG_CONFIG_HOME=" + os.DevNull, "LC_ALL=C",
		"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + os.DevNull}
	cmd.Stdin = strings.NewReader(text)
	var out bytes.Buffer
	cmd.Stdout = &out
	err := cmd.Run()
	return out.String(), err
}
