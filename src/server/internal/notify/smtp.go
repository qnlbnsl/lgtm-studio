package notify

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"mime"
	"mime/quotedprintable"
	"net"
	"net/mail"
	"net/smtp"
	"net/textproto"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"

	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

const smtpSecret = "notifications/smtp-credentials"

var (
	errEmailSettings = store.NewDomainError("Email needs a valid SMTP host, port, sender, recipient and TLS mode.")
	errEmailSecret   = store.NewDomainError("Enter both an SMTP username and password.")
	errEmailRelay    = store.NewDomainError("Replace the SMTP credentials when changing the relay or TLS mode.")
	errNoEmail       = store.NewDomainError("Set up the email relay and its credentials first.")
	domainLabel      = regexp.MustCompile("^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$")
)

type smtpCredentials struct {
	Relay, Username, Password string
}

type smtpCarrier struct {
	settings    *lgtmv1.EmailCarrier
	credentials smtpCredentials
	roots       *x509.CertPool
}

type deliveryResult struct {
	state  lgtmv1.DeliveryState
	reason string
}

func emailFailed(reason string) deliveryResult {
	return deliveryResult{state: lgtmv1.DeliveryState_DELIVERY_STATE_FAILED, reason: reason}
}

func smtpRelay(settings *lgtmv1.EmailCarrier) string {
	return net.JoinHostPort(settings.GetHost(), strconv.FormatUint(uint64(settings.GetPort()), 10)) + "/" + settings.GetTls().String()
}

func validSMTPHost(host string) bool {
	if net.ParseIP(host) != nil {
		return true
	}
	if host == "" || len(host) > 253 {
		return false
	}
	for label := range strings.SplitSeq(host, ".") {
		if !domainLabel.MatchString(label) {
			return false
		}
	}
	return true
}

func validMailbox(value string) bool {
	if len(value) > 254 || strings.ContainsFunc(value, func(r rune) bool { return r <= ' ' || r >= 127 }) {
		return false
	}
	parsed, err := mail.ParseAddress(value)
	return err == nil && parsed.Name == "" && parsed.Address == value && strings.Contains(value, "@")
}

func validSMTPMode(mode lgtmv1.SmtpTls) bool {
	return mode == lgtmv1.SmtpTls_SMTP_TLS_IMPLICIT || mode == lgtmv1.SmtpTls_SMTP_TLS_STARTTLS
}

func knownCarrier(carrier lgtmv1.NotifyCarrier) bool {
	return carrier == lgtmv1.NotifyCarrier_NOTIFY_CARRIER_NTFY || carrier == lgtmv1.NotifyCarrier_NOTIFY_CARRIER_EMAIL
}

func smtpConfigured(settings *lgtmv1.EmailCarrier) bool {
	return settings.GetHost() != "" && settings.GetPort() != 0 && settings.GetSender() != "" &&
		settings.GetRecipient() != "" && validSMTPMode(settings.GetTls())
}

func cleanEmail(settings *lgtmv1.EmailCarrier) (*lgtmv1.EmailCarrier, error) {
	next := &lgtmv1.EmailCarrier{
		Enabled: settings.GetEnabled(), Host: strings.ToLower(strings.TrimSpace(settings.GetHost())), Port: settings.GetPort(),
		Sender: strings.TrimSpace(settings.GetSender()), Recipient: strings.TrimSpace(settings.GetRecipient()), Tls: settings.GetTls(),
	}
	if (next.Host != "" && !validSMTPHost(next.Host)) || next.Port > 65535 ||
		(next.Sender != "" && !validMailbox(next.Sender)) || (next.Recipient != "" && !validMailbox(next.Recipient)) ||
		(next.Tls != lgtmv1.SmtpTls_SMTP_TLS_UNSPECIFIED && !validSMTPMode(next.Tls)) || (next.Enabled && !smtpConfigured(next)) {
		return nil, errEmailSettings
	}
	return next, nil
}

func validSMTPSecret(username, password string) bool {
	return strings.TrimSpace(username) != "" && len(username) <= 512 && password != "" && len(password) <= 2048 &&
		!strings.ContainsFunc(username, unicode.IsControl) && !strings.ContainsFunc(password, unicode.IsControl)
}

func (s *Service) smtpCredentials(ctx context.Context, settings *lgtmv1.EmailCarrier) (smtpCredentials, error) {
	if !settings.GetCredentialsSet() || !smtpConfigured(settings) {
		return smtpCredentials{}, errNoEmail
	}
	if s.secrets == nil {
		return smtpCredentials{}, errNoVault
	}
	raw, found, err := s.secrets.ReadSecret(ctx, smtpSecret)
	if err != nil {
		return smtpCredentials{}, errNoVault
	}
	var credentials smtpCredentials
	if !found || json.Unmarshal(raw, &credentials) != nil || credentials.Relay != smtpRelay(settings) ||
		!validSMTPSecret(credentials.Username, credentials.Password) {
		return smtpCredentials{}, errNoEmail
	}
	return credentials, nil
}

func (s *Service) sendEmail(ctx context.Context, settings *lgtmv1.EmailCarrier, m message) deliveryResult {
	ctx, cancel := context.WithTimeout(ctx, s.limits.Attempt)
	defer cancel()
	credentials, err := s.smtpCredentials(ctx, settings)
	if err != nil {
		return emailFailed(err.Error())
	}
	c := smtpCarrier{settings: settings, credentials: credentials, roots: s.smtpRoots}
	return c.send(ctx, s.limits.Attempt, m)
}

func (c smtpCarrier) send(ctx context.Context, limit time.Duration, m message) deliveryResult {
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	settings := c.settings
	if !smtpConfigured(settings) {
		return emailFailed(errEmailSettings.Error())
	}
	dialer := net.Dialer{}
	conn, err := dialer.DialContext(ctx, "tcp", net.JoinHostPort(settings.Host, strconv.Itoa(int(settings.Port))))
	if err != nil {
		return emailFailed("The SMTP relay could not be reached.")
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	deadline, _ := ctx.Deadline()
	if err := conn.SetDeadline(deadline); err != nil {
		return emailFailed("The SMTP connection could not be prepared.")
	}

	config := &tls.Config{ServerName: settings.Host, MinVersion: tls.VersionTLS12, RootCAs: c.roots}
	var wire net.Conn = conn
	if settings.Tls == lgtmv1.SmtpTls_SMTP_TLS_IMPLICIT {
		encrypted := tls.Client(conn, config)
		if err := encrypted.HandshakeContext(ctx); err != nil {
			return emailFailed("The SMTP relay could not establish verified TLS.")
		}
		wire = encrypted
	}
	client, err := smtp.NewClient(wire, settings.Host)
	if err != nil {
		return emailFailed("The SMTP relay did not send a valid greeting.")
	}
	defer client.Close()
	if settings.Tls == lgtmv1.SmtpTls_SMTP_TLS_STARTTLS {
		if err := client.StartTLS(config); err != nil {
			return emailFailed("The SMTP relay could not establish verified STARTTLS.")
		}
	}
	auth := smtp.PlainAuth("", c.credentials.Username, c.credentials.Password, settings.Host)
	if err := client.Auth(auth); err != nil {
		return emailFailed("The SMTP relay did not accept authentication.")
	}
	if err := client.Mail(settings.Sender); err != nil {
		return emailFailed("The SMTP relay did not accept the sender.")
	}
	if err := client.Rcpt(settings.Recipient); err != nil {
		return emailFailed("The SMTP relay did not accept the recipient.")
	}
	writer, err := client.Data()
	if err != nil {
		return emailFailed("The SMTP relay did not accept the start of the message.")
	}
	if _, err := writer.Write(mailData(settings, m)); err != nil {
		return emailFailed("The SMTP relay did not receive the message body.")
	}
	if err := writer.Close(); err != nil {
		var reply *textproto.Error
		if errors.As(err, &reply) && reply.Code >= 400 && reply.Code <= 599 {
			return emailFailed("The SMTP relay rejected the message.")
		}
		return deliveryResult{
			state:  lgtmv1.DeliveryState_DELIVERY_STATE_UNCERTAIN,
			reason: "The SMTP relay did not confirm whether it accepted the message.",
		}
	}
	return deliveryResult{state: lgtmv1.DeliveryState_DELIVERY_STATE_SENT}
}

func mailData(settings *lgtmv1.EmailCarrier, m message) []byte {
	var content bytes.Buffer
	fmt.Fprintf(&content, "From: <%s>\r\nTo: <%s>\r\nSubject: %s\r\nDate: %s\r\n", settings.Sender, settings.Recipient,
		mime.QEncoding.Encode("UTF-8", cleanText(m.Title)), time.Now().UTC().Format(time.RFC1123Z))
	content.WriteString("MIME-Version: 1.0\r\nContent-Type: text/plain; charset=UTF-8\r\nContent-Transfer-Encoding: quoted-printable\r\n\r\n")
	body := quotedprintable.NewWriter(&content)
	_, _ = fmt.Fprintln(body, m.Title)
	if m.Text != "" {
		_, _ = fmt.Fprintln(body, m.Text)
	}
	if m.Link != "" {
		_, _ = fmt.Fprintln(body, m.Link)
	}
	_ = body.Close()
	return content.Bytes()
}
