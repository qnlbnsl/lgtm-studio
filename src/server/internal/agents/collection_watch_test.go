package agents

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/api"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/modelpolicy"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/settings"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
)

const leadsCollectionTopic = "agents"

func TestAgentCollectionWatches(t *testing.T) {
	t.Parallel()
	t.Run("SnapshotChangesAndRefresh", func(t *testing.T) {
		t.Parallel()
		f := newLeadRecordsFixture(t)
		firstMachine, secondMachine := f.machine(t), f.machine(t)
		f.saveChoice(t, firstMachine)
		f.saveChoice(t, secondMachine)
		leads := []*webv1.Agent{recordsLead(t, firstMachine), recordsLead(t, secondMachine)}
		slices.SortFunc(leads, func(a, b *webv1.Agent) int { return strings.Compare(a.GetId(), b.GetId()) })
		for i := len(leads) - 1; i >= 0; i-- {
			lead := leads[i]
			lead.ModelId, lead.EffortId = proto.String("first"), proto.String("first-effort")
			requireRecordsWrite(t, f.create(t, lead, initialRecordsGoal, recordsID(t)), "The watch fixture could not save a lead.")
			lead.State = webv1.AgentState_AGENT_STATE_STARTING
			lead.HoldsFolder, lead.ThreadRevision = true, 1
		}

		choices := []*webv1.HarnessChoice{
			{Id: recordsID(t), RunnerId: secondMachine, Harness: "claude"},
			{Id: recordsID(t), RunnerId: firstMachine, Harness: "claude"},
		}
		slices.SortFunc(choices, func(a, b *webv1.HarnessChoice) int { return strings.Compare(a.GetId(), b.GetId()) })
		choices[1].Result = &webv1.HarnessChoice_Failure{Failure: webv1.HarnessDescriptionFailure_HARNESS_DESCRIPTION_FAILURE_SIGNED_OUT}
		// Replace the selection fixture with reversed inserts to exercise snapshot sorting and pending visibility.
		storetest.Exec(t, f.observer, "DELETE FROM harness_choices")
		savedChoiceDouble(t, f, choices[1], true, choices[1])
		savedChoiceDouble(t, f, choices[0], true, nil)
		savedChoiceDouble(t, f, &webv1.HarnessChoice{Id: recordsID(t), RunnerId: f.machine(t), Harness: "claude"}, false, nil)

		client, token, _ := serveCollections(t, f, nil)
		agents, harnesses := openCollections(t, client, token)
		head := uint64(recordsFeedHead(t, f.observer))
		requireCollectionSnapshots(t, agents, harnesses, head, leads, choices)

		leads[0].Name = "Renamed scripted lead"
		choices[0].Result = &webv1.HarnessChoice_Failure{Failure: webv1.HarnessDescriptionFailure_HARNESS_DESCRIPTION_FAILURE_ADAPTER_MISSING}
		change := writeCollectionDouble(t, f, leads[0], choices[0], store.Saved)
		nextLead := nextCollectionFrame(t, agents, "the saved lead")
		nextChoice := nextCollectionFrame(t, harnesses, "the saved choice")
		if nextLead.GetPosition() == nil || nextLead.GetPosition().GetValue() != change-1 || !proto.Equal(nextLead.GetSaved(), leads[0]) {
			t.Error("The Agents watch did not deliver the whole saved lead at its committed feed position.")
		}
		if nextChoice.GetPosition() == nil || nextChoice.GetPosition().GetValue() != change || !proto.Equal(nextChoice.GetSaved(), choices[0]) {
			t.Error("The choices watch did not deliver the whole saved choice at its committed feed position.")
		}

		removed := writeCollectionDouble(t, f, nil, choices[1], store.Removed)
		removal := nextCollectionFrame(t, harnesses, "the removed choice")
		if removal.GetPosition() == nil || removal.GetPosition().GetValue() != removed || removal.GetRemovedId() != choices[1].GetId() {
			t.Error("The choices watch did not deliver the stable removed identifier at its committed feed position.")
		}

		leads[0].Name = "Lead recovered after refresh"
		choices[0].Result = nil
		refreshed := writeCollectionDouble(t, f, leads[0], choices[0], store.Saved, "!refresh")
		// The refresh arrives as a new list on the open streams, so the website stays connected.
		requireCollectionSnapshots(t, agents, harnesses, refreshed, leads, choices[:1])
	})

	t.Run("IdleSessionRevocationWinsOverRefresh", func(t *testing.T) {
		t.Parallel()
		f := newLeadRecordsFixture(t)
		client, token, sessions := serveCollections(t, f, nil)
		agents, harnesses := openCollections(t, client, token)
		requireCollectionSnapshots(t, agents, harnesses, uint64(recordsFeedHead(t, f.observer)), nil, nil)

		revokeCollectionSession(t, sessions, token)
		writeCollectionDouble(t, f, nil, nil, store.Saved, "!refresh")
		requireCollectionEnd(t, agents, connect.CodeUnauthenticated, "Sign in again to reopen this watch.")
		requireCollectionEnd(t, harnesses, connect.CodeUnauthenticated, "Sign in again to reopen this watch.")

		agents, harnesses = openCollections(t, client, "")
		requireCollectionEnd(t, agents, connect.CodeUnauthenticated, "Sign in to continue.")
		requireCollectionEnd(t, harnesses, connect.CodeUnauthenticated, "Sign in to continue.")
	})

	t.Run("SessionRevocationWhileIdleAndBlocked", func(t *testing.T) {
		t.Parallel()
		f := newLeadRecordsFixture(t)
		machine := f.machine(t)
		choice := f.saveChoice(t, machine)
		lead := recordsLead(t, machine)
		requireRecordsWrite(t, f.create(t, lead, initialRecordsGoal, recordsID(t)), "The blocked-send fixture could not save a lead.")
		lead.State, lead.HoldsFolder, lead.ThreadRevision = webv1.AgentState_AGENT_STATE_STARTING, true, 1

		heldLead := newBlockedCollectionWriter(t)
		heldChoice := newBlockedCollectionWriter(t)
		client, token, sessions := serveCollections(t, f, map[string]*blockedCollectionWriter{
			lgtmv1connect.AgentServiceWatchAgentsProcedure:         heldLead,
			lgtmv1connect.AgentServiceWatchHarnessChoicesProcedure: heldChoice,
		})
		agents, harnesses := openCollections(t, client, token)
		requireCollectionSnapshots(t, agents, harnesses, uint64(recordsFeedHead(t, f.observer)), []*webv1.Agent{lead}, []*webv1.HarnessChoice{choice})

		heldLead.armed.Store(true)
		heldChoice.armed.Store(true)
		head := writeCollectionDouble(t, f, lead, choice, store.Saved)
		storetest.Receive(t, "the blocked lead send", heldLead.entered)
		storetest.Receive(t, "the blocked choice send", heldChoice.entered)
		idleAgents, idleChoices := openCollections(t, client, token)
		requireCollectionSnapshots(t, idleAgents, idleChoices, head, []*webv1.Agent{lead}, []*webv1.HarnessChoice{choice})
		revokeCollectionSession(t, sessions, token)

		requireCollectionEnd(t, agents, connect.CodeUnauthenticated, "Sign in again to reopen this watch.")
		requireCollectionEnd(t, harnesses, connect.CodeUnauthenticated, "Sign in again to reopen this watch.")
		requireCollectionEnd(t, idleAgents, connect.CodeUnauthenticated, "Sign in again to reopen this watch.")
		requireCollectionEnd(t, idleChoices, connect.CodeUnauthenticated, "Sign in again to reopen this watch.")
	})
}

// TestAgentCollectionStateRevision requires the thread revision at which the lead's state last
// changed, not the head of its thread, on the snapshot and on a later save (issue 1746).
func TestAgentCollectionStateRevision(t *testing.T) {
	t.Parallel()
	f := newLeadRecordsFixture(t)
	machine := f.machine(t)
	choice := f.saveChoice(t, machine)
	lead := recordsLead(t, machine)
	requireRecordsWrite(t, f.create(t, lead, initialRecordsGoal, recordsID(t)), "The state revision fixture could not save a lead.")
	lead.State, lead.HoldsFolder, lead.ThreadRevision = webv1.AgentState_AGENT_STATE_STARTING, true, 1
	// Output after the state change moves the thread head and leaves the state revision behind.
	storetest.Exec(t, f.observer, "UPDATE agents SET thread_revision = 3 WHERE id = $1", lead.GetId())

	client, token, _ := serveCollections(t, f, nil)
	agents, harnesses := openCollections(t, client, token)
	requireCollectionSnapshots(t, agents, harnesses, uint64(recordsFeedHead(t, f.observer)), []*webv1.Agent{lead}, []*webv1.HarnessChoice{choice})

	storetest.Exec(t, f.observer, "UPDATE agents SET thread_revision = 5 WHERE id = $1", lead.GetId())
	lead.Name = "Lead renamed behind its thread head"
	change := writeCollectionDouble(t, f, lead, nil, store.Saved)
	saved := nextCollectionFrame(t, agents, "the saved lead")
	if saved.GetPosition().GetValue() != change || saved.GetSaved().GetThreadRevision() != 1 || !proto.Equal(saved.GetSaved(), lead) {
		t.Fatalf("The saved lead carried thread revision %d. It must carry the state revision 1, not the thread head 5.",
			saved.GetSaved().GetThreadRevision())
	}
}

type collectionRoutesDouble struct {
	lgtmv1connect.UnimplementedAgentServiceHandler
	service *Service
}

func (h collectionRoutesDouble) WatchAgents(ctx context.Context, req *connect.Request[webv1.WatchAgentsRequest], stream *connect.ServerStream[webv1.WatchAgentsResponse]) error {
	return h.service.WatchAgents(ctx, req, stream)
}

func (h collectionRoutesDouble) WatchHarnessChoices(ctx context.Context, req *connect.Request[webv1.WatchHarnessChoicesRequest], stream *connect.ServerStream[webv1.WatchHarnessChoicesResponse]) error {
	return h.service.WatchHarnessChoices(ctx, req, stream)
}

func serveCollections(t *testing.T, f *leadRecordsFixture, blocked map[string]*blockedCollectionWriter, policies ...*modelpolicy.Service) (lgtmv1connect.AgentServiceClient, string, *auth.Sessions) {
	t.Helper()
	parts := []store.Migrations{machines.Migrations(), Migrations(), workflow.Migrations(), auth.Migrations(), link.Migrations(), projects.Migrations()}
	if len(policies) != 0 {
		parts = append(parts, settings.Migrations(), modelpolicy.Migrations())
	}
	requireRecordsWrite(t, f.db.Migrate(t.Context(), parts...), "The collection fixture could not migrate the session schema.")
	follower, err := store.StartFollower(t.Context(), f.db, nil)
	if err != nil {
		t.Fatal("The collection fixture could not start the Store follower.")
	}
	t.Cleanup(follower.Close)
	sessions := auth.NewSessions(f.db, auth.Password{})
	token, err := sessions.Issue(t.Context())
	if err != nil {
		t.Fatal("The collection fixture could not issue a session.")
	}
	origins, err := auth.NewOriginPolicy("http://127.0.0.1", nil)
	if err != nil {
		t.Fatal("The collection fixture could not create the origin policy.")
	}
	service := NewService(f.db, sessions, f.registry, nil, nil, follower, t.Context())
	if len(policies) != 0 {
		service.SetModelPolicy(policies[0])
	}
	router := api.NewHandler(api.Options{Origins: origins, Sessions: sessions, Agents: collectionRoutesDouble{service: service}})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if held := blocked[r.URL.Path]; held != nil && held.attached.CompareAndSwap(false, true) {
			held.ResponseWriter, held.ctx = w, r.Context()
			w = held
		}
		router.ServeHTTP(w, r)
	}))
	t.Cleanup(server.Close)
	return lgtmv1connect.NewAgentServiceClient(server.Client(), server.URL), token, sessions
}

func openCollections(t *testing.T, client lgtmv1connect.AgentServiceClient, token string) (
	*connect.ServerStreamForClient[webv1.WatchAgentsResponse], *connect.ServerStreamForClient[webv1.WatchHarnessChoicesResponse],
) {
	t.Helper()
	// The blocked-send case waits for the shared follower's periodic session check.
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Second)
	t.Cleanup(cancel)
	leadRequest := connect.NewRequest(&webv1.WatchAgentsRequest{})
	choiceRequest := connect.NewRequest(&webv1.WatchHarnessChoicesRequest{})
	if token != "" {
		cookie := (&http.Cookie{Name: auth.CookieName, Value: token}).String()
		leadRequest.Header().Set("Cookie", cookie)
		choiceRequest.Header().Set("Cookie", cookie)
	}
	agents, err := client.WatchAgents(ctx, leadRequest)
	if err != nil {
		t.Fatalf("The lead watch did not open. The code was %v.", connect.CodeOf(err))
	}
	t.Cleanup(func() { _ = agents.Close() })
	choices, err := client.WatchHarnessChoices(ctx, choiceRequest)
	if err != nil {
		t.Fatalf("The choice watch did not open. The code was %v.", connect.CodeOf(err))
	}
	t.Cleanup(func() { _ = choices.Close() })
	return agents, choices
}

func nextCollectionFrame[T any](t *testing.T, stream *connect.ServerStreamForClient[T], want string) *T {
	t.Helper()
	if !stream.Receive() {
		t.Fatalf("The watch ended before %s. The code was %v.", want, connect.CodeOf(stream.Err()))
	}
	return stream.Msg()
}

func requireCollectionSnapshots(t *testing.T, agents *connect.ServerStreamForClient[webv1.WatchAgentsResponse],
	harnesses *connect.ServerStreamForClient[webv1.WatchHarnessChoicesResponse],
	position uint64, leads []*webv1.Agent, choices []*webv1.HarnessChoice,
) {
	t.Helper()
	// Report the two stubs independently when neither returns a snapshot.
	t.Run("Leads", func(t *testing.T) {
		// Serial. The caller checks both snapshots before consuming more frames.
		a := nextCollectionFrame(t, agents, "the lead snapshot")
		if a.GetPosition() == nil || a.GetPosition().GetValue() != position || a.GetAll() == nil ||
			!slices.EqualFunc(a.GetAll().GetAgents(), leads, func(a, b *webv1.Agent) bool { return proto.Equal(a, b) }) {
			t.Fatal("The lead snapshot did not contain the whole collection in identifier order at the snapshot position.")
		}
	})
	t.Run("Choices", func(t *testing.T) {
		// Serial. The caller checks both snapshots before consuming more frames.
		c := nextCollectionFrame(t, harnesses, "the choice snapshot")
		if c.GetPosition() == nil || c.GetPosition().GetValue() != position || c.GetAll() == nil ||
			!slices.EqualFunc(c.GetAll().GetChoices(), choices, func(a, b *webv1.HarnessChoice) bool { return proto.Equal(a, b) }) {
			t.Fatal("The choice snapshot did not contain the whole visible collection in identifier order at the snapshot position.")
		}
	})
	if t.Failed() {
		t.FailNow()
	}
}

func requireCollectionEnd[T any](t *testing.T, stream *connect.ServerStreamForClient[T], code connect.Code, sentence string) {
	t.Helper()
	if stream.Receive() {
		t.Fatal("The watch sent another frame after it should have ended.")
	}
	var rpc *connect.Error
	if !errors.As(stream.Err(), &rpc) || rpc.Code() != code || rpc.Message() != sentence {
		t.Fatalf("The watch ended with code %v. It must return %v with the contracted sentence.", connect.CodeOf(stream.Err()), code)
	}
}

// writeCollectionDouble supplies committed changes independently of the report and removal writers.
func writeCollectionDouble(t *testing.T, f *leadRecordsFixture, lead *webv1.Agent, choice *webv1.HarnessChoice, change store.Change, refresh ...string) uint64 {
	t.Helper()
	err := f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		if lead != nil {
			if _, err := tx.Exec(ctx, "UPDATE agents SET name = $2 WHERE id = $1", lead.GetId(), lead.GetName()); err != nil {
				return err
			}
		}
		if choice != nil {
			var data []byte
			if change == store.Saved {
				var err error
				data, err = proto.Marshal(choice)
				if err != nil {
					return err
				}
			}
			if _, err := tx.Exec(ctx, "UPDATE harness_choices SET present = $2, result = $3 WHERE id = $1", choice.GetId(), change == store.Saved, data); err != nil {
				return err
			}
		}
		if len(refresh) != 0 {
			for _, topic := range []string{leadsCollectionTopic, harnessChoicesTopic} {
				if err := tx.RecordOnce(store.ChangeRef{Topic: topic, Key: refresh[0], Change: store.Saved}); err != nil {
					return err
				}
			}
			return nil
		}
		if lead != nil {
			if err := tx.RecordOnce(store.ChangeRef{Topic: leadsCollectionTopic, Key: lead.GetId(), Change: store.Saved}); err != nil {
				return err
			}
		}
		if choice != nil {
			return tx.RecordOnce(store.ChangeRef{Topic: harnessChoicesTopic, Key: choice.GetId(), Change: change})
		}
		return nil
	})
	requireRecordsWrite(t, err, "The fixture could not commit the collection changes.")
	return uint64(recordsFeedHead(t, f.observer))
}

func revokeCollectionSession(t *testing.T, sessions *auth.Sessions, token string) {
	t.Helper()
	verifier, ok := auth.TokenVerifier(token)
	if !ok || sessions.Revoke(t.Context(), verifier) != nil {
		t.Fatal("The fixture could not revoke the watch session.")
	}
}

type blockedCollectionWriter struct {
	http.ResponseWriter
	ctx                   context.Context
	attached, armed, held atomic.Bool
	entered               chan struct{}
	canceled              <-chan struct{}
	cancelWrite           func()
}

func newBlockedCollectionWriter(t *testing.T) *blockedCollectionWriter {
	canceled, cancel := storetest.Signal(t)
	return &blockedCollectionWriter{entered: make(chan struct{}), canceled: canceled, cancelWrite: cancel}
}

func (w *blockedCollectionWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *blockedCollectionWriter) Flush() {
	_ = http.NewResponseController(w.ResponseWriter).Flush()
}

func (w *blockedCollectionWriter) SetWriteDeadline(at time.Time) error {
	if w.held.Load() && !at.IsZero() {
		w.cancelWrite()
		return nil
	}
	return http.NewResponseController(w.ResponseWriter).SetWriteDeadline(at)
}

func (w *blockedCollectionWriter) Write(data []byte) (int, error) {
	if w.armed.Swap(false) {
		w.held.Store(true)
		defer w.held.Store(false)
		// This fixture holds the write beyond its ordinary deadline so session cancellation can interrupt it.
		if err := http.NewResponseController(w.ResponseWriter).SetWriteDeadline(time.Time{}); err != nil {
			return 0, err
		}
		close(w.entered)
		select {
		case <-w.canceled:
			return 0, context.Canceled
		case <-w.ctx.Done():
			return 0, w.ctx.Err()
		}
	}
	return w.ResponseWriter.Write(data)
}

func TestAgentListLeavesOutWhatNoListShows(t *testing.T) {
	t.Parallel()
	f := newLeadRecordsFixture(t)
	machine := f.machine(t)
	f.saveChoice(t, machine)
	lead := recordsLead(t, machine)
	requireRecordsWrite(t, f.create(t, lead, initialRecordsGoal, recordsID(t)), "The fixture could not save a lead.")
	selection := &webv1.AgentModelSelection{
		Requested:      &webv1.ModelResolution{Id: "resolution", TaskId: "task", ReviewedSubjectId: "subject", RungId: "rung"},
		BlockingReason: "A reason.",
	}
	data, err := proto.Marshal(selection)
	if err != nil {
		t.Fatal(err)
	}
	change := func(column string, value any) {
		t.Helper()
		if err := f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
			if _, err := tx.Exec(ctx, "UPDATE agents SET "+column+" = $2 WHERE id = $1", lead.GetId(), value); err != nil {
				return err
			}
			return tx.RecordOnce(store.ChangeRef{Topic: leadsCollectionTopic, Key: lead.GetId(), Change: store.Saved})
		}); err != nil {
			t.Fatal(err)
		}
	}
	// Only a worker has a task.
	change("role = 'builder', started_by_agent_id = id, task", "The whole text of the assignment.")
	change("model_selection", data)
	client, token, _ := serveCollections(t, f, nil)
	open := func(changesOnly bool) *connect.ServerStreamForClient[webv1.WatchAgentsResponse] {
		t.Helper()
		request := connect.NewRequest(&webv1.WatchAgentsRequest{ChangesOnly: changesOnly})
		request.Header().Set("Cookie", (&http.Cookie{Name: auth.CookieName, Value: token}).String())
		stream, err := client.WatchAgents(t.Context(), request)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = stream.Close() })
		return stream
	}
	whole := nextCollectionFrame(t, open(false), "the whole records").GetAll().GetAgents()
	if len(whole) != 1 || whole[0].GetTask() == "" || whole[0].GetModelSelection().GetBlockingReason() == "" {
		t.Fatalf("A watch of whole records has %v.", whole)
	}
	stream := open(true)
	listed := nextCollectionFrame(t, stream, "the listed records").GetAll().GetAgents()
	want := &webv1.AgentModelSelection{Requested: &webv1.ModelResolution{TaskId: "task", ReviewedSubjectId: "subject"}}
	if len(listed) != 1 || listed[0].Task != nil || !proto.Equal(listed[0].GetModelSelection(), want) || listed[0].GetName() != whole[0].GetName() {
		t.Fatalf("The list has %v.", listed)
	}
	change("name", "Another name")
	saved := nextCollectionFrame(t, stream, "the change")
	if saved.GetSaved().GetName() != "Another name" || saved.GetSaved().Task != nil || !slices.Equal(saved.GetChangedFields(), []string{"name"}) {
		t.Fatalf("The change is %v.", saved)
	}
}
