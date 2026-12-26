package requests

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/api"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/board"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest/migrated"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
)

type filingCommands struct{ *commandsDouble }

func (filingCommands) ReplaceCommand(context.Context, *store.Tx, string, string, bool) error {
	return nil
}

func TestUnfiled(t *testing.T) {
	for _, backend := range []string{"PostgreSQL", "SQLite"} {
		t.Run(backend, func(t *testing.T) {
			parts := []store.Migrations{auth.Migrations(), machines.Migrations(), link.Migrations(), projects.Migrations(), workflow.Migrations(), agents.Migrations(), Migrations(), board.Migrations()}
			var db *store.Store
			if backend == "SQLite" {
				var err error
				db, err = store.OpenSQLite(t.Context(), filepath.Join(t.TempDir(), "test.sqlite"))
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(db.Close)
				if err = db.Migrate(t.Context(), parts...); err != nil {
					t.Fatal(err)
				}
			} else {
				db = migrated.NewStore(t, "unfiled", parts...)
			}
			testFilingSweep(t, db)
		})
	}
}

func testFilingSweep(t *testing.T, db *store.Store) {
	f := fixtureOnStore(t, db, nil)
	lead := f.agent(t, "", levelAsk)
	b := board.New(db, f.registry, nil)
	restart := func() *agents.Service {
		s := agents.NewService(db, nil, f.registry, filingCommands{f.commands}, nil, nil, t.Context())
		s.WorkerBoard = b
		b.SetWake(s.WakeAgent)
		s.RegisterRequestHooks(agents.RequestHooks{TurnEnded: f.service.TurnEnded, Waiting: f.service.Waiting, Waits: f.service.Waits, AutomaticRefusal: f.service.AutomaticRefusal})
		return s
	}
	s := restart()
	exec := func(t *testing.T, sql string, args ...any) {
		t.Helper()
		f.write(t, func(ctx context.Context, tx *store.Tx) error { _, err := tx.Exec(ctx, sql, args...); return err })
	}
	end := func(t *testing.T, w testAgent, turn uint64, outcome linkv1.TurnOutcome) {
		t.Helper()
		f.write(t, func(ctx context.Context, tx *store.Tx) error {
			return s.ApplyTurnEnded(ctx, tx, f.machine, &linkv1.TurnEnded{AgentId: w.id, StartId: w.start, RunId: w.run, Turn: turn, Outcome: outcome})
		})
	}
	finished, cancelled := linkv1.TurnOutcome_TURN_OUTCOME_FINISHED, linkv1.TurnOutcome_TURN_OUTCOME_CANCELLED
	end(t, lead, 1, finished)
	exec(t, `INSERT INTO sprints(id,project_id,repository_id,number,name,goal,priority,phase_id,lane,rank,depends_on,plan,workflow_sha256)
 SELECT 'sprint',id,repository_id,1,'Parsing','Read files',1,'build',1,1,$3,'',$2 FROM projects WHERE id=$1`, f.project, make([]byte, 32), []string{})
	for i, scenario := range []string{
		"verdict", "automatic refusal", "runner refusal", "builder claim", "owner cancel", "lead stop", "cancel alone",
		"usage limit", "account empty", "signed out", "sign-in refused", "owner question", "lead question",
		"stopped", "filed", "refused turn", "owner denial", "rule denial", "owner created rule", "different turn",
	} {
		t.Run(scenario, func(t *testing.T) {
			w := f.agent(t, lead.id, levelReadOnly)
			task := newID(t)
			kind, assignment := linkv1.TaskKind_TASK_KIND_REVIEW, webv1.TaskEventKind_TASK_EVENT_KIND_ASSIGNED
			if scenario == "builder claim" {
				kind, assignment = linkv1.TaskKind_TASK_KIND_BUILD, webv1.TaskEventKind_TASK_EVENT_KIND_CLAIMED
			} else {
				exec(t, "UPDATE agents SET role='reviewer' WHERE id=$1", w.id)
			}
			exec(t, `INSERT INTO tasks(id,project_id,sprint_id,number,title,brief,kind,files,depends_on,done_when,complexity,state,holder_agent_id,added_by_owner,last_event_number)
 VALUES($1,$2,'sprint',$3,'Check parser','Check it.',$4,$6,$6,'',1,'claimed',$5,false,1)`, task, f.project, i+1, int32(kind), w.id, []string{})
			exec(t, `INSERT INTO task_events(task_id,number,kind,agent_id,by_owner,at)
 SELECT $1,1,$2,agent_id,false,began_at FROM thread_items WHERE agent_id=$3 AND number=1`, task, int32(assignment), w.id)
			if scenario == "verdict" {
				f.write(t, func(ctx context.Context, tx *store.Tx) error {
					brief, err := board.Brief(ctx, tx, task)
					for _, want := range []string{"Read only", "plan mode", "finish_task", "Studio records", "checkout"} {
						if !strings.Contains(brief, want) {
							t.Errorf("Review brief omits %s", want)
						}
					}
					return err
				})
				exec(t, "UPDATE agents SET last_output_at=transaction_timestamp(),last_item_number=2,thread_revision=2 WHERE id=$1", w.id)
				exec(t, "INSERT INTO thread_items(agent_id,number,turn,began_at,revision,kind,text) VALUES($1,2,1,transaction_timestamp(),2,'agent','Pass. Grade 9. No findings.')", w.id)
			}
			outcome := finished
			switch scenario {
			case "runner refusal":
				exec(t, "UPDATE agents SET last_item_number=2,thread_revision=2 WHERE id=$1", w.id)
				exec(t, "INSERT INTO thread_items(agent_id,number,turn,began_at,revision,kind,note_kind) VALUES($1,2,1,transaction_timestamp(),2,'note',$2)", w.id, int32(webv1.ThreadNoteKind_THREAD_NOTE_KIND_PERMISSION_REFUSED))
				outcome = cancelled
			case "automatic refusal", "owner cancel", "lead stop", "owner denial", "rule denial", "owner created rule", "different turn":
				exec(t, "UPDATE agents SET harness='codex' WHERE id=$1", w.id)
				f.denyFilingCommand(t, w, 1, 1)
				switch scenario {
				case "owner denial":
					exec(t, "UPDATE requests SET outcome=$2 WHERE agent_id=$1", w.id, int32(webv1.RequestOutcome_REQUEST_OUTCOME_DENIED))
				case "different turn":
					exec(t, "UPDATE requests SET turn=2 WHERE agent_id=$1", w.id)
				case "rule denial", "owner created rule":
					by := webv1.RequestAnswerer_REQUEST_ANSWERER_RULE
					if scenario == "owner created rule" {
						by = webv1.RequestAnswerer_REQUEST_ANSWERER_OWNER
					}
					data, err := proto.Marshal(decisionAnswer(by, false))
					if err != nil {
						t.Fatal(err)
					}
					exec(t, "UPDATE requests SET outcome=$2,answer=$3 WHERE agent_id=$1", w.id, int32(webv1.RequestOutcome_REQUEST_OUTCOME_DENIED_BY_RULE), data)
				case "owner cancel":
					cancelFilingTurn(t, db, s, w.id)
				case "lead stop":
					f.write(t, func(ctx context.Context, tx *store.Tx) error { return s.StopWorker(ctx, tx, f.machine, lead.id, w.id) })
				}
				outcome = cancelled
			case "cancel alone":
				outcome = cancelled
			case "usage limit":
				outcome = linkv1.TurnOutcome_TURN_OUTCOME_NO_USAGE_LEFT
			case "refused turn":
				outcome = linkv1.TurnOutcome_TURN_OUTCOME_REFUSED
			case "signed out":
				outcome = linkv1.TurnOutcome_TURN_OUTCOME_SIGNED_OUT
			case "owner question":
				if _, err := f.askOwner(t, w, &linkv1.AskOwnerRequest{Question: "Which input?"}); err != nil {
					t.Fatal(err)
				}
			case "lead question":
				f.write(t, func(ctx context.Context, tx *store.Tx) error {
					_, err := b.Post(ctx, tx, w.id, &linkv1.PostRequest{Kind: linkv1.PostKind_POST_KIND_QUESTION, NeedsReply: true, ToLead: true, Text: "Which input?"})
					return err
				})
			case "filed":
				exec(t, "UPDATE tasks SET state='done',holder_agent_id=NULL WHERE id=$1", task)
			}
			end(t, w, 1, outcome)
			if scenario == "stopped" {
				exec(t, "UPDATE agents SET state='stopped' WHERE id=$1", w.id)
			}
			s = restart()
			if scenario == "account empty" {
				s.SetUsageHold(func(context.Context, machines.Querier, string, string) (string, time.Time, bool, error) {
					return "used", time.Now().Add(time.Hour), true, nil
				})
			}
			if scenario == "sign-in refused" {
				s.SetSignIns(agents.SignInHooks{StartStanding: func(context.Context, machines.Querier, string, string, string) (agents.StartStanding, error) {
					return agents.StartStanding{Refused: "Refused."}, nil
				}})
			}
			check := func(reminders, notices int) uint64 {
				t.Helper()
				for range 2 {
					if err := s.Sweep(t.Context(), time.Now()); err != nil {
						t.Fatal(err)
					}
				}
				var turn uint64
				var count, posts int
				f.write(t, func(ctx context.Context, tx *store.Tx) error {
					if err := tx.QueryRow(ctx, `SELECT count(*),coalesce(max(turn),0) FROM thread_items WHERE agent_id=$1 AND origin='lgtm_studio' AND text LIKE '%finish_task%' AND text LIKE '%block%'`, w.id).Scan(&count, &turn); err != nil {
						return err
					}
					return tx.QueryRow(ctx, `SELECT count(*) FROM posts p JOIN thread_items i ON i.post_id=p.id
 WHERE p.task_id=$1 AND i.agent_id=$2 AND p.text LIKE '%Check parser%' AND p.text LIKE '%read_worker%'`, task, lead.id).Scan(&posts)
				})
				if count != reminders || posts != notices {
					t.Fatalf("Got %d reminders and %d notices, want %d and %d.", count, posts, reminders, notices)
				}
				return turn
			}
			switch scenario {
			case "verdict", "automatic refusal", "builder claim", "rule denial", "runner refusal":
				turn := check(1, 0)
				s = restart()
				if scenario == "builder claim" {
					exec(t, "UPDATE tasks SET state='done',holder_agent_id=NULL WHERE id=$1", task)
				}
				if scenario == "automatic refusal" {
					f.denyFilingCommand(t, w, turn, 2)
					end(t, w, turn, cancelled)
				} else {
					end(t, w, turn, finished)
				}
				if scenario == "builder claim" {
					check(1, 0)
					return
				}
				check(1, 1)
				s = restart()
				check(1, 1)
				if scenario == "verdict" {
					exec(t, "INSERT INTO task_events(task_id,number,kind,agent_id,by_owner) VALUES($1,2,3,$2,false)", task, w.id)
					check(2, 1)
				}
			default:
				check(0, 0)
			}
			exec(t, "UPDATE tasks SET state='done',holder_agent_id=NULL WHERE id=$1", task)
		})
	}
}

// Exercise the authenticated cancellation path after the automatic denial.
func cancelFilingTurn(t *testing.T, db *store.Store, service *agents.Service, worker string) {
	t.Helper()
	sessions := auth.NewSessions(db, auth.Password{})
	credential, err := sessions.Issue(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewUnstartedServer(nil)
	origins, err := auth.NewOriginPolicy("http://"+server.Listener.Addr().String(), nil)
	if err != nil {
		t.Fatal(err)
	}
	server.Config.Handler = api.NewHandler(api.Options{Origins: origins, Sessions: sessions, Agents: service})
	server.Start()
	defer server.Close()
	client := lgtmv1connect.NewAgentServiceClient(server.Client(), server.URL)
	req := connect.NewRequest(&webv1.CancelReplyRequest{AgentId: worker, Turn: 1})
	req.Header().Set(store.RequestKeyHeader, newID(t))
	req.Header().Add("Cookie", (&http.Cookie{Name: auth.CookieName, Value: credential}).String())
	if _, err := client.CancelReply(t.Context(), req); err != nil {
		t.Fatal(err)
	}
}

func (f *fixture) denyFilingCommand(t *testing.T, w testAgent, turn, number uint64) {
	t.Helper()
	before := f.commands.count()
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		ask := &linkv1.RequestAsked{AgentId: w.id, StartId: w.start, RunId: w.run, Turn: turn, Request: number, Body: command("node scripts/check-private.mjs")}
		return f.service.ApplyRequestAsked(ctx, tx, f.machine, &linkv1.Event{Report: &linkv1.Event_RequestAsked{RequestAsked: ask}})
	})
	if f.commands.count() != before+1 || f.commands.commands[before].GetAnswerRequest().GetDecision() != linkv1.RequestDecision_REQUEST_DECISION_DENY {
		t.Fatal("The command was not denied.")
	}
}
