package requests

import (
	"regexp"
	"strings"
)

// packageManager finds each place where a command starts a package manager of Node, also after
// another command, in a shell's -c text and behind variables or a wrapper. Its groups are the
// manager and its arguments.
var packageManager = regexp.MustCompile("(?:^|[;&|(`\\n]|\\s-[a-z]*c\\s+[\"']?)\\s*" +
	"(?:(?:env|exec|command|corepack|timeout\\s+\\S+|\\w+=(?:\"[^\"]*\"|'[^']*'|[^\\s;&|]*))\\s+)*" +
	"(?:[^\\s;&|\"']*/)?(npm|pnpm|yarn|bun)((?:[ \\t]+(?:\"[^\"]*\"|'[^']*'|[^\\s;&|)\"'`]+)+)*)(?:[\\s;&|)\"'`]|$)")

// installsPackages reports whether a command installs packages of Node. It reads the text without
// the full rules of a shell, so it may only lead to a refusal and never to an approval.
func installsPackages(command string) bool {
	for _, found := range packageManager.FindAllStringSubmatch(command, -1) {
		if installArguments(found[1], strings.Fields(found[2])) {
			return true
		}
	}
	return false
}

func installArguments(manager string, words []string) bool {
	named := false
	for _, word := range words {
		switch word {
		case "install", "i", "ci", "add", "focus":
			return true
		case "run", "run-script", "exec", "test", "dlx", "x":
			return false
		}
		named = named || !strings.HasPrefix(word, "-")
	}
	return manager == "yarn" && !named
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
