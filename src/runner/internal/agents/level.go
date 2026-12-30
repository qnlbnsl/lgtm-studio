package agents

import (
	"bufio"
	"context"
	"encoding/json"
	"slices"
	"sync"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"google.golang.org/protobuf/proto"
)

// The runner sets the mode of a living session to a new level when the command SetLevel arrives,
// and it sets back a mode above the agent's level that the session reports. The permissions design
// of 2026-12-01 describes both in "The level of a living agent" and in "A worker never gets more
// than its lead".
const (
	acpSetConfigMethod = "session/set_config_option"
	// acpModeSetBackMethod names the record of the note "mode set back" in a turn's output. No
	// adapter sends a frame with this method.
	acpModeSetBackMethod = "_lgtm/modeSetBack"
	// levelAnswerLimit bounds the wait for the adapter's answer to one change of the mode.
	levelAnswerLimit = 30 * time.Second
)

// acpLevels holds the agent's level and the session's option of the mode that carries it. Its own
// lock guards it. A caller that also holds acpSession.mu takes that lock first.
type acpLevels struct {
	mu sync.Mutex
	// configured says that the session's configuration applied the mode of level. option is the
	// identifier of the session's mode option, and modes are the modes that it offered then.
	configured bool
	option     string
	modes      []string
	// level is the level whose mode the adapter confirmed. target is the level whose mode a change
	// waits on, or the unspecified level. The adapter can report the new mode before it answers.
	level, target linkv1.PermissionLevel
	// call is the change of the mode that waits for the adapter's answer.
	call *acpLevelCall
	// lane lets one change of the mode run at a time.
	lane chan struct{}
	// settingBack says that a setting back of the mode runs, and again that the session reported
	// a mode above the level while it ran.
	settingBack, again bool
}

// acpLevelCall is one request session/set_config_option, or a change of the older shape of choices,
// that waits for its answer beside a running prompt.
type acpLevelCall struct {
	id    uint64
	reply chan acpLevelReply
}

// acpLevelReply is the adapter's answer to a change of a configuration option: an error code, or
// the current values of the mode, model and effort options in the result.
type acpLevelReply struct {
	code    int
	current acpCurrentChoices
	config  []acpConfig
}

// acpCurrentChoices holds the current values of the session's mode, model and effort options, as
// the first select option of each category names them.
type acpCurrentChoices struct {
	mode, model, effort string
}

// configure records the level that the session's configuration applied, and its mode option.
func (l *acpLevels) configure(level linkv1.PermissionLevel, option acpConfig) {
	var modes []string
	option.choices(func(choice acpConfigChoice) bool {
		modes = append(modes, choice.ID)
		return false
	})
	l.mu.Lock()
	defer l.mu.Unlock()
	l.configured, l.option, l.modes = true, option.ID, modes
	l.level, l.target = level, linkv1.PermissionLevel_PERMISSION_LEVEL_UNSPECIFIED
}

// enter waits for the lane of mode changes. The returned function leaves it.
func (l *acpLevels) enter(ctx context.Context, done <-chan struct{}) (func(), bool) {
	l.mu.Lock()
	if l.lane == nil {
		l.lane = make(chan struct{}, 1)
	}
	lane := l.lane
	l.mu.Unlock()
	select {
	case lane <- struct{}{}:
		return func() { <-lane }, true
	case <-ctx.Done():
		return nil, false
	case <-done:
		return nil, false
	}
}

// chatMode is the mode of Claude Code in a global chat, which always has the level Read only.
// Its plan mode tells the model to change nothing. The model then refuses the start's own tools, so
// the agents of the Architecture map read their items and saved no description. The mode adds no
// protection there: a global chat has none of the harness's own tools and an empty read-only folder,
// the start names the only tools that it has, and answerPermission refuses every other request.
const chatMode = "default"

func (s *acpSession) claudeChat() bool {
	profile := harnessProfileOf(s.harness)
	return s.setup.globalChat && profile != nil && profile.name == claudeHarness
}

// levelMode returns the mode that the session has at the level.
func (s *acpSession) levelMode(level linkv1.PermissionLevel) string {
	if level == linkv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY && s.claudeChat() {
		return chatMode
	}
	return harnessPermissionMode(s.harness, level)
}

// modeLevel returns the level of a mode that the session reports.
func (s *acpSession) modeLevel(mode string) linkv1.PermissionLevel {
	if mode == chatMode && s.claudeChat() {
		return linkv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY
	}
	return harnessModeLevel(s.harness, mode)
}

// setLevel sets the session's mode to the mode of the level, during a turn as well as between
// turns. It reports true once the adapter confirmed the mode. A lowering bounds the choices of a
// request to change the mode at once, and a raising widens them only after the confirmation.
func (s *acpSession) setLevel(ctx context.Context, level linkv1.PermissionLevel) bool {
	if s.setup.globalChat && level != linkv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY {
		return false
	}
	// The server stops a session that cannot safely lower its level. A
	// later start receives a new Seatbelt profile for the requested level.
	if fixed := s.setup.fixedCodexLevel; fixed != 0 && codexSeatbeltPolicy(fixed) != codexSeatbeltPolicy(level) {
		return false
	}
	mode := s.levelMode(level)
	if mode == "" || !s.safeKey(mode) {
		return false
	}
	leave, entered := s.levels.enter(ctx, s.done)
	if !entered {
		return false
	}
	defer leave()
	l := &s.levels
	l.mu.Lock()
	if !l.configured || !slices.Contains(l.modes, mode) {
		l.mu.Unlock()
		return false
	}
	option, applied := l.option, l.level
	l.target = level
	l.mu.Unlock()
	cursorSettingsChanged := s.harness == cursorHarness && s.setup.cursorHome != "" && level != applied
	if cursorSettingsChanged && writeCursorConfig(s.setup.cursorHome, s.setup.cursorServer, level) != nil {
		l.mu.Lock()
		l.target = linkv1.PermissionLevel_PERMISSION_LEVEL_UNSPECIFIED
		l.mu.Unlock()
		return false
	}
	if level < applied {
		s.requests.setLevel(level)
	}
	current, err := s.changeOption(ctx, option, mode)
	confirmed := err == nil && current.mode == mode
	if cursorSettingsChanged && !confirmed {
		_ = writeCursorConfig(s.setup.cursorHome, s.setup.cursorServer, applied)
	}
	l.mu.Lock()
	l.target = linkv1.PermissionLevel_PERMISSION_LEVEL_UNSPECIFIED
	if confirmed {
		l.level = level
	}
	l.mu.Unlock()
	if confirmed {
		s.requests.setLevel(level)
	}
	return confirmed
}

// changeOption asks the adapter to set a configuration option to the value, during a turn as well
// as between turns. It returns the current values of the answer. The caller holds the lane.
func (s *acpSession) changeOption(ctx context.Context, option, value string) (acpCurrentChoices, error) {
	call := &acpLevelCall{reply: make(chan acpLevelReply, 1)}
	defer s.clearLevelCall(call)
	err := s.withWriter(ctx, func() error {
		s.mu.Lock()
		select {
		case <-s.done:
			s.mu.Unlock()
			return acpSetupFailed
		default:
		}
		s.next++
		call.id = s.next
		s.levels.mu.Lock()
		s.levels.call = call
		s.levels.mu.Unlock()
		session := s.id
		s.mu.Unlock()
		method, params := s.choiceRequest(session, option, value)
		return s.write(ctx, acpRequest{Version: "2.0", ID: call.id, Method: method, Params: params})
	})
	if err != nil {
		return acpCurrentChoices{}, err
	}
	timer := time.NewTimer(levelAnswerLimit)
	defer timer.Stop()
	select {
	case reply := <-call.reply:
		if reply.code != 0 {
			return acpCurrentChoices{}, acpChoiceRefused
		}
		if s.olderChoices {
			// The older shape answers with no values (acp_choices.go).
			return s.olderCurrent(option, value), nil
		}
		if s.harness == antigravityHarness {
			s.recordAntigravityOptions(reply.config)
		}
		return reply.current, nil
	case <-s.done:
		return acpCurrentChoices{}, acpSetupFailed
	case <-timer.C:
		return acpCurrentChoices{}, context.DeadlineExceeded
	case <-ctx.Done():
		return acpCurrentChoices{}, ctx.Err()
	}
}

func (s *acpSession) clearLevelCall(call *acpLevelCall) {
	s.levels.mu.Lock()
	defer s.levels.mu.Unlock()
	if s.levels.call == call {
		s.levels.call = nil
	}
}

// readLevelReply reads the answer to the waiting change of the mode. It reports false, and reads
// nothing, when the frame at the front of reader is not that answer.
func (s *acpSession) readLevelReply(ctx context.Context, reader *bufio.Reader, method string) (bool, error) {
	if method != "" {
		return false, nil
	}
	l := &s.levels
	l.mu.Lock()
	call := l.call
	l.mu.Unlock()
	if call == nil || !acpPreviewReply(ctx, reader, call.id) {
		return false, nil
	}
	d := acpDecoder{ctx: ctx, reader: reader, sink: &s.controlCredit, skipRecording: true}
	var version string
	var reply acpLevelReply
	err := acpReadFields(&d, 0, func(key string) (bool, error) {
		switch key {
		case "jsonrpc":
			return true, d.discriminator(&version, 3)
		case "error":
			reply.code = -32603
			return true, acpReadFields(&d, 1, func(key string) (bool, error) {
				if key != "code" {
					return false, nil
				}
				return true, acpReadScalar(&d, 2, func(raw []byte) error {
					var code int
					if json.Unmarshal(raw, &code) == nil && code != 0 {
						reply.code = code
					}
					return nil
				})
			})
		case "result":
			return true, acpReadFields(&d, 1, func(key string) (bool, error) {
				if key != "configOptions" {
					return false, nil
				}
				if s.harness == antigravityHarness {
					config, err := readAntigravityOptions(&d, 2)
					reply.config = config
					reply.current = antigravityCurrentChoices(config)
					return true, err
				}
				current, err := readCurrentChoices(&d, 2)
				reply.current = current
				return true, err
			})
		}
		return false, nil
	})
	if err != nil || version != "2.0" || acpFrameEnd(&d) != nil {
		return true, errACPFrame
	}
	l.mu.Lock()
	if l.call == call {
		l.call = nil
		call.reply <- reply
	}
	l.mu.Unlock()
	return true, nil
}

// acpPreviewReply reports whether the frame at the front of reader answers the request with the
// identifier, without consuming it. Both pinned adapters write the identifier before the result.
// A result or an error before the identifier is looked past within the reader's buffer.
func acpPreviewReply(ctx context.Context, reader *bufio.Reader, id uint64) bool {
	d := acpDecoder{ctx: ctx, reader: &acpPreview{reader: reader}, skipRecording: true}
	if next, err := d.space(); err != nil || next != '{' {
		return false
	}
	seen, matched, answer := false, false, false
	_ = acpReadFields(&d, 0, func(key string) (bool, error) {
		switch key {
		case "id":
			seen = true
			err := acpReadScalar(&d, 1, func(raw []byte) error {
				matched = acpReplyID(raw, id)
				return nil
			})
			if err == nil && (answer || !matched) {
				err = errACPHeaderComplete
			}
			return true, err
		case "result", "error":
			answer = true
			if seen {
				return true, errACPHeaderComplete
			}
		case "method", "params":
			answer = false
			return true, errACPHeaderComplete
		}
		return false, nil
	})
	return matched && answer
}

// acpUpdateKind returns the kind of the session/update frame at the front of reader, or "" when
// its kind is not inside the reader's buffer. It consumes nothing.
func acpUpdateKind(ctx context.Context, reader *bufio.Reader) string {
	d := acpDecoder{ctx: ctx, reader: &acpPreview{reader: reader}, skipRecording: true}
	if next, err := d.space(); err != nil || next != '{' {
		return ""
	}
	var kind string
	_ = acpReadFields(&d, 0, func(key string) (bool, error) {
		if key != "params" {
			return false, nil
		}
		return true, acpReadFields(&d, 1, func(key string) (bool, error) {
			if key != "update" {
				return false, nil
			}
			return true, acpReadFields(&d, 2, func(key string) (bool, error) {
				if key != "sessionUpdate" {
					return false, nil
				}
				value, err := d.boundedString(128, false)
				if err == nil {
					kind = value
				}
				return true, errACPHeaderComplete
			})
		})
	})
	return kind
}

// readModeUpdate reads an update of the session's own mode: current_mode_update, which the pinned
// Claude Code adapter 0.113.0 sends, or config_option_update, which both pinned adapters send and
// which is the only report of the Codex adapter 2.12.1. A mode above the agent's level is set
// back, and a turn that runs gets the note "mode set back". It reports false, and reads nothing,
// for an update of another kind. Neither kind is output of a turn.
func (s *acpSession) readModeUpdate(ctx context.Context, reader *bufio.Reader, pending *acpPending) (bool, error) {
	switch acpUpdateKind(ctx, reader) {
	case "current_mode_update", "config_option_update":
	default:
		return false, nil
	}
	d := acpDecoder{ctx: ctx, reader: reader, sink: &s.controlCredit, skipRecording: true}
	var version, mode string
	var sawConfig bool
	var reported acpCurrentChoices
	var config []acpConfig
	err := acpReadFields(&d, 0, func(key string) (bool, error) {
		switch key {
		case "jsonrpc":
			return true, d.discriminator(&version, 3)
		case "params":
			return true, acpReadFields(&d, 1, func(key string) (bool, error) {
				if key != "update" {
					return false, nil
				}
				return true, acpReadFields(&d, 2, func(key string) (bool, error) {
					switch key {
					case "currentModeId":
						value, err := readOptionalString(&d, 3, 128)
						if value != "" {
							mode = value
						}
						return true, err
					case "configOptions":
						sawConfig = true
						if s.harness == antigravityHarness {
							options, err := readAntigravityOptions(&d, 3)
							reported = antigravityCurrentChoices(options)
							config, mode = options, reported.mode
							return true, err
						}
						current, err := readCurrentChoices(&d, 3)
						reported = current
						if current.mode != "" {
							mode = current.mode
						}
						return true, err
					}
					return false, nil
				})
			})
		}
		return false, nil
	})
	if err != nil || version != "2.0" || acpFrameEnd(&d) != nil {
		return true, errACPFrame
	}
	if s.harness == antigravityHarness {
		s.recordAntigravityOptions(config)
	}
	if sawConfig {
		if reported.model != "" || reported.effort != "" {
			s.recordChoices(reported)
		}
		if err := s.recordGovernedChoices(reported); err != nil {
			return true, err
		}
	}
	return true, s.judgeMode(mode, pending)
}

// judgeMode sets back a reported mode above the agent's level, and a mode that no level maps to.
// While a change of the level waits, the level that it sets counts as well.
func (s *acpSession) judgeMode(mode string, pending *acpPending) error {
	if mode == "" {
		return nil
	}
	l := &s.levels
	l.mu.Lock()
	configured, ceiling := l.configured, max(l.level, l.target)
	l.mu.Unlock()
	if !configured {
		return nil
	}
	if level := s.modeLevel(mode); level != linkv1.PermissionLevel_PERMISSION_LEVEL_UNSPECIFIED && level <= ceiling {
		return nil
	}
	l.mu.Lock()
	running := l.settingBack
	l.settingBack, l.again = true, running
	l.mu.Unlock()
	if !running {
		go s.setModeBack()
	}
	return s.noteModeSetBack(pending, mode)
}

// setModeBack sets the session's mode to the mode of the agent's level. It runs again when the
// session reported another mode above the level meanwhile.
func (s *acpSession) setModeBack() {
	l := &s.levels
	for {
		s.setModeBackOnce()
		l.mu.Lock()
		if !l.again {
			l.settingBack = false
			l.mu.Unlock()
			return
		}
		l.again = false
		l.mu.Unlock()
	}
}

func (s *acpSession) setModeBackOnce() {
	ctx, cancel := context.WithTimeout(context.Background(), levelAnswerLimit)
	defer cancel()
	leave, entered := s.levels.enter(ctx, s.done)
	if !entered {
		return
	}
	defer leave()
	l := &s.levels
	l.mu.Lock()
	option, level := l.option, l.level
	l.mu.Unlock()
	if mode := s.levelMode(level); mode != "" {
		_, _ = s.changeOption(ctx, option, mode)
	}
}

// noteModeSetBack leaves the note "mode set back" in the output of the running turn. Outside a
// proven turn no note can be numbered, and the mode is set back without one.
func (s *acpSession) noteModeSetBack(pending *acpPending, mode string) error {
	s.mu.Lock()
	active := pending != nil && pending.turn != nil && s.pending == pending && pending.proved && pending.output != nil
	session := s.id
	s.mu.Unlock()
	if !active {
		return nil
	}
	record, err := json.Marshal(map[string]any{
		"method": acpModeSetBackMethod,
		"params": map[string]string{"sessionId": session},
	})
	if err != nil {
		return errACPFrame
	}
	return pending.output.sink.recordWithTitles(record, acpVisibleTitles{permission: []byte(mode)})
}

// readCurrentChoices reads a list of configuration options and returns the current values of the
// first select option of the categories mode, model and thought_level, as selectConfig chooses
// them.
func readCurrentChoices(d *acpDecoder, depth int) (acpCurrentChoices, error) {
	var current acpCurrentChoices
	if next, err := d.peek(); err != nil || next != '[' {
		if err != nil {
			return current, err
		}
		return current, d.value(depth)
	}
	var found [3]bool
	err := acpReadArray(d, func() error {
		var category, kind, value string
		err := acpReadFields(d, depth+1, func(key string) (bool, error) {
			var err error
			switch key {
			case "category":
				category, err = readOptionalString(d, depth+2, 64)
			case "type":
				kind, err = readOptionalString(d, depth+2, 64)
			case "currentValue":
				value, err = readOptionalString(d, depth+2, 128)
			default:
				return false, nil
			}
			return true, err
		})
		if err != nil || kind != "select" {
			return err
		}
		for i, slot := range []struct {
			category string
			value    *string
		}{{"mode", &current.mode}, {"model", &current.model}, {"thought_level", &current.effort}} {
			if category == slot.category && !found[i] {
				*slot.value, found[i] = value, true
			}
		}
		return nil
	})
	return current, err
}

// readOptionalString reads a string of at most limit bytes. A longer string and a value of another
// type give "".
func readOptionalString(d *acpDecoder, depth, limit int) (string, error) {
	next, err := d.peek()
	if err != nil {
		return "", err
	}
	if next != '"' {
		return "", d.value(depth)
	}
	return d.boundedString(limit, false)
}

// acpFrameEnd reads the line break that ends a frame.
func acpFrameEnd(d *acpDecoder) error {
	if next, err := d.space(); err != nil || next != '\n' {
		return errACPFrame
	}
	return d.expect('\n')
}

// admitSetLevel admits the command SetLevel. It is done once the adapter confirmed the mode of the
// level, and it fails when the start has no configured session or the adapter refused the mode.
func (r *Runner) admitSetLevel(request *linkv1.SetLevel, canStart func() bool) (action, error) {
	if !validTarget(request.GetAgentId(), request.GetStartId()) || !validLevel(request.GetLevel()) {
		return nil, errRunnerCommand
	}
	return r.action(func(ctx context.Context) (linkv1.CommandOutcome, error) {
		r.mu.Lock()
		if !allowed(canStart) {
			r.mu.Unlock()
			return actionExpired, nil
		}
		var session *acpSession
		l := r.leads[request.GetStartId()]
		if l != nil && l.agent == request.GetAgentId() && l.endReason == 0 {
			session = l.session
		}
		r.mu.Unlock()
		if session != nil && session.harness == antigravityHarness {
			if r.setAntigravityLevel(ctx, l, session, request.GetLevel()) {
				return actionDone, nil
			}
			return actionFailed, nil
		}
		if session == nil || !session.setLevel(ctx, request.GetLevel()) {
			return actionFailed, nil
		}
		return actionDone, nil
	}), nil
}

func validLevel(level linkv1.PermissionLevel) bool {
	return level >= linkv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY && level <= linkv1.PermissionLevel_PERMISSION_LEVEL_FULL_ACCESS
}

// keepStartLevel writes a level that a keeper's session applied into the start's saved request, so
// that a keeper that resumes the session after a handover applies the same level.
func (r *Runner) keepStartLevel(start string, level linkv1.PermissionLevel) error {
	request, err := r.readStartRequest(start)
	if err != nil {
		return err
	}
	if request.GetPermissionLevel() == level {
		return nil
	}
	request.PermissionLevel = level
	encoded, err := proto.MarshalOptions{Deterministic: true}.Marshal(request)
	if err != nil {
		return errGuardJournal
	}
	return r.writeStartRequest(start, encoded)
}
