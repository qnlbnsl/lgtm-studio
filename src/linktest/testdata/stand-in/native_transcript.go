package main

import (
	"crypto/rand"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// nativeTranscript writes the same conversation records each time the stand-in gets a prompt.
// The transcript, rather than the stand-in's terminal rendering, is the keeper's source.
type nativeTranscript struct {
	path    string
	session string
	model   string
	turn    int
}

func openNativeTranscript(session string) (nativeTranscript, error) {
	checkout, err := os.Getwd()
	if err != nil {
		return nativeTranscript{}, err
	}
	folder := strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' {
			return r
		}
		return '-'
	}, checkout)
	dir := filepath.Join(os.Getenv("CLAUDE_CONFIG_DIR"), "projects", folder)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nativeTranscript{}, err
	}
	return nativeTranscript{path: filepath.Join(dir, session+".jsonl"), session: session, model: "claude-sonnet-4-6"}, nil
}

func (t *nativeTranscript) append(kind, suffix string, message map[string]any) error {
	return t.appendRow(kind, suffix, message, nil)
}

func (t *nativeTranscript) appendRow(kind, suffix string, message, fields map[string]any) error {
	record := map[string]any{
		"type": kind, "sessionId": t.session, "timestamp": time.Now().UTC(),
		"uuid": fmt.Sprintf("%s-%d-%s", t.session, t.turn, suffix), "message": message,
	}
	for key, value := range fields {
		record[key] = value
	}
	file, err := os.OpenFile(t.path, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o600)
	if err != nil {
		return err
	}
	wrote := json.NewEncoder(file).Encode(record)
	closed := file.Close()
	if wrote != nil {
		return wrote
	}
	return closed
}

// prompt writes the record of a prompt under a new prompt identifier. A prompt that waited in the
// queue has the source "queued".
func (t *nativeTranscript) prompt(text string, queued bool) error {
	t.turn++
	fields := map[string]any{"promptId": fmt.Sprint(t.turn)}
	if queued {
		fields["promptSource"] = "queued"
	}
	return t.appendRow("user", "prompt", map[string]any{"role": "user", "content": text}, fields)
}

// absorbed writes the record of a queued prompt that a tool call delivered inside the running turn.
func (t *nativeTranscript) absorbed(text string) error {
	return t.appendRow("attachment", "queued-"+fmt.Sprint(len(text)), nil,
		map[string]any{"attachment": map[string]any{"type": "queued_command", "prompt": text}})
}

func (t *nativeTranscript) shell(command string) error {
	t.turn++
	fields := map[string]any{"promptId": fmt.Sprint(t.turn), "rowSource": "local"}
	if err := t.appendRow("user", "shell-input", map[string]any{"role": "user", "content": "<bash-input>" + command + "</bash-input>"}, fields); err != nil {
		return err
	}
	return t.appendRow("user", "shell-output", map[string]any{"role": "user", "content": "<bash-stdout>fixture output</bash-stdout><bash-stderr></bash-stderr>"}, fields)
}

func (h *nativeHookSet) clear(transcript *nativeTranscript) error {
	if _, err := h.run("SessionEnd", map[string]any{"reason": "clear"}); err != nil {
		return err
	}
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return err
	}
	id[6] = id[6]&0x0f | 0x40
	id[8] = id[8]&0x3f | 0x80
	session := fmt.Sprintf("%x-%x-%x-%x-%x", id[:4], id[4:6], id[6:8], id[8:10], id[10:])
	next, err := openNativeTranscript(session)
	if err != nil {
		return err
	}
	next.model = transcript.model
	h.mu.Lock()
	*transcript, h.session = next, session
	h.common["transcript_path"] = next.path
	delete(h.common, "prompt_id")
	h.mu.Unlock()
	_, err = h.run("SessionStart", map[string]any{"source": "clear"})
	return err
}

func (t *nativeTranscript) answer(text string) error {
	// This paired scenario stays active through the shortened stall limit. Thinking rows
	// demonstrate progress without adding visible agent text before the final answer.
	if text == "Continue the terminal transcript check." {
		for i := range 15 {
			time.Sleep(200 * time.Millisecond)
			if err := t.append("assistant", fmt.Sprintf("thinking-%d", i), map[string]any{
				"role": "assistant", "model": t.model,
				"content": []map[string]string{{"type": "thinking", "thinking": "The turn is still running."}},
			}); err != nil {
				return err
			}
		}
	}
	return t.append("assistant", "answer", map[string]any{
		"id": fmt.Sprintf("%s-%d", t.session, t.turn), "role": "assistant", "model": t.model,
		"content": []map[string]string{{"type": "text", "text": "answer to " + text}},
		"usage":   map[string]int{"input_tokens": 12, "output_tokens": 5},
	})
}
