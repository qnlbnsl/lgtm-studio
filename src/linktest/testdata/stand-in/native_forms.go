package main

// The stand-in's part of issue 1913: what the pinned program 2.1.331 does with the form of a prompt
// and with a prompt that arrives during a turn (docs/research/2026-12-05-real-claude-code-findings.md).
//
//   - A paste between "\x1b[200~" and "\x1b[201~" keeps its line breaks, and a tab in it becomes
//     four spaces. A typed tab is dropped. Ctrl+C erases the draft, and Ctrl+U erases one row of it.
//   - The prompt hook names a prompt of more than two line breaks, or of more than 800 characters,
//     wrapped in <pasted_content>.
//   - /exit ends the program with SessionEnd also while a turn runs.
//   - A prompt submitted during a turn runs its prompt hook at once and waits. A tool call of the
//     turn delivers it inside the turn. Otherwise it runs as a turn of its own after the Stop, with
//     a Stop of its own and no second prompt hook.
//   - A text whose first character after white space is ! or / runs as a command of the program,
//     with no hook. The stand-in writes such a text, other than /exit, into
//     native-commands-<session>.jsonl beside itself and ends with status 3, so the check fails.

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
			text := strings.TrimSpace(raw)
			p.mu.Lock()
			busy := p.busy
			if busy && err == nil && text == "/exit" {
				// The pinned program ends on /exit also while a turn runs.
				p.mu.Unlock()
				exit()
				return
			}
			if busy && err == nil && text != "" && text != "/exit" && !nativeCommandText(text) {
				p.queued = append(p.queued, text)
				p.mu.Unlock()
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

// nativeReported is the prompt as the prompt hook names it.
func nativeReported(text string) string {
	if strings.Count(text, "\n") > 2 || len([]rune(text)) > 800 {
		return "\n\n<pasted_content id=\"" + nativePastedID + "\">\n" + text + "\n</pasted_content id=\"" + nativePastedID + "\">\n"
	}
	return text
}

// nativeCommandText says whether the program runs a text as a shell command or as a command of
// its own.
func nativeCommandText(text string) bool {
	first := strings.TrimLeftFunc(text, unicode.IsSpace)
	return strings.HasPrefix(first, "!") || strings.HasPrefix(first, "/")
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

// refuseNativeCommand records a text that the program would run as a command and ends the
// program, so that the check fails.
func refuseNativeCommand(dir, session, text string) {
	if line, err := json.Marshal(text); err == nil {
		if file, err := os.OpenFile(filepath.Join(dir, "native-commands-"+session+".jsonl"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600); err == nil {
			_, _ = file.Write(append(line, '\n'))
			_ = file.Close()
		}
	}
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
