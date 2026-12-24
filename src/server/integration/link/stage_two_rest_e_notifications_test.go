package linktest

import (
	"bytes"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/integration/link/testdata/carriers"
)

const (
	restETopic         = "paired-alerts"
	restEToken         = "fixture-ntfy-token"
	restEDenied        = "fixture-ntfy-denied"
	restETestTitle     = "Test notification from LGTM Studio"
	restEPublicURL     = "https://studio.example.invalid"
	restESent          = webv1.DeliveryState_DELIVERY_STATE_SENT
	restEFailed        = webv1.DeliveryState_DELIVERY_STATE_FAILED
	restEHeld          = webv1.DeliveryState_DELIVERY_STATE_HELD
	restEQuestionEvent = webv1.NotifyEvent_NOTIFY_EVENT_QUESTION
	restEApprovalEvent = webv1.NotifyEvent_NOTIFY_EVENT_APPROVAL
)

func restEEnable(settings *webv1.NotificationSettings, address string) {
	settings.Ntfy = &webv1.NtfyCarrier{Enabled: true, Server: address, Topic: restETopic}
}

func (f *restEFixture) sendTest(t *testing.T) *webv1.SendTestNotificationResponse {
	t.Helper()
	result, err := f.notifications.SendTestNotification(t.Context(), connect.NewRequest(&webv1.SendTestNotificationRequest{
		Carrier: webv1.NotifyCarrier_NOTIFY_CARRIER_NTFY,
	}))
	if err != nil {
		t.Errorf("SendTestNotification failed: %v.", err)
		return nil
	}
	return result.Msg
}

func restECheckPosts(t *testing.T, carrier *carriers.Ntfy, title, link string, statuses ...int) {
	t.Helper()
	var attempts []int
	for _, post := range carrier.Snapshot() {
		if post.Title != title {
			continue
		}
		attempts = append(attempts, post.Status)
		if post.Topic != restETopic || post.Click != link || post.Message == "" || post.Bearer != "Bearer "+restEToken {
			t.Errorf("The ntfy post for %q had the wrong topic, link, text or authorization: topic %q, link %q, text %q.",
				title, post.Topic, post.Click, post.Message)
		}
	}
	if !slices.Equal(attempts, statuses) {
		t.Errorf("ntfy received statuses %v for %q, want %v.", attempts, title, statuses)
	}
}

// E1 and E2. Saving a token hides it in the website's response and watch. The same token
// authorizes a test, a real agent question and a permission request. A rejected token's
// refusal reaches the website. This starts a runner and two scripted leads.
func TestStageTwoRestENtfy(t *testing.T) {
	t.Parallel()
	f := newRestEFixture(t)
	carrier, address := restECarrier(t)
	t.Run("Settings", func(t *testing.T) {
		// Serial. The cases share the parent fixture (address, carrier).
		discovery, err := lgtmv1connect.NewSessionServiceClient(f.server.HTTPClient, f.server.URL).
			GetServer(t.Context(), connect.NewRequest(&webv1.GetServerRequest{}))
		if err != nil || !slices.Contains(discovery.Msg.GetServices(), lgtmv1connect.NotificationServiceName) {
			t.Errorf("GetServer did not announce NotificationService: %v.", err)
		}

		settings := f.notificationSettings(t)
		if settings.GetNtfy().GetEnabled() || settings.GetNtfy().GetTokenSet() {
			t.Error("A fresh server reported ntfy enabled or a token already set.")
		}
		restEEnable(settings, address)
		token := restEToken
		checkToken := func(source string, state *webv1.NotificationSettings) {
			t.Helper()
			encoded, err := protojson.Marshal(state)
			wire, wireErr := proto.Marshal(state)
			if err != nil || wireErr != nil || bytes.Contains(encoded, []byte(token)) ||
				bytes.Contains(wire, []byte(token)) || !state.GetNtfy().GetTokenSet() {
				t.Errorf("%s did not report only that the token was set.", source)
			}
		}
		checkToken("SetNotificationSettings", f.saveNotifications(t, settings, &token))
		checkToken("WatchNotificationSettings", f.notificationSettings(t))
		if result := f.sendTest(t); !result.GetAccepted() {
			t.Errorf("ntfy did not accept the test: %q.", result.GetReason())
		}
		restECheckPosts(t, carrier, restETestTitle, f.server.URL+"/#/notifications", http.StatusOK)

		bad := restEDenied
		f.saveNotifications(t, f.notificationSettings(t), &bad)
		if result := f.sendTest(t); result.GetAccepted() || !strings.Contains(result.GetReason(), carriers.InvalidToken) {
			t.Errorf("The owner's test did not show the token refusal: accepted %t, reason %q.", result.GetAccepted(), result.GetReason())
		}
		if strings.Contains(f.notificationSettings(t).GetNtfy().String(), bad) {
			t.Error("The notification settings leaked the replacement token.")
		}
		posts := carrier.Snapshot()
		if len(posts) != 2 || posts[1].Status != http.StatusUnauthorized || posts[1].Bearer != "Bearer "+bad {
			t.Error("The carrier did not receive and reject the replacement token.")
		}
		f.saveNotifications(t, f.notificationSettings(t), &token)
	})
	t.Run("AgentRequests", func(t *testing.T) {
		// Serial. The cases share the parent fixture (f).
		const (
			question = "Which branch should receive the notes?"
			approval = "git status --short"
		)
		machine := f.machine(t, func(start *linkv1.StartAgent) [][]sprintSevenAction {
			if openingGoal(start) == question {
				return [][]sprintSevenAction{{restEQuestion("first-question", question)}}
			}
			return [][]sprintSevenAction{{stageOneAsk("approval", stageOneClaudeCommand("approval", approval))}}
		})
		f.addFirstRepository(t, machine, "")
		machine.waitChoice(t)
		settings := f.serviceSettings(t)
		settings.PublicAddress = restEPublicURL
		f.saveService(t, settings)

		level := webv1.PermissionLevel_PERMISSION_LEVEL_ASK_BEFORE_EVERY_CHANGE
		part := []struct {
			title string
			event webv1.NotifyEvent
		}{{question, restEQuestionEvent}, {approval, restEApprovalEvent}}
		for _, check := range part {
			t.Run(check.event.String(), func(t *testing.T) {
				// Serial. The cases share the parent fixture (carrier, f).
				lead := machine.createLeadOn(t, machine.repositoryID, check.title, &level)
				request := f.request(t, lead, check.event)
				route := restERequestRoute(request)
				if n := f.awaitNotification(t, route, restESent); n != nil &&
					(n.GetTitle() != check.title || n.GetEvent() != check.event || n.GetRead()) {
					t.Errorf("History showed %s %q (read %t), want an unread %s titled %q.",
						n.GetEvent(), n.GetTitle(), n.GetRead(), check.event, check.title)
				}
				restECheckPosts(t, carrier, check.title, restEPublicURL+"/#"+route, http.StatusOK)
			})
		}
	})
}

// E3. A finished sprint is suppressed while its event is off. While a real question is held,
// a scripted agent failure bypasses quiet hours. Moving the configured end into the past
// lets the open question reach ntfy without waiting for the wall clock. The fixture
// starts two leads and moves a sprint through the build loop.
func TestStageTwoRestEQuietHours(t *testing.T) {
	t.Parallel()
	const question = "Should the fixture keep its old name?"
	const sprintName = "Finish the glossary"
	const crashGoal = "Report a crash during quiet hours"
	f := newRestEFixture(t)
	carrier, address := restECarrier(t)
	settings := f.notificationSettings(t)
	restEEnable(settings, address)
	token := restEToken
	now := time.Now().UTC()
	settings.Quiet = &webv1.QuietHours{On: true, TimeZone: "UTC", UrgentBypass: true,
		Start: now.Add(-time.Hour).Format("15:04"), End: now.Add(time.Hour).Format("15:04")}
	settings.Events = []webv1.NotifyEvent{restEQuestionEvent, webv1.NotifyEvent_NOTIFY_EVENT_AGENT_FAILED}
	settings = f.saveNotifications(t, settings, &token)
	service := f.serviceSettings(t)
	service.Stall.On = false
	f.saveService(t, service)

	machine := f.machine(t, func(start *linkv1.StartAgent) [][]sprintSevenAction {
		if openingGoal(start) == crashGoal {
			exit := 1
			return [][]sprintSevenAction{{{sprintSixAction: sprintSixAction{Exit: &exit}}}}
		}
		return [][]sprintSevenAction{{
			sevenWait(partThreeAAgreed),
			partThreeANoScreenChanges(),
			sevenCall(sprintSevenCall{Tool: "plan_sprint", Result: "planned", Arguments: map[string]any{
				"name": sprintName, "goal": "The glossary is ready.",
			}}),
			sevenWait("question"),
			restEQuestion("held-question", question),
		}}
	})
	f.addFirstRepository(t, machine, "")
	lead, start, project := machine.createLead(t, "Finish the glossary and ask before renaming")
	board := &partThreeAFixture{sprintSevenFixture: machine, work: f.work}
	board.agree(t, project, start)
	sprintID := partThreeAText(board.succeeded(t, start, "planned"), "sprint_id")
	if sprintID == "" {
		t.Fatal("plan_sprint did not return a sprint identifier.")
	}
	for _, phase := range []string{"build", "verify", "review", "handover", "done"} {
		moved, err := f.work.MoveSprint(t.Context(), partThreeBKeyed(&webv1.MoveSprintRequest{
			SprintId: sprintID, ToPhaseId: phase, OverrideGate: true,
		}))
		if err != nil || moved.Msg.GetSprint().GetPhaseId() != phase {
			t.Fatalf("The owner could not move the fixture sprint to %s: %v.", phase, err)
		}
	}

	machine.release(t, start, "question")
	route := restERequestRoute(f.request(t, lead, restEQuestionEvent))
	held := f.awaitNotification(t, route, restEHeld)
	failed, _, failedProject := machine.createLead(t, crashGoal)
	machine.log.wait(t, sprintSixWait, "the stand-in process to fail during its turn", failed,
		lifecycleFailed(webv1.AgentFailureReason_AGENT_FAILURE_REASON_PROCESS_ENDED, false, false))
	failedRoute := "/p/" + failedProject + "/conversation/" + failed
	urgent := f.awaitNotification(t, failedRoute, restESent)
	posts := carrier.Snapshot()
	if len(posts) != 1 || posts[0].Click != f.server.URL+"/#"+failedRoute ||
		posts[0].Priority != 4 || urgent.GetEvent() != webv1.NotifyEvent_NOTIFY_EVENT_AGENT_FAILED {
		t.Errorf("While quiet hours were active, ntfy received %d posts, want only the urgent failure.", len(posts))
	}

	settings.Quiet.End = now.Add(-30 * time.Minute).Format("15:04")
	f.saveNotifications(t, settings, nil)
	if sent := f.awaitNotification(t, route, restESent); sent != nil && sent.GetId() != held.GetId() {
		t.Error("The released question has a different notification identifier.")
	}
	restECheckPosts(t, carrier, question, f.server.URL+"/#"+route, http.StatusOK)
	for _, post := range carrier.Snapshot() {
		if strings.Contains(post.Title, sprintName) || strings.Contains(post.Click, sprintID) {
			t.Errorf("The disabled sprint event reached ntfy: %q.", post.Title)
		}
	}
	for _, notice := range f.history(t) {
		if notice.GetEvent() == webv1.NotifyEvent_NOTIFY_EVENT_SPRINT_DONE {
			t.Errorf("The disabled sprint event entered notification history: %q.", notice.GetTitle())
		}
	}
}

// E4. One refusal gets an automatic retry. Two refusals require the owner's retry, and
// the history keeps the attempts and the route. Mark all read persists through a fresh watch.
func TestStageTwoRestERetries(t *testing.T) {
	t.Parallel()
	const once = "Which file should be kept?"
	const twice = "Which path should be used?"
	f := newRestEFixture(t)
	carrier, address := restECarrier(t)
	carrier.Refuse(once, 1)
	carrier.Refuse(twice, 2)
	settings := f.notificationSettings(t)
	restEEnable(settings, address)
	token := restEToken
	f.saveNotifications(t, settings, &token)

	machine := f.machine(t, func(start *linkv1.StartAgent) [][]sprintSevenAction {
		return [][]sprintSevenAction{{restEQuestion("retry-question", openingGoal(start))}}
	})
	f.addFirstRepository(t, machine, "")
	lead, _, _ := machine.createLead(t, once)
	onceRoute := restERequestRoute(f.request(t, lead, restEQuestionEvent))
	f.checkAttempts(t, onceRoute, restESent, restEFailed, restESent)
	restECheckPosts(t, carrier, once, f.server.URL+"/#"+onceRoute, http.StatusServiceUnavailable, http.StatusOK)

	lead, _, _ = machine.createLead(t, twice)
	twiceRoute := restERequestRoute(f.request(t, lead, restEQuestionEvent))
	refused := f.checkAttempts(t, twiceRoute, restEFailed, restEFailed, restEFailed)
	if refused != nil {
		timer := time.NewTimer(2 * restERetryDelay)
		defer timer.Stop()
		select {
		case <-timer.C:
		case <-t.Context().Done():
			return
		}
		restECheckPosts(t, carrier, twice, f.server.URL+"/#"+twiceRoute, http.StatusServiceUnavailable, http.StatusServiceUnavailable)
		if _, err := f.notifications.RetryNotification(t.Context(), partThreeBKeyed(&webv1.RetryNotificationRequest{Id: refused.GetId()})); err != nil {
			t.Errorf("The owner's retry was refused: %v.", err)
		} else {
			f.checkAttempts(t, twiceRoute, restESent, restEFailed, restEFailed, restESent)
			restECheckPosts(t, carrier, twice, f.server.URL+"/#"+twiceRoute,
				http.StatusServiceUnavailable, http.StatusServiceUnavailable, http.StatusOK)
		}
	}

	if _, err := f.notifications.MarkNotificationsRead(t.Context(), partThreeBKeyed(&webv1.MarkNotificationsReadRequest{All: true})); err != nil {
		t.Errorf("Mark all read failed: %v.", err)
	}
	history := f.history(t)
	if len(history) != 2 {
		t.Errorf("History contains %d notifications, want two.", len(history))
	}
	for _, notice := range history {
		if !notice.GetRead() {
			t.Errorf("Notification %q is unread after Mark all read.", notice.GetTitle())
		}
	}
}

func (f *restEFixture) checkAttempts(t *testing.T, route string, state webv1.DeliveryState, want ...webv1.DeliveryState) *webv1.Notification {
	t.Helper()
	notice := f.awaitNotification(t, route, state)
	if notice == nil {
		return nil
	}
	var attempts []webv1.DeliveryState
	for _, attempt := range notice.GetDeliveries() {
		attempts = append(attempts, attempt.GetState())
		if attempt.GetState() == restEFailed && !strings.Contains(attempt.GetReason(), carriers.TemporaryRefusal) {
			t.Errorf("The failed delivery for %s has reason %q, want the carrier's refusal.", route, attempt.GetReason())
		}
	}
	if !slices.Equal(attempts, want) || notice.GetRead() {
		t.Errorf("History for %s shows attempts %v (read %t), want unread with attempts %v.", route, attempts, notice.GetRead(), want)
	}
	return notice
}
