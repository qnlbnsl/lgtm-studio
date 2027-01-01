package requests

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/modelpolicy"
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
	maxProductOptions         = 32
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

// onlyTaskReview reports whether the question asks for nothing but a reviewer of the author's vendor
// for one review task.
func onlyTaskReview(req *linkv1.AskOwnerRequest) bool {
	return req.GetSameVendorReview() && req.GetTaskId() != "" && len(req.GetOptions()) == 0 && !req.GetMultiple() &&
		req.Recommendation == nil && req.Statement == nil && len(req.GetActiveProducts()) == 0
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
	case req.GetImportChoice() == "products" && len(req.GetOptions()) > maxProductOptions:
		return askInvalid("A Products checklist has at most 32 options.")
	case req.GetImportChoice() != "products" && len(req.GetOptions()) > maxAskOptions:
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
	if req.GetSameVendorReview() && (req.GetGrant() != 0 || req.ImportChoice != "" || (req.GetTaskId() == "") == (req.GetReviewedSubjectId() == "")) {
		return askInvalid("A same_vendor_review names the review task in task_id, or the import lead in reviewed_subject_id, and no other grant.")
	}
	if !req.GetSameVendorReview() && (req.GetReviewedSubjectId() != "" || req.GetWorkArea() != 0 || req.GetComplexity() != 0 || len(req.GetRequiredCapabilities()) > 0) {
		return askInvalid("Use reviewed_subject_id, work_area, complexity and required_capabilities only with same_vendor_review.")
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

	// An import has one owner-facing lead, even with parallel teams. A team lead asks only to allow
	// the reviewer of a task of its sprint, which no other lead can start.
	if role != "lead" {
		var importing bool
		if err := tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM projects WHERE id=$1 AND import_request_id IS NOT NULL)", projectID).Scan(&importing); err != nil {
			return nil, err
		}
		if importing && !(role == "team_lead" && onlyTaskReview(req)) {
			return nil, askInvalid("Only the import lead asks the owner. A team lead asks only with same_vendor_review and the review's task_id. Use read_design_record for saved evidence. Report remaining blockers to the lead in your final answer or with post.")
		}
	}

	grant := webv1.LeadGrantKind(req.GetGrant())
	if grant != webv1.LeadGrantKind_LEAD_GRANT_KIND_UNSPECIFIED {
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
	var review *string
	var statement *int32
	if req.GetSameVendorReview() {
		if role != "lead" && role != "team_lead" {
			return nil, askInvalid("Only a lead asks for a reviewer of the author's vendor.")
		}
		if s.reviews == nil {
			return nil, errInternal
		}
		ask, err := s.reviews.AskReview(ctx, tx, agentID, projectID, req)
		if err != nil {
			return nil, err
		}
		data, err := json.Marshal(ask)
		if err != nil {
			return nil, err
		}
		review = new(string(data))
		// A vendor grant is for the submitted deliverable. Use its real
		// assignment even when the lead did not supply a statement.
		if ask.Sprint != "" {
			sprintID, statement = &ask.Sprint, &ask.Statement
		}
	}
	if req.Statement != nil && statement == nil {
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

	options, recommendation, err := s.stopOptions(ctx, tx, agentID, role, req)
	if err != nil {
		return nil, err
	}
	question := &linkv1.QuestionAsked{Questions: []*linkv1.Question{{
		Header: req.GetHeader(), Text: req.GetQuestion(), Options: options, Multiple: req.GetMultiple(),
		// The owner may always answer in words of their own.
		OwnText: true,
	}}}
	if req.ImportChoice != "" || len(req.ActiveProducts) > 0 {
		if err = importForm(ctx, tx, projectID, agentID, req, question); err != nil {
			return nil, err
		}
	}
	body, err := proto.Marshal(question)
	if err != nil {
		return nil, err
	}
	id, err := store.NewID()
	if err != nil {
		return nil, err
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
    asked_at, kind, body, action, by_tool, recommendation, rationale, reference_links, task_id, sprint_id, statement, lead_grant, review_permission)
VALUES ($1, $2, $3, $4, $5, $6, $7, 0, $8, transaction_timestamp(), $9, $10, 0, true, $11, $12, $13, $14, $15, $16, $17, $18)`,
		id, agentID, projectID, machineID, *startID, run, turn, item, questionKind, body,
		recommendation, req.Rationale, references, req.TaskId, sprintID, statement, int16(grant), review); err != nil {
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
			if answer.GetNone() {
				parts = append(parts, noProducts)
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
	return s.byTool && (s.recommendation != nil || s.grant != 0 || s.review != nil)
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
	if msg.GetAccept() && request.grant != 0 {
		if err := projects.RecordLeadGrant(ctx, tx, request.projectID, webv1.LeadGrantKind(request.grant)); err != nil {
			return err
		}
	}
	text := toolAnswerText(request, question, msg)
	if msg.GetAccept() && request.review != nil {
		if text, err = s.allowSameVendorReview(ctx, tx, request); err != nil {
			return err
		}
	}
	stops, err := s.stopChosen(ctx, tx, request, question, msg)
	if err != nil {
		return err
	}
	return s.tellAgent(ctx, tx, request.machineID, request.agentID, request.id, text+stops)
}

// ReviewPermissions checks the same-vendor review that a lead asks for, and gives its permission
// when the owner accepted. changed reports that the work or the chosen reviewer is another one
// than the owner saw, and then there is no permission.
type ReviewPermissions interface {
	AskReview(ctx context.Context, tx *store.Tx, agentID, projectID string, req *linkv1.AskOwnerRequest) (*modelpolicy.ReviewAsk, error)
	AllowReview(ctx context.Context, tx *store.Tx, ask *modelpolicy.ReviewAsk, requestID string) (grant string, changed bool, err error)
}

// SetReviewPermissions installs the same-vendor reviews before the server serves.
func (s *Service) SetReviewPermissions(reviews ReviewPermissions) { s.reviews = reviews }

// allowSameVendorReview gives the lead the grant that the owner accepted, and returns the message
// that tells it.
func (s *Service) allowSameVendorReview(ctx context.Context, tx *store.Tx, request stored) (string, error) {
	if s.reviews == nil {
		return "", errInternal
	}
	grant, changed, err := s.reviews.AllowReview(ctx, tx, request.review, request.id)
	if err != nil {
		return "", err
	}
	if changed {
		return "The owner allowed a reviewer of the author's vendor, but the review or the chosen reviewer changed after your question, " +
			"so the permission does not count. Start the reviewer again, and ask again when it is refused.", nil
	}
	if request.review.Task == "" && request.review.Subject == request.review.Lead && request.review.Commit != "" {
		return "The owner allowed one independent reviewer of the author's vendor for " + request.review.Label + ". Retry delivery within an hour. Studio uses the grant for this assignment only and rechecks the candidate and reviewer.", nil
	}
	subject, start := "the import deliverable of team "+request.review.Subject, "role reviewer, reviewed_subject_id \""+request.review.Subject+
		"\", the same work_area, complexity and required_capabilities"
	if request.review.Label != "" {
		subject = "deliverable " + request.review.Label
	}
	if request.review.Task != "" {
		var label string
		if err := tx.QueryRow(ctx, "SELECT s.number || '.' || t.number FROM tasks t JOIN sprints s ON s.id = t.sprint_id WHERE t.id = $1",
			request.review.Task).Scan(&label); err != nil {
			return "", err
		}
		subject, start = "task "+label, "task_id \""+request.review.Task+"\""
	}
	return "The owner allowed a reviewer of the author's vendor for " + subject + ". Call start_worker with " + start +
		" and user_model_grant_id \"" + grant + "\" within an hour. The grant covers one start of this work. Any change of the review ends it.", nil
}
