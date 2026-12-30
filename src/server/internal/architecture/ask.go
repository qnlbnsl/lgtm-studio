package architecture

import (
	"context"
	"errors"
	"strings"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"

	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// reference writes one selected item so that the agent can read it and look it up.
func reference(entry *built, itemID string) string {
	id, known := entry.reader.Resolve(itemID)
	if !known {
		return cleanSentence(itemID, 200) + " (not on the selected graph)"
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
// runs on the runner of the selected graph's checkout, and its answer arrives on WatchArchitecture.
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
	entry, err := s.selectedGraph(ctx, repositoryID, msg.GetGraphId())
	if err != nil {
		return nil, publicError(err)
	}
	if entry.row.blueprint {
		return nil, blueprintError(errBlueprintNoAsk)
	}
	machineID := entry.row.machineID
	if !s.online(machineID) {
		return nil, s.offlineQuestion(ctx, entry.row)
	}
	var references []string
	for _, itemID := range msg.GetItemIds() {
		references = append(references, reference(entry, itemID))
	}
	question := questionMessage(text, references)

	reply, err := s.writeOnce(ctx, req.Header(), lgtmv1connect.ArchitectureServiceAskArchitectureProcedure, msg,
		func(ctx context.Context, tx *store.Tx) ([]byte, error) {
			repo, err := s.lockForAgent(ctx, tx, repositoryID, machineID)
			if err != nil {
				return nil, err
			}
			// A planning conversation reads a provisional graph. Never redirect it
			// or queue an unrelated question behind its planning turn.
			if job, running, err := runningJob(ctx, tx, repositoryID); err != nil {
				return nil, err
			} else if running && job.useAgent {
				return nil, errPlanning
			}
			row, err := readGraph(ctx, tx, entry.row.id)
			if err != nil {
				return nil, err
			}
			if !row.hasScan {
				return nil, errSummaryOnly
			}
			latest, _, err := newestGraph(ctx, tx, repositoryID)
			if err != nil {
				return nil, err
			}
			sameGraph := repo.questionGraphID == row.id || (repo.questionGraphID == "" && latest.id == row.id)
			choice := AgentChoice{
				RunnerID: machineID, Harness: msg.GetHarness(), SignInID: msg.GetSignInId(),
				ModelID: msg.GetModelId(), EffortID: msg.GetEffortId(),
			}
			if repo.chatID != "" && repo.runnerID == machineID && sameGraph {
				err := tx.Savepoint(ctx, func(child *store.Tx) error { return chats.Send(ctx, child, repo.chatID, question) })
				switch {
				case err == nil:
					if err := bindQuestion(ctx, tx, repositoryID, row.id); err != nil {
						return nil, err
					}
					return proto.Marshal(&lgtmv1.AskArchitectureResponse{ChatId: repo.chatID, AgentId: repo.agentID})
				case !errors.Is(err, ErrNoConversation):
					return nil, err
				}
			} else if repo.chatID != "" && choice.Harness == "" {
				// A new conversation isolates the selected snapshot from earlier turns.
				choice = repo.choice()
				choice.RunnerID = machineID
			}
			if err := s.checkAvailable(ctx, tx, repo); err != nil {
				return nil, err
			}
			if !supportedHarness(choice.Harness) || choice.SignInID == "" {
				return nil, errChoice
			}
			if latest.id != row.id {
				question = "Answer from the earlier saved graph. The live checkout may differ.\n" + question
			}
			conversation, err := chats.Start(ctx, tx, repositoryID, choice, conversationTitle, questionOpening(question))
			if err != nil {
				return nil, err
			}
			if conversation.ChatID == "" || conversation.AgentID == "" {
				return nil, errAgentStart
			}
			if err := saveConversation(ctx, tx, repositoryID, conversation, choice, row.id); err != nil {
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

// offlineQuestion refuses a question while the runner of the graph's checkout is offline, and
// names that runner. The dedicated agent runs on that runner, and only that runner may read the
// checkout's source, so no other runner answers in its place. The refusal reads the current name
// of the runner and falls back to the name that the graph recorded at its scan. It calls no runner
// and starts no conversation. The proposal of 2026-12-18 in the specification describes how an
// answer from the saved graph alone could work instead.
func (s *Service) offlineQuestion(ctx context.Context, row graphRow) error {
	name := row.machineName
	err := s.store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		var current string
		err := tx.QueryRow(ctx, `SELECT coalesce(nullif(name, ''), host_name, '') FROM machines WHERE id = $1`, row.machineID).Scan(&current)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err == nil && current != "" {
			name = current
		}
		return err
	})
	if err != nil {
		return publicError(errRead)
	}
	return refuse(connect.CodeUnavailable, offlineQuestionSentence(name))
}

// offlineQuestionSentence is the refusal of a question while the runner is offline. A runner
// without a name is called the runner that holds the checkout.
func offlineQuestionSentence(runnerName string) string {
	name := cleanSentence(runnerName, 120)
	if name == "" {
		return "The runner that holds the checkout is offline, so the Architecture agent cannot answer."
	}
	return "The runner " + name + " is offline, so the Architecture agent cannot answer."
}
