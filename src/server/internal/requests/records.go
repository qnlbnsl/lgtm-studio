package requests

import (
	"context"
	"encoding/json"
	"time"

	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/modelpolicy"
)

// stored is one row of the table requests, with the rule that answered it or that its answer made.
type stored struct {
	id, agentID, projectID, machineID, startID, runID string
	turn, number, threadItem                          int64
	askedAt                                           time.Time
	kind                                              string
	body                                              []byte
	action                                            int16
	agentFolder                                       string
	open                                              bool
	outcome                                           int16
	closedAt                                          *time.Time
	answer                                            []byte
	commandID                                         *string
	rule                                              *rule
	ruleCreatedAt                                     *time.Time
	ruleFrom                                          *string
	// The fields of sprint I: a question of the tool ask_owner, and what it carries.
	byTool                    bool
	recommendation, rationale *string
	references                []string
	taskID, sprintID          *string
	statement                 *int32
	grant                     int16
	// review is the same-vendor review that a lead asks for, or nil.
	review *modelpolicy.ReviewAsk
}

const storedColumns = `q.id, q.agent_id, q.project_id, q.machine_id, q.start_id, q.run_id, q.turn, q.number,
    q.thread_item, q.asked_at, q.kind, q.body, q.action, q.agent_folder, q.open, q.outcome, q.closed_at,
    q.answer, q.command_id, r.id, r.allow, r.action, r.match_kind, r.match_text, r.tool_server, r.created_at,
    r.from_request_id, q.by_tool, q.recommendation, q.rationale, q.reference_links, q.task_id, q.sprint_id,
    q.statement, q.lead_grant, q.review_permission`

const storedFrom = ` FROM requests AS q LEFT JOIN permission_rules AS r ON r.id = q.rule_id `

func scanStored(row pgx.Row) (stored, error) {
	var s stored
	var ruleID, ruleKind, ruleText, ruleServer, review *string
	var ruleAllow *bool
	var ruleAction *int16
	err := row.Scan(&s.id, &s.agentID, &s.projectID, &s.machineID, &s.startID, &s.runID, &s.turn, &s.number,
		&s.threadItem, &s.askedAt, &s.kind, &s.body, &s.action, &s.agentFolder, &s.open, &s.outcome, &s.closedAt,
		&s.answer, &s.commandID, &ruleID, &ruleAllow, &ruleAction, &ruleKind, &ruleText, &ruleServer, &s.ruleCreatedAt,
		&s.ruleFrom, &s.byTool, &s.recommendation, &s.rationale, &s.references, &s.taskID, &s.sprintID,
		&s.statement, &s.grant, &review)
	if err != nil {
		return stored{}, err
	}
	if review != nil {
		if err := json.Unmarshal([]byte(*review), &s.review); err != nil {
			return stored{}, err
		}
	}
	if ruleID != nil {
		s.rule = &rule{
			id: *ruleID, allow: *ruleAllow, action: linkv1.RequestAction(*ruleAction),
			kind: *ruleKind, text: *ruleText, toolServer: *ruleServer,
		}
	}
	return s, nil
}

// readStored reads the requests that the condition selects, in the order it names.
func readStored(ctx context.Context, q machines.Querier, condition string, args ...any) ([]stored, error) {
	rows, err := q.Query(ctx, `SELECT `+storedColumns+storedFrom+condition, args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (stored, error) { return scanStored(row) })
}

// permission decodes the body of a permission request.
func (s stored) permission() (*linkv1.PermissionAsked, error) {
	permission := new(linkv1.PermissionAsked)
	return permission, proto.Unmarshal(s.body, permission)
}

// question decodes the body of a question.
func (s stored) question() (*linkv1.QuestionAsked, error) {
	question := new(linkv1.QuestionAsked)
	return question, proto.Unmarshal(s.body, question)
}

// subject returns what a permission request acts on.
func (s stored) subject() (subject, error) {
	permission, err := s.permission()
	if err != nil {
		return subject{}, err
	}
	return permissionSubject(permission, s.agentFolder), nil
}

// public projects a stored request for the website. The link's bodies have the wire form of the
// public messages of the same names.
func (s stored) public() (*webv1.Request, error) {
	record := &webv1.Request{
		Id: s.id, AgentId: s.agentID, ProjectId: s.projectID, RunnerId: s.machineID,
		ThreadItem: uint64(s.threadItem), Turn: uint64(s.turn), AskedAt: timestamppb.New(s.askedAt),
		State:   webv1.RequestState_REQUEST_STATE_CLOSED,
		Outcome: webv1.RequestOutcome(s.outcome),
	}
	if s.open {
		record.State = webv1.RequestState_REQUEST_STATE_OPEN
	}
	if s.closedAt != nil {
		record.ClosedAt = timestamppb.New(*s.closedAt)
	}
	// A recommendation, its evidence, its task and sprint, its statement and a lead's grant.
	// Stage 2, part 9, sprint I.
	record.Recommendation, record.Rationale, record.TaskId, record.SprintId = s.recommendation, s.rationale, s.taskID, s.sprintID
	if len(s.references) > 0 {
		record.References = s.references
	}
	if s.statement != nil {
		statement := uint32(*s.statement)
		record.Statement = &statement
	}
	record.Grant = webv1.LeadGrantKind(s.grant)
	if s.review != nil {
		chosen := s.review.Permission
		record.SameVendorReviewer = &webv1.SameVendorReviewer{Harness: chosen.Harness, ModelId: chosen.Model, EffortId: chosen.Effort, SignInId: chosen.Account}
	}
	switch s.kind {
	case permissionKind:
		permission := new(webv1.PermissionAsked)
		if err := proto.Unmarshal(s.body, permission); err != nil {
			return nil, err
		}
		record.Body = &webv1.Request_Permission{Permission: permission}
		subject, err := s.subject()
		if err != nil {
			return nil, err
		}
		record.RuleOptions = ruleOptions(subject)
	case questionKind:
		question := new(webv1.QuestionAsked)
		if err := proto.Unmarshal(s.body, question); err != nil {
			return nil, err
		}
		if !s.byTool {
			question.ImportChoice = ""
			question.SuggestedOptions = nil
		}
		for _, one := range question.Questions {
			addQuestionContext(one)
		}
		record.Body = &webv1.Request_Question{Question: question}
	}
	if s.answer != nil {
		answer := new(webv1.RequestAnswer)
		if err := proto.Unmarshal(s.answer, answer); err != nil {
			return nil, err
		}
		record.Answer = answer
	}
	if s.rule != nil {
		record.Rule = &webv1.PermissionRule{
			Id: s.rule.id, ProjectId: s.projectID, Allow: s.rule.allow, Match: s.rule.publicMatch(),
		}
		if s.ruleCreatedAt != nil {
			record.Rule.CreatedAt = timestamppb.New(*s.ruleCreatedAt)
		}
		if s.ruleFrom != nil {
			record.Rule.FromRequestId = *s.ruleFrom
		}
	}
	return record, nil
}

const visibleRequest = `NOT EXISTS (SELECT FROM projects p WHERE p.id = q.project_id AND p.deleted)`

// readPublic reads the requests that a watch shows: every open one and the newest closed ones.
func readPublic(ctx context.Context, q machines.Querier) ([]*webv1.Request, error) {
	rows, err := readStored(ctx, q, `WHERE `+visibleRequest+` AND q.open ORDER BY q.asked_at, q.id`)
	if err != nil {
		return nil, err
	}
	closed, err := readStored(ctx, q, `WHERE `+visibleRequest+` AND NOT q.open ORDER BY q.closed_at DESC, q.id DESC LIMIT $1`, closedLimit)
	if err != nil {
		return nil, err
	}
	records := make([]*webv1.Request, 0, len(rows)+len(closed))
	for _, row := range append(rows, closed...) {
		record, err := row.public()
		if err != nil {
			return nil, err
		}
		records = append(records, record)
	}
	return records, nil
}

// readOne reads one request for the website.
func readOne(ctx context.Context, q machines.Querier, id string) (*webv1.Request, bool, error) {
	rows, err := readStored(ctx, q, `WHERE `+visibleRequest+` AND q.id = $1`, id)
	if err != nil || len(rows) == 0 {
		return nil, false, err
	}
	record, err := rows[0].public()
	return record, err == nil, err
}

// loadRules reads the rules of a project in the order they were made.
func loadRules(ctx context.Context, q machines.Querier, projectID string) ([]rule, error) {
	rows, err := q.Query(ctx, `
SELECT id, allow, action, match_kind, match_text, tool_server FROM permission_rules
WHERE project_id = $1 AND `+activeRule+` ORDER BY created_at, id`, projectID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (rule, error) {
		var r rule
		var action int16
		err := row.Scan(&r.id, &r.allow, &action, &r.kind, &r.text, &r.toolServer)
		r.action = linkv1.RequestAction(action)
		return r, err
	})
}
