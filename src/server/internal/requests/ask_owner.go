package requests

import (
	"context"
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/importscope"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// The tool ask_owner. Stage 2, part 9, sprint I.
//
// An agent asks the owner a question or a decision with a recommendation, its rationale, its
// references, the task that waits on it and the statement of the end result that it is about. A
// lead may also ask for a grant of its project. The request is a question of RequestService. The
// tool returns at once, so no runner holds the request: it stays open past the agent's turn, and
// the owner's answer reaches the agent as a message from the owner.

// The limits of ask_owner, as the contract states them.
const (
	maxAskQuestionBytes       = 2048
	maxAskHeaderBytes         = 128
	maxAskOptions             = 8
	maxAskOptionLabelBytes    = 256
	maxAskOptionDescription   = 1024
	maxAskRecommendationBytes = 1024
	maxAskRationaleBytes      = 4096
	maxAskReferences          = 16
	maxAskReferenceBytes      = 1024
)

// AgentMessageFunc queues the owner's answer for the asking agent in the write that
// closes the request. The caller holds the lock of the agent's machine.
type AgentMessageFunc func(ctx context.Context, tx *store.Tx, machineID, agentID, requestID, text string) error

// SetAgentMessages installs delivery for answers to tool requests before the server serves.
func (s *Service) SetAgentMessages(tell AgentMessageFunc) { s.tellAgent = tell }

func askRefusal(kind linkv1.ToolRefusalKind, sentence string) error {
	return &agents.WorkerRefusal{Kind: kind, Sentence: sentence}
}

func askInvalid(sentence string) error {
	return askRefusal(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST, sentence)
}

// cleanText reports whether a text is valid UTF-8 without NUL, within its limit.
func cleanText(text string, limit int) bool {
	return len(text) <= limit && utf8.ValidString(text) && !strings.ContainsRune(text, 0)
}

// checkAsk checks the fields of ask_owner that do not depend on the database.
func checkAsk(req *linkv1.AskOwnerRequest) error {
	switch {
	case strings.TrimSpace(req.GetQuestion()) == "" || !cleanText(req.GetQuestion(), maxAskQuestionBytes):
		return askInvalid("The question must be nonblank text of at most 2,048 bytes.")
	case !cleanText(req.GetHeader(), maxAskHeaderBytes):
		return askInvalid("The header must be text of at most 128 bytes.")
	case len(req.GetOptions()) > maxAskOptions:
		return askInvalid("A question has at most 8 options.")
	case req.Recommendation != nil && (strings.TrimSpace(req.GetRecommendation()) == "" ||
		!cleanText(req.GetRecommendation(), maxAskRecommendationBytes)):
		return askInvalid("A recommendation must be nonblank text of at most 1,024 bytes.")
	case req.Rationale != nil && !cleanText(req.GetRationale(), maxAskRationaleBytes):
		return askInvalid("A rationale must be text of at most 4,096 bytes.")
	case len(req.GetReferences()) > maxAskReferences:
		return askInvalid("A question has at most 16 references.")
	case req.Statement != nil && req.GetStatement() == 0:
		return askInvalid("No statement of the end result has that number.")
	}
	for _, option := range req.GetOptions() {
		if req.ImportChoice != "products" && len(option.GetComponentPaths()) > 0 {
			return askInvalid("Use component_paths only with the products checklist.")
		}
		if strings.TrimSpace(option.GetLabel()) == "" || !cleanText(option.GetLabel(), maxAskOptionLabelBytes) ||
			!cleanText(option.GetDescription(), maxAskOptionDescription) {
			return askInvalid("An option needs a nonblank label of at most 256 bytes and a description of at most 1,024 bytes.")
		}
	}
	for _, reference := range req.GetReferences() {
		if strings.TrimSpace(reference) == "" || !cleanText(reference, maxAskReferenceBytes) {
			return askInvalid("A reference must be nonblank text of at most 1,024 bytes.")
		}
	}
	if _, known := linkv1.LeadGrantKind_name[int32(req.GetGrant())]; !known {
		return askInvalid("The grant is not known.")
	}
	return nil
}

// AskOwner stores the question of the tool ask_owner as an open request of the owner, in Link's
// write, which holds the lock of the agent's machine, and returns its identifier at once.
func (s *Service) AskOwner(ctx context.Context, tx *store.Tx, machineID, agentID string, req *linkv1.AskOwnerRequest) (*linkv1.AskOwnerResult, error) {
	if err := checkAsk(req); err != nil {
		return nil, err
	}
	var projectID, role string
	var startID, runID *string
	var turn int64
	err := tx.QueryRow(ctx, `
SELECT project_id, role, start_id, run_id, coalesce(active_turn, last_turn) FROM agents WHERE id = $1 AND machine_id = $2`,
		agentID, machineID).Scan(&projectID, &role, &startID, &runID, &turn)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && (startID == nil || turn <= 0) {
		return nil, askRefusal(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_OTHER, "The agent was not found on this machine.")
	}
	if err != nil {
		return nil, err
	}

	// An import has one owner-facing lead, even with parallel teams.
	if role != "lead" {
		var importing bool
		if err := tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM projects WHERE id=$1 AND import_request_id IS NOT NULL)", projectID).Scan(&importing); err != nil {
			return nil, err
		}
		if importing {
			return nil, askInvalid("Only the import lead asks the owner. Use read_design_record for saved evidence. Report remaining blockers to the lead in your final answer or with post.")
		}
	}

	grant := webv1.LeadGrantKind(req.GetGrant())
	if grant != webv1.LeadGrantKind_LEAD_GRANT_KIND_UNSPECIFIED {
		if role != "lead" && role != "team_lead" {
			return nil, askInvalid("Only a lead asks for a grant of the project.")
		}
		state, err := projects.ReadLeadGrant(ctx, tx, projectID, grant)
		if err != nil {
			return nil, err
		}
		switch {
		case state.Setting == webv1.LeadGrantSetting_LEAD_GRANT_SETTING_DENIED:
			return nil, askRefusal(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_GRANT_DENIED, "The owner does not allow this in the project.")
		case state.Allows():
			return nil, askInvalid("The project already allows this, so it needs no grant.")
		}
	}

	var sprintID *string
	if req.TaskId != nil {
		var sprint string
		err := tx.QueryRow(ctx, "SELECT sprint_id FROM tasks WHERE id = $1 AND project_id = $2", req.GetTaskId(), projectID).Scan(&sprint)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, askRefusal(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_TASK_UNKNOWN, "No task of this project has that identifier.")
		}
		if err != nil {
			return nil, err
		}
		sprintID = &sprint
	}
	var statement *int32
	if req.Statement != nil {
		var held bool
		number := int32(min(req.GetStatement(), 1<<31-1))
		if err := tx.QueryRow(ctx, `
SELECT EXISTS (SELECT 1 FROM end_result_statements WHERE project_id = $1 AND number = $2 AND NOT removed)`,
			projectID, number).Scan(&held); err != nil {
			return nil, err
		}
		if !held {
			return nil, askInvalid("No statement of the end result has that number.")
		}
		statement = &number
	}

	question := &linkv1.QuestionAsked{Questions: []*linkv1.Question{{
		Header: req.GetHeader(), Text: req.GetQuestion(), Options: req.GetOptions(), Multiple: req.GetMultiple(),
		// The owner may always answer in words of their own.
		OwnText: true,
	}}}
	if req.ImportChoice != "" || len(req.ActiveProducts) > 0 {
		if err = importForm(ctx, tx, projectID, agentID, req, question); err != nil {
			return nil, err
		}
	}
	if len(req.ImportDeliverables) > 0 {
		if err = validateImportProposal(req); err != nil {
			return nil, err
		}
		inventory, err := importscope.Read(ctx, tx, agentID)
		if err != nil {
			return nil, err
		}
		items := inventory.Proposal(req.ImportDeliverables)
		if len(items) == 0 {
			return nil, askInvalid("Leave cleanup and excluded work out of the import. If no setup remains, finish the survey.")
		}
		if len(items) > 12 {
			return nil, askInvalid("Combine related deliverables so the proposal fits 12 items including design and mockup registration.")
		}
		question = importQuestion(items)
	}
	body, err := proto.Marshal(question)
	if err != nil {
		return nil, err
	}
	id, err := store.NewID()
	if err != nil {
		return nil, err
	}
	if len(req.ImportDeliverables) > 0 {
		if s.imports == nil {
			return nil, askInvalid("Import projects are not available on this server.")
		}
		if err := reserveImport(ctx, tx, projectID, agentID, id); err != nil {
			return nil, err
		}
	}
	if question.ImportChoice != "" {
		// A newly discovered decision invalidates any earlier final draft.
		if _, err = tx.Exec(ctx, "UPDATE projects SET import_scope_ready=false WHERE id=$1", projectID); err != nil {
			return nil, err
		}
		if _, err = tx.Exec(ctx, `INSERT INTO import_choices(project_id,kind,request_id) VALUES($1,$2,$3)
        ON CONFLICT(project_id,kind) DO UPDATE SET request_id=excluded.request_id`, projectID, question.ImportChoice, id); err != nil {
			return nil, err
		}
		if err := tx.RecordOnce(store.ChangeRef{Topic: "projects", Key: projectID, Change: store.Saved}); err != nil {
			return nil, err
		}
	}
	item, err := agents.AppendRequestItem(ctx, tx, agentID, turn, id)
	if err != nil {
		return nil, err
	}
	run := ""
	if runID != nil {
		run = *runID
	}
	references := req.GetReferences()
	if references == nil {
		references = []string{}
	}
	if _, err := tx.Exec(ctx, `
INSERT INTO requests (id, agent_id, project_id, machine_id, start_id, run_id, turn, number, thread_item,
    asked_at, kind, body, action, by_tool, recommendation, rationale, reference_links, task_id, sprint_id, statement, lead_grant)
VALUES ($1, $2, $3, $4, $5, $6, $7, 0, $8, transaction_timestamp(), $9, $10, 0, true, $11, $12, $13, $14, $15, $16, $17)`,
		id, agentID, projectID, machineID, *startID, run, turn, item, questionKind, body,
		req.Recommendation, req.Rationale, references, req.TaskId, sprintID, statement, int16(grant)); err != nil {
		return nil, err
	}
	return &linkv1.AskOwnerResult{RequestId: id}, recordRequest(ctx, tx, link.UseFeedRefresh(ctx), id)
}

// grantWords names what a grant lets a lead do.
func grantWords(grant webv1.LeadGrantKind) string {
	if grant == webv1.LeadGrantKind_LEAD_GRANT_KIND_START_WORK {
		return "start workers"
	}
	return "create sprints and teams"
}

// toolAnswerText is the message that tells an agent the owner's answer to its ask_owner.
func toolAnswerText(request stored, question *linkv1.QuestionAsked, msg *webv1.AnswerRequestRequest) string {
	questionText := ""
	if questions := question.GetQuestions(); len(questions) > 0 {
		questionText = questions[0].GetText()
	}
	if msg.GetAccept() {
		if request.grant != 0 {
			return "The owner granted your request: you may " + grantWords(webv1.LeadGrantKind(request.grant)) +
				" in this project until the owner withdraws it."
		}
		return "The owner accepted your recommendation for \"" + questionText + "\": " + deref(request.recommendation)
	}
	var parts []string
	if questions := question.GetQuestions(); len(questions) > 0 {
		for _, answer := range msg.GetAnswers().GetAnswers() {
			for _, option := range answer.GetOptions() {
				if int(option) < len(questions[0].GetOptions()) {
					parts = append(parts, questions[0].GetOptions()[option].GetLabel())
				}
			}
			if answer.Text != nil {
				parts = append(parts, answer.GetText())
			}
		}
	}
	return "The owner answered \"" + questionText + "\": " + strings.Join(parts, "; ")
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// acceptable reports whether "Accept" answers a request: a question of ask_owner with a
// recommendation or a grant.
func (s stored) acceptable() bool {
	return s.byTool && (s.recommendation != nil || s.grant != 0)
}

// answeredByTool closes a question of ask_owner with the owner's answer, records an accepted
// grant, and queues a message for the agent. No runner holds the question.
func (s *Service) answeredByTool(ctx context.Context, tx *store.Tx, refresh bool, request stored,
	outcome webv1.RequestOutcome, answer *webv1.RequestAnswer, msg *webv1.AnswerRequestRequest,
) error {
	if s.tellAgent == nil {
		return errInternal
	}
	// A permission request of a tool is a request of the action "Personal file". Stage 2, part 9,
	// sprint J.
	if request.kind == permissionKind {
		return s.answeredPersonalFile(ctx, tx, refresh, request, outcome, answer)
	}
	question, err := request.question()
	if err != nil {
		return err
	}
	if err := s.close(ctx, tx, refresh, request, outcome, answer, nil, nil); err != nil {
		return err
	}
	if question.ImportChoice != "" {
		if err := saveImportAnswer(ctx, tx, request, question, msg); err != nil {
			return err
		}
	}
	if s.imports != nil {
		if choice := interfaceChoice(question, msg); choice != "" {
			if _, err := tx.Exec(ctx, "UPDATE import_inventory SET interface_choice=$2 WHERE source_agent=$1", request.agentID, choice); err != nil {
				return err
			}
		}
	}
	if len(question.ImportDeliverables) > 0 {
		start, skip := importDecision(msg)
		if start || skip {
			if s.imports == nil {
				return errInternal
			}
			if err := s.imports.DecideImport(ctx, tx, request.machineID, request.agentID, request.id, question.ImportDeliverables, start); err != nil {
				return err
			}
			// The new lead gets the approved goal and thread. A second turn
			// on the main checkout would create two agents doing the same work.
			if start {
				return nil
			}
		}
	}
	if msg.GetAccept() && request.grant != 0 {
		if err := projects.RecordLeadGrant(ctx, tx, request.projectID, webv1.LeadGrantKind(request.grant)); err != nil {
			return err
		}
	}
	return s.tellAgent(ctx, tx, request.machineID, request.agentID, request.id, toolAnswerText(request, question, msg))
}
