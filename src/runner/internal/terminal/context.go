package terminal

import (
	"bufio"
	"bytes"
	_ "embed"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"
)

//go:embed context.bash
var bashContext string

//go:embed context.zsh
var zshContext string

//go:embed context.sh
var commonContext string

const (
	directoryLimit = 1024
	branchLimit    = 256
	commandLimit   = 64
	metadataLimit  = directoryLimit + branchLimit + commandLimit + 8
	// The private socket frame allows for the JSON encoding of screened labels.
	contextFrameLimit = 6*(directoryLimit+branchLimit) + commandLimit + 256
)

// ShellContext is the keeper's bounded snapshot of the owner shell.
type ShellContext struct {
	Sequence          uint64
	Directory         string
	Branch            string
	DetachedHead      string
	Command           string
	StartingDirectory bool
}

func safeLabel(value string, limit int) bool {
	return len(value) <= limit && utf8.ValidString(value) && !strings.ContainsFunc(value, func(r rune) bool {
		return !unicode.IsPrint(r)
	})
}

func directoryLabel(directory string) string {
	if filepath.IsAbs(directory) && safeLabel(directory, directoryLimit) {
		return directory
	}
	return ""
}

func commandLabel(command string) string {
	if len(command) > commandLimit || strings.ContainsFunc(command, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("_.+-", r))
	}) {
		return ""
	}
	return command
}

func hexHead(head string) bool {
	return (len(head) == 40 || len(head) == 64) && !strings.ContainsFunc(head, func(r rune) bool {
		return !(r >= '0' && r <= '9' || r >= 'a' && r <= 'f')
	})
}

// acceptMetadata returns the next snapshot for a complete record from the shell's separate pipe.
func acceptMetadata(before ShellContext, line string) ShellContext {
	fields := strings.Split(line, "\t")
	switch {
	case len(fields) == 4 && fields[0] == "p":
		next := ShellContext{Sequence: before.Sequence, Directory: directoryLabel(fields[1])}
		switch {
		case fields[2] == "branch" && safeLabel(fields[3], branchLimit) && !strings.ContainsAny(fields[3], " ~^:?*[\\"):
			next.Branch = fields[3]
		case fields[2] == "head" && hexHead(fields[3]):
			next.DetachedHead = fields[3]
		}
		return next
	case len(fields) == 2 && fields[0] == "r" && !before.StartingDirectory:
		before.Command = commandLabel(fields[1])
	}
	return before
}

func (k *keeper) readMetadata() {
	defer k.metadata.Close()
	reader := bufio.NewReaderSize(k.metadata, metadataLimit)
	discard := false
	for {
		line, err := reader.ReadSlice('\n')
		if err == bufio.ErrBufferFull {
			discard = true
			continue
		}
		if err != nil {
			return
		}
		if discard {
			discard = false
			continue
		}
		k.mu.Lock()
		if !k.ended {
			next := acceptMetadata(k.context, string(bytes.TrimSuffix(line, []byte{'\n'})))
			if next != k.context {
				next.Sequence++
				k.context = next
				k.cond.Broadcast()
			}
		}
		k.mu.Unlock()
	}
}

// configureMetadata loads the integration through the keeper configuration. The shell gets a write-only
// pipe on descriptor 3. The keeper keeps the current bounded snapshot in memory.
func configureMetadata(cmd *exec.Cmd, dir string) (read, write *os.File, err error) {
	switch filepath.Base(cmd.Path) {
	case "bash":
		path := filepath.Join(dir, "bashrc")
		if err := os.WriteFile(path, []byte(bashContext+"\n"+commonContext+"\n_lgtm_context_setup\n"), 0o600); err != nil {
			return nil, nil, err
		}
		cmd.Args = append(cmd.Args, "--rcfile", path, "-i")
		// Bash reads the configured interactive file only when argv[0] omits the login prefix.
		// The configured file reads the same system and user profiles as an interactive login.
		cmd.Args[0] = "bash"
	case "zsh":
		for _, name := range []string{".zshenv", ".zprofile", ".zshrc", ".zlogin"} {
			body := strings.ReplaceAll(zshContext, "@STARTUP@", name)
			if name == ".zlogin" {
				body += "\n" + commonContext + "\nautoload -Uz add-zsh-hook\nadd-zsh-hook precmd _lgtm_context_prompt\nadd-zsh-hook preexec _lgtm_context_start\n"
			}
			if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
				return nil, nil, err
			}
		}
		cmd.Env = append(cmd.Env, "LGTM_CONTEXT_STARTUP="+dir)
		for _, entry := range cmd.Env {
			if value, ok := strings.CutPrefix(entry, "ZDOTDIR="); ok {
				cmd.Env = append(cmd.Env, "LGTM_CONTEXT_ZDOTDIR="+value)
			}
		}
		cmd.Env = append(cmd.Env, "ZDOTDIR="+dir)
	default:
		return nil, nil, nil
	}
	read, write, err = os.Pipe()
	if err == nil {
		cmd.ExtraFiles = []*os.File{write}
	}
	return read, write, err
}
