package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync"
)

// The stand-in's parts of the paired checks for the extras of a conversation (stage 2,
// part 8, docs/specs/2026-12-02-conversation-extras-design.md). Each part follows what item
// s2-extras-C1 confirmed on the pinned adapters, Claude Code 0.113.0 and Codex 2.12.1:
//
//   - session/set_config_option changes a living session between turns. A check can make the
//     stand-in refuse a value that its options offer: the marker file refuseOptionsMark of the start
//     holds a JSON list of values, and a change to one of them is answered with an error, as an
//     adapter answers a value that it cannot apply.
//   - usage_update carries used, the tokens of the conversation's context, and size, the model's
//     context window.
//   - compaction_update reports a compaction by its compactionId and status, for a client that
//     declares session.compaction. The summary rides on a completed update, and the stand-in sends it
//     too, so that a check can see that it is not shown.
//   - A prompt whose text is /compact runs the harness's own compaction as a turn.
//   - The journal keeps every block of the incoming prompt. The attachment reader uses
//     the additional directories from the recorded session opening.
//
// A turn's action reaches these parts as a call of the server extrasServer, as the permission
// checks do with their server. The call's tool names the step, and its result names a marker file
// that the stand-in writes once the step was sent.

const (
	// extrasServer is the server name with which a call action becomes a step of these checks.
	extrasServer = "stand-in-extras"
	// refuseOptionsMark is the marker file whose JSON list names the values that the stand-in
	// refuses in session/set_config_option.
	refuseOptionsMark = "refuse-options"
	// compactCommand is the compaction command of both pinned harnesses.
	compactCommand = "/compact"
	// compactSummary is the summary that a completed compaction of the stand-in carries.
	compactSummary = "stand-in compaction summary"
)

// extrasContext is the last reading of the context that the stand-in reported. One process plays
// one start, so one reading is enough.
var extrasContext struct {
	sync.Mutex
	used, size uint64
	compacted  int
}

// refusedOption reports whether a check made the stand-in refuse the value of a change.
func (s *standIn) refusedOption(message frame) bool {
	if s.cfg.Marks == "" {
		return false
	}
	data, err := os.ReadFile(s.cfg.Marks + refuseOptionsMark)
	if err != nil {
		return false
	}
	var refused []string
	var params struct {
		Value string `json:"value"`
	}
	if json.Unmarshal(data, &refused) != nil || json.Unmarshal(message.Params, &params) != nil {
		return false
	}
	return slices.Contains(refused, params.Value)
}

// extrasStep runs one step of these checks. It returns false when the turn ended or was cancelled.
//
//   - usage sends usage_update with the arguments used and size.
//   - compaction sends compaction_update with the arguments id and status. A completed update
//     carries the summary.
//   - read_attachment sends the digest of a file read from an additional directory.
func (s *standIn) extrasStep(current *turn, c call) bool {
	var sent bool
	switch c.Tool {
	case "usage":
		used, size := extrasNumber(c.Arguments["used"]), extrasNumber(c.Arguments["size"])
		sent = s.locked(current, func(session string) error { return s.usage(session, used, size) })
	case "compaction":
		id, _ := c.Arguments["id"].(string)
		status, _ := c.Arguments["status"].(string)
		sent = s.locked(current, func(session string) error { return s.compaction(session, id, status) })
	case "read_attachment":
		name, _ := c.Arguments["name"].(string)
		data, ok := s.readAttachment(name)
		text := fmt.Sprintf("Could not read %q through an additional directory.\n", name)
		if ok {
			text = fmt.Sprintf("Attachment digest %x.\n", sha256.Sum256(data))
		}
		sent = s.locked(current, func(session string) error { return s.chunk(session, text) })
	default:
		return true
	}
	if sent && c.Result != "" {
		_ = os.WriteFile(s.cfg.Marks+c.Result, nil, 0o600)
	}
	return sent
}

// readAttachment finds the named file in a message folder within the latest session's extra directories.
func (s *standIn) readAttachment(name string) ([]byte, bool) {
	if name == "." || !fs.ValidPath(name) || path.Base(name) != name || strings.ContainsAny(name, `*?[\`) {
		return nil, false
	}
	journal, err := os.ReadFile(s.cfg.Journal)
	if err != nil {
		return nil, false
	}
	for _, line := range slices.Backward(bytes.Split(journal, []byte{'\n'})) {
		var entry frame
		if json.Unmarshal(line, &entry) != nil {
			continue
		}
		switch entry.Method {
		case "session/new", "session/resume", "session/load":
			var params struct {
				Directories []string `json:"additionalDirectories"`
			}
			if json.Unmarshal(entry.Params, &params) == nil {
				for _, dir := range params.Directories {
					if data, err := readExtraAttachment(dir, name); err == nil {
						return data, true
					}
				}
			}
			return nil, false
		}
	}
	return nil, false
}

func readExtraAttachment(dir, name string) ([]byte, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	matches, err := fs.Glob(root.FS(), "*/"+name)
	if err != nil || len(matches) != 1 {
		return nil, fmt.Errorf("expected one attachment named %q", name)
	}
	return root.ReadFile(matches[0])
}

// usage sends usage_update in the shape of both pinned adapters, and remembers the reading.
func (s *standIn) usage(session string, used, size uint64) error {
	extrasContext.Lock()
	extrasContext.used, extrasContext.size = used, size
	extrasContext.Unlock()
	return s.update(session, object{{"sessionUpdate", "usage_update"}, {"used", used}, {"size", size}})
}

// compaction sends compaction_update. The pinned Claude Code adapter puts the summary on the
// first completed update; the stand-in puts it on each, which the runner reads no differently.
func (s *standIn) compaction(session, id, status string) error {
	update := object{{"sessionUpdate", "compaction_update"}, {"compactionId", id}, {"status", status}}
	if status == "completed" {
		update = append(update, field{"summary", compactSummary})
	}
	return s.update(session, update)
}

// compactActions are the actions of a prompt /compact that no turn of the configuration scripts:
// the compaction in progress, its completion sent twice as the adapters can repeat a terminal
// update, and a reading of the context with half the tokens of the last one.
func compactActions() []action {
	extrasContext.Lock()
	extrasContext.compacted++
	id := "stand-in-compaction-" + strconv.Itoa(extrasContext.compacted)
	used, size := extrasContext.used/2, extrasContext.size
	extrasContext.Unlock()
	if size == 0 {
		used, size = 1000, 200000
	}
	step := func(tool string, arguments map[string]any) action {
		return action{Call: &call{Server: extrasServer, Tool: tool, Arguments: arguments}}
	}
	return []action{
		step("compaction", map[string]any{"id": id, "status": "in_progress"}),
		step("compaction", map[string]any{"id": id, "status": "completed"}),
		step("compaction", map[string]any{"id": id, "status": "completed"}),
		step("usage", map[string]any{"used": used, "size": size}),
	}
}

// extrasNumber reads a whole number of a decoded JSON argument.
func extrasNumber(value any) uint64 {
	switch number := value.(type) {
	case float64:
		if number >= 0 {
			return uint64(number)
		}
	case uint64:
		return number
	}
	return 0
}
