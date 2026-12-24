package roles

import (
	"context"
	"crypto/sha256"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/teams/changes"
)

// The replacing texts of the roles that the owner saves on the page "Agent files". Stage 2, part
// 10, rules 39 to 41.

const (
	// MaxRoleTextBytes is the largest replacing text of a role (rule 39).
	MaxRoleTextBytes = 24 << 10
	// MaxComposedBytes is the largest composed text of a start, the role's text and the guardrail
	// text together (rule 17).
	MaxComposedBytes = 52 << 10
	// TextsTopic is the feed topic of the role texts. A change's key is the role's number.
	TextsTopic = "role_texts"
)

// Querier reads rows in a write or a read.
type Querier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

// Roles lists the roles that have a text, in the order of the page.
var Roles = []webv1.AgentRole{
	webv1.AgentRole_AGENT_ROLE_PROJECT_LEAD, webv1.AgentRole_AGENT_ROLE_BUILDER, webv1.AgentRole_AGENT_ROLE_TEST_WRITER,
	webv1.AgentRole_AGENT_ROLE_REVIEWER, webv1.AgentRole_AGENT_ROLE_TEAM_LEAD, webv1.AgentRole_AGENT_ROLE_REPOSITORY_AGENT,
}

var errNoRole = errors.New("The role has no text.")

// StartSetup is the part of agent files as the starts of agents use it. Stage 2, part 10.
type StartSetup interface {
	// PlanStart composes the guardrail text and the agent files of a start of the project on the
	// harness, in the write that stores the start.
	PlanStart(ctx context.Context, q Querier, projectID, harness string, role webv1.AgentRole) (StartPlan, error)
	// SetupRenewed reports whether "Restart changed agents" asked for the renewal that ends now,
	// and forgets the mark.
	SetupRenewed(ctx context.Context, tx *store.Tx, agentID string) (bool, error)
}

// StartPlan is the composition of one start.
type StartPlan interface {
	// Apply puts the hash of the files and the approved repository files into the start, and the
	// guardrail text after the role's text into the instructions.
	Apply(start *linkv1.StartAgent, instructions Instructions) (Instructions, error)
	// Save stores the plan as the setup of the agent's latest start, after its command.
	Save(ctx context.Context, tx *store.Tx, machineID, agentID, startID string) error
}

// ComposeStart composes the instructions of a start and puts their hash into the start. With the
// part of agent files, the instructions carry the owner's text of the role and the guardrail text
// of the project, and the start the hash of its agent files (rules 17, 18 and 21 of part 10).
// The kept text is the prompt of the profile that the agent's assignment pinned. It replaces the
// current text of the role. keptAt is the moment since when the agent's work keeps the owner's applied
// changes, or zero for the newest ones.
func (l *Library) ComposeStart(ctx context.Context, q Querier, role webv1.AgentRole, name, projectID, harness string, start *linkv1.StartAgent, kept string, keptAt time.Time) (Instructions, StartPlan, error) {
	var instructions Instructions
	var err error
	// Import coordination has a separate shipped workflow. The ordinary lead
	// template in Agent files applies only to ordinary projects.
	if kept != "" {
		instructions, err = composeText(role, name, kept)
	} else if l.setup == nil || start.GetImportLead() && role == webv1.AgentRole_AGENT_ROLE_PROJECT_LEAD {
		instructions, err = l.compose(role, name, start.GetImportLead())
	} else {
		instructions, err = l.ComposeIn(ctx, q, role, name)
	}
	if err != nil {
		return Instructions{}, nil, err
	}
	// A repository chat can address project leads but has no workers of its own.
	if role == webv1.AgentRole_AGENT_ROLE_REPOSITORY_AGENT && start.GetChatId() != "" {
		// Leave the owner's custom instructions intact.
		shippedRole, err := l.Compose(role, name)
		if err != nil {
			return Instructions{}, nil, err
		}
		if shared, _, found := strings.Cut(instructions.Text, "\n## Managing your own workers\n"); found && instructions.Text == shippedRole.Text {
			instructions.Text = shared
			instructions.SHA256 = sha256.Sum256([]byte(shared))
		}
	}
	return l.applyStart(ctx, q, projectID, harness, start, instructions, keptAt)
}

// ComposeImportWorker keeps the worker's actual role for permissions, files
// and resume, but supplies the specific import duties instead of a build loop. They follow the prompt
// that the run pinned for the worker.
func (l *Library) ComposeImportWorker(ctx context.Context, q Querier, role webv1.AgentRole, name, projectID, harness string, start *linkv1.StartAgent, part, kept string) (Instructions, StartPlan, error) {
	var body string
	switch role {
	// Keep pre-upgrade discovery workers read-only on resume.
	case webv1.AgentRole_AGENT_ROLE_EXPLORER, webv1.AgentRole_AGENT_ROLE_BUILDER:
		task, ok := DiscoveryTask(part)
		if !ok {
			return Instructions{}, nil, errInvalidComposition
		}
		body = "You are a read-only import explorer for " + part + ". " + task +
			" " + ImportExplorerText
		if kept != "" && kept != ImportExplorerText {
			body = kept + "\n\n" + body
		}
	case webv1.AgentRole_AGENT_ROLE_TEST_WRITER:
		body = ImportCheckerText
	default:
		return Instructions{}, nil, errInvalidComposition
	}
	instructions, err := composeText(role, name, body)
	if err != nil {
		return Instructions{}, nil, err
	}
	return l.applyStart(ctx, q, projectID, harness, start, instructions, time.Time{})
}

func (l *Library) applyStart(ctx context.Context, q Querier, projectID, harness string, start *linkv1.StartAgent, instructions Instructions, keptAt time.Time) (Instructions, StartPlan, error) {
	start.InstructionsSha256 = instructions.Hash()
	if l.setup == nil {
		return instructions, nil, nil
	}
	role := instructions.Role
	plan, err := l.setup.PlanStart(ctx, q, projectID, harness, role)
	if err != nil {
		return Instructions{}, nil, err
	}
	profile := profileOf(role, start.GetImportLead())
	if instructions, err = applyPlan(ctx, q, projectID, profile, plan, start, instructions, keptAt); err != nil {
		return Instructions{}, nil, err
	}
	return instructions, plan, nil
}

// applyPlan puts the owner's applied changes after the role's text, and the plan's guardrail text
// after them. A change never stops a start: when the whole text would be too long, the start goes
// without the changes, and its record says so.
func applyPlan(ctx context.Context, q Querier, projectID, profile string, plan StartPlan, start *linkv1.StartAgent, instructions Instructions, keptAt time.Time) (Instructions, error) {
	due, err := changes.ForStart(ctx, q, projectID, profile, keptAt)
	if err != nil {
		return Instructions{}, err
	}
	if len(due) > 0 {
		extended, err := instructions.with(changes.Section(due))
		if err == nil {
			extended, err = plan.Apply(start, extended)
		}
		if err == nil {
			extended.Changes = due
			return extended, nil
		}
		if !errors.Is(err, errInvalidComposition) {
			return Instructions{}, err
		}
	}
	composed, err := plan.Apply(start, instructions)
	composed.Changes, composed.ChangesLeftOut = due, true
	return composed, err
}

// SaveStart stores the instructions and the plan of a start with the start, after its command.
// They replace those of the agent's earlier start.
func SaveStart(ctx context.Context, tx *store.Tx, instructions Instructions, plan StartPlan, machineID, agentID, startID string) error {
	if err := instructions.Save(ctx, tx, machineID, agentID, startID); err != nil {
		return err
	}
	if err := changes.SaveStart(ctx, tx, agentID, startID, instructions.Changes, instructions.ChangesLeftOut); err != nil {
		return err
	}
	if plan == nil {
		return nil
	}
	return plan.Save(ctx, tx, machineID, agentID, startID)
}

// SetupRenewed reports whether the renewal that ends now was asked for by "Restart changed
// agents". Without the part of agent files it never was.
func (l *Library) SetupRenewed(ctx context.Context, tx *store.Tx, agentID string) (bool, error) {
	if l == nil || l.setup == nil {
		return false, nil
	}
	return l.setup.SetupRenewed(ctx, tx, agentID)
}

// ShippedText returns the text that LGTM Studio ships for a role.
func ShippedText(role webv1.AgentRole) (string, error) {
	file, ok := fileName(role)
	if !ok {
		return "", errNoRole
	}
	body, err := shipped.ReadFile("shipped/" + file)
	return string(body), err
}

// ComposeIn returns the instructions of a role for the agent of the given name, with the owner's
// replacing text of the role when one is stored (rule 40). Without one, it composes as Compose does.
func (l *Library) ComposeIn(ctx context.Context, q Querier, role webv1.AgentRole, name string) (Instructions, error) {
	text, found, err := replacingText(ctx, q, role)
	if err != nil {
		return Instructions{}, err
	}
	if !found {
		return l.Compose(role, name)
	}
	plain, err := l.Compose(role, name)
	if err != nil {
		return Instructions{}, err
	}
	composed := "LGTM Studio calls you " + name + ".\n\n" + text
	if len(composed) > MaxInstructionsBytes || !validText(composed) {
		return plain, nil
	}
	return Instructions{Role: plain.Role, Text: composed, SHA256: sha256.Sum256([]byte(composed))}, nil
}

// WithGuardrail returns the instructions followed by a blank line and the guardrail text of the
// agent's project (rule 17). An empty guardrail text leaves the instructions as they are.
func (i Instructions) WithGuardrail(guardrail string) (Instructions, error) {
	if guardrail == "" {
		return i, nil
	}
	return i.with(guardrail)
}

func (i Instructions) with(more string) (Instructions, error) {
	text := i.Text + "\n\n" + more
	if len(text) > MaxComposedBytes || !validText(text) {
		return Instructions{}, errInvalidComposition
	}
	return Instructions{Role: i.Role, Text: text, SHA256: sha256.Sum256([]byte(text))}, nil
}

func replacingText(ctx context.Context, q Querier, role webv1.AgentRole) (string, bool, error) {
	if q == nil {
		return "", false, nil
	}
	var text string
	err := q.QueryRow(ctx, "SELECT text FROM role_texts WHERE role = $1", int32(role)).Scan(&text)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, nil
	}
	return text, err == nil, err
}

// ReadTexts returns the text of every role, or of the one role that is named.
func ReadTexts(ctx context.Context, q Querier, only webv1.AgentRole) ([]*webv1.RoleText, error) {
	texts := []*webv1.RoleText{}
	for _, role := range Roles {
		if only != webv1.AgentRole_AGENT_ROLE_UNSPECIFIED && role != only {
			continue
		}
		shippedText, err := ShippedText(role)
		if err != nil {
			return nil, err
		}
		entry := &webv1.RoleText{Role: role, ShippedText: shippedText}
		var text string
		var changed time.Time
		err = q.QueryRow(ctx, "SELECT text, changed_at FROM role_texts WHERE role = $1", int32(role)).Scan(&text, &changed)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
		case err != nil:
			return nil, err
		default:
			entry.Text = proto.String(text)
			entry.ChangedAt = timestamppb.New(changed)
		}
		texts = append(texts, entry)
	}
	return texts, nil
}

// SaveText stores the owner's text of a role, or removes it when text is nil, which restores the
// shipped text (rules 39 and 41). The caller checked the text's bounds.
func SaveText(ctx context.Context, tx *store.Tx, role webv1.AgentRole, text *string) error {
	if _, ok := fileName(role); !ok {
		return errNoRole
	}
	var err error
	if text == nil {
		_, err = tx.Exec(ctx, "DELETE FROM role_texts WHERE role = $1", int32(role))
	} else {
		_, err = tx.Exec(ctx, `
INSERT INTO role_texts (role, text, changed_at) VALUES ($1, $2, clock_timestamp())
ON CONFLICT (role) DO UPDATE SET text = EXCLUDED.text, changed_at = EXCLUDED.changed_at`, int32(role), *text)
	}
	if err != nil {
		return err
	}
	return tx.Record(store.ChangeRef{Topic: TextsTopic, Key: role.String(), Change: store.Saved})
}

// ComposeProjectChat applies the project's file approvals and guardrails without
// importing a worker's task instructions or the lead's authority. The builder
// category is used only for storage in the existing role instruction library.
func (l *Library) ComposeProjectChat(ctx context.Context, q Querier, project string, start *linkv1.StartAgent) (Instructions, StartPlan, error) {
	i := Instructions{Role: webv1.AgentRole_AGENT_ROLE_BUILDER, Text: ProjectChatText, SHA256: sha256.Sum256([]byte(ProjectChatText))}
	start.InstructionsSha256 = i.Hash()
	if l.setup == nil {
		return i, nil, nil
	}
	plan, err := l.setup.PlanStart(ctx, q, project, start.Harness, webv1.AgentRole_AGENT_ROLE_UNSPECIFIED)
	if err != nil {
		return Instructions{}, nil, err
	}
	i, err = applyPlan(ctx, q, project, "project-chat", plan, start, i, time.Time{})
	return i, plan, err
}
