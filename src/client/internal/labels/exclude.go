package labels

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// The lines that frame the client's part of info/exclude. The owner's own lines stay outside them.
const (
	excludeBegin = "# LGTM Studio: scratch files. The client rewrites the lines up to the end mark."
	excludeEnd   = "# LGTM Studio: end of scratch files."
)

// WriteExclude writes the scratch paths of a repository into info/exclude of its common Git folder,
// so that every worktree of the repository ignores them (rule "Scratch keeps a path out of Git").
// The client runs it outside every sandbox. Each path is anchored at the repository's root, and a
// path of a folder covers everything below it. Without scratch paths the client's part is removed.
func WriteExclude(gitFolder string, scratch []string) error {
	if !filepath.IsAbs(gitFolder) {
		return errInvalid
	}
	info := filepath.Join(gitFolder, "info")
	path := filepath.Join(info, "exclude")
	data, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	text := withoutOwnPart(string(data))
	if len(scratch) > 0 {
		var part strings.Builder
		if text != "" && !strings.HasSuffix(text, "\n") {
			part.WriteString("\n")
		}
		part.WriteString(excludeBegin + "\n")
		for _, scratchPath := range scratch {
			part.WriteString(excludePattern(scratchPath) + "\n")
		}
		part.WriteString(excludeEnd + "\n")
		text += part.String()
	}
	if text == string(data) {
		return nil
	}
	if err := os.MkdirAll(info, 0o755); err != nil {
		return err
	}
	mode := fs.FileMode(0o644)
	if current, err := os.Stat(path); err == nil {
		mode = current.Mode().Perm()
	}
	return replaceFile(path, []byte(text), mode)
}

// withoutOwnPart removes the client's part from the text of info/exclude.
func withoutOwnPart(text string) string {
	lines := strings.SplitAfter(text, "\n")
	var kept strings.Builder
	inside := false
	for _, line := range lines {
		bare := strings.TrimRight(line, "\r\n")
		switch {
		case !inside && bare == excludeBegin:
			inside = true
		case inside && bare == excludeEnd:
			inside = false
		case !inside:
			kept.WriteString(line)
		}
	}
	return kept.String()
}

// excludePattern turns a path relative to the repository's root into a pattern of Git that matches
// exactly that path: anchored with a leading `/`, with each character that a pattern reads specially
// escaped by a backslash, and with trailing spaces kept.
func excludePattern(path string) string {
	var pattern strings.Builder
	pattern.WriteString("/")
	for _, c := range path {
		switch c {
		case '\\', '*', '?', '[', ']', '!', '#':
			pattern.WriteByte('\\')
		}
		pattern.WriteRune(c)
	}
	text := pattern.String()
	// A trailing space is dropped unless it is escaped.
	trimmed := strings.TrimRight(text, " ")
	return trimmed + strings.Repeat(`\ `, len(text)-len(trimmed))
}
