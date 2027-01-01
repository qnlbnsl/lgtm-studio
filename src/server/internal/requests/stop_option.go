package requests

import (
	"context"
	"slices"
	"strings"

	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// AgentStops checks an agent that a lead offers the owner to stop, and stops it when the owner chose
// that option. StopChoice returns the agent's name with its lead's, and StopChosen what the asking
// lead reads about the stop.
type AgentStops interface {
	StopChoice(ctx context.Context, tx *store.Tx, leadID, agentID string) (name string, err error)
	StopChosen(ctx context.Context, tx *store.Tx, leadID, agentID, name string) (told string, err error)
}

// SetAgentStops installs the stops of agents before the server serves.
func (s *Service) SetAgentStops(stops AgentStops) { s.stops = stops }

// stopLabel begins the label of an option that stops an agent. The name of the agent follows it.
const stopLabel = "Stop "

// stopOptions returns the options and the recommendation of a question as the owner sees them. The
// server writes the label of an option that stops an agent, so that it names the agent that stops.
func (s *Service) stopOptions(ctx context.Context, tx *store.Tx, agentID, role string, req *linkv1.AskOwnerRequest) ([]*linkv1.QuestionOption, *string, error) {
	options, recommendation := req.GetOptions(), req.Recommendation
	if !slices.ContainsFunc(options, func(o *linkv1.QuestionOption) bool { return o.GetStopAgentId() != "" }) {
		return options, recommendation, nil
	}
	if role != "lead" && role != "team_lead" {
		return nil, nil, askInvalid("Only a lead asks the owner to stop an agent. Tell your lead which agent has to stop.")
	}
	if req.GetGrant() != 0 || req.GetSameVendorReview() || req.ImportChoice != "" {
		return nil, nil, askInvalid("A question with stop_agent_id asks for no grant, no same_vendor_review and no import_choice. Ask for those separately.")
	}
	if s.stops == nil {
		return nil, nil, errInternal
	}
	shown := make([]*linkv1.QuestionOption, 0, len(options))
	asked, labels := map[string]bool{}, map[string]bool{}
	recommended := ""
	for _, option := range options {
		label := option.GetLabel()
		if option.GetStopAgentId() != "" {
			name, err := s.stops.StopChoice(ctx, tx, agentID, option.GetStopAgentId())
			if err != nil {
				return nil, nil, err
			}
			option = proto.CloneOf(option)
			option.Label = stopLabel + name
		}
		if asked[label] || labels[option.GetLabel()] {
			return nil, nil, askInvalid("Each option of a question with stop_agent_id needs a label of its own, and names an agent only once.")
		}
		asked[label], labels[option.GetLabel()] = true, true
		if recommendation != nil && *recommendation == label {
			recommended = option.GetLabel()
		}
		shown = append(shown, option)
	}
	// Accepting other words would read as a stop that did not happen.
	if recommendation != nil && recommended == "" {
		if !labels[*recommendation] {
			return nil, nil, askInvalid("The recommendation of a question with stop_agent_id must equal the label of one of its options.")
		}
		recommended = *recommendation
	}
	if recommendation != nil {
		recommendation = &recommended
	}
	return shown, recommendation, nil
}

// stopChosen stops each agent that the owner's answer names, and returns what the lead reads about
// it after the answer. Another option and the owner's own words stop nothing.
func (s *Service) stopChosen(ctx context.Context, tx *store.Tx, request stored, question *linkv1.QuestionAsked, msg *webv1.AnswerRequestRequest) (string, error) {
	if len(question.GetQuestions()) == 0 {
		return "", nil
	}
	options := question.GetQuestions()[0].GetOptions()
	var chosen []*linkv1.QuestionOption
	if msg.GetAccept() && request.recommendation != nil {
		for _, option := range options {
			if option.GetLabel() == *request.recommendation {
				chosen = append(chosen, option)
			}
		}
	}
	for _, answer := range msg.GetAnswers().GetAnswers() {
		for _, index := range answer.GetOptions() {
			if int(index) < len(options) {
				chosen = append(chosen, options[index])
			}
		}
	}
	var told strings.Builder
	for _, option := range chosen {
		if option.GetStopAgentId() == "" {
			continue
		}
		if s.stops == nil {
			return "", errInternal
		}
		text, err := s.stops.StopChosen(ctx, tx, request.agentID, option.GetStopAgentId(), strings.TrimPrefix(option.GetLabel(), stopLabel))
		if err != nil {
			return "", err
		}
		told.WriteString("\n" + text)
	}
	return told.String(), nil
}
