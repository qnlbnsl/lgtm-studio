package app

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/board"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/requests"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
)

const (
	workSignIn  = "0199aaaa-0000-7000-8000-000000000001"
	spareSignIn = "0199aaaa-0000-7000-8000-000000000002"
	checkedText = "The sign-in Work is being checked on "
)

// signInWait is a machine with Codex whose accounts Studio holds, and the queue of waiting starts.
type signInWait struct {
	*projectApp
	machine string
	peer    *projectPeer
	request *webv1.CreateProjectRequest
	exec    func(statement string, args ...any)
	text    func(query string, args ...any) string
	// models is the list that the machine reported for Codex.
	models []byte
}

func signInWaits(t *testing.T, limit uint32, run func(*testing.T, *signInWait)) {
	for _, backend := range []string{"PostgreSQL", "SQLite"} {
		t.Run(backend, func(t *testing.T) {
			t.Parallel()
			w := &signInWait{}
			if backend == "PostgreSQL" {
				w.projectApp = startProjectApp(t)
				w.exec = func(statement string, args ...any) {
					t.Helper()
					if _, err := w.obs.Exec(t.Context(), statement, args...); err != nil {
						t.Fatal(err)
					}
				}
				w.text = func(query string, args ...any) string {
					t.Helper()
					return storetest.Scalar[string](t, w.obs, query, args...)
				}
			} else {
				owner := appClient(t)
				var db *store.Store
				w.projectApp = sqliteServices(t, filepath.Join(t.TempDir(), "waits.sqlite"), owner, fixturePassword, func(d *store.Store, _ *requests.Service, _ *board.Board) { db = d })
				signIn(t, owner, w.cfg)
				w.exec = func(statement string, args ...any) {
					t.Helper()
					sqliteCheck(t, db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
						_, err := tx.Exec(ctx, statement, args...)
						return err
					}))
				}
				w.text = func(query string, args ...any) (value string) {
					t.Helper()
					sqliteCheck(t, w.tryQueue(t.Context()))
					sqliteCheck(t, db.Read(t.Context(), func(ctx context.Context, q *store.ReadTx) error {
						return q.QueryRow(ctx, query, args...).Scan(&value)
					}))
					return value
				}
			}
			machine := w.join(t)
			w.machine = machine.ID
			facts := appLeadFacts()
			facts.AgentLimit = limit
			w.peer = w.onlineWithFacts(t, machine, facts)
			sqliteDescribeHarness(t, w.peer)
			folder := projectFacts("/work/waits", "waits", "https://git.example.test/team/waits")
			added := requireProjectAdd(t, w.add(t, w.peer, machine.ID, "/work/waits", "waits-folder", nil, folder), machine.ID, "/work/waits")
			w.request = &webv1.CreateProjectRequest{RunnerId: machine.ID, RepositoryId: added.Repository.Id, Harness: "codex",
				Kind: webv1.ProjectKind_PROJECT_KIND_WORK, Goal: "Sort the books."}
			choice := &webv1.HarnessChoice{}
			var saved []byte
			if w.obs != nil {
				saved = storetest.Scalar[[]byte](t, w.obs, "SELECT result FROM harness_choices WHERE machine_id=$1 AND harness='codex'", w.machine)
			} else {
				saved = []byte(w.text("SELECT result FROM harness_choices WHERE machine_id=$1 AND harness='codex'", w.machine))
			}
			var err error
			if err = proto.Unmarshal(saved, choice); err == nil {
				w.models, err = proto.Marshal(choice.GetDescription())
			}
			sqliteCheck(t, err)
			run(t, w)
		})
	}
}

func (w *signInWait) account(id, name string, position int) {
	w.exec(`INSERT INTO sign_ins(id,harness,name,position,registry_id,kind,has_token,sync_session,document_revision,added_at,secret_changed_at)
VALUES($1,'codex',$2,$3,'codex-acp','subscription',true,true,1,now(),now())`, id, name, position)
	w.state(id, "not_checked", 0, nil)
}

// state is the answer of the machine. The retry of the next century keeps the server from asking the
// machine itself, which would answer with a real account.
func (w *signInWait) state(id, state string, failure webv1.RegistryCheckFailure, models []byte) {
	w.exec(`INSERT INTO sign_in_machines(sign_in_id,harness,machine_id,state,session_revision,check_failure,harness_description,description_revision,checked_at,retry_revision,retry_after)
VALUES($1,'codex',$2,$3,1,$4,$5,1,now(),1,'2099-01-01 00:00:00+00') ON CONFLICT(sign_in_id,machine_id) DO UPDATE SET state=EXCLUDED.state,check_failure=EXCLUDED.check_failure,
harness_description=EXCLUDED.harness_description`, id, w.machine, state, int32(failure), models)
}

func (w *signInWait) create(t *testing.T, key string, change func(*webv1.CreateProjectRequest)) *webv1.CreateProjectResponse {
	t.Helper()
	msg := proto.CloneOf(w.request)
	change(msg)
	reply, err := w.web.CreateProject(t.Context(), projectRequest(msg, key))
	if err != nil {
		t.Fatalf("The start %s: %v", key, err)
	}
	return reply.Msg
}

func (w *signInWait) queued(t *testing.T, lead, state, reason string) {
	t.Helper()
	const query = "SELECT coalesce((SELECT state || ' ' || reason FROM workflow_queued_starts WHERE lead_agent_id=$1),'none')"
	want, got := state+" "+reason, ""
	defer func() {
		if got != want {
			t.Logf("The start of the lead is %q.", got)
		}
	}()
	storetest.Poll(t, "the waiting start "+want, func() bool { got = w.text(query, lead); return got == want })
}

const authRefused = webv1.RegistryCheckFailure_REGISTRY_CHECK_FAILURE_AUTH_REQUIRED

// A machine that has not answered about an account accepts the start. The lead waits with that reason and
// without a model, and it starts by itself when the machine answers that the account works.
func TestStartWaitsForTheAnswerAboutItsSignIn(t *testing.T) {
	t.Parallel()
	signInWaits(t, 8, func(t *testing.T, w *signInWait) {
		w.account(workSignIn, "Work", 1)
		name := w.text("SELECT name FROM machines WHERE id=$1", w.machine)
		waits := checkedText + name + "."
		for _, start := range []struct {
			key    string
			change func(*webv1.CreateProjectRequest)
		}{
			{"harness", func(*webv1.CreateProjectRequest) {}},
			{"account", func(m *webv1.CreateProjectRequest) { m.SignInId = proto.String(workSignIn) }},
			{"default", func(m *webv1.CreateProjectRequest) { m.Harness = "" }},
			{"account default", func(m *webv1.CreateProjectRequest) {
				m.SignInId, m.OwnerHarnessDefault, m.RunMode = proto.String(workSignIn), true, webv1.RunMode_RUN_MODE_ACP.Enum()
			}},
		} {
			created := w.create(t, start.key, start.change)
			w.queued(t, created.LeadAgentId, "waiting", waits)
			if got := w.text("SELECT state || ' ' || coalesce(model_id,'no model') || ' ' || coalesce(start_id,'no start') FROM agents WHERE id=$1", created.LeadAgentId); got != "starting no model no start" || created.ModelResolution != nil {
				t.Fatalf("The waiting lead of %s: %s, %v", start.key, got, created.ModelResolution)
			}
			if start.key == "harness" {
				// A check that errored is no refusal. Neither is an account whose list of models is on its way.
				w.state(workSignIn, "refused", webv1.RegistryCheckFailure_REGISTRY_CHECK_FAILURE_OPEN_SESSION, nil)
				w.queued(t, created.LeadAgentId, "waiting", "The check of the sign-in Work errored on "+name+".")
				w.state(workSignIn, "works", 0, nil)
				w.queued(t, created.LeadAgentId, "waiting", waits)
			}

			w.state(workSignIn, "works", 0, w.models)
			w.queued(t, created.LeadAgentId, "started", "")
			lead := w.peer.receive(t).GetCommand().GetStartAgent()
			if lead.GetAgentId() != created.LeadAgentId || lead.GetSignInId() != workSignIn {
				t.Fatalf("The lead of %s started with %v", start.key, lead)
			}
			// The harness itself chooses the model of an account that the owner named without one.
			if model := map[bool]string{true: "", false: "gpt-6.1-sol"}[start.key == "account default"]; lead.GetModelId() != model || (lead.GetLaunchPolicy() == nil) != (model == "") {
				t.Fatalf("The lead of %s started with the model %q", start.key, lead.GetModelId())
			}
			w.state(workSignIn, "not_checked", 0, nil)
		}
	})
}

// A refusal that arrives while the lead waits ends the wait. The lead failed for its sign-in, and Resume
// starts it with the harness that the owner chose.
func TestStartThatWaitedIsRefusedWithItsSignIn(t *testing.T) {
	t.Parallel()
	signInWaits(t, 4, func(t *testing.T, w *signInWait) {
		w.account(workSignIn, "Work", 1)
		name := w.text("SELECT name FROM machines WHERE id=$1", w.machine)
		created := w.create(t, "refused", func(*webv1.CreateProjectRequest) {})
		w.queued(t, created.LeadAgentId, "waiting", checkedText+name+".")
		w.state(workSignIn, "refused", authRefused, nil)
		refusal := "Codex is signed out on " + name + ". The provider refused the sign-in Work."
		w.queued(t, created.LeadAgentId, "refused", refusal)
		w.failed(t, created)
		_, err := w.agents().ResumeAgent(t.Context(), projectRequest(&webv1.ResumeAgentRequest{AgentId: created.LeadAgentId}, "resume-refused"))
		if connect.CodeOf(err) != connect.CodeFailedPrecondition || connectMessage(err) != refusal {
			t.Fatalf("The resume with a refused sign-in: %v", err)
		}
		w.state(workSignIn, "works", 0, w.models)
		if _, err := w.agents().ResumeAgent(t.Context(), projectRequest(&webv1.ResumeAgentRequest{AgentId: created.LeadAgentId}, "resume")); err != nil {
			t.Fatal(err)
		}
		if lead := w.peer.receive(t).GetCommand().GetStartAgent(); lead.GetAgentId() != created.LeadAgentId || lead.GetSignInId() != workSignIn {
			t.Fatalf("The resumed lead: %v", lead)
		}
	})
}

// failed checks that the lead ended for its sign-in before it started, and that nothing was sent.
func (w *signInWait) failed(t *testing.T, created *webv1.CreateProjectResponse) {
	t.Helper()
	if got := w.text("SELECT state || ' ' || coalesce(failure_reason,'') || ' ' || coalesce(start_id,'no start') FROM agents WHERE id=$1 AND failure_before_start", created.LeadAgentId); got != "failed signed_out no start" {
		t.Fatalf("The lead of the refused start: %s", got)
	}
}

// The machine is full when two starts begin to wait, and the provider refuses the sign-in of the older
// one. When a place opens, that start ends with its real reason, and the younger one gets the place.
func TestFullMachineNamesTheRefusedSignIn(t *testing.T) {
	t.Parallel()
	signInWaits(t, 1, func(t *testing.T, w *signInWait) {
		w.account(workSignIn, "Work", 1)
		w.account(spareSignIn, "Spare", 2)
		w.state(workSignIn, "works", 0, w.models)
		w.state(spareSignIn, "works", 0, w.models)
		with := func(id string) func(*webv1.CreateProjectRequest) {
			return func(m *webv1.CreateProjectRequest) { m.SignInId = &id }
		}
		first := w.create(t, "first", with(spareSignIn))
		w.peer.receive(t)
		older, younger := w.create(t, "older", with(workSignIn)), w.create(t, "younger", with(spareSignIn))
		const full = "The machine has reached its agent limit."
		w.queued(t, older.LeadAgentId, "waiting", full)
		w.queued(t, younger.LeadAgentId, "waiting", full)
		w.state(workSignIn, "refused", authRefused, nil)
		w.exec("UPDATE agents SET state='stopped', holds_folder=false, active_turn=NULL WHERE id=$1", first.LeadAgentId)
		w.queued(t, older.LeadAgentId, "refused", "Codex is signed out on "+w.text("SELECT name FROM machines WHERE id=$1", w.machine)+". The provider refused the sign-in Work.")
		w.failed(t, older)
		w.queued(t, younger.LeadAgentId, "started", "")
		if lead := w.peer.receive(t).GetCommand().GetStartAgent(); lead.GetAgentId() != younger.LeadAgentId {
			t.Fatalf("The place went to %v", lead)
		}
	})
}

// A second account of the harness that works leads the start, whatever the first one says.
func TestSecondAccountLeadsTheStart(t *testing.T) {
	t.Parallel()
	signInWaits(t, 4, func(t *testing.T, w *signInWait) {
		w.account(workSignIn, "Work", 1)
		w.account(spareSignIn, "Spare", 2)
		w.state(workSignIn, "refused", authRefused, nil)
		w.state(spareSignIn, "works", 0, w.models)
		created := w.create(t, "second", func(*webv1.CreateProjectRequest) {})
		if lead := w.peer.receive(t).GetCommand().GetStartAgent(); lead.GetAgentId() != created.LeadAgentId || lead.GetSignInId() != spareSignIn {
			t.Fatalf("The lead: %v", lead)
		}
	})
}

// machineSays saves the description of Codex as the machine-wide choice, which outlives a sign-in.
func (w *signInWait) machineSays(t *testing.T, description *webv1.HarnessDescription) {
	t.Helper()
	data, err := proto.Marshal(&webv1.HarnessChoice{RunnerId: w.machine, Harness: "codex", Result: &webv1.HarnessChoice_Description{Description: description}})
	sqliteCheck(t, err)
	w.exec("UPDATE harness_choices SET result=$2 WHERE machine_id=$1 AND harness='codex'", w.machine, data)
}

// described is the reported list of models of Codex after a change.
func (w *signInWait) described(t *testing.T, change func(*webv1.HarnessDescription)) *webv1.HarnessDescription {
	t.Helper()
	description := &webv1.HarnessDescription{}
	sqliteCheck(t, proto.Unmarshal(w.models, description))
	change(description)
	return description
}

func (w *signInWait) canResume(t *testing.T, lead string) bool {
	t.Helper()
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	watch, err := w.agents().WatchAgents(ctx, connect.NewRequest(&webv1.WatchAgentsRequest{}))
	sqliteCheck(t, err)
	defer watch.Close()
	if !watch.Receive() {
		t.Fatal(watch.Err())
	}
	for _, agent := range watch.Msg().GetAll().GetAgents() {
		if agent.Id == lead {
			return agent.CanResume
		}
	}
	t.Fatal("The lead is not on the watch.")
	return false
}

func (w *signInWait) resume(t *testing.T, lead, key string) error {
	t.Helper()
	_, err := w.agents().ResumeAgent(t.Context(), projectRequest(&webv1.ResumeAgentRequest{AgentId: lead}, key))
	return err
}

// resumesWith checks that the page can offer Resume, and that Resume starts the lead with the account.
func (w *signInWait) resumesWith(t *testing.T, lead, key, account string) {
	t.Helper()
	if !w.canResume(t, lead) {
		t.Errorf("The page offers no Resume before %s.", key)
	}
	if err := w.resume(t, lead, key); err != nil {
		t.Fatalf("The resume %s: %v", key, err)
	}
	if start := w.peer.receive(t).GetCommand().GetStartAgent(); start.GetAgentId() != lead || start.GetSignInId() != account {
		t.Fatalf("The resume %s started %v", key, start)
	}
}

// refusesResume checks that the page and the call both refuse, the call with its reason.
func (w *signInWait) refusesResume(t *testing.T, lead, key, reason string) {
	t.Helper()
	if w.canResume(t, lead) {
		t.Errorf("The page offers a Resume that the server refuses before %s.", key)
	}
	if err := w.resume(t, lead, key); connect.CodeOf(err) != connect.CodeFailedPrecondition || connectMessage(err) != reason {
		t.Fatalf("The resume %s: %v, want %q", key, err, reason)
	}
}

// The account that the owner picked stays the only one of the lead: no other account that works takes its
// place in the wait or at Resume. Without a pick, the account that works takes over.
func TestChosenAccountIsNeverSwapped(t *testing.T) {
	t.Parallel()
	signInWaits(t, 8, func(t *testing.T, w *signInWait) {
		w.account(workSignIn, "Work", 1)
		w.account(spareSignIn, "Spare", 2)
		w.exec("UPDATE sign_in_machines SET preferred=true WHERE sign_in_id=$1", spareSignIn)
		name := w.text("SELECT name FROM machines WHERE id=$1", w.machine)
		refusal := "Codex is signed out on " + name + ". The provider refused the sign-in Work."
		pick := func(m *webv1.CreateProjectRequest) { m.SignInId = proto.String(workSignIn) }
		chosen := w.create(t, "chosen", pick)
		shown := w.create(t, "shown", func(m *webv1.CreateProjectRequest) { pick(m); m.SignInPreferred = true })
		w.queued(t, chosen.LeadAgentId, "waiting", checkedText+name+".")
		w.state(spareSignIn, "works", 0, w.models)
		w.queued(t, shown.LeadAgentId, "started", "")
		if start := w.peer.receive(t).GetCommand().GetStartAgent(); start.GetAgentId() != shown.LeadAgentId || start.GetSignInId() != spareSignIn {
			t.Fatalf("The start without a pick: %v", start)
		}
		w.queued(t, chosen.LeadAgentId, "waiting", checkedText+name+".")
		w.state(workSignIn, "refused", authRefused, nil)
		w.queued(t, chosen.LeadAgentId, "refused", refusal)
		w.failed(t, chosen)
		w.refusesResume(t, chosen.LeadAgentId, "resume-refused", refusal)
		described := new(webv1.HarnessDescription)
		if err := proto.Unmarshal(w.models, described); err != nil {
			t.Fatal(err)
		}
		change := projectRequest(&webv1.SetAgentChoicesRequest{AgentId: chosen.LeadAgentId, ModelId: described.Models[0].Id, SignInId: proto.String(spareSignIn)}, "change")
		if _, err := w.agents().SetAgentChoices(t.Context(), change); connect.CodeOf(err) != connect.CodeFailedPrecondition {
			t.Fatalf("A change that no start would use was accepted: %v", err)
		}
		w.exec("UPDATE sign_ins SET enabled=false WHERE id=$1", workSignIn)
		w.refusesResume(t, chosen.LeadAgentId, "resume-off", "The sign-in Work is turned off.")
		w.exec("UPDATE sign_ins SET enabled=true WHERE id=$1", workSignIn)
		w.state(workSignIn, "works", 0, w.models)
		w.resumesWith(t, chosen.LeadAgentId, "resume", workSignIn)
		// The pick stays after the first start as well.
		w.exec("UPDATE agents SET state='stopped', holds_folder=false, active_turn=NULL WHERE id=$1 OR id=$2", chosen.LeadAgentId, shown.LeadAgentId)
		w.state(workSignIn, "refused", authRefused, nil)
		w.refusesResume(t, chosen.LeadAgentId, "resume-again", refusal)
		w.resumesWith(t, shown.LeadAgentId, "resume-shown", spareSignIn)
	})
}

// ownerDefault asks for the harness's own default model. The page then names the account that it showed, and
// says whether the owner picked it.
func ownerDefault(picked bool) func(*webv1.CreateProjectRequest) {
	return func(m *webv1.CreateProjectRequest) {
		m.SignInId, m.OwnerHarnessDefault, m.RunMode = proto.String(workSignIn), true, webv1.RunMode_RUN_MODE_ACP.Enum()
		m.SignInPreferred = !picked
	}
}

func (w *signInWait) starts(t *testing.T, lead, account string) {
	t.Helper()
	if start := w.peer.receive(t).GetCommand().GetStartAgent(); start.GetAgentId() != lead || start.GetSignInId() != account || start.GetLaunchPolicy() != nil || start.GetModelId() != "" {
		t.Fatalf("The start with the harness default and %s: %v", account, start)
	}
}

// A pick of only a harness is no pick of an account: another account of the harness leads the start at once,
// after a wait and at Resume.
func TestPickedHarnessTakesAnyAccount(t *testing.T) {
	t.Parallel()
	signInWaits(t, 8, func(t *testing.T, w *signInWait) {
		w.account(workSignIn, "Work", 1)
		w.account(spareSignIn, "Spare", 2)
		name := w.text("SELECT name FROM machines WHERE id=$1", w.machine)
		waiting := w.create(t, "waiting", ownerDefault(false)).LeadAgentId
		w.queued(t, waiting, "waiting", checkedText+name+".")
		w.state(spareSignIn, "works", 0, w.models)
		w.queued(t, waiting, "started", "")
		w.starts(t, waiting, spareSignIn)
		w.starts(t, w.create(t, "at-once", ownerDefault(false)).LeadAgentId, spareSignIn)

		w.state(spareSignIn, "not_checked", 0, nil)
		ended := w.create(t, "ended", ownerDefault(false))
		w.state(workSignIn, "refused", authRefused, nil)
		w.queued(t, ended.LeadAgentId, "waiting", "The sign-in Spare is being checked on "+name+".")
		w.state(spareSignIn, "refused", authRefused, nil)
		refusal := "Codex is signed out on " + name + ". The provider refused the sign-in Work."
		w.queued(t, ended.LeadAgentId, "refused", refusal)
		w.failed(t, ended)
		w.refusesResume(t, ended.LeadAgentId, "both-refused", refusal)
		w.state(spareSignIn, "works", 0, w.models)
		w.resumesWith(t, ended.LeadAgentId, "spare", spareSignIn)
		// The account that a start received is no pick either.
		w.exec("UPDATE agents SET state='stopped', session_id='kept', holds_folder=false, active_turn=NULL WHERE id=$1", ended.LeadAgentId)
		w.state(spareSignIn, "refused", authRefused, nil)
		w.state(workSignIn, "works", 0, w.models)
		w.resumesWith(t, ended.LeadAgentId, "work", workSignIn)
	})
}

// An account that the owner picked binds a lead with the harness's default model, until the account is removed.
func TestPickedAccountBindsTheHarnessDefault(t *testing.T) {
	t.Parallel()
	signInWaits(t, 8, func(t *testing.T, w *signInWait) {
		w.account(workSignIn, "Work", 1)
		w.account(spareSignIn, "Spare", 2)
		w.exec("UPDATE sign_in_machines SET preferred=true WHERE sign_in_id=$1", spareSignIn)
		w.state(spareSignIn, "works", 0, w.models)
		name := w.text("SELECT name FROM machines WHERE id=$1", w.machine)
		lead := w.create(t, "picked", ownerDefault(true)).LeadAgentId
		w.queued(t, lead, "waiting", checkedText+name+".")
		w.state(workSignIn, "refused", authRefused, nil)
		refusal := "Codex is signed out on " + name + ". The provider refused the sign-in Work."
		w.queued(t, lead, "refused", refusal)
		w.refusesResume(t, lead, "refused", refusal)
		w.exec("DELETE FROM sign_in_machines WHERE sign_in_id=$1", workSignIn)
		w.exec("DELETE FROM sign_ins WHERE id=$1", workSignIn)
		w.resumesWith(t, lead, "removed", spareSignIn)
	})
}

// The machine's own login of another harness of the model order lets a lead resume, as it lets one start.
func TestResumeUsesTheLoginOfTheMachine(t *testing.T) {
	t.Parallel()
	signInWaits(t, 8, func(t *testing.T, w *signInWait) {
		w.exec(`INSERT INTO sign_ins(id,harness,name,position,registry_id,kind,has_token,sync_session,document_revision,added_at,secret_changed_at)
VALUES($1,'claude','Work',1,'claude-acp','subscription',true,true,1,now(),now())`, workSignIn)
		says := func(harness string, description *webv1.HarnessDescription) {
			t.Helper()
			data, err := proto.Marshal(&webv1.HarnessChoice{RunnerId: w.machine, Harness: harness, Result: &webv1.HarnessChoice_Description{Description: description}})
			sqliteCheck(t, err)
			w.exec("INSERT INTO harness_choices(id,machine_id,harness,present,result) VALUES($1,$2,$3,true,$4)", w.machine+harness, w.machine, harness, data)
		}
		says("claude", &webv1.HarnessDescription{})
		w.exec("INSERT INTO sign_in_machines(sign_in_id,harness,machine_id,state,session_revision,checked_at,retry_revision,retry_after) VALUES($1,'claude',$2,'not_checked',1,now(),1,'2099-01-01 00:00:00+00')", workSignIn, w.machine)
		w.machineSays(t, &webv1.HarnessDescription{})
		name := w.text("SELECT name FROM machines WHERE id=$1", w.machine)
		lead := w.create(t, "claude", func(m *webv1.CreateProjectRequest) { m.Harness = "" }).LeadAgentId
		w.queued(t, lead, "waiting", checkedText+name+".")
		w.exec("UPDATE sign_in_machines SET state='refused',check_failure=$2 WHERE sign_in_id=$1", workSignIn, int32(authRefused))
		refusal := "Claude Code is signed out on " + name + ". The provider refused the sign-in Work."
		w.queued(t, lead, "refused", refusal)
		w.refusesResume(t, lead, "no-login", refusal)
		// The model order of a lead has no model of this harness.
		says("opencode", w.described(t, func(*webv1.HarnessDescription) {}))
		w.refusesResume(t, lead, "not-in-the-order", refusal)
		w.machineSays(t, w.described(t, func(*webv1.HarnessDescription) {}))
		w.resumesWith(t, lead, "login", "")
	})
}

// The record of one agent that Studio cannot read keeps only that agent from Resume. The page still gets
// every agent.
func TestUnreadableRecordKeepsTheWatch(t *testing.T) {
	t.Parallel()
	signInWaits(t, 8, func(t *testing.T, w *signInWait) {
		w.account(workSignIn, "Work", 1)
		w.state(workSignIn, "works", 0, w.models)
		var leads []string
		for _, key := range []string{"request", "selection", "binding", "good"} {
			leads = append(leads, w.create(t, key, func(*webv1.CreateProjectRequest) {}).LeadAgentId)
			w.peer.receive(t)
		}
		w.exec("UPDATE agents SET state='stopped', holds_folder=false, active_turn=NULL")
		w.exec("UPDATE model_policy_resolutions SET request=$2 WHERE launch_id=$1", leads[0], []byte("no request"))
		w.exec("UPDATE agents SET model_selection=$2 WHERE id=$1", leads[1], []byte("\xff"))
		w.exec("UPDATE model_policy_assignments SET resolution=$2 WHERE agent_id=$1", leads[2], []byte("\xff"))
		for range 2 {
			for i, want := range []bool{false, false, true, true} {
				if got := w.canResume(t, leads[i]); got != want {
					t.Errorf("Resume of the agent %d is offered: %t", i, got)
				}
			}
		}
		w.resumesWith(t, leads[3], "resume-good", workSignIn)
	})
}

// A request key belongs to its choice of the account, also when both choices name the same one.
func TestRequestKeyHoldsThePickOfTheAccount(t *testing.T) {
	t.Parallel()
	signInWaits(t, 8, func(t *testing.T, w *signInWait) {
		w.account(workSignIn, "Work", 1)
		shown := func(m *webv1.CreateProjectRequest) { m.SignInId, m.SignInPreferred = proto.String(workSignIn), true }
		first := w.create(t, "same", shown)
		if again := w.create(t, "same", shown); again.LeadAgentId != first.LeadAgentId {
			t.Fatalf("The repeated request made another lead: %v", again)
		}
		msg := proto.CloneOf(w.request)
		msg.SignInId = proto.String(workSignIn)
		_, err := w.web.CreateProject(t.Context(), projectRequest(msg, "same"))
		msg.Goal = "Another goal."
		_, other := w.web.CreateProject(t.Context(), projectRequest(msg, "same"))
		if err == nil || other == nil || err.Error() != other.Error() {
			t.Fatalf("The changed pick: %v. A changed goal: %v", err, other)
		}
	})
}

// The page and the call decide about Resume with the sign-in that the start would use. What the machine
// said about the harness before the sign-in worked counts for neither.
func TestResumeFollowsTheSignInThatIsUsed(t *testing.T) {
	t.Parallel()
	signInWaits(t, 8, func(t *testing.T, w *signInWait) {
		w.account(workSignIn, "Work", 1)
		w.machineSays(t, &webv1.HarnessDescription{})
		created := w.create(t, "old", func(*webv1.CreateProjectRequest) {})
		w.state(workSignIn, "refused", authRefused, nil)
		w.queued(t, created.LeadAgentId, "refused", "Codex is signed out on "+w.text("SELECT name FROM machines WHERE id=$1", w.machine)+". The provider refused the sign-in Work.")
		w.state(workSignIn, "works", 0, w.models)
		w.resumesWith(t, created.LeadAgentId, "resume-old", workSignIn)
	})
}

// A page that is open learns at once that a change of a sign-in lets an ended lead resume or keeps it from it.
func TestOpenPageFollowsTheSignInOfAnEndedLead(t *testing.T) {
	t.Parallel()
	signInWaits(t, 8, func(t *testing.T, w *signInWait) {
		w.account(workSignIn, "Work", 1)
		w.state(workSignIn, "works", 0, w.models)
		lead := w.create(t, "ended", func(*webv1.CreateProjectRequest) {}).LeadAgentId
		w.peer.receive(t)
		w.exec("UPDATE agents SET state='stopped', holds_folder=false, active_turn=NULL WHERE id=$1", lead)
		ctx, stop := context.WithTimeout(t.Context(), 20*time.Second)
		defer stop()
		watch, err := w.agents().WatchAgents(ctx, connect.NewRequest(&webv1.WatchAgentsRequest{}))
		sqliteCheck(t, err)
		defer watch.Close()
		signIns := lgtmv1connect.NewSignInServiceClient(w.http, w.cfg.PublicURL)
		follow := func(want bool) {
			t.Helper()
			for watch.Receive() {
				agents := append(watch.Msg().GetAll().GetAgents(), watch.Msg().GetSaved())
				for _, agent := range agents {
					if agent.GetId() == lead && agent.CanResume == want {
						return
					}
				}
			}
			t.Fatalf("The open page never learns that can_resume is %t: %v", want, watch.Err())
		}
		follow(true)
		for i, enabled := range []bool{false, true} {
			_, err := signIns.UpdateSignIn(t.Context(), projectRequest(&webv1.UpdateSignInRequest{SignInId: workSignIn, Enabled: &enabled}, fmt.Sprintf("turn-%d", i)))
			sqliteCheck(t, err)
			follow(enabled)
		}
	})
}

// Every wait ends. A start whose account, model or level cannot come any more ends with its reason, and the
// owner can start it again.
func TestWaitThatCannotEndIsEnded(t *testing.T) {
	t.Parallel()
	named := func(m *webv1.CreateProjectRequest) { m.SignInId = proto.String(workSignIn) }
	for _, test := range []struct {
		name, reason, failure string
		create                func(*webv1.CreateProjectRequest)
		change                func(*testing.T, *signInWait)
	}{
		{"account turned off", "The sign-in Work is turned off.", "account_changed", named, func(t *testing.T, w *signInWait) {
			w.exec("UPDATE sign_ins SET enabled=false WHERE id=$1", workSignIn)
		}},
		{"account removed", "The sign-in of this start was removed.", "account_changed", named, func(t *testing.T, w *signInWait) {
			w.account(spareSignIn, "Spare", 2)
			w.state(spareSignIn, "works", 0, w.models)
			w.exec("DELETE FROM sign_ins WHERE id=$1", workSignIn)
		}},
		{"account of the harness default turned off", "The sign-in Work is turned off.", "account_changed", func(m *webv1.CreateProjectRequest) {
			named(m)
			m.OwnerHarnessDefault, m.RunMode = true, webv1.RunMode_RUN_MODE_ACP.Enum()
		}, func(t *testing.T, w *signInWait) {
			w.exec("UPDATE sign_ins SET enabled=false WHERE id=$1", workSignIn)
		}},
		{"last account of the harness turned off", "Codex has no sign-in that is turned on.", "signed_out", func(*webv1.CreateProjectRequest) {}, func(t *testing.T, w *signInWait) {
			w.exec("UPDATE sign_ins SET enabled=false WHERE id=$1", workSignIn)
		}},
		{"level not offered", "This harness does not offer that permission level.", "level_not_offered", func(m *webv1.CreateProjectRequest) {
			named(m)
			m.PermissionLevel = webv1.PermissionLevel_PERMISSION_LEVEL_FULL_ACCESS.Enum()
		}, func(t *testing.T, w *signInWait) {
			list := w.described(t, func(d *webv1.HarnessDescription) {
				d.Levels = []webv1.PermissionLevel{webv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY, webv1.PermissionLevel_PERMISSION_LEVEL_AUTOMATIC_REVIEW}
			})
			w.machineSays(t, list)
			models, err := proto.Marshal(list)
			sqliteCheck(t, err)
			w.state(workSignIn, "works", 0, models)
		}},
		{"no model of the order", "The selected agent choice is not available on this machine.", "model_unavailable", named, func(t *testing.T, w *signInWait) {
			models, err := proto.Marshal(w.described(t, func(d *webv1.HarnessDescription) {
				d.Models = []*webv1.HarnessModel{{Id: "other-model", Label: "Other"}}
			}))
			sqliteCheck(t, err)
			w.state(workSignIn, "works", 0, models)
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			signInWaits(t, 4, func(t *testing.T, w *signInWait) {
				w.account(workSignIn, "Work", 1)
				created := w.create(t, "waits", test.create)
				w.queued(t, created.LeadAgentId, "waiting", checkedText+w.text("SELECT name FROM machines WHERE id=$1", w.machine)+".")
				test.change(t, w)
				got := ""
				storetest.Poll(t, "the end of the wait", func() bool {
					got = w.text("SELECT state || ' ' || reason FROM workflow_queued_starts WHERE lead_agent_id=$1", created.LeadAgentId)
					return strings.HasPrefix(got, "refused ")
				})
				if !strings.Contains(got, test.reason) {
					t.Fatalf("The wait ended with %q", got)
				}
				if got := w.text("SELECT state || ' ' || coalesce(failure_reason,'') FROM agents WHERE id=$1 AND failure_before_start", created.LeadAgentId); got != "failed "+test.failure {
					t.Fatalf("The lead ended as %q", got)
				}
			})
		})
	}
}

func (w *signInWait) agents() lgtmv1connect.AgentServiceClient {
	return lgtmv1connect.NewAgentServiceClient(w.http, w.cfg.PublicURL)
}

func connectMessage(err error) string {
	var status *connect.Error
	if errors.As(err, &status) {
		return status.Message()
	}
	return ""
}

// A lead whose machine was removed keeps its place on the page, without Resume, and it ends no watch.
func TestLeadOfARemovedMachineStaysOnThePage(t *testing.T) {
	t.Parallel()
	signInWaits(t, 8, func(t *testing.T, w *signInWait) {
		w.account(workSignIn, "Work", 1)
		w.state(workSignIn, "works", 0, w.models)
		pick := func(m *webv1.CreateProjectRequest) { m.SignInId = proto.String(workSignIn) }
		leads := []string{w.create(t, "picked", pick).LeadAgentId, w.create(t, "any", func(*webv1.CreateProjectRequest) {}).LeadAgentId}
		for range leads {
			w.peer.receive(t)
		}
		w.exec("UPDATE agents SET state='stopped', holds_folder=false, active_turn=NULL")
		if _, err := w.machines.RemoveRunner(t.Context(), projectRequest(&webv1.RemoveRunnerRequest{Id: w.machine}, "remove")); err != nil {
			t.Fatal(err)
		}
		for i, lead := range leads {
			if w.canResume(t, lead) {
				t.Error("The page offers Resume on a machine that was removed.")
			}
			if err := w.resume(t, lead, fmt.Sprintf("gone-%d", i)); connect.CodeOf(err) != connect.CodeFailedPrecondition {
				t.Errorf("Resume on a removed machine: %v", err)
			}
		}
	})
}
