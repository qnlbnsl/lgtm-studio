package runner

import (
	"bytes"
	"crypto/sha256"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// The repository file, stage 2, part 10, rules 30 to 34e. A repository may hold its own instruction
// file, CLAUDE.md or AGENTS.md at the root of the agent's working folder. The runner reads it after
// the folder is ready and before session/new. It gives the file to the agent only when the owner
// approved its content, by its SHA-256, and otherwise reports its text so that the server asks the
// owner. The repository's harness settings are never read (rule 35).

// repositoryFileLimit is the largest repository file that reaches an agent, after the replacement of
// its import lines (rule 32), and the largest text that AgentStarted carries (rule 34b).
const repositoryFileLimit = 32768

// repositoryFileReadLimit bounds the bytes that the runner reads of one file. A larger file is too
// large for any replacement to bring under the limit.
const repositoryFileReadLimit = 1 << 20

// repositoryFileNames returns the names that a harness reads, in order (rule 30). Claude Code reads
// CLAUDE.md first, and Codex AGENTS.md.
func repositoryFileNames(harness string) []string {
	if harness == codexHarness {
		return []string{"AGENTS.md", "CLAUDE.md"}
	}
	return []string{"CLAUDE.md", "AGENTS.md"}
}

// readRepositoryFile reads the repository file of a start from its working folder. It returns the
// report of AgentStarted, or nil when the folder holds no file, and the text that the agent gets,
// which is empty unless the file's SHA-256 is one of the approved values (rule 34a). The report
// carries the text of a file that is not given only when the file is within its bound and valid
// UTF-8 (rule 34b). Every read goes through a root of the folder, so a link never leads outside it.
func readRepositoryFile(dir *os.File, harness string, approved [][]byte) (*linkv1.RepositoryFile, string) {
	if dir == nil {
		return nil, ""
	}
	root, err := os.OpenRoot(dir.Name())
	if err != nil {
		return nil, ""
	}
	defer root.Close()
	if !sameFolder(root, dir) {
		return nil, ""
	}
	for _, name := range repositoryFileNames(harness) {
		data, size, digest, ok := readRootFile(root, name, repositoryFileReadLimit)
		if !ok {
			continue
		}
		report := &linkv1.RepositoryFile{Name: name, Size: size, Sha256: digest}
		if data == nil {
			// Too large to read: named with its size and the digest of its bytes, never given.
			return report, ""
		}
		text, extra := replaceImports(root, data)
		textSum := sha256.Sum256(text)
		report.Size, report.Sha256 = uint64(len(text))+extra, textSum[:]
		if report.Size > repositoryFileLimit || !utf8.Valid(text) {
			return report, ""
		}
		for _, value := range approved {
			if bytes.Equal(value, report.Sha256) {
				report.Given = true
				return report, string(text)
			}
		}
		shown := string(text)
		report.Text = &shown
		return report, ""
	}
	return nil, ""
}

// sameFolder reports whether the root is the folder that the start checked and holds open.
func sameFolder(root *os.Root, dir *os.File) bool {
	held, err := dir.Stat()
	if err != nil {
		return false
	}
	opened, err := root.Stat(".")
	return err == nil && os.SameFile(held, opened)
}

// readRootFile reads a regular file of the root. A file larger than limit returns nil data with
// its size and the SHA-256 of all its bytes. ok is false when the name is not a regular file inside
// the root.
func readRootFile(root *os.Root, name string, limit int64) (data []byte, size uint64, digest []byte, ok bool) {
	file, err := root.Open(name)
	if err != nil {
		return nil, 0, nil, false
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return nil, 0, nil, false
	}
	if info.Size() > limit {
		h := sha256.New()
		n, err := io.Copy(h, file)
		if err != nil {
			return nil, 0, nil, false
		}
		return nil, uint64(n), h.Sum(nil), true
	}
	data, err = io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil || int64(len(data)) > limit {
		return nil, 0, nil, false
	}
	s := sha256.Sum256(data)
	return data, uint64(len(data)), s[:], true
}

// replaceImports replaces each line that consists only of @ and a relative path by the text of that
// file, when the path names a regular file inside the folder (rule 31). It is done once: the lines
// of an imported file stay as they are. A replaced text keeps the line's own end, without its last
// line end. An imported file over the limit is not read: its line stays, and extra counts its
// bytes, so that the whole is too large.
func replaceImports(root *os.Root, data []byte) (text []byte, extra uint64) {
	var out bytes.Buffer
	for line := range strings.Lines(string(data)) {
		body, end := line, ""
		if trimmed, ok := strings.CutSuffix(body, "\n"); ok {
			body, end = trimmed, "\n"
			if crlf, ok := strings.CutSuffix(body, "\r"); ok {
				body, end = crlf, "\r\n"
			}
		}
		if text, size, ok := importedText(root, body); ok {
			if text == nil {
				extra += size
			} else {
				out.WriteString(strings.TrimSuffix(string(text), "\n"))
				out.WriteString(end)
				continue
			}
		}
		out.WriteString(line)
	}
	return out.Bytes(), extra
}

// importedText returns the text of the file that an import line names, or nil text with the
// file's size when it is larger than the limit.
func importedText(root *os.Root, line string) ([]byte, uint64, bool) {
	path, ok := strings.CutPrefix(line, "@")
	if !ok || path == "" || strings.ContainsAny(path, " \t") || filepath.IsAbs(path) || !filepath.IsLocal(path) {
		return nil, 0, false
	}
	data, size, _, ok := readRootFile(root, path, repositoryFileLimit)
	return data, size, ok
}

// withRepositoryFile appends the given text of the repository file to the composed instructions,
// after a blank line (rule 33).
func withRepositoryFile(instructions, text string) string {
	switch {
	case text == "":
		return instructions
	case instructions == "":
		return text
	}
	return instructions + "\n\n" + text
}
