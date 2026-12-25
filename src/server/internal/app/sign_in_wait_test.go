package app

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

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
