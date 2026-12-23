package notify

import (
	"strings"
	"testing"
	"time"

	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/integration/link/testdata/carriers"
)

func TestSMTPDelivery(t *testing.T) {
	t.Parallel()
	const password = "smtp-fixture-secret"
	for _, mode := range []lgtmv1.SmtpTls{lgtmv1.SmtpTls_SMTP_TLS_IMPLICIT, lgtmv1.SmtpTls_SMTP_TLS_STARTTLS} {
		t.Run(mode.String(), func(t *testing.T) {
			t.Parallel()
			sink := carriers.NewSMTP(t, mode == lgtmv1.SmtpTls_SMTP_TLS_IMPLICIT, "fixture", password)
			set := &lgtmv1.EmailCarrier{
				Host: sink.Host, Port: sink.Port, Tls: mode, Sender: "studio@example.invalid", Recipient: "owner@example.invalid",
			}
			mail := smtpCarrier{settings: set, credentials: smtpCredentials{Username: "fixture", Password: password}, roots: sink.Roots}
			m := message{Title: "Nightly run passed", Text: "Nightly full run settled.", Link: "https://studio.example.invalid/#/p/project/actions?run=night"}
			if result := mail.send(t.Context(), time.Second, m); result.state != lgtmv1.DeliveryState_DELIVERY_STATE_SENT {
				t.Fatalf("Test mail did not arrive: %v", result)
			}
			got := sink.Mail()
			if len(got) != 1 || got[0].Recipient != "TO:<owner@example.invalid>" ||
				!strings.Contains(got[0].Data, "Subject: Nightly run passed") || !strings.Contains(got[0].Data, strings.ReplaceAll(m.Link, "=", "=3D")) {
				t.Fatalf("Unexpected mail: %+v", got)
			}
			untrusted := mail
			untrusted.roots = nil
			if result := untrusted.send(t.Context(), time.Second, m); result.state != lgtmv1.DeliveryState_DELIVERY_STATE_FAILED || len(sink.Mail()) != 1 {
				t.Fatalf("The untrusted certificate was accepted: %v", result)
			}
			mail.credentials.Password = "wrong"
			if result := mail.send(t.Context(), time.Second, m); result.state != lgtmv1.DeliveryState_DELIVERY_STATE_FAILED || strings.Contains(result.reason, password) {
				t.Fatalf("Authentication failure leaked a reply: %v", result)
			}
			mail.credentials.Password = password
			sink.ReplyToData("550 "+password, "")
			if result := mail.send(t.Context(), time.Second, m); result.state != lgtmv1.DeliveryState_DELIVERY_STATE_FAILED || strings.Contains(result.reason, password) {
				t.Fatalf("A definitive refusal was not safely reported: %v", result)
			}
			if result := mail.send(t.Context(), time.Second, m); result.state != lgtmv1.DeliveryState_DELIVERY_STATE_UNCERTAIN || len(sink.Mail()) != 2 {
				t.Fatalf("The lost acknowledgement was not uncertain: %v", result)
			}
		})
	}
}
