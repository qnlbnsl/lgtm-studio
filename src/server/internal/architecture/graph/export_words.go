package graph

import (
	"regexp"
	"strings"
)

// The words of a task come from the Board: the title of the task, the goal of its sprint and the
// first sentence of its summary. A person or an agent wrote them, and they can hold a path of the
// computer, a pasted line of source or a line of a chat. The server cleans them only of control
// characters, so an export cleans them once more before it writes them into a file that leaves
// the server.
//
// The rule is one: a sentence that holds any of the following is left out whole. A part of such a
// sentence is not masked, because what stays around a mask can still name the thing.
//
//   - An absolute path, which starts with a slash, or a home path: ~/, /home/, /Users/ or /root/.
//     A route such as /api/orders looks like a path, so a sentence that names one is left out too.
//   - A path with a drive letter or a network share of Windows, such as C:\ or \\server.
//   - A file: link, or a link with a scheme, such as https://.
//   - A fenced block of code, or a span in backticks that is longer than a short name.
//   - Anything that looks like a pasted line of source: a keyword of a language at its start, an
//     operator of code, a call followed by a brace or a semicolon, a tag, or a shell prompt.
//   - Anything that looks like a pasted line of a chat: a speaker before a colon, or a time stamp
//     at its start.

// maxShortName is the most bytes of a name in backticks that a sentence may keep.
const maxShortName = 40

var (
	exportHome     = regexp.MustCompile(`~/|/home/|/Users/|/root/|\$HOME\b|%USERPROFILE%`)
	exportAbsolute = regexp.MustCompile(`(^|[\s("'\[=,:;])/[A-Za-z0-9._~-]`)
	exportWindows  = regexp.MustCompile(`(?i)(^|[^A-Za-z0-9])[a-z]:[\\/]|\\\\[A-Za-z0-9]`)
	exportFileLink = regexp.MustCompile(`(?i)\bfile:\S|\b[a-z][a-z0-9+.-]*://`)
	exportFence    = regexp.MustCompile("```|~~~")
	exportTicked   = regexp.MustCompile("`([^`]*)`")
	exportName     = regexp.MustCompile(`^[A-Za-z0-9_.\-/:#]+$`)
	exportSource   = []*regexp.Regexp{
		regexp.MustCompile(`^\s*(func|def|class|import|from|package|const|let|var|return|public|private|static|async|fn|use|#include|#!)\b`),
		regexp.MustCompile(`:=|=>|===?|!==?|&&|\|\|`),
		regexp.MustCompile(`[A-Za-z_][\w.]*\([^)]*\)\s*[{;]`),
		regexp.MustCompile(`[;{}]\s*$`),
		regexp.MustCompile(`</?[A-Za-z][\w-]*(\s[^>]*)?/?>`),
		regexp.MustCompile(`^\s*[$#>]\s`),
	}
	exportChat = []*regexp.Regexp{
		regexp.MustCompile(`(?i)(^|[.!?]\s+)(user|human|assistant|claude|codex|owner|ai|system|me|you|q|a)\s*:\s`),
		regexp.MustCompile(`^\s*\[?\d{1,2}:\d{2}(:\d{2})?\]?\s`),
		regexp.MustCompile(`^\s*\[\d{4}-\d{2}-\d{2}`),
	}
)

// exportSentence returns a sentence of a task that an export may hold, or the empty string when
// the sentence holds something that must not leave the server.
func exportSentence(text string) string {
	text = strings.TrimSpace(text)
	if text == "" {
		return ""
	}
	if exportHome.MatchString(text) || exportAbsolute.MatchString(text) || exportWindows.MatchString(text) ||
		exportFileLink.MatchString(text) || exportFence.MatchString(text) {
		return ""
	}
	for _, m := range exportTicked.FindAllStringSubmatch(text, -1) {
		if len(m[1]) > maxShortName || !exportName.MatchString(m[1]) {
			return ""
		}
	}
	for _, list := range [][]*regexp.Regexp{exportSource, exportChat} {
		for _, re := range list {
			if re.MatchString(text) {
				return ""
			}
		}
	}
	return text
}

// exportWork is a task of the recent work with the sentences that an export may hold.
func exportWork(w Work) Work {
	w.Title, w.Asked, w.Done = exportSentence(w.Title), exportSentence(w.Asked), exportSentence(w.Done)
	return w
}
