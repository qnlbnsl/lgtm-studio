package architecture

import (
	"context"
	"errors"
	"strings"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// reference writes one selected item so that the agent can read it and look it up.
func reference(entry *built, itemID string) string {
	id, known := entry.reader.Resolve(itemID)
	if !known {
		return cleanSentence(itemID, 200) + " (not on the newest graph)"
	}
	line := clip(id, 300)
	if item, err := entry.reader.Item(id); err == nil && item.GetCard() != nil {
		card := item.GetCard()
		if label := cleanSentence(card.GetLabel(), 120); label != "" {
			line += " — " + label
		}
		if path := cleanSentence(card.GetPath(), 300); path != "" {
			line += " (" + path + ")"
		}
	}
	return line
}

// AskArchitecture sends a question of the person to the dedicated conversation of the repository.
// The first question starts the conversation with the account that the request names. The agent
// runs on the client of the newest graph's checkout, and its answer arrives on WatchArchitecture.
// The call starts no analysis: it is refused while the repository has no graph.
func (s *Service) AskArchitecture(ctx context.Context, req *connect.Request[lgtmv1.AskArchitectureRequest]) (*connect.Response[lgtmv1.AskArchitectureResponse], error) {
	msg := req.Msg
	repositoryID := msg.GetRepositoryId()
	text := strings.TrimSpace(msg.GetText())
	switch {
	case !validIdentifier(repositoryID), msg.GetGraphId() != "" && !validOwnID(msg.GetGraphId()),
		!validChoice(msg.GetHarness(), msg.GetSignInId(), msg.GetModelId(), msg.GetEffortId()):
		return nil, publicError(errInvalid)
	case text == "" || len(msg.GetText()) > maxAskBytes || !validText(text):
		return nil, publicError(errQuestion)
	case len(msg.GetItemIds()) > maxAskItems:
		return nil, publicError(refuse(connect.CodeInvalidArgument, "A question may name at most 12 items."))
	}
	for _, itemID := range msg.GetItemIds() {
		if !validItem(itemID) {
			return nil, publicError(errInvalid)
		}
	}
	chats := s.chats()
	if chats == nil {
		return nil, publicError(errNoAgents)
	}
	// The tools of the agent read the newest graph, so the selected items are named as it names them.
	entry, err := s.newestBuilt(ctx, repositoryID)
	if err != nil {
		return nil, publicError(err)
	}
	if msg.GetGraphId() != "" {
		err := s.store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
			row, err := readGraph(ctx, tx, msg.GetGraphId())
			if err == nil && row.repositoryID != repositoryID {
				err = errNoGraph
			}
			return err
		})
		if err != nil {
			return nil, publicError(err)
		}
	}
	machineID := entry.row.machineID
	if !s.online(machineID) {
		return nil, publicError(errClientOffline)
	}
	var references []string
	for _, itemID := range msg.GetItemIds() {
		references = append(references, reference(entry, itemID))
	}
	question := questionMessage(text, references)

	reply, err := s.writeOnce(ctx, req.Header(), lgtmv1connect.ArchitectureServiceAskArchitectureProcedure, msg,
		func(ctx context.Context, tx *store.Tx) ([]byte, error) {
			repo, err := lockRepo(ctx, tx, repositoryID)
			if err != nil {
				return nil, err
			}
			if repo.chatID != "" && repo.clientID == machineID {
				err := tx.Savepoint(ctx, func(child *store.Tx) error { return chats.Send(ctx, child, repo.chatID, question) })
				switch {
				case err == nil:
					// A new message of the person ends the refusal of plans after a cancelled job.
					if err := setDiscardPlans(ctx, tx, repositoryID, false); err != nil {
						return nil, err
					}
					return proto.Marshal(&lgtmv1.AskArchitectureResponse{ChatId: repo.chatID, AgentId: repo.agentID})
				case !errors.Is(err, ErrNoConversation):
					return nil, err
				}
			}
			// The repository has no conversation, the conversation is gone, or it lives on another
			// client than the checkout. A new one starts with the account of the request.
			if msg.GetHarness() == "" || msg.GetSignInId() == "" {
				return nil, errChoice
			}
			choice := AgentChoice{
				ClientID: machineID, Harness: msg.GetHarness(), SignInID: msg.GetSignInId(),
				ModelID: msg.GetModelId(), EffortID: msg.GetEffortId(),
			}
			conversation, err := chats.Start(ctx, tx, repositoryID, choice, conversationTitle, questionOpening(question))
			if err != nil {
				return nil, err
			}
			if conversation.ChatID == "" || conversation.AgentID == "" {
				return nil, errAgentStart
			}
			if err := saveConversation(ctx, tx, repositoryID, conversation, choice); err != nil {
				return nil, err
			}
			if err := changed(tx, repositoryID); err != nil {
				return nil, err
			}
			return proto.Marshal(&lgtmv1.AskArchitectureResponse{ChatId: conversation.ChatID, AgentId: conversation.AgentID})
		})
	if err != nil {
		if errors.Is(err, errAgentStart) {
			return nil, connect.NewError(connect.CodeUnavailable, errAgentStart)
		}
		return nil, publicError(err)
	}
	response := &lgtmv1.AskArchitectureResponse{}
	if err := proto.Unmarshal(reply, response); err != nil {
		return nil, publicError(errInvalid)
	}
	return connect.NewResponse(response), nil
}
