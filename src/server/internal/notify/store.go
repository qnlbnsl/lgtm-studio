// Package notify sends the owner's notifications through ntfy, and answers NotificationService:
// the settings of ntfy, the events and quiet hours, a test, the history, the retry and the marks of
// read. Its notifier follows the change feed and makes at most one notification of each source
// record. Stage 2, part 9, sprint E. Email is not built, by the owner's decision of 2026-12-02.
package notify

import (
	"context"
	"crypto/sha256"
	"errors"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

const (
	// settingsTopic and settingsKey name the one record of the settings in the change feed.
	settingsTopic = "notification_settings"
	settingsKey   = "settings"
	// notificationsTopic names a notification in the change feed by its identifier.
	notificationsTopic = "notifications"

	// historyLimit and historyAge bound the history: the newest 200 of the last 30 days.
	historyLimit = 200
	historyAge   = 30 * 24 * time.Hour
	maxTitleText = 256
)

var (
	errChanged  = store.NewDomainError("The settings changed since you opened them.")
	errInvalid  = store.NewDomainError("The notification settings are not valid.")
	errServer   = store.NewDomainError("The ntfy server must be an https address.")
	errTopic    = store.NewDomainError("The topic must be 1 to 64 letters, digits, _ or -.")
	errQuiet    = store.NewDomainError("Quiet hours need a start and an end as HH:MM, and a time zone.")
	errToken    = store.NewDomainError("The token must be at most 512 characters without spaces.")
	errNotFound = store.NewDomainError("The notification does not exist.")
	errNotRetry = store.NewDomainError("Only a notification that was not delivered can be sent again.")
)

// Querier reads within a read or a write transaction.
type Querier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

// defaultEvents are the events that are on for a new server: every event except a sprint that is
// done and a post that waits for the owner's reply.
var defaultEvents = []lgtmv1.NotifyEvent{
	lgtmv1.NotifyEvent_NOTIFY_EVENT_QUESTION, lgtmv1.NotifyEvent_NOTIFY_EVENT_APPROVAL,
	lgtmv1.NotifyEvent_NOTIFY_EVENT_MERGE, lgtmv1.NotifyEvent_NOTIFY_EVENT_AGENT_FAILED,
	lgtmv1.NotifyEvent_NOTIFY_EVENT_ACCOUNT_LIMIT,
}

// defaultQuiet are the mock's quiet hours: off, from 22:00 to 07:00 in UTC, with the bypass on.
func defaultQuiet() *lgtmv1.QuietHours {
	return &lgtmv1.QuietHours{Start: "22:00", End: "07:00", TimeZone: "UTC", UrgentBypass: true}
}

// Defaults returns the settings of a new server: ntfy off, the default events and quiet hours off.
func Defaults() *lgtmv1.NotificationSettings {
	return &lgtmv1.NotificationSettings{
		Revision: 1, Ntfy: &lgtmv1.NtfyCarrier{}, Events: slices.Clone(defaultEvents), Quiet: defaultQuiet(),
	}
}

// Read returns the settings with their revision.
func Read(ctx context.Context, q Querier) (*lgtmv1.NotificationSettings, error) {
	var revision int64
	var data []byte
	err := q.QueryRow(ctx, "SELECT revision, settings FROM notification_settings WHERE id = 1").Scan(&revision, &data)
	if errors.Is(err, pgx.ErrNoRows) {
		return Defaults(), nil
	}
	if err != nil {
		return nil, err
	}
	s := Defaults()
	if data != nil {
		s = new(lgtmv1.NotificationSettings)
		if err := proto.Unmarshal(data, s); err != nil {
			return nil, err
		}
		if s.Ntfy == nil {
			s.Ntfy = &lgtmv1.NtfyCarrier{}
		}
		if s.Quiet == nil {
			s.Quiet = defaultQuiet()
		}
	}
	s.Revision = uint64(revision)
	return s, nil
}

// check validates the owner's settings and returns them cleaned: the server without a trailing
// slash, the events once each in order, and the time zone of quiet hours. The token's mark is not
// the owner's to set, so it is left out.
func check(s *lgtmv1.NotificationSettings) (*lgtmv1.NotificationSettings, error) {
	if s == nil {
		return nil, errInvalid
	}
	s = proto.CloneOf(s)
	s.Revision = 0
	if s.Ntfy == nil {
		s.Ntfy = &lgtmv1.NtfyCarrier{}
	}
	s.Ntfy.TokenSet = false
	if s.Ntfy.Server != "" {
		server, ok := cleanServer(s.Ntfy.Server)
		if !ok {
			return nil, errServer
		}
		s.Ntfy.Server = server
	}
	if s.Ntfy.Topic != "" && !topicPattern.MatchString(s.Ntfy.Topic) {
		return nil, errTopic
	}
	if s.Ntfy.Enabled && s.Ntfy.Server == "" {
		return nil, errServer
	}
	if s.Ntfy.Enabled && s.Ntfy.Topic == "" {
		return nil, errTopic
	}
	events := make([]lgtmv1.NotifyEvent, 0, len(s.Events))
	for _, event := range s.Events {
		if event <= lgtmv1.NotifyEvent_NOTIFY_EVENT_UNSPECIFIED || event > lgtmv1.NotifyEvent_NOTIFY_EVENT_POST_WAITING {
			return nil, errInvalid
		}
		events = append(events, event)
	}
	slices.Sort(events)
	s.Events = slices.Compact(events)
	if s.Quiet == nil {
		s.Quiet = defaultQuiet()
	}
	if s.Quiet.On || s.Quiet.Start != "" || s.Quiet.End != "" || s.Quiet.TimeZone != "" {
		if _, ok := parseClock(s.Quiet.Start); !ok {
			return nil, errQuiet
		}
		if _, ok := parseClock(s.Quiet.End); !ok {
			return nil, errQuiet
		}
		if s.Quiet.TimeZone == "" {
			s.Quiet.TimeZone = "UTC"
		}
		if !validTimeZone(s.Quiet.TimeZone) {
			return nil, errQuiet
		}
	}
	return s, nil
}

// lockSettings reads the settings for a change and refuses a change from another revision.
func lockSettings(ctx context.Context, tx *store.Tx, base uint64) (*lgtmv1.NotificationSettings, error) {
	var revision int64
	if err := tx.QueryRow(ctx, "SELECT revision FROM notification_settings WHERE id = 1 FOR UPDATE").Scan(&revision); err != nil {
		return nil, err
	}
	if uint64(revision) != base {
		return nil, errChanged
	}
	return Read(ctx, tx)
}

// saveSettings replaces the settings, raises the revision, and records the change for the watch.
func saveSettings(ctx context.Context, tx *store.Tx, next *lgtmv1.NotificationSettings) (*lgtmv1.NotificationSettings, error) {
	stored := proto.CloneOf(next)
	stored.Revision = 0
	data, err := proto.MarshalOptions{Deterministic: true}.Marshal(stored)
	if err != nil {
		return nil, err
	}
	if data == nil {
		data = []byte{}
	}
	var revision int64
	if err := tx.QueryRow(ctx, `
UPDATE notification_settings SET revision = revision + 1, settings = $1 WHERE id = 1 RETURNING revision`, data).Scan(&revision); err != nil {
		return nil, err
	}
	if err := tx.Record(store.ChangeRef{Topic: settingsTopic, Key: settingsKey, Change: store.Saved}); err != nil {
		return nil, err
	}
	saved := proto.CloneOf(stored)
	saved.Revision = uint64(revision)
	return saved, nil
}

// eventOn reports whether the settings turn the event on.
func eventOn(s *lgtmv1.NotificationSettings, event lgtmv1.NotifyEvent) bool {
	return slices.Contains(s.GetEvents(), event)
}

// ntfyOn reports whether notifications go to ntfy.
func ntfyOn(s *lgtmv1.NotificationSettings) bool {
	return s.GetNtfy().GetEnabled() && s.GetNtfy().GetServer() != "" && s.GetNtfy().GetTopic() != ""
}

const notificationColumns = `n.id, n.event, n.title, n.route, n.created_at, n.read, n.state,
    coalesce((SELECT array_agg(d.carrier ORDER BY d.number) FROM notification_deliveries d WHERE d.notification_id = n.id), '{}'),
    coalesce((SELECT array_agg(d.state ORDER BY d.number) FROM notification_deliveries d WHERE d.notification_id = n.id), '{}'),
    coalesce((SELECT array_agg(d.reason ORDER BY d.number) FROM notification_deliveries d WHERE d.notification_id = n.id), '{}'),
    coalesce((SELECT array_agg(d.at ORDER BY d.number) FROM notification_deliveries d WHERE d.notification_id = n.id), '{}')`

// scanNotification reads one row of notificationColumns.
func scanNotification(row pgx.Row) (*lgtmv1.Notification, error) {
	var n lgtmv1.Notification
	var event, state int16
	var created time.Time
	var carriers, states []int16
	var reasons []string
	var times []time.Time
	if err := row.Scan(&n.Id, &event, &n.Title, &n.Route, &created, &n.Read, &state, &carriers, &states, &reasons, &times); err != nil {
		return nil, err
	}
	n.Event, n.State, n.CreatedAt = lgtmv1.NotifyEvent(event), lgtmv1.DeliveryState(state), timestamppb.New(created)
	for i := range carriers {
		n.Deliveries = append(n.Deliveries, &lgtmv1.Delivery{
			Carrier: lgtmv1.NotifyCarrier(carriers[i]), State: lgtmv1.DeliveryState(states[i]),
			Reason: reasons[i], At: timestamppb.New(times[i]),
		})
	}
	return &n, nil
}

// History returns the newest 200 notifications of the 30 days before now, newest first.
func History(ctx context.Context, q Querier, now time.Time) ([]*lgtmv1.Notification, error) {
	rows, err := q.Query(ctx, `SELECT `+notificationColumns+` FROM notifications n
WHERE n.created_at >= $1 ORDER BY n.created_at DESC, n.id DESC LIMIT $2`, now.Add(-historyAge), historyLimit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (*lgtmv1.Notification, error) { return scanNotification(row) })
}

// readNotification returns one notification, and false when it does not exist.
func readNotification(ctx context.Context, q Querier, id string) (*lgtmv1.Notification, bool, error) {
	n, err := scanNotification(q.QueryRow(ctx, `SELECT `+notificationColumns+` FROM notifications n WHERE n.id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, false, nil
	}
	return n, err == nil, err
}

// addDelivery appends an attempt or a hold to a notification.
func addDelivery(ctx context.Context, tx *store.Tx, id string, state lgtmv1.DeliveryState, reason string, at time.Time) error {
	_, err := tx.Exec(ctx, `
INSERT INTO notification_deliveries (notification_id, number, carrier, state, reason, at)
SELECT $1, coalesce(max(number), 0) + 1, $2, $3, $4, $5 FROM notification_deliveries WHERE notification_id = $1`,
		id, int16(lgtmv1.NotifyCarrier_NOTIFY_CARRIER_NTFY), int16(state), cutText(reason, maxReasonBytes), at)
	return err
}

// recordNotification records a change of a notification for the watch.
func recordNotification(tx *store.Tx, id string, change store.Change) error {
	return tx.Record(store.ChangeRef{Topic: notificationsTopic, Key: id, Change: change})
}

// candidate is a notification that a source record would make.
type candidate struct {
	event lgtmv1.NotifyEvent
	// sourceID names the record and, where a record can come back into its event, the time it did.
	sourceID string
	// sourceKey is the record's key in the change feed.
	sourceKey string
	title     string
	route     string
}

// insert makes the notification of a candidate when its event is on and the source record has
// none yet. It returns whether it made one that waits for an attempt.
func insert(ctx context.Context, tx *store.Tx, s *lgtmv1.NotificationSettings, c candidate, now time.Time) (bool, error) {
	if !eventOn(s, c.event) {
		return false, nil
	}
	id, err := store.NewID()
	if err != nil {
		return false, err
	}
	state, active := lgtmv1.DeliveryState_DELIVERY_STATE_PENDING, true
	var next *time.Time
	switch {
	case !ntfyOn(s):
		state, active = lgtmv1.DeliveryState_DELIVERY_STATE_NO_CARRIER, false
	case holds(s.GetQuiet(), c.event, now):
		state = lgtmv1.DeliveryState_DELIVERY_STATE_HELD
	default:
		next = &now
	}
	title := cutText(cleanText(c.title), maxTitleText)
	if title == "" {
		title = eventText[c.event]
	}
	tag, err := tx.Exec(ctx, `
INSERT INTO notifications (id, event, source_id, source_key, title, route, created_at, state, active, next_attempt_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10) ON CONFLICT (event, source_id) DO NOTHING`,
		id, int16(c.event), c.sourceID, c.sourceKey, title, c.route, now, int16(state), active, next)
	if err != nil || tag.RowsAffected() == 0 {
		return false, err
	}
	if state == lgtmv1.DeliveryState_DELIVERY_STATE_HELD {
		if err := addDelivery(ctx, tx, id, state, "", now); err != nil {
			return false, err
		}
	}
	return state == lgtmv1.DeliveryState_DELIVERY_STATE_PENDING, recordNotification(tx, id, store.Saved)
}

// tokenDigest is the SHA-256 of a token, which a receipt's fingerprint holds in its place.
func tokenDigest(token string) [32]byte { return sha256.Sum256([]byte(token)) }

func isNoRows(err error) bool { return errors.Is(err, pgx.ErrNoRows) }

// collectIDs reads one column of identifiers.
func collectIDs(rows pgx.Rows) ([]string, error) { return pgx.CollectRows(rows, pgx.RowTo[string]) }

// cleanText makes a text that an agent wrote safe to store and to show: valid UTF-8 without
// control characters, with each run of spaces as one space.
func cleanText(text string) string {
	text = strings.ToValidUTF8(text, "\uFFFD")
	text = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, text)
	return strings.Join(strings.Fields(text), " ")
}

// RecordGitHubPushFailure adds a bell entry when a push credential becomes unusable.
func RecordGitHubPushFailure(ctx context.Context, tx *store.Tx, sentence string) error {
	return recordOperationFailure(ctx, tx, sentence, "/settings?section=connections")
}

// RecordSigningFailure adds a bell entry naming the machine with the locked key.
func RecordSigningFailure(ctx context.Context, tx *store.Tx, machine string) error {
	return recordOperationFailure(ctx, tx, "Signing needs the key unlocked on "+machine+".", "/machines")
}

func recordOperationFailure(ctx context.Context, tx *store.Tx, sentence, route string) error {
	id, err := store.NewID()
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `
INSERT INTO notifications (id, event, source_id, source_key, title, route, created_at, state, active)
VALUES ($1, $2, $1, $1, $3, $4, clock_timestamp(), $5, false)`,
		id, int16(lgtmv1.NotifyEvent_NOTIFY_EVENT_AGENT_FAILED), sentence, route,
		int16(lgtmv1.DeliveryState_DELIVERY_STATE_NO_CARRIER))
	if err != nil {
		return err
	}
	return recordNotification(tx, id, store.Saved)
}
