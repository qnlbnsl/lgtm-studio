package notify_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/board"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/notify"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/requests"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/settings"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest/migrated"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/usage"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/vault"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/vault/vaulttest"
)

// secrets is a stand-in for OpenBao that keeps values in memory.
type secrets struct {
	mu     sync.Mutex
	values map[string][]byte
}

func (s *secrets) WriteSecret(_ context.Context, name string, value []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.values == nil {
		s.values = map[string][]byte{}
	}
	s.values[name] = append([]byte(nil), value...)
	return nil
}

func (s *secrets) ReadSecret(_ context.Context, name string) ([]byte, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	value, ok := s.values[name]
	return value, ok, nil
}

func (s *secrets) DeleteSecret(_ context.Context, name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.values, name)
	return nil
}

// received is one message that the stand-in ntfy server took.
type received struct {
	Authorization string
	Topic         string `json:"topic"`
	Title         string `json:"title"`
	Message       string `json:"message"`
	Click         string `json:"click"`
}

// ntfyStandIn answers as ntfy does: it refuses the first refusals posts with 401, and takes the rest.
type ntfyStandIn struct {
	server  *httptest.Server
	mu      sync.Mutex
	refuse  int
	took    []received
	refused int
}

func newStandIn(t *testing.T) *ntfyStandIn {
	n := &ntfyStandIn{}
	n.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var message received
		_ = json.Unmarshal(body, &message)
		message.Authorization = r.Header.Get("Authorization")
		n.mu.Lock()
		defer n.mu.Unlock()
		if r.Method != http.MethodPost || r.URL.Path != "/" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if n.refuse > 0 {
			n.refuse--
			n.refused++
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = io.WriteString(w, `{"code":40101,"http":401,"error":"unauthorized"}`)
			return
		}
		n.took = append(n.took, message)
		_, _ = io.WriteString(w, `{"id":"x"}`)
	}))
	t.Cleanup(n.server.Close)
	return n
}

func (n *ntfyStandIn) setRefusals(count int) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.refuse = count
}

func (n *ntfyStandIn) messages() []received {
	n.mu.Lock()
	defer n.mu.Unlock()
	return append([]received(nil), n.took...)
}

type fixture struct {
	t       *testing.T
	db      *store.Store
	service *notify.Service
	secrets *secrets
	ntfy    *ntfyStandIn
	offset  atomic.Int64
	keys    atomic.Int64
}

const publicAddress = "https://studio.example.com"

// newFixture starts the part with limits short enough for a test, and with reminders that never
// come within a test. newReminderFixture sets the reminders' times.
func newFixture(t *testing.T, schema string, run bool) *fixture {
	t.Helper()
	return newLimitedFixture(t, schema, run, 1000*time.Hour, 1000*time.Hour)
}

// newLimitedFixture starts the part with the reminders' times, and with the pause before a retry
// when retryAfter names one.
func newLimitedFixture(t *testing.T, schema string, run bool, reminderFirst, reminderRepeat time.Duration, retryAfter ...time.Duration) *fixture {
	t.Helper()
	retry := 150 * time.Millisecond
	if len(retryAfter) > 0 {
		retry = retryAfter[0]
	}
	f := &fixture{t: t, secrets: &secrets{}, ntfy: newStandIn(t)}
	f.db = migrated.NewStore(t, schema, projects.Migrations(), agents.Migrations(), board.Migrations(),
		requests.Migrations(), usage.Migrations(), settings.Migrations(), notify.Migrations())
	ctx := t.Context()
	follower, err := store.StartFollower(ctx, f.db, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(follower.Close)
	f.service = notify.New(notify.Options{
		Store: f.db, Follower: follower, Shutdown: ctx, Secrets: f.secrets,
		Address: func(context.Context) (string, error) { return publicAddress, nil },
		Now:     func() time.Time { return time.Now().Add(time.Duration(f.offset.Load())) },
		Limits: notify.Limits{Poll: 20 * time.Millisecond, RetryAfter: retry, Attempt: 2 * time.Second,
			ReminderFirst: reminderFirst, ReminderRepeat: reminderRepeat},
	})
	if run {
		runCtx, cancel := context.WithCancel(ctx)
		done := make(chan struct{})
		go func() {
			defer close(done)
			f.service.Run(runCtx)
		}()
		t.Cleanup(func() {
			cancel()
			<-done
		})
	}
	if err := f.db.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `
INSERT INTO repositories (id, name, main_branch, remote_omitted) VALUES ('repository', 'repo', 'main', false);
INSERT INTO projects (id, repository_id, folder_id, machine_id, lead_agent_id, name, goal) VALUES
    ('project', 'repository', 'folder', 'machine', 'lead', 'Phone app', 'goal');`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return f
}

func (f *fixture) key() string {
	return fmt.Sprintf("key-%d", f.keys.Add(1))
}

func keyed[T any](f *fixture, msg *T) *connect.Request[T] {
	req := connect.NewRequest(msg)
	req.Header().Set(store.RequestKeyHeader, f.key())
	return req
}

// settings reads the notification settings through their watch's reader.
func (f *fixture) settings() *lgtmv1.NotificationSettings {
	f.t.Helper()
	var s *lgtmv1.NotificationSettings
	if err := f.db.Read(f.t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
		var err error
		s, err = notify.Read(ctx, tx)
		return err
	}); err != nil {
		f.t.Fatal(err)
	}
	return s
}

// turnOn sets ntfy up with the stand-in, a token, and the given events and quiet hours.
func (f *fixture) turnOn(events []lgtmv1.NotifyEvent, quiet *lgtmv1.QuietHours) {
	f.t.Helper()
	current := f.settings()
	token := "tk_secret"
	_, err := f.service.SetNotificationSettings(f.t.Context(), keyed(f, &lgtmv1.SetNotificationSettingsRequest{
		BaseRevision: current.GetRevision(),
		Settings: &lgtmv1.NotificationSettings{
			Ntfy:   &lgtmv1.NtfyCarrier{Enabled: true, Server: f.ntfy.server.URL, Topic: "lgtm_phone"},
			Events: events, Quiet: quiet,
		},
		NtfyToken: &token,
	}))
	if err != nil {
		f.t.Fatalf("Turning ntfy on failed: %v", err)
	}
}

// exec runs statements and records the feed changes, as the part that owns the records would.
func (f *fixture) exec(changes []store.ChangeRef, sql string, args ...any) {
	f.t.Helper()
	if err := f.db.Write(f.t.Context(), func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, sql, args...); err != nil {
			return err
		}
		for _, change := range changes {
			if err := tx.Record(change); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		f.t.Fatal(err)
	}
}

// askQuestion records an open question of the project's lead.
func (f *fixture) askQuestion(id, text string) {
	f.t.Helper()
	f.askQuestionOf("lead", id, text)
}

// askQuestionOf records an open question of an agent of the project, asked at the test's clock.
func (f *fixture) askQuestionOf(agentID, id, text string) {
	f.t.Helper()
	body, err := proto.Marshal(&linkv1.QuestionAsked{Message: text})
	if err != nil {
		f.t.Fatal(err)
	}
	f.exec([]store.ChangeRef{{Topic: "requests", Key: id, Change: store.Saved}}, `
INSERT INTO requests (id, agent_id, project_id, machine_id, start_id, run_id, turn, number, thread_item, asked_at, kind, body, action)
VALUES ($1, $3, 'project', 'machine', 'start', 'run', 1, 1, 1, $4, 'question', $2, 0)`, id, body, agentID,
		time.Now().Add(time.Duration(f.offset.Load())))
}

// closeRequest answers a request.
func (f *fixture) closeRequest(id string) {
	f.t.Helper()
	f.exec([]store.ChangeRef{{Topic: "requests", Key: id, Change: store.Saved}},
		`UPDATE requests SET open = false, outcome = 1, closed_at = now() WHERE id = $1`, id)
}

// failAgent records a failed agent.
func (f *fixture) failAgent(id string) {
	f.t.Helper()
	f.exec([]store.ChangeRef{{Topic: "agents", Key: id, Change: store.Saved}}, `
INSERT INTO agents (id, project_id, machine_id, name, harness, permission_level, state, start_id, last_turn,
    holds_folder, failure_reason, last_item_number, thread_revision, state_thread_revision)
VALUES ($1, 'project', 'machine', 'Builder 1', 'claude', 3, 'failed', $1 || '-start', 1, false, 'harness process died', 1, 1, 1)`, id)
}

func TestRepositoryAgentSignInNotificationPointsToStudio(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "notify_claude_sign_in", true)
	f.turnOn([]lgtmv1.NotifyEvent{lgtmv1.NotifyEvent_NOTIFY_EVENT_AGENT_FAILED}, nil)
	f.exec(nil, `UPDATE projects SET kind = 'repository' WHERE id = 'project'`)
	f.exec([]store.ChangeRef{{Topic: "agents", Key: "repository-agent", Change: store.Saved}}, `
INSERT INTO agents (id, project_id, machine_id, name, harness, permission_level, state, start_id, last_turn,
    holds_folder, failure_reason, last_item_number, thread_revision, state_thread_revision)
VALUES ('repository-agent', 'project', 'machine', 'Repository agent', 'claude', 3, 'failed', 'repository-start', 1, false, 'signed_out', 1, 1, 1)`)
	list := f.waitFor("The Claude sign-in notification", inState(lgtmv1.NotifyEvent_NOTIFY_EVENT_AGENT_FAILED, lgtmv1.DeliveryState_DELIVERY_STATE_SENT))
	n := find(list, lgtmv1.NotifyEvent_NOTIFY_EVENT_AGENT_FAILED)
	if n.GetRoute() != "/harnesses?harness=claude" || n.GetTitle() != "Repository agent errored: Claude Code needs a Studio sign-in. Open Settings → Harnesses → Claude Code and choose Log in from the terminal." {
		t.Fatalf("The notification does not point to the Studio sign-in: %v", n)
	}
}

// finishSprint records a sprint in the lane Done.
func (f *fixture) finishSprint(id string) {
	f.t.Helper()
	f.exec([]store.ChangeRef{{Topic: "sprints", Scope: "project", Key: id, Change: store.Saved}}, `
INSERT INTO sprints (id, project_id, repository_id, number, name, goal, priority, phase_id, lane, rank, depends_on,
    plan, workflow_sha256)
VALUES ($1, 'project', 'repository', 1, 'Navigation', 'goal', 2, 'done', 4, 1, '{}', '', decode(repeat('00', 32), 'hex'))`, id)
}

// list returns the history as WatchNotifications shows it.
func (f *fixture) list() []*lgtmv1.Notification {
	f.t.Helper()
	var list []*lgtmv1.Notification
	if err := f.db.Read(f.t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
		var err error
		list, err = notify.History(ctx, tx, time.Now().Add(time.Duration(f.offset.Load())))
		return err
	}); err != nil {
		f.t.Fatal(err)
	}
	return list
}

// waitFor polls the history until check holds, for at most ten seconds.
func (f *fixture) waitFor(what string, check func([]*lgtmv1.Notification) bool) []*lgtmv1.Notification {
	f.t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		list := f.list()
		if check(list) {
			return list
		}
		if time.Now().After(deadline) {
			f.t.Fatalf("%s did not happen. The history is %v.", what, list)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func find(list []*lgtmv1.Notification, event lgtmv1.NotifyEvent) *lgtmv1.Notification {
	for _, n := range list {
		if n.GetEvent() == event {
			return n
		}
	}
	return nil
}

func inState(event lgtmv1.NotifyEvent, state lgtmv1.DeliveryState) func([]*lgtmv1.Notification) bool {
	return func(list []*lgtmv1.Notification) bool {
		n := find(list, event)
		return n != nil && n.GetState() == state
	}
}

// The settings start with ntfy off and the default events. The token goes to OpenBao, the page
// learns only that it is set, a stale revision is refused, and bad values are refused.
func TestNotificationSettings(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "notify_settings", false)
	ctx := t.Context()
	first := f.settings()
	want := []lgtmv1.NotifyEvent{lgtmv1.NotifyEvent_NOTIFY_EVENT_QUESTION, lgtmv1.NotifyEvent_NOTIFY_EVENT_APPROVAL,
		lgtmv1.NotifyEvent_NOTIFY_EVENT_MERGE, lgtmv1.NotifyEvent_NOTIFY_EVENT_AGENT_FAILED, lgtmv1.NotifyEvent_NOTIFY_EVENT_ACCOUNT_LIMIT, lgtmv1.NotifyEvent_NOTIFY_EVENT_PROJECT_STALLED}
	if first.GetRevision() != 1 || first.GetNtfy().GetEnabled() || first.GetNtfy().GetTokenSet() ||
		len(first.GetEvents()) != len(want) || first.GetQuiet().GetOn() {
		t.Fatalf("The settings of a new server are %v.", first)
	}
	for i, event := range want {
		if first.GetEvents()[i] != event {
			t.Fatalf("The default events are %v.", first.GetEvents())
		}
	}

	f.turnOn(nil, nil)
	saved := f.settings()
	if saved.GetRevision() != 2 || !saved.GetNtfy().GetTokenSet() || len(saved.GetEvents()) != 0 {
		t.Fatalf("The saved settings are %v.", saved)
	}
	if token, ok, _ := f.secrets.ReadSecret(ctx, vault.NtfyTokenSecret); !ok || string(token) != "tk_secret" {
		t.Fatalf("OpenBao holds %q, %v.", token, ok)
	}
	encoded, _ := proto.Marshal(saved)
	if string(encoded) != "" && contains(encoded, "tk_secret") {
		t.Fatal("The settings carry the token.")
	}

	// A change without a new token keeps it.
	_, err := f.service.SetNotificationSettings(ctx, keyed(f, &lgtmv1.SetNotificationSettingsRequest{
		BaseRevision: 2, Settings: &lgtmv1.NotificationSettings{Ntfy: saved.GetNtfy()},
	}))
	if err != nil || !f.settings().GetNtfy().GetTokenSet() {
		t.Fatalf("A change without a token answered %v, and the token is set: %v.", err, f.settings().GetNtfy().GetTokenSet())
	}
	_, err = f.service.SetNotificationSettings(ctx, keyed(f, &lgtmv1.SetNotificationSettingsRequest{BaseRevision: 2, Settings: saved}))
	if connect.CodeOf(err) != connect.CodeAborted {
		t.Fatalf("A change from an older revision answered %v.", err)
	}
	bad := []*lgtmv1.NotificationSettings{
		{Ntfy: &lgtmv1.NtfyCarrier{Enabled: true, Server: "http://ntfy.example.com", Topic: "phone"}},
		{Ntfy: &lgtmv1.NtfyCarrier{Enabled: true, Server: "https://ntfy.example.com", Topic: "has space"}},
		{Ntfy: &lgtmv1.NtfyCarrier{Enabled: true, Topic: "phone"}},
		{Quiet: &lgtmv1.QuietHours{On: true, Start: "25:00", End: "07:00", TimeZone: "UTC"}},
		{Quiet: &lgtmv1.QuietHours{On: true, Start: "22:00", End: "07:00", TimeZone: "Mars/Olympus"}},
		{Events: []lgtmv1.NotifyEvent{99}},
	}
	for _, settings := range bad {
		_, err = f.service.SetNotificationSettings(ctx, keyed(f, &lgtmv1.SetNotificationSettingsRequest{BaseRevision: 3, Settings: settings}))
		if connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Fatalf("The settings %v answered %v.", settings, err)
		}
	}
	_, err = f.service.SetNotificationSettings(ctx, connect.NewRequest(&lgtmv1.SetNotificationSettingsRequest{BaseRevision: 3, Settings: saved}))
	if connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("A change without a request key answered %v.", err)
	}

	_, err = f.service.SetNotificationSettings(ctx, keyed(f, &lgtmv1.SetNotificationSettingsRequest{
		BaseRevision: 3, Settings: &lgtmv1.NotificationSettings{}, ClearNtfyToken: true,
	}))
	if err != nil || f.settings().GetNtfy().GetTokenSet() {
		t.Fatalf("Clearing the token answered %v.", err)
	}
	if _, ok, _ := f.secrets.ReadSecret(ctx, vault.NtfyTokenSecret); ok {
		t.Fatal("OpenBao still holds the token.")
	}
}

func contains(data []byte, text string) bool {
	for i := 0; i+len(text) <= len(data); i++ {
		if string(data[i:i+len(text)]) == text {
			return true
		}
	}
	return false
}

// A test reaches the stand-in with the token, and a refusal comes back as the reason (checks E1
// and E2 of the server's side).
func TestSendTestNotification(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "notify_test_send", false)
	ctx := t.Context()
	_, err := f.service.SendTestNotification(ctx, connect.NewRequest(&lgtmv1.SendTestNotificationRequest{Carrier: lgtmv1.NotifyCarrier_NOTIFY_CARRIER_NTFY}))
	if connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("A test without ntfy answered %v.", err)
	}
	f.turnOn(nil, nil)
	reply, err := f.service.SendTestNotification(ctx, connect.NewRequest(&lgtmv1.SendTestNotificationRequest{Carrier: lgtmv1.NotifyCarrier_NOTIFY_CARRIER_NTFY}))
	if err != nil || !reply.Msg.GetAccepted() {
		t.Fatalf("The test answered %v, %v.", reply, err)
	}
	got := f.ntfy.messages()
	if len(got) != 1 || got[0].Authorization != "Bearer tk_secret" || got[0].Topic != "lgtm_phone" || got[0].Title == "" {
		t.Fatalf("The stand-in took %+v.", got)
	}
	f.ntfy.setRefusals(1)
	reply, err = f.service.SendTestNotification(ctx, connect.NewRequest(&lgtmv1.SendTestNotificationRequest{Carrier: lgtmv1.NotifyCarrier_NOTIFY_CARRIER_NTFY}))
	if err != nil || reply.Msg.GetAccepted() || !contains([]byte(reply.Msg.GetReason()), "unauthorized") {
		t.Fatalf("A refused test answered %v, %v.", reply, err)
	}
}

// A question reaches ntfy with its title and its full link. Closing it later sends nothing more.
func TestQuestionReachesNtfy(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "notify_question", true)
	f.turnOn([]lgtmv1.NotifyEvent{lgtmv1.NotifyEvent_NOTIFY_EVENT_QUESTION}, nil)
	f.askQuestion("q1", "Which colour should the bell be?")
	list := f.waitFor("The question's delivery", inState(lgtmv1.NotifyEvent_NOTIFY_EVENT_QUESTION, lgtmv1.DeliveryState_DELIVERY_STATE_SENT))
	n := find(list, lgtmv1.NotifyEvent_NOTIFY_EVENT_QUESTION)
	if n.GetTitle() != "Which colour should the bell be?" || n.GetRoute() != "/p/project/conversation/lead?req=q1" || n.GetRead() {
		t.Fatalf("The notification is %v.", n)
	}
	got := f.ntfy.messages()
	if len(got) != 1 || got[0].Title != n.GetTitle() || got[0].Click != publicAddress+"/#/p/project/conversation/lead?req=q1" ||
		got[0].Authorization != "Bearer tk_secret" {
		t.Fatalf("The stand-in took %+v.", got)
	}
	// The same record makes no second notification.
	f.closeRequest("q1")
	// A zero byte of an agent's text does not stop the notifier.
	f.askQuestion("q2", "Second\x00question\n")
	f.waitFor("The second delivery", func(list []*lgtmv1.Notification) bool {
		return len(list) == 2 && list[0].GetState() == lgtmv1.DeliveryState_DELIVERY_STATE_SENT
	})
	if got := f.ntfy.messages(); len(got) != 2 || got[1].Title != "Second question" {
		t.Fatalf("The stand-in took %+v.", got)
	}
}

// A refusal is tried again after the retry delay. Two refusals leave the notification failed with
// the server's reason, and the owner's retry sends it (check E4 of the server's side).
func TestRetries(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "notify_retries", true)
	f.turnOn([]lgtmv1.NotifyEvent{lgtmv1.NotifyEvent_NOTIFY_EVENT_QUESTION}, nil)
	f.ntfy.setRefusals(1)
	f.askQuestion("q1", "Once refused")
	list := f.waitFor("The automatic retry", inState(lgtmv1.NotifyEvent_NOTIFY_EVENT_QUESTION, lgtmv1.DeliveryState_DELIVERY_STATE_SENT))
	if n := find(list, lgtmv1.NotifyEvent_NOTIFY_EVENT_QUESTION); len(n.GetDeliveries()) != 2 ||
		n.GetDeliveries()[0].GetState() != lgtmv1.DeliveryState_DELIVERY_STATE_FAILED {
		t.Fatalf("The deliveries are %v.", n.GetDeliveries())
	}

	f.closeRequest("q1")
	f.ntfy.setRefusals(2)
	f.askQuestion("q2", "Twice refused")
	list = f.waitFor("The failure", inState(lgtmv1.NotifyEvent_NOTIFY_EVENT_QUESTION, lgtmv1.DeliveryState_DELIVERY_STATE_FAILED))
	n := find(list, lgtmv1.NotifyEvent_NOTIFY_EVENT_QUESTION)
	if last := n.GetDeliveries()[len(n.GetDeliveries())-1]; !contains([]byte(last.GetReason()), "unauthorized") {
		t.Fatalf("The reason is %q.", last.GetReason())
	}
	time.Sleep(400 * time.Millisecond)
	if find(f.list(), lgtmv1.NotifyEvent_NOTIFY_EVENT_QUESTION).GetState() != lgtmv1.DeliveryState_DELIVERY_STATE_FAILED {
		t.Fatal("A failed notification was tried a third time by itself.")
	}
	if _, err := f.service.RetryNotification(t.Context(), keyed(f, &lgtmv1.RetryNotificationRequest{Id: n.GetId()})); err != nil {
		t.Fatalf("The owner's retry answered %v.", err)
	}
	f.waitFor("The owner's retry", inState(lgtmv1.NotifyEvent_NOTIFY_EVENT_QUESTION, lgtmv1.DeliveryState_DELIVERY_STATE_SENT))
	if _, err := f.service.RetryNotification(t.Context(), keyed(f, &lgtmv1.RetryNotificationRequest{Id: n.GetId()})); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("A retry of a sent notification answered %v.", err)
	}

	if _, err := f.service.MarkNotificationsRead(t.Context(), keyed(f, &lgtmv1.MarkNotificationsReadRequest{All: true})); err != nil {
		t.Fatal(err)
	}
	for _, n := range f.list() {
		if !n.GetRead() {
			t.Fatalf("%v is not read.", n)
		}
	}
}

// An event that is off makes nothing. A question in quiet hours is held and sent at their end,
// unless its work closed. An agent failure with the bypass is sent at once (check E3).
func TestEventsAndQuietHours(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "notify_quiet", true)
	now := time.Now().UTC()
	quiet := &lgtmv1.QuietHours{On: true, Start: now.Add(-time.Hour).Format("15:04"), End: now.Add(time.Hour).Format("15:04"),
		TimeZone: "UTC", UrgentBypass: true}
	f.turnOn([]lgtmv1.NotifyEvent{lgtmv1.NotifyEvent_NOTIFY_EVENT_QUESTION, lgtmv1.NotifyEvent_NOTIFY_EVENT_AGENT_FAILED}, quiet)

	f.finishSprint("sprint-1")
	f.askQuestion("q1", "Held question")
	f.askQuestion("q2", "Closed while held")
	f.failAgent("worker-1")
	bypassed := inState(lgtmv1.NotifyEvent_NOTIFY_EVENT_AGENT_FAILED, lgtmv1.DeliveryState_DELIVERY_STATE_SENT)
	// The initial sweep can find the failure before the follower handles the two questions.
	list := f.waitFor("Both questions and the bypass delivery", func(list []*lgtmv1.Notification) bool {
		questions := 0
		for _, n := range list {
			if n.GetEvent() == lgtmv1.NotifyEvent_NOTIFY_EVENT_QUESTION {
				questions++
			}
		}
		return questions >= 2 && bypassed(list)
	})
	if failed := find(list, lgtmv1.NotifyEvent_NOTIFY_EVENT_AGENT_FAILED); failed.GetRoute() != "/p/project/conversation/worker-1" {
		t.Fatalf("The failure is %v.", failed)
	}
	if find(list, lgtmv1.NotifyEvent_NOTIFY_EVENT_SPRINT_DONE) != nil {
		t.Fatal("A sprint that is done made a notification while its event is off.")
	}
	held := 0
	for _, n := range list {
		if n.GetEvent() == lgtmv1.NotifyEvent_NOTIFY_EVENT_QUESTION && n.GetState() == lgtmv1.DeliveryState_DELIVERY_STATE_HELD {
			held++
		}
	}
	if held != 2 || len(f.ntfy.messages()) != 1 {
		t.Fatalf("%d questions are held and the stand-in took %v.", held, f.ntfy.messages())
	}

	f.closeRequest("q2")
	f.offset.Store(int64(2 * time.Hour))
	f.waitFor("The end of quiet hours", func(list []*lgtmv1.Notification) bool {
		sent := 0
		closed := false
		for _, n := range list {
			if n.GetState() == lgtmv1.DeliveryState_DELIVERY_STATE_SENT {
				sent++
			}
			deliveries := n.GetDeliveries()
			if n.GetTitle() == "Closed while held" && n.GetState() == lgtmv1.DeliveryState_DELIVERY_STATE_HELD && len(deliveries) == 2 {
				closed = deliveries[1].GetReason() == "The work closed during quiet hours."
			}
		}
		return sent == 2 && closed
	})
	got := f.ntfy.messages()
	if len(got) != 2 || got[1].Title != "Held question" {
		t.Fatalf("The stand-in took %+v.", got)
	}
}

// Quiet hours cover a window that may pass midnight, in the time zone of the settings.
func TestInQuiet(t *testing.T) {
	t.Parallel()
	at := func(value string) time.Time {
		parsed, err := time.Parse(time.RFC3339, value)
		if err != nil {
			t.Fatal(err)
		}
		return parsed
	}
	overnight := &lgtmv1.QuietHours{On: true, Start: "22:00", End: "07:00", TimeZone: "Europe/Berlin"}
	cases := []struct {
		quiet *lgtmv1.QuietHours
		at    string
		want  bool
	}{
		{overnight, "2026-12-02T21:30:00Z", true},  // 22:30 in Berlin
		{overnight, "2026-12-02T05:59:00Z", true},  // 06:59 in Berlin
		{overnight, "2026-12-02T06:00:00Z", false}, // 07:00 in Berlin
		{overnight, "2026-12-02T20:59:00Z", false}, // 21:59 in Berlin
		{&lgtmv1.QuietHours{On: true, Start: "09:00", End: "17:00", TimeZone: "UTC"}, "2026-12-02T12:00:00Z", true},
		{&lgtmv1.QuietHours{On: true, Start: "09:00", End: "17:00", TimeZone: "UTC"}, "2026-12-02T17:00:00Z", false},
		{&lgtmv1.QuietHours{On: false, Start: "00:00", End: "23:59", TimeZone: "UTC"}, "2026-12-02T12:00:00Z", false},
	}
	for _, c := range cases {
		if got := notify.InQuiet(c.quiet, at(c.at)); got != c.want {
			t.Errorf("InQuiet(%v, %s) is %v.", c.quiet, c.at, got)
		}
	}
}

// The first run's mark and the dismissed invitation are kept in the service's settings.
func TestFirstRunMark(t *testing.T) {
	t.Parallel()
	db := migrated.NewStore(t, "notify_first_run", settings.Migrations())
	service := settings.NewService(db, nil, nil, t.Context(), settings.Options{})
	req := connect.NewRequest(&lgtmv1.SetServiceSettingsRequest{BaseRevision: 1, Settings: &lgtmv1.ServiceSettings{
		FirstRunDone: true, PhoneOfferDismissed: true,
	}})
	req.Header().Set(store.RequestKeyHeader, "first-run")
	if _, err := service.SetServiceSettings(t.Context(), req); err != nil {
		t.Fatal(err)
	}
	var s *lgtmv1.ServiceSettings
	if err := db.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
		var err error
		s, err = settings.Read(ctx, tx)
		return err
	}); err != nil || !s.GetFirstRunDone() || !s.GetPhoneOfferDismissed() {
		t.Fatalf("The settings are %v, %v.", s, errors.Join(err))
	}
}

// The test OpenBao grants the token of ntfy as the server's policy does: the token is written,
// read and deleted, and a sibling name under notifications/ is refused.
func TestNtfyTokenGrant(t *testing.T) {
	t.Parallel()
	address, file := vaulttest.Start(t, [32]byte{7})
	client, err := vault.Open(address, file, false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(client.Close)
	ctx := t.Context()
	if err := client.WriteSecret(ctx, vault.NtfyTokenSecret, []byte("tk_secret")); err != nil {
		t.Fatalf("Writing the token of ntfy answered %v.", err)
	}
	if value, found, err := client.ReadSecret(ctx, vault.NtfyTokenSecret); err != nil || !found || string(value) != "tk_secret" {
		t.Fatalf("Reading the token of ntfy answered %q, %v, %v.", value, found, err)
	}
	if err := client.DeleteSecret(ctx, vault.NtfyTokenSecret); err != nil {
		t.Fatalf("Deleting the token of ntfy answered %v.", err)
	}
	if err := client.WriteSecret(ctx, "notifications/other", []byte("x")); err == nil {
		t.Fatal("A sibling of the token of ntfy was written.")
	}
}

// A stall notice sends one notification, however often its work changes, and none while its project is paused.
func TestProjectStallNotification(t *testing.T) {
	t.Parallel()
	const stalled = lgtmv1.NotifyEvent_NOTIFY_EVENT_PROJECT_STALLED
	f := newFixture(t, "notify_stall", true)
	f.turnOn([]lgtmv1.NotifyEvent{stalled, lgtmv1.NotifyEvent_NOTIFY_EVENT_AGENT_FAILED, lgtmv1.NotifyEvent_NOTIFY_EVENT_SPRINT_DONE}, nil)
	changed := []store.ChangeRef{{Topic: "projects", Key: "project", Change: store.Saved}}
	f.exec(changed, "INSERT INTO project_pauses (project_id, team_id, paused_at) VALUES ('project', '', now())")
	f.exec(changed, "INSERT INTO project_stalls (project_id, id, announced_at) VALUES ('project', 'stall-1', now())")
	f.failAgent("worker-1")
	list := f.waitFor("The failure after the stall", func(list []*lgtmv1.Notification) bool {
		return find(list, lgtmv1.NotifyEvent_NOTIFY_EVENT_AGENT_FAILED) != nil
	})
	if find(list, stalled) != nil {
		t.Fatal("A paused project sent a notification of a stall.")
	}
	f.exec(changed, "DELETE FROM project_pauses")
	f.waitFor("The stall", inState(stalled, lgtmv1.DeliveryState_DELIVERY_STATE_SENT))
	f.exec(changed, "UPDATE project_stalls SET announced_at = now()")
	f.finishSprint("sprint-1")
	list = f.waitFor("The sprint after the stall", func(list []*lgtmv1.Notification) bool { return len(list) > 2 })
	if n := find(list, stalled); len(list) != 3 || n.GetTitle() != "The project Phone app is stalled." || n.GetRoute() != "/p/project" {
		t.Fatalf("The notifications are %v.", list)
	}
}

// The approval of an import's deliverables and the first choice of its delivery ring once each. A refused
// delivery is on the stall notice and rings no question.
func TestImportQuestionNotification(t *testing.T) {
	t.Parallel()
	const approval, merge = lgtmv1.NotifyEvent_NOTIFY_EVENT_APPROVAL, lgtmv1.NotifyEvent_NOTIFY_EVENT_MERGE
	f := newFixture(t, "notify_import", true)
	f.turnOn([]lgtmv1.NotifyEvent{approval, merge, lgtmv1.NotifyEvent_NOTIFY_EVENT_SPRINT_DONE}, nil)
	changed := []store.ChangeRef{{Topic: "projects", Key: "project", Change: store.Saved}}
	f.exec(changed, `UPDATE projects SET import_request_id = 'import', import_scope_ready = true, import_status = 1;
INSERT INTO project_stages (project_id, repository_id, phase_id, workflow_sha256, end_result_agreed) VALUES ('project', 'repository', 'define', decode(repeat('00', 32), 'hex'), false)`)
	list := f.waitFor("The approval", inState(approval, lgtmv1.DeliveryState_DELIVERY_STATE_SENT))
	if n := find(list, approval); n.GetTitle() != "The deliverables of Phone app wait for your approval." || n.GetRoute() != "/p/project/deliverables" {
		t.Fatalf("The approval is %v.", n)
	}
	f.exec(changed, "UPDATE project_stages SET phase_id = 'delivery', end_result_agreed = true, delivery_problem = 'GitHub blocks it.'")
	f.finishSprint("sprint-1")
	list = f.waitFor("The sprint after the refusal", func(list []*lgtmv1.Notification) bool { return len(list) > 1 })
	if find(list, merge) != nil {
		t.Fatal("A refused delivery rang as a question.")
	}
	f.exec(changed, "UPDATE project_stages SET delivery_problem = ''")
	list = f.waitFor("The choice", inState(merge, lgtmv1.DeliveryState_DELIVERY_STATE_SENT))
	if n := find(list, merge); len(list) != 3 || n.GetTitle() != "The verified import of Phone app waits for your choice of the delivery." {
		t.Fatalf("The notifications are %v.", list)
	}
}
