package agents

import (
	"context"
	"crypto/sha256"
	"errors"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/chats"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/teams/roles"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
)

// A new chat without a folder starts with the prompt of the newest version of its profile. A chat that
// is resumed keeps the prompt of its own version, and each one counts as a receiver of its version.
func TestChatWithoutAFolderGetsItsPrompt(t *testing.T) {
	t.Parallel()
	check := func(t *testing.T, service *Service, machine, account string, write func(func(context.Context, *store.Tx) error) error) {
		t.Helper()
		service.SetRoles(&roles.Library{})
		service.Workflows = workflow.NewService(service.store)
		run := func(op func(context.Context, *store.Tx) error) {
			t.Helper()
			if err := write(op); err != nil {
				t.Fatal(err)
			}
		}
		// start returns the start command of the agent's current start and the prompt that its machine fetches.
		start := func(agentID string) (command *linkv1.StartAgent, id, prompt string) {
			t.Helper()
			run(func(ctx context.Context, tx *store.Tx) error {
				var payload []byte
				if err := tx.QueryRow(ctx, "SELECT c.payload, c.id, coalesce(i.text, '') FROM agents a JOIN link_commands c ON c.id = a.start_id LEFT JOIN role_instructions i ON i.agent_id = a.id AND i.start_id = a.start_id WHERE a.id = $1", agentID).Scan(&payload, &id, &prompt); err != nil {
					return err
				}
				sent := &linkv1.Command{}
				if err := proto.Unmarshal(payload, sent); err != nil {
					return err
				}
				command = sent.GetStartAgent()
				return nil
			})
			return command, id, prompt
		}
		for _, kind := range []struct{ profile, scope, repository string }{
			{workflow.ProfileGlobalChat, "global", ""}, {workflow.ProfileStarterChat, "global", ""},
			{workflow.ProfileArchitecture, "global", ""}, {workflow.ProfileArchitecture, "repository", "repository"},
		} {
			open := func() string {
				t.Helper()
				request := &webv1.CreateChatRequest{Scope: webv1.ChatScope_CHAT_SCOPE_GLOBAL, Text: "Hello.", RunnerId: machine, Harness: "claude", SignInId: account,
					Starter: kind.profile == workflow.ProfileStarterChat}
				var id string
				run(func(ctx context.Context, tx *store.Tx) (err error) {
					if kind.profile == workflow.ProfileArchitecture {
						id, err = service.StartArchitectureChat(ctx, tx, recordsID(t), "repository", request)
					} else {
						id, err = service.StartChat(ctx, tx, recordsID(t), request, "")
					}
					return err
				})
				return id
			}
			first := open()
			command, startID, prompt := start(first)
			sum := sha256.Sum256([]byte(prompt))
			if prompt == "" || string(command.GetInstructionsSha256()) != string(sum[:]) || len(command.GetFilesSha256()) != 0 {
				t.Fatalf("The first chat of %s starts with %q and %v.", kind.profile, prompt, command)
			}
			// The owner saves another prompt.
			run(func(ctx context.Context, tx *store.Tx) error {
				body := `{"id":"` + kind.profile + `","name":"Mine","label":"Builder","prompt":"Answer in one line for the ` + kind.scope + `."` +
					map[string]string{workflow.ProfileStarterChat: `,"tools":["propose_starter"],"permissions":["repository.read","result.return"]`}[kind.profile] + `}`
				_, err := tx.Exec(ctx, `INSERT INTO definitions (kind, scope, repository_id, id, version, name, body, sha256, state, saved_at)
VALUES ('agent', $1, $2, $3, 1, 'Mine', $4, $5, 'approved', $6)`, kind.scope, kind.repository, kind.profile, []byte(body), make([]byte, 32), time.Now())
				return err
			})
			second := open()
			if _, _, got := start(second); got != "Answer in one line for the "+kind.scope+"." {
				t.Fatalf("A chat of %s after the change starts with %q.", kind.profile, got)
			}
			// The first chat ends and is resumed.
			lead := reportLead{agent: first, start: startID, machine: machine, run: recordsID(t)}
			run(func(ctx context.Context, tx *store.Tx) error {
				return service.ApplyAgentStarted(ctx, tx, machine, lead.started(lead.run))
			})
			run(func(ctx context.Context, tx *store.Tx) error {
				return service.ApplyAgentEnded(ctx, tx, machine, lead.ended(lead.run, linkv1.AgentReportReason_AGENT_REPORT_REASON_STOPPED))
			})
			run(func(ctx context.Context, tx *store.Tx) error {
				_, err := service.resumeAgent(ctx, tx, first, "Go on.")
				return err
			})
			if _, resumed, got := start(first); resumed == startID || got != prompt || strings.Contains(got, "one line") && kind.scope == "global" {
				t.Fatalf("The resumed chat of %s starts with %q, want %q.", kind.profile, got, prompt)
			}
			run(func(ctx context.Context, tx *store.Tx) error {
				var received, waiting int
				if err := tx.QueryRow(ctx, "SELECT count(received_at), count(*) FROM workflow_assignments WHERE agent_id IN ($1, $2)", first, second).Scan(&received, &waiting); err != nil {
					return err
				}
				if received != 1 || waiting != 2 {
					t.Errorf("%d of %d chats of %s count as receivers, want the one that opened its session.", received, waiting, kind.profile)
				}
				return nil
			})
		}
	}
	t.Run("PostgreSQL", func(t *testing.T) {
		t.Parallel()
		f, account := chatFixture(t, 20)
		if err := f.db.Migrate(t.Context(), append(workersParts(), roles.Migrations())...); err != nil {
			t.Fatal(err)
		}
		check(t, f.service, f.connected, account, func(op func(context.Context, *store.Tx) error) error {
			var inner error
			err := f.write(t, f.connected, func(ctx context.Context, tx *store.Tx, _ projects.AgentLifecycle) error {
				inner = op(ctx, tx)
				return inner
			})
			return errors.Join(inner, err)
		})
	})
	t.Run("SQLite", func(t *testing.T) {
		t.Parallel()
		f := newArchitectureChatFixture(t)
		if err := f.db.Migrate(t.Context(), machines.Migrations(), link.Migrations(), projects.Migrations(), Migrations(), workflow.Migrations(), chats.Migrations(), roles.Migrations()); err != nil {
			t.Fatal(err)
		}
		check(t, f.service, f.machine, f.account, func(op func(context.Context, *store.Tx) error) error { return f.write(t, op) })
	})
}
