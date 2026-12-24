package linktest

import (
	"bytes"
	"context"
	"io"
	"mime/quotedprintable"
	"net/mail"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/integration/link/testdata/carriers"
	"github.com/qnlbnsl/lgtm-studio/src/server/servertest"
)

// G8 uses a signed machine peer and the real website services, storage and dispatcher.
// The fixture seeds the work already in progress, so no harness or Actions runner is started.
func TestFinalGapsNotifications(t *testing.T) {
	t.Parallel()
	requirePostgres(t)
	const username, password = "fixture-relay-user", "fixture-mail-password"
	email := carriers.NewSMTP(t, false, username, password)
	ntfy, address := restECarrier(t)
	options := servertest.Options{Password: fixturePassword, NotifySMTPRoots: email.Roots}
	options.Limits.NotifyPoll = 30 * time.Millisecond
	options.Limits.NotifyRetry = 100 * time.Millisecond
	server := startPairedServer(t, options)
	clients := server.Clients(t)
	f := &restEFixture{
		server: server, notifications: lgtmv1connect.NewNotificationServiceClient(server.HTTPClient, server.URL),
	}
	db := openObserver(t, server)

	checkSecrets := func(res proto.Message) {
		t.Helper()
		raw, err := proto.Marshal(res)
		if err != nil || bytes.Contains(raw, []byte(password)) || bytes.Contains(raw, []byte(username)) {
			t.Fatal("A notification response exposed the mail credentials.")
		}
	}
	settings := f.notificationSettings(t)
	settings.Email = &webv1.EmailCarrier{
		Enabled: true, Host: email.Host, Port: email.Port, Tls: webv1.SmtpTls_SMTP_TLS_STARTTLS,
		Sender: "studio@example.invalid", Recipient: "owner@example.invalid",
	}
	settings.Quiet = &webv1.QuietHours{
		On: true, Start: time.Now().UTC().Add(-time.Hour).Format("15:04"), End: time.Now().UTC().Add(time.Hour).Format("15:04"), TimeZone: "UTC",
	}
	restEEnable(settings, address)
	token := restEToken
	saved, err := f.notifications.SetNotificationSettings(t.Context(), partThreeBKeyed(&webv1.SetNotificationSettingsRequest{
		BaseRevision: settings.GetRevision(), Settings: settings, NtfyToken: &token,
		SmtpUsername: proto.String(username), SmtpPassword: proto.String(password),
	}))
	if err != nil || !saved.Msg.GetSettings().GetEmail().GetCredentialsSet() {
		t.Fatalf("Saving the relay credentials failed: %v", err)
	}
	checkSecrets(saved.Msg)
	settings = f.notificationSettings(t)
	checkSecrets(settings)
	stored := scalar[[]byte](t, db, "SELECT settings FROM notification_settings")
	if !settings.GetEmail().GetCredentialsSet() || bytes.Contains(stored, []byte(password)) || bytes.Contains(stored, []byte(username)) {
		t.Fatal("The settings did not record only the credentials' presence.")
	}

	test, err := f.notifications.SendTestNotification(t.Context(), connect.NewRequest(&webv1.SendTestNotificationRequest{
		Carrier: webv1.NotifyCarrier_NOTIFY_CARRIER_EMAIL,
	}))
	if err != nil || !test.Msg.GetAccepted() {
		t.Fatalf("The relay did not accept the test: %v", err)
	}
	checkSecrets(test.Msg)
	if messages := email.Mail(); len(messages) != 1 || messages[0].Recipient != "TO:<owner@example.invalid>" ||
		!strings.Contains(messages[0].Data, "Subject: "+restETestTitle) {
		t.Fatal("The configured recipient did not receive the test mail.")
	}

	opts := newClient(t, new(diagnostics))
	machineID := join(t, clients, opts, server.URL)
	approve(t, clients, machineID, "Nightly run fixture")
	projectID, runID := newPairedID(), newPairedID()
	execute(t, db, `INSERT INTO repositories (id, name, main_branch, remote_omitted)
VALUES ('nightly-repository', 'Nightly repository', 'main', true)`)
	execute(t, db, `INSERT INTO projects (id, repository_id, folder_id, machine_id, lead_agent_id, name, goal, branch)
VALUES ($1, 'nightly-repository', 'nightly-folder', $2, 'nightly-lead', 'Nightly project', 'Check the project', 'nightly')`, projectID, machineID)
	execute(t, db, `INSERT INTO action_runs
(id, project_id, repository_id, path, name, commit, branch, machine_id, checkout_path, role, starter, trigger, state, sent, started_at)
VALUES ($1, $2, 'nightly-repository', '.github/workflows/full.yml', 'Full run', repeat('a', 40),
    'nightly', $3, '/fixture/checkout', 2, 'trigger', 'nightly', 2, true, clock_timestamp())`, runID, projectID, machineID)

	ctx, cancel := fixtureContext(t, 6*time.Second)
	stream := server.Link().Open(ctx)
	authenticateScriptedLink(t, stream, server.SigningPublicKey, opts, machineID, 1)
	for _, number := range []uint64{1, 2} {
		sendPairedFrame(t, stream, pairedEvent(&linkv1.Event{
			Number: number, HappenedAt: timestamppb.Now(), Report: &linkv1.Event_ActionRunEnded{ActionRunEnded: &linkv1.ActionRunEnded{
				RunId: runID, Outcome: linkv1.RunState_RUN_STATE_PASSED,
			}},
		}))
		for receivePairedFrame(t, stream).GetEventAck().GetThrough() < number {
		}
	}
	cancel()
	_ = stream.CloseRequest()
	_ = stream.CloseResponse()

	route := "/p/" + projectID + "/actions?run=" + runID
	held := f.awaitNotification(t, route, restEHeld)
	if held == nil || held.GetEvent() != webv1.NotifyEvent_NOTIFY_EVENT_NIGHTLY_RUN || len(held.GetCarrierDeliveries()) != 2 ||
		held.GetCarrierDeliveries()[0].GetState() != restEHeld || held.GetCarrierDeliveries()[1].GetState() != restEHeld ||
		len(email.Mail()) != 1 || len(ntfy.Snapshot()) != 0 {
		t.Fatal("Quiet hours did not hold both deliveries.")
	}

	server.Restart(t)
	server.Clients(t)
	email.ReplyToData("451 "+password, "451 "+password)
	settings = f.notificationSettings(t)
	settings.Quiet.On = false
	f.saveNotifications(t, settings, nil)
	failed := f.awaitNotification(t, route, restEFailed)
	if failed == nil || failed.GetId() != held.GetId() || len(failed.GetCarrierDeliveries()) != 2 ||
		failed.GetCarrierDeliveries()[0].GetState() != restESent || failed.GetCarrierDeliveries()[1].GetState() != restEFailed {
		t.Fatal("The two carriers did not settle independently after restart.")
	}
	checkSecrets(failed)
	if _, err := f.notifications.RetryNotification(t.Context(), partThreeBKeyed(&webv1.RetryNotificationRequest{
		Id: failed.GetId(), Carrier: webv1.NotifyCarrier_NOTIFY_CARRIER_EMAIL,
	})); err != nil {
		t.Fatalf("Retrying only email failed: %v", err)
	}
	sent := f.awaitNotification(t, route, restESent)
	if sent == nil || sent.GetId() != held.GetId() || sent.GetTitle() != "Nightly full run passed." {
		t.Fatal("The nightly conclusion did not reach the owner after retry.")
	}
	if history := f.history(t); len(history) != 1 {
		t.Fatalf("The repeated conclusion produced %d notifications.", len(history))
	}
	link := server.URL + "/#" + route
	if posts := ntfy.Snapshot(); len(posts) != 1 || posts[0].Click != link {
		t.Fatal("The successful ntfy delivery was repeated or did not link the run.")
	}
	messages := email.Mail()
	if len(messages) != 2 {
		t.Fatal("The test and the successful retry did not each deliver one mail.")
	}
	message, err := mail.ReadMessage(strings.NewReader(messages[1].Data))
	if err != nil || message.Header.Get("Subject") != sent.GetTitle() {
		t.Fatal("The email did not carry the nightly outcome.")
	}
	body, err := io.ReadAll(quotedprintable.NewReader(message.Body))
	if err != nil || !strings.Contains(string(body), link) {
		t.Fatal("The email did not link to the settled run.")
	}
	actions := lgtmv1connect.NewActionServiceClient(server.HTTPClient, server.URL)
	runs := partThreeASnapshot(t, "nightly Actions run", func(ctx context.Context) (*connect.ServerStreamForClient[webv1.WatchActionRunsResponse], error) {
		return actions.WatchActionRuns(ctx, connect.NewRequest(&webv1.WatchActionRunsRequest{ProjectId: projectID}))
	}).GetAll().GetRuns()
	if len(runs) != 1 || runs[0].GetId() != runID || runs[0].GetState() != webv1.RunState_RUN_STATE_PASSED {
		t.Fatal("The Actions route did not identify the run that settled.")
	}
}
