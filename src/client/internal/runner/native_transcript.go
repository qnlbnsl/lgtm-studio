package runner

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

const nativeTranscriptLineLimit = 8 << 20

// nativeTranscriptTail follows one conversation through appends and rewrites. It advances only
// past complete records, and keeps hashes across rewrites so recorded history is never replayed.
type nativeTranscriptTail struct {
	home, path string
	file       os.FileInfo
	offset     int64
	anchor     []byte
	dropping   bool
	seen       map[[sha256.Size]byte]struct{}
}

func (t *nativeTranscriptTail) read(visit func(nativeTranscriptRecord)) {
	t.scan(func(record nativeTranscriptRecord) bool {
		visit(record)
		return true
	})
}

// scan stops before the first record the caller can't yet associate with a turn.
func (t *nativeTranscriptTail) scan(visit func(nativeTranscriptRecord) bool) {
	var file *os.File
	var err error
	if t.home == "" {
		file, err = os.OpenFile(t.path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	} else {
		var root *os.Root
		root, err = os.OpenRoot(t.home)
		if err == nil {
			defer root.Close()
			file, err = root.OpenFile(t.path, os.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOFOLLOW, 0)
		}
	}
	if err != nil {
		return
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return
	}
	if t.file == nil || !os.SameFile(t.file, info) || !t.unchanged(file, info.Size()) {
		t.offset, t.anchor, t.dropping = 0, nil, false
	}
	t.file = info
	if _, err := file.Seek(t.offset, io.SeekStart); err != nil {
		return
	}
	defer t.remember(file)
	if t.seen == nil {
		t.seen = make(map[[sha256.Size]byte]struct{})
	}

	reader := bufio.NewReaderSize(file, 32<<10)
	var line []byte
	for {
		piece, err := reader.ReadSlice('\n')
		if !t.dropping && len(line)+len(piece) > nativeTranscriptLineLimit {
			t.offset += int64(len(line))
			line, t.dropping = nil, true
		}
		if t.dropping {
			t.offset += int64(len(piece))
			if err == nil {
				t.dropping = false
			}
		} else {
			line = append(line, piece...)
			if err == nil {
				if !t.accept(line, visit) {
					return
				}
				t.offset += int64(len(line))
				line = line[:0]
			}
		}
		if err != nil && !errors.Is(err, bufio.ErrBufferFull) {
			return
		}
	}
}

func (t *nativeTranscriptTail) accept(line []byte, visit func(nativeTranscriptRecord) bool) bool {
	line = bytes.TrimSpace(line)
	key := sha256.Sum256(line)
	if _, seen := t.seen[key]; seen {
		return true
	}
	var record nativeTranscriptRecord
	if json.Unmarshal(line, &record) != nil || record.Kind == "" {
		return true
	}
	record.fingerprint = key
	if !visit(record) {
		return false
	}
	t.seen[key] = struct{}{}
	return true
}

func (t *nativeTranscriptTail) unchanged(file *os.File, size int64) bool {
	if size < t.offset {
		return false
	}
	if len(t.anchor) == 0 {
		return true
	}
	var buf [128]byte
	n, err := file.ReadAt(buf[:len(t.anchor)], t.offset-int64(len(t.anchor)))
	return err == nil && bytes.Equal(buf[:n], t.anchor)
}

func (t *nativeTranscriptTail) remember(file *os.File) {
	t.anchor = make([]byte, min(t.offset, 128))
	if _, err := file.ReadAt(t.anchor, t.offset-int64(len(t.anchor))); err != nil {
		t.anchor = nil
	}
}

func claudeTranscriptPath(checkout, session string) string {
	folder := strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' {
			return r
		}
		return '-'
	}, checkout)
	return filepath.Join("projects", folder, session+".jsonl")
}

// useHookPath accepts the program's path only within this start's private profile and for this
// session. The rooted open also prevents a symlink from leaving that profile.
func (t *nativeTranscriptTail) useHookPath(path, session string) bool {
	if path == "" || !filepath.IsAbs(path) {
		return false
	}
	rel, err := filepath.Rel(t.home, path)
	if err != nil || !filepath.IsLocal(rel) || filepath.Dir(filepath.Dir(rel)) != "projects" ||
		filepath.Base(rel) != session+".jsonl" {
		return false
	}
	if t.path != rel {
		t.path = rel
		t.file, t.offset, t.anchor, t.dropping = nil, 0, nil, false
	}
	return true
}

type nativeTranscriptRecord struct {
	fingerprint [sha256.Size]byte
	Kind        string `json:"type"`
	Subtype     string `json:"subtype"`
	ID          string `json:"uuid"`
	Session     string `json:"sessionId"`
	SessionAlt  string `json:"session_id"`
	PromptID    string `json:"promptId"`
	// PromptSource is "queued" for a prompt that the program took from its queue.
	PromptSource    string          `json:"promptSource"`
	RowSource       string          `json:"rowSource"`
	Content         json.RawMessage `json:"content"`
	At              time.Time       `json:"timestamp"`
	Mode            string          `json:"permissionMode"`
	Sidechain       bool            `json:"isSidechain"`
	Meta            bool            `json:"isMeta"`
	Summary         bool            `json:"isCompactSummary"`
	APIError        bool            `json:"isApiErrorMessage"`
	ToolResult      json.RawMessage `json:"toolUseResult"`
	CompactMetadata struct {
		Trigger string `json:"trigger"`
	} `json:"compactMetadata"`
	CommandRun struct {
		Command string `json:"command"`
	} `json:"commandRun"`
	// Attachment is the content of a record of the type attachment. The pinned program writes one
	// of the type queued_command, with the queued prompt, when it delivers a prompt that it queued
	// inside the running turn beside a tool result.
	Attachment struct {
		Type   string `json:"type"`
		Prompt string `json:"prompt"`
	} `json:"attachment"`
	Message struct {
		ID         string            `json:"id"`
		Model      string            `json:"model"`
		StopReason string            `json:"stop_reason"`
		Content    json.RawMessage   `json:"content"`
		Usage      nativeTokenCounts `json:"usage"`
	} `json:"message"`
}

type nativeTokenCounts struct {
	Input      *uint64 `json:"input_tokens"`
	CacheRead  *uint64 `json:"cache_read_input_tokens"`
	CacheWrite *uint64 `json:"cache_creation_input_tokens"`
	Output     *uint64 `json:"output_tokens"`
}

type nativeContent struct {
	Kind   string          `json:"type"`
	ID     string          `json:"id"`
	CallID string          `json:"tool_use_id"`
	Name   string          `json:"name"`
	Text   string          `json:"text"`
	Input  json.RawMessage `json:"input"`
	Output json.RawMessage `json:"content"`
	Failed bool            `json:"is_error"`
}

func nativeContentBlocks(raw json.RawMessage) []nativeContent {
	var text string
	if len(raw) > 0 && raw[0] == '"' && json.Unmarshal(raw, &text) == nil {
		return []nativeContent{{Kind: "text", Text: text}}
	}
	var blocks []nativeContent
	if json.Unmarshal(raw, &blocks) != nil {
		return nil
	}
	return blocks
}

func nativeContentText(blocks []nativeContent) string {
	var text strings.Builder
	for _, block := range blocks {
		if block.Kind != "text" || block.Text == "" {
			continue
		}
		if text.Len() != 0 {
			text.WriteByte('\n')
		}
		text.WriteString(block.Text)
	}
	return text.String()
}

func (r nativeTranscriptRecord) prompt(blocks []nativeContent) string {
	if r.Kind != "user" || r.Meta || r.Summary || len(r.ToolResult) != 0 && string(r.ToolResult) != "null" {
		return ""
	}
	for _, block := range blocks {
		if block.Kind == "tool_result" {
			return ""
		}
	}
	text := nativeContentText(blocks)
	if strings.HasPrefix(text, "<local-command-") || strings.HasPrefix(text, "<command-name>") ||
		strings.HasPrefix(text, "[Request interrupted by user") || strings.HasPrefix(text, "<bash-input>") ||
		strings.HasPrefix(text, "<bash-stdout>") || strings.HasPrefix(text, "<bash-stderr>") {
		return ""
	}
	return text
}
