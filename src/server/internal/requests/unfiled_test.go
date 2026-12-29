package requests

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/actions"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/api"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/architecture"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/board"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/harnesssettings"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/modelpolicy"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/settings"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/signins"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest/migrated"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/testruns"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/usage"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
)

type filingCommands struct{ *commandsDouble }

func (filingCommands) ReplaceCommand(context.Context, *store.Tx, string, string, bool) error {
	return nil
}

func TestUnfiled(t *testing.T) {
	filingBackends(t, testFilingSweep)
}

func filingBackends(t *testing.T, run func(*testing.T, *store.Store)) {
	for _, backend := range filingDatabases {
		t.Run(backend, func(t *testing.T) {
			t.Parallel()
			run(t, filingStore(t, backend))
		})
	}
}

var filingDatabases = []string{"PostgreSQL", "SQLite"}

func filingParts() []store.Migrations {
	return []store.Migrations{auth.Migrations(), machines.Migrations(), link.Migrations(), projects.Migrations(), workflow.Migrations(), agents.Migrations(), Migrations(), board.Migrations(), testruns.Migrations(), actions.Migrations(), modelpolicy.Migrations(), signins.Migrations(), settings.Migrations(), harnesssettings.Migrations(), usage.Migrations(), architecture.Migrations()}
}

func filingStore(t *testing.T, backend string) *store.Store {
	t.Helper()
	parts := filingParts()
	if backend == "SQLite" {
		return migrated.OpenSQLite(t, parts...)
	}
	return migrated.NewStore(t, "unfiled", parts...)
}

func testFilingSweep(t *testing.T, db *store.Store) {
	f := fixtureOnStore(t, db, nil)
	lead := f.agent(t, "", levelAsk)
	b := board.New(db, f.registry, nil)
	restart := func() *agents.Service {
		s := agents.NewService(db, nil, f.registry, filingCommands{f.commands}, nil, nil, t.Context())
		s.WorkerBoard = b
		s.SetStallHooks(agents.StallHooks{PendingRuns: []agents.RunPending{testruns.RunPending, actions.RunPending}})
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
		"test running", "test notice pending", "action running", "action notice pending",
		"expired reminder", "review returned", "sprint takeover", "stopped lead", "failed lead",
		"handoff", "answered handoff", "old question", "cancel then finish",
	} {
		t.Run(scenario, func(t *testing.T) {
			w := f.agent(t, lead.id, levelReadOnly)
			task := newID(t)
			kind, assignment := linkv1.TaskKind_TASK_KIND_REVIEW, webv1.TaskEventKind_TASK_EVENT_KIND_ASSIGNED
			if scenario == "builder claim" || scenario == "review returned" {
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
			case "cancel then finish":
				cancelFilingTurn(t, db, s, w.id)
			case "test running", "test notice pending":
				exec(t, `INSERT INTO test_runs(id,repository_id,agent_id,agent_machine_id,class,scope,tree_id,with_changes,source_bytes,source_sha256,definition,definition_sha256,definition_differs,state)
 SELECT $1,repository_id,$2,machine_id,'check',1,'tree',false,0,$3,'',$3,false,'running' FROM projects WHERE id=$4`, newID(t), w.id, make([]byte, 32), f.project)
				if scenario == "test notice pending" {
					exec(t, "UPDATE test_runs SET state='passed',finished_at=transaction_timestamp(),notice_pending=true WHERE agent_id=$1", w.id)
				}
			case "action running", "action notice pending":
				exec(t, `INSERT INTO action_runs(id,repository_id,path,name,commit,branch,machine_id,checkout_path,starter,starter_agent_id,state)
 SELECT $1,repository_id,'check.yml','Check',$2,'main',machine_id,$3,'agent',$4,2 FROM projects WHERE id=$5`, newID(t), strings.Repeat("a", 40), checkout, w.id, f.project)
				if scenario == "action notice pending" {
					exec(t, "UPDATE action_runs SET state=3,ended_at=transaction_timestamp(),notice_pending=true WHERE starter_agent_id=$1", w.id)
				}
			case "handoff", "answered handoff":
				f.write(t, func(ctx context.Context, tx *store.Tx) error {
					post, err := b.Post(ctx, tx, w.id, &linkv1.PostRequest{Kind: linkv1.PostKind_POST_KIND_HANDOFF, ActionRequired: true, ToLead: true, Text: "Merge the parser."})
					if err == nil && scenario == "answered handoff" {
						_, err = b.Post(ctx, tx, lead.id, &linkv1.PostRequest{Kind: linkv1.PostKind_POST_KIND_NOTE, ReplyToPostId: &post.PostId, Text: "Merged."})
					}
					return err
				})
			case "lead question", "old question":
				f.write(t, func(ctx context.Context, tx *store.Tx) error {
					_, err := b.Post(ctx, tx, w.id, &linkv1.PostRequest{Kind: linkv1.PostKind_POST_KIND_QUESTION, NeedsReply: true, ToLead: true, Text: "Which input?"})
					return err
				})
				if scenario == "old question" {
					exec(t, "UPDATE posts SET sent_at=sent_at - interval '1 hour' WHERE author_agent_id=$1", w.id)
				}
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
			recipient := lead.id
			now := time.Now()
			check := func(reminders, notices int) uint64 {
				t.Helper()
				for range 2 {
					if err := s.Sweep(t.Context(), now); err != nil {
						t.Fatal(err)
					}
				}
				var turn uint64
				var count, posts, notified int
				f.write(t, func(ctx context.Context, tx *store.Tx) error {
					if err := tx.QueryRow(ctx, `SELECT count(*),coalesce(max(turn),0) FROM thread_items WHERE agent_id=$1 AND origin='lgtm_studio' AND text LIKE '%finish_task%' AND text LIKE '%block%'`, w.id).Scan(&count, &turn); err != nil {
						return err
					}
					if err := tx.QueryRow(ctx, "SELECT count(*) FROM task_filing_reminders WHERE task_id=$1 AND notified", task).Scan(&notified); err != nil {
						return err
					}
					return tx.QueryRow(ctx, `SELECT count(*) FROM posts p JOIN thread_items i ON i.post_id=p.id
 WHERE p.task_id=$1 AND i.agent_id=$2 AND p.text LIKE '%Check parser%' AND p.text LIKE '%read_worker%'`, task, recipient).Scan(&posts)
				})
				if count != reminders || posts != notices || notified != notices {
					t.Fatalf("Got %d reminders and %d notices (%d marked notified), want %d and %d.", count, posts, notified, reminders, notices)
				}
				return turn
			}
			switch scenario {
			case "test running", "test notice pending":
				check(0, 0)
				exec(t, "UPDATE test_runs SET state='passed',finished_at=transaction_timestamp(),notice_pending=false WHERE agent_id=$1", w.id)
				turn := check(1, 0)
				exec(t, "UPDATE test_runs SET state='running',finished_at=NULL WHERE agent_id=$1", w.id)
				end(t, w, turn, finished)
				check(1, 0)
				exec(t, "UPDATE test_runs SET state='passed',finished_at=transaction_timestamp() WHERE agent_id=$1", w.id)
				check(1, 1)
			case "action running", "action notice pending":
				check(0, 0)
				exec(t, "UPDATE action_runs SET state=3,ended_at=transaction_timestamp(),notice_pending=false WHERE starter_agent_id=$1", w.id)
				check(1, 0)
			case "handoff":
				check(0, 0)
				now = now.Add(16 * time.Minute)
				check(1, 0)
			case "answered handoff", "old question":
				check(1, 0)
			case "expired reminder":
				turn := check(1, 0)
				cmd := f.commands.commands[f.commands.count()-1]
				if cmd.GetPrompt().GetAgentId() != w.id || cmd.GetPrompt().GetTurn() != turn {
					t.Fatal("Missing reminder prompt.")
				}
				f.write(t, func(ctx context.Context, tx *store.Tx) error {
					return s.SettleCommand(ctx, tx, link.Settlement{MachineID: f.machine, Command: cmd, Outcome: link.OutcomeExpired})
				})
				s = restart()
				check(1, 1)
			case "review returned":
				turn := check(1, 0)
				exec(t, `INSERT INTO task_events(task_id,number,kind,agent_id,by_owner,at)
 SELECT $1,2,$2,$3,false,began_at FROM thread_items WHERE agent_id=$4 AND turn=$5 AND kind='user'`, task, int32(webv1.TaskEventKind_TASK_EVENT_KIND_REVIEWED), lead.id, w.id, int64(turn))
				end(t, w, turn, finished)
				check(2, 0)
			case "sprint takeover", "stopped lead", "failed lead":
				turn := check(1, 0)
				next := f.agent(t, lead.id, levelAsk)
				end(t, next, 1, finished)
				recipient = next.id
				exec(t, "UPDATE agents SET role='team_lead' WHERE id=$1", next.id)
				exec(t, "INSERT INTO teams(id,project_id,number,name,sprint_ids) VALUES($1,$2,$3,'Parser',$4)", next.id, f.project, i+1, []string{"sprint"})
				defer exec(t, "DELETE FROM teams WHERE id=$1", next.id)
				end(t, w, turn, finished)
				if scenario != "sprint takeover" {
					if scenario == "failed lead" {
						exec(t, "UPDATE agents SET state='failed',failure_reason='machine_did_not_answer' WHERE id=$1", next.id)
					} else {
						exec(t, "UPDATE agents SET state='stopped' WHERE id=$1", next.id)
					}
					check(1, 0)
					exec(t, "UPDATE agents SET state='idle',failure_reason=NULL WHERE id=$1", next.id)
				}
				check(1, 1)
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

// Exercise the authenticated cancellation path even when the runner reports a normal finish.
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
