package linktest

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/integration/link/testdata/carriers"
	"github.com/qnlbnsl/lgtm-studio/src/server/servertest"
)

const restERetryDelay = 200 * time.Millisecond

type restEFixture struct {
	server        *servertest.Server
	notifications lgtmv1connect.NotificationServiceClient
	settings      lgtmv1connect.SettingsServiceClient
	requests      lgtmv1connect.RequestServiceClient
	projects      lgtmv1connect.ProjectServiceClient
	agents        lgtmv1connect.AgentServiceClient
	work          lgtmv1connect.WorkServiceClient
	page          lgtmv1connect.RunnerServiceClient
}

func newRestEFixture(t *testing.T) *restEFixture {
	t.Helper()
	requirePostgres(t)
	options := servertest.Options{Password: fixturePassword}
	options.Limits.NotifyPoll = 50 * time.Millisecond
	options.Limits.NotifyRetry = restERetryDelay
	server := startPairedServer(t, options)
	page := server.Clients(t)
	httpClient := copyProjectHTTPClient(server.HTTPClient)
	return &restEFixture{
		server: server, page: page,
		notifications: lgtmv1connect.NewNotificationServiceClient(httpClient, server.URL),
		settings:      lgtmv1connect.NewSettingsServiceClient(httpClient, server.URL),
		requests:      lgtmv1connect.NewRequestServiceClient(httpClient, server.URL),
		projects:      lgtmv1connect.NewProjectServiceClient(httpClient, server.URL),
		agents:        lgtmv1connect.NewAgentServiceClient(httpClient, server.URL),
		work:          lgtmv1connect.NewWorkServiceClient(httpClient, server.URL),
	}
}

// machine starts a real runner without registering a repository. E5 registers the first one itself.
func (f *restEFixture) machine(t *testing.T, plan func(*linkv1.StartAgent) [][]sprintSevenAction) *sprintSevenFixture {
	t.Helper()
	life := &lifecycleFixture{
		server: f.server, page: f.page, projects: f.projects, agents: f.agents,
		written: make(map[string]bool), opts: newClient(t, new(diagnostics)),
	}
	six := &sprintSixFixture{lifecycleFixture: life}
	seven := &sprintSevenFixture{sprintSixFixture: six, startCommands: make(map[string]*linkv1.StartAgent)}
	seven.plan7 = func(_ int, id string, start *linkv1.StartAgent) sprintSevenConfig {
		config := seven.config(id)
		config.Options = stageOneSessionOptions("claude")
		if plan != nil {
			config.Turns = plan(start)
		}
		return config
	}
	life.scenario = seven.scenario
	home := life.opts.Getenv("HOME")
	life.root = filepath.Join(home, "repositories")
	life.scripts = filepath.Join(home, "scripts")
	life.markers = filepath.Join(home, "markers")
	for _, dir := range []string{life.root, life.scripts, life.markers} {
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	installVersionProbe(t, &life.opts)
	life.relay = startRelayWithControls(t, new(lifecycleUpstream).client(t, f.server.URL), relayControls{beforeReply: life.beforeReply})
	life.id = join(t, f.page, life.opts, life.relay.address)
	life.db = openObserver(t, f.server)
	writeItemSevenSettings(t, life.opts.StateDir, life.root, 4)
	describe := six.standIn("describe")
	describe.SessionID, describe.Journal = sprintSixDescribe, ""
	describe.Options = stageOneSessionOptions("claude")
	body, err := json.Marshal(describe)
	if err != nil || writeLifecycleFile(filepath.Join(life.scripts, "describe.json"), body) != nil {
		t.Fatal("Could not write the stand-in description.")
	}
	life.tools = sprintSixTools(t, life.scripts, nil)
	attachSprintFiveRunner(&life.opts, life.tools)
	life.log = startLifecycleAgentLog(t, f.agents)
	approve(t, f.page, life.id, "Notifications and first run fixture")
	startRunner(t, life.opts)
	waitForClient(t, f.page, life.id, webv1.RunnerState_RUNNER_STATE_ONLINE)
	return seven
}

func restECarrier(t *testing.T) (*carriers.Ntfy, string) {
	t.Helper()
	standIn := carriers.NewNtfy(restEToken)
	server := httptest.NewServer(standIn)
	t.Cleanup(server.Close)
	return standIn, server.URL
}

func (f *restEFixture) notificationSettings(t *testing.T) *webv1.NotificationSettings {
	t.Helper()
	snapshot := partThreeASnapshot(t, "notification settings", func(ctx context.Context) (*connect.ServerStreamForClient[webv1.WatchNotificationSettingsResponse], error) {
		return f.notifications.WatchNotificationSettings(ctx, connect.NewRequest(&webv1.WatchNotificationSettingsRequest{}))
	}).GetAll().GetSettings()
	if len(snapshot) != 1 {
		t.Fatalf("WatchNotificationSettings sent %d settings records, want one.", len(snapshot))
	}
	return snapshot[0]
}

func (f *restEFixture) saveNotifications(t *testing.T, current *webv1.NotificationSettings, token *string) *webv1.NotificationSettings {
	t.Helper()
	res, err := f.notifications.SetNotificationSettings(t.Context(), partThreeBKeyed(&webv1.SetNotificationSettingsRequest{
		BaseRevision: current.GetRevision(), Settings: current, NtfyToken: token,
	}))
	if err != nil {
		t.Fatalf("Saving notification settings failed: %v.", err)
	}
	return res.Msg.GetSettings()
}

func (f *restEFixture) history(t *testing.T) []*webv1.Notification {
	t.Helper()
	return partThreeASnapshot(t, "notification history", func(ctx context.Context) (*connect.ServerStreamForClient[webv1.WatchNotificationsResponse], error) {
		return f.notifications.WatchNotifications(ctx, connect.NewRequest(&webv1.WatchNotificationsRequest{}))
	}).GetAll().GetNotifications()
}

func (f *restEFixture) awaitNotification(t *testing.T, route string, state webv1.DeliveryState) *webv1.Notification {
	t.Helper()
	ctx, cancel := fixtureContext(t, 12*time.Second)
	defer cancel()
	watch, err := f.notifications.WatchNotifications(ctx, connect.NewRequest(&webv1.WatchNotificationsRequest{}))
	if err != nil {
		t.Errorf("Opening notification history failed: %v.", err)
		return nil
	}
	defer watch.Close()
	matches := func(n *webv1.Notification) bool { return n.GetRoute() == route && n.GetState() == state }
	for watch.Receive() {
		update := watch.Msg()
		if index := slices.IndexFunc(update.GetAll().GetNotifications(), matches); index >= 0 {
			return update.GetAll().GetNotifications()[index]
		}
		if n := update.GetSaved(); matches(n) {
			return n
		}
	}
	t.Errorf("The notification for %s did not reach state %s: %v.", route, state, watch.Err())
	return nil
}

func (f *restEFixture) serviceSettings(t *testing.T) *webv1.ServiceSettings {
	t.Helper()
	snapshot := partThreeASnapshot(t, "service settings", func(ctx context.Context) (*connect.ServerStreamForClient[webv1.WatchServiceSettingsResponse], error) {
		return f.settings.WatchServiceSettings(ctx, connect.NewRequest(&webv1.WatchServiceSettingsRequest{}))
	}).GetAll().GetViews()
	if len(snapshot) != 1 {
		t.Fatalf("WatchServiceSettings sent %d settings records, want one.", len(snapshot))
	}
	return snapshot[0].GetSettings()
}

func (f *restEFixture) saveService(t *testing.T, settings *webv1.ServiceSettings) {
	t.Helper()
	_, err := f.settings.SetServiceSettings(t.Context(), partThreeBKeyed(&webv1.SetServiceSettingsRequest{
		BaseRevision: settings.GetRevision(), Settings: settings,
	}))
	if err != nil {
		t.Errorf("Saving service settings failed: %v.", err)
	}
}

func restEQuestion(id, title string) sprintSevenAction {
	args := stageOneTwoQuestions(id)
	params := args["params"].(map[string]any)
	params["message"] = title
	return stageOneElicit(id, args)
}

func (f *restEFixture) request(t *testing.T, agent string, event webv1.NotifyEvent) *webv1.Request {
	t.Helper()
	return stageOneWaitRequest(t, f.requests, fmt.Sprintf("the lead's open %s request", event), stageOneOpen(func(r *webv1.Request) bool {
		return r.GetAgentId() == agent && ((event == webv1.NotifyEvent_NOTIFY_EVENT_QUESTION && r.GetQuestion() != nil) ||
			(event == webv1.NotifyEvent_NOTIFY_EVENT_APPROVAL && r.GetPermission() != nil))
	}))
}

func restERequestRoute(r *webv1.Request) string {
	return "/p/" + r.GetProjectId() + "/conversation/" + r.GetAgentId() + "?req=" + r.GetId()
}
