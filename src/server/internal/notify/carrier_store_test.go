package notify

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/integration/link/testdata/carriers"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest/migrated"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/vault"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/vault/vaulttest"
)

func TestLegacyNtfyDeliveriesMigrate(t *testing.T) {
	t.Parallel()
	first, err := embeddedMigrations.ReadFile("migrations/0001_notifications.sql")
	if err != nil {
		t.Fatal(err)
	}
	db := migrated.NewStore(t, "notify_legacy", store.Migrations{
		Part: "notify", Files: fstest.MapFS{"0001_notifications.sql": &fstest.MapFile{Data: first}},
	})
	ctx := t.Context()
	if err := db.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `
INSERT INTO notifications (id, event, source_id, source_key, title, route, created_at, state, active, next_attempt_at, retries_left)
VALUES ('old', 1, 'one', 'one', 'Old pending', '/notifications', now(), 1, true, now(), 0),
       ('none', 1, 'two', 'two', 'No carrier', '/notifications', now(), 5, false, NULL, 0);
INSERT INTO notification_deliveries (notification_id, number, carrier, state, reason, at)
VALUES ('old', 1, 1, 3, '', now()), ('old', 2, 1, 4, 'Unreachable', now());`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(ctx, Migrations()); err != nil {
		t.Fatal(err)
	}
	if err := db.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		old, _, err := readNotification(ctx, tx, "old")
		if err != nil {
			return err
		}
		if old.GetState() != deliveryPending || len(old.GetCarrierDeliveries()) != 1 ||
			old.GetCarrierDeliveries()[0].GetCarrier() != ntfyDelivery || old.GetCarrierDeliveries()[0].GetReason() != "Unreachable" ||
			len(old.GetDeliveries()) != 2 || old.GetDeliveries()[0].GetState() != deliveryHeld || old.GetDeliveries()[1].GetState() != deliveryFailed {
			t.Fatalf("The migrated ntfy notification is %v.", old)
		}
		noCarrier, _, err := readNotification(ctx, tx, "none")
		if err == nil && (noCarrier.GetState() != deliveryOff || len(noCarrier.GetCarrierDeliveries()) != 0) {
			t.Fatalf("The migration added a carrier to %v.", noCarrier)
		}
		var left int16
		if err == nil {
			err = tx.QueryRow(ctx, "SELECT retries_left FROM notification_carriers WHERE notification_id = 'old'").Scan(&left)
			if err == nil && left != 0 {
				t.Fatal("The migration gave the old delivery another automatic attempt.")
			}
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

func TestEmailQueueUncertaintyAndDisable(t *testing.T) {
	t.Parallel()
	const username, password = "fixture-user", "fixture-password"
	ctx := t.Context()
	db := migrated.NewStore(t, "notify_email", Migrations())
	sink := carriers.NewSMTP(t, true, username, password)
	baoAddress, credential := vaulttest.Start(t, [32]byte{8})
	bao, err := vault.Open(baoAddress, credential, false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(bao.Close)
	now := time.Now().UTC().Truncate(time.Minute)
	service := New(Options{Store: db, Secrets: bao, SMTPRoots: sink.Roots,
		Now: func() time.Time { return now }, Limits: Limits{RetryAfter: time.Second, Attempt: time.Second}})

	save := func(key string, settings *lgtmv1.NotificationSettings, replace, clear bool) (*lgtmv1.NotificationSettings, error) {
		req := connect.NewRequest(&lgtmv1.SetNotificationSettingsRequest{
			BaseRevision: settings.GetRevision(), Settings: settings, ClearSmtpCredentials: clear,
		})
		if replace {
			req.Msg.SmtpUsername, req.Msg.SmtpPassword = proto.String(username), proto.String(password)
		}
		req.Header().Set(store.RequestKeyHeader, key)
		response, err := service.SetNotificationSettings(ctx, req)
		if err != nil {
			return nil, err
		}
		return response.Msg.GetSettings(), nil
	}
	record := func(runID string) *lgtmv1.Notification {
		t.Helper()
		if err := db.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
			return service.RecordNightlyRun(ctx, tx, runID, "project", lgtmv1.RunState_RUN_STATE_PASSED)
		}); err != nil {
			t.Fatal(err)
		}
		var item *lgtmv1.Notification
		if err := db.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
			items, err := History(ctx, tx, now)
			for _, n := range items {
				if strings.HasSuffix(n.GetRoute(), "?run="+runID) {
					item = n
				}
			}
			return err
		}); err != nil || item == nil {
			t.Fatalf("Could not read the nightly record: %v", err)
		}
		return item
	}

	if n := record("without-carrier"); n.GetState() != deliveryOff {
		t.Fatalf("A nightly run without delivery did not reach history: %v", n)
	}
	settings := Defaults()
	settings.Email = &lgtmv1.EmailCarrier{Enabled: true, Host: sink.Host, Port: sink.Port, Tls: lgtmv1.SmtpTls_SMTP_TLS_IMPLICIT,
		Sender: "studio@example.invalid", Recipient: "owner@example.invalid"}
	if _, err := save("email-without-credentials", settings, false, false); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("Enabling email without credentials returned %v.", err)
	}
	settings, err = save("enable-email", settings, true, false)
	if err != nil || !settings.GetEmail().GetCredentialsSet() {
		t.Fatalf("Saving SMTP credentials failed: %v", err)
	}
	wrongHost := proto.CloneOf(settings)
	wrongHost.Email.Host = "other.example.invalid"
	if _, err := save("changed-host", wrongHost, false, false); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("Moving credentials to a different relay returned %v.", err)
	}

	record("lost-ack")
	sink.ReplyToData("")
	if err := service.dispatchOnce(ctx); err != nil {
		t.Fatal(err)
	}
	n := record("lost-ack")
	if n.GetState() != deliveryUncertain || len(n.GetCarrierDeliveries()) != 1 {
		t.Fatalf("The notification did not record its uncertain delivery: %v", n)
	}
	req := connect.NewRequest(&lgtmv1.RetryNotificationRequest{Id: n.GetId(), Carrier: emailDelivery})
	req.Header().Set(store.RequestKeyHeader, "retry-uncertain")
	if _, err := service.RetryNotification(ctx, req); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("Retry of an uncertain delivery returned %v.", err)
	}
	now = now.Add(time.Minute)
	if err := service.dispatchOnce(ctx); err != nil || len(sink.Mail()) != 1 {
		t.Fatalf("Uncertain delivery was replayed or dispatch failed: %v", err)
	}

	settings.Quiet = &lgtmv1.QuietHours{On: true, Start: now.Add(-time.Hour).Format("15:04"),
		End: now.Add(time.Hour).Format("15:04"), TimeZone: "UTC"}
	settings, err = save("start-quiet", settings, false, false)
	if err != nil {
		t.Fatal(err)
	}
	if n := record("held"); n.GetState() != deliveryHeld {
		t.Fatalf("Quiet hours did not hold the email: %v", n)
	}
	settings.Email.Enabled = false
	settings, err = save("disable-email", settings, false, false)
	if err != nil {
		t.Fatal(err)
	}
	settings.Email.Enabled, settings.Quiet.On = true, false
	settings, err = save("enable-again", settings, false, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := service.dispatchOnce(ctx); err != nil || len(sink.Mail()) != 1 {
		t.Fatalf("Re-enabling email restored a retired delivery or dispatch failed: %v", err)
	}
	if n := record("held"); n.GetState() != deliveryOff || len(n.GetCarrierDeliveries()) != 1 {
		t.Fatalf("The retired delivery did not stay off: %v", n)
	}
	var ntfySends atomic.Int32
	ntfyServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		ntfySends.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(ntfyServer.Close)
	settings.Ntfy = &lgtmv1.NtfyCarrier{Enabled: true, Server: ntfyServer.URL, Topic: "nightly"}
	settings, err = save("enable-ntfy", settings, false, false)
	if err != nil {
		t.Fatal(err)
	}
	n = record("retry-email-only")
	sink.ReplyToData("451 Temporary failure", "451 Temporary failure")
	if err := service.dispatchOnce(ctx); err != nil {
		t.Fatal(err)
	}
	now = now.Add(time.Second)
	if err := service.dispatchOnce(ctx); err != nil {
		t.Fatal(err)
	}
	req = connect.NewRequest(&lgtmv1.RetryNotificationRequest{Id: n.GetId(), Carrier: emailDelivery})
	req.Header().Set(store.RequestKeyHeader, "retry-failed-email")
	if _, err := service.RetryNotification(ctx, req); err != nil {
		t.Fatal(err)
	}
	if err := service.dispatchOnce(ctx); err != nil {
		t.Fatal(err)
	}
	n = record("retry-email-only")
	if n.GetState() != deliverySent || ntfySends.Load() != 1 || len(sink.Mail()) != 2 {
		t.Fatalf("The owner's retry did not settle only email: %v", n)
	}
	cleared, err := save("clear-email", settings, false, true)
	if err != nil || cleared.GetEmail().GetCredentialsSet() || cleared.GetEmail().GetEnabled() {
		t.Fatalf("Clearing the credentials failed: %v", err)
	}
	if _, found, err := bao.ReadSecret(ctx, smtpSecret); err != nil || found {
		t.Fatal("OpenBao still holds the cleared credentials.")
	}
}
