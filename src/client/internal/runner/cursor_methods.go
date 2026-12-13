package runner

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/registryhome"
)

const cursorSessionLimit = 32768

var cursorSessionsMu sync.Mutex

// CursorSessionSecrets reads the credentials that the pinned file-backed store can hold.
// The filter also uses it on the owner's file, which may only point to an operating system keyring.
func CursorSessionSecrets(document []byte) (values []string, valid bool) {
	if len(document) == 0 || len(document) > cursorSessionLimit {
		return nil, false
	}
	var auth *struct {
		AccessToken, RefreshToken, APIKey, DPoPKey, GivenTokenDigest string
		BedrockCredentials                                           struct {
			AccessKey, SecretKey, SessionToken string
		}
		SignedOut bool
	}
	if json.Unmarshal(document, &auth) != nil || auth == nil {
		return nil, false
	}
	values = []string{auth.AccessToken, auth.RefreshToken, auth.APIKey, auth.DPoPKey, auth.GivenTokenDigest,
		auth.BedrockCredentials.AccessKey, auth.BedrockCredentials.SecretKey, auth.BedrockCredentials.SessionToken}
	return values, !auth.SignedOut && auth.AccessToken != ""
}

func cursorSessionRoot(state string) string {
	return filepath.Join(state, codexSignInsName, cursorHarness)
}

func cursorCredentials(home string) string {
	if runtime.GOOS == "linux" {
		return filepath.Join(home, "xdg", cursorHarness)
	}
	return filepath.Join(home, ".cursor")
}

func cursorSessionPath(folder string) string {
	return filepath.Join(folder, "credentials", codexAuthName)
}

func cacheCursorSession(state, id string, response *linkv1.GetSignInResponse) (string, error) {
	document := profileSession(cursorHarness, response.GetSessionDocument())
	if _, valid := CursorSessionSecrets(document); !valid || !validSignInID(id) || response.GetRevision() == 0 {
		return "", acpSignedOut
	}
	cursorSessionsMu.Lock()
	defer cursorSessionsMu.Unlock()
	folder, err := signInHome(state, cursorHarness, id)
	if err != nil {
		return "", acpSetupFailed
	}
	if _, err := privateHarnessFolder(filepath.Dir(cursorSessionPath(folder))); err != nil {
		return "", acpSetupFailed
	}
	record, recorded := readCodexSessionRecord(folder)
	// Never label a newer cached registry login with an older reply's revision.
	if recorded && response.GetRevision() < record.revision {
		if _, registry := registryhome.Decode(response.GetSessionDocument()); registry {
			return "", acpSetupFailed
		}
	}
	if local, err := readPrivateFile(cursorSessionPath(folder), cursorSessionLimit); err == nil &&
		cursorSessionValid(local) && recorded && response.GetRevision() <= record.revision {
		return filepath.Dir(cursorSessionPath(folder)), nil
	}
	if err := writeCursorSession(folder, document, response.GetRevision()); err != nil {
		return "", acpSetupFailed
	}
	return filepath.Dir(cursorSessionPath(folder)), nil
}

func writeCursorSession(folder string, document []byte, revision uint64) error {
	if err := writePrivateFile(filepath.Dir(cursorSessionPath(folder)), codexAuthName, document); err != nil {
		return err
	}
	return writeCodexSessionRecord(folder, codexSessionRecord{revision: revision, digest: sha256.Sum256(document)})
}

// Cursor replaces auth.json by renaming a temporary file. Linking its containing directory keeps
// both the original read and that replacement in the machine's credential store.
func prepareCursorHome(home, session string) error {
	path := cursorCredentials(home)
	if runtime.GOOS == "linux" {
		if _, err := privateHarnessFolder(filepath.Dir(path)); err != nil {
			return err
		}
	}
	info, err := os.Lstat(path)
	switch {
	case errors.Is(err, os.ErrNotExist):
	case err != nil:
		return err
	case info.Mode()&os.ModeSymlink != 0:
		if target, err := os.Readlink(path); err == nil && target == session {
			return nil
		}
		if err := os.Remove(path); err != nil {
			return err
		}
	case info.IsDir():
		if _, err := privateHarnessFolder(path); err != nil {
			return err
		}
		if session == "" {
			// A launch without a server-held session must not pick up credentials from a prior turn.
			if err := os.Remove(filepath.Join(path, codexAuthName)); err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
			return nil
		}
		if err := os.RemoveAll(path); err != nil {
			return err
		}
	default:
		return errHarnessHome
	}
	if session != "" {
		return os.Symlink(session, path)
	}
	_, err = privateHarnessFolder(path)
	return err
}

func (r *Runner) watchCursorSessions() {
	ticker := time.NewTicker(codexSessionInterval)
	defer ticker.Stop()
	for {
		select {
		case <-r.ctx.Done():
			return
		case <-ticker.C:
			entries, err := os.ReadDir(cursorSessionRoot(r.opts.StateDir))
			if err != nil {
				continue
			}
			for _, entry := range entries {
				if r.ctx.Err() != nil {
					return
				}
				if entry.IsDir() && validSignInID(entry.Name()) {
					r.renewCursorSession(r.ctx, entry.Name())
				}
			}
		}
	}
}

func (r *Runner) renewCursorSession(ctx context.Context, id string) {
	cursorSessionsMu.Lock()
	defer cursorSessionsMu.Unlock()
	folder := filepath.Join(cursorSessionRoot(r.opts.StateDir), id)
	record, ok := readCodexSessionRecord(folder)
	if !ok {
		return
	}
	document, err := readPrivateFile(cursorSessionPath(folder), cursorSessionLimit)
	digest := sha256.Sum256(document)
	if err != nil || digest == record.digest {
		return
	}
	secrets, ok := CursorSessionSecrets(document)
	if !ok {
		return
	}
	store := r.opts.SignInStore
	store.MaskSignIn(secrets...)
	response, err := publishProfileSession(ctx, r.opts.SignIns, store, cursorHarness, id, record.revision, document)
	switch {
	case err != nil:
		return
	case response.GetStored():
		_ = writeCodexSessionRecord(folder, codexSessionRecord{revision: response.GetRevision(), digest: digest})
	case response.GetRevision() > record.revision:
		newer, err := r.opts.SignIns.GetSignIn(ctx, id)
		if err == nil && newer.GetRevision() > record.revision {
			if data := profileSession(cursorHarness, newer.GetSessionDocument()); cursorSessionValid(data) {
				_ = writeCursorSession(folder, data, newer.GetRevision())
			}
		}
	}
}

func cursorSessionValid(document []byte) bool {
	_, valid := CursorSessionSecrets(document)
	return valid
}

func (c *signInConversation) runCursor(ctx context.Context, home string) linkv1.SignInOutcome {
	pieces := c.startIO(ctx)
	stream := c.runner.opts.Filter.NewText()
	poll := time.NewTicker(200 * time.Millisecond)
	defer poll.Stop()
	closed := false
	for {
		document, err := readPrivateFile(filepath.Join(cursorCredentials(home), codexAuthName), cursorSessionLimit)
		if err == nil {
			if secrets, valid := CursorSessionSecrets(document); valid {
				c.runner.opts.SignInStore.MaskSignIn(secrets...)
				c.relay.send(ctx, stream.Flush())
				return c.storeCursorDocument(ctx, document)
			}
		}
		if closed {
			c.relay.send(ctx, stream.Flush())
			return linkv1.SignInOutcome_SIGN_IN_OUTCOME_OTHER
		}
		select {
		case <-ctx.Done():
			return linkv1.SignInOutcome_SIGN_IN_OUTCOME_OTHER
		case <-poll.C:
		case piece, open := <-pieces:
			if !open {
				// The terminal can close after the last poll and before the file is read.
				closed = true
				continue
			}
			c.relay.send(ctx, stream.Push(piece))
		}
	}
}

func (c *signInConversation) storeCursorDocument(ctx context.Context, document []byte) linkv1.SignInOutcome {
	attempt := c.request.GetAttemptId()
	id := c.request.GetSignInId()
	response, err := c.runner.opts.SignInStore.PutSignIn(ctx, &linkv1.PutSignInRequest{
		SignInId: id, AttemptId: &attempt,
		Document: &linkv1.PutSignInRequest_SessionDocument{SessionDocument: document},
	})
	if err != nil || !response.GetStored() {
		return linkv1.SignInOutcome_SIGN_IN_OUTCOME_OTHER
	}
	_, _ = cacheCursorSession(c.runner.opts.StateDir, id, &linkv1.GetSignInResponse{
		Revision: response.GetRevision(),
		Material: &linkv1.GetSignInResponse_SessionDocument{SessionDocument: document},
	})
	return linkv1.SignInOutcome_SIGN_IN_OUTCOME_SIGNED_IN
}

const (
	cursorAskQuestion = "cursor/ask_question"
	cursorCreatePlan  = "cursor/create_plan"
)

type cursorQuestionParams struct {
	SessionID, ToolCallID, Title, Name, Plan string
	Questions                                []struct {
		ID, Prompt    string
		AllowMultiple bool
		Options       []struct{ ID, Label string }
	}
}

func (p cursorQuestionParams) elicitation(method, currentSession string) acpElicitation {
	request := acpElicitation{session: p.SessionID, toolCallID: p.ToolCallID, message: p.Title,
		mode: "form", schemaType: "object", extension: method}
	if request.session == "" {
		// Cursor sends a tool call identifier and no session identifier. Only the current proven
		// turn can hold this request.
		request.session = currentSession
	}
	if len(request.toolCallID) > questionKeyLimit {
		request.unknown = true
		return request
	}
	if method == cursorCreatePlan {
		if p.Plan == "" {
			request.unknown = true
			return request
		}
		request.message = p.Name
		request.fields = []elicitationField{{
			key: "plan", kind: "string", title: p.Plan, choices: true,
			options: []elicitationOption{{value: "accepted", title: "Accept plan"}, {value: "rejected", title: "Reject plan"}},
		}}
		return request
	}
	if len(p.Questions) > questionCount {
		request.unknown = true
		return request
	}
	seen := map[string]bool{}
	for _, question := range p.Questions {
		if !acpIdentifier(question.ID, questionKeyLimit) || seen[question.ID] ||
			question.Prompt == "" || len(question.Options) == 0 || len(question.Options) > questionOptionCount {
			request.unknown = true
			return request
		}
		seen[question.ID] = true
		field := elicitationField{key: question.ID, title: question.Prompt, kind: "string", choices: true}
		if question.AllowMultiple {
			field.kind = "array"
		}
		choices := map[string]bool{}
		for _, option := range question.Options {
			if !acpIdentifier(option.ID, questionValueLimit) || choices[option.ID] {
				request.unknown = true
				return request
			}
			choices[option.ID] = true
			field.options = append(field.options, elicitationOption{value: option.ID, title: option.Label})
		}
		request.fields = append(request.fields, field)
	}
	return request
}

func (s *acpSession) readCursorQuestion(ctx context.Context, reader *bufio.Reader, pending *acpPending, method string) error {
	d := acpDecoder{ctx: ctx, reader: reader, sink: &s.controlCredit, skipRecording: true}
	var version string
	var id json.RawMessage
	var params cursorQuestionParams
	var valid bool
	err := acpReadFields(&d, 0, func(key string) (bool, error) {
		switch key {
		case "jsonrpc":
			return true, d.discriminator(&version, 3)
		case "id":
			return true, acpReadScalar(&d, 1, func(raw []byte) error {
				id = bytes.Clone(raw)
				return nil
			})
		case "params":
			return true, acpReadValue(&d, 1, func(raw []byte) error {
				valid = json.Unmarshal(raw, &params) == nil
				return nil
			})
		}
		return false, nil
	})
	if err != nil || version != "2.0" || acpFrameEnd(&d) != nil {
		return errACPFrame
	}
	if !validACPRequestID(id) {
		return nil
	}
	s.mu.Lock()
	session := s.id
	active := pending != nil && s.pending == pending && pending.turn != nil && pending.proved && !pending.cancelled
	s.mu.Unlock()
	request := params.elicitation(method, session)
	request.id = id
	if active && valid && s.holdQuestion(ctx, pending, &request) {
		return nil
	}
	outcome := "cancelled"
	if active && request.session == session {
		outcome = cursorSkipped(method)
	}
	ctx, cancel := context.WithTimeout(ctx, cancelGrace)
	defer cancel()
	return s.readerWrite(ctx, func() any {
		return map[string]any{"jsonrpc": "2.0", "id": id, "result": cursorOutcome(outcome)}
	})
}

func cursorSkipped(method string) string {
	if method == cursorCreatePlan {
		return "rejected"
	}
	return "skipped"
}

func cursorOutcome(outcome string) map[string]any {
	return map[string]any{"outcome": map[string]any{"outcome": outcome}}
}

func (h *heldQuestion) cursorAnswer(answer *linkv1.AnswerRequest) (map[string]any, bool) {
	skipped := cursorOutcome(cursorSkipped(h.extension))
	if answer.GetDecision() == linkv1.RequestDecision_REQUEST_DECISION_DENY {
		return skipped, true
	}
	content, offered := h.content(answer.GetAnswers())
	if !offered || len(content) == 0 {
		return skipped, offered
	}
	if h.extension == cursorCreatePlan {
		pick, ok := content["plan"].(string)
		if !ok {
			return skipped, false
		}
		return cursorOutcome(pick), true
	}
	type selection struct {
		QuestionID        string   `json:"questionId"`
		SelectedOptionIDs []string `json:"selectedOptionIds"`
	}
	var selections []selection
	for _, field := range h.fields {
		switch picked := content[field.key].(type) {
		case string:
			selections = append(selections, selection{field.key, []string{picked}})
		case []string:
			selections = append(selections, selection{field.key, picked})
		}
	}
	return map[string]any{"outcome": map[string]any{"outcome": "answered", "answers": selections}}, true
}
