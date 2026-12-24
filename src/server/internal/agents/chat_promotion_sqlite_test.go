package agents

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/chats"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machinecalls"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
)

type blockedPromotionMachine struct {
	promotionMachine
	staging chan *linkv1.StageChatPromotion
	release <-chan struct{}
}

func (m *blockedPromotionMachine) Call(ctx context.Context, machine string, req machinecalls.Request) (machinecalls.Result, error) {
	select {
	case m.staging <- req.Call.GetStageChatPromotion():
	case <-ctx.Done():
		return machinecalls.Result{}, ctx.Err()
	}
	select {
	case <-m.release:
		return m.promotionMachine.Call(ctx, machine, req)
	case <-ctx.Done():
		return machinecalls.Result{}, ctx.Err()
	}
}

func TestSQLiteChatPromotionReleasesWriterDuringStaging(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	db, err := store.OpenSQLite(ctx, filepath.Join(t.TempDir(), "chats.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	if err := db.Migrate(ctx, machines.Migrations(), link.Migrations(), projects.Migrations(), Migrations(), workflow.Migrations(), chats.Migrations()); err != nil {
		t.Fatal(err)
	}
	f := &leadRecordsFixture{db: db, registry: machines.NewRegistry()}
	machine := f.machine(t)
	commands := promotionCommands{resumeCommandFixture{&actionCommandsDouble{
		State:   link.NewState(db, f.registry, link.NewHub()),
		streams: map[string]string{machine: recordsID(t)},
		held:    map[string]bool{machine: true},
	}}}
	promoter := projects.NewService(db, nil, f.registry, commands, nil, ctx)
	f.service = NewService(db, nil, f.registry, commands, promoter, nil, ctx)
	promoter.SetAgentLifecycle(f.service)
	release, finish := storetest.Signal(t)
	client := &blockedPromotionMachine{staging: make(chan *linkv1.StageChatPromotion, 1), release: release}
	promoter.SetPromotionClient(client)
	service := chats.New(db, f.service, promoter)
	choice := f.saveChoice(t, machine)
	parent := f.seedCountLead(t, machine, "idle", true)
	repo, folder := recordsID(t), recordsID(t)
	if err := db.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		if err := f.registry.ApplyFacts(ctx, tx, machine, &linkv1.Facts{Os: "Linux", AgentLimit: 8}); err != nil {
			return err
		}
		if err := f.registry.ApplyIsolation(ctx, tx, machine, &linkv1.Isolation{
			Kind: linkv1.IsolationKind_ISOLATION_KIND_BUBBLEWRAP, State: linkv1.IsolationState_ISOLATION_STATE_WORKS,
		}, time.Now()); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "INSERT INTO repositories (id, name, main_branch, remote_omitted) VALUES ($1, 'Catalog', 'main', false)", repo); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
INSERT INTO repository_folders (id, repository_id, machine_id, resolved_path, held_by_agent_id)
VALUES ($1, $2, $3, '/work/catalog', $4)`, folder, repo, machine, parent); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "UPDATE agents SET sign_in_id=$2, sign_in_revision=1, model_id='first', effort_id='first-effort' WHERE id=$1", parent, choice.GetSignInId()); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `
INSERT INTO projects (id, repository_id, folder_id, machine_id, lead_agent_id, name, goal, kind)
SELECT project_id, $2, $3, machine_id, id, 'Catalog', 'Maintain the catalog', 'repository' FROM agents WHERE id=$1`, parent, repo, folder)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	const first = "Check offline search."
	create := connect.NewRequest(&webv1.CreateChatRequest{Scope: webv1.ChatScope_CHAT_SCOPE_REPOSITORY, RepositoryId: repo, Text: first})
	create.Header().Set(store.RequestKeyHeader, "start-chat")
	created, err := service.CreateChat(ctx, create)
	if err != nil {
		t.Fatal(err)
	}
	source := created.Msg.Chat
	report := reportLead{agent: source.AgentId, machine: machine, run: recordsID(t)}
	if err := db.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		if _, err := f.registry.Lock(ctx, tx, machine); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, "SELECT start_id FROM agents WHERE id=$1", source.AgentId).Scan(&report.start); err != nil {
			return err
		}
		return f.service.ApplyAgentStarted(ctx, tx, machine, report.started(report.run))
	}); err != nil {
		t.Fatal(err)
	}
	reports := &leadReportsFixture{leadRecordsFixture: f}
	reports.turnEnd(t, report, report.run, 1, linkv1.TurnOutcome_TURN_OUTCOME_FINISHED)
	propose := connect.NewRequest(&webv1.ProposePromotionRequest{ChatId: source.Id, Goal: "Add offline search."})
	propose.Header().Set(store.RequestKeyHeader, "propose")
	proposal, err := service.ProposePromotion(ctx, propose)
	if err != nil {
		t.Fatal(err)
	}
	const goal = "Add offline search. Keep the current index."
	approve := connect.NewRequest(&webv1.AnswerPromotionRequest{ChatId: source.Id, PromotionId: proposal.Msg.Promotion.Id, Accept: true, Goal: goal})
	approve.Header().Set(store.RequestKeyHeader, "approve")
	var result *connect.Response[webv1.AnswerPromotionResponse]
	approval := storetest.Start(t, func() error {
		var err error
		result, err = service.AnswerPromotion(ctx, approve)
		return err
	})
	defer finish()
	stage := storetest.ReceiveFrom(t, approval, "the machine staging the chat", client.staging)
	if stage.GetSourceAgentId() != source.AgentId || stage.GetLeadAgentId() == "" {
		t.Fatalf("Unexpected staging request: %v", stage)
	}
	// SQLite permits only one writer. The staging reply stays blocked until a
	// second transaction commits, as it must for the machine to report progress.
	writeCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	err = db.Write(writeCtx, func(ctx context.Context, tx *store.Tx) error {
		if _, err := f.registry.Lock(ctx, tx, machine); err != nil {
			return err
		}
		_, err := f.service.DeliverMessage(ctx, tx, machine, source.AgentId, ownerMessage, "Wait for the copy.")
		return err
	})
	if !CannotReceive(err) || !strings.Contains(err.Error(), "promotion") {
		t.Fatalf("A message reached the chat during staging: %v", err)
	}
	rename := connect.NewRequest(&webv1.RenameChatRequest{ChatId: source.Id, Title: "Another title"})
	rename.Header().Set(store.RequestKeyHeader, "rename-during-stage")
	if _, err := service.RenameChat(writeCtx, rename); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("The staged branch could be renamed: %v", err)
	}
	other := recordsID(t)
	var premature bool
	if err := db.Write(writeCtx, func(ctx context.Context, tx *store.Tx) error {
		if err := tx.QueryRow(ctx, `
SELECT EXISTS (SELECT 1 FROM projects WHERE lead_agent_id=$1)
    OR EXISTS (SELECT 1 FROM agent_stop_intents WHERE agent_id=$2)
    OR EXISTS (SELECT 1 FROM agents WHERE id=$2 AND chat_retired)`, stage.LeadAgentId, source.AgentId).Scan(&premature); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, "INSERT INTO repositories (id, name, main_branch, remote_omitted) VALUES ($1, 'Unrelated', 'main', false)", other)
		return err
	}); err != nil {
		t.Fatalf("The unrelated write could not commit during staging: %v", err)
	}
	if premature {
		t.Fatal("Staging exposed a project, a stop or a retired conversation before the machine replied.")
	}
	finish()
	if err := approval.Wait(t); err != nil {
		t.Fatal(err)
	}
	if result.Msg.AgentId != stage.LeadAgentId || result.Msg.ProjectId == "" {
		t.Fatalf("The approved project does not match the staged worktree: %v", result.Msg)
	}
	var committed bool
	if err := db.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		return tx.QueryRow(ctx, `
SELECT EXISTS (
    SELECT 1 FROM chats c JOIN agents a ON a.id=c.agent_id
    JOIN projects p ON p.id=c.promoted_project_id
    JOIN agent_stop_intents stop ON stop.agent_id=a.id AND stop.start_id=a.start_id
    JOIN agents lead ON lead.id=p.lead_agent_id AND lead.project_id=p.id
    JOIN thread_items i ON i.agent_id=lead.id AND i.number=1
    JOIN link_commands cmd ON cmd.id=lead.start_id
    WHERE c.id=$1 AND a.chat_retired AND c.promotion_id IS NULL AND p.id=$2
      AND lead.id=$3 AND p.goal=$4 AND i.text=$5 AND cmd.action='start_agent'
      AND EXISTS (SELECT 1 FROM repositories WHERE id=$6)
)`, source.Id, result.Msg.ProjectId, result.Msg.AgentId, goal, first, other).Scan(&committed)
	}); err != nil || !committed {
		t.Fatalf("The unrelated repository, retired chat, project, copied thread or lead start was lost: %v", err)
	}
}
