package notify

import (
	"context"
	"crypto/x509"
	"encoding/binary"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/api"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/publicerr"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/transport"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/vault"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/watch"
)

// ntfyTokenSecret names the token of ntfy in OpenBao.
const ntfyTokenSecret = vault.NtfyTokenSecret

// maxMarkIDs bounds the notifications that one MarkNotificationsRead names.
const maxMarkIDs = historyLimit

var (
	errWatchStopping = errors.New("The server is stopping.")
	errNoVault       = store.NewDomainError("OpenBao is not available.")
	errNoNtfy        = store.NewDomainError("ntfy is not set up.")
	errCarrier       = store.NewDomainError("The carrier does not exist.")
	errIDs           = store.NewDomainError("The notifications are not valid.")
	errReadBack      = errors.New("The reply could not be read back.")
)

// The test's message. Its title is the mock's.
const (
	testTitle = "Test notification from LGTM Studio"
	testText  = "Notifications from LGTM Studio reach this topic."
)

// idPattern is a notification's identifier, a lowercase UUID.
var idPattern = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// Secrets keeps carrier credentials in OpenBao. A value is never logged or returned in a reply.
type Secrets interface {
	WriteSecret(ctx context.Context, name string, value []byte) error
	ReadSecret(ctx context.Context, name string) ([]byte, bool, error)
	DeleteSecret(ctx context.Context, name string) error
}

// Limits are the times of the notifier. A zero value takes the design's time.
type Limits struct {
	// Poll is the longest pause of the dispatcher between two looks for due notifications, and the
	// pause before a lost subscription of the feed is opened again. 2 seconds, so that a
	// notification leaves within 10 seconds.
	Poll time.Duration
	// RetryAfter is the pause before the one automatic retry of a failed delivery. 1 minute.
	RetryAfter time.Duration
	// Attempt bounds one carrier send. 15 seconds.
	Attempt time.Duration
	// ReminderFirst is the time from the opening of the oldest open request to the owner's first
	// reminder, 15 minutes, and ReminderRepeat the time between two reminders while a request
	// stays open, 60 minutes. Issue 1904.
	ReminderFirst, ReminderRepeat time.Duration
}

// Options are what the part needs of the server around it.
type Options struct {
	Store    *store.Store
	Sessions *auth.Sessions
	// Follower serves the watches and the notifier.
	Follower *store.Follower
	// Shutdown ends every watch.
	Shutdown context.Context
	// Secrets keeps carrier credentials. Nil refuses writes that need OpenBao.
	Secrets Secrets
	// SMTPRoots supplies the trust roots of a disposable relay in tests.
	SMTPRoots *x509.CertPool
	// Address returns the public address in effect, which every link of a notification starts
	// with. Nil sends no link.
	Address func(context.Context) (string, error)
	// HTTP posts to ntfy. Nil uses a client that follows no redirect.
	HTTP *http.Client
	// Now is the clock of quiet hours and of the attempts. Nil is the system's clock.
	Now func() time.Time
	// Report hears of each failure of the notifier's own work. Nil drops them.
	Report func(error)
	Limits Limits
}

// Service answers NotificationService and runs the notifier.
type Service struct {
	lgtmv1connect.UnimplementedNotificationServiceHandler
	store     *store.Store
	sessions  *auth.Sessions
	follower  *store.Follower
	shutdown  context.Context
	secrets   Secrets
	smtpRoots *x509.CertPool
	address   func(context.Context) (string, error)
	http      *http.Client
	now       func() time.Time
	report    func(error)
	limits    Limits
	wake      chan struct{}
}

// New creates the Notifications part. Run starts its notifier.
func New(options Options) *Service {
	s := &Service{
		store: options.Store, sessions: options.Sessions, follower: options.Follower, shutdown: options.Shutdown,
		secrets: options.Secrets, smtpRoots: options.SMTPRoots, address: options.Address, http: options.HTTP, now: options.Now,
		report: options.Report, limits: options.Limits, wake: make(chan struct{}, 1),
	}
	if s.http == nil {
		s.http = newHTTPClient()
	}
	if s.now == nil {
		s.now = time.Now
	}
	if s.report == nil {
		s.report = func(error) {}
	}
	if s.limits.Poll <= 0 {
		s.limits.Poll = 2 * time.Second
	}
	if s.limits.RetryAfter <= 0 {
		s.limits.RetryAfter = time.Minute
	}
	if s.limits.Attempt <= 0 {
		s.limits.Attempt = 15 * time.Second
	}
	if s.limits.ReminderFirst <= 0 {
		s.limits.ReminderFirst = 15 * time.Minute
	}
	if s.limits.ReminderRepeat <= 0 {
		s.limits.ReminderRepeat = time.Hour
	}
	return s
}

// Run follows the change feed and sends the notifications until ctx ends.
func (s *Service) Run(ctx context.Context) {
	done := make(chan struct{})
	go func() {
		defer close(done)
		s.dispatch(ctx)
	}()
	s.follow(ctx)
	<-done
}

// WatchNotificationSettings sends the settings on open and after each change.
func (s *Service) WatchNotificationSettings(ctx context.Context, _ *connect.Request[lgtmv1.WatchNotificationSettingsRequest], stream *connect.ServerStream[lgtmv1.WatchNotificationSettingsResponse]) error {
	source := watch.Source[*lgtmv1.NotificationSettings]{
		Topic: settingsTopic,
		Snapshot: func(ctx context.Context, tx *store.ReadTx) ([]*lgtmv1.NotificationSettings, error) {
			settings, err := Read(ctx, tx)
			if err != nil {
				return nil, err
			}
			return []*lgtmv1.NotificationSettings{settings}, nil
		},
		Load: func(ctx context.Context, tx *store.ReadTx, key string) (*lgtmv1.NotificationSettings, bool, error) {
			if key != settingsKey {
				return nil, false, nil
			}
			settings, err := Read(ctx, tx)
			return settings, err == nil, err
		},
	}
	return serveWatch(ctx, s, source, func(message watch.Message[*lgtmv1.NotificationSettings]) error {
		response := &lgtmv1.WatchNotificationSettingsResponse{Position: &lgtmv1.FeedPosition{Value: uint64(message.Position)}}
		switch {
		case message.Snapshot != nil:
			response.Change = &lgtmv1.WatchNotificationSettingsResponse_All{All: &lgtmv1.NotificationSettingsList{Settings: message.Snapshot.Records}}
		case message.Saved != nil:
			response.Change = &lgtmv1.WatchNotificationSettingsResponse_Saved{Saved: *message.Saved}
		default:
			response.Change = &lgtmv1.WatchNotificationSettingsResponse_RemovedId{RemovedId: message.RemovedKey}
		}
		return transport.Send(ctx, func() error { return stream.Send(response) })
	})
}

// WatchNotifications sends the history on open, and each notification that changes.
func (s *Service) WatchNotifications(ctx context.Context, _ *connect.Request[lgtmv1.WatchNotificationsRequest], stream *connect.ServerStream[lgtmv1.WatchNotificationsResponse]) error {
	source := watch.Source[*lgtmv1.Notification]{
		Topic: notificationsTopic,
		Snapshot: func(ctx context.Context, tx *store.ReadTx) ([]*lgtmv1.Notification, error) {
			return History(ctx, tx, s.now())
		},
		Load: func(ctx context.Context, tx *store.ReadTx, key string) (*lgtmv1.Notification, bool, error) {
			return readNotification(ctx, tx, key)
		},
	}
	return serveWatch(ctx, s, source, func(message watch.Message[*lgtmv1.Notification]) error {
		response := &lgtmv1.WatchNotificationsResponse{Position: &lgtmv1.FeedPosition{Value: uint64(message.Position)}}
		switch {
		case message.Snapshot != nil:
			response.Change = &lgtmv1.WatchNotificationsResponse_All{All: &lgtmv1.NotificationList{Notifications: message.Snapshot.Records}}
		case message.Saved != nil:
			response.Change = &lgtmv1.WatchNotificationsResponse_Saved{Saved: *message.Saved}
		default:
			response.Change = &lgtmv1.WatchNotificationsResponse_RemovedId{RemovedId: message.RemovedKey}
		}
		return transport.Send(ctx, func() error { return stream.Send(response) })
	})
}

// serveWatch checks the session of a watch, ends it with the server, and serves its source.
func serveWatch[T any](ctx context.Context, s *Service, source watch.Source[T], send func(watch.Message[T]) error) error {
	defer transport.BoundLinkEnd(ctx, transport.SendTimeout)
	verifier, ok := api.SessionVerifier(ctx)
	if !ok {
		return watchError(watch.ErrWatchUnauthorized, false)
	}
	if s.shutdown != nil {
		if s.shutdown.Err() != nil {
			return watchError(errWatchStopping, false)
		}
		var cancel context.CancelCauseFunc
		ctx, cancel = context.WithCancelCause(ctx)
		defer cancel(nil)
		stop := context.AfterFunc(s.shutdown, func() { cancel(errWatchStopping) })
		defer stop()
	}
	if s.follower == nil || s.sessions == nil {
		return watchError(store.ErrFeedUnavailable, false)
	}
	source.Authorize = func(ctx context.Context, tx *store.ReadTx) error {
		err := s.sessions.CheckInRead(ctx, tx, verifier)
		if errors.Is(err, auth.ErrNoSession) {
			return watch.ErrWatchUnauthorized
		}
		return err
	}
	sentSnapshot := false
	err := watch.Serve(ctx, s.store, s.follower, source, func(ctx context.Context, message watch.Message[T]) error {
		err := send(message)
		if err == nil && message.Snapshot != nil {
			sentSnapshot = true
		}
		return err
	})
	return watchError(err, sentSnapshot)
}

// SetNotificationSettings replaces the settings when the request names the latest revision.
// OpenBao keeps the credentials, and the settings keep their presence.
func (s *Service) SetNotificationSettings(ctx context.Context, req *connect.Request[lgtmv1.SetNotificationSettingsRequest]) (*connect.Response[lgtmv1.SetNotificationSettingsResponse], error) {
	next, err := check(req.Msg.GetSettings())
	if err != nil {
		return nil, publicError(err)
	}
	token := req.Msg.NtfyToken
	if token != nil && (req.Msg.GetClearNtfyToken() || !validToken(*token)) {
		return nil, publicError(errToken)
	}
	replaceSMTP := req.Msg.SmtpUsername != nil || req.Msg.SmtpPassword != nil
	clearSMTP := req.Msg.GetClearSmtpCredentials()
	if replaceSMTP && (clearSMTP || !validSMTPSecret(req.Msg.GetSmtpUsername(), req.Msg.GetSmtpPassword())) {
		return nil, publicError(errEmailSecret)
	}
	if (token != nil || req.Msg.GetClearNtfyToken() || replaceSMTP || clearSMTP) && s.secrets == nil {
		return nil, publicError(errNoVault)
	}
	// A receipt fingerprints credentials without retaining them.
	request := proto.CloneOf(req.Msg)
	request.NtfyToken = nil
	request.SmtpUsername, request.SmtpPassword = nil, nil
	encoded, err := proto.MarshalOptions{Deterministic: true}.Marshal(request)
	if err != nil {
		return nil, publicError(errInvalid)
	}
	fields := [][]byte{encoded}
	if token != nil {
		digest := tokenDigest(*token)
		fields = append(fields, digest[:])
	}
	var smtpData []byte
	if replaceSMTP {
		if !smtpConfigured(next.GetEmail()) {
			return nil, publicError(errEmailSettings)
		}
		credentials := smtpCredentials{
			Relay: smtpRelay(next.Email), Username: req.Msg.GetSmtpUsername(), Password: req.Msg.GetSmtpPassword(),
		}
		smtpData, err = json.Marshal(credentials)
		if err != nil {
			return nil, publicError(errEmailSecret)
		}
		defer clear(smtpData)
		digest := tokenDigest(string(smtpData))
		fields = append(fields, []byte("smtp"), digest[:])
	}
	receipt, err := ownerReceipt(req.Header(), lgtmv1connect.NotificationServiceSetNotificationSettingsProcedure, fields...)
	if err != nil {
		return nil, err
	}
	reply, err := s.store.WriteOnce(ctx, receipt, func(ctx context.Context, tx *store.Tx) ([]byte, error) {
		current, err := lockSettings(ctx, tx, req.Msg.GetBaseRevision())
		if err != nil {
			return nil, err
		}
		next.Ntfy.TokenSet = current.GetNtfy().GetTokenSet()
		if req.Msg.GetSettings().GetEmail() == nil {
			next.Email = proto.CloneOf(current.GetEmail())
		}
		next.Email.CredentialsSet = current.GetEmail().GetCredentialsSet()
		if clearSMTP {
			next.Email.Enabled, next.Email.CredentialsSet = false, false
		} else if replaceSMTP {
			next.Email.CredentialsSet = true
		} else if next.Email.CredentialsSet && smtpRelay(current.GetEmail()) != smtpRelay(next.Email) {
			return nil, errEmailRelay
		}
		if next.Email.Enabled && !next.Email.CredentialsSet {
			return nil, errNoEmail
		}
		switch {
		case token != nil:
			if err := s.secrets.WriteSecret(ctx, ntfyTokenSecret, []byte(*token)); err != nil {
				return nil, errNoVault
			}
			next.Ntfy.TokenSet = true
		case req.Msg.GetClearNtfyToken():
			if err := s.secrets.DeleteSecret(ctx, ntfyTokenSecret); err != nil {
				return nil, errNoVault
			}
			next.Ntfy.TokenSet = false
		}
		switch {
		case replaceSMTP:
			if err := s.secrets.WriteSecret(ctx, smtpSecret, smtpData); err != nil {
				return nil, errNoVault
			}
		case clearSMTP:
			if err := s.secrets.DeleteSecret(ctx, smtpSecret); err != nil {
				return nil, errNoVault
			}
		}
		saved, err := saveSettings(ctx, tx, next)
		if err != nil {
			return nil, err
		}
		for _, carrier := range enabledCarriers(current) {
			if !carrierEnabled(saved, carrier) {
				if err := turnOffCarrier(ctx, tx, carrier, s.now()); err != nil {
					return nil, err
				}
			}
		}
		return proto.Marshal(&lgtmv1.SetNotificationSettingsResponse{Settings: saved})
	})
	if err != nil {
		return nil, publicError(err)
	}
	var response lgtmv1.SetNotificationSettingsResponse
	if err := proto.Unmarshal(reply, &response); err != nil {
		return nil, connect.NewError(connect.CodeInternal, errReadBack)
	}
	s.Wake()
	return connect.NewResponse(&response), nil
}

// SendTestNotification sends the fixed test through the requested carrier. It needs no request key.
func (s *Service) SendTestNotification(ctx context.Context, req *connect.Request[lgtmv1.SendTestNotificationRequest]) (*connect.Response[lgtmv1.SendTestNotificationResponse], error) {
	carrier := req.Msg.GetCarrier()
	if !knownCarrier(carrier) {
		return nil, publicError(errCarrier)
	}
	var settings *lgtmv1.NotificationSettings
	if err := s.store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		var err error
		settings, err = Read(ctx, tx)
		return err
	}); err != nil {
		return nil, publicError(err)
	}
	address := ""
	if s.address != nil {
		var err error
		if address, err = s.address(ctx); err != nil {
			return nil, publicError(err)
		}
	}
	m := message{Title: testTitle, Text: testText, Link: link(address, "/notifications"), Priority: 3}
	if carrier == lgtmv1.NotifyCarrier_NOTIFY_CARRIER_EMAIL {
		if !settings.Email.GetCredentialsSet() || !smtpConfigured(settings.Email) {
			return nil, publicError(errNoEmail)
		}
		m.Text = "Notifications from LGTM Studio reach this address."
		result := s.sendEmail(ctx, settings.Email, m)
		return connect.NewResponse(&lgtmv1.SendTestNotificationResponse{
			Accepted: result.state == lgtmv1.DeliveryState_DELIVERY_STATE_SENT, Reason: result.reason,
			Uncertain: result.state == lgtmv1.DeliveryState_DELIVERY_STATE_UNCERTAIN,
		}), nil
	}
	// A configured carrier can send an explicit test while automatic delivery is off.
	settings.Ntfy.Enabled = true
	c, ok, err := s.carrier(ctx, settings)
	if err != nil {
		return nil, publicError(err)
	}
	if !ok {
		return nil, publicError(errNoNtfy)
	}
	accepted, reason := c.send(ctx, s.http, s.limits.Attempt, m)
	return connect.NewResponse(&lgtmv1.SendTestNotificationResponse{Accepted: accepted, Reason: reason}), nil
}

// RetryNotification makes one further attempt of each selected, eligible carrier.
func (s *Service) RetryNotification(ctx context.Context, req *connect.Request[lgtmv1.RetryNotificationRequest]) (*connect.Response[lgtmv1.RetryNotificationResponse], error) {
	id, selected := req.Msg.GetId(), req.Msg.GetCarrier()
	if !idPattern.MatchString(id) {
		return nil, publicError(errNotFound)
	}
	fields := [][]byte{[]byte(id)}
	if selected != lgtmv1.NotifyCarrier_NOTIFY_CARRIER_UNSPECIFIED {
		if !knownCarrier(selected) {
			return nil, publicError(errCarrier)
		}
		fields = append(fields, []byte(selected.String()))
	}
	receipt, err := ownerReceipt(req.Header(), lgtmv1connect.NotificationServiceRetryNotificationProcedure, fields...)
	if err != nil {
		return nil, err
	}
	_, err = s.store.WriteOnce(ctx, receipt, func(ctx context.Context, tx *store.Tx) ([]byte, error) {
		settings, err := readDispatchSettings(ctx, tx)
		if err != nil {
			return nil, err
		}
		var locked string
		err = tx.QueryRow(ctx, `SELECT id FROM notifications WHERE id = $1 FOR UPDATE`, id).Scan(&locked)
		if isNoRows(err) {
			return nil, errNotFound
		}
		if err != nil {
			return nil, err
		}
		n, _, err := readNotification(ctx, tx, id)
		if err != nil {
			return nil, err
		}
		retry := false
		now := s.now()
		for _, carrier := range enabledCarriers(settings) {
			if selected != lgtmv1.NotifyCarrier_NOTIFY_CARRIER_UNSPECIFIED && carrier != selected {
				continue
			}
			eligible := len(n.GetCarrierDeliveries()) == 0
			for _, delivery := range n.GetCarrierDeliveries() {
				if delivery.GetCarrier() == carrier {
					eligible = delivery.GetState() == deliveryFailed || delivery.GetState() == deliveryOff
					break
				}
			}
			if eligible {
				if err := queueCarrier(ctx, tx, id, carrier, holds(settings.GetQuiet(), n.GetEvent(), now), 0, now); err != nil {
					return nil, err
				}
				retry = true
			}
		}
		if !retry {
			return nil, errNotRetry
		}
		return []byte{}, recordNotification(tx, id, store.Saved)
	})
	if err != nil {
		return nil, publicError(err)
	}
	s.Wake()
	return connect.NewResponse(&lgtmv1.RetryNotificationResponse{}), nil
}

// MarkNotificationsRead marks the named notifications read, or every one.
func (s *Service) MarkNotificationsRead(ctx context.Context, req *connect.Request[lgtmv1.MarkNotificationsReadRequest]) (*connect.Response[lgtmv1.MarkNotificationsReadResponse], error) {
	ids := req.Msg.GetIds()
	if (len(ids) == 0) == !req.Msg.GetAll() || len(ids) > maxMarkIDs {
		return nil, publicError(errIDs)
	}
	for _, id := range ids {
		if !idPattern.MatchString(id) {
			return nil, publicError(errIDs)
		}
	}
	encoded, err := proto.MarshalOptions{Deterministic: true}.Marshal(req.Msg)
	if err != nil {
		return nil, publicError(errIDs)
	}
	receipt, err := ownerReceipt(req.Header(), lgtmv1connect.NotificationServiceMarkNotificationsReadProcedure, encoded)
	if err != nil {
		return nil, err
	}
	_, err = s.store.WriteOnce(ctx, receipt, func(ctx context.Context, tx *store.Tx) ([]byte, error) {
		rows, err := tx.Query(ctx, `
UPDATE notifications SET read = true WHERE NOT read AND ($1 OR id = ANY($2)) AND id IN (
    SELECT id FROM notifications ORDER BY created_at DESC, id DESC LIMIT $3)
RETURNING id`, req.Msg.GetAll(), ids, historyLimit)
		if err != nil {
			return nil, err
		}
		marked, err := collectIDs(rows)
		if err != nil {
			return nil, err
		}
		for _, id := range marked {
			if err := recordNotification(tx, id, store.Saved); err != nil {
				return nil, err
			}
		}
		return []byte{}, nil
	})
	if err != nil {
		return nil, publicError(err)
	}
	return connect.NewResponse(&lgtmv1.MarkNotificationsReadResponse{}), nil
}

// ownerReceipt builds the owner's keyed receipt of a call. Each changing call needs a request key.
func ownerReceipt(header http.Header, procedure string, fields ...[]byte) (store.Request, error) {
	keys := header.Values(store.RequestKeyHeader)
	if len(keys) != 1 || keys[0] == "" {
		return store.Request{}, connect.NewError(connect.CodeInvalidArgument, store.ErrInvalidRequestKey)
	}
	// The procedure opens the fingerprint, so that a call without fields has one too.
	fingerprint := binary.BigEndian.AppendUint64(nil, uint64(len(procedure)))
	fingerprint = append(fingerprint, procedure...)
	for _, field := range fields {
		fingerprint = binary.BigEndian.AppendUint64(fingerprint, uint64(len(field)))
		fingerprint = append(fingerprint, field...)
	}
	const version = 1
	return store.Request{
		Key: keys[0], Caller: "owner", Procedure: procedure, ReceiptSafe: true,
		FingerprintVersion: version, Fingerprints: map[int16][]byte{version: fingerprint},
	}, nil
}

// publicError maps a failure to a code and a fixed sentence. No sentence carries the token.
func publicError(err error) error {
	var ce *connect.Error
	switch {
	case errors.As(err, &ce):
		return ce
	case errors.Is(err, errChanged):
		return connect.NewError(connect.CodeAborted, errChanged)
	case errors.Is(err, errInvalid), errors.Is(err, errServer), errors.Is(err, errTopic), errors.Is(err, errQuiet),
		errors.Is(err, errToken), errors.Is(err, errCarrier), errors.Is(err, errIDs),
		errors.Is(err, errEmailSettings), errors.Is(err, errEmailSecret), errors.Is(err, errEmailRelay),
		errors.Is(err, store.ErrInvalidRequestKey), errors.Is(err, store.ErrInvalidRequest):
		return connect.NewError(connect.CodeInvalidArgument, err)
	case errors.Is(err, errNotFound):
		return connect.NewError(connect.CodeNotFound, errNotFound)
	case errors.Is(err, errNotRetry), errors.Is(err, errNoNtfy), errors.Is(err, errNoEmail):
		return connect.NewError(connect.CodeFailedPrecondition, err)
	case errors.Is(err, errNoVault):
		return connect.NewError(connect.CodeUnavailable, errNoVault)
	case errors.Is(err, store.ErrRequestKeyConflict):
		return connect.NewError(connect.CodeAlreadyExists, err)
	case errors.Is(err, store.ErrRequestFingerprintUnavailable):
		return connect.NewError(connect.CodeFailedPrecondition, err)
	}
	return publicerr.OrUnreachable(err)
}

func watchError(err error, sentSnapshot bool) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, watch.ErrWatchUnauthorized):
		if !sentSnapshot {
			return connect.NewError(connect.CodeUnauthenticated, errors.New("Sign in to continue."))
		}
		return connect.NewError(connect.CodeUnauthenticated, watch.ErrWatchUnauthorized)
	case errors.Is(err, watch.ErrAuthorizationUnavailable):
		return connect.NewError(connect.CodeUnavailable, watch.ErrAuthorizationUnavailable)
	case errors.Is(err, store.ErrWatchLagged):
		return connect.NewError(connect.CodeAborted, store.ErrWatchLagged)
	case errors.Is(err, store.ErrFeedUnavailable):
		return connect.NewError(connect.CodeUnavailable, store.ErrFeedUnavailable)
	case errors.Is(err, errWatchStopping):
		return connect.NewError(connect.CodeUnavailable, errWatchStopping)
	default:
		return publicerr.OrUnreachable(err)
	}
}
