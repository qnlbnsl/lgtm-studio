package main

// The stand-in's part of issue 1913: what the pinned program 2.1.331 does with the form of a prompt
// and with a prompt that arrives during a turn (docs/research/2026-12-05-real-claude-code-findings.md).
//
//   - A paste between "\x1b[200~" and "\x1b[201~" keeps its line breaks, and a tab in it becomes
//     four spaces. A typed tab is dropped. Ctrl+C erases the draft, and Ctrl+U erases one row of it.
//   - The prompt hook names a prompt of more than two line breaks, or of more than 800 characters,
//     wrapped in <pasted_content>.
//   - /exit ends the program with SessionEnd also while a turn runs.
//   - A prompt submitted during a turn runs its prompt hook at once, with the running turn's prompt
//     identifier, and waits. A tool call of the turn delivers it inside the turn, with a transcript
//     record of the type attachment and the kind queued_command. Otherwise every prompt that waits
//     runs in one turn after the Stop, with a transcript record of each under its own identifier and
//     the source "queued", one Stop with the last identifier, and no second prompt hook.
//   - A text whose first character is ! runs as a shell command, and a text whose first character
//     after white space is / runs as a command of the program, unless the program draws it as a
//     pasted block; neither has a prompt hook (the check first_characters of
//     scripts/real-program-check). A leading space before ! and a backslash before / make such a
//     text an ordinary prompt, which the program reports with that space or that backslash. The
//     stand-in keeps white space at the start of a prompt and drops it at the end. It writes a
//     command, other than /exit and /clear, into native-commands-<session>.jsonl beside itself. It
//     runs a text that begins with ! as the owner's shell command, and it ends with status 3 on any
//     other one, so the check fails.

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"unicode"
)

const nativePastedID = "5a1d"

// nativeEscape writes a backslash after each opening angle bracket that begins a tag named
// pasted_content, as the pinned program does for Basic Latin text: the bracket, characters that are
// no letter, digit, '_', '-' or bracket, the name with '_' or '-' in any case, and then no letter,
// digit, '_' or '-'. A bracket that a backslash follows is not one.
func nativeEscape(text string) string {
	word := func(c byte) bool {
		return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c == '-'
	}
	var out strings.Builder
	for i := 0; i < len(text); i++ {
		out.WriteByte(text[i])
		if text[i] != '<' || i+1 < len(text) && text[i+1] == '\\' {
			continue
		}
		j := i + 1
		for j < len(text) && !word(text[j]) && text[j] != '<' && text[j] != '>' {
			j++
		}
		name := j + len("pasted_content")
		if name <= len(text) && strings.EqualFold(text[j:j+6], "pasted") && (text[j+6] == '_' || text[j+6] == '-') &&
			strings.EqualFold(text[j+7:name], "content") && (name == len(text) || !word(text[name])) {
			out.WriteByte('\\')
		}
	}
	return out.String()
}

// nativeEntry is a text that the program's editor submitted.
type nativeEntry struct {
	text   string
	pasted bool
	err    error
}

// nativePrompts reads the editor beside the turns of the main loop.
type nativePrompts struct {
	mu     sync.Mutex
	busy   bool
	queued []string
	// lines carries what was submitted while no turn ran, and answers what was submitted while a
	// dialog showed.
	lines   chan nativeEntry
	answers chan nativeEntry
}

// readNativePrompts reads the editor until its input ends. submitted runs the prompt hook of a
// prompt submitted during a turn.
func readNativePrompts(d *nativeScreen, next func() (string, bool, error), submitted func(text string, pasted bool), exit func()) *nativePrompts {
	p := &nativePrompts{lines: make(chan nativeEntry, 16), answers: make(chan nativeEntry, 1)}
	go func() {
		for {
			raw, pasted, err := next()
			d.mu.Lock()
			dialog := d.dialog
			d.mu.Unlock()
			if dialog {
				p.answers <- nativeEntry{text: raw, err: err}
				if err != nil {
					p.lines <- nativeEntry{err: err}
					return
				}
				continue
			}
			text := strings.TrimRightFunc(raw, unicode.IsSpace)
			p.mu.Lock()
			busy := p.busy
			if busy && err == nil && strings.TrimSpace(text) == "/exit" {
				// The pinned program ends on /exit also while a turn runs.
				p.mu.Unlock()
				exit()
				return
			}
			if busy && err == nil && strings.TrimSpace(text) != "" && !nativeCommandText(text) {
				p.queued = append(p.queued, text)
				p.mu.Unlock()
				// The program shows a queued prompt above an empty editor.
				d.redraw()
				submitted(text, pasted)
				continue
			}
			p.mu.Unlock()
			p.lines <- nativeEntry{text: text, pasted: pasted, err: err}
			if err != nil {
				return
			}
		}
	}()
	return p
}

// next returns the next prompt to run: one that waited in the queue, which ran its prompt hook
// already, or else the next submitted text. It marks a turn as running.
func (p *nativePrompts) next() (entry nativeEntry, queued bool) {
	p.mu.Lock()
	if len(p.queued) > 0 {
		entry.text, p.queued = p.queued[0], p.queued[1:]
		p.busy = true
		p.mu.Unlock()
		return entry, true
	}
	p.busy = false
	p.mu.Unlock()
	entry = <-p.lines
	p.mu.Lock()
	p.busy = entry.err == nil && entry.text != ""
	p.mu.Unlock()
	return entry, false
}

// delivered takes the prompts that a tool call of the turn delivered inside the turn.
func (p *nativePrompts) delivered() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	taken := p.queued
	p.queued = nil
	return taken
}

// answer waits for the answer to a dialog.
func (p *nativePrompts) answer() (string, error) {
	entry := <-p.answers
	return entry.text, entry.err
}

// nativeReported is the prompt as the prompt hook and the transcript name it. As the pinned
// program does, the stand-in writes a backslash after an opening angle bracket that begins a tag
// named pasted_content (the stand-in knows Basic Latin text only).
func nativeReported(text string) string {
	text = nativeEscape(text)
	if strings.Count(text, "\n") > 2 || len([]rune(text)) > 800 {
		return "\n\n<pasted_content id=\"" + nativePastedID + "\">\n" + text + "\n</pasted_content id=\"" + nativePastedID + "\">\n"
	}
	return text
}

// nativeCommandText says whether the program runs a text as a shell command or as a command of
// its own: a first character !, or a first character / after white space in a text that the
// program does not draw as a pasted block.
func nativeCommandText(text string) bool {
	if strings.HasPrefix(text, "!") {
		return true
	}
	first := strings.TrimLeftFunc(text, unicode.IsSpace)
	return strings.HasPrefix(first, "/") && strings.Count(text, "\n") <= 2 && len([]rune(text)) <= 800
}

// nativeToolCalls says whether a prompt makes a tool call, which delivers the prompts that wait.
func nativeToolCalls(text string) bool {
	for _, part := range strings.Split(text, ";") {
		if strings.HasPrefix(strings.TrimSpace(part), "ASK ") {
			return true
		}
	}
	return false
}

// recordNativeCommand writes a text that the program runs as a command into
// native-commands-<session>.jsonl beside the stand-in.
func recordNativeCommand(dir, session, text string) {
	if line, err := json.Marshal(text); err == nil {
		if file, err := os.OpenFile(filepath.Join(dir, "native-commands-"+session+".jsonl"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600); err == nil {
			_, _ = file.Write(append(line, '\n'))
			_ = file.Close()
		}
	}
}

// refuseNativeCommand records a text that the program would run as a command and ends the
// program, so that the check fails.
func refuseNativeCommand(dir, session, text string) {
	recordNativeCommand(dir, session, text)
	os.Stderr.WriteString("The keeper typed a text that the program runs as a command.\n")
	os.Exit(3)
}

// nativeDraftView is the editor's drawing of a draft: the pinned program draws a long paste as a
// placeholder, and the stand-in draws a line break as a space.
func nativeDraftView(text string) string {
	if lines := strings.Count(text, "\n"); lines >= 3 || len([]rune(text)) >= 800 {
		if lines == 0 {
			return "[Pasted text #1]"
		}
		return "[Pasted text #1 +" + strconv.Itoa(lines) + " lines]"
	}
	return strings.ReplaceAll(text, "\n", " ")
}
