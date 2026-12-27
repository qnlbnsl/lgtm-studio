package requests

import (
	"path"
	"regexp"
	"slices"
	"strings"
)

// quotedText finds each quoted text of a command that is not simple. Its groups hold the text that a
// shell runs with -c. Any other quoted text is an argument and never starts a command.
var quotedText = regexp.MustCompile(`(?:^|[\s/])(?:ba|da|z)?sh(?:\s+-\S+)*\s+-[a-z]*c\s+(?:'([^']*)'|"((?:[^"\\]|\\.)*)")|'[^']*'|"(?:[^"\\]|\\.)*"`)

// commandEnd separates the commands of a command that is not simple.
var commandEnd = regexp.MustCompile("[;&|()`\n]+")

// installsPackages reports whether a command installs the packages of a project. It reads the text
// without all the rules of a shell, so it may only lead to a refusal and never to an approval.
func installsPackages(command string) bool {
	if words, simple := shellWords(command); simple {
		return installWords(words)
	}
	for _, found := range quotedText.FindAllStringSubmatch(command, -1) {
		if script := found[1] + found[2]; script != "" && installsPackages(script) {
			return true
		}
	}
	for _, part := range commandEnd.Split(quotedText.ReplaceAllString(command, "text"), -1) {
		if installWords(strings.Fields(part)) {
			return true
		}
	}
	return false
}

// installWords reads the words of one command behind its variables and wrappers.
func installWords(words []string) bool {
	for len(words) > 0 {
		word := path.Base(words[0])
		switch {
		case word == "timeout" && len(words) > 1:
			words = words[2:]
		case word == "env", word == "exec", word == "command", word == "corepack", strings.Contains(words[0], "=") && !strings.HasPrefix(words[0], "-"):
			words = words[1:]
		default:
			return installProgram(word, words[1:])
		}
	}
	return false
}

func installProgram(program string, words []string) bool {
	switch program {
	case "sh", "bash", "dash", "zsh":
		for i, word := range words {
			if strings.HasPrefix(word, "-") && strings.HasSuffix(word, "c") && i+1 < len(words) {
				return installsPackages(words[i+1])
			}
		}
		return false
	case "python", "python3":
		return len(words) > 1 && words[0] == "-m" && installProgram(words[1], words[2:])
	case "npm", "pnpm", "yarn", "bun":
		return firstVerb(words, program == "yarn", "install", "i", "ci", "add", "focus")
	case "uv":
		return firstVerb(words, false, "sync", "add", "install")
	case "pip", "pip3", "poetry", "bundle", "composer":
		return firstVerb(words, false, "install", "sync", "add", "update", "require")
	case "cargo":
		return firstVerb(words, false, "fetch", "add", "install")
	case "go":
		if len(words) > 2 && words[0] == "-C" {
			words = words[2:]
		}
		return firstVerb(words, false, "get", "install") || len(words) > 1 && words[0] == "mod" && words[1] == "download"
	}
	return false
}

// firstVerb looks for a word that installs, up to a word that starts something else. An option can
// stand before its value, so other words do not end the search. Without a word, alone decides.
func firstVerb(words []string, alone bool, verbs ...string) bool {
	named := false
	for _, word := range words {
		switch word {
		case "run", "run-script", "exec", "test", "dlx", "x", "build", "vet", "--version", "-v", "--help", "-h":
			return false
		}
		if slices.Contains(verbs, word) {
			return true
		}
		named = named || !strings.HasPrefix(word, "-")
	}
	return alone && !named
}

// shellWords splits a simple command into its words with the quoting of the shell. It returns
// false for a command that is not simple: one with an unquoted ";", "&", "|", "<", ">", "(", ")"
// or "#", a "$" or a backquote outside single quotes, a control character such as a line break,
// or an unterminated quote. A command that is not simple never matches a rule of its first words.
func shellWords(command string) ([]string, bool) {
	var words []string
	var word strings.Builder
	inWord := false
	for i := 0; i < len(command); i++ {
		c := command[i]
		switch {
		case c == '\t' || c == ' ':
			if inWord {
				words = append(words, word.String())
				word.Reset()
				inWord = false
			}
		case c < 0x20 || c == 0x7f:
			return nil, false
		case c == '\'':
			end := strings.IndexByte(command[i+1:], '\'')
			if end < 0 {
				return nil, false
			}
			quoted := command[i+1 : i+1+end]
			if hasControl(quoted) {
				return nil, false
			}
			word.WriteString(quoted)
			inWord = true
			i += end + 1
		case c == '"':
			closed := false
			for i++; i < len(command); i++ {
				d := command[i]
				if d == '"' {
					closed = true
					break
				}
				if d == '$' || d == '`' || d < 0x20 || d == 0x7f {
					return nil, false
				}
				if d == '\\' && i+1 < len(command) && strings.IndexByte("\"\\$`", command[i+1]) >= 0 {
					i++
					d = command[i]
				}
				word.WriteByte(d)
			}
			if !closed {
				return nil, false
			}
			inWord = true
		case c == '\\':
			if i+1 >= len(command) || command[i+1] < 0x20 || command[i+1] == 0x7f {
				return nil, false
			}
			i++
			word.WriteByte(command[i])
			inWord = true
		case strings.IndexByte(";&|<>()#$`", c) >= 0:
			return nil, false
		default:
			word.WriteByte(c)
			inWord = true
		}
	}
	if inWord {
		words = append(words, word.String())
	}
	return words, true
}

func hasControl(text string) bool {
	for i := 0; i < len(text); i++ {
		if text[i] < 0x20 || text[i] == 0x7f {
			return true
		}
	}
	return false
}

// commandPrefix returns the first two words of a simple command, joined by one space, when the
// command has at least the given number of words. A first or second word that is empty or holds a
// space has no prefix, so that two different commands never join to the same prefix.
func commandPrefix(command string, least int) (string, bool) {
	words, simple := shellWords(command)
	if !simple || len(words) < least || least < 2 {
		return "", false
	}
	for _, word := range words[:2] {
		if word == "" || strings.ContainsAny(word, " \t") {
			return "", false
		}
	}
	return words[0] + " " + words[1], true
}
