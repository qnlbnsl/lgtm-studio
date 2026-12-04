package runner

// The two shapes of a session's choices (stage 2, part 7, rule 4).
//
// The pinned Claude Code and Codex adapters answer session/new, session/resume and session/load with
// configOptions, and change an option with session/set_config_option. The older shape of the Agent
// Client Protocol (ACP), which the pinned Cursor adapter can speak, answers with modes and models instead, and
// changes them with session/set_mode and a method of its own for a change of model. The client reads
// configOptions when the answer holds them. Otherwise it reads modes as the choice mode and models as
// the choice model, with no efforts. The session keeps both shapes as configuration options, so that
// the description, the configuration of a start, a change of level and a change of model read them
// the same way; only the method of a change differs.

const (
	acpSetModeMethod  = "session/set_mode"
	acpSetModelMethod = "session/set_model"
	// The identifiers of the two options that the client makes from the older shape. They are never
	// sent: a change of the older shape names the mode or the model itself.
	acpOlderModeOption  = "mode"
	acpOlderModelOption = "model"
)

// acpOpenedChoices is the part of an answer of session/new, session/resume or session/load that
// holds the session's choices, in either shape.
type acpOpenedChoices struct {
	Config []acpConfig     `json:"configOptions"`
	Modes  *acpOlderModes  `json:"modes"`
	Models *acpOlderModels `json:"models"`
}

type acpOlderModes struct {
	Current   string `json:"currentModeId"`
	Available []struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	} `json:"availableModes"`
}

type acpOlderModels struct {
	Current   string `json:"currentModelId"`
	Available []struct {
		ID   string `json:"modelId"`
		Name string `json:"name"`
	} `json:"availableModels"`
}

// choices returns the session's configuration options, and whether they come from the older shape.
// An answer that holds configOptions is read from them, even when it also holds the older shape.
func (o acpOpenedChoices) choices() ([]acpConfig, bool) {
	if o.Config != nil || o.Modes == nil && o.Models == nil {
		return o.Config, false
	}
	var config []acpConfig
	if o.Modes != nil {
		option := acpConfig{ID: acpOlderModeOption, Category: "mode", Type: "select", Current: o.Modes.Current, Options: []acpConfigChoice{}}
		for _, mode := range o.Modes.Available {
			option.Options = append(option.Options, acpConfigChoice{ID: mode.ID, Label: mode.Name})
		}
		config = append(config, option)
	}
	if o.Models != nil {
		option := acpConfig{ID: acpOlderModelOption, Category: "model", Type: "select", Current: o.Models.Current, Options: []acpConfigChoice{}}
		for _, model := range o.Models.Available {
			option.Options = append(option.Options, acpConfigChoice{ID: model.ID, Label: model.Name})
		}
		config = append(config, option)
	}
	return config, true
}

// choiceMethod reports whether the method changes a choice of the session. The adapter answers a
// choice that it cannot apply with an error and keeps the old value.
func (s *acpSession) choiceMethod(method string) bool {
	return method == acpSetConfigMethod || method == acpSetModeMethod || method == acpSetModelMethod ||
		method == harnessProfileOf(s.harness).modelMethod()
}

// choiceRequest returns the method and the parameters that set the session's option to the value.
// A session of the older shape sets its mode with session/set_mode and its model with the method of
// its profile. Every other option is set with session/set_config_option.
func (s *acpSession) choiceRequest(session, option, value string) (string, any) {
	if s.olderChoices {
		switch option {
		case acpOlderModeOption:
			return acpSetModeMethod, map[string]string{"sessionId": session, "modeId": value}
		case acpOlderModelOption:
			return harnessProfileOf(s.harness).modelMethod(), map[string]string{"sessionId": session, "modelId": value}
		}
	}
	return acpSetConfigMethod, map[string]string{"sessionId": session, "configId": option, "value": value}
}

// olderCurrent returns the current values after a change of the older shape that the harness
// accepted: its answer names no values, so the changed option holds the value, and the model keeps
// the one that the harness last confirmed. The older shape has no efforts.
func (s *acpSession) olderCurrent(option, value string) acpCurrentChoices {
	s.choices.mu.Lock()
	current := acpCurrentChoices{model: s.choices.current.model}
	s.choices.mu.Unlock()
	switch option {
	case acpOlderModeOption:
		current.mode = value
	case acpOlderModelOption:
		current.model = value
	}
	return current
}

// applyOlderChoice records a change of the older shape that the harness accepted in the session's
// configuration options.
func (s *acpSession) applyOlderChoice(option, value string) {
	for i := range s.config {
		if s.config[i].ID == option {
			s.config[i].Current = value
		}
	}
}
